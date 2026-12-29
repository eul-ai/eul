package tool

import (
	"context"
	"errors"
	"fmt"

	"github.com/eul-ai/eul/agent"
)

const updateGoalToolName = "update_goal"

var updateGoalToolDefinition = agent.ToolDefinition{
	Name:        updateGoalToolName,
	Description: "End the active goal. Use complete only after verifying every requirement, or blocked when you cannot proceed without the user.",
	Parameters: strictObject(
		field("status", "string", "complete or blocked."),
	),
}

type updateGoalArguments struct {
	Status agent.GoalStatus `json:"status"`
}

func NewUpdateGoal(goal *agent.Goal) agent.Tool {
	return spec[updateGoalArguments]{
		definition: updateGoalToolDefinition,
		present: func(args updateGoalArguments) agent.ToolPresentation {
			return agent.ToolPresentation{Arguments: string(args.Status)}
		},
		run: func(_ context.Context, args updateGoalArguments, _ agent.ToolRun) (agent.ToolResult, error) {
			if args.Status != agent.GoalComplete && args.Status != agent.GoalBlocked {
				return agent.ToolResult{}, errors.New("status must be complete or blocked")
			}
			if errors.Is(goal.End(args.Status), agent.ErrNoActiveGoal) {
				return successResult("No active goal."), nil
			}
			return successResult(fmt.Sprintf("Goal marked %s.", args.Status)), nil
		},
	}
}
