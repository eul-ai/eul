//go:build linux

package keychain

import (
	"context"
	"errors"
)

const (
	secretService = "org.freedesktop.secrets"

	servicePath       = "/org/freedesktop/secrets"
	defaultCollection = servicePath + "/aliases/default"
	noPrompt          = "/"

	serviceInterface    = "org.freedesktop.Secret.Service"
	collectionInterface = "org.freedesktop.Secret.Collection"
	itemInterface       = "org.freedesktop.Secret.Item"
	promptInterface     = "org.freedesktop.Secret.Prompt"
)

// keyring is a session with the Secret Service, which GNOME Keyring, KWallet and
// KeePassXC provide.
type keyring struct {
	bus     *bus
	session string
}

func (Keychain) Get(ctx context.Context, account string) (string, error) {
	bus, err := connect(ctx)
	if err != nil {
		return "", err
	}
	defer bus.close()

	keyring, err := openKeyring(bus)
	if err != nil {
		return "", err
	}
	return keyring.get(account)
}

func (Keychain) Set(ctx context.Context, account, secret string) error {
	bus, err := connect(ctx)
	if err != nil {
		return err
	}
	defer bus.close()

	keyring, err := openKeyring(bus)
	if err != nil {
		return err
	}
	return keyring.set(account, secret)
}

func openKeyring(bus *bus) (keyring, error) {
	if err := bus.follow(promptInterface); err != nil {
		return keyring{}, err
	}

	var body encoder
	body.string("plain")
	body.signature("s")
	body.string("")
	reply, err := bus.call(call{secretService, servicePath, serviceInterface, "OpenSession", "sv", body})
	if err != nil {
		return keyring{}, err
	}
	reply.signature()
	reply.string()
	return keyring{bus: bus, session: reply.string()}, reply.err
}

func (k keyring) get(account string) (string, error) {
	var query encoder
	query.attributes(account)
	reply, err := k.bus.call(call{secretService, servicePath, serviceInterface, "SearchItems", "a{ss}", query})
	if err != nil {
		return "", err
	}

	items, locked := reply.strings(), reply.strings()
	switch {
	case reply.err != nil:
		return "", reply.err
	case len(items) == 0 && len(locked) == 0:
		return "", ErrNotFound
	case len(items) == 0:
		if err := k.unlock(locked[0]); err != nil {
			return "", err
		}
		items = locked
	}

	var session encoder
	session.string(k.session)
	reply, err = k.bus.call(call{secretService, items[0], itemInterface, "GetSecret", "o", session})
	if err != nil {
		return "", err
	}
	reply.align(8)
	reply.string()
	reply.bytes()
	return string(reply.bytes()), reply.err
}

func (k keyring) set(account, secret string) error {
	if err := k.unlock(defaultCollection); err != nil {
		return err
	}

	var body encoder
	body.array(8, func() {
		body.align(8)
		body.string(itemInterface + ".Label")
		body.signature("s")
		body.string(service + " " + account)
		body.align(8)
		body.string(itemInterface + ".Attributes")
		body.signature("a{ss}")
		body.attributes(account)
	})
	body.align(8)
	body.string(k.session)
	body.bytes(nil)
	body.bytes([]byte(secret))
	body.string("text/plain")
	const replace = 1
	body.uint32(replace)
	reply, err := k.bus.call(call{secretService, defaultCollection, collectionInterface, "CreateItem", "a{sv}(oayays)b", body})
	if err != nil {
		return err
	}
	reply.string()
	return k.prompt(reply.string())
}

func (k keyring) unlock(path string) error {
	var body encoder
	body.array(4, func() { body.string(path) })
	reply, err := k.bus.call(call{secretService, servicePath, serviceInterface, "Unlock", "ao", body})
	if err != nil {
		return err
	}
	reply.strings()
	return k.prompt(reply.string())
}

// prompt lets the desktop ask for the password of the keyring and waits for the
// answer.
func (k keyring) prompt(path string) error {
	if path == noPrompt {
		return nil
	}

	var window encoder
	window.string("")
	if _, err := k.bus.call(call{secretService, path, promptInterface, "Prompt", "s", window}); err != nil {
		return err
	}
	completed, err := k.bus.signal(path, "Completed")
	if err != nil {
		return err
	}
	if dismissed := completed.uint32() != 0; dismissed {
		return errors.New("keychain: the keyring was not unlocked")
	}
	return completed.err
}

func (e *encoder) attributes(account string) {
	e.array(8, func() {
		for _, attribute := range [][2]string{{"service", service}, {"account", account}} {
			e.align(8)
			e.string(attribute[0])
			e.string(attribute[1])
		}
	})
}
