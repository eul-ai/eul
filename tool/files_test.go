package tool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
)

func testRun(arguments string) agent.ToolRun {
	return agent.ToolRun{
		Arguments: json.RawMessage(arguments),
		Update:    func(agent.ToolPresentation) {},
	}
}

func TestCoreToolDefinitionsUseStrictSchemas(t *testing.T) {
	cwd := t.TempDir()
	readTool := NewRead(cwd)
	writeTool := NewWrite(cwd)
	editTool := NewEdit(cwd)
	bashTool := NewBash(cwd, nil)

	tests := []struct {
		tool       agent.Tool
		required   []string
		properties map[string]any
	}{
		{tool: readTool, required: []string{"path", "offset", "limit"}, properties: map[string]any{"path": "string", "offset": []any{"integer", "null"}, "limit": []any{"integer", "null"}}},
		{tool: writeTool, required: []string{"path", "content"}, properties: map[string]any{"path": "string", "content": "string"}},
		{tool: editTool, required: []string{"path", "old_text", "new_text", "all"}, properties: map[string]any{"path": "string", "old_text": "string", "new_text": "string", "all": "boolean"}},
		{tool: bashTool, required: []string{"command", "timeout", "network"}, properties: map[string]any{"command": "string", "timeout": []any{"integer", "null"}, "network": "boolean"}},
	}
	for _, test := range tests {
		definition := test.tool.Definition()
		t.Run(definition.Name, func(t *testing.T) {
			schema := decodeSchema(t, definition.Parameters)
			if schema.Type != "object" {
				t.Fatalf("schema type = %q", schema.Type)
			}
			if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
				t.Fatal("schema does not reject additional properties")
			}
			if !slices.Equal(schema.Required, test.required) {
				t.Fatalf("required fields = %v, want %v", schema.Required, test.required)
			}
			if len(schema.Properties) != len(test.properties) {
				t.Fatalf("properties = %v, want %v", schema.Properties, test.properties)
			}
			for name, want := range test.properties {
				property, exists := schema.Properties[name]
				if !exists {
					t.Fatalf("missing property %q", name)
				}
				if !reflect.DeepEqual(property.Type, want) {
					t.Fatalf("property %q type = %v, want %v", name, property.Type, want)
				}
			}
		})
	}
}

type failingReader struct {
	err error
}

func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestFileToolPresentationArguments(t *testing.T) {
	raw := `{"path":"demo.go"}`
	presentations := []agent.ToolPresentation{
		NewRead(t.TempDir()).Presentation(raw),
		NewWrite(t.TempDir()).Presentation(raw),
		NewEdit(t.TempDir()).Presentation(raw),
		bashPresentation("go test ./...", defaultBashTimeout),
	}
	wantArguments := []string{"demo.go", "demo.go", "demo.go", `"go test ./..."`}
	for index, presentation := range presentations {
		if presentation.Arguments != wantArguments[index] {
			t.Fatalf("presentation %d = %+v", index, presentation)
		}
	}
}

func TestBashPresentationShowsTimeout(t *testing.T) {
	bashTool := NewBash(t.TempDir(), nil)

	defaultPresentation := bashTool.Presentation(`{"command":"sleep 1","timeout":null}`)
	if defaultPresentation.Timeout != defaultBashTimeout {
		t.Fatalf("default presentation = %+v", defaultPresentation)
	}

	customPresentation := bashTool.Presentation(`{"command":"sleep 1","timeout":30}`)
	if customPresentation.Timeout != 30*time.Second {
		t.Fatalf("custom presentation = %+v", customPresentation)
	}
}

func TestFilesystemToolsHonorPreCanceledContext(t *testing.T) {
	cwd := t.TempDir()
	readTool := NewRead(cwd)
	writeTool := NewWrite(cwd)
	editTool := NewEdit(cwd)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	calls := []struct {
		tool agent.Tool
		args string
	}{
		{readTool, `{"path":"missing"}`},
		{writeTool, `{"path":"file","content":"content"}`},
		{editTool, `{"path":"file","old_text":"old","new_text":"new","all":false}`},
	}
	for _, call := range calls {
		_, err := call.tool.Execute(ctx, testRun(call.args))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("%s cancellation error = %v", call.tool.Definition().Name, err)
		}
	}
	if entries, err := os.ReadDir(cwd); err != nil || len(entries) != 0 {
		t.Fatalf("canceled filesystem tools changed cwd: entries=%v err=%v", entries, err)
	}
}

func executeJSON(t *testing.T, current agent.Tool, arguments any) agent.ToolResult {
	t.Helper()
	encoded, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}

	result, err := current.Execute(context.Background(), testRun(string(encoded)))
	if err != nil {
		t.Fatalf("%s.Execute() error = %v", current.Definition().Name, err)
	}
	return result
}

type cancelAfterChecksContext struct {
	checks      int
	cancelAfter int
}

func (c *cancelAfterChecksContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAfterChecksContext) Done() <-chan struct{}       { return nil }
func (c *cancelAfterChecksContext) Value(any) any               { return nil }
func (c *cancelAfterChecksContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAfter {
		return context.Canceled
	}
	return nil
}

func mustWriteFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}
