package apikey

import (
	"context"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/httpclient"
)

var openRouter = config{
	id:          "openrouter",
	name:        "OpenRouter",
	keyVariable: "OPENROUTER_API_KEY",
	baseURL:     "https://openrouter.ai/api/v1",
	headers: map[string]string{
		"HTTP-Referer": "https://github.com/eul-ai/eul",
		"X-Title":      "Eul",
	},
	checkKey:           true,
	loadModels:         loadOpenRouterModels,
	loadUsage:          loadOpenRouterUsage,
	reportsCost:        true,
	sendsSessionID:     true,
	encryptedReasoning: true,
}

func OpenRouter() backend.Backend {
	return openRouter.backend()
}

type openRouterModel struct {
	ID            string `json:"id"`
	ContextLength int64  `json:"context_length"`
	Reasoning     struct {
		Mandatory        bool     `json:"mandatory"`
		SupportedEfforts []string `json:"supported_efforts"`
	} `json:"reasoning"`
}

func loadOpenRouterModels(ctx context.Context, account account) (map[string]backend.ModelMetadata, error) {
	var result struct {
		Data []openRouterModel `json:"data"`
	}
	if err := httpclient.GetJSON(ctx, account.client, account.config.baseURL+"/models", account.identify, &result); err != nil {
		return nil, err
	}

	models := make(map[string]backend.ModelMetadata, len(result.Data))
	for _, model := range result.Data {
		if strings.TrimSpace(model.ID) == "" || model.ContextLength < 0 {
			continue
		}
		models[model.ID] = backend.ModelMetadata{
			ContextWindow:  model.ContextLength,
			ThinkingLevels: model.thinkingLevels(),
		}
	}
	return models, nil
}

func (model openRouterModel) thinkingLevels() agent.ThinkingLevelMap {
	efforts := backend.ThinkingEfforts(model.Reasoning.SupportedEfforts)
	if len(model.Reasoning.SupportedEfforts) > 0 && !model.Reasoning.Mandatory {
		efforts[agent.ThinkingOff] = "none"
	}
	return thinkingLevels(efforts)
}

func loadOpenRouterUsage(ctx context.Context, account account) (backend.AccountUsage, error) {
	var result struct {
		Data struct {
			MonthlyUsage   float64  `json:"usage_monthly"`
			LimitRemaining *float64 `json:"limit_remaining"`
		} `json:"data"`
	}
	if err := httpclient.GetJSON(ctx, account.client, account.config.baseURL+"/key", account.authorize, &result); err != nil {
		return backend.AccountUsage{}, err
	}
	return backend.AccountUsage{
		MonthlyUsageUSD:   &result.Data.MonthlyUsage,
		LimitRemainingUSD: result.Data.LimitRemaining,
	}, nil
}
