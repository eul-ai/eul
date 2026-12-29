package background

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
)

func TestTerminalTransitionQueuesCompletionAndFreesCapacity(t *testing.T) {
	releases := make(chan struct{}, MaxSubagents+1)
	manager := NewManager(Checkpoint{})
	run := func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-releases:
			return "result", nil
		}
	}
	defer manager.Close()

	if _, err := manager.Start(testJobs(MaxSubagents, run)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Start(testJobs(1, run)); err == nil {
		t.Fatal("fifth active subagent was accepted")
	}

	releases <- struct{}{}
	waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 1 })
	if _, err := manager.Start(testJobs(1, run)); err != nil {
		t.Fatalf("completion did not free capacity: %v", err)
	}
	completions := manager.Snapshot().PendingCompletions
	if len(completions) != 1 || !strings.Contains(completions[0].Result, "result") {
		t.Fatalf("completions = %+v", completions)
	}
}

func TestRejectedStartDoesNotMutate(t *testing.T) {
	manager := NewManager(Checkpoint{})
	defer manager.Close()

	if _, err := manager.Start(testJobs(MaxSubagents+1, nil)); err == nil {
		t.Fatal("too many jobs accepted")
	}
	checkpoint := manager.Checkpoint()
	if checkpoint.NextID != 0 || len(checkpoint.Completions) != 0 {
		t.Fatalf("manager mutated after rejection: %+v", checkpoint)
	}
}

func TestCancelValidatesIDsAtomically(t *testing.T) {
	release := make(chan struct{})
	manager := NewManager(Checkpoint{})
	defer manager.Close()

	jobs, err := manager.Start(testJobs(2, func(context.Context, func(agent.Usage)) (string, error) {
		<-release
		return "", nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{
		nil,
		{""},
		{"missing"},
		{jobs[0].ID, "missing"},
		{"1", "2", "3", "4", "5"},
	} {
		if _, err := manager.Cancel(ids); err == nil {
			t.Fatalf("invalid IDs accepted: %v", ids)
		}
		status := manager.Snapshot().Active
		if len(status) != 2 || status[0].State != StateRunning || status[1].State != StateRunning {
			t.Fatalf("cancel partially mutated jobs for %v: %+v", ids, status)
		}
	}

	close(release)
}

func TestCompleteFailedAndCanceledJobsQueueTerminalNotifications(t *testing.T) {
	canceled := make(chan struct{})
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	jobs, err := manager.Start([]Job{
		{Kind: KindSubagent, Description: "complete", Run: returning("done", nil)},
		{Kind: KindSubagent, Description: "failed", Run: returning("failed", errors.New("failed"))},
		{Kind: KindSubagent, Description: "cancel", Run: func(ctx context.Context, _ func(agent.Usage)) (string, error) {
			close(canceled)
			<-ctx.Done()
			return "", ctx.Err()
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-canceled
	if _, err := manager.Cancel([]string{jobs[2].ID}); err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 3 })
	states := make(map[State]bool, 3)
	for _, completion := range status.PendingCompletions {
		states[completion.Status] = true
	}
	if !states[StateComplete] || !states[StateFailed] || !states[StateCanceled] {
		t.Fatalf("awaiting = %+v", status.PendingCompletions)
	}
}

func TestWaitBlocksUntilCompletionAndDoesNotDrainInbox(t *testing.T) {
	release := make(chan struct{})
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	if _, err := manager.Start(testJobs(1, func(context.Context, func(agent.Usage)) (string, error) {
		<-release
		return "done", nil
	})); err != nil {
		t.Fatal(err)
	}

	type waitResult struct {
		outcome WaitOutcome
		err     error
	}
	waitDone := make(chan waitResult, 1)
	go func() {
		outcome, err := manager.Wait(context.Background(), nil)
		waitDone <- waitResult{outcome: outcome, err: err}
	}()
	select {
	case result := <-waitDone:
		t.Fatalf("wait returned early: %+v", result)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if result := <-waitDone; result.err != nil || result.outcome != WaitCompletion {
		t.Fatalf("wait result = %+v", result)
	}
	if len(manager.Snapshot().PendingCompletions) != 1 {
		t.Fatal("wait drained inbox")
	}
}

func TestWaitCancellationDoesNotCancelJob(t *testing.T) {
	release := make(chan struct{})
	jobDone := make(chan struct{})
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	if _, err := manager.Start(testJobs(1, func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		defer close(jobDone)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "done", nil
		}
	})); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := manager.Wait(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait error = %v", err)
	}
	select {
	case <-jobDone:
		t.Fatal("canceled wait canceled job")
	default:
	}

	close(release)
	if outcome, err := manager.Wait(context.Background(), nil); err != nil || outcome != WaitCompletion {
		t.Fatalf("wait outcome = %v, error = %v", outcome, err)
	}
	<-jobDone
}

func TestInboxBoundsDescriptionAndResult(t *testing.T) {
	result := strings.Repeat("<", maxCompletionBytes) + strings.Repeat("\né", maxCompletionLines+100)
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	if _, err := manager.Start([]Job{{Kind: KindSubagent, Description: strings.Repeat("description", 1_000), Run: returning(result, nil)}}); err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 1 })
	completion := status.PendingCompletions[0]
	encoded, err := json.Marshal(completion)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Count(completion.Result, "\n") + 1
	if len(completion.Description) > maxDescriptionBytes || len(encoded) > maxCompletionBytes || lines > maxCompletionLines {
		t.Fatalf("description bytes = %d, completion bytes = %d, result lines = %d", len(completion.Description), len(encoded), lines)
	}
}

func TestInboxAcknowledgesOnlyExactPrefix(t *testing.T) {
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	if _, err := manager.Start(testJobs(2, returning("done", nil))); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 2 })

	completions := manager.Snapshot().PendingCompletions
	ids := make([]string, len(completions))
	for index, completion := range completions {
		ids[index] = completion.ID
	}
	bad := []string{ids[1], ids[0]}
	if err := manager.AcknowledgeCompletions(bad); err == nil {
		t.Fatal("mismatched acknowledgement succeeded")
	}
	if err := manager.AcknowledgeCompletions(ids); err != nil {
		t.Fatal(err)
	}
	if next := manager.Snapshot().PendingCompletions; len(next) != 0 {
		t.Fatalf("pending completions = %+v", next)
	}
}

