package agent

import "fmt"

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

	if next, ok := t.engine.continuations.nextAfterTools(); ok {
		t.deliver(next)
	}
	return nil
}

func (t *turn) executeToolRound(calls []ToolCall) ([]Input, error) {
	for _, call := range calls {
		t.tools.beginExecution(call)
	}
	if err := t.ctx.Err(); err != nil {
		t.tools.failExcept(nil, err.Error())
		return unexecutedToolInputs(calls, err), err
	}

	steering := t.engine.continuations.beginToolRound()
	defer t.engine.continuations.endToolRound(steering)

	completions := make(chan toolCompletion, len(calls))
	for index, call := range calls {
		go func() {
			completions <- toolCompletion{index: index, result: t.executeTool(call, steering)}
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

func unexecutedToolInputs(calls []ToolCall, cause error) []Input {
	inputs := make([]Input, len(calls))
	for index, call := range calls {
		inputs[index] = NewToolResultInput(ToolResult{
			CallID:  call.ID,
			Tool:    call.Name,
			Output:  "tool was not executed: " + cause.Error(),
			IsError: true,
		})
	}
	return inputs
}

func (t *turn) executeTool(call ToolCall, steering <-chan struct{}) ToolResult {
	tool, ok := t.engine.tools[call.Name]
	if !ok {
		return ToolResult{CallID: call.ID, Tool: call.Name, Output: fmt.Sprintf("unknown tool %q", call.Name), IsError: true}
	}

	result, err := tool.Execute(t.ctx, ToolRun{
		Arguments: call.Arguments,
		Update:    func(presentation ToolPresentation) { t.tools.update(call, presentation) },
		Steered:   steering,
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
