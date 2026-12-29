package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestEngineRetriesGenerationBeforeObservableEvents(t *testing.T) {
	transient := &RetryableError{Err: errors.New("temporary provider failure")}
	generateCalls := 0
	provider := streamingProviderFunc(func(_ context.Context, request Request, _ TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		generateCalls++
		switch generateCalls {
		case 1:
			assertUserInput(t, request, "write the file")
			return Response{}, transient
		case 2:
			assertUserInput(t, request, "write the file")
			return Response{
				State: []byte("tool-state"),
				ToolCalls: []ToolCall{{
					ID: "completed", Name: "write", Arguments: json.RawMessage(`{"path":"new.txt"}`),
				}},
			}, nil
		case 3:
			if string(request.State) != "tool-state" || len(request.Inputs) != 1 || request.Inputs[0].CallID != "completed" {
				t.Fatalf("post-tool request = %+v", request)
			}
			return Response{Text: "done", State: []byte("done-state")}, nil
		default:
			t.Fatalf("unexpected provider call %d", generateCalls)
			return Response{}, nil
		}
	})

	executions := 0
	toolbox := &fakeToolbox{definitions: toolDefinitions("write"), execute: func(_ context.Context, call ToolCall) (ToolResult, error) {
		executions++
		if string(call.Arguments) != `{"path":"new.txt"}` {
			t.Fatalf("unexpected call: %+v", call)
		}
		return ToolResult{Output: "written"}, nil
	}}
	var events []Event
	engine := newTestEngine(t, provider, toolbox, Options{})
	result, err := runWithFakeTime(t, engine, "write the file", func(event Event) error {
		events = append(events, event)
		return nil
	})
	if err != nil || result.Text != "done" {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	if generateCalls != 3 || executions != 1 {
		t.Fatalf("generate calls = %d, executions = %d", generateCalls, executions)
	}
	if got := eventKinds(events); !slices.Equal(got, []EventKind{
		EventGenerationRetry,
		EventContextUsage, EventToolStart, EventToolExecute, EventToolEnd,
		EventContextUsage,
	}) {
		t.Fatalf("events = %v", got)
	}
	if events[0].Attempt != 2 {
		t.Fatalf("retry event = %+v", events[0])
	}
}

func TestEngineRetriesGenerationAfterObservableEvent(t *testing.T) {
	transient := &RetryableError{Err: errors.New("temporary provider failure")}
	tests := []struct {
		name string
		emit func(TextSink, TextSink, ToolCallSink) error
		want []EventKind
	}{
		{
			name: "text",
			emit: func(onText TextSink, _ TextSink, _ ToolCallSink) error { return onText("partial") },
			want: []EventKind{EventAssistantText, EventGenerationRetry, EventContextUsage},
		},
		{
			name: "reasoning",
			emit: func(_ TextSink, onReasoning TextSink, _ ToolCallSink) error { return onReasoning("thinking") },
			want: []EventKind{EventAssistantReasoning, EventGenerationRetry, EventContextUsage},
		},
		{
			name: "tool presentation",
			emit: func(_ TextSink, _ TextSink, onToolCall ToolCallSink) error {
				return onToolCall(ToolCallSnapshot{ID: "call-1", Name: "write", RawArguments: `{"path":"demo.txt"}`})
			},
			want: []EventKind{EventToolStart, EventToolEnd, EventGenerationRetry, EventContextUsage},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			generateCalls := 0
			provider := streamingProviderFunc(func(_ context.Context, _ Request, onText TextSink, onReasoning TextSink, onToolCall ToolCallSink) (Response, error) {
				generateCalls++
				if generateCalls == 2 {
					return Response{Text: "done"}, nil
				}
				if err := test.emit(onText, onReasoning, onToolCall); err != nil {
					return Response{}, err
				}
				return Response{}, transient
			})
			var events []Event
			engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
			result, err := runWithFakeTime(t, engine, "start", func(event Event) error {
				events = append(events, event)
				return nil
			})
			if err != nil || result.Text != "done" || generateCalls != 2 {
				t.Fatalf("result = %+v, generate calls = %d, error = %v", result, generateCalls, err)
			}
			if got := eventKinds(events); !slices.Equal(got, test.want) {
				t.Fatalf("events = %v, want %v", got, test.want)
			}
			if test.name == "tool presentation" && (!events[1].Result.IsError || !strings.Contains(events[1].Result.Output, transient.Error())) {
				t.Fatalf("closed tool result = %+v", events[1].Result)
			}
		})
	}
}