func TestAcknowledgeCompletionsAfterClose(t *testing.T) {
	manager := NewManager(Checkpoint{})
	if _, err := manager.Start(testJobs(1, returning("done", nil))); err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 1 })
	manager.Close()

	if err := manager.AcknowledgeCompletions([]string{status.PendingCompletions[0].ID}); err != nil {
		t.Fatal(err)
	}
}

func TestKindsHaveSeparateLimitsAndSharedIDs(t *testing.T) {
	manager := NewManager(Checkpoint{})
	defer manager.Close()
	block := func(ctx context.Context, _ func(agent.Usage)) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}

	if _, err := manager.Start(testJobs(MaxSubagents, block)); err != nil {
		t.Fatal(err)
	}
	for index := range MaxCommands {
		jobs, err := manager.Start([]Job{{Kind: KindCommand, Description: "command", Run: block}})
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf("command-%d", MaxSubagents+index+1); jobs[0].ID != want {
			t.Fatalf("job ID = %q, want %q", jobs[0].ID, want)
		}
	}
	if _, err := manager.Start([]Job{{Kind: KindCommand, Description: "command", Run: block}}); err == nil {
		t.Fatal("too many commands accepted")
	}
}

func TestCommandResultsKeepTheirEnd(t *testing.T) {
	for name, output := range map[string]string{
		"escaped": strings.Repeat("<", maxCompletionBytes),
		"lines":   strings.Repeat("line\n", maxCompletionLines*2),
		"long":    strings.Repeat("é", maxCompletionBytes),
	} {
		t.Run(name, func(t *testing.T) {
			completion := boundCompletion(Completion{ID: "command-1", Result: output + "\n[exit status: 7]"}, true)
			encoded, err := json.Marshal(completion)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(completion.Result, "[exit status: 7]") || len(completion.Result) < 1_000 {
				t.Fatalf("result has %d bytes", len(completion.Result))
			}
			if len(encoded) > maxCompletionBytes || strings.Count(completion.Result, "\n")+1 > maxCompletionLines {
				t.Fatalf("completion has %d bytes, %d lines", len(encoded), strings.Count(completion.Result, "\n")+1)
			}
		})
	}
}

func testJobs(count int, run func(context.Context, func(agent.Usage)) (string, error)) []Job {
	jobs := make([]Job, count)
	for index := range jobs {
		jobs[index] = Job{Kind: KindSubagent, Description: "job", Run: run}
	}
	return jobs
}

func returning(result string, err error) func(context.Context, func(agent.Usage)) (string, error) {
	return func(context.Context, func(agent.Usage)) (string, error) { return result, err }
}

func waitForStatus(t *testing.T, manager *Manager, ready func(Status) bool) Status {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		changes := manager.Changes()
		if status := manager.Snapshot(); ready(status) {
			return status
		}
		select {
		case <-changes:
		case <-timeout:
			t.Fatal("timed out waiting for job status")
		}
	}
}
