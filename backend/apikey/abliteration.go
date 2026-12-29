package apikey

import (
	"context"
	"slices"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/httpclient"
)

var abliteration = config{
	id:          "abliteration",
	name:        "Abliteration",
	keyVariable: "ABLITERATION_API_KEY",
	baseURL:     "https://api.abliteration.ai/v1",
	models: backend.Models{
		Main: "abliterated-model-large-v2",
		Fast: "abliterated-model-large-flash",
	},
	loadModels: loadAbliterationModels,
	loadUsage:  loadAbliterationUsage,
}

func Abliteration() backend.Backend {
	return abliteration.backend()
}

func loadAbliterationModels(ctx context.Context, account account) (map[string]backend.ModelMetadata, error) {
	var result struct {
		Data []struct {
			ID                string   `json:"id"`
			ContextLength     int64    `json:"context_length"`
			SupportedFeatures []string `json:"supported_features"`
		} `json:"data"`
	}
	if err := httpclient.GetJSON(ctx, account.client, account.config.baseURL+"/models", account.authorize, &result); err != nil {
		return nil, err
	}

	// Abliteration accepts every reasoning effort on every reasoning model.
	reasoningEfforts := backend.ThinkingEfforts([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max"})
	models := make(map[string]backend.ModelMetadata, len(result.Data))
	for _, model := range result.Data {
		var efforts agent.ThinkingLevelMap
		if slices.Contains(model.SupportedFeatures, "reasoning") {
			efforts = reasoningEfforts
		}
		models[model.ID] = backend.ModelMetadata{
			ContextWindow:  model.ContextLength,
			ThinkingLevels: thinkingLevels(efforts),
		}
	}
	return models, nil
}

func loadAbliterationUsage(ctx context.Context, account account) (backend.AccountUsage, error) {
	var result struct {
		Data struct {
			TotalCredits float64 `json:"total_credits"`
			TotalUsage   float64 `json:"total_usage"`
		} `json:"data"`
	}
	if err := httpclient.GetJSON(ctx, account.client, account.config.baseURL+"/credits", account.authorize, &result); err != nil {
		return backend.AccountUsage{}, err
	}
	remaining := result.Data.TotalCredits - result.Data.TotalUsage
	return backend.AccountUsage{LimitRemainingUSD: &remaining}, nil
}
