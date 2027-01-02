package responses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/protocol"
)

func TestResponsesSSEOrdersCompletedItemsByOutputIndex(t *testing.T) {
	body := strings.Join([]string{
		`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"message","content":[{"type":"output_text","text":"second"}]}}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","content":[{"type":"output_text","text":"first"}]}}`,
		`data: {"type":"response.completed","response":{"status":"completed"}}`,
	}, "\n\n") + "\n\n"

	response, err := readResponsesSSE(strings.NewReader(body), agent.StreamObserver{})
	if err != nil {
		t.Fatal(err)
	}
	result, err := normalizeResponse(response.response)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "firstsecond" {
		t.Fatalf("text = %q, want %q", result.Text, "firstsecond")
	}
}

func TestResponsesSSERetriesAfterDelivery(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "text", body: `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"},
		{name: "reasoning", body: `data: {"type":"response.reasoning_text.delta","delta":"thinking"}` + "\n\n"},
		{name: "tool", body: `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","call_id":"call_1","name":"read","arguments":""}}` + "\n\n"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			deliveries := 0
			observer := agent.StreamObserver{
				Text: func(string) {
					deliveries++
				},
				Reasoning: func(string) {
					deliveries++
				},
				ToolCall: func(agent.ToolCallSnapshot) {
					deliveries++
				},
			}
			_, err := readResponsesSSE(strings.NewReader(test.body), observer)
			if deliveries != 1 || !errors.Is(err, protocol.ErrIncompleteStream) {
				t.Fatalf("deliveries=%d error=%v", deliveries, err)
			}
			if _, retry := errors.AsType[*agent.RetryableError](err); !retry {
				t.Fatal("partial response is not retryable")
			}
		})
	}
}

func TestClientStreamsTextDeltas(t *testing.T) {
	releaseTerminal := make(chan struct{})
	released := false
	server := streamingClient(func(request *http.Request, writer *io.PipeWriter) {
		var wire createResponseRequest
		if err := json.NewDecoder(request.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		if !wire.Stream || request.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("stream=%v accept=%q", wire.Stream, request.Header.Get("Accept"))
		}
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"sequence_number\":0,\"delta\":\"streamed \"}\n\n")
		<-releaseTerminal
		fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"delta\":\"answer\"}\n\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_item.done\",\"sequence_number\":2,\"output_index\":0,\"item\":{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"streamed answer\"}]}}\n\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"status\":\"completed\"}}\n\n")
		writer.Close()
	})
	defer func() {
		if !released {
			close(releaseTerminal)
		}
	}()

	client := newTestClient(t, "key", Options{HTTPClient: server})
	var deltas []string
	seenDelta := make(chan string, 2)
	type outcome struct {
		response agent.Response
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		response, err := generate(client, context.Background(), baseRequest(), func(delta string) {
			deltas = append(deltas, delta)
			seenDelta <- delta
		}, nil, nil)
		done <- outcome{response: response, err: err}
	}()
	select {
	case delta := <-seenDelta:
		if delta != "streamed " {
			t.Fatalf("first delta = %q", delta)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first delta was not delivered before the terminal event")
	}
	close(releaseTerminal)
	released = true
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.response.Text != "streamed answer" || !slices.Equal(deltas, []string{"streamed ", "answer"}) {
		t.Fatalf("response=%+v deltas=%q", result.response, deltas)
	}
}

func TestClientStreamsRefusal(t *testing.T) {
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"type\":\"response.refusal.delta\",\"delta\":\"Cannot comply.\"}\n\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"message\",\"content\":[{\"type\":\"refusal\",\"refusal\":\"Cannot comply.\"}]}}\n\n")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	}))

	client := newTestClient(t, "key", Options{HTTPClient: server})
	var delivered string
	response, err := generate(client, context.Background(), baseRequest(), func(delta string) { delivered += delta }, nil, nil)
	if err != nil || response.Text != "Cannot comply." || delivered != response.Text {
		t.Fatalf("response=%+v delivered=%q error=%v", response, delivered, err)
	}
}

