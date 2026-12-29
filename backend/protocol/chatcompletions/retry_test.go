package chatcompletions

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
)

func TestHTTPErrorRetryAndContextClassification(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantRetry   bool
		wantContext bool
	}{
		{
			name:      "rate limit",
			status:    http.StatusTooManyRequests,
			body:      `{"error":{"type":"rate_limit_error","message":"slow down secret"}}`,
			wantRetry: true,
		},
		{
			name:        "context limit",
			status:      http.StatusBadRequest,
			body:        `{"error":{"code":"context_length_exceeded","message":"too long secret"}}`,
			wantContext: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newTestClient(roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: test.status,
					Status:     http.StatusText(test.status),
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(test.body)),
				}, nil
			}), RequestOptions{})
			_, err := client.Generate(context.Background(), agent.Request{
				Model:  "model",
				Inputs: []agent.Input{agent.NewTextInput("hello")},
			}, agent.StreamObserver{})
			if err == nil {
				t.Fatal("Generate() succeeded")
			}
			if _, retry := errors.AsType[*agent.RetryableError](err); retry != test.wantRetry {
				t.Fatalf("retry = %v, want %v", retry, test.wantRetry)
			}
			if got := errors.Is(err, agent.ErrContextLimit); got != test.wantContext {
				t.Fatalf("context limit = %v, want %v", got, test.wantContext)
			}
		})
	}
}

func TestGenerateHonorsCanceledContext(t *testing.T) {
	client := newTestClient(nil, RequestOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Generate(ctx, agent.Request{}, agent.StreamObserver{}); err != context.Canceled {
		t.Fatalf("Generate() error = %v", err)
	}
}
