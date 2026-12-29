package anthropic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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
			name:      "overloaded",
			status:    http.StatusTooManyRequests,
			body:      `{"type":"error","error":{"type":"overloaded_error","message":"slow down secret"}}`,
			wantRetry: true,
		},
		{
			name:        "context limit",
			status:      http.StatusBadRequest,
			body:        `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long secret"}}`,
			wantContext: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newTestClient(roundTripperFunc(func(*http.Request) (*http.Response, error) {
				header := make(http.Header)
				header.Set("retry-after-ms", "2000")
				return &http.Response{
					StatusCode: test.status,
					Status:     http.StatusText(test.status),
					Header:     header,
					Body:       io.NopCloser(strings.NewReader(test.body)),
				}, nil
			}), RequestOptions{MaxTokens: 100})
			_, err := client.Generate(context.Background(), agent.Request{
				Model:  "model",
				Inputs: []agent.Input{agent.NewTextInput("hello")},
			}, agent.StreamObserver{})
			if err == nil {
				t.Fatal("Generate() succeeded")
			}
			retryable, retry := errors.AsType[*agent.RetryableError](err)
			if retry != test.wantRetry {
				t.Fatalf("retry = %v, want %v", retry, test.wantRetry)
			}
			if retry && retryable.After != 2*time.Second {
				t.Fatalf("retry delay = %s", retryable.After)
			}
			if got := errors.Is(err, agent.ErrContextLimit); got != test.wantContext {
				t.Fatalf("context limit = %v, want %v", got, test.wantContext)
			}
		})
	}
}

func TestGenerateClosesBodyWhenCanceledDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := &cancelingReadCloser{cancel: cancel}
	client := newTestClient(roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       body,
		}, nil
	}), RequestOptions{MaxTokens: 100})

	_, err := client.Generate(ctx, agent.Request{Model: "model", Inputs: []agent.Input{agent.NewTextInput("hello")}}, agent.StreamObserver{})
	if err != context.Canceled || !body.closed {
		t.Fatalf("Generate() error = %v, body closed = %v", err, body.closed)
	}
}

type cancelingReadCloser struct {
	cancel context.CancelFunc
	closed bool
}

func (reader *cancelingReadCloser) Read([]byte) (int, error) {
	reader.cancel()
	return 0, context.Canceled
}

func (reader *cancelingReadCloser) Close() error {
	reader.closed = true
	return nil
}

func TestGenerateHonorsCanceledContext(t *testing.T) {
	client := newTestClient(nil, RequestOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Generate(ctx, agent.Request{}, agent.StreamObserver{}); err != context.Canceled {
		t.Fatalf("Generate() error = %v", err)
	}
}