func TestClientDecodesRefusalAndPreservesMalformedToolArguments(t *testing.T) {
	server := responseServer(t, http.StatusOK, `{
		"status":"completed",
		"output":[
			{"type":"message","content":[{"type":"refusal","refusal":"Cannot comply."}]},
			{"type":"function_call","id":"fc_item","call_id":"call_1","name":"read","arguments":"{bad"}
		]
	}`)
	client := newTestClient(t, "key", Options{HTTPClient: server})
	response, err := generate(client, context.Background(), baseRequest(), nil, nil, nil)
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if response.Text != "Cannot comply." || len(response.ToolCalls) != 1 || string(response.ToolCalls[0].Arguments) != "{bad" {
		t.Fatalf("response = %+v", response)
	}
}

func TestClientRejectsMalformedResponses(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "malformed JSON", body: `{`},
		{name: "trailing JSON", body: `{"status":"completed","output":[]} {}`},
		{name: "incomplete", body: `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`},
		{name: "response error", body: `{"status":"failed","error":{"type":"server_error","code":"bad","message":"failed"},"output":[]}`},
		{name: "missing call ID", body: `{"status":"completed","output":[{"type":"function_call","name":"read","arguments":"{}"}]}`},
		{name: "missing call name", body: `{"status":"completed","output":[{"type":"function_call","call_id":"call_1","arguments":"{}"}]}`},
		{name: "non-object output", body: `{"status":"completed","output":[3]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := responseServer(t, http.StatusOK, test.body)
			client := newTestClient(t, "key", Options{HTTPClient: server})
			_, err := generate(client, context.Background(), baseRequest(), func(string) {
				t.Fatal("text sink called for malformed response")
			}, nil, nil)
			if err == nil {
				t.Fatal("Generate() succeeded")
			}
		})
	}
}

func TestHostedWebItemsAreDisplayedAndRetainedWithoutLocalCalls(t *testing.T) {
	body := strings.Join([]string{
		`data: {"type":"response.output_item.added","item":{"id":"ws","type":"web_search_call","status":"in_progress"}}`,
		`data: {"type":"response.output_item.done","item":{"id":"ws","type":"web_search_call","action":{"type":"open_page","url":"https://example.com"}}}`,
		`data: {"type":"response.output_item.done","output_index":1,"item":{"id":"search","type":"openrouter:web_search","action":{"query":"example domains"}}}`,
		`data: {"type":"response.output_item.done","output_index":2,"item":{"id":"fetch","type":"openrouter:web_fetch","url":"https://example.com","content":"fetched text"}}`,
		`data: {"type":"response.output_item.done","output_index":3,"item":{"id":"failed","type":"openrouter:web_fetch","status":"failed"}}`,
		`data: {"type":"response.output_item.done","output_index":4,"item":{"type":"message","content":[{"type":"output_text","text":"answer"}]}}`,
		`data: {"type":"response.completed","response":{"status":"completed"}}`,
	}, "\n\n") + "\n\n"
	var snapshots []agent.HostedToolSnapshot
	result, err := (createResponseRequest{}).Read(strings.NewReader(body), agent.StreamObserver{HostedTool: func(item agent.HostedToolSnapshot) { snapshots = append(snapshots, item) }})
	if err != nil {
		t.Fatal(err)
	}
	want := []agent.HostedToolSnapshot{
		{ID: "ws", Name: "web_search"},
		{ID: "ws", Name: "web_search", Arguments: "https://example.com", Done: true},
		{ID: "search", Name: "web_search", Arguments: "example domains", Done: true},
		{ID: "fetch", Name: "web_fetch", Arguments: "https://example.com", Done: true},
		{ID: "failed", Name: "web_fetch", Done: true, Failed: true},
	}
	if !slices.Equal(snapshots, want) {
		t.Fatalf("snapshots = %+v", snapshots)
	}
	if len(result.ToolCalls) != 0 || result.Text != "answer" || len(result.Output) != 5 || !strings.Contains(string(result.Output[2]), "fetched text") {
		t.Fatalf("result = %+v", result)
	}
}
