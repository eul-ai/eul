package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
)

const mcpList = `{"tools":[{"name":"fetch","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}`

type mcpTransport func(*http.Request) (string, error)

func (f mcpTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var message struct{ ID int }
	if err := json.NewDecoder(req.Body).Decode(&message); err != nil {
		return nil, err
	}
	result, err := f(req)
	if err != nil {
		return nil, err
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, message.ID, result)
	mediaType := "application/json"
	if req.Header.Get("Mcp-Method") == "tools/call" {
		mediaType = "text/event-stream"
		body = "event: message\ndata: " + body + "\n\n"
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {mediaType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func configureMCP(t *testing.T, launcher *launcher, servers string, transport mcpTransport) {
	t.Helper()
	launcher.mcpHTTP = &http.Client{Transport: transport}
	if err := os.WriteFile(filepath.Join(launcher.home, "mcp.json"), []byte(`{"servers":{`+servers+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPMainSession(t *testing.T) {
	cwd := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	subagent := make(chan agent.Request, 1)
	caller := &toolCaller{subagent: func(_ context.Context, req agent.Request, _ agent.TextSink) (agent.Response, error) {
		subagent <- req
		return agent.Response{Text: "done"}, nil
	}}
	launcher := testLauncher(t, cwd, caller.runtime())
	var lists, calls atomic.Int32
	started := make(chan struct{})
	configureMCP(t, launcher, `"sansec":{"url":"https://ok.test/mcp"},"failed":{"url":"https://failed.test/mcp"}`, func(req *http.Request) (string, error) {
		switch req.Header.Get("Mcp-Method") {
		case "tools/list":
			if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) > 5*time.Second {
				t.Errorf("unexpected listing deadline: %v", deadline)
			}
			if req.URL.Host == "failed.test" {
				select {
				case <-started:
					return "", errors.New("offline")
				case <-req.Context().Done():
					return "", req.Context().Err()
				}
			}
			if lists.Add(1) == 1 {
				close(started)
			}
			return mcpList, nil
		case "tools/call":
			calls.Add(1)
			return `{"content":[{"type":"text","text":"summary"},{"type":"resource","resource":{"uri":"file:///outside","blob":"AAH/"}},{"type":"resource_link","uri":"https://other.test/link"}],"structuredContent":{"count":3}}`, nil
		default:
			return "", fmt.Errorf("unexpected request: %v", req)
		}
	})
	opened := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd})
	if !transcriptHas(opened, session.EntryNotice, "offline") {
		t.Error("missing server failure notice")
	}
	result, err := caller.call(opened, "sansec__fetch", `{}`)
	if err != nil || result.IsError || !strings.Contains(result.Text, "summary") || !strings.Contains(result.Text, `"count":3`) || !strings.Contains(result.Text, "https://other.test/link") {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	if !strings.Contains(caller.request.Instructions, mcpInstructions) || !slices.ContainsFunc(caller.request.Tools, func(d agent.ToolDefinition) bool { return d.Name == "sansec__fetch" && d.NonStrict }) {
		t.Fatalf("missing MCP instructions or tools: %+v", caller.request)
	}
	if r, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect","prompt":"inspect"}]}`); err != nil || r.IsError {
		t.Fatalf("launch = %+v, error = %v", r, err)
	}
	waitForSubagentCompletions(t, opened, 1)
	request := <-subagent
	if strings.Contains(request.Instructions, mcpInstructions) || slices.ContainsFunc(request.Tools, func(d agent.ToolDefinition) bool { return strings.HasPrefix(d.Name, "sansec__") }) {
		t.Fatal("MCP visible to subagent")
	}
	id := opened.Info().ID
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(os.TempDir(), "eul-mcp-*", "*"))
	if err != nil || len(paths) != 1 || !strings.Contains(result.Text, paths[0]) {
		t.Fatalf("paths = %v, error = %v, output = %s", paths, err, result.Text)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || string(data) != "\x00\x01\xff" {
		t.Fatalf("data = %x, error = %v", data, err)
	}
	resumed, err := launcher.resume(t.Context(), cwd, id, "")
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if lists.Load() != 2 || calls.Load() != 1 {
		t.Fatalf("lists = %d, calls = %d", lists.Load(), calls.Load())
	}
}

func TestMCPPermissions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		review    bool
		noSandbox bool
	}{
		{name: "trusted"},
		{name: "reviewed", review: true},
		{name: "unrestricted", review: true, noSandbox: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reviews, calls atomic.Int32
			caller := &toolCaller{review: func(request agent.Request) agent.Response {
				reviews.Add(1)
				return agent.Response{ToolCalls: []agent.ToolCall{{Name: "decide", Arguments: json.RawMessage(`{"allow":true,"reason":"requested"}`)}}}
			}}
			cwd := t.TempDir()
			launcher := testLauncher(t, cwd, caller.runtime())
			launcher.noSandbox = tc.noSandbox
			server := `"example":{"url":"https://example.test/mcp"}`
			if tc.review {
				server = `"example":{"url":"https://example.test/mcp","review":true}`
			}
			configureMCP(t, launcher, server, func(req *http.Request) (string, error) {
				if req.Header.Get("Mcp-Method") == "tools/list" {
					return mcpList, nil
				}
				calls.Add(1)
				return `{"content":[{"type":"text","text":"ok"}]}`, nil
			})
			opened := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd})
			defer opened.Close()
			result, err := caller.call(opened, "example__fetch", `{}`)
			var wantReviews int32
			if tc.review && !tc.noSandbox {
				wantReviews = 1
			}
			if err != nil || result.IsError || calls.Load() != 1 || reviews.Load() != wantReviews {
				t.Fatalf("result = %+v, error = %v, calls = %d, reviews = %d", result, err, calls.Load(), reviews.Load())
			}
			if tc.noSandbox {
				return
			}
			if err := opened.SetAutoMode(false); err != nil {
				t.Fatal(err)
			}
			done := callToolAsync(caller, opened, "example__fetch", `{"q":"private"}`)
			request := awaitPermission(t, opened.Session)
			if !request.Network || !strings.Contains(request.Subject, "example__fetch") || !strings.Contains(request.Subject, "https://example.test/mcp") || !strings.Contains(request.Subject, "private") {
				t.Fatalf("request = %+v", request)
			}
			opened.ResolvePermission(false)
			outcome := <-done
			if outcome.err != nil || !outcome.result.IsError || calls.Load() != 1 || reviews.Load() != wantReviews {
				t.Fatalf("denial = %+v, calls = %d, reviews = %d", outcome, calls.Load(), reviews.Load())
			}
		})
	}
}

func TestMCPRequiresGlobalConfiguration(t *testing.T) {
	cwd := t.TempDir()
	caller := &toolCaller{}
	launcher := testLauncher(t, cwd, caller.runtime())
	if err := os.WriteFile(filepath.Join(cwd, "mcp.json"), []byte(`{"servers":{"local":{"url":"https://example.test/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	launcher.mcpHTTP = &http.Client{Transport: mcpTransport(func(*http.Request) (string, error) {
		t.Error("unexpected MCP request")
		return "", errors.New("no server")
	})}
	opened := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()
	if err := opened.run("hello"); err != nil || strings.Contains(caller.request.Instructions, mcpInstructions) {
		t.Fatalf("instructions = %s, error = %v", caller.request.Instructions, err)
	}
}
