package subagent

import (
	"context"

	"github.com/eul-ai/eul/agent"
)

type Profile string

const (
	ProfileFast     Profile = "fast"
	ProfileBalanced Profile = "balanced"
	ProfileMain     Profile = "main"
)

type Task struct {
	Description   string
	Prompt        string
	ModelProfile  Profile
	ThinkingLevel agent.ThinkingLevel
}

// Runner runs a task, reporting its usage so far, and returns its report.
type Runner func(ctx context.Context, task Task, progress func(agent.Usage)) (string, error)
