package responses

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/protocol"
	"github.com/eul-ai/eul/clip"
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

	var event responseStreamEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return false, fmt.Errorf("decode Responses SSE event: %w", err)
	}

	switch event.Type {
	case "error":
		return false, streamError(event)
	case "response.output_text.delta", "response.refusal.delta":
		decoder.sawText = decoder.sawText || event.Delta != ""
		decoder.observer.Text(event.Delta)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		decoder.sawReasoning = decoder.sawReasoning || event.Delta != ""
		decoder.observer.Reasoning(event.Delta)
	case "response.reasoning_summary_part.done":
		if decoder.sawReasoning {
			decoder.observer.Reasoning("\n\n")
		}
	case "response.output_item.added":
		decoder.observeItem(event, false)
	case "response.function_call_arguments.delta":
		decoder.deliverToolCall(decoder.toolCalls.extend(event.OutputIndex, event.Delta))
	case "response.function_call_arguments.done":
		decoder.deliverToolCall(decoder.toolCalls.replace(event.OutputIndex, event.Arguments))
	case "response.output_item.done":
		decoder.observeItem(event, true)
		decoder.output = append(decoder.output, streamedOutputItem{index: event.OutputIndex, item: event.Item})
	case "response.completed", "response.done", "response.incomplete", "response.failed":
		response, err := decoder.terminal(event)
		decoder.response = response
		return err == nil, err
	}
	return false, nil
}

func (decoder *responseStreamDecoder) observeItem(event responseStreamEvent, done bool) {
	var item struct {
		outputItem
		ID     string `json:"id"`
		Status string `json:"status"`
		URL    string `json:"url"`
		Action struct {
			Query   string `json:"query"`
			URL     string `json:"url"`
			Pattern string `json:"pattern"`
		} `json:"action"`
	}
	if json.Unmarshal(event.Item, &item) != nil {
		return
	}

	switch item.Type {
	case "function_call":
		if done {
			decoder.deliverToolCall(decoder.toolCalls.finish(event.OutputIndex, item.outputItem))
		} else {
			decoder.deliverToolCall(decoder.toolCalls.start(event.OutputIndex, item.outputItem))
		}
	case "web_search_call", "openrouter:web_search", "openrouter:web_fetch":
		name := "web_search"
		if item.Type == "openrouter:web_fetch" {
			name = "web_fetch"
		}
		detail := cmp.Or(item.URL, item.Action.Query, item.Action.URL)
		if item.Action.Pattern != "" {
			detail = item.Action.Pattern + " in " + item.Action.URL
		}
		decoder.observer.HostedTool(agent.HostedToolSnapshot{
			ID:        item.ID,
			Name:      name,
			Arguments: clip.SingleLine(detail, 500),
			Done:      done,
			Failed:    item.Status == "failed",
		})
	}
}

func (decoder *responseStreamDecoder) deliverToolCall(call streamedToolCall, changed bool) {
	if changed {
		decoder.observer.ToolCall(call.id, call.name, call.arguments)
	}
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
