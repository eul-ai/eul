package session

import (
	"context"
	"errors"
	"slices"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

type PermissionDecision uint8

const (
	PermissionDenyOnce PermissionDecision = iota
	PermissionAllowOnce
	PermissionAllowSession
)

var errAccessDenied = errors.New("the user denied this access")

// PermissionRequest asks the user for access that the sandbox does not allow.
type PermissionRequest struct {
	sandbox.AccessRequest
	// Reason is why the review did not allow the access, if there was one.
	Reason   string
	response chan error
}

// Review reports whether access can go ahead without asking the user, and why.
type Review func(ctx context.Context, entries []Entry, access sandbox.AccessRequest) (allowed bool, reason string)

// Authorize asks the user for access, unless it was allowed for the rest of the
// session or the review allows it. It is a sandbox.Authorizer.
func (s *Session) Authorize(ctx context.Context, access sandbox.AccessRequest) error {
	s.mu.Lock()
	if decided, err := s.decidedLocked(access); decided {
		s.mu.Unlock()
		return err
	}
	review := s.autoMode && !s.denied
	entries := slices.Clone(s.transcript.entries)
	s.mu.Unlock()

	allowed, reason := false, ""
	if review {
		allowed, reason = s.review(ctx, entries, access)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	if decided, err := s.decidedLocked(access); decided {
		s.mu.Unlock()
		return err
	}
	if allowed && !s.denied {
		s.transcript.autoApprove(agent.CallID(ctx))
		s.mu.Unlock()
		return nil
	}
	request := &PermissionRequest{AccessRequest: access, Reason: reason, response: make(chan error, 1)}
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

func (s *Session) decidedLocked(access sandbox.AccessRequest) (bool, error) {
	switch {
	case s.allowed.Covers(access):
		return true, nil
	case s.interrupted:
		return true, errAccessDenied
	default:
		return false, nil
	}
}

// Permissions returns the pending requests, the first of which awaits an
// answer.
func (s *Session) Permissions() []*PermissionRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.permissions)
}

// ResolvePermission answers the first pending request. Allowing its access for
// the rest of the session also answers the others that need nothing more.
func (s *Session) ResolvePermission(decision PermissionDecision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.permissions) == 0 {
		return
	}

	request := s.permissions[0]
	s.permissions = slices.Delete(s.permissions, 0, 1)
	switch decision {
	case PermissionDenyOnce:
		s.denied = true
		request.response <- errAccessDenied
	case PermissionAllowOnce:
		request.response <- nil
	case PermissionAllowSession:
		request.response <- nil
		s.allowLocked(request.AccessRequest)
	}
}

func (s *Session) allowLocked(access sandbox.AccessRequest) {
	s.allowed.Network = s.allowed.Network || access.Network
	s.allowed.Write = append(s.allowed.Write, access.Write...)

	s.permissions = slices.DeleteFunc(s.permissions, func(request *PermissionRequest) bool {
		covered := s.allowed.Covers(request.AccessRequest)
		if covered {
			request.response <- nil
		}
		return covered
	})
}

func (s *Session) denyPermissionsLocked() {
	for _, request := range s.permissions {
		request.response <- errAccessDenied
	}
	s.permissions = nil
}
