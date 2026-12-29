package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

type providerStep func(context.Context, Request, TextSink) (Response, error)

type providerFunc func(context.Context, Request, StreamObserver) (Response, error)

func (generate providerFunc) Generate(ctx context.Context, request Request, observer StreamObserver) (Response, error) {
	return generate(ctx, request, observer)
}

func (providerFunc) Compact(context.Context, Request) (CompactResponse, error) {
	return CompactResponse{}, errors.New("compaction is unavailable")
}

func streamingProviderFunc(generate func(context.Context, Request, TextSink, TextSink, ToolCallSink) (Response, error)) providerFunc {
	return func(ctx context.Context, request Request, observer StreamObserver) (Response, error) {
		return generate(ctx, request, observer.Text, observer.Reasoning, observer.ToolCall)
	}
}

type scriptedProvider struct {
	providerFunc
	t         *testing.T
	steps     []providerStep
	calls     int
	reasoning string
}

func (p *scriptedProvider) Generate(ctx context.Context, request Request, observer StreamObserver) (Response, error) {
	onText := observer.Text
	onReasoning := observer.Reasoning
	p.t.Helper()
	if p.calls >= len(p.steps) {
		p.t.Fatalf("unexpected provider call %d", p.calls+1)
	}
	if p.calls == 0 && p.reasoning != "" {
		onReasoning(p.reasoning)
	}

	step := p.steps[p.calls]
	p.calls++
	return step(ctx, request, onText)
}

type compactingProvider struct {
	Provider
	compact func(context.Context, Request) (CompactResponse, error)
}

func (p *compactingProvider) Compact(ctx context.Context, request Request) (CompactResponse, error) {
	return p.compact(ctx, request)
}

type testPrompts struct {
	mu     sync.Mutex
	queue  []Content
	queued chan struct{}
}

func newTestPrompts() *testPrompts {
	return &testPrompts{queued: make(chan struct{})}
}

func (prompts *testPrompts) send(contents ...Content) {
	prompts.mu.Lock()
	defer prompts.mu.Unlock()
	if len(prompts.queue) == 0 {
		close(prompts.queued)
	}
	prompts.queue = append(prompts.queue, contents...)
}

func (prompts *testPrompts) NextPrompt() (Content, bool) {
	prompts.mu.Lock()
	defer prompts.mu.Unlock()
	if len(prompts.queue) == 0 {
		return nil, false
	}
	next := prompts.queue[0]
	prompts.queue = prompts.queue[1:]
	return next, true
}

func (prompts *testPrompts) PromptQueued() <-chan struct{} {
	return prompts.queued
}

type fakeToolbox struct {
	definitions  []ToolDefinition
	presentation func(name, rawArguments string) ToolPresentation
	execute      func(context.Context, ToolCall) (ToolResult, error)
	run          func(context.Context, ToolCall, ToolRun) (ToolResult, error)
}

func (toolbox *fakeToolbox) tools() []Tool {
	tools := make([]Tool, len(toolbox.definitions))
	for index, definition := range toolbox.definitions {
		tools[index] = fakeTool{toolbox: toolbox, definition: definition}
	}
	return tools
}

type fakeTool struct {
	toolbox    *fakeToolbox
	definition ToolDefinition
}

func (tool fakeTool) Definition() ToolDefinition {
	return tool.definition
}

func (tool fakeTool) Presentation(rawArguments string) ToolPresentation {
	if tool.toolbox.presentation == nil {
		return ToolPresentation{}
	}
	return tool.toolbox.presentation(tool.definition.Name, rawArguments)
}

func (tool fakeTool) Execute(ctx context.Context, run ToolRun) (ToolResult, error) {
	call := ToolCall{Name: tool.definition.Name, Arguments: run.Arguments}
	switch {
	case tool.toolbox.run != nil:
		return tool.toolbox.run(ctx, call, run)
	case tool.toolbox.execute != nil:
		return tool.toolbox.execute(ctx, call)
	default:
		return ToolResult{}, fmt.Errorf("unexpected tool %q", call.Name)
	}
}

func toolDefinitions(names ...string) []ToolDefinition {
	definitions := make([]ToolDefinition, len(names))
	for index, name := range names {
		definitions[index] = ToolDefinition{Name: name}
	}
	return definitions
}

func TestEngineLeavesQueuedPromptsAfterFailure(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	failure := errors.New("provider failed")
	calls := 0
	provider := streamingProviderFunc(func(_ context.Context, request Request, _ TextSink, _ TextSink, _ ToolCallSink) (Response, error) {
		calls++
		if calls == 1 {
			close(started)
			<-release
			return Response{}, failure
		}
		want := []Input{NewTextInput("start"), NewTextInput("next")}
		if !reflect.DeepEqual(request.Inputs, want) {
			t.Fatalf("recovery inputs = %+v", request.Inputs)
		}
		return Response{Text: "recovered"}, nil
	})
	prompts := newTestPrompts()
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{Prompts: prompts})
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("start"), discardEvents)
		done <- err
	}()

	<-started
	prompts.send(TextContent("queued"))
	close(release)
	if err := <-done; !errors.Is(err, failure) {
		t.Fatalf("Run() error = %v", err)
	}
	if _, ok := prompts.NextPrompt(); !ok {
		t.Fatal("failed turn took the queued prompt")
	}
	result, err := engine.Run(context.Background(), TextContent("next"), discardEvents)
	if err != nil || result.Text != "recovered" {
		t.Fatalf("recovery result = %+v, error = %v", result, err)
	}
}

