package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/subagent"
	"github.com/eul-ai/eul/tool"
)

func TestAgentSessionWiresModelAndTools(t *testing.T) {
	cwd := t.TempDir()
	projectInstructions := "Run focused tests before finishing."
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte(projectInstructions), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotRequest agent.Request
	backendRuntime := testBackendRuntime(providerFunction(func(_ context.Context, request agent.Request, sink agent.TextSink) (agent.Response, error) {
		gotRequest = request
		sink("answer")
		return agent.Response{Text: "answer"}, nil
	}))

	opened := startTestSession(t, testLauncher(t, cwd, backendRuntime), session.Settings{
		ThinkingLevel:    agent.ThinkingXHigh,
		FastMode:         true,
		WorkingDirectory: cwd,
	})
	if err := opened.run("test prompt"); err != nil {
		t.Fatal(err)
	}
	answered := transcriptHas(opened, session.EntryAssistant, "answer")
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}

	if gotRequest.Model != "gpt-5.6-sol" || gotRequest.ThinkingLevel != agent.ThinkingXHigh || !gotRequest.FastMode || len(gotRequest.Inputs) != 1 || gotRequest.Inputs[0].PlainText() != "test prompt" {
		t.Fatalf("request = %+v", gotRequest)
	}
	if !answered {
		t.Fatal("transcript omits the answer")
	}
	if !strings.Contains(gotRequest.Instructions, projectInstructions) || !strings.Contains(gotRequest.Instructions, filepath.ToSlash(filepath.Join(cwd, "AGENTS.md"))) || strings.Count(gotRequest.Instructions, filepath.ToSlash(cwd)) < 2 {
		t.Fatalf("instructions omit project context:\n%s", gotRequest.Instructions)
	}
	names := make([]string, len(gotRequest.Tools))
	for i, definition := range gotRequest.Tools {
		names[i] = definition.Name
	}
	wantNames := []string{"bash", "cancel", "edit", "launch_subagents", "read", "update_goal", "wait", "write"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("tools = %v, want %v", names, wantNames)
	}
}

func TestAgentSessionLaunchesAndWaitsForConcurrentSubagents(t *testing.T) {
	cwd := t.TempDir()
	projectInstructions := "Follow project instructions."
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte(projectInstructions), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	subagentRequests := make([]agent.Request, 0, 2)
	subagentsStarted := make(chan struct{})
	releaseSubagents := make(chan struct{})
	mainCalls := 0
	mainInstructions := ""
	mainProvider := providerFunction(func(_ context.Context, request agent.Request, sink agent.TextSink) (agent.Response, error) {
		mainCalls++
		if mainCalls == 1 {
			mainInstructions = request.Instructions
		}
		if request.Instructions != mainInstructions {
			t.Fatalf("active subagents changed the instructions:\n%s", request.Instructions)
		}
		switch mainCalls {
		case 1:
			if request.ThinkingLevel != agent.ThinkingHigh {
				t.Fatalf("main thinking level = %q", request.ThinkingLevel)
			}
			definitions := make(map[string]agent.ToolDefinition, len(request.Tools))
			for _, definition := range request.Tools {
				definitions[definition.Name] = definition
			}
			if definitions["launch_subagents"].Name != "launch_subagents" || definitions["wait"].Name != "wait" || definitions["cancel"].Name != "cancel" {
				t.Fatalf("subagent definitions = %+v", definitions)
			}
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "launch",
				Name:      "launch_subagents",
				Arguments: []byte(`{"tasks":[{"description":"review alpha","prompt":"review alpha","model_profile":"fast","thinking_level":"minimal"},{"description":"review beta","prompt":"review beta","model_profile":"balanced","thinking_level":"medium"}]}`),
			}}}, nil
		case 2:
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != agent.InputToolResult || request.Inputs[0].Tool != "launch_subagents" {
				t.Fatalf("launch continuation inputs = %+v", request.Inputs)
			}
			if request.Inputs[0].CallID != "launch" || request.Inputs[0].IsError {
				t.Fatalf("launch result = %+v", request.Inputs[0])
			}
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "read",
				Name:      "read",
				Arguments: []byte(`{"path":"AGENTS.md"}`),
			}}}, nil
		case 3:
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != agent.InputToolResult || request.Inputs[0].Tool != "read" || !strings.Contains(request.Inputs[0].PlainText(), projectInstructions) {
				t.Fatalf("independent continuation inputs = %+v", request.Inputs)
			}
			<-subagentsStarted
			close(releaseSubagents)
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "wait",
				Name:      "wait",
				Arguments: []byte(`{}`),
			}}}, nil
		case 4:
			if len(request.Inputs) != 2 || request.Inputs[0].Kind != agent.InputToolResult || request.Inputs[0].CallID != "wait" || request.Inputs[0].Tool != "wait" || request.Inputs[0].IsError || request.Inputs[1].Kind != agent.InputInbox || !strings.Contains(request.Inputs[1].PlainText(), "finding for review") {
				t.Fatalf("wait continuation inputs = %+v", request.Inputs)
			}
			sink("combined answer")
			return agent.Response{Text: "combined answer"}, nil
		case 5:
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != agent.InputInbox || !strings.Contains(request.Inputs[0].PlainText(), "finding for review") {
				t.Fatalf("late completion inputs = %+v", request.Inputs)
			}
			return agent.Response{Text: "combined answer"}, nil
		default:
			t.Fatalf("unexpected main provider call %d", mainCalls)
			return agent.Response{}, nil
		}
	})
	subagentProvider := providerFunction(func(_ context.Context, request agent.Request, _ agent.TextSink) (agent.Response, error) {
		mu.Lock()
		subagentRequests = append(subagentRequests, request)
		if len(subagentRequests) == cap(subagentRequests) {
			close(subagentsStarted)
		}
		mu.Unlock()
		if len(request.Inputs) != 1 {
			t.Fatalf("subagent inputs = %+v", request.Inputs)
		}
		<-releaseSubagents
		return agent.Response{Text: "finding for " + request.Inputs[0].PlainText()}, nil
	})
	backendRuntime := testBackendRuntime(providerFunction(func(ctx context.Context, request agent.Request, sink agent.TextSink) (agent.Response, error) {
		if request.Model == "model" {
			return mainProvider(ctx, request, sink)
		}
		return subagentProvider(ctx, request, sink)
	}))

	opened := startTestSession(t, testLauncher(t, cwd, backendRuntime), session.Settings{
		Models:           backend.Models{Main: "model", Fast: "fast-model", Balanced: "balanced-model"},
		ThinkingLevel:    agent.ThinkingHigh,
		FastMode:         true,
		WorkingDirectory: cwd,
	})
	if err := opened.run("review in parallel"); err != nil {
		t.Fatal(err)
	}
	answered := transcriptHas(opened, session.EntryAssistant, "combined answer")
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	if !answered || mainCalls < 4 || mainCalls > 5 {
		t.Fatalf("answered = %v, main calls = %d", answered, mainCalls)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(subagentRequests) != 2 {
		t.Fatalf("subagent requests = %d", len(subagentRequests))
	}
	var tasks []string
	for _, request := range subagentRequests {
		task := request.Inputs[0].PlainText()
		switch task {
		case "review alpha":
			if request.Model != "fast-model" || request.ThinkingLevel != agent.ThinkingMinimal {
				t.Fatalf("alpha subagent request = %+v", request)
			}
		case "review beta":
			if request.Model != "balanced-model" || request.ThinkingLevel != agent.ThinkingMedium {
				t.Fatalf("beta subagent request = %+v", request)
			}
		default:
			t.Fatalf("unexpected subagent request = %+v", request)
		}
		if !request.FastMode || !strings.Contains(request.Instructions, projectInstructions) || strings.Count(request.Instructions, filepath.ToSlash(cwd)) < 2 {
			t.Fatalf("subagent request = %+v", request)
		}
		names := make([]string, len(request.Tools))
		for index, definition := range request.Tools {
			names[index] = definition.Name
		}
		wantNames := []string{"bash", "read"}
		if !slices.Equal(names, wantNames) {
			t.Fatalf("subagent tools = %v, want %v", names, wantNames)
		}
		tasks = append(tasks, task)
	}
	slices.Sort(tasks)
	if !slices.Equal(tasks, []string{"review alpha", "review beta"}) {
		t.Fatalf("subagent tasks = %v", tasks)
	}
}

