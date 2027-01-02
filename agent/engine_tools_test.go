package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEngineRunsToolLoopAndCarriesProviderState(t *testing.T) {
	provider := &scriptedProvider{t: t, reasoning: "Assessing files"}
	provider.steps = []providerStep{
		func(_ context.Context, request Request, onText TextSink) (Response, error) {
			assertUserInput(t, request, "inspect the file")
			if len(request.State) != 0 {
				t.Fatalf("initial state = %q, want empty", request.State)
			}
			if got := toolNames(request.Tools); !slices.Equal(got, []string{"read", "write"}) {
				t.Fatalf("tool order = %v, want [read write]", got)
			}
			onText("Checking")
			return Response{
				Text:      "Checking",
				ToolCalls: []ToolCall{{ID: "call-1", Name: "read", Arguments: json.RawMessage(`{"path":"README.md"}`)}},
				State:     []byte("state-1"),
				Usage:     Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
			}, nil
		},
		func(_ context.Context, request Request, onText TextSink) (Response, error) {
			if string(request.State) != "state-1" {
				t.Fatalf("continuation state = %q, want state-1", request.State)
			}
			if len(request.Inputs) != 1 {
				t.Fatalf("tool result inputs = %d, want 1", len(request.Inputs))
			}
			input := request.Inputs[0]
			if input.Kind != InputToolResult || input.CallID != "call-1" || input.Tool != "read" || input.PlainText() != "file contents" || input.IsError {
				t.Fatalf("unexpected tool result input: %+v", input)
			}
			onText(" done")
			return Response{
				Text:  "done",
				State: []byte("state-2"),
				Usage: Usage{InputTokens: 8, OutputTokens: 3, TotalTokens: 11},
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "next question")
			if string(request.State) != "state-2" {
				t.Fatalf("state on next user turn = %q, want state-2", request.State)
			}
			return Response{Text: "next answer", State: []byte("state-3")}, nil
		},
	}

	toolbox := &fakeToolbox{
		definitions: []ToolDefinition{
			{Name: "read", Description: "opaque-read-description"},
			{Name: "write", Description: "opaque-write-description"},
		},
		execute: func(_ context.Context, call ToolCall) (ToolResult, error) {
			if call.Name != "read" || string(call.Arguments) != `{"path":"README.md"}` {
				t.Fatalf("unexpected tool call: %+v", call)
			}
			return ToolResult{Output: "file contents"}, nil
		},
	}

	engine := newTestEngine(t, provider, toolbox, Options{Model: "test-model"})
	var events []Event
	result, err := engine.Run(context.Background(), TextContent("inspect the file"), func(event Event) {
		events = append(events, event)
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if result.Text != "done" {
		t.Fatalf("result text = %q, want %q", result.Text, "done")
	}
	wantKinds := []EventKind{EventAssistantReasoning, EventAssistantText, EventContextUsage, EventToolStart, EventToolExecute, EventToolEnd, EventAssistantText, EventContextUsage}
	if got := eventKinds(events); !slices.Equal(got, wantKinds) {
		t.Fatalf("event kinds = %v, want %v", got, wantKinds)
	}
	if events[0].Text != "Assessing files" || events[1].Text != "Checking" || events[2].Usage.TotalTokens != 12 || events[3].Call.ID != "call-1" || events[4].Call.ID != "call-1" || events[5].Result.CallID != "call-1" || events[6].Text != " done" || events[7].Usage.TotalTokens != 11 {
		t.Fatalf("unexpected event payloads: %+v", events)
	}

	next, err := engine.Run(context.Background(), TextContent("next question"), discardEvents)
	if err != nil {
		t.Fatalf("second Run() error = %v", err)
	}

	if next.Text != "next answer" {
		t.Fatalf("second result text = %q", next.Text)
	}
}

func TestToolPresentationEqual(t *testing.T) {
	presentation := ToolPresentation{
		Diff:      []ToolDiffLine{{Kind: ToolDiffLineAdded, NewLine: 2, Text: "new"}},
		TailLines: 5,
		Elapsed:   2 * time.Second,
	}
	changed := presentation
	changed.Diff = slices.Clone(presentation.Diff)
	if !presentation.Equal(changed) {
		t.Fatalf("equal presentations differ: %+v and %+v", presentation, changed)
	}
	changed.Diff[0].Text = "changed"
	if presentation.Equal(changed) {
		t.Fatal("presentations with different diffs compare equal")
	}
	changed = presentation
	changed.TailLines++
	if presentation.Equal(changed) {
		t.Fatal("presentations with different tail limits compare equal")
	}
	changed = presentation
	changed.Elapsed++
	if presentation.Equal(changed) {
		t.Fatal("presentations with different elapsed times compare equal")
	}
}

func TestEngineUsesResultPresentationOnlyOnToolEnd(t *testing.T) {
	providerCalls := 0
	provider := streamingProviderFunc(func(_ context.Context, _ Request, _ TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		providerCalls++
		if providerCalls == 1 {
			return Response{ToolCalls: []ToolCall{{ID: "edit-1", Name: "edit", Arguments: json.RawMessage(`{}`)}}}, nil
		}
		return Response{Text: "done"}, nil
	})
	final := ToolPresentation{
		Arguments: "demo.go",
		Diff:      []ToolDiffLine{{Kind: ToolDiffLineAdded, NewLine: 1, Text: "new"}},
	}
	toolbox := &fakeToolbox{definitions: toolDefinitions("edit"), execute: func(context.Context, ToolCall) (ToolResult, error) {
		return ToolResult{Output: "edited demo.go", Presentation: &final}, nil
	}}
	var events []Event
	engine := newTestEngine(t, provider, toolbox, Options{})
	if _, err := engine.Run(context.Background(), TextContent("edit"), func(event Event) {
		events = append(events, event)
	}); err != nil {
		t.Fatal(err)
	}

	for _, event := range events {
		if event.Kind == EventToolUpdate {
			t.Fatalf("final presentation emitted as a tool update: %+v", events)
		}
	}
	for _, event := range events {
		if event.Kind == EventToolEnd {
			if len(event.Presentation.Diff) != 1 || event.Presentation.Diff[0].Text != "new" {
				t.Fatalf("tool end presentation = %+v", event.Presentation)
			}
			return
		}
	}
	t.Fatalf("missing tool end event: %+v", events)
}

func TestEngineStreamsToolPresentationBeforeGenerationAndExecutionFinish(t *testing.T) {
	providerCalls := 0
	executed := false
	var events []Event
	provider := streamingProviderFunc(func(_ context.Context, _ Request, _ TextSink, _ TextSink, onToolCall ToolCallSink) (Response, error) {
		providerCalls++
		if providerCalls > 1 {
			return Response{Text: "done"}, nil
		}

		raw := `{"path":"demo.go","content":"hello"}`
		for end := range len(raw) + 1 {
			onToolCall(ToolCallSnapshot{ID: "write-1", Name: "write", RawArguments: raw[:end]})
		}
		if got := eventKinds(events); executed || !slices.Equal(got, []EventKind{EventToolStart, EventToolUpdate}) {
			t.Fatalf("events before execution = %v, executed = %v", got, executed)
		}
		return Response{ToolCalls: []ToolCall{{ID: "write-1", Name: "write", Arguments: json.RawMessage(`{"path":"demo.go","content":"hello"}`)}}}, nil
	})
	toolbox := &fakeToolbox{
		definitions: []ToolDefinition{{Name: "write"}},
		presentation: func(_, rawArguments string) ToolPresentation {
			switch {
			case json.Valid([]byte(rawArguments)):
				return ToolPresentation{Arguments: "demo.go", Outcome: "1 line"}
			case strings.Contains(rawArguments, "demo.go"):
				return ToolPresentation{Arguments: "demo.go"}
			default:
				return ToolPresentation{}
			}
		},
		run: func(_ context.Context, _ ToolCall, run ToolRun) (ToolResult, error) {
			executed = true
			run.Update(ToolPresentation{
				Lines: []string{"written"},
				Diff:  []ToolDiffLine{{Kind: ToolDiffLineAdded, NewLine: 1, Text: "written"}},
			})
			return ToolResult{Output: "wrote file"}, nil
		},
	}

	engine := newTestEngine(t, provider, toolbox, Options{Model: "test-model"})
	if _, err := engine.Run(context.Background(), TextContent("write"), func(event Event) {
		events = append(events, event)
	}); err != nil {
		t.Fatal(err)
	}

	want := []EventKind{EventToolStart, EventToolUpdate, EventContextUsage, EventToolUpdate, EventToolExecute, EventToolUpdate, EventToolEnd, EventContextUsage}
	if got := eventKinds(events); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if !events[0].Presentation.Equal(ToolPresentation{}) || !events[1].Presentation.Equal(ToolPresentation{Arguments: "demo.go"}) || events[4].Presentation.Outcome != "1 line" || events[5].Presentation.Lines[0] != "written" || events[6].Presentation.Diff[0].Text != "written" {
		t.Fatalf("presentations = %+v", events)
	}
}

func TestEngineSerializesConcurrentToolSnapshots(t *testing.T) {
	calls := 0
	provider := streamingProviderFunc(func(_ context.Context, _ Request, _ TextSink, _ TextSink, onToolCall ToolCallSink) (Response, error) {
		calls++
		if calls > 1 {
			return Response{Text: "done"}, nil
		}

		var wait sync.WaitGroup
		for _, id := range []string{"one", "two"} {
			wait.Add(1)
			go func() {
				defer wait.Done()
				raw := `{"path":"` + id + `.txt"}`
				onToolCall(ToolCallSnapshot{ID: id, Name: "write", RawArguments: raw})
			}()
		}
		wait.Wait()
		return Response{ToolCalls: []ToolCall{
			{ID: "one", Name: "write", Arguments: json.RawMessage(`{"path":"one.txt"}`)},
			{ID: "two", Name: "write", Arguments: json.RawMessage(`{"path":"two.txt"}`)},
		}}, nil
	})
	toolbox := &fakeToolbox{definitions: toolDefinitions("write"), run: func(_ context.Context, call ToolCall, run ToolRun) (ToolResult, error) {
		var wait sync.WaitGroup
		for _, line := range []string{"first", "second"} {
			wait.Add(1)
			go func() {
				defer wait.Done()
				run.Update(ToolPresentation{Lines: []string{line}})
			}()
		}
		wait.Wait()
		return ToolResult{Output: string(call.Arguments)}, nil
	}}
	var events []Event
	engine := newTestEngine(t, provider, toolbox, Options{Model: "test-model"})
	if _, err := engine.Run(context.Background(), TextContent("write"), func(event Event) {
		events = append(events, event)
	}); err != nil {
		t.Fatal(err)
	}

	counts := map[EventKind]int{}
	for _, event := range events {
		counts[event.Kind]++
	}
	if counts[EventToolStart] != 2 || counts[EventToolExecute] != 2 || counts[EventToolEnd] != 2 {
		t.Fatalf("event counts = %v", counts)
	}
}

func TestEngineClosesStreamedToolsInStartOrderOnProviderFailure(t *testing.T) {
	failure := errors.New("stream failed")
	provider := streamingProviderFunc(func(_ context.Context, _ Request, _ TextSink, _ TextSink, onToolCall ToolCallSink) (Response, error) {
		for _, id := range []string{"one", "two"} {
			onToolCall(ToolCallSnapshot{ID: id, Name: "write"})
		}
		return Response{}, failure
	})
	var events []Event
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Model: "test-model"})
	_, err := engine.Run(context.Background(), TextContent("write"), func(event Event) {
		events = append(events, event)
	})
	if !errors.Is(err, failure) {
		t.Fatalf("Run() error = %v", err)
	}
	if got := eventKinds(events); !slices.Equal(got, []EventKind{EventToolStart, EventToolStart, EventToolEnd, EventToolEnd}) {
		t.Fatalf("events = %v", got)
	}
	if events[2].Call.ID != "one" || events[3].Call.ID != "two" {
		t.Fatalf("end order = %q, %q", events[2].Call.ID, events[3].Call.ID)
	}
}

