package background

import (
	"slices"
	"time"
)

type Checkpoint struct {
	NextID      uint64       `json:"next_id"`
	Completions []Completion `json:"completions,omitempty"`
}

// Checkpoint records active jobs as interrupted completions, because a
// restored session cannot resume them.
func (m *Manager) Checkpoint() Checkpoint {
	m.mu.Lock()
	defer m.mu.Unlock()

	completions := slices.Clone(m.inbox)
	for _, job := range m.active {
		completions = append(completions, Completion{
			ID:          job.id,
			Description: job.Description,
			Status:      StateInterrupted,
			Started:     job.Started,
			Finished:    time.Now(),
			Result:      "Interrupted when the previous session ended.",
		})
	}
	return Checkpoint{NextID: m.nextID, Completions: completions}
}