func TestEngineRejectsConcurrentOperations(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	provider := streamingProviderFunc(func(context.Context, Request, TextSink, TextSink, ToolCallSink) (Response, error) {
		close(started)
		<-release
		return Response{Text: "done"}, nil
	})
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("first"), discardEvents)
		done <- err
	}()
	<-started

	if _, err := engine.Run(context.Background(), TextContent("second"), discardEvents); !errors.Is(err, errEngineBusy) {
		t.Fatalf("concurrent Run() error = %v", err)
	}
	if err := engine.Compact(context.Background(), discardEvents); !errors.Is(err, errEngineBusy) {
		t.Fatalf("concurrent Compact() error = %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEngineUsesThinkingLevelChangedDuringRunForNextGeneration(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if request.ThinkingLevel != DefaultThinkingLevel {
				t.Fatalf("first thinking level = %q", request.ThinkingLevel)
			}
			close(started)
			<-release
			return Response{ToolCalls: []ToolCall{{ID: "tool", Name: "tool"}}}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if request.ThinkingLevel != ThinkingHigh {
				t.Fatalf("second thinking level = %q", request.ThinkingLevel)
			}
			return Response{Text: "done"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})

	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("first"), discardEvents)
		done <- err
	}()
	<-started
	if err := engine.settings.SetThinkingLevel(ThinkingHigh); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEngineUsesFastModeChangedDuringRunForNextGeneration(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if request.FastMode {
				t.Fatal("first generation used fast mode")
			}
			close(started)
			<-release
			return Response{ToolCalls: []ToolCall{{ID: "tool", Name: "tool"}}}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if !request.FastMode {
				t.Fatal("second generation did not use fast mode")
			}
			return Response{Text: "done"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})

	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), TextContent("first"), discardEvents)
		done <- err
	}()
	<-started
	engine.settings.SetFastMode(true)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestEngineSendsCurrentThinkingLevel(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if request.ThinkingLevel != DefaultThinkingLevel {
				t.Fatalf("default thinking level = %q", request.ThinkingLevel)
			}
			return Response{Text: "first"}, nil
		},
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if request.ThinkingLevel != ThinkingHigh {
				t.Fatalf("updated thinking level = %q", request.ThinkingLevel)
			}
			return Response{Text: "second"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})

	if _, err := engine.Run(context.Background(), TextContent("first"), discardEvents); err != nil {
		t.Fatal(err)
	}
	if err := engine.settings.SetThinkingLevel(ThinkingHigh); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Run(context.Background(), TextContent("second"), discardEvents); err != nil {
		t.Fatal(err)
	}
	if err := engine.settings.SetThinkingLevel("extreme"); err == nil {
		t.Fatal("invalid thinking level accepted")
	}
}

func TestEngineRejectsPreCanceledContext(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(context.Context, Request, TextSink) (Response, error) {
			t.Fatal("provider called for an already canceled run")
			return Response{}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := engine.Run(ctx, TextContent("canceled"), discardEvents); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
}

func TestEngineRunContent(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || request.Inputs[0].Content == nil || len(request.Inputs[0].Content) != 3 {
				t.Fatalf("inputs = %+v", request.Inputs)
			}
			parts := request.Inputs[0].Content
			image := parts[1].Image
			if parts[0].Text != "describe " || image == nil || image.MediaType != "image/png" || string(image.Data) != "png" || parts[2].Text != " please" {
				t.Fatalf("input = %+v", request.Inputs[0])
			}
			return Response{Text: "done"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	image := &Image{MediaType: "image/png", Data: []byte("png")}

	if _, err := engine.Run(context.Background(), Content{
		{Kind: ContentPartText, Text: "describe "},
		{Kind: ContentPartImage, Image: image},
		{Kind: ContentPartText, Text: " please"},
	}, discardEvents); err != nil {
		t.Fatal(err)
	}
}

func TestEnginePreservesTextOnlyContent(t *testing.T) {
	provider := &scriptedProvider{t: t, steps: []providerStep{
		func(_ context.Context, request Request, _ TextSink) (Response, error) {
			if len(request.Inputs) != 1 || request.Inputs[0].PlainText() != "beforeafter" || len(request.Inputs[0].Content) != 2 {
				t.Fatalf("input = %+v", request.Inputs)
			}
			return Response{Text: "done"}, nil
		},
	}}
	engine := newTestEngine(t, provider, &fakeToolbox{}, Options{})
	if _, err := engine.Run(context.Background(), Content{
		{Kind: ContentPartText, Text: "before"},
		{Kind: ContentPartText, Text: "after"},
	}, discardEvents); err != nil {
		t.Fatal(err)
	}
}

func newTestEngine(t *testing.T, provider Provider, toolbox *fakeToolbox, options Options) *Engine {
	t.Helper()
	return New(provider, toolbox.tools(), options)
}

func discardEvents(Event) {}

func assertUserInput(t *testing.T, request Request, text string) {
	t.Helper()
	if len(request.Inputs) != 1 || request.Inputs[0].Kind != InputUser || request.Inputs[0].PlainText() != text {
		t.Fatalf("user inputs = %+v, want one user input %q", request.Inputs, text)
	}
}

func toolNames(definitions []ToolDefinition) []string {
	names := make([]string, len(definitions))
	for i, definition := range definitions {
		names[i] = definition.Name
	}

	return names
}

func eventKinds(events []Event) []EventKind {
	kinds := make([]EventKind, len(events))
	for i, event := range events {
		kinds[i] = event.Kind
	}

	return kinds
}
