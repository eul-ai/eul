package session

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/skill"
)

type operation func(context.Context, agent.EventSink) error

// Send starts a turn with content, or queues it when a turn is running. It
// reports whether it started one.
func (s *Session) Send(content agent.Content) (bool, error) {
	if s.enqueue(content) {
		return false, nil
	}
	if err := s.saveActive(); err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.addPromptLocked(content)
	s.startLocked(s.prompt(content))
	return true, nil
}

func (s *Session) Compact() error {
	if err := s.saveActive(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.startLocked(s.engine.Compact)
	return nil
}

// Interrupt cancels the running turn, denies the pending permission
// requests and returns the queued prompts.
func (s *Session) Interrupt() []agent.Content {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		s.interrupted = true
		s.cancel()
	}
	s.denyPermissionsLocked()
	return s.takeQueuedLocked()
}

// TakeQueued removes and returns the prompts the model has not received.
func (s *Session) TakeQueued() []agent.Content {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takeQueuedLocked()
}

func (s *Session) Queued() []agent.Content {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queue)
}

func (s *Session) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// NextPrompt gives the engine the first queued prompt and moves it to the
// transcript. A prompt whose skill cannot be read stays queued for a turn of its
// own, which fails with the reason.
func (s *Session) NextPrompt() (agent.Content, bool) {
	s.mu.Lock()
	if s.interrupted || len(s.queue) == 0 {
		s.mu.Unlock()
		return nil, false
	}
	prompt, err := expandSkill(s.queue[0], s.info.Skills)
	if err != nil {
		s.mu.Unlock()
		return nil, false
	}
	s.deliverLocked()
	s.mu.Unlock()

	s.publish(Update{Kind: UpdateDelivered})
	return prompt, true
}

// PromptQueued returns a channel that is closed once a prompt is queued.
func (s *Session) PromptQueued() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) > 0 {
		queued := make(chan struct{})
		close(queued)
		return queued
	}
	if s.queued == nil {
		s.queued = make(chan struct{})
	}
	return s.queued
}

func (s *Session) enqueue(content agent.Content) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return false
	}

	s.queue = append(s.queue, content)
	if s.queued != nil {
		close(s.queued)
		s.queued = nil
	}
	return true
}

func (s *Session) takeQueuedLocked() []agent.Content {
	taken := s.queue
	s.queue = nil
	return taken
}

// deliverLocked moves the first queued prompt to the transcript.
func (s *Session) deliverLocked() agent.Content {
	prompt := s.queue[0]
	s.queue = slices.Delete(s.queue, 0, 1)
	s.addPromptLocked(prompt)
	return prompt
}

func (s *Session) addPromptLocked(content agent.Content) {
	prompt := content.Text()
	if strings.TrimSpace(prompt) != "" && description(s.transcript.entries) == "" {
		s.startTitleLocked(prompt)
	}
	s.transcript.AppendUser(content)
	s.justDenied = false
}

func (s *Session) startLocked(run operation) {
	ctx, cancel := context.WithCancel(context.Background())
	s.running, s.interrupted, s.cancel = true, false, cancel
	s.workers.Go(func() { s.run(ctx, run) })
}

func (s *Session) run(ctx context.Context, run operation) {
	for {
		var ok bool
		if ctx, run, ok = s.settle(run(ctx, s.sink)); !ok {
			return
		}
	}
}

// settle finishes a turn. When it succeeded and prompts are queued, settle
// returns the next turn, which runs the first of them.
func (s *Session) settle(err error) (context.Context, operation, bool) {
	agentCheckpoint, checkpointErr := s.engine.Checkpoint()

	s.mu.Lock()
	s.cancel()
	s.transcript.FinishTurn(s.interrupted, err)
	if !s.interrupted && err == nil && len(s.queue) > 0 {
		next := s.deliverLocked()
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		s.mu.Unlock()

		s.publish(Update{Kind: UpdateDelivered})
		return ctx, func(ctx context.Context, sink agent.EventSink) error {
			if err := s.saveActive(); err != nil {
				return err
			}
			return s.prompt(next)(ctx, sink)
		}, true
	}
	if s.interrupted {
		err = nil
	}
	s.running, s.interrupted = false, false
	s.mu.Unlock()

	if checkpointErr == nil {
		checkpointErr = s.save(agentCheckpoint, false)
	}
	s.publish(Update{Kind: UpdateSettled, Err: errors.Join(err, checkpointErr)})
	return nil, nil, false
}

func (s *Session) prompt(content agent.Content) operation {
	return func(ctx context.Context, sink agent.EventSink) error {
		content, err := expandSkill(content, s.info.Skills)
		if err != nil {
			return err
		}
		_, err = s.engine.Run(ctx, content, sink)
		return err
	}
}

func (s *Session) sink(event agent.Event) {
	s.mu.Lock()
	s.transcript.Apply(event)
	s.mu.Unlock()
	s.publish(Update{Kind: UpdateEvent, Event: event})
}

func queuedInputs(queue []agent.Content) []string {
	var inputs []string
	for _, content := range queue {
		if text := content.Text(); strings.TrimSpace(text) != "" {
			inputs = append(inputs, text)
		}
	}
	return inputs
}

func expandSkill(content agent.Content, skills []skill.Skill) (agent.Content, error) {
	for index, part := range content {
		switch {
		case part.Kind == agent.ContentPartImage:
			return content, nil
		case strings.TrimSpace(part.Text) == "":
			continue
		}

		expanded, err := skill.Expand(part.Text, skills)
		if err != nil {
			return nil, err
		}
		content = slices.Clone(content)
		content[index].Text = expanded
		return content, nil
	}
	return content, nil
}
