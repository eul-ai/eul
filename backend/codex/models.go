package codex

import (
	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/protocol/responses"
)

const (
	modelFast     = "gpt-5.6-luna"
	modelBalanced = "gpt-5.6-terra"
	modelMain     = "gpt-5.6-sol"
)

var efforts = agent.ThinkingLevelMap{
	agent.ThinkingOff:    "none",
	agent.ThinkingLow:    "low",
	agent.ThinkingMedium: "medium",
	agent.ThinkingHigh:   "high",
	agent.ThinkingXHigh:  "xhigh",
	agent.ThinkingMax:    "max",
}

var models = map[string]backend.ModelMetadata{
	modelFast:     {ContextWindow: 272_000, ThinkingLevels: efforts, FastMode: true},
	modelBalanced: {ContextWindow: 272_000, ThinkingLevels: efforts, FastMode: true},
	modelMain:     {ContextWindow: 272_000, ThinkingLevels: efforts, FastMode: true},
}

func reasoningFor(request agent.Request) (*responses.Reasoning, error) {
	effort, err := models[request.Model].Effort(request)
	if err != nil {
		return nil, err
	}

	reasoning := &responses.Reasoning{Effort: effort}
	if request.ThinkingLevel != agent.ThinkingOff {
		reasoning.Summary = "auto"
	}
	return reasoning, nil
}
