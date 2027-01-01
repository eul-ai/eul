package keys

import (
	"bytes"
	"errors"
	"unicode"
	"unicode/utf8"
)

const MaxPasteBytes = 1024 * 1024

var (
	ErrInputTooLong = errors.New("input is too long")
	ErrInvalidInput = errors.New("input must be valid UTF-8 text without NUL")
)

type Code uint8

const (
	Text Code = iota
	Enter
	Newline
	Tab
	ShiftTab
	Escape
	Left
	Right
	Up
	AltUp
	Down
	AltDown
	Home
	End
	Backspace
	Delete
	PageUp
	PageDown
	CtrlC
	CtrlD
	CtrlL
	CtrlV
	MouseInput
	EOF
	Failure
)

type Event struct {
	Code  Code
	Text  string
	Mouse Mouse
	Err   error
	Fatal bool
}

type MouseKind uint8

const (
	MousePress MouseKind = iota
	MouseMove
	MouseDrag
	MouseRelease
	MouseWheelUp
	MouseWheelDown
)

type Mouse struct {
	Kind   MouseKind
	Column int
	Row    int
}

type decoder struct {
	buffer       []byte
	paste        []byte
	inPaste      bool
	pasteTooLong bool
}

// match describes what the start of the buffer decodes to. Without a size the
// buffer needs more input, or holds nothing the matcher knows.
type match struct {
	size    int
	partial bool
	typed   bool
	event   *Event
}

func matched(size int, event Event) match {
	return match{size: size, event: &event}
}

