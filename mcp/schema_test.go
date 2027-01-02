package mcp

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestUnsupportedSchemas(t *testing.T) {
	invalid := []string{
		`{"type":"array"}`,
		`{"type":"object","properties":{"id":{"type":"string","x-mcp-header":"a:b"}}}`,
		`{"type":"object","properties":{"id":{"type":"number","x-mcp-header":"ID"}}}`,
		`{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"X"},"b":{"type":"string","x-mcp-header":"x"}}}`,
		`{"type":"object","properties":{"list":{"type":"array","items":{"type":"string","x-mcp-header":"Id"}}}}`,
		`{"type":"object","properties":{"opt":{"anyOf":[{"type":"string","x-mcp-header":"Hidden"}]}}}`,
	}
	for _, key := range []string{"oneOf", "anyOf", "allOf", "enum", "const", "not"} {
		invalid = append(invalid, fmt.Sprintf(`{"type":"object",%q:[]}`, key))
	}
	for _, raw := range invalid {
		tool := Tool{InputSchema: json.RawMessage(raw)}
		if err := tool.prepareSchema(); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestCallHeaders(t *testing.T) {
	tool := Tool{Name: "é", InputSchema: json.RawMessage(`{"type":"object","properties":{
		"id":{"type":"integer","x-mcp-header":"Id"},"q":{"type":"string","x-mcp-header":"Query"}
	}}`)}
	if err := tool.prepareSchema(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, query string }{
		{`{"q":" leading"}`, "=?base64?IGxlYWRpbmc=?="},
		{`{"q":"x\ny"}`, "=?base64?eAp5?="},
		{`{"q":"=?base64?eA==?="}`, "=?base64?PT9iYXNlNjQ/ZUE9PT89?="},
		{`{"q":"plain text"}`, "plain text"},
	} {
		h, err := tool.callHeaders(json.RawMessage(tc.args))
		if err != nil || h.Get("Mcp-Name") != "=?base64?w6k=?=" || h.Get("Mcp-Param-Query") != tc.query || len(h) != 2 {
			t.Errorf("%s: headers = %v, error = %v", tc.args, h, err)
		}
	}
	h, err := tool.callHeaders(json.RawMessage(`{"q":null,"id":9007199254740991}`))
	if err != nil || len(h) != 2 || h.Get("Mcp-Param-Id") != "9007199254740991" {
		t.Fatalf("headers = %v, error = %v", h, err)
	}
	for _, args := range []string{`{"id":9007199254740992}`, `{"id":-9007199254740992}`, `{"id":false}`, `[]`} {
		if _, err := tool.callHeaders(json.RawMessage(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}
