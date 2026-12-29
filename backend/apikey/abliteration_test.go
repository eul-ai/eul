package apikey

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
)

func TestAbliterationLoadsModelsAndCreatesProvider(t *testing.T) {
	var wire map[string]json.RawMessage
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("%s authorization = %q", request.URL.Path, request.Header.Get("Authorization"))
		}
		switch request.URL.Path {
		case "/v1/models":
			fmt.Fprint(writer, `{"object":"list","data":[{"id":"reasoning","context_length":1000000,"supported_features":["tools","reasoning"]},{"id":"plain","context_length":32000,"supported_features":["tools"]}]}`)
		case "/v1/responses":
			if err := json.NewDecoder(request.Body).Decode(&wire); err != nil {
				t.Error(err)
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n")
		default:
			t.Errorf("path = %q", request.URL.Path)
			writer.WriteHeader(http.StatusNotFound)
		}
	}))

	t.Setenv("ABLITERATION_API_KEY", "secret")
	opened, err := abliteration.open(context.Background(), server)
	if err != nil {
		t.Fatal(err)
	}

	reasoning, err := opened.Model("reasoning")
	if err != nil || reasoning.ContextWindow != 1000000 || !slices.Equal(reasoning.ThinkingLevels.SupportedLevels(), agent.ThinkingLevels()) {
		t.Fatalf("reasoning metadata = %+v, %v", reasoning, err)
	}
	plain, err := opened.Model("plain")
	if err != nil || plain.ContextWindow != 32000 || !slices.Equal(plain.ThinkingLevels.SupportedLevels(), []agent.ThinkingLevel{agent.ThinkingOff}) {
		t.Fatalf("plain metadata = %+v, %v", plain, err)
	}

	_, err = opened.Provider.Generate(context.Background(), agent.Request{
		SessionID:     "session-123",
		Model:         "reasoning",
		ThinkingLevel: agent.ThinkingXHigh,
		Tools:         []agent.ToolDefinition{{Name: "read", Parameters: json.RawMessage(`{"type":"object"}`)}},
	}, agent.StreamObserver{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["session_id"]; ok {
		t.Errorf("request sent session_id, which the Abliteration API does not define")
	}
	if string(wire["reasoning"]) != `{"effort":"xhigh"}` || string(wire["tool_choice"]) != `"auto"` {
		t.Errorf("request = %s", wire)
	}
}

func TestAbliterationUsageReportsRemainingCredits(t *testing.T) {
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/credits" || request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("request = %s, authorization = %q", request.URL.Path, request.Header.Get("Authorization"))
		}
		fmt.Fprint(writer, `{"data":{"total_credits":100,"total_usage":25.5}}`)
	}))

	usage, err := account{config: abliteration, apiKey: "secret", client: server}.usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usage.LimitRemainingUSD == nil || *usage.LimitRemainingUSD != 74.5 {
		t.Fatalf("limit remaining = %v", usage.LimitRemainingUSD)
	}
}
