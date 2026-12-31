package tool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/sandbox"
)

const waitForRelease = `while [ ! -e "$EUL_RELEASE" ]; do sleep 0.01; done; `

func newBackgroundBash(t *testing.T) (bashTool agent.Tool, manager *background.Manager, release func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release")
	t.Setenv("EUL_RELEASE", path)
	manager = background.NewManager(background.Checkpoint{})
	t.Cleanup(manager.Close)
	return NewBash(t.TempDir(), sandbox.Policy{Unrestricted: true}, manager), manager, func() {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func bashRun(t *testing.T, command string, wait int, steered <-chan struct{}) agent.ToolRun {
	t.Helper()
	arguments, err := json.Marshal(map[string]any{"command": command, "wait": wait, "network": true})
	if err != nil {
		t.Fatal(err)
	}
	run := testRun(string(arguments))
	run.Steered = steered
	return run
}

func closedChannel() <-chan struct{} {
	channel := make(chan struct{})
	close(channel)
	return channel
}

func fillCommandSlots(t *testing.T, manager *background.Manager) {
	t.Helper()
	for range background.MaxCommands {
		if _, err := manager.Start([]background.Job{commandJob("blocked", &tailCapture{}, func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		})}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBashMovesToBackgroundAndOutlivesTheCall(t *testing.T) {
	for _, test := range []struct {
		name    string
		wait    int
		steered <-chan struct{}
		output  string
	}{
		{name: "at the limit", wait: 1, output: "before"},
		{name: "on steering", wait: 60, steered: closedChannel(), output: "before"},
		{name: "at once", wait: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			bashTool, manager, release := newBackgroundBash(t)
			ctx, cancel := context.WithCancel(context.Background())
			started := time.Now()
			result, err := bashTool.Execute(ctx, bashRun(t, `printf 'before\n'; `+waitForRelease+`printf 'after\n'; exit 7`, test.wait, test.steered))
			cancel()
			if err != nil || result.IsError || !strings.Contains(result.Output, "command-1") || !strings.Contains(result.Output, test.output) {
				t.Fatalf("result = %+v, error = %v", result, err)
			}
			if result.Presentation == nil || !strings.Contains(result.Presentation.Outcome, "command-1") {
				t.Fatalf("presentation = %+v", result.Presentation)
			}
			if active := manager.Snapshot().Active; len(active) != 1 || active[0].Started.Sub(started) > 500*time.Millisecond {
				t.Fatalf("active = %+v", active)
			}

			release()
			waitForCompletions(t, manager, 1)
			completion := manager.Snapshot().PendingCompletions[0]
			if completion.Status != background.StateFailed || !strings.Contains(completion.Result, "before\nafter\n") || !strings.HasSuffix(completion.Result, "[exit status: 7]") {
				t.Fatalf("completion = %+v", completion)
			}
		})
	}
}

func TestBashBackgroundJobIsDescribedByLabel(t *testing.T) {
	for label, want := range map[string]string{"Start the server": "Start the server", "": "sleep 60"} {
		bashTool, manager, _ := newBackgroundBash(t)
		arguments, err := json.Marshal(map[string]any{"label": label, "command": "sleep 60", "wait": 0, "network": true})
		if err != nil {
			t.Fatal(err)
		}
		if result, err := bashTool.Execute(context.Background(), testRun(string(arguments))); err != nil || result.IsError {
			t.Fatalf("result = %+v, error = %v", result, err)
		}
		if active := manager.Snapshot().Active; len(active) != 1 || active[0].Description != want {
			t.Fatalf("active = %+v, want description %q", active, want)
		}
	}
}

func TestBashSteeringDoesNotMoveShortCommands(t *testing.T) {
	bashTool, manager, _ := newBackgroundBash(t)
	result, err := bashTool.Execute(context.Background(), bashRun(t, "sleep 0.1; printf done", 60, closedChannel()))
	if err != nil || result.IsError || !strings.Contains(result.Output, "done") || manager.Checkpoint().NextID != 0 {
		t.Fatalf("result = %+v, error = %v, checkpoint = %+v", result, err, manager.Checkpoint())
	}
}

func TestBashWithoutFreeSlot(t *testing.T) {
	bashTool, manager, _ := newBackgroundBash(t)
	fillCommandSlots(t, manager)

	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("EUL_STARTED", marker)
	result, err := bashTool.Execute(context.Background(), bashRun(t, `: > "$EUL_STARTED"`, 0, nil))
	if err != nil || !result.IsError {
		t.Fatalf("immediate result = %+v, error = %v", result, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("command started without a slot: %v", err)
	}

	result, err = bashTool.Execute(context.Background(), bashRun(t, "sleep 1.3; printf done", 60, closedChannel()))
	if err != nil || result.IsError || !strings.Contains(result.Output, "done") {
		t.Fatalf("steered result = %+v, error = %v", result, err)
	}

	result, err = bashTool.Execute(context.Background(), bashRun(t, "printf before; sleep 60", 1, nil))
	if err != nil || !result.IsError || !strings.Contains(result.Output, "before") {
		t.Fatalf("limit result = %+v, error = %v", result, err)
	}
}

func TestBashExitAndCancellationWinOverMoving(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	bash := bashTool{workspace: newWorkspace(t.TempDir()), background: manager}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for range 20 {
		process, err := bash.start("sleep 60", sandbox.AccessRequest{Unsandboxed: true}, &tailCapture{})
		if err != nil {
			t.Fatal(err)
		}
		id, killed := bash.await(canceled, process, "sleep", time.Nanosecond, closedChannel())
		if id != "" || killed == "" || !process.ended() {
			t.Fatalf("canceled command: id = %q, killed = %q, ended = %v", id, killed, process.ended())
		}

		id, killed = bash.await(context.Background(), process, "sleep", time.Nanosecond, closedChannel())
		if id != "" || killed != "" {
			t.Fatalf("ended command: id = %q, killed = %q", id, killed)
		}
	}
	if checkpoint := manager.Checkpoint(); checkpoint.NextID != 0 {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
}

func TestBashDeniedAccessStartsNoBackgroundCommand(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	cwd := t.TempDir()
	bashTool := NewBash(cwd, answerAll(cwd, errors.New("denied")), manager)

	result, err := bashTool.Execute(context.Background(), bashRun(t, "true", 0, nil))
	if err != nil || !result.IsError || manager.Checkpoint().NextID != 0 {
		t.Fatalf("result = %+v, error = %v, checkpoint = %+v", result, err, manager.Checkpoint())
	}
}

func TestBackgroundCommandProcessGroupIsKilled(t *testing.T) {
	for _, test := range []struct {
		name  string
		stop  func(*testing.T, *background.Manager)
		state background.State
	}{
		{name: "cancel", state: background.StateCanceled, stop: func(t *testing.T, manager *background.Manager) {
			if result := executeJSON(t, NewCancel(manager), map[string]any{"ids": []string{"command-1"}}); result.IsError {
				t.Fatalf("cancel result = %+v", result)
			}
		}},
		{name: "close", state: background.StateInterrupted, stop: func(_ *testing.T, manager *background.Manager) { manager.Close() }},
	} {
		t.Run(test.name, func(t *testing.T) {
			bashTool, manager, release := newBackgroundBash(t)
			directory := t.TempDir()
			ready, survived := filepath.Join(directory, "ready"), filepath.Join(directory, "survived")
			t.Setenv("EUL_READY", ready)
			t.Setenv("EUL_SURVIVED", survived)
			command := `(: > "$EUL_READY"; ` + waitForRelease + `: > "$EUL_SURVIVED") & wait`
			if result, err := bashTool.Execute(context.Background(), bashRun(t, command, 0, nil)); err != nil || result.IsError {
				t.Fatalf("result = %+v, error = %v", result, err)
			}
			waitForPath(t, ready)

			test.stop(t, manager)
			waitForCompletions(t, manager, 1)
			if completion := manager.Snapshot().PendingCompletions[0]; completion.Status != test.state || !strings.Contains(completion.Result, "exit status:") {
				t.Fatalf("completion = %+v", completion)
			}
			release()
			assertBashChildStopped(t, os.Getenv("EUL_RELEASE"), survived)
		})
	}
}

func TestBashWithoutBackgroundIgnoresSteering(t *testing.T) {
	bashTool := NewBash(t.TempDir(), sandbox.Policy{Unrestricted: true}, nil)
	result, err := bashTool.Execute(context.Background(), bashRun(t, "sleep 1.3; printf done", 60, closedChannel()))
	if err != nil || result.IsError || !strings.Contains(result.Output, "done") {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
}
