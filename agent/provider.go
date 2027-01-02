package agent

import (
	"context"
	"encoding/json"
	"errors"
)

var errNoAnswer = errors.New("no answer")

type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type ToolCallSnapshot struct {
	ID           string
	Name         string
	RawArguments string
}

type HostedToolSnapshot struct {
	ID        string
	Name      string
	Arguments string
	Done      bool
	Failed    bool
}

type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
}

type Request struct {
	SessionID     string
	Model         string
	ThinkingLevel ThinkingLevel
	FastMode      bool
	Instructions  string
	Inputs        []Input
	Tools         []ToolDefinition
	WebTools      bool
	State         []byte
}

type Response struct {
	Text      string
	ToolCalls []ToolCall
	State     []byte
	Usage     Usage
	CostUSD   float64
}

type CompactResponse struct {
	State   []byte
	Usage   Usage
	CostUSD float64
}

type TextSink func(text string)

type ToolCallSink func(ToolCallSnapshot)

// StreamObserver callbacks may be called concurrently while Generate is running.
type StreamObserver struct {
	Text       TextSink
	Reasoning  TextSink
	ToolCall   ToolCallSink
	HostedTool func(HostedToolSnapshot)
}

// Provider reports failures that have a known remedy as a RetryableError or
// ErrContextLimit.
type Provider interface {
	Generate(context.Context, Request, StreamObserver) (Response, error)
	Compact(context.Context, Request) (CompactResponse, error)
}

// Ask has the model answer request with a single call to tool, and decodes the
// arguments of that call into answer.
func Ask(ctx context.Context, provider Provider, request Request, tool ToolDefinition, answer any) error {
	request.Tools = []ToolDefinition{tool}
	response, err := provider.Generate(ctx, request, StreamObserver{})
	if err != nil {
		return err
	}

	calls := response.ToolCalls
	if len(calls) != 1 || calls[0].Name != tool.Name || json.Unmarshal(calls[0].Arguments, answer) != nil {
		return errNoAnswer
	}
	return nil
}
