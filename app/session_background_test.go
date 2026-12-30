package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
)

func TestSteeredCommandContinuesAcrossTurns(t *testing.T) {
	cwd := t.TempDir()
	release := filepath.Join(cwd, "release")
	command := fmt.Sprintf("printf before; until [ -e %q ]; do sleep 0.01; done; printf after", release)
	arguments, err := json.Marshal(map[string]any{"command": command, "wait": 60, "network": false})
	if err != nil {
		t.Fatal(err)
	}

	var requests []agent.Request
	launcher := testLauncher(t, cwd, testBackendRuntime(providerFunction(func(_ context.Context, request agent.Request, _ agent.TextSink) (agent.Response, error) {
		requests = append(requests, request)
		if len(requests) == 1 {
			return agent.Response{ToolCalls: []agent.ToolCall{{ID: "build", Name: "bash", Arguments: arguments}}}, nil
		}
		return agent.Response{Text: "answer"}, nil
	})))
	launcher.noSandbox = true
	opened := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()

	if _, err := opened.Send(agent.TextContent("build")); err != nil {
		t.Fatal(err)
	}
	if err := opened.run("redirect"); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	inputs := requests[1].Inputs
	if len(inputs) != 2 || inputs[0].CallID != "build" || inputs[0].IsError || !strings.Contains(inputs[0].PlainText(), "command-1") || !strings.Contains(inputs[0].PlainText(), "before") || inputs[1].Kind != agent.InputUser || inputs[1].PlainText() != "redirect" {
		t.Fatalf("steered inputs = %+v", inputs)
	}
	if requests[1].Instructions != requests[0].Instructions {
		t.Fatal("a background command changed the instructions")
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	status := opened.waitJobs(t, func(status background.Status) bool { return len(status.PendingCompletions) == 1 })
	if completion := status.PendingCompletions[0]; completion.Status != background.StateComplete {
		t.Fatalf("completion = %+v", completion)
	}
	if entries, _ := opened.Sync(nil); !hasJob(entries, session.EntryTool, "command-1") {
		t.Fatalf("entries = %+v", entries)
	}
	if err := opened.run("continue"); err != nil {
		t.Fatal(err)
	}
	inputs = requests[2].Inputs
	if len(requests) != 3 || len(inputs) != 2 || inputs[0].PlainText() != "continue" || inputs[1].Kind != agent.InputInbox || !strings.Contains(inputs[1].PlainText(), "beforeafter") || !strings.Contains(inputs[1].PlainText(), "exit status: 0") {
		t.Fatalf("delivery inputs = %+v", inputs)
	}
}