func TestEngineDoesNotRetryAfterVisibleSinkFailure(t *testing.T) {
	sinkErr := errors.New("sink failed")
	generateCalls := 0
	provider := streamingProviderFunc(func(_ context.Context, _ Request, onText TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		generateCalls++
		_ = onText("partial")
		return Response{}, &RetryableError{Err: errors.New("provider ignored sink failure")}
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	_, err := runWithFakeTime(t, engine, "start", func(event Event) error {
		if event.Kind == EventAssistantText {
			return sinkErr
		}
		return nil
	})
	if !errors.Is(err, sinkErr) || generateCalls != 1 {
		t.Fatalf("generate calls = %d, error = %v", generateCalls, err)
	}
}

func TestEngineStopsAfterRetryEventSinkFailure(t *testing.T) {
	sinkErr := errors.New("sink failed")
	generateCalls := 0
	provider := streamingProviderFunc(func(context.Context, Request, TextSink, TextSink, ToolCallSink) (Response, error) {
		generateCalls++
		return Response{}, &RetryableError{Err: errors.New("temporary provider failure")}
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	_, err := runWithFakeTime(t, engine, "start", func(event Event) error {
		if event.Kind == EventGenerationRetry {
			return sinkErr
		}
		return nil
	})
	if !errors.Is(err, sinkErr) || generateCalls != 1 {
		t.Fatalf("generate calls = %d, error = %v", generateCalls, err)
	}
}

func TestEngineDoesNotCompactAfterObservableGenerationError(t *testing.T) {
	generateCalls := 0
	provider := &compactingProvider{
		Provider: streamingProviderFunc(func(_ context.Context, _ Request, _ TextSink, onReasoning TextSink, _ ToolCallSink) (Response, error) {
			generateCalls++
			if err := onReasoning("partial reasoning"); err != nil {
				return Response{}, err
			}
			return Response{}, ErrContextLimit
		}),
		compact: func(context.Context, Request) (CompactResponse, error) {
			t.Fatal("unexpected compaction")
			return CompactResponse{}, nil
		},
	}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
	if !errors.Is(err, ErrContextLimit) || generateCalls != 1 {
		t.Fatalf("generate calls = %d, error = %v", generateCalls, err)
	}
}

func TestEngineStopsGenerationRetryBackoffWhenCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		generateCalls := 0
		provider := streamingProviderFunc(func(context.Context, Request, TextSink, TextSink, ToolCallSink) (Response, error) {
			generateCalls++
			return Response{}, &RetryableError{Err: errors.New("temporary provider failure"), After: time.Hour}
		})
		engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := engine.Run(ctx, TextContent("start"), discardEvents)
			done <- err
		}()

		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v", err)
		}
		if generateCalls != 1 {
			t.Fatalf("generate calls = %d", generateCalls)
		}
	})
}

func TestGenerationRetryDelay(t *testing.T) {
	transient := &RetryableError{Err: errors.New("temporary")}
	for attempt, nominal := range []time.Duration{baseRetryDelay, 2 * baseRetryDelay, 4 * baseRetryDelay} {
		delay, retry := generationRetryDelay(transient, attempt+1)
		if !retry || delay < nominal*3/4 || delay > nominal*5/4 {
			t.Fatalf("attempt %d: delay = %s, retry = %t, nominal = %s", attempt+1, delay, retry, nominal)
		}
	}
	if delay, retry := generationRetryDelay(transient, maxGenerationAttempts-1); !retry || delay < maxRetryDelay*3/4 {
		t.Fatalf("last retry: delay = %s, retry = %t", delay, retry)
	}
	if _, retry := generationRetryDelay(transient, maxGenerationAttempts); retry {
		t.Fatal("retried after the last attempt")
	}
	if _, retry := generationRetryDelay(errors.New("permanent"), 1); retry {
		t.Fatal("retried a permanent error")
	}

	for after, want := range map[time.Duration]time.Duration{2 * time.Second: 2 * time.Second, 2 * maxRetryDelay: maxRetryDelay} {
		if delay, _ := generationRetryDelay(&RetryableError{Err: errors.New("busy"), After: after}, 1); delay != want {
			t.Fatalf("provider asked for %s, delay = %s, want %s", after, delay, want)
		}
	}
}

// runWithFakeTime runs the engine without waiting for its retry delays.
func runWithFakeTime(t *testing.T, engine *Engine, text string, sink EventSink) (result RunResult, err error) {
	t.Helper()
	synctest.Test(t, func(*testing.T) {
		result, err = engine.Run(context.Background(), TextContent(text), sink)
	})
	return result, err
}
