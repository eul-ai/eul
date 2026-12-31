package sandbox

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const listenArgument = "listen-unix"

func TestMain(m *testing.M) {
	RunHelper()
	if len(os.Args) == 3 && os.Args[1] == listenArgument {
		if _, err := net.Listen("unix", os.Args[2]); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func testFolder(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func runScript(t *testing.T, policy Policy, script string, access AccessRequest) (string, error) {
	t.Helper()
	command := policy.Command(context.Background(), script, access)
	command.Dir = policy.Writable[0]
	output, err := command.CombinedOutput()
	return string(output), err
}

func TestCommandChangesOnlyWritableFolders(t *testing.T) {
	for _, test := range []struct {
		name    string
		script  string
		allowed bool
	}{
		{name: "project file", script: `echo new > file && mkdir folder && mv file folder/file`, allowed: true},
		{name: "null device", script: `echo new > /dev/null`, allowed: true},
		{name: "standard error", script: `echo new > /dev/stderr`, allowed: true},
		{name: "approved folder", script: `echo new > "$APPROVED/file"`, allowed: true},
		{name: "read outside", script: `cat "$OUTSIDE/file"`, allowed: true},
		{name: "overwrite", script: `echo new > "$OUTSIDE/file"`},
		{name: "create", script: `echo new > "$OUTSIDE/created"`},
		{name: "remove", script: `rm -f "$OUTSIDE/file"`},
		{name: "through symlink", script: `ln -s "$OUTSIDE/file" link && echo new > link`},
		{name: "through hard link", script: `ln "$OUTSIDE/file" link && echo new > link`},
		{name: "move in", script: `mv "$OUTSIDE/file" moved`},
	} {
		t.Run(test.name, func(t *testing.T) {
			project, approved, outside := testFolder(t), testFolder(t), testFolder(t)
			t.Setenv("APPROVED", approved)
			t.Setenv("OUTSIDE", outside)
			file := filepath.Join(outside, "file")
			if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}

			policy := Policy{Writable: []string{project}}
			output, err := runScript(t, policy, test.script, AccessRequest{Write: []string{project, approved}})
			if allowed := err == nil; allowed != test.allowed {
				t.Fatalf("allowed = %t, output = %q", allowed, output)
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 {
				t.Fatalf("outside entries = %v, error = %v", entries, err)
			}
			if content, err := os.ReadFile(file); err != nil || string(content) != "original" {
				t.Fatalf("outside file = %q, error = %v", content, err)
			}
		})
	}
}

func TestCommandCannotReachOtherProcesses(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROBE", executable)

	for name, script := range map[string]string{
		"signal":      "kill -0 " + strconv.Itoa(os.Getpid()),
		"Unix socket": `"$PROBE" ` + listenArgument + ` socket`,
	} {
		t.Run(name, func(t *testing.T) {
			project := testFolder(t)
			policy := Policy{Writable: []string{project}}
			if _, err := runScript(t, policy, script, AccessRequest{Unsandboxed: true}); err != nil {
				t.Skip("unavailable to this test")
			}
			os.Remove(filepath.Join(project, "socket"))
			if output, err := runScript(t, policy, script, AccessRequest{Network: true, Write: policy.Writable}); err == nil {
				t.Fatalf("output = %q", output)
			}
		})
	}
}

func TestCommandCanSignalItsChildren(t *testing.T) {
	policy := Policy{Writable: []string{testFolder(t)}}
	if output, err := runScript(t, policy, "sleep 60 & kill $!", AccessRequest{Write: policy.Writable}); err != nil {
		t.Fatalf("error = %v, output = %q", err, output)
	}
}

func TestCommandUsesOwnCacheOnlyInSandbox(t *testing.T) {
	project := testFolder(t)
	t.Setenv("XDG_CACHE_HOME", "/user/cache")
	t.Setenv("GOCACHE", "/user/go")
	policy := Policy{Writable: []string{project}, Cache: "/own"}
	const script = `echo "$XDG_CACHE_HOME $GOCACHE"`

	output, err := runScript(t, policy, script, AccessRequest{Write: policy.Writable})
	if err != nil || strings.TrimSpace(output) != "/own /own/go-build" {
		t.Fatalf("sandboxed output = %q, error = %v", output, err)
	}
	output, err = runScript(t, policy, script, AccessRequest{Unsandboxed: true})
	if err != nil || strings.TrimSpace(output) != "/user/cache /user/go" {
		t.Fatalf("unsandboxed output = %q, error = %v", output, err)
	}
}
