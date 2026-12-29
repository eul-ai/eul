package background

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/clip"
)

const (
	maxDescriptionBytes = 500
	maxCompletionBytes  = 40 * 1024
	maxCompletionLines  = 1_000
)

var (
	errCanceled      = errors.New("canceled")
	errSessionClosed = errors.New("interrupted by session shutdown")
)

type Manager struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	mu      sync.Mutex
	active  []*job
	inbox   []Completion
	nextID  uint64
	closed  bool
	workers sync.WaitGroup
	changes chan struct{}
}

type job struct {
	Job
	id     string
	ctx    context.Context
	cancel context.CancelCauseFunc
	state  State
	usage  agent.Usage
}

func (job *job) status() JobStatus {
	return JobStatus{
		Kind:        job.Kind,
		ID:          job.id,
		Description: job.Description,
		Details:     job.Details,
		State:       job.state,
		Started:     job.Started,
		Usage:       job.usage,
		Output:      job.Output,
	}
}

func NewManager(checkpoint Checkpoint) *Manager {
	ctx, cancel := context.WithCancelCause(context.Background())
	return &Manager{
		ctx:     ctx,
		cancel:  cancel,
		changes: make(chan struct{}),
		inbox:   checkpoint.Completions,
		nextID:  checkpoint.NextID,
	}
}

// Changes returns a channel that is closed at the next state change. Call it
// before Snapshot so that no change is missed.
func (m *Manager) Changes() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changes
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cancel(errSessionClosed)
	m.mu.Unlock()

	m.workers.Wait()
}

// Start starts all jobs, which must be of the same kind, or none.
func (m *Manager) Start(jobs []Job) ([]JobStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("the session is closed")
	}
	kind := jobs[0].Kind
	if requested := m.activeLocked(kind) + len(jobs); requested > kind.limit() {
		return nil, fmt.Errorf("active %ss must not exceed %d (requested: %d)", kind, kind.limit(), requested)
	}

	now := time.Now()
	statuses := make([]JobStatus, len(jobs))
	for index, requested := range jobs {
		m.nextID++
		requested.Description = clip.SingleLine(requested.Description, maxDescriptionBytes)
		if requested.Started.IsZero() {
			requested.Started = now
		}
		ctx, cancel := context.WithCancelCause(m.ctx)
		job := &job{
			Job:    requested,
			id:     fmt.Sprintf("%s-%d", kind, m.nextID),
			ctx:    ctx,
			cancel: cancel,
			state:  StateRunning,
		}
		m.active = append(m.active, job)
		statuses[index] = job.status()
		m.workers.Go(func() { m.runJob(job) })
	}
	m.publishLocked()
	return statuses, nil
}

func (m *Manager) activeLocked(kind Kind) int {
	count := 0
	for _, job := range m.active {
		if job.Kind == kind {
			count++
		}
	}
	return count
}

func (m *Manager) runJob(job *job) {
	result, runErr := job.Run(job.ctx, func(usage agent.Usage) {
		m.mu.Lock()
		defer m.mu.Unlock()
		job.usage = usage
		m.publishLocked()
	})

	m.mu.Lock()
	defer m.mu.Unlock()
	if cause := context.Cause(job.ctx); cause != nil {
		runErr = cause
	}
	job.cancel(nil)

	index := slices.Index(m.active, job)
	m.active = slices.Delete(m.active, index, index+1)
	completion := Completion{
		ID:          job.id,
		Description: job.Description,
		Status:      completionState(runErr),
		Started:     job.Started,
		Finished:    time.Now(),
		Result:      strings.TrimSpace(result),
	}
	m.inbox = append(m.inbox, boundCompletion(completion, job.Kind == KindCommand))
	m.publishLocked()
}

func completionState(err error) State {
	switch {
	case errors.Is(err, errCanceled):
		return StateCanceled
	case errors.Is(err, errSessionClosed):
		return StateInterrupted
	case err != nil:
		return StateFailed
	default:
		return StateComplete
	}
}

