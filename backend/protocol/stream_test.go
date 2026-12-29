package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
)

type testWire func(io.Reader) (Result, error)

func (testWire) MarshalJSON() ([]byte, error) { return []byte(`{"input":[]}`), nil }

func (read testWire) Read(body io.Reader, _ agent.StreamObserver) (Result, error) { return read(body) }

func (testWire) SummaryItems(string, bool) []json.RawMessage { return nil }

func readText(body io.Reader) (Result, error) {
	data, err := io.ReadAll(body)
	return Result{Text: string(data)}, err
}

func newTestClient(transport roundTripperFunc) *Client {
	return New(Options{
		HTTPClient: &http.Client{Transport: transport},
		Endpoint:   "https://example.test/responses",
		PrepareRequest: func(_ context.Context, request *http.Request) error {
			request.Header.Set("Authorization", "Bearer token")
			return nil
		},
	})
}

func TestCompleteOwnsRequestLifecycle(t *testing.T) {
	body := &trackingReadCloser{Reader: strings.NewReader("stream")}
	requests := 0
	client := newTestClient(func(request *http.Request) (*http.Response, error) {
		requests++
		sent, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		if request.Method != http.MethodPost || request.URL.String() != "https://example.test/responses" || string(sent) != `{"input":[]}` || request.Header.Get("Accept") != "text/event-stream" || request.Header.Get("Content-Type") != "application/json" || request.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("request = %+v body=%s", request, sent)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})

	result, err := client.Complete(context.Background(), testWire(readText), agent.StreamObserver{}, "request")
	if err != nil || result.Text != "stream" || requests != 1 || !body.closed {
		t.Fatalf("result=%+v requests=%d closed=%t err=%v", result, requests, body.closed, err)
	}
}

func TestCompleteClosesFailedResponse(t *testing.T) {
	body := &trackingReadCloser{Reader: strings.NewReader("failed")}
	client := newTestClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusInternalServerError, Status: "500", Body: body}, nil
	})
	_, err := client.Complete(context.Background(), testWire(readText), agent.StreamObserver{}, "request")
	if _, retry := errors.AsType[*agent.RetryableError](err); !retry || !body.closed {
		t.Fatalf("error = %v, closed = %t", err, body.closed)
	}
}

func TestCompleteCancelsIdleResponseOnly(t *testing.T) {
	previous := idleTimeout
	idleTimeout = 100 * time.Millisecond
	defer func() { idleTimeout = previous }()

	const chunks = 5
	client := newTestClient(func(request *http.Request) (*http.Response, error) {
		reader, writer := io.Pipe()
		go func() {
			for range chunks {
				time.Sleep(idleTimeout * 2 / 5)
				_, _ = io.WriteString(writer, "x")
			}
			<-request.Context().Done()
			writer.CloseWithError(request.Context().Err())
		}()
		return &http.Response{StatusCode: http.StatusOK, Body: reader}, nil
	})

	received := 0
	_, err := client.Complete(context.Background(), testWire(func(reader io.Reader) (Result, error) {
		result, err := readText(reader)
		received = len(result.Text)
		return result, err
	}), agent.StreamObserver{}, "request")
	if received != chunks || !errors.Is(err, errIdleTimeout) {
		t.Fatalf("received=%d error=%v", received, err)
	}
	if _, retry := errors.AsType[*agent.RetryableError](err); !retry {
		t.Fatal("idle timeout is not retryable")
	}
}

func TestCompleteReturnsCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	client := newTestClient(func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, io.EOF
	})
	if _, err := client.Complete(ctx, testWire(readText), agent.StreamObserver{}, "request"); err != context.Canceled {
		t.Fatalf("Complete() error = %v", err)
	}
}

type trackingReadCloser struct {
	io.Reader
	closed bool
}

func (body *trackingReadCloser) Close() error {
	body.closed = true
	return nil
}