func ignored(size int) match {
	return match{size: size}
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

var controlCodes = map[byte]Code{
	'\r': Enter,
	'\n': Newline,
	'\t': Tab,
	0x01: Home,
	0x03: CtrlC,
	0x04: CtrlD,
	0x05: End,
	0x08: Backspace,
	0x0c: CtrlL,
	0x16: CtrlV,
	0x7f: Backspace,
}

var sequences = []struct {
	sequence string
	code     Code
}{
	{sequence: "\x1b[13;2~", code: Newline},
	{sequence: "\x1b[27;2;13~", code: Newline},
	{sequence: "\x1b\r", code: Newline},
	{sequence: "\x1bOM", code: Enter},
	{sequence: "\x1b[Z", code: ShiftTab},
	{sequence: "\x1b[27;2;9~", code: ShiftTab},
	{sequence: "\x1b[1~", code: Home},
	{sequence: "\x1b[4~", code: End},
	{sequence: "\x1b[7~", code: Home},
	{sequence: "\x1b[8~", code: End},
	{sequence: "\x1b[3~", code: Delete},
	{sequence: "\x1b[5~", code: PageUp},
	{sequence: "\x1b[6~", code: PageDown},
	{sequence: "\x1b[1;3A", code: AltUp},
	{sequence: "\x1b[1;3B", code: AltDown},
	{sequence: "\x1b[A", code: Up},
	{sequence: "\x1b[B", code: Down},
	{sequence: "\x1b[C", code: Right},
	{sequence: "\x1b[D", code: Left},
	{sequence: "\x1b[H", code: Home},
	{sequence: "\x1b[F", code: End},
	{sequence: "\x1bOA", code: Up},
	{sequence: "\x1bOB", code: Down},
	{sequence: "\x1bOC", code: Right},
	{sequence: "\x1bOD", code: Left},
	{sequence: "\x1bOH", code: Home},
	{sequence: "\x1bOF", code: End},
}

func (d *decoder) feed(data []byte, final bool) []Event {
	d.buffer = append(d.buffer, data...)

	var events []Event
	for len(d.buffer) > 0 {
		next := d.next(final)
		if next.size == 0 {
			break
		}
		d.buffer = d.buffer[next.size:]

		last := len(events) - 1
		switch {
		case next.event == nil:
		case next.typed && last >= 0 && events[last].Code == Text:
			events[last].Text += next.event.Text
		default:
			events = append(events, *next.event)
		}
	}
	return events
}

func (d *decoder) next(final bool) match {
	first := d.buffer[0]
	switch code, control := controlCodes[first]; {
	case d.inPaste:
		return d.matchPaste(final)
	case first == '\x1b':
		return d.matchEscape(final)
	case control:
		return matched(1, Event{Code: code})
	default:
		return matchCharacter(d.buffer, final)
	}
}

func matchCharacter(buffer []byte, final bool) match {
	if !final && !utf8.FullRune(buffer) {
		return match{}
	}

	character, size := utf8.DecodeRune(buffer)
	switch {
	case character == 0, character == utf8.RuneError && size == 1:
		return matched(1, Event{Code: Failure, Err: ErrInvalidInput})
	case unicode.IsControl(character):
		return ignored(size)
	default:
		return match{size: size, typed: true, event: &Event{Code: Text, Text: string(character)}}
	}
}

func (d *decoder) matchPaste(final bool) match {
	end := bytes.Index(d.buffer, []byte(pasteEnd))
	switch {
	case end >= 0:
		d.appendPaste(d.buffer[:end])
		return match{size: end + len(pasteEnd), event: d.finishPaste()}
	case final:
		d.appendPaste(d.buffer)
		return match{size: len(d.buffer), event: d.finishPaste()}
	default:
		size := max(0, len(d.buffer)-len(pasteEnd)+1)
		d.appendPaste(d.buffer[:size])
		return ignored(size)
	}
}

func (d *decoder) appendPaste(content []byte) {
	if d.pasteTooLong {
		return
	}
	if len(d.paste)+len(content) > MaxPasteBytes {
		d.paste = nil
		d.pasteTooLong = true
		return
	}
	d.paste = append(d.paste, content...)
}

func (d *decoder) finishPaste() *Event {
	content, tooLong := d.paste, d.pasteTooLong
	d.inPaste, d.paste, d.pasteTooLong = false, nil, false

	switch {
	case tooLong:
		return &Event{Code: Failure, Err: ErrInputTooLong}
	case !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0:
		return &Event{Code: Failure, Err: ErrInvalidInput}
	case len(content) == 0:
		return nil
	default:
		return &Event{Code: Text, Text: string(content)}
	}
}

func (d *decoder) matchEscape(final bool) match {
	if bytes.HasPrefix(d.buffer, []byte(pasteStart)) {
		d.inPaste = true
		return ignored(len(pasteStart))
	}

	partial := bytes.HasPrefix([]byte(pasteStart), d.buffer)
	for _, matchSequence := range []func([]byte) match{matchSGRMouse, matchX10Mouse, matchKnownSequence, matchKittyKey} {
		next := matchSequence(d.buffer)
		if next.size > 0 {
			return next
		}
		partial = partial || next.partial
	}
	if partial && !final {
		return match{}
	}

	size := unknownSequenceSize(d.buffer)
	if size == 0 && final {
		size = 1
	}
	return ignored(size)
}

func matchKnownSequence(buffer []byte) match {
	partial := false
	for _, key := range sequences {
		if bytes.HasPrefix(buffer, []byte(key.sequence)) {
			return matched(len(key.sequence), Event{Code: key.code})
		}
		partial = partial || bytes.HasPrefix([]byte(key.sequence), buffer)
	}
	return match{partial: partial}
}

// unknownSequenceSize returns the size of an escape sequence that no matcher
// knows, or zero when its end has not been read.
func unknownSequenceSize(buffer []byte) int {
	if len(buffer) < 2 {
		return 0
	}
	if buffer[1] != '[' && buffer[1] != 'O' {
		return 1
	}
	return finalByteIndex(buffer, 2) + 1
}

// finalByteIndex finds the byte that ends a control sequence, or returns -1.
func finalByteIndex(buffer []byte, start int) int {
	for index := start; index < len(buffer); index++ {
		if buffer[index] >= 0x40 && buffer[index] <= 0x7e {
			return index
		}
	}
	return -1
}
