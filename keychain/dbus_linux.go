//go:build linux

package keychain

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

const (
	busName      = "org.freedesktop.DBus"
	busPath      = "/org/freedesktop/DBus"
	errorNoOwner = busName + ".Error.ServiceUnknown"
)

// bus is a connection to the D-Bus session bus, on which one call is made at a
// time.
type bus struct {
	conn    net.Conn
	reader  *bufio.Reader
	serial  uint32
	signals []message
	release func() bool
}

type call struct {
	destination string
	path        string
	iface       string
	member      string
	signature   string
	body        encoder
}

func connect(ctx context.Context) (*bus, error) {
	path, err := sessionBusPath(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("keychain: connect to the session bus: %w", err)
	}
	return newBus(ctx, conn)
}

func sessionBusPath(addresses string) (string, error) {
	for address := range strings.SplitSeq(addresses, ";") {
		options, _ := strings.CutPrefix(address, "unix:")
		for option := range strings.SplitSeq(options, ",") {
			if path, ok := strings.CutPrefix(option, "path="); ok {
				return path, nil
			}
		}
	}
	return "", errors.New("keychain: no keyring is available without a desktop session")
}

func newBus(ctx context.Context, conn net.Conn) (*bus, error) {
	bus := &bus{
		conn:    conn,
		reader:  bufio.NewReader(conn),
		release: context.AfterFunc(ctx, func() { conn.Close() }),
	}
	if err := bus.authenticate(); err != nil {
		bus.close()
		return nil, fmt.Errorf("keychain: authenticate to the session bus: %w", err)
	}
	return bus, nil
}

func (bus *bus) close() {
	bus.release()
	bus.conn.Close()
}

func (bus *bus) authenticate() error {
	if _, err := fmt.Fprintf(bus.conn, "\x00AUTH EXTERNAL %x\r\n", fmt.Sprint(os.Getuid())); err != nil {
		return err
	}
	answer, err := bus.reader.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.HasPrefix(answer, "OK ") {
		return errors.New("rejected")
	}

	if _, err := io.WriteString(bus.conn, "BEGIN\r\n"); err != nil {
		return err
	}
	_, err = bus.call(call{busName, busPath, busName, "Hello", "", nil})
	return err
}

// follow subscribes to the signals of an interface.
func (bus *bus) follow(iface string) error {
	var rule encoder
	rule.string("type='signal',interface='" + iface + "'")
	_, err := bus.call(call{busName, busPath, busName, "AddMatch", "s", rule})
	return err
}

func (bus *bus) call(call call) (*decoder, error) {
	bus.serial++
	request := message{kind: messageCall, serial: bus.serial, body: decoder{data: call.body}, fields: map[byte]string{
		fieldPath:        call.path,
		fieldInterface:   call.iface,
		fieldMember:      call.member,
		fieldDestination: call.destination,
		fieldSignature:   call.signature,
	}}
	if _, err := bus.conn.Write(request.encode()); err != nil {
		return nil, fmt.Errorf("keychain: %s: %w", call.member, err)
	}

	for {
		received, err := readMessage(bus.reader)
		switch {
		case err != nil:
			return nil, fmt.Errorf("keychain: %s: %w", call.member, err)
		case received.kind == messageSignal:
			bus.signals = append(bus.signals, received)
		case received.replyTo != bus.serial:
		case received.fields[fieldErrorName] == errorNoOwner:
			return nil, errors.New("keychain: no keyring is running")
		case received.kind == messageError:
			return nil, fmt.Errorf("keychain: %s: %s", call.member, received.fields[fieldErrorName])
		default:
			return &received.body, nil
		}
	}
}

// signal waits for a signal, which may have arrived during an earlier call.
func (bus *bus) signal(path, member string) (*decoder, error) {
	for {
		for _, received := range bus.signals {
			if received.fields[fieldPath] == path && received.fields[fieldMember] == member {
				return &received.body, nil
			}
		}

		received, err := readMessage(bus.reader)
		if err != nil {
			return nil, fmt.Errorf("keychain: wait for %s: %w", member, err)
		}
		bus.signals = []message{received}
	}
}
