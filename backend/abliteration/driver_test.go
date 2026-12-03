package abliteration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func handlerClient(handler http.Handler) *http.Client {
	return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Result(), nil
	})}
}

func TestOpenRequiresAPIKey(t *testing.T) {
	t.Setenv("ABLITERATION_API_KEY", " ")
	if _, err := (driver{baseURL: "https://abliteration.test"}).open(context.Background(), ""); err == nil {
		t.Fatal("open() accepted a missing API key")
	}
}

func TestOpenLoadsModelsAndCreatesProvider(t *testing.T) {
	var wire map[string]json.RawMessage
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("%s authorization = %q", request.URL.Path, request.Header.Get("Authorization"))
		}
		switch request.URL.Path {
		case "/models":
			fmt.Fprint(writer, `{"object":"list","data":[{"id":"reasoning","context_length":1000000,"supported_features":["tools","reasoning"]},{"id":"plain","context_length":32000,"supported_features":["tools"]}]}`)
		case "/responses":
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
	opened, err := (driver{baseURL: "https://abliteration.test", httpClient: server}).open(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}

	reasoning, err := opened.Model("reasoning")
	if err != nil || reasoning.ContextWindow != 1000000 || !slices.Equal(reasoning.ThinkingLevels, agent.ThinkingLevels()) {
		t.Fatalf("reasoning metadata = %+v, %v", reasoning, err)
	}
	plain, err := opened.Model("plain")
	if err != nil || plain.ContextWindow != 32000 || !slices.Equal(plain.ThinkingLevels, []agent.ThinkingLevel{agent.ThinkingOff}) {
		t.Fatalf("plain metadata = %+v, %v", plain, err)
	}

	_, err = opened.Provider.Generate(context.Background(), agent.Request{
		SessionID:     "session-123",
		Model:         "reasoning",
		ThinkingLevel: agent.ThinkingXHigh,
		Tools:         []agent.ToolDefinition{{Name: "read", Parameters: agent.JSONSchema{Type: "object"}}},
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

func TestRequestOptionsRejectThinkingOnPlainModels(t *testing.T) {
	options := requestOptions(buildModels(modelCatalog{Data: []modelDescription{{ID: "plain"}}}))

	if _, err := options(agent.Request{Model: "plain", ThinkingLevel: agent.ThinkingMedium}); err == nil {
		t.Fatal("plain model accepted a thinking level")
	}
	off, err := options(agent.Request{Model: "plain", ThinkingLevel: agent.ThinkingOff})
	if err != nil || off.Reasoning != nil {
		t.Fatalf("plain model off options = %+v, %v", off, err)
	}
}

func TestOpenReportsInvalidKey(t *testing.T) {
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(writer, `{"error":{"message":"Invalid API key.","type":"auth_error","code":"invalid_api_key"}}`)
	}))

	t.Setenv("ABLITERATION_API_KEY", "secret")
	_, err := (driver{baseURL: "https://abliteration.test", httpClient: server}).open(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("open() error = %v", err)
	}
}

func TestAccountUsageReportsRemainingCredits(t *testing.T) {
	server := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/credits" || request.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("request = %s, authorization = %q", request.URL.Path, request.Header.Get("Authorization"))
		}
		fmt.Fprint(writer, `{"data":{"total_credits":100,"total_usage":25.5}}`)
	}))

	usage, err := (account{apiKey: "secret", baseURL: "https://abliteration.test", client: server}).usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usage.LimitRemainingUSD == nil || *usage.LimitRemainingUSD != 74.5 {
		t.Fatalf("limit remaining = %v", usage.LimitRemainingUSD)
	}
}
