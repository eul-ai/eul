package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/codex/oauth"
)

const testModel = "gpt-5.6-sol"

const testModelsJSON = `{"models":[
	{"slug":"gpt-6-astra","visibility":"list","context_window":500000,"supported_reasoning_levels":[{"effort":"low"},{"effort":"high"},{"effort":"ultra"}],"service_tiers":[]},
	{"slug":"gpt-5.6-sol","supports_search_tool":true,"visibility":"list","context_window":272000,"supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"}],"service_tiers":[{"id":"priority","name":"Fast"}]},
	{"slug":"codex-auto-review","visibility":"hide","context_window":272000,"supported_reasoning_levels":[{"effort":"low"}]}
]}`

func serveModels(writer http.ResponseWriter, _ *http.Request) {
	fmt.Fprint(writer, testModelsJSON)
}

func testModels(t *testing.T) map[string]backend.ModelMetadata {
	t.Helper()
	models, err := loadModels(context.Background(), oauth.AccessCredential{}, handlerClient(serveModels))
	if err != nil {
		t.Fatal(err)
	}
	return models
}

func TestLoadModelsRequestsCatalogOfAccount(t *testing.T) {
	credential := oauth.AccessCredential{AccessToken: "token", AccountID: "account"}
	_, err := loadModels(context.Background(), credential, handlerClient(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Host != "chatgpt.com" || request.URL.Path != "/backend-api/codex/models" || request.URL.Query().Get("client_version") == "" {
			t.Errorf("request = %s %s", request.Method, request.URL)
		}
		if request.Header.Get("Authorization") != "Bearer token" || request.Header.Get("chatgpt-account-id") != "account" {
			t.Errorf("headers = %v", request.Header)
		}
		serveModels(writer, request)
	}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadModelsReadsListedModels(t *testing.T) {
	models := testModels(t)
	if names := slices.Sorted(maps.Keys(models)); !slices.Equal(names, []string{testModel, "gpt-6-astra"}) {
		t.Fatalf("models = %q", names)
	}

	want := backend.ModelMetadata{
		ContextWindow:  500_000,
		ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingLow: "low", agent.ThinkingHigh: "high"},
	}
	if got := models["gpt-6-astra"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("metadata = %+v, want %+v", got, want)
	}

	model := models[testModel]
	levels := []agent.ThinkingLevel{
		agent.ThinkingOff,
		agent.ThinkingLow,
		agent.ThinkingMedium,
		agent.ThinkingHigh,
		agent.ThinkingXHigh,
		agent.ThinkingMax,
	}
	if got := model.ThinkingLevels.SupportedLevels(); !slices.Equal(got, levels) || !model.FastMode || model.ContextWindow != 272_000 {
		t.Fatalf("metadata of %s = %+v", testModel, model)
	}
}

func TestReasoningForThinkingLevels(t *testing.T) {
	model := testModels(t)[testModel]
	if _, err := reasoningFor(model, agent.Request{Model: testModel, ThinkingLevel: agent.ThinkingMinimal}); err == nil {
		t.Fatal("minimal thinking was accepted")
	}

	for level, want := range map[agent.ThinkingLevel]string{
		agent.ThinkingOff:   `{"effort":"none"}`,
		agent.ThinkingLow:   `{"effort":"low","summary":"auto"}`,
		agent.ThinkingXHigh: `{"effort":"xhigh","summary":"auto"}`,
	} {
		reasoning, err := reasoningFor(model, agent.Request{Model: testModel, ThinkingLevel: level})
		if err != nil {
			t.Fatalf("reasoningFor(%q) error = %v", level, err)
		}
		if encoded, err := json.Marshal(reasoning); err != nil || string(encoded) != want {
			t.Fatalf("reasoningFor(%q) = %s, %v, want %s", level, encoded, err, want)
		}
	}
}
