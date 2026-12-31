package session

import (
	"context"
	"errors"
	"slices"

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
	response chan error
}

// Authorize asks the user for access, unless it was allowed for the rest of the
// session. It is a sandbox.Authorizer.
func (s *Session) Authorize(ctx context.Context, access sandbox.AccessRequest) error {
	request := &PermissionRequest{AccessRequest: access, response: make(chan error, 1)}

	s.mu.Lock()
	switch {
	case s.allowed.Covers(access):
		s.mu.Unlock()
		return nil
	case s.interrupted:
		s.mu.Unlock()
		return errAccessDenied
	}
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
