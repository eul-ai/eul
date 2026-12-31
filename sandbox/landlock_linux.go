package sandbox

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	landlockCreateRuleset = 444
	landlockAddRule       = 445
	landlockRestrictSelf  = 446

	landlockPathRule    = 1
	landlockWriteFile   = 1 << 1
	landlockWriteFolder = 0x7ff2      // write, truncate, create, remove, link and rename
	landlockScopes      = 1<<0 | 1<<1 // abstract Unix sockets and signals
)

// restrictFiles allows changes only in the writable folders, and signals only to
// processes with the same limits.
func restrictFiles(writable []string) error {
	attributes := [3]uint64{landlockWriteFolder, 0, landlockScopes}
	ruleset, _, errno := syscall.RawSyscall(landlockCreateRuleset, uintptr(unsafe.Pointer(&attributes)), unsafe.Sizeof(attributes), 0)
	if errno != 0 {
		return errno
	}

	for _, folder := range writable {
		if err := allowWrites(ruleset, folder, landlockWriteFolder); err != nil {
			return err
		}
	}
	if err := allowWrites(ruleset, os.DevNull, landlockWriteFile); err != nil {
		return err
	}

	if _, _, errno := syscall.RawSyscall(landlockRestrictSelf, ruleset, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

func allowWrites(ruleset uintptr, path string, access uint64) error {
	const openPath = 0x200000
	target, err := syscall.Open(path, openPath|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer syscall.Close(target)

	var rule [12]byte
	binary.NativeEndian.PutUint64(rule[:], access)
	binary.NativeEndian.PutUint32(rule[8:], uint32(target))
	if _, _, errno := syscall.RawSyscall6(landlockAddRule, ruleset, landlockPathRule, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("%s: %w", path, errno)
	}
	return nil
}
