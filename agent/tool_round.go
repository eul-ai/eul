package agent

import (
	"context"
	"fmt"
)

type toolCompletion struct {
	index  int
	result ToolResult
}

func (t *turn) executeTools(calls []ToolCall) error {
	inputs, err := t.executeToolRound(calls)
	t.engine.conversation.inputs = inputs
	if err != nil {
		return err
	}
	if err := t.save(); err != nil {
		return err
	}

	t.takePrompt()
	return nil
}

func (t *turn) executeToolRound(calls []ToolCall) ([]Input, error) {
	for _, call := range calls {
		t.tools.beginExecution(call)
	}
	if err := t.ctx.Err(); err != nil {
		t.tools.failExcept(nil, err.Error())
		return toolErrorInputs(calls, "tool was not executed: "+err.Error()), err
	}

	var steered <-chan struct{}
	if t.engine.prompts != nil {
		steered = t.engine.prompts.PromptQueued()
	}

	completions := make(chan toolCompletion, len(calls))
	for index, call := range calls {
		go func() {
			completions <- toolCompletion{index: index, result: t.executeTool(call, steered)}
		}()
	}

	inputs := make([]Input, len(calls))
	for range calls {
		completion := <-completions
		inputs[completion.index] = NewToolResultInput(completion.result)
		t.tools.end(calls[completion.index], completion.result)
	}
	return inputs, t.ctx.Err()
}

func toolErrorInputs(calls []ToolCall, output string) []Input {
	inputs := make([]Input, len(calls))
	for index, call := range calls {
		inputs[index] = NewToolResultInput(ToolResult{
			CallID:  call.ID,
			Tool:    call.Name,
			Output:  output,
			IsError: true,
		})
	}
	return inputs
}

func (t *turn) executeTool(call ToolCall, steered <-chan struct{}) ToolResult {
	tool, ok := t.engine.tools[call.Name]
	if !ok {
		return ToolResult{CallID: call.ID, Tool: call.Name, Output: fmt.Sprintf("unknown tool %q", call.Name), IsError: true}
	}

	result, err := tool.Execute(context.WithValue(t.ctx, callIDKey{}, call.ID), ToolRun{
		Arguments: call.Arguments,
		Update:    func(presentation ToolPresentation) { t.tools.update(call, presentation) },
		Steered:   steered,
	})
	switch ctxErr := t.ctx.Err(); {
	case err == nil:
	case ctxErr == nil:
		result = ToolResult{Output: err.Error(), IsError: true}
	default:
		result.IsError = true
		if result.Output == "" {
			result.Output = ctxErr.Error()
		}
	}

	result.CallID = call.ID
	result.Tool = call.Name
	return result
}
