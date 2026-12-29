package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestEngineContinuesActiveGoalBeforeSettling(t *testing.T) {
	goal := &Goal{}
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{Text: "partial", State: []byte("partial-state")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "partial-state" || len(request.Inputs) != 1 || request.Inputs[0].Kind != InputUser {
				t.Fatalf("goal continuation request = %+v", request)
			}
			if !strings.Contains(request.Inputs[0].PlainText(), "finish the migration") {
				t.Fatalf("goal continuation input = %+v", request.Inputs[0])
			}
			goal.Clear()
			return Response{Text: "done", State: []byte("done-state")}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal})
	if err := goal.Set("finish the migration"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	result, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
		events = append(events, event)
	})
	if err != nil || result.Text != "done" || provider.calls != 2 {
		t.Fatalf("result=%+v calls=%d error=%v", result, provider.calls, err)
	}
	if got := eventKinds(events); !slices.Contains(got, EventGoalContinuation) {
		t.Fatalf("events = %v", got)
	}
}

func TestEngineGivesSteeringPriorityOverGoal(t *testing.T) {
	goal := &Goal{}
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			close(started)
			<-release
			return Response{Text: "initial", State: []byte("initial")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "user redirect")
			if string(request.State) != "initial" {
				t.Fatalf("steering state = %q", request.State)
			}
			goal.Clear()
			return Response{Text: "redirected"}, nil
		},
	}}
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal, Prompts: prompts})
	if err := goal.Set("keep going"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
			events = append(events, event)
		})
		done <- err
	}()
	<-started
	prompts.send(TextContent("user redirect"))
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if slices.Contains(eventKinds(events), EventGoalContinuation) {
		t.Fatalf("goal continued before steering: %v", eventKinds(events))
	}
}

func TestEngineDrainsSteeringBeforeGoalContinuation(t *testing.T) {
	goal := &Goal{}
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			close(started)
			<-release
			return Response{Text: "initial", State: []byte("initial")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "steer one")
			return Response{Text: "first steering", State: []byte("steer-one")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "steer two")
			return Response{Text: "second steering", State: []byte("steer-two")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "steer-two" || len(request.Inputs) != 1 || request.Inputs[0].Kind != InputUser || !strings.Contains(request.Inputs[0].PlainText(), "keep going") {
				t.Fatalf("goal request = %+v", request)
			}
			goal.Clear()
			return Response{Text: "done"}, nil
		},
	}}
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal, Prompts: prompts})
	if err := goal.Set("keep going"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
			events = append(events, event)
		})
		done <- err
	}()
	<-started
	prompts.send(TextContent("steer one"), TextContent("steer two"))
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	continuations := slices.DeleteFunc(eventKinds(events), func(kind EventKind) bool { return kind != EventGoalContinuation })
	if len(continuations) != 1 {
		t.Fatalf("goal continued %d times", len(continuations))
	}
}

func TestEngineDoesNotInjectGoalAfterToolBatch(t *testing.T) {
	goal := &Goal{}
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{
				ToolCalls: []ToolCall{{ID: "tool-call", Name: "tool", Arguments: json.RawMessage(`{}`)}},
				State:     []byte("tool-state"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "tool-state" || len(request.Inputs) != 1 || request.Inputs[0].Kind != InputToolResult {
				t.Fatalf("tool continuation request = %+v", request)
			}
			goal.Clear()
			return Response{Text: "done"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{definitions: toolDefinitions("tool"), execute: func(context.Context, ToolCall) (ToolResult, error) {
		return ToolResult{Output: "tool result"}, nil
	}}, Options{Goal: goal})
	if err := goal.Set("keep going"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	if _, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
		events = append(events, event)
	}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(eventKinds(events), EventGoalContinuation) {
		t.Fatalf("goal was injected after tool batch: %v", eventKinds(events))
	}
}

func TestEngineClearGoalDuringToolBatchFinishesResultsAndStopsContinuation(t *testing.T) {
	goal := &Goal{}
	toolStarted := make(chan struct{})
	releaseTool := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{
				ToolCalls: []ToolCall{
					{ID: "one", Name: "tool", Arguments: json.RawMessage(`{}`)},
					{ID: "two", Name: "tool", Arguments: json.RawMessage(`{}`)},
				},
				State: []byte("tool-state"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "tool-state" || len(request.Inputs) != 2 || request.Inputs[0].Kind != InputToolResult || request.Inputs[1].Kind != InputToolResult {
				t.Fatalf("tool continuation request = %+v", request)
			}
			return Response{Text: "stopped"}, nil
		},
	}}
	executions := make(chan struct{}, 2)
	var startedOnce sync.Once
	engine := newTestEngine(t, provider, &fakeToolbox{definitions: toolDefinitions("tool"), execute: func(context.Context, ToolCall) (ToolResult, error) {
		executions <- struct{}{}
		startedOnce.Do(func() { close(toolStarted) })
		<-releaseTool
		return ToolResult{Output: "result"}, nil
	}}, Options{Goal: goal})
	if err := goal.Set("keep going"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
			events = append(events, event)
		})
		done <- err
	}()
	<-toolStarted
	goal.Clear()
	close(releaseTool)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(executions) != 2 || provider.calls != 2 || slices.Contains(eventKinds(events), EventGoalContinuation) {
		t.Fatalf("executions=%d calls=%d events=%v", len(executions), provider.calls, eventKinds(events))
	}
}

