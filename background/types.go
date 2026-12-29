// Package background runs jobs that outlive the tool call that started them.
package background

import (
	"context"
	"time"

	"github.com/eul-ai/eul/agent"
)

const MaxSubagents = 4

// Kind is the kind of work a job does and the prefix of its ID.
type Kind string

const KindSubagent Kind = "subagent"

func (kind Kind) limit() int {
	return MaxSubagents
}

type State string

const (
	StateRunning     State = "running"
	StateCanceling   State = "canceling"
	StateComplete    State = "complete"
	StateFailed      State = "failed"
	StateCanceled    State = "canceled"
	StateInterrupted State = "interrupted"
)

type Job struct {
	Kind        Kind
	Description string
	Details     string
	// Run returns the text to deliver, which also describes the error, if any.
	Run func(ctx context.Context, progress func(agent.Usage)) (string, error)
}

type WaitOutcome uint8

const (
	WaitCompletion WaitOutcome = iota
	WaitSteering
	WaitTimeout
)

type JobStatus struct {
	ID          string
	Description string
	Details     string
	State       State
	Started     time.Time
	Usage       agent.Usage
}

type Completion struct {
	ID          string    `json:"id"`
	Description string    `json:"description"`
	Status      State     `json:"status"`
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished"`
	Result      string    `json:"result,omitempty"`
}

type Status struct {
	Active             []JobStatus
	PendingCompletions []Completion
}