func TestSubagentWaitIsInterruptedBySteeringWithoutCancelingSubagent(t *testing.T) {
	release := make(chan struct{})
	subagentDone := make(chan struct{})
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	run := func(ctx context.Context, _ subagent.Task, _ func(agent.Usage)) (string, error) {
		defer close(subagentDone)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "done", nil
		}
	}

	thinkingLevels := map[subagent.Profile][]agent.ThinkingLevel{subagent.ProfileMain: agent.ThinkingLevels()}
	tools := []agent.Tool{
		tool.NewLaunchSubagents(manager, run, thinkingLevels, agent.NewSettings(agent.ThinkingMedium, false)),
		tool.NewWait(manager),
	}
	calls := 0
	provider := providerFunction(func(_ context.Context, request agent.Request, _ agent.TextSink) (agent.Response, error) {
		calls++
		switch calls {
		case 1:
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "launch",
				Name:      "launch_subagents",
				Arguments: json.RawMessage(`{"tasks":[{"description":"inspect","prompt":"inspect"}]}`),
			}}}, nil
		case 2:
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "wait",
				Name:      "wait",
				Arguments: json.RawMessage(`{"timeout_ms":1000}`),
			}}}, nil
		case 3:
			if len(request.Inputs) != 2 || request.Inputs[0].Kind != agent.InputToolResult || request.Inputs[0].CallID != "wait" || request.Inputs[0].Tool != "wait" || request.Inputs[1].Kind != agent.InputUser || request.Inputs[1].PlainText() != "redirect" {
				return agent.Response{}, fmt.Errorf("steering request = %+v", request)
			}
			return agent.Response{Text: "redirected"}, nil
		default:
			return agent.Response{}, fmt.Errorf("unexpected provider call %d", calls)
		}
	})
	queued := make(chan struct{})
	prompts := make(chan agent.Content, 1)
	engine := agent.New(provider, tools, agent.Options{Model: "model", Inbox: tool.NewInbox(manager), Prompts: testPrompts{prompts: prompts, queued: queued}})

	waitStarted := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := engine.Run(context.Background(), agent.Content{{Kind: agent.ContentPartText, Text: "start"}}, func(event agent.Event) {
			if event.Kind == agent.EventToolStart && event.Call.Name == "wait" {
				close(waitStarted)
			}
		})
		done <- err
	}()
	<-waitStarted
	prompts <- agent.TextContent("redirect")
	close(queued)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-subagentDone:
		t.Fatal("steering interruption canceled subagent")
	default:
	}

	close(release)
	<-subagentDone
}
