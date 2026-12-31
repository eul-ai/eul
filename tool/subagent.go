package tool

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/subagent"
)

const launchToolName = "launch_subagents"

func launchDefinition(thinkingLevels []agent.ThinkingLevel) agent.ToolDefinition {
	taskSchema := strictObject(
		field("description", "string", "Short progress label."),
		field("prompt", "string", "Complete task with all needed context."),
		nullable("thinking_level", "string", formatThinkingLevelChoices(thinkingLevels)+"; null inherits the parent."),
	)

	return agent.ToolDefinition{
		Name:        launchToolName,
		Description: fmt.Sprintf("Launch independent read-only research tasks, with at most %d active. Results arrive automatically.", background.MaxSubagents),
		Parameters: strictObject(
			array("tasks", fmt.Sprintf("1-%d independent tasks.", background.MaxSubagents), taskSchema),
		),
	}
}

func formatThinkingLevelChoices(levels []agent.ThinkingLevel) string {
	values := make([]string, len(levels))
	for index, level := range levels {
		values[index] = string(level)
	}

	switch len(values) {
	case 0:
		return "none"
	case 1:
		return values[0]
	default:
		return strings.Join(values[:len(values)-1], ", ") + ", or " + values[len(values)-1]
	}
}

type launchArguments struct {
	Tasks []launchTaskArguments `json:"tasks"`
}

type launchTaskArguments struct {
	Description   string              `json:"description"`
	Prompt        string              `json:"prompt"`
	ThinkingLevel agent.ThinkingLevel `json:"thinking_level"`
}

type subagentLauncher struct {
	manager        *background.Manager
	run            subagent.Runner
	thinkingLevels []agent.ThinkingLevel
	settings       *agent.Settings
}

func NewLaunchSubagents(manager *background.Manager, run subagent.Runner, thinkingLevels []agent.ThinkingLevel, settings *agent.Settings) agent.Tool {
	launcher := subagentLauncher{manager: manager, run: run, thinkingLevels: thinkingLevels, settings: settings}
	return spec[launchArguments]{
		definition: launchDefinition(thinkingLevels),
		present: func(args launchArguments) agent.ToolPresentation {
			return launchPresentation(len(args.Tasks))
		},
		run: launcher.launch,
	}
}

func (launcher subagentLauncher) launch(_ context.Context, args launchArguments, _ agent.ToolRun) (agent.ToolResult, error) {
	if len(args.Tasks) == 0 {
		return agent.ToolResult{}, errors.New("at least one task is required")
	}
	jobs := make([]background.Job, len(args.Tasks))
	for index, task := range args.Tasks {
		resolved, err := launcher.resolve(subagent.Task(task))
		if err != nil {
			return agent.ToolResult{}, err
		}
		jobs[index] = launcher.job(resolved)
	}
	started, err := launcher.manager.Start(jobs)
	if err != nil {
		return agent.ToolResult{}, err
	}

	var output strings.Builder
	output.WriteString("Started subagents:")
	presentation := launchPresentation(len(started))
	for _, job := range started {
		fmt.Fprintf(&output, "\n- %s (%s): %s", job.ID, job.Details, job.Description)
		presentation.Lines = append(presentation.Lines, job.ID+"  "+job.Description)
	}
	fmt.Fprintf(&output, "\n\nDo not finish while results you need are pending. Continue independent work, or call %s when the next step depends on them.", waitToolName)
	return presentedResult(output.String(), presentation), nil
}

func (launcher subagentLauncher) job(task subagent.Task) background.Job {
	return background.Job{
		Kind:        background.KindSubagent,
		Description: task.Description,
		Details:     fmt.Sprintf("%s thinking", task.ThinkingLevel),
		Run: func(ctx context.Context, progress func(agent.Usage)) (string, error) {
			report, err := launcher.run(ctx, task, progress)
			if cause := context.Cause(ctx); cause != nil {
				err = cause
			}
			return subagentResult(report, err), err
		},
	}
}

func subagentResult(report string, err error) string {
	report = strings.TrimSpace(report)
	switch {
	case err == nil:
		return report
	case report == "":
		return err.Error()
	default:
		return report + "\n\nError: " + err.Error()
	}
}

func (launcher subagentLauncher) resolve(task subagent.Task) (subagent.Task, error) {
	if strings.TrimSpace(task.Description) == "" {
		return subagent.Task{}, errors.New("task descriptions must be nonempty")
	}
	if strings.TrimSpace(task.Prompt) == "" {
		return subagent.Task{}, errors.New("task prompts must be nonempty")
	}
	if task.ThinkingLevel == "" {
		defaultLevel, _ := launcher.settings.Snapshot()
		task.ThinkingLevel = agent.ClampThinkingLevel(defaultLevel, launcher.thinkingLevels)
	}
	if !slices.Contains(launcher.thinkingLevels, task.ThinkingLevel) {
		return subagent.Task{}, fmt.Errorf("thinking level %q is not supported by the model", task.ThinkingLevel)
	}
	return task, nil
}

func launchPresentation(count int) agent.ToolPresentation {
	switch count {
	case 0:
		return agent.ToolPresentation{}
	case 1:
		return agent.ToolPresentation{Arguments: "1 subagent"}
	default:
		return agent.ToolPresentation{Arguments: fmt.Sprintf("%d subagents", count)}
	}
}
