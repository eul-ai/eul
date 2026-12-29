package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestAPIErrorCodeAndClassification(t *testing.T) {
	for _, test := range []struct {
		input string
		want  APIErrorCode
	}{
		{input: `{"code":"rate_limit"}`, want: "rate_limit"},
		{input: `{"code":429}`, want: "429"},
		{input: `{"code":null}`},
	} {
		var detail APIError
		if err := json.Unmarshal([]byte(test.input), &detail); err != nil {
			t.Fatal(err)
		}
		if detail.Code != test.want {
			t.Fatalf("code for %s = %q, want %q", test.input, detail.Code, test.want)
		}
	}
	if !(APIError{Code: "429"}).retryable() || !(APIError{Type: "overloaded_error"}).retryable() {
		t.Fatal("transient API error was not classified as retryable")
	}
	if !(APIError{Type: "invalid_request_error", Message: "maximum context exceeded"}).contextLimit() {
		t.Fatal("context limit API error was not classified")
	}
	if (APIError{Type: "invalid_request_error", Message: "max_tokens is too large: too many tokens requested"}).contextLimit() {
		t.Fatal("output token error was classified as an input context limit")
	}
}

func TestAPIErrorIncludesProviderDetail(t *testing.T) {
	detail := APIError{Code: "400", Message: "Provider returned error", Metadata: json.RawMessage(`{"provider_name":"Google AI Studio","raw":"{\"message\":\"Corrupted thought signature\"}"}`)}
	if formatted := detail.String(); !strings.Contains(formatted, "Google AI Studio") || !strings.Contains(formatted, "Corrupted thought signature") {
		t.Fatalf("formatted = %q", formatted)
	}
}

func TestResponseErrorClassification(t *testing.T) {
	for _, test := range []struct {
		name        string
		status      int
		body        string
		wantRetry   bool
		wantContext bool
	}{
		{name: "rate limit", status: http.StatusTooManyRequests, body: `{"error":{"type":"rate_limit_error","code":429,"message":"slow down"}}`, wantRetry: true},
		{name: "plain text", status: http.StatusBadGateway, body: "bad gateway", wantRetry: true},
		{name: "context limit", status: http.StatusBadRequest, body: `{"error":{"code":"context_length_exceeded","message":"too long"}}`, wantContext: true},
		{name: "permanent", status: http.StatusBadRequest, body: `{"error":{"type":"invalid_request_error","message":"bad request"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := responseError(&http.Response{
				StatusCode: test.status,
				Status:     http.StatusText(test.status),
				Header:     http.Header{"Retry-After": {"2"}},
				Body:       io.NopCloser(strings.NewReader(test.body)),
			})
			retryable, retry := errors.AsType[*agent.RetryableError](err)
			if retry != test.wantRetry || retry && retryable.After != 2*time.Second {
				t.Fatalf("error = %#v, retry = %t, want %t", err, retry, test.wantRetry)
			}
			if got := errors.Is(err, agent.ErrContextLimit); got != test.wantContext {
				t.Fatalf("error = %v, context limit = %t, want %t", err, got, test.wantContext)
			}
		})
	}
}

func TestStreamErrorClassification(t *testing.T) {
	for _, test := range []struct {
		name        string
		detail      APIError
		wantRetry   bool
		wantContext bool
	}{
		{name: "server failure", detail: APIError{Type: "server_error"}, wantRetry: true},
		{name: "overloaded", detail: APIError{Type: "api_error"}, wantRetry: true},
		{name: "context limit", detail: APIError{Code: "context_length_exceeded"}, wantContext: true},
		{name: "permanent", detail: APIError{Type: "invalid_request_error", Message: "bad request"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := StreamError("failed", test.detail)
			if _, retry := errors.AsType[*agent.RetryableError](err); retry != test.wantRetry {
				t.Fatalf("error = %v, retry = %t, want %t", err, retry, test.wantRetry)
			}
			if got := errors.Is(err, agent.ErrContextLimit); got != test.wantContext {
				t.Fatalf("error = %v, context limit = %t, want %t", err, got, test.wantContext)
			}
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, time.August, 15, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		header http.Header
		want   time.Duration
	}{
		{header: http.Header{"Retry-After": {"2"}}, want: 2 * time.Second},
		{header: http.Header{"Retry-After": {now.Add(3 * time.Second).Format(http.TimeFormat)}}, want: 3 * time.Second},
		{header: http.Header{"Retry-After": {now.Add(-time.Second).Format(http.TimeFormat)}}},
		{header: http.Header{"Retry-After": {"invalid"}}},
		{header: http.Header{"Retry-After-Ms": {"1500"}, "Retry-After": {"2"}}, want: 1500 * time.Millisecond},
	} {
		if got := parseRetryAfter(test.header, now); got != test.want {
			t.Fatalf("parseRetryAfter(%v) = %s, want %s", test.header, got, test.want)
		}
	}
}

func TestRetryableNetworkErrors(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests, http.StatusInternalServerError} {
		if !retryableHTTPStatus(status) {
			t.Fatalf("status %d is not retryable", status)
		}
	}
	if retryableHTTPStatus(http.StatusBadRequest) {
		t.Fatal("bad request is retryable")
	}

	for _, err := range []error{
		context.DeadlineExceeded,
		errIdleTimeout,
		io.EOF,
		io.ErrUnexpectedEOF,
		syscall.ECONNRESET,
		&net.DNSError{IsTimeout: true},
		http2StreamError{Code: 2},
	} {
		if !retryableNetworkError(err) {
			t.Fatalf("network error %T is not retryable", err)
		}
	}
	if retryableNetworkError(errors.New("permanent")) {
		t.Fatal("permanent error is retryable")
	}
}