func TestEngineExecutesMultipleCallsConcurrentlyAndReturnsResultsInProviderOrder(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, _ Request, _ TextSink) (Response, error) {
			return Response{
				ToolCalls: []ToolCall{
					{ID: "call-b", Name: "second", Arguments: json.RawMessage(`{}`)},
					{ID: "call-a", Name: "first", Arguments: json.RawMessage(`{}`)},
				},
				State: []byte("calls"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			want := []Input{
				{Kind: InputToolResult, CallID: "call-b", Tool: "second", Text: "second result"},
				{Kind: InputToolResult, CallID: "call-a", Tool: "first", Text: "first result"},
			}
			if !reflect.DeepEqual(request.Inputs, want) {
				t.Errorf("tool results = %+v, want %+v", request.Inputs, want)
			}
			return Response{Text: "done", State: []byte("done")}, nil
		},
	}}
	started := make(chan string, 2)
	finished := make(chan string, 2)
	releases := map[string]chan struct{}{
		"first":  make(chan struct{}),
		"second": make(chan struct{}),
	}
	toolbox := &fakeToolbox{definitions: toolDefinitions("first", "second"), execute: func(_ context.Context, call ToolCall) (ToolResult, error) {
		started <- call.Name
		<-releases[call.Name]
		finished <- call.Name
		return ToolResult{Output: call.Name + " result"}, nil
	}}

	engine := newTestEngine(t, provider, toolbox, Options{})
	var events []Event
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("run both"), func(event Event) {
			events = append(events, event)
		})
		done <- err
	}()

	seen := make(map[string]bool, 2)
	for len(seen) < 2 {
		select {
		case name := <-started:
			seen[name] = true
		case <-time.After(2 * time.Second):
			close(releases["first"])
			close(releases["second"])
			<-done
			t.Fatal("tool calls did not execute concurrently")
		}
	}

	close(releases["first"])
	if name := <-finished; name != "first" {
		t.Fatalf("first completed call = %q", name)
	}
	close(releases["second"])
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	executing := 0
	for _, event := range events {
		switch event.Kind {
		case EventToolExecute:
			executing++
		case EventToolEnd:
			if executing != 2 {
				t.Fatalf("tool ended after %d execute events: %v", executing, eventKinds(events))
			}
		}
	}
}

