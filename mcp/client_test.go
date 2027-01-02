package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return f(req)
}

func reply(mediaType, body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {mediaType}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestListAndCall(t *testing.T) {
	const endpoint = "https://example.test/mcp"
	const args = `{"options":{"limit":-4,"region":"east"},"all":false}`
	var step int
	source := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		step++
		var message struct {
			JSONRPC string
			ID      int
			Method  string
			Params  struct {
				Meta      map[string]json.RawMessage `json:"_meta"`
				Cursor    string
				Name      string
				Arguments json.RawMessage
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&message); err != nil {
			t.Fatal(err)
		}
		p := message.Params
		h := req.Header
		if req.Method != "POST" || req.URL.String() != endpoint || h.Get("Content-Type") != "application/json" || h.Get("Accept") != "application/json, text/event-stream" {
			t.Fatalf("request = %v", req)
		}
		if message.JSONRPC != "2.0" || message.ID != step || h.Get("Mcp-Method") != message.Method || h.Get("MCP-Protocol-Version") != version {
			t.Fatalf("message = %+v, headers = %v", message, h)
		}
		if string(p.Meta["io.modelcontextprotocol/protocolVersion"]) != `"2026-07-28"` || string(p.Meta["io.modelcontextprotocol/clientCapabilities"]) != "{}" || !strings.Contains(string(p.Meta["io.modelcontextprotocol/clientInfo"]), `"eul"`) {
			t.Fatalf("metadata = %s", p.Meta)
		}
		switch step {
		case 1:
			if message.Method != "tools/list" || p.Cursor != "" || h.Get("Mcp-Name") != "" {
				t.Fatalf("unexpected list: %+v", message)
			}
			return reply("application/json; charset=utf-8", `{"jsonrpc":"2.0","id":1,"result":{"tools":[
				{"name":"skip","inputSchema":{"type":"object","properties":{"arg":{"type":"number","x-mcp-header":"Arg"}}}},
				{"name":"noargs","inputSchema":{"type":"object"}}],"nextCursor":"second"}}`), nil
		case 2:
			if message.Method != "tools/list" || p.Cursor != "second" {
				t.Fatalf("second page: %+v", message)
			}
			return reply("application/json", `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"fetch","inputSchema":{"type":"object","properties":{
				"options":{"type":"object","properties":{"limit":{"type":"integer","x-mcp-header":"Count"},"region":{"type":"string","x-mcp-header":"Location"}}},
				"all":{"type":"boolean","x-mcp-header":"All"}}}}]}}`), nil
		case 3:
			if message.Method != "tools/call" || p.Name != "fetch" || string(p.Arguments) != args || h.Get("Mcp-Name") != p.Name || h.Get("Mcp-Param-Count") != "-4" || h.Get("Mcp-Param-Location") != "east" || h.Get("Mcp-Param-All") != "false" {
				t.Fatalf("call = %+v, headers = %v", message, h)
			}
			if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) > 2*time.Minute || time.Until(deadline) < time.Minute {
				t.Fatalf("call deadline = %v", deadline)
			}
			return reply("text/event-stream; charset=utf-8", `data: {"jsonrpc":"2.0","method":"notifications/progress"}

data: {"jsonrpc":"2.0","id":99,"result":{}}

event: message
data: {"jsonrpc":"2.0","id":3,"result":{"resultType":"complete","content":[{"type":"text","text":"ok"}]}}

`), nil
		default:
			return nil, errors.New("extra request")
		}
	})}

	tools, warnings, err := ListTools(t.Context(), source, endpoint)
	if err != nil || len(tools) != 2 || len(warnings) != 1 || !strings.Contains(warnings[0], "skip") {
		t.Fatalf("tools = %+v, warnings = %v, error = %v", tools, warnings, err)
	}
	if !strings.Contains(string(tools[0].InputSchema), `"properties":{}`) || strings.Contains(string(tools[1].InputSchema), `"required"`) {
		t.Fatalf("schemas = %s and %s", tools[0].InputSchema, tools[1].InputSchema)
	}
	result, err := tools[1].Call(t.Context(), json.RawMessage(args))
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
}

func TestCallFailuresDoNotReplay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		mediaType string
		body      string
		uncertain bool
	}{
		{"redirect", 307, "text/plain", "", true},
		{"permanent redirect", 308, "text/plain", "", true},
		{"unknown version", 400, "application/json", `{"jsonrpc":"2.0","error":{"code":-32600,"message":"unsupported version"}}`, false},
		{"rpc error", 200, "application/json", `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"bad arguments"}}`, false},
		{"id mismatch", 200, "application/json", `{"jsonrpc":"2.0","id":99,"result":{}}`, true},
		{"incomplete", 200, "application/json", `{"jsonrpc":"2.0","id":2,"result":{"resultType":"input_required"}}`, true},
		{"early EOF", 200, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n", true},
		{"oversized", 200, "application/json", `{"jsonrpc":"2.0","id":2,"result":{}}` + strings.Repeat(" ", maxResponseBytes), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			source := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 {
					return reply("application/json", `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"run","inputSchema":{"type":"object"}}]}}`), nil
				}
				if requests > 2 {
					return nil, fmt.Errorf("replayed request to %s", req.URL)
				}
				resp := reply(tc.mediaType, tc.body)
				resp.StatusCode = tc.status
				resp.Header.Set("Location", "https://other.test/mcp")
				return resp, nil
			})}
			tools, _, err := ListTools(t.Context(), source, "https://example.test/mcp")
			if err != nil {
				t.Fatal(err)
			}
			_, err = tools[0].Call(t.Context(), json.RawMessage(`{}`))
			if err == nil || requests != 2 || strings.Contains(err.Error(), "taken effect") != tc.uncertain {
				t.Fatalf("requests = %d, error = %v", requests, err)
			}
		})
	}
}

func TestCallCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &client{endpoint: "https://example.test/mcp", http: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})}}
	_, err := (Tool{Name: "test", client: c}).Call(ctx, json.RawMessage(`{}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}
