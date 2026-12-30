package app

import (
	"fmt"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/tool"
)

func (launcher *launcher) newSession(config resolvedConfig, runtime *backend.Runtime, handle *session.Handle, prompt string) (*session.Session, error) {
	model, err := runtime.Model(config.Model)
	if err != nil {
		return nil, connectionError{err}
	}
	if config.FastMode && !model.FastMode {
		return nil, fmt.Errorf("fast mode is unavailable for model %q", config.Model)
	}

	settings := agent.NewSettings(model.ClampThinkingLevel(config.ThinkingLevel), config.FastMode)
	goal := &agent.Goal{}
	provider, usage := meterSession(runtime)
	conversation, err := session.New(session.Config{
		Handle:        handle,
		Store:         launcher.store,
		History:       launcher.history,
		AgentSettings: settings,
		Goal:          goal,
		Model:         model,
		Usage:         usage,
		Skills:        config.skills,
		Warnings:      config.warnings,
		Prompt:        prompt,
	})
	if err != nil {
		return nil, err
	}

	var authorizeNetwork tool.NetworkAuthorizer
	if !launcher.noSandbox {
		authorizeNetwork = conversation.AuthorizeNetwork
	}
	record := handle.Record()
	tools, jobs := newSessionTools(config, provider, model, settings, authorizeNetwork, goal, record.Background)
	conversation.Start(agent.New(provider, tools, agent.Options{
		Model:         config.Model,
		ContextWindow: model.ContextWindow,
		Instructions:  systemPrompt(mainAgentInstructions, config),
		SessionID:     record.ID,
		Checkpoint:    record.Agent,
		Save:          conversation.SaveCheckpoint,
		Prompts:       conversation,
		Inbox:         tool.NewInbox(jobs),
		Settings:      settings,
		Goal:          goal,
	}), jobs)
	return conversation, nil
}

func newSessionTools(
	config resolvedConfig,
	provider agent.Provider,
	model backend.ModelMetadata,
	settings *agent.Settings,
	authorizeNetwork tool.NetworkAuthorizer,
	goal *agent.Goal,
	checkpoint background.Checkpoint,
) ([]agent.Tool, *background.Manager) {
	runner := subagentRunner{
		provider:         provider,
		authorizeNetwork: authorizeNetwork,
		config:           config,
		contextWindow:    model.ContextWindow,
		settings:         settings,
	}
	manager := background.NewManager(checkpoint)
	tools := buildToolset(
		config.WorkingDirectory,
		fullToolAccess,
		authorizeNetwork,
		manager,
		tool.NewLaunchSubagents(manager, runner.run, model.ThinkingLevels.SupportedLevels(), settings),
		tool.NewWait(manager),
		tool.NewCancel(manager),
		tool.NewUpdateGoal(goal),
	)
	return tools, manager
}