func TestEngineCancellationPreservesCompletedParallelResults(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(context.Context, Request, TextSink) (Response, error) {
			return Response{
				ToolCalls: []ToolCall{
					{ID: "wait", Name: "wait", Arguments: json.RawMessage(`{}`)},
					{ID: "done", Name: "done", Arguments: json.RawMessage(`{}`)},
				},
				State: []byte("calls"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			want := []Input{
				{Kind: InputToolResult, CallID: "wait", Tool: "wait", Text: context.Canceled.Error(), IsError: true},
				{Kind: InputToolResult, CallID: "done", Tool: "done", Text: "completed"},
				NewTextInput("continue"),
			}
			if !reflect.DeepEqual(request.Inputs, want) {
				t.Errorf("continued inputs = %+v, want %+v", request.Inputs, want)
			}
			return Response{Text: "recovered", State: []byte("recovered")}, nil
		},
	}}
	toolbox := &fakeToolbox{definitions: toolDefinitions("wait", "done"), execute: func(ctx context.Context, call ToolCall) (ToolResult, error) {
		if call.Name == "done" {
			return ToolResult{Output: "completed"}, nil
		}
		<-ctx.Done()
		return ToolResult{}, ctx.Err()
	}}
	engine := newTestEngine(t, provider, toolbox, Options{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := engine.Run(ctx, TextContent("run"), func(event Event) {
		if event.Kind == EventToolEnd && event.Call.ID == "done" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}

	result, err := engine.Run(context.Background(), TextContent("continue"), discardEvents)
	if err != nil || result.Text != "recovered" {
		t.Fatalf("continued result = %+v, error = %v", result, err)
	}
}

func TestEngineReturnsUnknownToolsToProvider(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, _ Request, _ TextSink) (Response, error) {
			return Response{
				ToolCalls: []ToolCall{{ID: "unknown", Name: "missing", Arguments: json.RawMessage(`{}`)}},
				State:     []byte("calls"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != InputToolResult || !request.Inputs[0].IsError || request.Inputs[0].CallID != "unknown" || request.Inputs[0].Tool != "missing" {
				t.Fatalf("unknown result = %+v", request.Inputs)
			}
			return Response{Text: "recovered", State: []byte("done")}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	result, err := engine.Run(context.Background(), TextContent("recover"), discardEvents)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Text != "recovered" {
		t.Fatalf("result text = %q", result.Text)
	}
}

func TestEngineDoesNotLimitToolRounds(t *testing.T) {
	const rounds = 21

	steps := make([]providerStep, 0, rounds+1)
	for round := 1; round <= rounds; round++ {
		callID := fmt.Sprintf("call-%d", round)
		state := fmt.Appendf(nil, "state-%d", round)
		steps = append(steps, func(_ context.Context, _ Request, _ TextSink) (Response, error) {
			return Response{
				ToolCalls: []ToolCall{{ID: callID, Name: "tool", Arguments: json.RawMessage(`{}`)}},
				State:     state,
			}, nil
		})
	}
	steps = append(steps, func(_ context.Context, request Request, _ TextSink) (Response, error) {
		if string(request.State) != "state-21" || len(request.Inputs) != 1 || request.Inputs[0].CallID != "call-21" || request.Inputs[0].IsError {
			t.Fatalf("final continuation = %+v", request)
		}
		return Response{Text: "done", State: []byte("done")}, nil
	})

	toolExecutions := 0
	provider := &scriptedProvider{t: t, steps: steps}
	toolbox := &fakeToolbox{definitions: toolDefinitions("tool"), execute: func(_ context.Context, _ ToolCall) (ToolResult, error) {
		toolExecutions++
		return ToolResult{Output: "ok"}, nil
	}}

	engine := newTestEngine(t, provider, toolbox, Options{})
	result, err := engine.Run(context.Background(), TextContent("loop"), discardEvents)
	if err != nil || result.Text != "done" {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	if toolExecutions != rounds {
		t.Fatalf("tool executions = %d, want %d", toolExecutions, rounds)
	}
}

func TestEngineHonorsCancellationDuringToolExecution(t *testing.T) {
	toolStarted := make(chan struct{})
	var once sync.Once
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, _ Request, _ TextSink) (Response, error) {
			return Response{ToolCalls: []ToolCall{{ID: "wait", Name: "wait", Arguments: json.RawMessage(`{}`)}}, State: []byte("waiting")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "waiting" || len(request.Inputs) != 2 || request.Inputs[0].Kind != InputToolResult || request.Inputs[0].CallID != "wait" || request.Inputs[0].Tool != "wait" || !request.Inputs[0].IsError || request.Inputs[1].Kind != InputUser || request.Inputs[1].PlainText() != "continue" {
				t.Fatalf("state after cancellation = %+v", request)
			}
			return Response{Text: "recovered", State: []byte("recovered")}, nil
		},
	}}
	toolbox := &fakeToolbox{definitions: toolDefinitions("wait"), execute: func(ctx context.Context, _ ToolCall) (ToolResult, error) {
		once.Do(func() { close(toolStarted) })
		<-ctx.Done()
		return ToolResult{}, ctx.Err()
	}}
	engine := newTestEngine(t, provider, toolbox, Options{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var events []Event
	go func() {
		_, err := engine.Run(ctx, TextContent("wait"), func(event Event) {
			events = append(events, event)
		})
		done <- err
	}()

	select {
	case <-toolStarted:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("tool did not start")
	}

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}

	if got := eventKinds(events); !slices.Equal(got, []EventKind{EventContextUsage, EventToolStart, EventToolExecute, EventToolEnd}) {
		t.Fatalf("canceled tool events = %v", got)
	}
	if !events[len(events)-1].Result.IsError {
		t.Fatalf("canceled tool result = %+v", events[len(events)-1].Result)
	}
	result, err := engine.Run(context.Background(), TextContent("continue"), discardEvents)
	if err != nil {
		t.Fatalf("Run() after cancellation error = %v", err)
	}
	if result.Text != "recovered" {
		t.Fatalf("Run() after cancellation text = %q", result.Text)
	}
}

func TestEngineTreatsToolLocalDeadlineAsRecoverable(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, _ Request, _ TextSink) (Response, error) {
			return Response{ToolCalls: []ToolCall{{ID: "timeout", Name: "bash", Arguments: json.RawMessage(`{}`)}}, State: []byte("timeout")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != InputToolResult || request.Inputs[0].CallID != "timeout" || request.Inputs[0].Tool != "bash" || !request.Inputs[0].IsError {
				t.Fatalf("tool-local deadline result = %+v", request.Inputs)
			}
			return Response{Text: "recovered", State: []byte("done")}, nil
		},
	}}
	toolbox := &fakeToolbox{definitions: toolDefinitions("bash"), execute: func(context.Context, ToolCall) (ToolResult, error) {
		return ToolResult{}, context.DeadlineExceeded
	}}
	engine := newTestEngine(t, provider, toolbox, Options{})

	result, err := engine.Run(context.Background(), TextContent("run"), discardEvents)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Text != "recovered" {
		t.Fatalf("result text = %q", result.Text)
	}
}

func TestHostedToolIsShownWithoutLocalExecution(t *testing.T) {
	provider := providerFunc(func(_ context.Context, request Request, observer StreamObserver) (Response, error) {
		if !request.WebTools {
			t.Fatal("agent request did not enable web tools")
		}
		item := HostedToolSnapshot{ID: "ws_1", Name: "web_search"}
		observer.HostedTool(item)
		item.Done = true
		item.Arguments = "Go releases"
		observer.HostedTool(item)
		return Response{Text: "answer", State: []byte("done")}, nil
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	var events []Event
	_, err := engine.Run(context.Background(), TextContent("search"), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if got := eventKinds(events); !slices.Equal(got, []EventKind{EventToolStart, EventToolEnd, EventContextUsage}) {
		t.Fatalf("events = %v", got)
	}
	if end := events[1]; end.Result.IsError || end.Presentation.Arguments != "Go releases" || end.Call.ID != "ws_1" {
		t.Fatalf("end = %+v", end)
	}
}
