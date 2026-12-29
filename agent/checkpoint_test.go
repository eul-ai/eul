package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestEngineCheckpointRoundTrip(t *testing.T) {
	goal := &Goal{}
	engine := newTestEngine(t, &scriptedProvider{t: t}, &fakeToolbox{}, Options{Goal: goal})
	engine.conversation.state = []byte("provider-state")
	engine.conversation.usage = Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12}
	engine.conversation.inputs = []Input{
		{Kind: InputUser, Content: Content{
			{Kind: ContentPartText, Text: "pending user"},
			{Kind: ContentPartImage, Image: &Image{MediaType: "image/png", Data: []byte("png")}},
		}},
		{Kind: InputToolResult, Text: "result", CallID: "call", Tool: "read"},
	}
	if err := goal.Set("finish migration"); err != nil {
		t.Fatal(err)
	}
	if err := goal.End(GoalComplete); err != nil {
		t.Fatal(err)
	}

	checkpoint, err := engine.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Checkpoint
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}

	restoredGoal := &Goal{}
	restored := newTestEngine(t, &scriptedProvider{t: t}, &fakeToolbox{}, Options{Goal: restoredGoal, Checkpoint: decoded})
	if string(restored.conversation.state) != "provider-state" {
		t.Fatalf("state = %q", restored.conversation.state)
	}
	wantInputs := []Input{
		{Kind: InputUser, Content: Content{
			{Kind: ContentPartText, Text: "pending user"},
			{Kind: ContentPartImage, Image: &Image{MediaType: "image/png", Data: []byte("png")}},
		}},
		{Kind: InputToolResult, Text: "result", CallID: "call", Tool: "read"},
	}
	if !reflect.DeepEqual(restored.conversation.inputs, wantInputs) || restored.conversation.usage.TotalTokens != 12 {
		t.Fatalf("inputs=%+v usage=%+v", restored.conversation.inputs, restored.conversation.usage)
	}
	state, ok := restoredGoal.State()
	if !ok || state.Objective != "finish migration" || state.Status != GoalComplete {
		t.Fatalf("goal=%+v exists=%v", state, ok)
	}
}

func TestEngineSavesAtResumableBoundaries(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{
				State:     []byte("tools"),
				ToolCalls: []ToolCall{{ID: "call", Name: "read", Arguments: json.RawMessage(`{}`)}},
				Usage:     Usage{TotalTokens: 10},
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if string(request.State) != "tools" || len(request.Inputs) != 1 || request.Inputs[0].Kind != InputToolResult {
				t.Fatalf("continuation request = %+v", request)
			}
			return Response{Text: "done", State: []byte("done"), Usage: Usage{TotalTokens: 12}}, nil
		},
	}}
	const saved EventKind = "saved"
	var steps []EventKind
	var states []string
	engine := newTestEngine(t, provider, &fakeToolbox{definitions: toolDefinitions("read"), execute: func(context.Context, ToolCall) (ToolResult, error) {
		return ToolResult{Output: "contents"}, nil
	}}, Options{Save: func(checkpoint Checkpoint) error {
		steps = append(steps, saved)
		states = append(states, string(checkpoint.State))
		return nil
	}})

	if _, err := engine.Run(context.Background(), TextContent("start"), func(event Event) {
		steps = append(steps, event.Kind)
	}); err != nil {
		t.Fatal(err)
	}
	want := []EventKind{
		EventContextUsage,
		EventToolStart,
		EventToolExecute,
		EventToolEnd,
		saved,
		EventContextUsage,
		saved,
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %v, want %v", steps, want)
	}
	if !slices.Equal(states, []string{"tools", "done"}) {
		t.Fatalf("saved states = %q", states)
	}
}

func TestCheckpointFailureStopsGoalContinuation(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{Text: "partial", State: []byte("partial")}, nil
		},
	}}
	goal := &Goal{}
	persistErr := errors.New("persist failed")
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Goal: goal, Save: func(Checkpoint) error { return persistErr }})
	if err := goal.Set("continue"); err != nil {
		t.Fatal(err)
	}

	_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
	if !errors.Is(err, persistErr) || provider.calls != 1 {
		t.Fatalf("error=%v provider calls=%d", err, provider.calls)
	}
}
