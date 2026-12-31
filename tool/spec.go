package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/eul-ai/eul/agent"
)

type spec[A any] struct {
	definition agent.ToolDefinition
	present    func(A) agent.ToolPresentation
	run        func(context.Context, A, agent.ToolRun) (agent.ToolResult, error)
}

func (s spec[A]) Definition() agent.ToolDefinition {
	return s.definition
}

// Presentation decodes the arguments that have fully arrived. Those whose values
// do not fit A are left at their zero values.
func (s spec[A]) Presentation(rawArguments string) agent.ToolPresentation {
	var args A
	_ = json.Unmarshal(completedArguments(rawArguments), &args)

	return s.present(args)
}

// completedArguments closes a JSON object after the last field that has fully
// arrived. A number may still grow at the end of raw, so something must follow
// the field.
func completedArguments(raw string) []byte {
	decoder := json.NewDecoder(strings.NewReader(raw))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil
	}

	completed := decoder.InputOffset()
	for decoder.More() {
		if _, err := decoder.Token(); err != nil {
			break
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil || decoder.InputOffset() == int64(len(raw)) {
			break
		}
		completed = decoder.InputOffset()
	}
	return append([]byte(raw[:completed]), '}')
}

func (s spec[A]) Execute(ctx context.Context, run agent.ToolRun) (agent.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return agent.ToolResult{}, err
	}

	args, err := decodeArguments[A](run.Arguments)
	if err != nil {
		return errorResult(s.definition.Name, err), nil
	}

	result, err := s.run(ctx, args, run)
	switch {
	case err == nil:
		return result, nil
	case ctx.Err() != nil:
		return result, ctx.Err()
	default:
		return errorResult(s.definition.Name, err), nil
	}
}

func decodeArguments[T any](arguments json.RawMessage) (T, error) {
	var value T
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&value); err != nil {
		return value, fmt.Errorf("tool: decode arguments: %w", err)
	}

	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return value, errors.New("tool: arguments contain multiple JSON values")
		}
		return value, fmt.Errorf("tool: decode trailing arguments: %w", err)
	}

	return value, nil
}
