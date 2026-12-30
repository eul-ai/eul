//go:build linux

package keychain

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

const (
	testItem   = "/org/freedesktop/secrets/collection/login/1"
	testPrompt = "/org/freedesktop/secrets/prompt/1"
)

// fakeKeyring is a session bus with a Secret Service that holds one secret.
type fakeKeyring struct {
	t         *testing.T
	conn      net.Conn
	account   string
	secret    string
	locked    bool
	dismisses bool
	missing   bool
	prompts   int
}

func (fake *fakeKeyring) open() keyring {
	fake.t.Helper()
	client, server := net.Pipe()
	fake.conn = server
	go fake.serve()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	fake.t.Cleanup(cancel)
	bus, err := newBus(ctx, client)
	if err != nil {
		fake.t.Fatal(err)
	}
	fake.t.Cleanup(bus.close)
	opened, err := openKeyring(bus)
	if err != nil {
		fake.t.Fatal(err)
	}
	return opened
}

func (fake *fakeKeyring) serve() {
	defer fake.conn.Close()
	reader := bufio.NewReader(fake.conn)
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, "\x00AUTH EXTERNAL ") {
		return
	}
	io.WriteString(fake.conn, "OK 0123\r\n")
	if line, err := reader.ReadString('\n'); err != nil || line != "BEGIN\r\n" {
		return
	}

	for {
		request, err := readMessage(reader)
		if err != nil {
			return
		}
		fake.conn.Write(fake.answer(request).encode())
	}
}

func (fake *fakeKeyring) answer(request message) message {
	reply := message{kind: messageReply, serial: 1, replyTo: request.serial, fields: map[byte]string{}}
	var body encoder
	switch member := request.fields[fieldMember]; member {
	case "Hello", "AddMatch":
	case "OpenSession":
		if fake.missing {
			reply.kind = messageError
			reply.fields[fieldErrorName] = errorNoOwner
			break
		}
		body.signature("s")
		body.string("")
		body.string("/session")
	case "SearchItems":
		var unlocked, locked []string
		query := request.body.attributes()
		switch {
		case query["service"] != service || query["account"] != fake.account:
		case fake.locked:
			locked = []string{testItem}
		default:
			unlocked = []string{testItem}
		}
		body.paths(unlocked)
		body.paths(locked)
	case "Unlock":
		body.paths(nil)
		body.string(fake.promptWhenLocked())
	case "Prompt":
		fake.prompts++
		fake.locked = fake.dismisses
		var result encoder
		result.uint32(map[bool]uint32{true: 1}[fake.dismisses])
		completed := message{kind: messageSignal, serial: 1, body: decoder{data: result}, fields: map[byte]string{
			fieldPath: testPrompt, fieldInterface: promptInterface, fieldMember: "Completed", fieldSignature: "b",
		}}
		fake.conn.Write(completed.encode())
	case "CreateItem":
		request.body.uint32()
		request.body.align(8)
		request.body.string()
		request.body.signature()
		request.body.string()
		request.body.align(8)
		request.body.string()
		request.body.signature()
		fake.account = request.body.attributes()["account"]
		request.body.align(8)
		request.body.string()
		request.body.bytes()
		fake.secret = string(request.body.bytes())
		body.string(testItem)
		body.string(noPrompt)
	case "GetSecret":
		body.string("/session")
		body.bytes(nil)
		body.bytes([]byte(fake.secret))
		body.string("text/plain")
	default:
		fake.t.Errorf("unexpected call %q", member)
	}
	reply.body = decoder{data: body}
	return reply
}

func (fake *fakeKeyring) promptWhenLocked() string {
	if fake.locked {
		return testPrompt
	}
	return noPrompt
}

func (e *encoder) paths(paths []string) {
	e.array(4, func() {
		for _, path := range paths {
			e.string(path)
		}
	})
}

func (d *decoder) attributes() map[string]string {
	size := int(d.uint32())
	d.align(8)
	attributes := make(map[string]string)
	for end := d.offset + size; d.offset < end && d.err == nil; {
		d.align(8)
		name := d.string()
		attributes[name] = d.string()
	}
	return attributes
}

func TestKeyringSavesAndReplacesSecret(t *testing.T) {
	keyring := (&fakeKeyring{t: t}).open()
	if _, err := keyring.get("openrouter"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get() error = %v, want ErrNotFound", err)
	}

	for _, secret := range []string{"first", "second \"quoted\" ✓"} {
		if err := keyring.set("openrouter", secret); err != nil {
			t.Fatal(err)
		}
		if got, err := keyring.get("openrouter"); err != nil || got != secret {
			t.Fatalf("get() = %q, %v, want %q", got, err, secret)
		}
	}
	if _, err := keyring.get("opencode-go"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get() of another account error = %v, want ErrNotFound", err)
	}
}

func TestKeyringPromptsWhenLocked(t *testing.T) {
	for _, test := range []struct {
		name string
		use  func(keyring) error
	}{
		{name: "get", use: func(k keyring) error { _, err := k.get("openrouter"); return err }},
		{name: "set", use: func(k keyring) error { return k.set("openrouter", "new") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeKeyring{t: t, account: "openrouter", secret: "secret", locked: true}
			keyring := fake.open()
			if err := test.use(keyring); err != nil || fake.prompts != 1 {
				t.Fatalf("error = %v, prompts = %d", err, fake.prompts)
			}

			dismissed := &fakeKeyring{t: t, account: "openrouter", secret: "secret", locked: true, dismisses: true}
			if err := test.use(dismissed.open()); err == nil || dismissed.secret != "secret" {
				t.Fatalf("dismissed prompt error = %v, secret = %q", err, dismissed.secret)
			}
		})
	}
}

func TestOpenKeyringReportsMissingService(t *testing.T) {
	client, server := net.Pipe()
	fake := &fakeKeyring{t: t, conn: server, missing: true}
	go fake.serve()
	bus, err := newBus(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.close()
	if _, err := openKeyring(bus); err == nil {
		t.Fatal("openKeyring() succeeded without a keyring")
	}
}

func TestCancelingEndsCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	client, server := net.Pipe()
	go func() {
		reader := bufio.NewReader(server)
		_, _ = reader.ReadString('\n')
		cancel()
	}()
	if _, err := newBus(ctx, client); err == nil {
		t.Fatal("newBus() succeeded after its context was canceled")
	}
}

func TestSessionBusPath(t *testing.T) {
	for addresses, want := range map[string]string{
		"unix:path=/run/user/1000/bus":                "/run/user/1000/bus",
		"unix:guid=12,path=/tmp/dbus":                 "/tmp/dbus",
		"tcp:host=localhost,port=1;unix:path=/second": "/second",
		"": "",
	} {
		if got, err := sessionBusPath(addresses); got != want || (err != nil) != (want == "") {
			t.Errorf("sessionBusPath(%q) = %q, %v", addresses, got, err)
		}
	}
}

func TestReadMessageRejectsTruncatedFields(t *testing.T) {
	encoded := message{kind: messageCall, serial: 1, fields: map[byte]string{fieldMember: "Hello"}}.encode()
	encoded[prefixSize+4] = 0xff
	if _, err := readMessage(strings.NewReader(string(encoded))); err == nil {
		t.Fatal("readMessage() accepted a field beyond the message")
	}
}
