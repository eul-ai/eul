package session

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

var errAccessDenied = errors.New("the user denied this access")

// PermissionRequest asks the user for access that the sandbox does not allow.
type PermissionRequest struct {
	sandbox.AccessRequest
	ReviewReason string
	response     chan error
}

type Review func(ctx context.Context, entries []Entry, access sandbox.AccessRequest) (allowed bool, reason string)

// Authorize asks the user for access, unless the review allows it. It is a
// sandbox.Authorizer.
func (s *Session) Authorize(ctx context.Context, access sandbox.AccessRequest) error {
	s.mu.Lock()
	if s.interrupted {
		s.mu.Unlock()
		return errAccessDenied
	}
	review := s.autoMode && !s.justDenied
	entries := slices.Clone(s.transcript.entries)
	s.mu.Unlock()

	var elapsed time.Duration
	allowed, reason := false, ""
	if review {
		started := time.Now()
		allowed, reason = s.review(ctx, entries, access)
		elapsed = time.Since(started)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	if s.interrupted {
		s.mu.Unlock()
		return errAccessDenied
	}
	approved := allowed && s.autoMode && !s.justDenied
	if review {
		s.transcript.recordReview(agent.CallID(ctx), elapsed, approved)
	}
	if approved {
		s.mu.Unlock()
		return nil
	}
	request := &PermissionRequest{AccessRequest: access, ReviewReason: reason, response: make(chan error, 1)}
	s.permissions = append(s.permissions, request)
	s.mu.Unlock()
	s.publish(Update{Kind: UpdatePermissions})

	select {
	case err := <-request.response:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Permissions returns the pending requests, the first of which awaits an
// answer.
func (s *Session) Permissions() []*PermissionRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.permissions)
}

// ResolvePermission answers the first pending request.
func (s *Session) ResolvePermission(allow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.permissions) == 0 {
		return
	}

	request := s.permissions[0]
	s.permissions = slices.Delete(s.permissions, 0, 1)
	if allow {
		request.response <- nil
		return
	}
	s.justDenied = true
	request.response <- errAccessDenied
}

func (s *Session) denyPermissionsLocked() {
	for _, request := range s.permissions {
		request.response <- errAccessDenied
	}
	s.permissions = nil
}
