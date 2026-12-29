package background

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/eul-ai/eul/agent"
)

func TestCheckpointRoundTripRestoresPendingAndInterruptsActive(t *testing.T) {
	manager := NewManager(Checkpoint{})
	if _, err := manager.Start([]Job{
		{Kind: KindSubagent, Description: "finished", Run: returning("finished", nil)},
		{Kind: KindSubagent, Description: "running", Run: func(ctx context.Context, _ func(agent.Usage)) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}},
	}); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, manager, func(status Status) bool { return len(status.PendingCompletions) == 1 && len(status.Active) == 1 })
	checkpoint := manager.Checkpoint()
	manager.Close()

	encoded, err := json.Marshal(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Checkpoint
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	restored := NewManager(decoded)
	defer restored.Close()
	status := restored.Snapshot()
	if len(status.PendingCompletions) != 2 || status.PendingCompletions[0].Status != StateComplete || status.PendingCompletions[1].Status != StateInterrupted {
		t.Fatalf("awaiting = %+v", status.PendingCompletions)
	}
	jobs, err := restored.Start(testJobs(1, returning("restored", nil)))
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].ID != "subagent-3" {
		t.Fatalf("restored job ID = %q", jobs[0].ID)
	}
	completion := waitForStatus(t, restored, func(status Status) bool { return len(status.PendingCompletions) == 3 }).PendingCompletions[2]
	if completion.ID != jobs[0].ID {
		t.Fatalf("new completion = %+v", completion)
	}
}
