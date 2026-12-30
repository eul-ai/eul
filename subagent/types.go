package subagent

import (
	"context"

	"github.com/eul-ai/eul/agent"
)

type Task struct {
	Description   string
	Prompt        string
	ThinkingLevel agent.ThinkingLevel
}

// Runner runs a task, reporting its usage so far, and returns its report.
type Runner func(ctx context.Context, task Task, progress func(agent.Usage)) (string, error)
