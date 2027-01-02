package app

import (
	"context"
	"fmt"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/reviewer"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/titler"
	"github.com/eul-ai/eul/tool"
)

func (launcher *launcher) newSession(ctx context.Context, config resolvedConfig, runtime *backend.Runtime, handle *session.Handle, prompt string) (*session.Session, error) {
	model, err := runtime.Model(config.Model)
	if err != nil {
		return nil, connectionError{err}
	}
	if config.FastMode && !model.FastMode {
		return nil, fmt.Errorf("fast mode is unavailable for model %q", config.Model)
	}

	catalog, err := launcher.loadMCP(ctx)
	if err != nil {
		return nil, err
	}
	instructions := mainAgentInstructions
	if catalog.configured {
		instructions += "\n\n" + mcpInstructions
	}

	config.webSearch = model.WebSearch
	settings := agent.NewSettings(model.ClampThinkingLevel(config.ThinkingLevel), config.FastMode)
	goal := &agent.Goal{}
	provider, usage := meterSession(runtime)
	sessionConfig := session.Config{
		Handle:        handle,
		Store:         launcher.store,
		History:       launcher.history,
		AgentSettings: settings,
		Goal:          goal,
		Model:         model,
		Usage:         usage,
		Skills:        config.skills,
		Warnings:      append(config.warnings, catalog.warnings...),
		Prompt:        prompt,
		Title: titler.Titler{
			Provider:      provider,
			Model:         config.Model,
			ThinkingLevel: model.ClampThinkingLevel(agent.ThinkingOff),
		}.Title,
	}
	if !launcher.noSandbox {
		saved, err := loadPreferences(launcher.home)
		if err != nil {
			return nil, err
		}
		review := newReviewer(config, runtime, provider, model, goal)
		if runtime.UseReviewerSessionID {
			review.SessionID = handle.Record().ID + "-review"
		}
		sessionConfig.Review = review.Review
		sessionConfig.AutoMode = saved.AutoMode
		sessionConfig.SaveAutoMode = func(enabled bool) error { return saveAutoMode(launcher.home, enabled) }
	}
	conversation, err := session.New(sessionConfig)
	if err != nil {
		return nil, err
	}

	policy := sandbox.Policy{Unrestricted: true}
	if !launcher.noSandbox {
		policy, err = sandbox.NewPolicy(config.WorkingDirectory, conversation.Authorize)
		if err != nil {
			return nil, err
		}
	}
	record := handle.Record()
	tools, jobs := newSessionTools(config, provider, model, settings, policy, goal, record.Background, catalog.tools, conversation.AutoMode)
	conversation.Start(agent.New(provider, tools, agent.Options{
		Model:         config.Model,
		ContextWindow: model.ContextWindow,
		Instructions:  systemPrompt(instructions, config),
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

func newReviewer(
	config resolvedConfig,
	runtime *backend.Runtime,
	provider agent.Provider,
	model backend.ModelMetadata,
	goal *agent.Goal,
) reviewer.Reviewer {
	review := reviewer.Reviewer{
		Provider:            provider,
		Model:               config.Model,
		ThinkingLevel:       model.ClampThinkingLevel(agent.ThinkingLow),
		ProjectInstructions: config.projectInstructions,
		Goal:                goal,
	}
	if runtime.ReviewerModel != "" {
		review.Model = runtime.ReviewerModel
		review.ThinkingLevel = agent.ThinkingLow
	}
	return review
}

func newSessionTools(
	config resolvedConfig,
	provider agent.Provider,
	model backend.ModelMetadata,
	settings *agent.Settings,
	policy sandbox.Policy,
	goal *agent.Goal,
	checkpoint background.Checkpoint,
	remotes []mcpTool,
	autoMode func() bool,
) ([]agent.Tool, *background.Manager) {
	runner := subagentRunner{
		provider:      provider,
		policy:        policy,
		config:        config,
		contextWindow: model.ContextWindow,
		settings:      settings,
	}
	manager := background.NewManager(checkpoint)
	tools := buildToolset(
		config.WorkingDirectory,
		fullToolAccess,
		policy,
		manager,
		tool.NewLaunchSubagents(manager, runner.run, model.ThinkingLevels.SupportedLevels(), settings),
		tool.NewWait(manager),
		tool.NewCancel(manager),
		tool.NewUpdateGoal(goal),
	)
	for _, entry := range remotes {
		tools = append(tools, tool.NewMCP(entry.name, entry.remote, policy, entry.review, autoMode))
	}
	return tools, manager
}
