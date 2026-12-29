package tool

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
)

func TestWaitDefaultTimeout(t *testing.T) {
	if defaultWaitTimeout != 30*time.Second || defaultWaitTimeoutMS != 30_000 {
		t.Fatalf("default wait timeout = %s (%dms)", defaultWaitTimeout, defaultWaitTimeoutMS)
	}
	if required := decodeSchema(t, waitDefinition.Parameters).Required; !slices.Equal(required, []string{"timeout_ms"}) {
		t.Fatalf("required wait arguments = %v", required)
	}
}

func TestWaitPresentationShowsProvidedTimeout(t *testing.T) {
	wait := NewWait(nil)

	defaultPresentation := wait.Presentation(`{"timeout_ms":null}`)
	if defaultPresentation.Arguments != "" {
		t.Fatalf("default presentation = %+v", defaultPresentation)
	}

	customPresentation := wait.Presentation(`{"timeout_ms":1500}`)
	if !strings.Contains(customPresentation.Arguments, (1500 * time.Millisecond).String()) {
		t.Fatalf("custom presentation = %+v", customPresentation)
	}
}

func TestWaitIsSynchronizationOnly(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	wait := NewWait(manager)

	startSubagent(t, manager, "inspect", func(context.Context, func(agent.Usage)) (string, error) {
		return "research result", nil
	})
	result, err := wait.Execute(context.Background(), testRun(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("wait result = %+v, error = %v", result, err)
	}
	if len(manager.Snapshot().PendingCompletions) != 1 {
		t.Fatal("wait drained inbox")
	}
}

func TestWaitTimesOutWithoutCancelingJob(t *testing.T) {
	release := make(chan struct{})
	jobDone := make(chan struct{})
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	startSubagent(t, manager, "inspect", func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		defer close(jobDone)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "done", nil
		}
	})
	wait := NewWait(manager)

	result, err := wait.Execute(context.Background(), testRun(`{"timeout_ms":1}`))
	if err != nil || result.IsError || result.Presentation == nil || !strings.Contains(result.Presentation.Arguments, time.Millisecond.String()) {
		t.Fatalf("wait result = %+v, error = %v", result, err)
	}
	select {
	case <-jobDone:
		t.Fatal("timed out wait canceled job")
	default:
	}

	close(release)
	result, err = wait.Execute(context.Background(), testRun(`{"timeout_ms":1000}`))
	if err != nil || result.IsError {
		t.Fatalf("completion wait result = %+v, error = %v", result, err)
	}
}

func TestWaitValidatesTimeout(t *testing.T) {
	wait := NewWait(nil)

	for _, arguments := range []string{
		`{"timeout_ms":0}`,
		`{"timeout_ms":-1}`,
		`{"timeout_ms":3600001}`,
		`{"other":1}`,
	} {
		result, err := wait.Execute(context.Background(), testRun(arguments))
		if err != nil || !result.IsError {
			t.Fatalf("arguments = %s, result = %+v, error = %v", arguments, result, err)
		}
	}
}

func TestInboxBatchesAndAcknowledgesCompletions(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	for _, description := range []string{"first", "second"} {
		startSubagent(t, manager, description, func(context.Context, func(agent.Usage)) (string, error) {
			return strings.Repeat("x", 32*1024), nil
		})
	}
	waitForCompletions(t, manager, 2)

	inbox := NewInbox(manager)
	batch := inbox.Snapshot()
	if batch.Instructions != "" {
		t.Fatalf("instructions without active subagents = %q", batch.Instructions)
	}
	if len(batch.MessageIDs) != 1 || len(batch.Text) > maxNotificationBytes {
		t.Fatalf("batch IDs = %v, bytes = %d", batch.MessageIDs, len(batch.Text))
	}
	if !strings.Contains(batch.Text, "\n<background_notifications>\n[") || !strings.HasSuffix(batch.Text, "]\n</background_notifications>") {
		t.Fatalf("batch = %q", batch.Text)
	}
	if err := inbox.Acknowledge(batch); err != nil {
		t.Fatal(err)
	}
	remaining := inbox.Snapshot()
	if len(remaining.MessageIDs) != 1 || remaining.MessageIDs[0] == batch.MessageIDs[0] {
		t.Fatalf("remaining batch = %+v", remaining)
	}
	if err := inbox.Acknowledge(remaining); err != nil {
		t.Fatal(err)
	}
	if empty := inbox.Snapshot(); len(empty.MessageIDs) != 0 || empty.Text != "" {
		t.Fatalf("acknowledged completions remain pending: %+v", empty)
	}
}

func TestInboxInstructionsListActiveSubagents(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	startSubagent(t, manager, "inspect scheduler", func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})

	instructions := NewInbox(manager).Snapshot().Instructions
	for _, expected := range []string{"subagent-1", "inspect scheduler", waitToolName} {
		if !strings.Contains(instructions, expected) {
			t.Fatalf("instructions omit %q:\n%s", expected, instructions)
		}
	}
}

func TestWaitListsActiveWorkWithLatestOutput(t *testing.T) {
	manager := background.NewManager(background.Checkpoint{})
	defer manager.Close()
	startSubagent(t, manager, "inspect scheduler", func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if _, err := manager.Start([]background.Job{commandJob("serve", &tailCapture{data: []byte("old\n" + strings.Repeat("\n", latestOutputLines) + "listening\n")}, func(ctx context.Context) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})}); err != nil {
		t.Fatal(err)
	}

	result, err := NewWait(manager).Execute(context.Background(), testRun(`{"timeout_ms":1}`))
	if err != nil || result.IsError {
		t.Fatalf("wait result = %+v, error = %v", result, err)
	}
	for _, expected := range []string{"subagent-1", "inspect scheduler", "command-2", "serve", "listening"} {
		if !strings.Contains(result.Output, expected) {
			t.Fatalf("wait result omits %q:\n%s", expected, result.Output)
		}
	}
	if strings.Contains(result.Output, "old") {
		t.Fatalf("wait result includes earlier output:\n%s", result.Output)
	}

	if instructions := NewInbox(manager).Snapshot().Instructions; strings.Contains(instructions, "command-2") {
		t.Fatalf("instructions list a command:\n%s", instructions)
	}
}

func startSubagent(t *testing.T, manager *background.Manager, description string, run func(context.Context, func(agent.Usage)) (string, error)) {
	t.Helper()
	if _, err := manager.Start([]background.Job{{Kind: background.KindSubagent, Description: description, Run: run}}); err != nil {
		t.Fatal(err)
	}
}

func waitForCompletions(t *testing.T, manager *background.Manager, count int) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		changes := manager.Changes()
		if len(manager.Snapshot().PendingCompletions) == count {
			return
		}
		select {
		case <-changes:
		case <-timeout:
			t.Fatalf("pending completions = %d, want %d", len(manager.Snapshot().PendingCompletions), count)
		}
	}
}
