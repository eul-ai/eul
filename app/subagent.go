package app

import (
	"context"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/subagent"
	"github.com/eul-ai/eul/tool"
)

const subagentInstructions = "You are a research subagent of a coding agent. Use the available tools to investigate your task, but leave the project and system as you found them; the main agent makes any changes. Your final response is your report. Be concise and report findings clearly."

func modelForProfile(models backend.Models, profile subagent.Profile) string {
	switch profile {
	case subagent.ProfileFast:
		return models.Fast
	case subagent.ProfileBalanced:
		return models.Balanced
	default:
		return models.Main
	}
}

type subagentRunner struct {
	provider         agent.Provider
	authorizeNetwork tool.NetworkAuthorizer
	config           resolvedConfig
	models           map[subagent.Profile]backend.ModelMetadata
	settings         *agent.Settings
}

func (runner subagentRunner) run(ctx context.Context, task subagent.Task, progress func(agent.Usage)) (string, error) {
	tools := buildToolset(runner.config.WorkingDirectory, subagentToolAccess, runner.authorizeNetwork, nil)
	_, fastMode := runner.settings.Snapshot()
	model := runner.models[task.ModelProfile]
	engine := agent.New(runner.provider, tools, agent.Options{
		Model:         modelForProfile(runner.config.Models, task.ModelProfile),
		ContextWindow: model.ContextWindow,
		Settings:      agent.NewSettings(task.ThinkingLevel, fastMode && model.FastMode),
		Instructions:  systemPrompt(subagentInstructions, runner.config),
	})

	var usage agent.Usage
	result, err := engine.Run(ctx, agent.TextContent(task.Prompt), func(event agent.Event) {
		switch event.Kind {
		case agent.EventCompactionEnd, agent.EventContextUsage:
			usage.InputTokens += event.Usage.InputTokens
			usage.OutputTokens += event.Usage.OutputTokens
			usage.TotalTokens += event.Usage.TotalTokens
			progress(usage)
		}
	})
	return result.Text, err
}
