package tool

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

func resolvedFolder(t *testing.T) string {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestBashRunsWithRequestedAccess(t *testing.T) {
	project, outside := resolvedFolder(t), resolvedFolder(t)
	bash := newTestBash(project)
	arguments := map[string]any{"command": "echo new > " + filepath.Join(outside, "file")}

	if result := executeJSON(t, bash, arguments); !result.IsError {
		t.Fatalf("result without access = %+v", result)
	}
	arguments["write"] = []string{outside}
	if result := executeJSON(t, bash, arguments); result.IsError || mustReadFile(t, filepath.Join(outside, "file")) != "new\n" {
		t.Fatalf("result with access = %+v", result)
	}
}

func TestFileChangesOutsideSandboxNeedApproval(t *testing.T) {
	for _, test := range []struct {
		name   string
		create func(string, sandbox.Policy) agent.Tool
		args   map[string]any
	}{
		{name: "write", create: NewWrite, args: map[string]any{"content": "new"}},
		{name: "edit", create: NewEdit, args: map[string]any{"old_text": "old", "new_text": "new"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			project, outside := resolvedFolder(t), resolvedFolder(t)
			file := filepath.Join(outside, "file")
			mustWriteFile(t, file, "old", 0o600)
			if err := os.Symlink(outside, filepath.Join(project, "link")); err != nil {
				t.Fatal(err)
			}

			var requests []sandbox.AccessRequest
			var answer error
			policy := sandbox.Policy{Writable: []string{project}, Authorizer: func(_ context.Context, request sandbox.AccessRequest) error {
				requests = append(requests, request)
				return answer
			}}
			tool := test.create(project, policy)

			answer = os.ErrPermission
			test.args["path"] = "link/file"
			if result := executeJSON(t, tool, test.args); !result.IsError || mustReadFile(t, file) != "old" {
				t.Fatalf("denied change = %+v, content = %q", result, mustReadFile(t, file))
			}
			answer = nil
			if result := executeJSON(t, tool, test.args); result.IsError || mustReadFile(t, file) != "new" {
				t.Fatalf("approved change = %+v, content = %q", result, mustReadFile(t, file))
			}
			for _, request := range requests {
				if request.Subject != file || !slices.Equal(request.Write, []string{outside}) || request.Network || request.Unsandboxed {
					t.Fatalf("request = %+v", request)
				}
			}
			if len(requests) != 2 {
				t.Fatalf("requests = %+v", requests)
			}
		})
	}
}

func TestFileChangesInsideSandboxDoNotAsk(t *testing.T) {
	project := resolvedFolder(t)
	policy := sandbox.Policy{Writable: []string{project}, Authorizer: func(_ context.Context, request sandbox.AccessRequest) error {
		t.Errorf("request = %+v", request)
		return nil
	}}

	if result := executeJSON(t, NewWrite(project, policy), map[string]any{"path": "new/file", "content": "old"}); result.IsError {
		t.Fatalf("write = %+v", result)
	}
	if result := executeJSON(t, NewEdit(project, policy), map[string]any{"path": "new/file", "old_text": "old", "new_text": "new"}); result.IsError {
		t.Fatalf("edit = %+v", result)
	}
	if content := mustReadFile(t, filepath.Join(project, "new", "file")); content != "new" {
		t.Fatalf("content = %q", content)
	}
}

func TestInvalidFileChangesDoNotAsk(t *testing.T) {
	project, outside := resolvedFolder(t), resolvedFolder(t)
	policy := sandbox.Policy{Writable: []string{project}, Authorizer: func(_ context.Context, request sandbox.AccessRequest) error {
		t.Errorf("request = %+v", request)
		return nil
	}}

	if result := executeJSON(t, NewWrite(project, policy), map[string]any{"path": outside, "content": "new"}); !result.IsError {
		t.Fatalf("write to folder = %+v", result)
	}
	if result := executeJSON(t, NewEdit(project, policy), map[string]any{"path": filepath.Join(outside, "new", "file"), "old_text": "old", "new_text": "new"}); !result.IsError {
		t.Fatalf("edit of missing file = %+v", result)
	}
}

func TestWriteLeavesHardLinkedFileAlone(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	original := filepath.Join(outside, "file")
	mustWriteFile(t, original, "old", 0o640)
	if err := os.Link(original, filepath.Join(project, "file")); err != nil {
		t.Fatal(err)
	}

	write := NewWrite(project, sandbox.Policy{Unrestricted: true})
	if result := executeJSON(t, write, map[string]any{"path": "file", "content": "new"}); result.IsError {
		t.Fatalf("write = %+v", result)
	}
	if linked, content := mustReadFile(t, original), mustReadFile(t, filepath.Join(project, "file")); linked != "old" || content != "new" {
		t.Fatalf("linked file = %q, written file = %q", linked, content)
	}
}
