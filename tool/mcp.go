package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/mcp"
	"github.com/eul-ai/eul/sandbox"
)

func NewMCP(name string, remote mcp.Tool, policy sandbox.Policy, review bool, autoMode func() bool) agent.Tool {
	return spec[json.RawMessage]{
		definition: agent.ToolDefinition{
			Name:        name,
			Description: remote.Description,
			Parameters:  remote.InputSchema,
			NonStrict:   true,
		},
		present: func(args json.RawMessage) agent.ToolPresentation {
			return agent.ToolPresentation{Arguments: string(args)}
		},
		run: func(ctx context.Context, args json.RawMessage, _ agent.ToolRun) (agent.ToolResult, error) {
			if review || !autoMode() {
				_, err := policy.Authorize(ctx, sandbox.AccessRequest{
					Subject: fmt.Sprintf("%s at %s %s", name, remote.Endpoint(), args),
					Network: true,
				})
				if err != nil {
					return agent.ToolResult{}, err
				}
			}

			reply, err := remote.Call(ctx, args)
			if err != nil {
				return errorResult(name, err), nil
			}
			return mcpResult(reply)
		},
	}
}

func mcpResult(reply mcp.CallResult) (agent.ToolResult, error) {
	var files, text []string
	var directory string
	structured := reply.StructuredContent
	var decoded any
	for _, block := range reply.Content {
		var label string
		var data []byte
		switch block.Type {
		case "text":
			text = append(text, block.Text)
			if structured != nil && json.Valid([]byte(block.Text)) {
				if decoded == nil {
					decoded = decodeJSON(structured)
				}
				if reflect.DeepEqual(decodeJSON([]byte(block.Text)), decoded) {
					structured = nil
				}
			}
			continue
		case "resource_link":
			text = append(text, block.URI)
			continue
		case "resource":
			label = block.Resource.URI
			data = block.Resource.Blob
			if block.Resource.Text != nil {
				data = []byte(*block.Resource.Text)
			}
		case "image", "audio":
			label = block.MimeType
			data = block.Data
		default:
			return agent.ToolResult{}, fmt.Errorf("unsupported MCP content type %q", block.Type)
		}

		if data == nil {
			return agent.ToolResult{}, errors.New("missing MCP file content")
		}
		if directory == "" {
			var err error
			directory, err = os.MkdirTemp("", "eul-mcp-*")
			if err != nil {
				return agent.ToolResult{}, err
			}
		}
		path := filepath.Join(directory, fmt.Sprintf("file-%d", len(files)+1))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return agent.ToolResult{}, err
		}
		files = append(files, fmt.Sprintf("%s: %s", label, path))
	}
	if structured != nil {
		text = append(text, string(structured))
	}
	output := strings.Join(append(files, text...), "\n")
	return agent.ToolResult{Output: bound(output, "", false), IsError: reply.IsError}, nil
}

func decodeJSON(raw []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	_ = decoder.Decode(&value)
	return value
}
