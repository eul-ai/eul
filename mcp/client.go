// Package mcp calls remote tools over Streamable HTTP.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/eul-ai/eul/backend/httpclient"
	"github.com/eul-ai/eul/backend/protocol"
)

const (
	version          = "2026-07-28"
	callTimeout      = 2 * time.Minute
	maxResponseBytes = 16 * 1024 * 1024
)

type client struct {
	endpoint string
	http     *http.Client
	nextID   atomic.Int64
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	client      *client
	headers     []parameterHeader
}

type CallResult struct {
	Content           []content       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

type content struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	URI      string `json:"uri"`
	Data     []byte `json:"data"`
	MimeType string `json:"mimeType"`
	Resource struct {
		URI  string  `json:"uri"`
		Text *string `json:"text"`
		Blob []byte  `json:"blob"`
	} `json:"resource"`
}

type response struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Result *struct {
		ResultType json.RawMessage   `json:"resultType"`
		Tools      []json.RawMessage `json:"tools"`
		NextCursor string            `json:"nextCursor"`
		CallResult
	} `json:"result"`
}

func ListTools(ctx context.Context, source *http.Client, endpoint string) ([]Tool, []string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, nil, errors.New("expected an HTTP or HTTPS endpoint without credentials")
	}
	c := &client{endpoint: endpoint, http: httpclient.CloneNoRedirects(source, 0)}
	var tools []Tool
	var warnings []string
	params := make(map[string]any)
	seen := make(map[string]bool)
	for {
		reply, err := c.request(ctx, "tools/list", params, make(http.Header))
		if err != nil {
			return nil, nil, err
		}
		if reply.Result.Tools == nil {
			return nil, nil, errors.New("missing tools list")
		}
		for _, raw := range reply.Result.Tools {
			t := Tool{client: c}
			if err := json.Unmarshal(raw, &t); err != nil {
				warnings = append(warnings, fmt.Sprintf("invalid tool: %v", err))
				continue
			}
			if err := t.prepareSchema(); err != nil {
				warnings = append(warnings, fmt.Sprintf("skipped %q: %v", t.Name, err))
				continue
			}
			tools = append(tools, t)
		}

		cursor := reply.Result.NextCursor
		if cursor == "" {
			return tools, warnings, nil
		}
		if seen[cursor] {
			return nil, nil, errors.New("repeated tools/list cursor")
		}
		seen[cursor] = true
		params["cursor"] = cursor
	}
}

func (t Tool) Endpoint() string {
	return t.client.endpoint
}

func (t Tool) Call(ctx context.Context, arguments json.RawMessage) (CallResult, error) {
	headers, err := t.callHeaders(arguments)
	if err != nil {
		return CallResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	reply, err := t.client.request(ctx, "tools/call", map[string]any{"name": t.Name, "arguments": arguments}, headers)
	if err != nil {
		return CallResult{}, err
	}
	return reply.Result.CallResult, nil
}

func (c *client) request(ctx context.Context, method string, params map[string]any, headers http.Header) (response, error) {
	id := c.nextID.Add(1)
	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    version,
		"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "eul", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": struct{}{},
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", version)
	req.Header.Set("Mcp-Method", method)

	reply, err := c.exchange(req, id)
	if err != nil {
		if method == "tools/call" {
			return response{}, fmt.Errorf("call may already have taken effect: %w", err)
		}
		return response{}, err
	}
	if reply.Error != nil {
		return response{}, fmt.Errorf("JSON-RPC error %d: %s", reply.Error.Code, reply.Error.Message)
	}
	return reply, nil
}

func (c *client) exchange(req *http.Request, id int64) (response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()

	var reply response
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		body, _, err := httpclient.ReadBounded(resp.Body, 64*1024)
		if err == nil && json.Unmarshal(body, &reply) == nil && reply.Error != nil {
			return reply, nil
		}
		return response{}, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	case mediaType == "text/event-stream":
		done, err := protocol.ReadSSE(resp.Body, func(data []byte) (bool, error) {
			var event response
			if err := json.Unmarshal(data, &event); err != nil {
				return false, err
			}
			if event.ID != id {
				return false, nil
			}
			reply = event
			return true, nil
		})
		if err != nil {
			return response{}, err
		}
		if !done {
			return response{}, errors.New("stream ended without a matching response")
		}
	case mediaType == "application/json":
		body, truncated, err := httpclient.ReadBounded(resp.Body, maxResponseBytes)
		if err != nil {
			return response{}, err
		}
		if truncated {
			return response{}, errors.New("JSON response exceeds 16 MiB")
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			return response{}, err
		}
	default:
		return response{}, fmt.Errorf("unexpected response type %q", mediaType)
	}

	switch {
	case reply.JSONRPC != "2.0" || reply.ID != id:
		return response{}, errors.New("invalid or mismatched JSON-RPC response")
	case reply.Error != nil:
		return reply, nil
	case reply.Result == nil:
		return response{}, errors.New("missing result")
	case reply.Result.ResultType != nil && string(reply.Result.ResultType) != `"complete"`:
		return response{}, fmt.Errorf("incomplete result: %s", reply.Result.ResultType)
	}
	return reply, nil
}
