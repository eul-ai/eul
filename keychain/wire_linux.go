//go:build linux

package keychain

import (
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"slices"
)

const (
	messageCall   = 1
	messageReply  = 2
	messageError  = 3
	messageSignal = 4

	fieldPath        = 1
	fieldInterface   = 2
	fieldMember      = 3
	fieldErrorName   = 4
	fieldReplyTo     = 5
	fieldDestination = 6
	fieldSignature   = 8

	littleEndian    = 'l'
	protocolVersion = 1
	prefixSize      = 16
)

// message is a D-Bus message. An empty field is left out.
type message struct {
	kind    byte
	serial  uint32
	replyTo uint32
	fields  map[byte]string
	body    decoder
}

func (m message) encode() []byte {
	encoded := encoder{littleEndian, m.kind, 0, protocolVersion}
	encoded.uint32(uint32(len(m.body.data)))
	encoded.uint32(m.serial)
	encoded.array(8, func() {
		if m.replyTo != 0 {
			encoded.align(8)
			encoded = append(encoded, fieldReplyTo)
			encoded.signature("u")
			encoded.uint32(m.replyTo)
		}
		for _, field := range slices.Sorted(maps.Keys(m.fields)) {
			if m.fields[field] == "" {
				continue
			}
			encoded.align(8)
			encoded = append(encoded, field)
			switch field {
			case fieldSignature:
				encoded.signature("g")
				encoded.signature(m.fields[field])
			case fieldPath:
				encoded.signature("o")
				encoded.string(m.fields[field])
			default:
				encoded.signature("s")
				encoded.string(m.fields[field])
			}
		}
	})
	encoded.align(8)
	return append(encoded, m.body.data...)
}

func readMessage(reader io.Reader) (message, error) {
	prefix := make([]byte, prefixSize)
	if _, err := io.ReadFull(reader, prefix); err != nil {
		return message{}, err
	}
	if prefix[0] != littleEndian {
		return message{}, errors.New("unsupported byte order")
	}
	bodySize := int(binary.LittleEndian.Uint32(prefix[4:]))
	fieldsSize := int(binary.LittleEndian.Uint32(prefix[12:]))
	paddedSize := (fieldsSize + 7) / 8 * 8
	content := make([]byte, paddedSize+bodySize)
	if _, err := io.ReadFull(reader, content); err != nil {
		return message{}, err
	}

	received := message{
		kind:   prefix[1],
		serial: binary.LittleEndian.Uint32(prefix[8:]),
		fields: make(map[byte]string),
		body:   decoder{data: content[paddedSize:]},
	}
	fields := decoder{data: content[:fieldsSize]}
	for fields.offset < fieldsSize && fields.err == nil {
		fields.align(8)
		field := fields.take(1)[0]
		switch fields.signature() {
		case "u":
			value := fields.uint32()
			if field == fieldReplyTo {
				received.replyTo = value
			}
		case "g":
			received.fields[field] = fields.signature()
		default:
			received.fields[field] = fields.string()
		}
	}
	return received, fields.err
}

// encoder writes values in the D-Bus wire format, which aligns them to their
// size.
type encoder []byte

func (e *encoder) align(size int) {
	for len(*e)%size != 0 {
		*e = append(*e, 0)
	}
}

func (e *encoder) uint32(value uint32) {
	e.align(4)
	*e = binary.LittleEndian.AppendUint32(*e, value)
}

func (e *encoder) bytes(value []byte) {
	e.uint32(uint32(len(value)))
	*e = append(*e, value...)
}

func (e *encoder) string(value string) {
	e.bytes([]byte(value))
	*e = append(*e, 0)
}

func (e *encoder) signature(value string) {
	*e = append(*e, byte(len(value)))
	*e = append(*e, value...)
	*e = append(*e, 0)
}

// array leaves the padding before the first element out of the size.
func (e *encoder) array(alignment int, elements func()) {
	e.uint32(0)
	size := len(*e) - 4
	e.align(alignment)
	start := len(*e)
	elements()
	binary.LittleEndian.PutUint32((*e)[size:], uint32(len(*e)-start))
}

// decoder reads what encoder writes. Its values mean nothing once err is set.
type decoder struct {
	data   []byte
	offset int
	err    error
}

func (d *decoder) take(size int) []byte {
	if d.err != nil || size > len(d.data)-d.offset {
		d.err = errors.New("keychain: truncated message")
		return make([]byte, 4)
	}
	value := d.data[d.offset : d.offset+size]
	d.offset += size
	return value
}

func (d *decoder) align(size int) {
	d.take((size - d.offset%size) % size)
}

func (d *decoder) uint32() uint32 {
	d.align(4)
	return binary.LittleEndian.Uint32(d.take(4))
}

func (d *decoder) bytes() []byte {
	return d.take(int(d.uint32()))
}

func (d *decoder) string() string {
	value := string(d.bytes())
	d.take(1)
	return value
}

func (d *decoder) signature() string {
	value := string(d.take(int(d.take(1)[0])))
	d.take(1)
	return value
}

// strings reads an array of strings or object paths.
func (d *decoder) strings() []string {
	end := int(d.uint32()) + d.offset
	var values []string
	for d.offset < end && d.err == nil {
		values = append(values, d.string())
	}
	return values
}
