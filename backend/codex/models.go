package codex

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/codex/oauth"
	"github.com/eul-ai/eul/backend/httpclient"
	"github.com/eul-ai/eul/backend/protocol/responses"
)

const (
	// clientVersion is higher than any version of Codex, because the server leaves
	// out the models that need a newer one.
	clientVersion = "999.0.0"

	fastServiceTier = "priority"
	reviewerModel   = "codex-auto-review"
)

// thinkingOptional lists the models that can also do without thinking, which the
// server does not mention.
var thinkingOptional = []string{"gpt-5.6-luna", "gpt-5.6-terra", "gpt-5.6-sol"}

type modelsResponse struct {
	Models []modelResponse `json:"models"`
}

type modelResponse struct {
	Slug               string `json:"slug"`
	SupportsSearchTool bool   `json:"supports_search_tool"`
	Visibility         string `json:"visibility"`
	ContextWindow      int64  `json:"context_window"`
	ReasoningLevels    []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
	ServiceTiers []struct {
		ID string `json:"id"`
	} `json:"service_tiers"`
}

// loadModels returns the models that the account can choose from.
func loadModels(ctx context.Context, credential oauth.AccessCredential, httpClient *http.Client) (map[string]backend.ModelMetadata, error) {
	var response modelsResponse
	httpClient = httpclient.CloneNoRedirects(httpClient, accountHTTPTimeout)
	if err := httpclient.GetJSON(ctx, httpClient, baseURL+"/codex/models?client_version="+clientVersion, func(request *http.Request) {
		setCredentialHeaders(request, credential)
	}, &response); err != nil {
		return nil, fmt.Errorf("openai: load models: %w", err)
	}

	models := make(map[string]backend.ModelMetadata, len(response.Models))
	for _, model := range response.Models {
		if model.Visibility == "list" {
			models[model.Slug] = model.metadata()
		}
	}
	return models, nil
}

func (model modelResponse) metadata() backend.ModelMetadata {
	efforts := make([]string, len(model.ReasoningLevels))
	for index, level := range model.ReasoningLevels {
		efforts[index] = level.Effort
	}
	metadata := backend.ModelMetadata{
		ContextWindow:  model.ContextWindow,
		WebSearch:      model.SupportsSearchTool,
		ThinkingLevels: backend.ThinkingEfforts(efforts),
	}
	if slices.Contains(thinkingOptional, model.Slug) {
		metadata.ThinkingLevels[agent.ThinkingOff] = "none"
	}
	for _, tier := range model.ServiceTiers {
		metadata.FastMode = metadata.FastMode || tier.ID == fastServiceTier
	}
	return metadata
}

func reasoningFor(model backend.ModelMetadata, request agent.Request) (*responses.Reasoning, error) {
	effort, err := model.Effort(request)
	if err != nil {
		return nil, err
	}

	reasoning := &responses.Reasoning{Effort: effort}
	if request.ThinkingLevel != agent.ThinkingOff {
		reasoning.Summary = "auto"
	}
	return reasoning, nil
}
