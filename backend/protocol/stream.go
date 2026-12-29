package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/eul-ai/eul/agent"
)

const maxRequestBytes = 32 * 1024 * 1024

var (
	idleTimeout    = 10 * time.Minute
	errIdleTimeout = fmt.Errorf("response idle timeout: %w", context.DeadlineExceeded)
)

type idleReader struct {
	reader io.Reader
	idle   *time.Timer
}

func (reader idleReader) Read(data []byte) (int, error) {
	read, err := reader.reader.Read(data)
	if read > 0 {
		reader.idle.Reset(idleTimeout)
	}
	return read, err
}

// Complete sends a request and reads its streamed response.
func (client *Client) Complete(ctx context.Context, wire Wire, observer agent.StreamObserver, operation string) (Result, error) {
	body, err := json.Marshal(wire)
	switch {
	case err != nil:
		return Result{}, client.errorf("encode %s: %w", operation, err)
	case len(body) > maxRequestBytes:
		return Result{}, client.errorf("%s exceeds %d bytes", operation, maxRequestBytes)
	}

	streamCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	request, err := client.newRequest(streamCtx, body)
	if err != nil {
		return Result{}, client.errorf("create %s: %w", operation, err)
	}
	if err := client.prepareRequest(ctx, request); err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return Result{}, contextErr
		}
		return Result{}, err
	}

	idle := time.AfterFunc(idleTimeout, func() { cancel(errIdleTimeout) })
	defer idle.Stop()
	response, err := client.httpClient.Do(request)
	if err != nil {
		return Result{}, client.streamError(ctx, streamCtx, fmt.Errorf("%s failed: %w", operation, err))
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Result{}, client.wrap(responseError(response))
	}

	idle.Reset(idleTimeout)
	result, err := wire.Read(idleReader{reader: response.Body, idle: idle}, observer)
	if err != nil {
		return Result{}, client.streamError(ctx, streamCtx, err)
	}
	return result, nil
}

func (client *Client) newRequest(ctx context.Context, body []byte) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func (client *Client) streamError(ctx, streamCtx context.Context, err error) error {
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}

	if context.Cause(streamCtx) == errIdleTimeout {
		err = errIdleTimeout
	}
	if retryableNetworkError(err) {
		err = &agent.RetryableError{Err: err}
	}
	return client.wrap(err)
}
