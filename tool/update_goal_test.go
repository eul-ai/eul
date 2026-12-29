package tool

import (
	"context"
	"testing"

	"github.com/eul-ai/eul/agent"
)

func TestUpdateGoalEndsActiveGoal(t *testing.T) {
	for _, status := range []agent.GoalStatus{agent.GoalComplete, agent.GoalBlocked} {
		goal := &agent.Goal{}
		if err := goal.Set("finish"); err != nil {
			t.Fatal(err)
		}
		result, err := NewUpdateGoal(goal).Execute(context.Background(), testRun(`{"status":"`+string(status)+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		state, _ := goal.State()
		if result.IsError || state.Status != status {
			t.Fatalf("result=%+v goal=%+v", result, state)
		}
	}
}

func TestUpdateGoalRejectsInvalidStatus(t *testing.T) {
	goal := &agent.Goal{}
	if err := goal.Set("finish"); err != nil {
		t.Fatal(err)
	}

	result, err := NewUpdateGoal(goal).Execute(context.Background(), testRun(`{"status":"paused"}`))
	if err != nil {
		t.Fatal(err)
	}
	state, _ := goal.State()
	if !result.IsError || state.Status != agent.GoalActive {
		t.Fatalf("result=%+v goal=%+v", result, state)
	}
}

func TestUpdateGoalIgnoresInactiveGoal(t *testing.T) {
	complete := &agent.Goal{}
	if err := complete.Set("finish"); err != nil {
		t.Fatal(err)
	}
	if err := complete.End(agent.GoalComplete); err != nil {
		t.Fatal(err)
	}

	for _, goal := range []*agent.Goal{{}, complete} {
		result, err := NewUpdateGoal(goal).Execute(context.Background(), testRun(`{"status":"complete"}`))
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("inactive goal returned %+v", result)
		}
	}
}