func TestEngineCompletionToolStopsGoalContinuation(t *testing.T) {
	goal := &Goal{}
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{
				ToolCalls: []ToolCall{{ID: "complete", Name: "update_goal", Arguments: json.RawMessage(`{"status":"complete"}`)}},
				State:     []byte("completion-state"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "completion-state" || len(request.Inputs) != 1 || request.Inputs[0].Kind != InputToolResult {
				t.Fatalf("completion continuation request = %+v", request)
			}
			return Response{Text: "complete"}, nil
		},
	}}
	toolbox := &fakeToolbox{definitions: toolDefinitions("update_goal"), execute: func(_ context.Context, call ToolCall) (ToolResult, error) {
		if call.Name != "update_goal" {
			t.Fatalf("tool = %q", call.Name)
		}
		return ToolResult{Output: "Goal marked complete."}, goal.End(GoalComplete)
	}}
	engine := newTestEngine(t, provider, toolbox, Options{Goal: goal})
	if err := goal.Set("finish"); err != nil {
		t.Fatal(err)
	}

	var events []Event
	result, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
		events = append(events, event)
	})
	if err != nil || result.Text != "complete" || provider.calls != 2 {
		t.Fatalf("result=%+v calls=%d error=%v", result, provider.calls, err)
	}
	state, ok := goal.State()
	if !ok || state.Status != GoalComplete || slices.Contains(eventKinds(events), EventGoalContinuation) {
		t.Fatalf("goal=%+v exists=%v events=%v", goal, ok, eventKinds(events))
	}
}

func TestEngineClearGoalDuringGenerationPreventsContinuation(t *testing.T) {
	goal := &Goal{}
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			close(started)
			<-release
			return Response{Text: "stopped"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal})
	if err := goal.Set("continue"); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
		done <- err
	}()
	<-started
	goal.Clear()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if provider.calls != 1 {
		t.Fatalf("provider calls = %d", provider.calls)
	}
}

func TestEngineStopsBlockedGoalUntilUserInput(t *testing.T) {
	goal := &Goal{}
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{Text: "which database?"}, goal.End(GoalBlocked)
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "use the test database")
			return Response{Text: "partial"}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || !strings.Contains(request.Inputs[0].PlainText(), "finish the migration") {
				t.Fatalf("goal continuation request = %+v", request)
			}
			return Response{Text: "done"}, goal.End(GoalComplete)
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal})
	if err := goal.Set("finish the migration"); err != nil {
		t.Fatal(err)
	}

	if _, err := engine.Run(context.Background(), TextContent("start"), discardEvents); err != nil || provider.calls != 1 {
		t.Fatalf("blocked run: calls=%d error=%v", provider.calls, err)
	}
	if state, _ := goal.State(); state.Status != GoalBlocked {
		t.Fatalf("blocked goal = %+v", state)
	}

	if _, err := engine.Run(context.Background(), TextContent("use the test database"), discardEvents); err != nil || provider.calls != 3 {
		t.Fatalf("unblocked run: calls=%d error=%v", provider.calls, err)
	}
}

func TestGoalEndRequiresActiveGoal(t *testing.T) {
	goal := &Goal{}
	if err := goal.End(GoalComplete); !errors.Is(err, ErrNoActiveGoal) {
		t.Fatalf("missing goal error = %v", err)
	}
	if err := goal.Set("finish"); err != nil {
		t.Fatal(err)
	}
	if err := goal.End(GoalComplete); err != nil {
		t.Fatal(err)
	}
	if err := goal.End(GoalBlocked); !errors.Is(err, ErrNoActiveGoal) {
		t.Fatalf("ended goal error = %v", err)
	}
}

func TestGoalReplacesObjective(t *testing.T) {
	goal := &Goal{}
	if err := goal.Set("first"); err != nil {
		t.Fatal(err)
	}
	if err := goal.Set("second"); err != nil {
		t.Fatal(err)
	}
	state, ok := goal.State()
	if !ok || state.Objective != "second" || state.Status != GoalActive {
		t.Fatalf("replacement goal = %+v, exists=%v", state, ok)
	}
}

func TestEngineFailureRetainsGoal(t *testing.T) {
	goal := &Goal{}
	failure := errors.New("provider failed")
	provider := streamingProviderFunc(func(context.Context, Request, TextSink, TextSink, ToolCallSink) (Response, error) {
		return Response{}, failure
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal})
	if err := goal.Set("continue"); err != nil {
		t.Fatal(err)
	}

	if _, err := engine.Run(context.Background(), TextContent("start"), discardEvents); !errors.Is(err, failure) {
		t.Fatalf("run error = %v", err)
	}
	state, ok := goal.State()
	if !ok || state.Objective != "continue" || state.Status != GoalActive {
		t.Fatalf("goal after failure = %+v, exists=%v", state, ok)
	}
}

func TestEngineCancellationRetainsGoal(t *testing.T) {
	goal := &Goal{}
	started := make(chan struct{})
	provider := streamingProviderFunc(func(ctx context.Context, _ Request, _ TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		close(started)
		<-ctx.Done()
		return Response{}, ctx.Err()
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal})
	if err := goal.Set("continue"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(ctx, TextContent("start"), discardEvents)
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v", err)
	}
	state, ok := goal.State()
	if !ok || state.Objective != "continue" || state.Status != GoalActive {
		t.Fatalf("goal after cancellation = %+v, exists=%v", state, ok)
	}
}
