package responses

import (
	"cmp"
	"encoding/json"
)

type streamedToolCall struct {
	id        string
	name      string
	arguments string
}

// toolCallAccumulator collects streamed function calls by output index. Each
// method returns the updated call and whether it changed.
type toolCallAccumulator struct {
	streams map[int]streamedToolCall
}

func newToolCallAccumulator() toolCallAccumulator {
	return toolCallAccumulator{streams: make(map[int]streamedToolCall)}
}

func (calls *toolCallAccumulator) start(index int, raw json.RawMessage) (streamedToolCall, bool) {
	item, ok := decodeFunctionCall(raw)
	if !ok || item.CallID == "" || item.Name == "" {
		return streamedToolCall{}, false
	}

	call := streamedToolCall{id: item.CallID, name: item.Name, arguments: item.Arguments}
	calls.streams[index] = call
	return call, true
}

func (calls *toolCallAccumulator) extend(index int, delta string) (streamedToolCall, bool) {
	return calls.replace(index, calls.streams[index].arguments+delta)
}

func (calls *toolCallAccumulator) replace(index int, arguments string) (streamedToolCall, bool) {
	call, exists := calls.streams[index]
	if !exists || arguments == "" || arguments == call.arguments {
		return streamedToolCall{}, false
	}

	call.arguments = arguments
	calls.streams[index] = call
	return call, true
}

func (calls *toolCallAccumulator) finish(index int, raw json.RawMessage) (streamedToolCall, bool) {
	item, ok := decodeFunctionCall(raw)
	if !ok {
		return streamedToolCall{}, false
	}

	previous := calls.streams[index]
	delete(calls.streams, index)
	call := streamedToolCall{
		id:        cmp.Or(item.CallID, previous.id),
		name:      cmp.Or(item.Name, previous.name),
		arguments: cmp.Or(item.Arguments, previous.arguments),
	}
	return call, call.id != "" && call.name != "" && call != previous
}

func decodeFunctionCall(raw json.RawMessage) (outputItem, bool) {
	var item outputItem
	err := json.Unmarshal(raw, &item)
	return item, err == nil && item.Type == "function_call"
}
