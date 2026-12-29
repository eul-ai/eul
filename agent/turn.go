package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const goalContinuationPrompt = `Continue the active goal. Take the next unfinished step, or call update_goal when it is complete or blocked.`

type conversationState struct {
	state  []byte
	usage  Usage
	inputs []Input
}

type turn struct {
	engine *Engine
	ctx    context.Context
	sink   EventSink
	inbox  InboxBatch
	tools  *toolEventTracker
}

func (t *turn) run() (RunResult, error) {
	for {
		if err := t.ctx.Err(); err != nil {
			return RunResult{}, err
		}

		response, err := t.generate()
		if err != nil {
			if ctxErr := t.ctx.Err(); ctxErr != nil {
				return RunResult{}, ctxErr
			}
			return RunResult{}, err
		}

		done, err := t.accept(response)
		switch {
		case err != nil:
			return RunResult{}, err
		case done:
			return RunResult{Text: response.Text}, nil
		}
	}
}

func (t *turn) request() Request {
	thinkingLevel, fastMode := t.engine.settings.Snapshot()
	return Request{
		SessionID:     t.engine.sessionID,
		Model:         t.engine.model,
		ThinkingLevel: thinkingLevel,
		FastMode:      fastMode,
		Instructions:  t.engine.instructions,
		Inputs:        slices.Clip(t.engine.conversation.inputs),
		Tools:         t.engine.definitions,
		State:         t.engine.conversation.state,
	}
}

func (t *turn) decorate(request Request) Request {
	if strings.TrimSpace(t.inbox.Text) != "" {
		request.Inputs = append(request.Inputs, NewInboxInput(t.inbox.Text))
	}
	if instructions := strings.TrimSpace(t.inbox.Instructions); instructions != "" {
		request.Instructions = strings.TrimSpace(request.Instructions) + "\n\n" + instructions
	}
	return request
}

func (t *turn) compact() error {
	t.sink(Event{Kind: EventCompactionStart})
	compacted, err := t.engine.provider.Compact(t.ctx, t.request())
	if err != nil {
		if ctxErr := t.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("agent: compact context: %w", err)
	}
	if len(compacted.State) == 0 {
		return errors.New("agent: compact context: provider returned empty state")
	}

	t.engine.conversation = conversationState{state: compacted.State}
	t.sink(Event{Kind: EventCompactionEnd, Usage: compacted.Usage})
	return t.save()
}

func (t *turn) generate() (Response, error) {
	if t.engine.inbox != nil {
		t.inbox = t.engine.inbox.Snapshot()
	}
	request := t.decorate(t.request())
	if shouldCompact(request, t.engine.conversation.usage, t.engine.contextWindow) {
		if err := t.compact(); err != nil {
			return Response{}, err
		}
		request = t.decorate(t.request())
	}

	response, observed, err := t.generateWithRetry(request)
	if err == nil || observed || t.ctx.Err() != nil || !errors.Is(err, ErrContextLimit) {
		return response, err
	}
	if err := t.compact(); err != nil {
		return Response{}, err
	}
	response, _, err = t.generateWithRetry(t.decorate(t.request()))
	return response, err
}

func (t *turn) generateWithRetry(request Request) (Response, bool, error) {
	for failedAttempts := 1; ; failedAttempts++ {
		tools := newToolEventTracker(t.engine.tools, t.sink)
		t.tools = tools
		response, err := t.engine.provider.Generate(t.ctx, request, StreamObserver{
			Text: func(text string) {
				tools.emitProvider(Event{Kind: EventAssistantText, Text: text})
			},
			Reasoning: func(text string) {
				tools.emitProvider(Event{Kind: EventAssistantReasoning, Text: text})
			},
			ToolCall: tools.observeSnapshot,
		})
		if err == nil {
			return response, false, nil
		}

		observed := tools.sawObserverEvent()
		tools.failExcept(nil, err.Error())
		if ctxErr := t.ctx.Err(); ctxErr != nil {
			return Response{}, observed, ctxErr
		}

		delay, retry := generationRetryDelay(err, failedAttempts)
		if !retry {
			return Response{}, observed, fmt.Errorf("agent: generate response: %w", err)
		}
		t.sink(Event{Kind: EventGenerationRetry, Attempt: failedAttempts + 1})
		if err := waitForRetry(t.ctx, delay); err != nil {
			return Response{}, observed, err
		}
	}
}

func (t *turn) accept(response Response) (bool, error) {
	t.engine.conversation = conversationState{state: response.State, usage: response.Usage}
	t.sink(Event{Kind: EventContextUsage, Usage: response.Usage})
	t.tools.failExcept(response.ToolCalls, "tool call did not complete")

	if err := t.acknowledgeInbox(response.ToolCalls); err != nil {
		return false, err
	}
	if len(response.ToolCalls) > 0 {
		return false, t.executeTools(response.ToolCalls)
	}

	if len(t.inbox.MessageIDs) == 0 {
		if err := t.save(); err != nil {
			return false, err
		}
	}
	if t.takePrompt() || t.continueGoal() {
		return false, nil
	}
	return t.engine.inbox == nil || len(t.engine.inbox.Snapshot().MessageIDs) == 0, nil
}

func (t *turn) acknowledgeInbox(calls []ToolCall) error {
	if len(t.inbox.MessageIDs) == 0 {
		return nil
	}

	if len(calls) > 0 {
		t.engine.conversation.inputs = toolErrorInputs(calls, "tool execution was interrupted; side effects may remain")
	}
	if err := t.save(); err != nil {
		return err
	}
	return t.engine.inbox.Acknowledge(t.inbox)
}

// takePrompt adds the next prompt the user queued to the conversation.
func (t *turn) takePrompt() bool {
	if t.engine.prompts == nil {
		return false
	}

	prompt, ok := t.engine.prompts.NextPrompt()
	if ok {
		t.addPrompt(prompt)
	}
	return ok
}

func (t *turn) continueGoal() bool {
	goal, ok := t.engine.goal.State()
	if !ok || goal.Status != GoalActive {
		return false
	}

	t.sink(Event{Kind: EventGoalContinuation})
	t.addUserInput(TextContent(goalContinuationPrompt + "\n\nGoal: " + goal.Objective))
	return true
}

// addPrompt adds input from the user, which may unblock the goal.
func (t *turn) addPrompt(content Content) {
	t.engine.goal.unblock()
	t.addUserInput(content)
}

func (t *turn) addUserInput(content Content) {
	t.engine.conversation.inputs = append(t.engine.conversation.inputs, NewUserInput(content...))
}

func (t *turn) save() error {
	if t.engine.save == nil {
		return nil
	}
	return t.engine.save(t.engine.checkpointLocked())
}
