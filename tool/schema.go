package tool

import (
	"bytes"
	"encoding/json"
	"fmt"
)

type property struct {
	name   string
	schema json.RawMessage
}

// strictObject describes an object that has exactly these properties, in this
// order.
func strictObject(properties ...property) json.RawMessage {
	names := make([]string, len(properties))
	var encoded bytes.Buffer
	for index, property := range properties {
		names[index] = property.name
		if index > 0 {
			encoded.WriteByte(',')
		}
		fmt.Fprintf(&encoded, "%q:%s", property.name, property.schema)
	}
	required, _ := json.Marshal(names)

	return fmt.Appendf(nil, `{"type":"object","properties":{%s},"required":%s,"additionalProperties":false}`, &encoded, required)
}

func field(name, schemaType, description string) property {
	return describe(name, schemaType, description, nil)
}

func nullable(name, schemaType, description string) property {
	return describe(name, []string{schemaType, "null"}, description, nil)
}

func array(name, description string, items json.RawMessage) property {
	return describe(name, "array", description, items)
}

func describe(name string, schemaType any, description string, items json.RawMessage) property {
	schema, _ := json.Marshal(struct {
		Type        any             `json:"type"`
		Description string          `json:"description"`
		Items       json.RawMessage `json:"items,omitempty"`
	}{Type: schemaType, Description: description, Items: items})
	return property{name: name, schema: schema}
}
