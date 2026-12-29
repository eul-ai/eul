package opencodego

import (
	"context"
	"net/http"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/protocol"
	"github.com/eul-ai/eul/backend/protocol/anthropic"
	"github.com/eul-ai/eul/backend/protocol/chatcompletions"
	"github.com/eul-ai/eul/backend/protocol/responses"
)

func newProtocolClients(apiKey, baseURL string, httpClient *http.Client, models map[string]modelInfo) map[wireProtocol]*protocol.Client {
	newClient := func(path string, codec protocol.Codec, prepare func(*http.Request)) *protocol.Client {
		return protocol.New(protocol.Options{
			Codec:       codec,
			HTTPClient:  httpClient,
			Endpoint:    baseURL + path,
			ErrorPrefix: "opencode go",
			PrepareRequest: func(_ context.Context, request *http.Request) error {
				prepare(request)
				return nil
			},
		})
	}
	bearer := func(request *http.Request) { setBearerHeaders(request, apiKey) }
	return map[wireProtocol]*protocol.Client{
		protocolResponses: newClient("/responses", responses.Codec{Options: func(request agent.Request) (responses.RequestOptions, error) {
			return responseRequestOptions(models, request)
		}}, bearer),
		protocolChatCompletions: newClient("/chat/completions", chatcompletions.Codec{Options: func(request agent.Request) (chatcompletions.RequestOptions, error) {
			return chatRequestOptions(models, request)
		}}, bearer),
		protocolAnthropicMessages: newClient("/messages", anthropic.Codec{Options: func(request agent.Request) (anthropic.RequestOptions, error) {
			return anthropicRequestOptions(models, request)
		}}, func(request *http.Request) { setAnthropicHeaders(request, apiKey) }),
	}
}

func setBearerHeaders(request *http.Request, apiKey string) {
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("User-Agent", "eul")
	request.Header.Set("x-opencode-client", "eul")
}

func (account account) authorize(request *http.Request) {
	setBearerHeaders(request, account.apiKey)
}

func setAnthropicHeaders(request *http.Request, apiKey string) {
	request.Header.Set("x-api-key", apiKey)
	request.Header.Set("anthropic-version", "2023-06-01")
	request.Header.Set("User-Agent", "eul")
	request.Header.Set("x-opencode-client", "eul")
}

func responseRequestOptions(models map[string]modelInfo, request agent.Request) (responses.RequestOptions, error) {
	info := models[request.Model]
	effort, err := info.Effort(request)
	if err != nil {
		return responses.RequestOptions{}, err
	}

	options := responses.RequestOptions{
		SessionID:         request.SessionID,
		Include:           []string{"reasoning.encrypted_content"},
		ToolChoice:        "auto",
		ParallelToolCalls: true,
	}
	if effort != "" {
		reasoning := &responses.Reasoning{Effort: effort}
		if request.ThinkingLevel != agent.ThinkingOff {
			reasoning.Summary = "auto"
		}
		options.Reasoning = reasoning
	}
	if info.lowTextVerbosity {
		options.TextVerbosity = "low"
	}
	return options, nil
}

func chatRequestOptions(models map[string]modelInfo, request agent.Request) (chatcompletions.RequestOptions, error) {
	info := models[request.Model]
	effort, err := info.Effort(request)
	if err != nil {
		return chatcompletions.RequestOptions{}, err
	}

	return chatcompletions.RequestOptions{
		MaxTokens:                 info.maxOutputTokens,
		ReasoningEffort:           effort,
		ToolChoice:                "auto",
		ParallelToolCalls:         true,
		SerializeReasoningContent: info.serializeReasoningContent,
	}, nil
}

func anthropicRequestOptions(models map[string]modelInfo, request agent.Request) (anthropic.RequestOptions, error) {
	info := models[request.Model]
	if _, err := info.Effort(request); err != nil {
		return anthropic.RequestOptions{}, err
	}

	options := anthropic.RequestOptions{
		MaxTokens:  info.maxOutputTokens,
		ToolChoice: &anthropic.ToolChoice{Type: "auto"},
	}
	switch info.thinkingMode {
	case thinkingBudget:
		budget := highThinkingBudgetTokens
		if request.ThinkingLevel == agent.ThinkingMax {
			budget = info.maxBudgetTokens
		}
		options.Thinking = &anthropic.Thinking{Type: "enabled", BudgetTokens: budget}
	case thinkingAdaptive:
		if request.ThinkingLevel == agent.ThinkingOff {
			options.Thinking = &anthropic.Thinking{Type: "disabled"}
		} else {
			options.Thinking = &anthropic.Thinking{Type: "adaptive"}
		}
	}
	return options, nil
}
