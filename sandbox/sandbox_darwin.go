package sandbox

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Denying lsopen keeps commands from starting apps, which would run outside the
// sandbox.
const baseProfile = `(version 1)
(allow default)
(deny network*)
(deny lsopen)
(deny signal)
(allow signal (target same-sandbox))
(deny file-write*)
(allow file-write* (literal "/dev/null") (literal "/dev/stdout") (literal "/dev/stderr") (subpath "/dev/fd"))
`

const networkProfile = `(allow network-outbound (remote ip "*:*"))
(allow network-inbound (local ip "*:*"))
(allow network-bind (local ip "*:*"))
(allow network-outbound (literal "/private/var/run/mDNSResponder"))
`

var systemFolders []string

// RunHelper does nothing, because macOS has its own command for this.
func RunHelper() {}

func confine(ctx context.Context, arguments []string, path string, access AccessRequest) *exec.Cmd {
	var profile strings.Builder
	profile.WriteString(baseProfile)
	if access.Network {
		profile.WriteString(networkProfile)
	}

	var options []string
	for index, folder := range access.Write {
		name := fmt.Sprintf("WRITABLE%d", index)
		fmt.Fprintf(&profile, "(allow file-write* (subpath (param %q)))\n", name)
		options = append(options, "-D", name+"="+folder)
	}
	options = append(options, "-p", profile.String(), path)
	return exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(options, arguments[1:]...)...)
}
