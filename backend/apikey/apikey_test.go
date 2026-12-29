package apikey

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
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
	for _, config := range []config{openRouter, abliteration} {
		t.Setenv(config.keyVariable, " ")
		if _, err := config.open(context.Background(), &http.Client{}); err == nil {
			t.Fatalf("%s opened without an API key", config.id)
		}
	}
}

func TestOpenReportsInvalidKey(t *testing.T) {
	client := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") == "" {
			fmt.Fprint(writer, `{"data":[]}`)
			return
		}
		writer.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(writer, `{"error":{"message":"invalid key"}}`)
	}))

	for _, config := range []config{openRouter, abliteration} {
		t.Setenv(config.keyVariable, "secret")
		if _, err := config.open(context.Background(), client); err == nil || !strings.Contains(err.Error(), "401") {
			t.Fatalf("%s open() error = %v", config.id, err)
		}
	}
}

func TestOpenRejectsMalformedResponse(t *testing.T) {
	for _, body := range []string{`{`, `{"data":{}} trailing`} {
		client := handlerClient(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(writer, body)
		}))
		t.Setenv(openRouter.keyVariable, "secret")
		if _, err := openRouter.open(context.Background(), client); err == nil {
			t.Fatalf("open() accepted the response %q", body)
		}
	}
}

func TestRequestOptionsRespectModelThinkingLevels(t *testing.T) {
	reasoning := backend.ModelMetadata{ThinkingLevels: backend.ThinkingEfforts([]string{"none", "medium"})}
	plain := backend.ModelMetadata{ThinkingLevels: thinkingLevels(nil)}
	for _, test := range []struct {
		name       string
		model      backend.ModelMetadata
		level      agent.ThinkingLevel
		wantEffort string
		wantErr    bool
	}{
		{name: "supported level", model: reasoning, level: agent.ThinkingMedium, wantEffort: "medium"},
		{name: "unsupported level", model: reasoning, level: agent.ThinkingMax, wantErr: true},
		{name: "plain model without thinking", model: plain, level: agent.ThinkingOff},
		{name: "plain model with thinking", model: plain, level: agent.ThinkingMedium, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, err := openRouter.requestOptions(test.model, agent.Request{ThinkingLevel: test.level})
			if (err != nil) != test.wantErr {
				t.Fatalf("requestOptions() error = %v", err)
			}
			effort := ""
			if options.Reasoning != nil {
				effort = options.Reasoning.Effort
			}
			if effort != test.wantEffort {
				t.Fatalf("effort = %q, want %q", effort, test.wantEffort)
			}
		})
	}
}
