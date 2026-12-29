package protocol

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend/httpclient"
	"github.com/eul-ai/eul/clip"
)

const maxErrorBytes = 64 * 1024

var ErrIncompleteStream error = &agent.RetryableError{Err: errors.New("stream ended before the response completed")}

// wrappedError shows a message of its own for its cause.
type wrappedError struct {
	message string
	cause   error
}

func (err *wrappedError) Error() string { return err.message }
func (err *wrappedError) Unwrap() error { return err.cause }

type APIErrorCode string

func (code *APIErrorCode) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*code = ""
		return nil
	}

	var text string
	if json.Unmarshal(data, &text) == nil {
		*code = APIErrorCode(text)
		return nil
	}

	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	*code = APIErrorCode(number.String())
	return nil
}

type APIError struct {
	Type     string          `json:"type"`
	Code     APIErrorCode    `json:"code"`
	Message  string          `json:"message"`
	Metadata json.RawMessage `json:"metadata"`
}

func (detail APIError) String() string {
	parts := make([]string, 0, 2)
	if detail.Type != "" {
		parts = append(parts, detail.Type)
	}
	if detail.Code != "" {
		parts = append(parts, string(detail.Code))
	}
	text := strings.Join(parts, "/")
	if text != "" && detail.Message != "" {
		text += ": "
	}
	text += detail.Message

	provider := formatProviderError(detail.Metadata)
	switch {
	case provider == "":
		return text
	case text == "":
		return provider
	default:
		return text + "; " + provider
	}
}

func formatProviderError(metadata json.RawMessage) string {
	var provider struct {
		Name string          `json:"provider_name"`
		Raw  json.RawMessage `json:"raw"`
	}
	_ = json.Unmarshal(metadata, &provider)

	name := strings.TrimSpace(provider.Name)
	detail := strings.TrimSpace(string(provider.Raw))
	var decoded string
	if json.Unmarshal(provider.Raw, &decoded) == nil {
		detail = strings.TrimSpace(decoded)
	}

	switch {
	case name == "":
		return detail
	case detail == "":
		return name
	default:
		return name + ": " + detail
	}
}

func (detail APIError) contextLimit() bool {
	code := strings.ToLower(string(detail.Code))
	typeName := strings.ToLower(detail.Type)
	if code == "context_length_exceeded" || typeName == "context_length_exceeded" {
		return true
	}
	if typeName != "invalid_request_error" && code != "invalid_request_error" && code != "bad_request" {
		return false
	}
	message := strings.ToLower(detail.Message)
	return strings.Contains(message, "context length") ||
		strings.Contains(message, "maximum context") ||
		strings.Contains(message, "prompt is too long")
}

func (detail APIError) retryable() bool {
	if code, err := strconv.Atoi(string(detail.Code)); err == nil && retryableHTTPStatus(code) {
		return true
	}
	for _, value := range []string{detail.Type, string(detail.Code)} {
		switch strings.ToLower(value) {
		case "server_error", "service_unavailable_error", "server_is_overloaded", "rate_limit", "rate_limit_error", "rate_limit_exceeded", "api_error", "overloaded_error":
			return true
		}
	}
	return false
}

// StreamError returns the error for a failure reported inside a response stream.
func StreamError(context string, detail APIError) error {
	message := context + ": " + cmp.Or(detail.String(), "unspecified error")
	switch {
	case detail.contextLimit():
		return &wrappedError{message: message, cause: agent.ErrContextLimit}
	case detail.retryable():
		return &agent.RetryableError{Err: errors.New(message)}
	default:
		return errors.New(message)
	}
}

// responseError returns the error for a response without a success status.
func responseError(response *http.Response) error {
	detail, text := readAPIError(response.Body)
	message := "HTTP " + response.Status + ": " + text
	switch {
	case detail.contextLimit():
		return &wrappedError{message: message, cause: agent.ErrContextLimit}
	case retryableHTTPStatus(response.StatusCode):
		return &agent.RetryableError{Err: errors.New(message), After: parseRetryAfter(response.Header, time.Now())}
	default:
		return errors.New(message)
	}
}

func readAPIError(body io.Reader) (APIError, string) {
	encoded, truncated, err := httpclient.ReadBounded(body, maxErrorBytes)
	text := strings.TrimSpace(string(encoded))
	switch {
	case err != nil:
		return APIError{}, "read error response: " + err.Error()
	case truncated:
		return APIError{}, text + " [truncated]"
	}

	var envelope struct {
		Error APIError `json:"error"`
	}
	if json.Unmarshal(encoded, &envelope) == nil {
		if formatted := envelope.Error.String(); formatted != "" {
			return envelope.Error, formatted
		}
	}
	return APIError{}, cmp.Or(text, "empty error response")
}

func (client *Client) errorf(format string, arguments ...any) error {
	return client.wrap(fmt.Errorf(format, arguments...))
}

func (client *Client) wrap(err error) error {
	message := client.errorPrefix + ": " + strings.ToValidUTF8(err.Error(), "�")
	return &wrappedError{message: clip.Prefix(message, maxErrorBytes), cause: err}
}

func retryableHTTPStatus(status int) bool {
	return status == http.StatusRequestTimeout ||
		status == http.StatusConflict ||
		status == http.StatusTooManyRequests ||
		status >= http.StatusInternalServerError && status <= 599
}

func parseRetryAfter(header http.Header, now time.Time) time.Duration {
	if delay, err := time.ParseDuration(strings.TrimSpace(header.Get("retry-after-ms")) + "ms"); err == nil && delay > 0 {
		return delay
	}

	value := strings.TrimSpace(header.Get("Retry-After"))
	if delay, err := time.ParseDuration(value + "s"); err == nil {
		return max(0, delay)
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	return max(0, when.Sub(now))
}

// net/http exposes its internal HTTP/2 stream errors to matching structs through errors.As.
type http2StreamErrorCode uint32

type http2StreamError struct {
	StreamID uint32
	Code     http2StreamErrorCode
	Cause    error
}

func (http2StreamError) Error() string { return "HTTP/2 stream error" }

func retryableNetworkError(err error) bool {
	const http2InternalError http2StreamErrorCode = 2

	if streamErr, ok := errors.AsType[http2StreamError](err); ok && streamErr.Code == http2InternalError {
		return true
	}

	for _, target := range []error{
		context.DeadlineExceeded,
		io.EOF,
		io.ErrUnexpectedEOF,
		syscall.ECONNABORTED,
		syscall.ECONNREFUSED,
		syscall.ECONNRESET,
		syscall.EPIPE,
		syscall.ETIMEDOUT,
	} {
		if errors.Is(err, target) {
			return true
		}
	}

	networkErr, ok := errors.AsType[net.Error](err)
	return ok && networkErr.Timeout()
}
