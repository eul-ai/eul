package tool

import (
	"strings"
	"sync"
	"time"

	"github.com/eul-ai/eul/agent"
)

func (b bashTool) presentOutput(args bashArguments, output, outcome string, elapsed time.Duration) agent.ToolPresentation {
	presentation := b.present(args)
	presentation.Outcome = outcome
	output = strings.ReplaceAll(output, "\r\n", "\n")
	if trimmed := strings.TrimSpace(output); trimmed != "" {
		presentation.Lines = strings.Split(trimmed, "\n")
	}
	presentation.TailLines = bashPreviewLines
	presentation.Elapsed = max(time.Nanosecond, elapsed)
	return presentation
}

type tailCapture struct {
	mu        sync.Mutex
	data      []byte
	truncated bool
}

func (c *tailCapture) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.data = append(c.data, data...)
	if excess := len(c.data) - defaultMaxBytes; excess > 0 {
		c.data = c.data[excess:]
		c.truncated = true
	}
	return len(data), nil
}

func (c *tailCapture) String() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return strings.ToValidUTF8(string(c.data), "�"), c.truncated
}

// reportElapsed publishes the running time at a regular interval until the
// returned stop is called.
func reportElapsed(started time.Time, publish func(time.Duration)) func() {
	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(bashUpdateInterval)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				publish(now.Sub(started))
			}
		}
	}()

	return func() {
		close(stop)
		<-stopped
	}
}
