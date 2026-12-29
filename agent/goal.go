package agent

import (
	"errors"
	"strings"
	"sync"
)

var ErrNoActiveGoal = errors.New("agent: no goal is active")

type GoalStatus string

const (
	GoalActive   GoalStatus = "active"
	GoalBlocked  GoalStatus = "blocked"
	GoalComplete GoalStatus = "complete"
)

type GoalState struct {
	Objective string     `json:"objective"`
	Status    GoalStatus `json:"status"`
}

type Goal struct {
	mu    sync.Mutex
	state *GoalState
}

func (goal *Goal) Set(objective string) error {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return errors.New("agent: goal objective is required")
	}

	goal.mu.Lock()
	defer goal.mu.Unlock()

	goal.state = &GoalState{Objective: objective, Status: GoalActive}
	return nil
}

func (goal *Goal) State() (GoalState, bool) {
	goal.mu.Lock()
	defer goal.mu.Unlock()

	if goal.state == nil {
		return GoalState{}, false
	}
	return *goal.state, true
}

func (goal *Goal) Clear() {
	goal.restore(nil)
}

// End stops the active goal and records why as its status.
func (goal *Goal) End(status GoalStatus) error {
	goal.mu.Lock()
	defer goal.mu.Unlock()

	if goal.state == nil || goal.state.Status != GoalActive {
		return ErrNoActiveGoal
	}
	goal.state.Status = status
	return nil
}

func (goal *Goal) unblock() {
	goal.mu.Lock()
	defer goal.mu.Unlock()

	if goal.state != nil && goal.state.Status == GoalBlocked {
		goal.state.Status = GoalActive
	}
}

func (goal *Goal) restore(state *GoalState) {
	goal.mu.Lock()
	defer goal.mu.Unlock()

	goal.state = state
}
