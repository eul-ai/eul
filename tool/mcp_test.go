package tool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eul-ai/eul/mcp"
)

func TestMCPResult(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	var reply mcp.CallResult
	if err := json.Unmarshal([]byte(`{
		"content":[
			{"type":"text","text":"{\"a\":1, \"b\":2}"},
			{"type":"resource","resource":{"text":"notes","uri":"file:///../../notes"}},
			{"type":"image","data":"AP8=","mimeType":"image/png"},
			{"type":"audio","data":"YWJj","mimeType":"audio/mpeg"}
		],"structuredContent":{"b":2,"a":1},"isError":true
	}`), &reply); err != nil {
		t.Fatal(err)
	}
	result, err := mcpResult(reply)
	if err != nil || !result.IsError || strings.Count(result.Output, `"a"`) != 1 {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	paths, err := filepath.Glob(filepath.Join(os.TempDir(), "eul-mcp-*", "*"))
	if err != nil || len(paths) != 3 {
		t.Fatalf("files = %v, error = %v", paths, err)
	}
	for i, want := range []string{"notes", "\x00\xff", "abc"} {
		data, err := os.ReadFile(paths[i])
		if err != nil || string(data) != want || !strings.Contains(result.Output, paths[i]) {
			t.Errorf("file %s = %x, error = %v, output = %s", paths[i], data, err, result.Output)
		}
	}
}

func TestMCPStructuredResult(t *testing.T) {
	structured := json.RawMessage(`{"n":123}`)
	result, err := mcpResult(mcp.CallResult{StructuredContent: structured})
	if err != nil || result.IsError || result.Output != string(structured) {
		t.Fatalf("result = %+v, error = %v", result, err)
	}

	var reply mcp.CallResult
	if err := json.Unmarshal([]byte(`{"content":[{"type":"text","text":"{\"n\":9007199254740992}"}],"structuredContent":{"n":9007199254740993}}`), &reply); err != nil {
		t.Fatal(err)
	}
	result, err = mcpResult(reply)
	if err != nil || !strings.Contains(result.Output, "9007199254740992") || !strings.Contains(result.Output, "9007199254740993") {
		t.Fatalf("distinct integers: result = %+v, error = %v", result, err)
	}
}
