package sandbox

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	setSeccomp    = 22
	seccompFilter = 2
	seccompAllow  = 0x7fff0000
	seccompDeny   = 0x00050000 | uint32(syscall.EACCES)

	// Offsets in the data that a filter sees for each system call.
	seccompCall          = 0
	seccompArchitecture  = 4
	seccompFirstArgument = 16

	filterLoad           = 0x20
	filterIfEqual        = 0x15
	filterIfAtLeast      = 0x35
	filterReturn         = 0x06
	ioUringSetup         = 425
	firstX32Call         = 0x40000000
	auditArchitectureX86 = 0xc000003e
	auditArchitectureARM = 0xc00000b7
)

var auditArchitectures = map[string]uint32{"amd64": auditArchitectureX86, "arm64": auditArchitectureARM}

type filterInstruction struct {
	code        uint16
	skipIfTrue  uint8
	skipIfFalse uint8
	value       uint32
}

type filterProgram struct {
	length       uint16
	instructions *filterInstruction
}

// restrictSockets allows internet sockets only with network access, and Unix
// sockets never: services such as Docker would run commands without limits.
// It also denies the ways around the filter, which are io_uring and the calls
// of other architectures.
func restrictSockets(network bool) error {
	architecture, known := auditArchitectures[runtime.GOARCH]
	if !known {
		return errors.New("unsupported architecture " + runtime.GOARCH)
	}
	families := []uint32{syscall.AF_NETLINK}
	if network {
		families = append(families, syscall.AF_INET, syscall.AF_INET6)
	}

	instructions := []filterInstruction{
		{filterLoad, 0, 0, seccompArchitecture},
		{filterIfEqual, 1, 0, architecture},
		{filterReturn, 0, 0, seccompDeny},
		{filterLoad, 0, 0, seccompCall},
		{filterIfAtLeast, 0, 1, firstX32Call},
		{filterReturn, 0, 0, seccompDeny},
		{filterIfEqual, 0, 1, ioUringSetup},
		{filterReturn, 0, 0, seccompDeny},
		{filterIfEqual, 1, 0, syscall.SYS_SOCKET},
		{filterReturn, 0, 0, seccompAllow},
		{filterLoad, 0, 0, seccompFirstArgument},
	}
	for _, family := range families {
		instructions = append(instructions,
			filterInstruction{filterIfEqual, 0, 1, family},
			filterInstruction{filterReturn, 0, 0, seccompAllow},
		)
	}
	instructions = append(instructions, filterInstruction{filterReturn, 0, 0, seccompDeny})

	program := filterProgram{uint16(len(instructions)), &instructions[0]}
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setSeccomp, seccompFilter, uintptr(unsafe.Pointer(&program))); errno != 0 {
		return errno
	}
	return nil
}
