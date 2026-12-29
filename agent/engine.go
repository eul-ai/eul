package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
)

var errEngineBusy = errors.New("agent: engine is busy")

type Options struct {
	Model         string
	ContextWindow int64
	Instructions  string
	SessionID     string
	Checkpoint    Checkpoint
	// Save is called whenever the conversation reaches a point it can resume
	// from. An error ends the turn.
	Save     func(Checkpoint) error
	Prompts  PromptQueue
	Inbox    Inbox
	Settings *Settings
	Goal     *Goal
}

type RunResult struct {
	Text string
}

type Engine struct {
	mu            sync.Mutex
	provider      Provider
	tools         map[string]Tool
	definitions   []ToolDefinition
	sessionID     string
	model         string
	contextWindow int64
	settings      *Settings
	instructions  string
	conversation  conversationState
	goal          *Goal
	prompts       PromptQueue
	save          func(Checkpoint) error
	inbox         Inbox
}

func New(provider Provider, tools []Tool, options Options) *Engine {
	settings := options.Settings
	if settings == nil {
		settings = NewSettings(DefaultThinkingLevel, false)
	}
	goal := options.Goal
	if goal == nil {
		goal = &Goal{}
	}
	if saved := options.Checkpoint.Goal; saved != nil {
		restored := *saved
		goal.restore(&restored)
	}

	byName := make(map[string]Tool, len(tools))
	definitions := make([]ToolDefinition, len(tools))
	for index, tool := range tools {
		definitions[index] = tool.Definition()
		byName[definitions[index].Name] = tool
	}
	slices.SortFunc(definitions, func(left, right ToolDefinition) int {
		return strings.Compare(left.Name, right.Name)
	})

	return &Engine{
		provider:      provider,
		tools:         byName,
		definitions:   definitions,
		sessionID:     options.SessionID,
		model:         options.Model,
		contextWindow: options.ContextWindow,
		settings:      settings,
		instructions:  options.Instructions,
		conversation: conversationState{
			state:  options.Checkpoint.State,
			usage:  options.Checkpoint.ContextUsage,
			inputs: options.Checkpoint.PendingInputs,
		},
		goal:    goal,
		prompts: options.Prompts,
		save:    options.Save,
		inbox:   options.Inbox,
	}
}

func (e *Engine) Run(ctx context.Context, content Content, sink EventSink) (RunResult, error) {
	if !e.mu.TryLock() {
		return RunResult{}, errEngineBusy
	}
	defer e.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return RunResult{}, err
	}

	t := &turn{engine: e, ctx: ctx, sink: sink}
	t.addUserInput(content)
	return t.run()
}

func (e *Engine) Compact(ctx context.Context, sink EventSink) error {
	if !e.mu.TryLock() {
		return errEngineBusy
	}
	defer e.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	if len(e.conversation.state) == 0 && len(e.conversation.inputs) == 0 {
		return errors.New("agent: no context to compact")
	}

	t := &turn{engine: e, ctx: ctx, sink: sink}
	return t.compact()
}
