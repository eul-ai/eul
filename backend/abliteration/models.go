package abliteration

import (
	"slices"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
)

const (
	modelMain = "abliterated-model-large-v2"
	modelFast = "abliterated-model-large-flash"
)

// Abliteration accepts every reasoning effort on every reasoning model.
var reasoningEfforts = backend.ThinkingEfforts([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max"})

type modelCatalog struct {
	Data []modelDescription `json:"data"`
}

type modelDescription struct {
	ID                string   `json:"id"`
	ContextLength     int64    `json:"context_length"`
	SupportedFeatures []string `json:"supported_features"`
}

type modelMetadata struct {
	contextWindow int64
	efforts       agent.ThinkingLevelMap
}

func buildModels(catalog modelCatalog) map[string]modelMetadata {
	models := make(map[string]modelMetadata, len(catalog.Data))
	for _, description := range catalog.Data {
		metadata := modelMetadata{contextWindow: description.ContextLength}
		if slices.Contains(description.SupportedFeatures, "reasoning") {
			metadata.efforts = reasoningEfforts
		}
		models[description.ID] = metadata
	}
	return models
}

func (metadata modelMetadata) backendMetadata() backend.ModelMetadata {
	levels := metadata.efforts.SupportedLevels()
	if len(levels) == 0 {
		levels = []agent.ThinkingLevel{agent.ThinkingOff}
	}
	return backend.ModelMetadata{ContextWindow: metadata.contextWindow, ThinkingLevels: levels}
}
