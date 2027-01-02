package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var headerToken = regexp.MustCompile("^[a-zA-Z0-9!#$%&'*+.^_`|~-]+$")

type parameterHeader struct {
	name string
	path []string
	kind string
}

func (t *Tool) prepareSchema() error {
	var schema map[string]any
	decoder := json.NewDecoder(bytes.NewReader(t.InputSchema))
	decoder.UseNumber()
	if err := decoder.Decode(&schema); err != nil || schema["type"] != "object" {
		return errors.New("inputSchema must have type object")
	}
	for _, key := range []string{"oneOf", "anyOf", "allOf", "enum", "const", "not"} {
		if _, ok := schema[key]; ok {
			return fmt.Errorf("unsupported inputSchema root keyword %q", key)
		}
	}

	if _, ok := schema["properties"]; !ok {
		schema["properties"] = map[string]any{}
		encoded, err := json.Marshal(schema)
		if err != nil {
			return err
		}
		t.InputSchema = encoded
	}
	if _, ok := schema["properties"].(map[string]any); !ok {
		return errors.New("inputSchema properties must be an object")
	}
	return t.collectHeaders(schema, []string{}, make(map[string]bool))
}

// A nil path means the schema is not reachable solely through properties.
func (t *Tool) collectHeaders(node any, path []string, seen map[string]bool) error {
	switch node := node.(type) {
	case map[string]any:
		if raw, ok := node["x-mcp-header"]; ok {
			name, _ := raw.(string)
			kind, _ := node["type"].(string)
			key := strings.ToLower(name)
			switch {
			case !headerToken.MatchString(name), seen[key]:
				return fmt.Errorf("invalid or duplicate x-mcp-header %q", name)
			case len(path) == 0, kind != "integer" && kind != "string" && kind != "boolean":
				return fmt.Errorf("x-mcp-header %q requires a reachable primitive property", name)
			}
			seen[key] = true
			t.headers = append(t.headers, parameterHeader{name: "Mcp-Param-" + name, kind: kind, path: slices.Clone(path)})
		}
		for key, value := range node {
			if key == "properties" && path != nil {
				properties, _ := value.(map[string]any)
				for name, property := range properties {
					if err := t.collectHeaders(property, append(path, name), seen); err != nil {
						return err
					}
				}
				continue
			}
			if err := t.collectHeaders(value, nil, seen); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range node {
			if err := t.collectHeaders(item, nil, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t Tool) callHeaders(arguments json.RawMessage) (http.Header, error) {
	var args map[string]any
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	if err := decoder.Decode(&args); err != nil || args == nil {
		return nil, errors.New("tool arguments must be a JSON object")
	}
	headers := make(http.Header)
	headers.Set("Mcp-Name", headerValue(t.Name))
	for _, header := range t.headers {
		var value any = args
		for _, key := range header.path {
			object, _ := value.(map[string]any)
			value = object[key]
		}
		if value == nil {
			continue
		}
		text, ok := header.convert(value)
		if !ok {
			return nil, fmt.Errorf("invalid %s for %s", header.kind, header.name)
		}
		headers.Set(header.name, headerValue(text))
	}
	return headers, nil
}

func (h parameterHeader) convert(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, h.kind == "string"
	case bool:
		return strconv.FormatBool(v), h.kind == "boolean"
	case json.Number:
		const limit = 1<<53 - 1
		n, err := v.Int64()
		return strconv.FormatInt(n, 10), h.kind == "integer" && err == nil && n >= -limit && n <= limit
	default:
		return "", false
	}
}

func headerValue(value string) string {
	unsafe := strings.TrimSpace(value) != value || strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=")
	for _, r := range value {
		if r != '\t' && (r < ' ' || r > '~') {
			unsafe = true
			break
		}
	}
	if unsafe {
		return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
	}
	return value
}
