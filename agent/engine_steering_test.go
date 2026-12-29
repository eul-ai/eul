package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestEngineQueuesSteeringDuringGenerationOneAtATime(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			close(started)
			<-release
			return Response{Text: "initial", State: []byte("one")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "steer one")
			if string(request.State) != "one" {
				t.Fatalf("first steering state = %q", request.State)
			}
			return Response{Text: "handled one", State: []byte("two")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "steer two")
			if string(request.State) != "two" {
				t.Fatalf("second steering state = %q", request.State)
			}
			return Response{Text: "handled two", State: []byte("three")}, nil
		},
	}}
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Prompts: prompts})
	done := make(chan struct {
		result RunResult
		err    error
	}, 1)
	go func() {
		result, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
		done <- struct {
			result RunResult
			err    error
		}{result: result, err: err}
	}()

	<-started
	prompts.send(TextContent("steer one"), TextContent("steer two"))
	close(release)
	if outcome := <-done; outcome.err != nil || outcome.result.Text != "handled two" {
		t.Fatalf("result = %+v, error = %v", outcome.result, outcome.err)
	}
}

func TestEnginePreservesImageSteeringContent(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	want := Content{
		{Kind: ContentPartText, Text: "describe "},
		{Kind: ContentPartImage, Image: &Image{MediaType: "image/png", Data: []byte("png")}},
		{Kind: ContentPartText, Text: " please"},
	}
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			close(started)
			<-release
			return Response{Text: "initial", State: []byte("one")}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || !reflect.DeepEqual(request.Inputs[0], NewUserInput(want...)) {
				t.Fatalf("image steering input = %+v", request.Inputs)
			}
			return Response{Text: "done", State: []byte("two")}, nil
		},
	}}
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Prompts: prompts})
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
		done <- err
	}()

	<-started
	prompts.send(want)
	close(release)

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEngineDeliversSteeringAfterCompleteToolBatch(t *testing.T) {
	toolStarted := make(chan struct{})
	releaseTool := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			assertUserInput(t, request, "start")
			return Response{
				ToolCalls: []ToolCall{
					{ID: "one", Name: "first", Arguments: json.RawMessage(`{}`)},
					{ID: "two", Name: "second", Arguments: json.RawMessage(`{}`)},
				},
				State: []byte("tools"),
			}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			want := []Input{
				{Kind: InputToolResult, CallID: "one", Tool: "first", Text: "result first"},
				{Kind: InputToolResult, CallID: "two", Tool: "second", Text: "result second"},
				NewTextInput("redirect"),
			}
			if string(request.State) != "tools" || !reflect.DeepEqual(request.Inputs, want) {
				t.Fatalf("steered tool continuation = %+v", request)
			}
			return Response{Text: "redirected", State: []byte("done")}, nil
		},
	}}
	executions := make(chan struct{}, 2)
	var startedOnce sync.Once
	toolbox := &fakeToolbox{definitions: toolDefinitions("first", "second"), execute: func(_ context.Context, call ToolCall) (ToolResult, error) {
		executions <- struct{}{}
		startedOnce.Do(func() { close(toolStarted) })
		<-releaseTool
		return ToolResult{Output: "result " + call.Name}, nil
	}}
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, toolbox, Options{Prompts: prompts})
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
		done <- err
	}()

	<-toolStarted
	prompts.send(TextContent("redirect"))
	close(releaseTool)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(executions) != 2 {
		t.Fatalf("tool executions = %d", len(executions))
	}
}

func TestEngineLeavesQueuedPromptsAfterCancellation(t *testing.T) {
	started := make(chan struct{})
	provider := streamingProviderFunc(func(ctx context.Context, _ Request, _ TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		close(started)
		<-ctx.Done()
		return Response{}, ctx.Err()
	})
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Prompts: prompts})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(ctx, TextContent("start"), discardEvents)
		done <- err
	}()

	<-started
	prompts.send(TextContent("queued"))
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
	if _, ok := prompts.NextPrompt(); !ok {
		t.Fatal("canceled turn took the queued prompt")
	}
}
