package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"syscall"
)

const (
	helperArgument = "sandbox-helper"
	helperNetwork  = "network"
	helperOffline  = "offline"
	helperCommand  = "--"
	helperFailure  = 126

	setNoNewPrivileges = 38
)

// Python's multiprocessing locks are files in /dev/shm.
var systemFolders = []string{"/dev/shm"}

// confine starts this program again, which limits itself and then becomes the
// command. The limits cannot be lifted, so eul cannot apply them to itself.
func confine(ctx context.Context, arguments []string, path string, access AccessRequest) *exec.Cmd {
	network := helperOffline
	if access.Network {
		network = helperNetwork
	}
	options := slices.Concat([]string{helperArgument, network}, access.Write, []string{helperCommand, path}, arguments[1:])
	return exec.CommandContext(ctx, "/proc/self/exe", options...)
}

// RunHelper becomes a sandboxed command when this process was started for one.
// Programs that run commands with a Policy must call it before anything else.
func RunHelper() {
	if len(os.Args) < 2 || os.Args[1] != helperArgument {
		return
	}

	err := runHelper(os.Args[2:])
	fmt.Fprintf(os.Stderr, "eul: cannot sandbox this command: %v\nOnly the user can turn the sandbox off, by starting eul with --no-sandbox.\n", err)
	os.Exit(helperFailure)
}

func runHelper(arguments []string) error {
	end := slices.Index(arguments, helperCommand)
	if end < 1 || end == len(arguments)-1 {
		return errors.New("missing command")
	}
	network, writable, command := arguments[0] == helperNetwork, arguments[1:end], arguments[end+1:]

	// The limits apply to one thread, and only the thread that starts the
	// command passes them on.
	runtime.LockOSThread()
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, setNoNewPrivileges, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("no_new_privs: %w", errno)
	}
	if err := restrictFiles(writable); err != nil {
		return fmt.Errorf("landlock: %w", err)
	}
	if err := restrictSockets(network); err != nil {
		return fmt.Errorf("seccomp: %w", err)
	}
	return syscall.Exec(command[0], command, os.Environ())
}
