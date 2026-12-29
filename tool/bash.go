package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
)

const (
	bashToolName       = "bash"
	bashShell          = "bash"
	defaultBashWait    = 120 * time.Second
	maximumBashWait    = time.Hour
	bashSteeringDelay  = time.Second
	bashWaitDelay      = time.Second
	bashPreviewLines   = 5
	bashUpdateInterval = 100 * time.Millisecond
)

func bashDefinition(canMove bool) agent.ToolDefinition {
	description := "Run a noninteractive Bash command in a new shell. It starts in the working directory, so do not cd there first. Long output keeps only the end."
	wait := "Seconds until the command is killed"
	if canMove {
		description += " A command that outlasts wait, or that is running when the user sends a message, continues in the background and its result arrives automatically; do not poll for it. Start servers and watchers with wait 0 instead of &."
		wait = "Seconds until the command continues in the background; 0 starts it there"
	}
	return agent.ToolDefinition{
		Name:        bashToolName,
		Description: description,
		Parameters: strictObject(
			field("label", "string", "What the command does, in 3 to 10 words. The user sees this instead of the command, for example: List the backend packages"),
			field("command", "string", "Command passed to bash -c."),
			nullable("wait", "integer", fmt.Sprintf("%s; null uses %d, maximum %d.", wait, defaultBashWait/time.Second, maximumBashWait/time.Second)),
			field("network", "boolean", "Needed for any network access, including localhost; the user may be asked to approve."),
		),
	}
}

type NetworkAuthorizer func(context.Context, string) (bool, error)

type bashTool struct {
	workspace        workspace
	authorizeNetwork NetworkAuthorizer
	background       *background.Manager
}

type bashArguments struct {
	Label   string       `json:"label"`
	Command string       `json:"command"`
	Wait    *json.Number `json:"wait"`
	Network bool         `json:"network"`
}

// NewBash returns an unsandboxed Bash tool when authorizeNetwork is nil. When
// jobs is nil, commands are killed instead of continuing in the background.
func NewBash(cwd string, authorizeNetwork NetworkAuthorizer, jobs *background.Manager) agent.Tool {
	bash := bashTool{workspace: newWorkspace(cwd), authorizeNetwork: authorizeNetwork, background: jobs}
	return spec[bashArguments]{
		definition: bashDefinition(jobs != nil),
		present:    bash.present,
		run:        bash.run,
	}
}

func (b bashTool) sandboxed() bool {
	return b.authorizeNetwork != nil
}

func (b bashTool) present(args bashArguments) agent.ToolPresentation {
	command := strings.TrimPrefix(strings.TrimSpace(args.Command), "cd "+b.workspace.cwd+" && ")
	return agent.ToolPresentation{
		Label:     strings.TrimSpace(args.Label),
		Arguments: strings.ReplaceAll(command, "\n", " ↵ "),
	}
}

func (b bashTool) run(ctx context.Context, args bashArguments, run agent.ToolRun) (agent.ToolResult, error) {
	if strings.TrimSpace(args.Command) == "" {
		return agent.ToolResult{}, errors.New("command is required and must be nonempty")
	}
	wait, err := b.wait(args.Wait)
	if err != nil {
		return agent.ToolResult{}, err
	}
	network, err := b.allowNetwork(ctx, args)
	if err != nil {
		return agent.ToolResult{}, err
	}

	capture := &tailCapture{}
	if wait == 0 {
		return b.runInBackground(args, network, capture)
	}

	started := time.Now()
	present := func(output, outcome string) *agent.ToolPresentation {
		presentation := b.presentOutput(args, output, outcome, time.Since(started))
		return &presentation
	}
	process, err := b.start(args.Command, network, capture)
	if err != nil {
		result := errorResult(bashToolName, err)
		result.Presentation = present("", "")
		return result, nil
	}

	stop := streamBashOutput(capture, process.started, func(output string, elapsed time.Duration) {
		run.Update(b.presentOutput(args, output, "", elapsed))
	})
	id, killed := b.await(ctx, process, jobDescription(args), wait, run.Steered)
	stop()

	if id != "" {
		status := "still running in the background as " + id
		output, text := capture.withStatus(status)
		return agent.ToolResult{Output: text, Presentation: present(output, backgroundOutcome(id))}, nil
	}
	status, failed := process.status(killed)
	output, text := capture.withStatus(status)
	outcome := ""
	if failed {
		outcome = status
	}
	return agent.ToolResult{Output: text, IsError: failed, Presentation: present(output, outcome)}, ctx.Err()
}

