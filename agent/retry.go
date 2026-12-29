package agent

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

const (
	maxGenerationAttempts = 20
	baseRetryDelay        = 500 * time.Millisecond
	maxRetryDelay         = 5 * time.Minute
)

// ErrContextLimit reports that a request does not fit the context window of its
// model.
var ErrContextLimit = errors.New("model context window exceeded")

// RetryableError reports a failure that may not happen again when the request is
// repeated.
type RetryableError struct {
	Err error
	// After is the shortest delay the provider asked for.
	After time.Duration
}

func (err *RetryableError) Error() string { return err.Err.Error() }
func (err *RetryableError) Unwrap() error { return err.Err }

func generationRetryDelay(err error, failedAttempts int) (time.Duration, bool) {
	retryable, ok := errors.AsType[*RetryableError](err)
	if !ok || failedAttempts >= maxGenerationAttempts {
		return 0, false
	}

	delay := baseRetryDelay
	for attempt := 1; attempt < failedAttempts && delay < maxRetryDelay; attempt++ {
		delay = min(delay*2, maxRetryDelay)
	}
	quarter := delay / 4
	delay += time.Duration(rand.Int64N(int64(quarter)*2+1)) - quarter
	return min(max(delay, retryable.After), maxRetryDelay), true
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
