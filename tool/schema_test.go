package tool

import (
	"encoding/json"
	"testing"
)

type testSchema struct {
	Type                 any                   `json:"type"`
	Description          string                `json:"description"`
	Properties           map[string]testSchema `json:"properties"`
	Required             []string              `json:"required"`
	AdditionalProperties *bool                 `json:"additionalProperties"`
	Items                *testSchema           `json:"items"`
}

func decodeSchema(t *testing.T, encoded json.RawMessage) testSchema {
	t.Helper()

	var schema testSchema
	if err := json.Unmarshal(encoded, &schema); err != nil {
		t.Fatalf("schema %s: %v", encoded, err)
	}
	return schema
}

func TestStrictObjectRequiresPropertiesInOrder(t *testing.T) {
	schema := strictObject(
		field("second", "string", `a "quoted" text`),
		nullable("first", "integer", "a number"),
		array("list", "a list", strictObject(field("item", "boolean", "a flag"))),
	)

	want := `{"type":"object","properties":{` +
		`"second":{"type":"string","description":"a \"quoted\" text"},` +
		`"first":{"type":["integer","null"],"description":"a number"},` +
		`"list":{"type":"array","description":"a list","items":{"type":"object","properties":{` +
		`"item":{"type":"boolean","description":"a flag"}},"required":["item"],"additionalProperties":false}}` +
		`},"required":["second","first","list"],"additionalProperties":false}`
	if string(schema) != want {
		t.Fatalf("schema = %s\nwant     %s", schema, want)
	}
}