func (b bashTool) runInBackground(args bashArguments, network bool, capture *tailCapture) (agent.ToolResult, error) {
	jobs, err := b.background.Start([]background.Job{commandJob(jobDescription(args), capture, func(ctx context.Context) (string, error) {
		if err := context.Cause(ctx); err != nil {
			return err.Error(), err
		}
		process, err := b.start(args.Command, network, capture)
		if err != nil {
			return err.Error(), err
		}
		return process.finish(ctx)
	})})
	if err != nil {
		return agent.ToolResult{}, err
	}

	status := "running in the background as " + jobs[0].ID
	presentation := b.present(args)
	presentation.Outcome = backgroundOutcome(jobs[0].ID)
	return presentedResult("["+status+"]", presentation), nil
}

func backgroundOutcome(id string) string {
	return "in background as " + id
}

// await returns when the process has ended or continues in the background, in
// which case it returns the job ID. Otherwise killed is the reason it killed
// the process, if it did.
func (b bashTool) await(ctx context.Context, process *bashProcess, description string, wait time.Duration, steered <-chan struct{}) (id, killed string) {
	limit := time.NewTimer(wait)
	defer limit.Stop()
	var steering <-chan struct{}
	var steerable <-chan time.Time
	if b.background != nil {
		steerable = time.After(bashSteeringDelay)
	}

	for {
		expired := false
		select {
		case <-process.done:
		case <-ctx.Done():
		case <-limit.C:
			expired = true
		case <-steerable:
			steering = steered
			continue
		case <-steering:
			steering = nil
		}

		switch {
		case process.ended():
			return "", ""
		case ctx.Err() != nil:
			process.kill()
			return "", "canceled"
		}
		id, err := b.moveToBackground(process, description)
		switch {
		case id != "":
			return id, ""
		case !expired:
			continue
		}
		process.kill()
		killed := fmt.Sprintf("timed out after %s", wait)
		if err != nil {
			killed += "; " + err.Error()
		}
		return "", killed
	}
}

func (b bashTool) moveToBackground(process *bashProcess, description string) (string, error) {
	if b.background == nil {
		return "", nil
	}

	job := commandJob(description, process.capture, process.finish)
	job.Started = process.started
	jobs, err := b.background.Start([]background.Job{job})
	if err != nil {
		return "", err
	}
	return jobs[0].ID, nil
}

func jobDescription(args bashArguments) string {
	if label := strings.TrimSpace(args.Label); label != "" {
		return label
	}
	return args.Command
}

func commandJob(description string, capture *tailCapture, run func(context.Context) (string, error)) background.Job {
	return background.Job{
		Kind:        background.KindCommand,
		Description: description,
		Run: func(ctx context.Context, _ func(agent.Usage)) (string, error) {
			return run(ctx)
		},
		Output: func() string {
			output, _ := capture.String()
			return output
		},
	}
}

func (b bashTool) wait(value *json.Number) (time.Duration, error) {
	if value == nil {
		return defaultBashWait, nil
	}

	seconds, err := value.Int64()
	switch {
	case err != nil:
		return 0, errors.New("wait must be an integer")
	case seconds < 0:
		return 0, errors.New("wait must not be negative")
	case seconds == 0 && b.background == nil:
		return 0, errors.New("wait must be positive")
	case time.Duration(seconds) > maximumBashWait/time.Second:
		return 0, fmt.Errorf("wait must not exceed %s (requested: %ds)", maximumBashWait, seconds)
	}
	return time.Duration(seconds) * time.Second, nil
}

func (b bashTool) allowNetwork(ctx context.Context, args bashArguments) (bool, error) {
	switch {
	case !b.sandboxed():
		return true, nil
	case !args.Network:
		return false, nil
	}

	allowed, err := b.authorizeNetwork(ctx, args.Command)
	if err != nil {
		return false, fmt.Errorf("authorize network access: %w", err)
	}
	if !allowed {
		return false, errors.New("network access denied")
	}
	return true, nil
}
