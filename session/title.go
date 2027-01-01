package session

import "context"

// Title names a session after its first prompt.
type Title func(ctx context.Context, prompt string) (string, error)

// startTitleLocked asks for a title in the background. The session keeps the
// description taken from its transcript until the title arrives.
func (s *Session) startTitleLocked(prompt string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelTitle = cancel
	s.workers.Go(func() {
		defer cancel()
		title, err := s.title(ctx, prompt)
		if err != nil || title == "" {
			return
		}

		s.saveMu.Lock()
		s.handle.record.Description = title
		s.saveMu.Unlock()
		s.saveIdle()
		s.publish(Update{Kind: UpdateTitle, Title: title})
	})
}
