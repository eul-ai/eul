package protocol

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/httpclient"
)

type Codec interface {
	Build(request agent.Request, history []json.RawMessage) (Wire, []json.RawMessage, error)
}

// Wire is a request body that also decodes its streamed response and encodes
// summary state in the same wire format.
type Wire interface {
	Read(body io.Reader, observer agent.StreamObserver) (Result, error)
	SummaryItems(summary string, continueTask bool) []json.RawMessage
}

type Result struct {
	Text      string
	ToolCalls []agent.ToolCall
	Output    []json.RawMessage
	Usage     agent.Usage
	CostUSD   float64
}

type Options struct {
	Codec          Codec
	HTTPClient     *http.Client
	Endpoint       string
	ErrorPrefix    string
	PrepareRequest func(context.Context, *http.Request) error
}

type Client struct {
	codec          Codec
	httpClient     *http.Client
	endpoint       string
	errorPrefix    string
	prepareRequest func(context.Context, *http.Request) error
}

func New(options Options) *Client {
	return &Client{
		codec:          options.Codec,
		httpClient:     httpclient.CloneNoRedirects(options.HTTPClient, 0),
		endpoint:       options.Endpoint,
		errorPrefix:    options.ErrorPrefix,
		prepareRequest: options.PrepareRequest,
	}
}

func (client *Client) Generate(ctx context.Context, request agent.Request, observer agent.StreamObserver) (agent.Response, error) {
	if err := ctx.Err(); err != nil {
		return agent.Response{}, err
	}

	wire, input, err := client.build(request)
	if err != nil {
		return agent.Response{}, err
	}

	result, err := client.Complete(ctx, wire, observer, "request")
	if err != nil {
		return agent.Response{}, err
	}

	state, err := EncodeState(input, result.Output)
	if err != nil {
		return agent.Response{}, client.wrap(err)
	}
	return agent.Response{Text: result.Text, ToolCalls: result.ToolCalls, State: state, Usage: result.Usage, CostUSD: result.CostUSD}, nil
}

func (client *Client) Compact(ctx context.Context, request agent.Request) (agent.CompactResponse, error) {
	if err := ctx.Err(); err != nil {
		return agent.CompactResponse{}, err
	}

	request, continueTask := prepareSummary(request)
	wire, _, err := client.build(request)
	if err != nil {
		return agent.CompactResponse{}, err
	}

	result, err := client.Complete(ctx, wire, agent.StreamObserver{}, "summary request")
	if err != nil {
		return agent.CompactResponse{}, err
	}
	summary, err := validateSummary(result.Text, len(result.ToolCalls))
	if err != nil {
		return agent.CompactResponse{}, client.wrap(err)
	}

	state, err := EncodeState(wire.SummaryItems(formatSummary(summary), continueTask))
	if err != nil {
		return agent.CompactResponse{}, client.errorf("encode summary state: %w", err)
	}
	return agent.CompactResponse{State: state, Usage: result.Usage, CostUSD: result.CostUSD}, nil
}

func (client *Client) build(request agent.Request) (Wire, []json.RawMessage, error) {
	history, err := DecodeState(request.State)
	if err != nil {
		return nil, nil, client.wrap(err)
	}
	wire, newItems, err := client.codec.Build(request, history)
	if err != nil {
		return nil, nil, client.errorf("build request: %w", err)
	}
	return wire, slices.Concat(history, newItems), nil
}
