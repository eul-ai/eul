package responses

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/protocol"
)

type responseStreamResult struct {
	response     createResponseEnvelope
	sawTextDelta bool
}

type responseStreamEvent struct {
	Type        string                `json:"type"`
	OutputIndex int                   `json:"output_index"`
	Response    json.RawMessage       `json:"response"`
	Item        json.RawMessage       `json:"item"`
	Delta       string                `json:"delta"`
	Arguments   string                `json:"arguments"`
	Error       *protocol.APIError    `json:"error"`
	Code        protocol.APIErrorCode `json:"code"`
	Message     string                `json:"message"`
}

type streamedOutputItem struct {
	index int
	item  json.RawMessage
}

type responseStreamDecoder struct {
	observer     protocol.Observer
	sawText      bool
	sawReasoning bool
	response     createResponseEnvelope
	output       []streamedOutputItem
	toolCalls    toolCallAccumulator
}

func readResponsesSSE(reader io.Reader, observer agent.StreamObserver) (responseStreamResult, error) {
	decoder := responseStreamDecoder{observer: protocol.NewObserver(observer), toolCalls: newToolCallAccumulator()}
	done, err := protocol.ReadSSE(reader, decoder.handleData)
	if err != nil {
		return responseStreamResult{}, fmt.Errorf("read Responses SSE: %w", err)
	}
	if !done {
		return responseStreamResult{}, protocol.ErrIncompleteStream
	}
	return responseStreamResult{response: decoder.response, sawTextDelta: decoder.sawText}, nil
}

func (decoder *responseStreamDecoder) handleData(data []byte) (bool, error) {
	if bytes.Equal(data, []byte("[DONE]")) {
		return false, nil
	}
	response, complete, err := decoder.handleEvent(data)
	if complete {
		decoder.response = response
	}
	return complete, err
}

func (decoder *responseStreamDecoder) handleEvent(data []byte) (createResponseEnvelope, bool, error) {
	var event responseStreamEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return createResponseEnvelope{}, false, fmt.Errorf("decode Responses SSE event: %w", err)
	}

	switch event.Type {
	case "error":
		return createResponseEnvelope{}, false, streamError(event)
	case "response.output_text.delta", "response.refusal.delta":
		decoder.sawText = decoder.sawText || event.Delta != ""
		return createResponseEnvelope{}, false, decoder.observer.Text(event.Delta)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		decoder.sawReasoning = decoder.sawReasoning || event.Delta != ""
		return createResponseEnvelope{}, false, decoder.observer.Reasoning(event.Delta)
	case "response.reasoning_summary_part.done":
		if !decoder.sawReasoning {
			return createResponseEnvelope{}, false, nil
		}
		return createResponseEnvelope{}, false, decoder.observer.Reasoning("\n\n")
	case "response.output_item.added":
		return createResponseEnvelope{}, false, decoder.deliverToolCall(decoder.toolCalls.start(event.OutputIndex, event.Item))
	case "response.function_call_arguments.delta":
		return createResponseEnvelope{}, false, decoder.deliverToolCall(decoder.toolCalls.extend(event.OutputIndex, event.Delta))
	case "response.function_call_arguments.done":
		return createResponseEnvelope{}, false, decoder.deliverToolCall(decoder.toolCalls.replace(event.OutputIndex, event.Arguments))
	case "response.output_item.done":
		if err := decoder.deliverToolCall(decoder.toolCalls.finish(event.OutputIndex, event.Item)); err != nil {
			return createResponseEnvelope{}, false, err
		}
		decoder.output = append(decoder.output, streamedOutputItem{index: event.OutputIndex, item: event.Item})
		return createResponseEnvelope{}, false, nil
	case "response.completed", "response.done", "response.incomplete", "response.failed":
		response, err := decoder.terminal(event)
		return response, err == nil, err
	default:
		return createResponseEnvelope{}, false, nil
	}
}

func (decoder *responseStreamDecoder) deliverToolCall(call streamedToolCall, changed bool) error {
	if !changed {
		return nil
	}
	return decoder.observer.ToolCall(call.id, call.name, call.arguments)
}

func (decoder *responseStreamDecoder) terminal(event responseStreamEvent) (createResponseEnvelope, error) {
	if len(event.Response) == 0 || bytes.Equal(bytes.TrimSpace(event.Response), []byte("null")) {
		return createResponseEnvelope{}, errors.New("responses terminal SSE event is missing response")
	}

	var response createResponseEnvelope
	if err := json.Unmarshal(event.Response, &response); err != nil {
		return createResponseEnvelope{}, fmt.Errorf("decode Responses terminal response: %w", err)
	}
	if response.Status == "" {
		switch event.Type {
		case "response.completed", "response.done":
			response.Status = "completed"
		case "response.incomplete":
			response.Status = "incomplete"
		case "response.failed":
			response.Status = "failed"
		}
	}

	switch {
	case len(response.Output) == 0 && len(decoder.output) != 0:
		sort.SliceStable(decoder.output, func(i, j int) bool {
			return decoder.output[i].index < decoder.output[j].index
		})
		response.Output = make([]json.RawMessage, len(decoder.output))
		for index, item := range decoder.output {
			response.Output[index] = item.item
		}
	case response.Output == nil:
		response.Output = []json.RawMessage{}
	}
	return response, nil
}

func streamError(event responseStreamEvent) error {
	detail := protocol.APIError{Code: event.Code, Message: event.Message}
	if event.Error != nil && event.Error.String() != "" {
		detail = *event.Error
	}
	return protocol.StreamError("responses SSE error", detail)
}
