package sandbox

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestCommandDoesNotRunWithoutLimits(t *testing.T) {
	project := testFolder(t)
	policy := Policy{Writable: []string{project}}
	output, err := runScript(t, policy, "echo started", AccessRequest{Write: []string{project + "/missing"}})

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != helperFailure || strings.Contains(output, "started") {
		t.Fatalf("output = %q, error = %v", output, err)
	}
}

func TestInternetSocketsNeedNetworkAccess(t *testing.T) {
	project := testFolder(t)
	policy := Policy{Writable: []string{project}}
	const script = `exec 3<>/dev/udp/127.0.0.1/9`
	if _, err := runScript(t, policy, script, AccessRequest{Unsandboxed: true}); err != nil {
		t.Skip("internet sockets are unavailable to this test")
	}

	if output, err := runScript(t, policy, script, AccessRequest{Write: policy.Writable}); err == nil {
		t.Fatalf("offline output = %q, error = %v", output, err)
	}
	if output, err := runScript(t, policy, script, AccessRequest{Network: true, Write: policy.Writable}); err != nil {
		t.Fatalf("network output = %q, error = %v", output, err)
	}
}
