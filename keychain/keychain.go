// Package keychain keeps secrets in the keychain of the operating system.
package keychain

import "errors"

const service = "eul"

var ErrNotFound = errors.New("keychain: no secret is saved")

// Keychain names every secret by an account.
type Keychain struct{}