// boundCompletion shortens the result, at its start when keepEnd is set, to at
// most maxCompletionLines lines and until the encoded completion fits in
// maxCompletionBytes.
func boundCompletion(completion Completion, keepEnd bool) Completion {
	shortened := func(maxBytes int) Completion {
		result := completion
		result.Result = truncateLines(completion.Result, maxBytes, maxCompletionLines, keepEnd)
		return result
	}
	oversized := sort.Search(len(completion.Result)+1, func(maxBytes int) bool {
		encoded, _ := json.Marshal(shortened(maxBytes))
		return len(encoded) > maxCompletionBytes
	})
	return shortened(oversized - 1)
}

func truncateLines(text string, maxBytes, maxLines int, keepEnd bool) string {
	lines := strings.SplitAfter(text, "\n")
	if len(text) <= maxBytes && len(lines) <= maxLines {
		return text
	}

	const marker = "[truncated]"
	maxBytes -= len(marker) + 1
	switch {
	case maxBytes <= 0:
		return ""
	case keepEnd:
		lines = lines[max(0, len(lines)-maxLines+1):]
		return marker + "\n" + strings.TrimSpace(clip.Suffix(strings.Join(lines, ""), maxBytes))
	default:
		lines = lines[:min(len(lines), maxLines-1)]
		return strings.TrimSpace(clip.Prefix(strings.Join(lines, ""), maxBytes)) + "\n" + marker
	}
}

func (m *Manager) Cancel(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errors.New("at least one ID is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errors.New("the session is closed")
	}
	jobs := make([]*job, len(ids))
	for index, id := range ids {
		position := slices.IndexFunc(m.active, func(job *job) bool { return job.id == id })
		if position < 0 {
			return nil, fmt.Errorf("%q is not active", id)
		}
		jobs[index] = m.active[position]
	}

	canceled := make([]string, 0, len(jobs))
	for _, job := range jobs {
		if job.state == StateCanceling {
			continue
		}
		job.state = StateCanceling
		job.cancel(errCanceled)
		canceled = append(canceled, job.id)
	}
	if len(canceled) > 0 {
		m.publishLocked()
	}
	return canceled, nil
}

// Wait returns when a completion is available or steered is closed.
func (m *Manager) Wait(ctx context.Context, steered <-chan struct{}) (WaitOutcome, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	for {
		m.mu.Lock()
		switch {
		case len(m.inbox) > 0:
			m.mu.Unlock()
			return WaitCompletion, nil
		case len(m.active) == 0:
			m.mu.Unlock()
			return 0, errors.New("no active work or pending results")
		default:
			changes := m.changes
			m.mu.Unlock()

			select {
			case <-ctx.Done():
				m.mu.Lock()
				completion := len(m.inbox) > 0
				m.mu.Unlock()
				switch {
				case completion:
					return WaitCompletion, nil
				case errors.Is(ctx.Err(), context.DeadlineExceeded):
					return WaitTimeout, nil
				default:
					return 0, ctx.Err()
				}
			case <-steered:
				return WaitSteering, nil
			case <-changes:
			}
		}
	}
}

func (m *Manager) Snapshot() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *Manager) AcknowledgeCompletions(ids []string) error {
	if len(ids) == 0 {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.inbox) < len(ids) {
		return errors.New("inbox acknowledgement exceeds pending completions")
	}
	for index, id := range ids {
		if m.inbox[index].ID != id {
			return errors.New("inbox acknowledgement does not match pending prefix")
		}
	}
	m.inbox = append([]Completion(nil), m.inbox[len(ids):]...)
	m.publishLocked()
	return nil
}

func (m *Manager) publishLocked() {
	close(m.changes)
	m.changes = make(chan struct{})
}

func (m *Manager) statusLocked() Status {
	active := make([]JobStatus, len(m.active))
	for index, job := range m.active {
		active[index] = job.status()
	}
	return Status{Active: active, PendingCompletions: slices.Clone(m.inbox)}
}
