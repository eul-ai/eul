// Package background runs jobs that outlive the tool call that started them.
package background

import (
	"context"
	"time"

	"github.com/eul-ai/eul/agent"
)

const (
	MaxSubagents = 4
	MaxCommands  = 8
)

// Kind is the kind of work a job does and the prefix of its ID.
type Kind string

const (
	KindSubagent Kind = "subagent"
	KindCommand  Kind = "command"
)

func (kind Kind) limit() int {
	if kind == KindCommand {
		return MaxCommands
	}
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
	// Started is when the work began, or zero when it begins with the job.
	Started time.Time
	// Run returns the text to deliver, which also describes the error, if any.
	Run func(ctx context.Context, progress func(agent.Usage)) (string, error)
	// Output returns the output so far. It is nil for jobs without any.
	Output func() string
}

type WaitOutcome uint8

const (
	WaitCompletion WaitOutcome = iota
	WaitSteering
	WaitTimeout
)

type JobStatus struct {
	Kind        Kind
	ID          string
	Description string
	Details     string
	State       State
	Started     time.Time
	Usage       agent.Usage
	Output      func() string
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
