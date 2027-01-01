package agent

import (
	"context"
	"encoding/json"
)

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
	Text      TextSink
	Reasoning TextSink
	ToolCall  ToolCallSink
}

// Provider reports failures that have a known remedy as a RetryableError or
// ErrContextLimit.
type Provider interface {
	Generate(context.Context, Request, StreamObserver) (Response, error)
	Compact(context.Context, Request) (CompactResponse, error)
}
