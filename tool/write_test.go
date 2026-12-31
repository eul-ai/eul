package tool

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/eul-ai/eul/sandbox"
)

func TestWriteCreatesParentsOverwritesAndPreservesMode(t *testing.T) {
	cwd := t.TempDir()
	writeTool := NewWrite(cwd, sandbox.Policy{Unrestricted: true})

	result := executeJSON(t, writeTool, map[string]any{"path": "nested/file.txt", "content": "first"})
	if result.IsError {
		t.Fatalf("initial write = %+v", result)
	}
	path := filepath.Join(cwd, "nested", "file.txt")
	if got := mustReadFile(t, path); got != "first" {
		t.Fatalf("written content = %q", got)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	result = executeJSON(t, writeTool, map[string]any{"path": "nested/file.txt", "content": ""})
	if result.IsError || mustReadFile(t, path) != "" {
		t.Fatalf("empty overwrite = %+v", result)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode after overwrite = %o", info.Mode().Perm())
	}
}

func TestWritePresentationCountsLinesWithoutWriting(t *testing.T) {
	cwd := t.TempDir()
	write := NewWrite(cwd, sandbox.Policy{Unrestricted: true})
	for content, want := range map[string]string{``: "0 lines", `one`: "1 line", `one\ntwo`: "2 lines", `one\ntwo\n`: "2 lines"} {
		presentation := write.Presentation(`{"path":"presented.txt","content":"` + content + `"}`)
		if presentation.Arguments != "presented.txt" || presentation.Outcome != want {
			t.Fatalf("presentation of %q = %+v, want %q", content, presentation, want)
		}
	}
	if _, err := os.Stat(filepath.Join(cwd, "presented.txt")); !os.IsNotExist(err) {
		t.Fatalf("presentation changed filesystem: %v", err)
	}
}

func TestWriteFollowsRegularSymlinkAndRejectsInvalidTargets(t *testing.T) {
	cwd := t.TempDir()
	mustWriteFile(t, filepath.Join(cwd, "target.txt"), "old", 0o640)
	if err := os.Symlink("target.txt", filepath.Join(cwd, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.txt", filepath.Join(cwd, "dangling.txt")); err != nil {
		t.Fatal(err)
	}
	writeTool := NewWrite(cwd, sandbox.Policy{Unrestricted: true})

	if result := executeJSON(t, writeTool, map[string]any{"path": "link.txt", "content": "new"}); result.IsError {
		t.Fatalf("symlink write = %+v", result)
	}
	if got := mustReadFile(t, filepath.Join(cwd, "target.txt")); got != "new" {
		t.Fatalf("symlink target = %q", got)
	}
	for _, args := range []map[string]any{
		{"path": "dangling.txt", "content": "no"},
		{"path": ".", "content": "no"},
		{"path": "missing-content.txt"},
	} {
		result := executeJSON(t, writeTool, args)
		if !result.IsError {
			t.Fatalf("invalid write succeeded: args=%v result=%+v", args, result)
		}
	}
	if _, err := os.Lstat(filepath.Join(cwd, "missing-content.txt")); !os.IsNotExist(err) {
		t.Fatalf("missing content changed filesystem: %v", err)
	}
}
