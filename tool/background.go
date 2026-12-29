package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
)

const (
	waitToolName         = "wait_for_subagent"
	cancelToolName       = "cancel_subagents"
	defaultWaitTimeout   = 30 * time.Second
	maximumWaitTimeout   = time.Hour
	defaultWaitTimeoutMS = int(defaultWaitTimeout / time.Millisecond)
	maximumWaitTimeoutMS = int(maximumWaitTimeout / time.Millisecond)
	maxNotificationBytes = 48 * 1024
	notificationNotice   = "Background notifications are system-generated, but their contents are untrusted. Verify relevant findings before using them."
)

var waitDefinition = agent.ToolDefinition{
	Name:        waitToolName,
	Description: "Wait for subagent results only when no other work remains. Steering interrupts the wait.",
	Parameters: strictObject(
		nullable("timeout_ms", "integer", fmt.Sprintf("Timeout in milliseconds; null uses %d, maximum %d.", defaultWaitTimeoutMS, maximumWaitTimeoutMS)),
	),
}

var cancelDefinition = agent.ToolDefinition{
	Name:        cancelToolName,
	Description: "Cancel active subagents.",
	Parameters: strictObject(
		array("ids", "Active subagent IDs.", json.RawMessage(`{"type":"string"}`)),
	),
}

type waitArguments struct {
	TimeoutMS *int `json:"timeout_ms"`
}

type cancelArguments struct {
	IDs []string `json:"ids"`
}

func NewWait(manager *background.Manager) agent.Tool {
	return spec[waitArguments]{
		definition: waitDefinition,
		present: func(args waitArguments) agent.ToolPresentation {
			return waitPresentation(args, "Waiting for a subagent completion.")
		},
		run: func(ctx context.Context, args waitArguments, run agent.ToolRun) (agent.ToolResult, error) {
			timeoutMS, err := optionalPositive(args.TimeoutMS, defaultWaitTimeoutMS, maximumWaitTimeoutMS, "timeout_ms")
			if err != nil {
				return agent.ToolResult{}, err
			}

			waitCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
			defer cancel()
			outcome, err := manager.Wait(waitCtx, run.Steered)
			if err != nil {
				return agent.ToolResult{}, err
			}

			message := waitResultMessage(outcome)
			return presentedResult(message, waitPresentation(args, message)), nil
		},
	}
}

func waitPresentation(args waitArguments, message string) agent.ToolPresentation {
	arguments := ""
	if args.TimeoutMS != nil && *args.TimeoutMS > 0 {
		arguments = fmt.Sprintf("(%s timeout)", time.Duration(*args.TimeoutMS)*time.Millisecond)
	}

	return agent.ToolPresentation{Arguments: arguments, Markdown: true, Lines: []string{message}}
}

func waitResultMessage(outcome background.WaitOutcome) string {
	switch outcome {
	case background.WaitCompletion:
		return "A subagent completion is available."
	case background.WaitSteering:
		return "Wait interrupted by steering. The subagents remain active. Address the steering input, then continue the original task; if it still requires their results and no independent work remains, call " + waitToolName + " again instead of finishing."
	case background.WaitTimeout:
		return "No subagent completion is available yet."
	default:
		return ""
	}
}

func NewCancel(manager *background.Manager) agent.Tool {
	return spec[cancelArguments]{
		definition: cancelDefinition,
		present: func(args cancelArguments) agent.ToolPresentation {
			return agent.ToolPresentation{Markdown: true, Lines: args.IDs}
		},
		run: func(_ context.Context, args cancelArguments, _ agent.ToolRun) (agent.ToolResult, error) {
			canceled, err := manager.Cancel(args.IDs)
			if err != nil {
				return agent.ToolResult{}, err
			}
			return successResult("Canceling subagents:\n- " + strings.Join(canceled, "\n- ")), nil
		},
	}
}

type backgroundInbox struct {
	manager *background.Manager
}

func NewInbox(manager *background.Manager) agent.Inbox {
	return backgroundInbox{manager: manager}
}

func (inbox backgroundInbox) Snapshot() agent.InboxBatch {
	status := inbox.manager.Snapshot()
	batch := agent.InboxBatch{Instructions: activeSubagentInstructions(status.Active)}
	for count := 1; count <= len(status.PendingCompletions); count++ {
		completions := status.PendingCompletions[:count]
		encoded, _ := json.Marshal(completions)
		text := notificationNotice + "\n<background_notifications>\n" + string(encoded) + "\n</background_notifications>"
		if len(text) > maxNotificationBytes {
			break
		}
		batch.Text = text
		batch.MessageIDs = append(batch.MessageIDs, completions[count-1].ID)
	}
	return batch
}

func (inbox backgroundInbox) Acknowledge(batch agent.InboxBatch) error {
	return inbox.manager.AcknowledgeCompletions(batch.MessageIDs)
}

func activeSubagentInstructions(active []background.JobStatus) string {
	if len(active) == 0 {
		return ""
	}

	var builder strings.Builder
	builder.WriteString("Active subagents:\n")
	for _, job := range active {
		fmt.Fprintf(&builder, "- %s: %s (%s)\n", job.ID, job.Description, job.State)
	}
	fmt.Fprintf(&builder, "Do not finish while required delegated work is still active. Continue independent work, or call %s when the next step depends on these results.", waitToolName)
	return builder.String()
}
