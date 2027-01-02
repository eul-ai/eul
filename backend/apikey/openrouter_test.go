package apikey

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
)

func TestOpenRouterRequest(t *testing.T) {
	calls := 0
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		if request.URL.Path != "/api/v1/responses" || request.Method != http.MethodPost {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		for header, want := range map[string]string{
			"Authorization": "Bearer secret",
			"HTTP-Referer":  "https://github.com/eul-ai/eul",
			"X-Title":       "Eul",
			"User-Agent":    "eul",
		} {
			if got := request.Header.Get(header); got != want {
				t.Errorf("header %s = %q, want %q", header, got, want)
			}
		}
		if request.Header.Get("chatgpt-account-id") != "" || request.Header.Get("OpenAI-Beta") != "" || request.Header.Get("x-codex-beta-features") != "" {
			t.Errorf("Codex headers leaked: %v", request.Header)
		}

		var wire struct {
			Tools             []json.RawMessage `json:"tools"`
			SessionID         string            `json:"session_id"`
			Model             string            `json:"model"`
			Stream            bool              `json:"stream"`
			Reasoning         map[string]string `json:"reasoning"`
			Include           []string          `json:"include"`
			ServiceTier       string            `json:"service_tier"`
			ToolChoice        string            `json:"tool_choice"`
			ParallelToolCalls bool              `json:"parallel_tool_calls"`
		}
		if err := json.NewDecoder(request.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		if len(wire.Tools) != 3 || string(wire.Tools[1]) != `{"type":"openrouter:web_search"}` || string(wire.Tools[2]) != `{"type":"openrouter:web_fetch"}` {
			t.Errorf("tools = %s", wire.Tools)
		}
		if wire.SessionID != "session-123" || wire.Model != "vendor/model" || !wire.Stream || wire.Reasoning["effort"] != "high" || len(wire.Include) != 1 || wire.Include[0] != "reasoning.encrypted_content" || wire.ServiceTier != "" || wire.ToolChoice != "auto" || !wire.ParallelToolCalls {
			t.Errorf("request = %+v", wire)
		}

		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n")
	}))

	client := account{config: openRouter, apiKey: "secret"}.newProvider(server, map[string]backend.ModelMetadata{
		"vendor/model": {ThinkingLevels: backend.ThinkingEfforts([]string{"high"})},
	})
	_, err := client.Generate(context.Background(), agent.Request{
		SessionID:     "session-123",
		Model:         "vendor/model",
		ThinkingLevel: agent.ThinkingHigh,
		WebTools:      true,
		Tools:         []agent.ToolDefinition{{Name: "read", Parameters: json.RawMessage(`{"type":"object"}`)}},
	}, agent.StreamObserver{})
	if err != nil || calls != 1 {
		t.Fatalf("Generate() error = %v, calls = %d", err, calls)
	}
}

func TestOpenRouterThinkingLevels(t *testing.T) {
	for _, test := range []struct {
		name      string
		mandatory bool
		efforts   []string
		want      []agent.ThinkingLevel
	}{
		{name: "plain", want: []agent.ThinkingLevel{agent.ThinkingOff}},
		{name: "optional", efforts: []string{"high", "low", "unsupported"}, want: []agent.ThinkingLevel{agent.ThinkingOff, agent.ThinkingLow, agent.ThinkingHigh}},
		{name: "mandatory", mandatory: true, efforts: []string{"high", "medium", "low"}, want: []agent.ThinkingLevel{agent.ThinkingLow, agent.ThinkingMedium, agent.ThinkingHigh}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var model openRouterModel
			model.Reasoning.Mandatory = test.mandatory
			model.Reasoning.SupportedEfforts = test.efforts
			if got := model.thinkingLevels().SupportedLevels(); !slices.Equal(got, test.want) {
				t.Fatalf("levels = %v, want %v", got, test.want)
			}
		})
	}
}

func TestOpenRouterChecksCredentialsLoadsModelsAndCreatesProvider(t *testing.T) {
	requests := 0
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if request.Header.Get("HTTP-Referer") == "" || request.Header.Get("X-Title") != "Eul" {
			t.Errorf("headers = %v", request.Header)
		}
		switch request.URL.Path {
		case "/api/v1/key":
			if request.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("authorization = %q", request.Header.Get("Authorization"))
			}
			fmt.Fprint(writer, `{"data":{"label":"test"}}`)
		case "/api/v1/models":
			if request.Header.Get("Authorization") != "" {
				t.Errorf("public model request authorization = %q", request.Header.Get("Authorization"))
			}
			fmt.Fprint(writer, `{"data":[{"id":"vendor/reasoning","context_length":128000,"reasoning":{"mandatory":true,"supported_efforts":["high","medium","low"],"default_effort":"medium"}},{"id":"vendor/plain","context_length":32000}]}`)
		case "/api/v1/responses":
			if request.Header.Get("Authorization") != "Bearer secret" {
				t.Errorf("generation authorization = %q", request.Header.Get("Authorization"))
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		default:
			t.Errorf("path = %q", request.URL.Path)
			writer.WriteHeader(http.StatusNotFound)
		}
	}))

	opened, err := openRouter.open(context.Background(), "secret", server)
	if err != nil {
		t.Fatal(err)
	}
	if !opened.UseReviewerSessionID {
		t.Fatal("OpenRouter reviewer session ID disabled")
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}

	reasoning, err := opened.Model("vendor/reasoning")
	if err != nil {
		t.Fatal(err)
	}
	if !reasoning.WebSearch || reasoning.ContextWindow != 128000 || !slices.Equal(reasoning.ThinkingLevels.SupportedLevels(), []agent.ThinkingLevel{agent.ThinkingLow, agent.ThinkingMedium, agent.ThinkingHigh}) || reasoning.FastMode {
		t.Fatalf("reasoning metadata = %+v", reasoning)
	}
	plain, err := opened.Model("vendor/plain")
	if err != nil || plain.ContextWindow != 32000 || !slices.Equal(plain.ThinkingLevels.SupportedLevels(), []agent.ThinkingLevel{agent.ThinkingOff}) {
		t.Fatalf("plain metadata = %+v, %v", plain, err)
	}
	if _, err := opened.Model("unknown"); err == nil {
		t.Fatal("unknown model was accepted")
	}

	if _, err := opened.Provider.Generate(context.Background(), agent.Request{
		Model: "vendor/plain", ThinkingLevel: agent.ThinkingOff,
	}, agent.StreamObserver{}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRouterLoadsUsage(t *testing.T) {
	limitedRemaining := 87.66
	tests := []struct {
		name          string
		body          string
		wantRemaining *float64
	}{
		{name: "limited key", body: `{"data":{"limit_remaining":87.66}}`, wantRemaining: &limitedRemaining},
		{name: "unlimited key", body: `{"data":{"limit_remaining":null}}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodGet || request.URL.Path != "/api/v1/key" || request.Header.Get("Authorization") != "Bearer secret" {
					t.Errorf("request = %s %s, authorization = %q", request.Method, request.URL.Path, request.Header.Get("Authorization"))
				}
				fmt.Fprint(writer, test.body)
			}))

			usage, err := account{config: openRouter, apiKey: "secret", client: server}.usage(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case test.wantRemaining == nil && usage.LimitRemainingUSD != nil:
				t.Fatalf("limit remaining = %v, want nil", *usage.LimitRemainingUSD)
			case test.wantRemaining != nil && (usage.LimitRemainingUSD == nil || *usage.LimitRemainingUSD != *test.wantRemaining):
				t.Fatalf("limit remaining = %v, want %v", usage.LimitRemainingUSD, *test.wantRemaining)
			}
		})
	}
}
