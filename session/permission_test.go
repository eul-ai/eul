package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

func authorizeAsync(ctx context.Context, s *Session, access sandbox.AccessRequest) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Authorize(ctx, access) }()
	return done
}

func networkAccess(command string) sandbox.AccessRequest {
	return sandbox.AccessRequest{Subject: command, Network: true}
}

func awaitPermissions(t *testing.T, s *Session, count int) []*PermissionRequest {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		if requests := s.Permissions(); len(requests) == count {
			return requests
		}
		select {
		case <-s.Updates():
		case <-timeout:
			t.Fatalf("permissions = %d, want %d", len(s.Permissions()), count)
		}
	}
}

func awaitAuthorization(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("authorization did not finish")
		return nil
	}
}

func TestAuthorizeAnswersRequestsInOrder(t *testing.T) {
	conversation := openTestSession(t, createTestHandle(t), nil)
	defer conversation.Close()

	first := authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	awaitPermissions(t, conversation, 1)
	second := authorizeAsync(context.Background(), conversation, networkAccess("ssh host"))
	requests := awaitPermissions(t, conversation, 2)
	if requests[0].Subject != "git push" || requests[1].Subject != "ssh host" {
		t.Fatalf("requests = %+v, %+v", requests[0], requests[1])
	}

	conversation.ResolvePermission(PermissionAllowOnce)
	if err := awaitAuthorization(t, first); err != nil {
		t.Fatalf("first = %v", err)
	}
	if requests := conversation.Permissions(); len(requests) != 1 || requests[0].Subject != "ssh host" {
		t.Fatalf("pending = %+v", requests)
	}
	conversation.ResolvePermission(PermissionDenyOnce)
	if err := awaitAuthorization(t, second); !errors.Is(err, errAccessDenied) {
		t.Fatalf("second = %v", err)
	}
}

func TestAllowingSessionAnswersOnlyCoveredRequests(t *testing.T) {
	conversation := openTestSession(t, createTestHandle(t), nil)
	defer conversation.Close()

	first := authorizeAsync(context.Background(), conversation, sandbox.AccessRequest{Subject: "first", Write: []string{"/cache"}})
	awaitPermissions(t, conversation, 1)
	covered := authorizeAsync(context.Background(), conversation, sandbox.AccessRequest{Subject: "covered", Write: []string{"/cache/go"}})
	awaitPermissions(t, conversation, 2)
	others := []sandbox.AccessRequest{
		{Subject: "network", Network: true},
		{Subject: "both", Network: true, Write: []string{"/cache"}},
		{Subject: "folder", Write: []string{"/other"}},
		{Subject: "unsandboxed", Unsandboxed: true},
	}
	for index, access := range others {
		authorizeAsync(context.Background(), conversation, access)
		awaitPermissions(t, conversation, index+3)
	}

	conversation.ResolvePermission(PermissionAllowSession)
	for _, done := range []<-chan error{first, covered} {
		if err := awaitAuthorization(t, done); err != nil {
			t.Fatal(err)
		}
	}
	pending := conversation.Permissions()
	if len(pending) != len(others) {
		t.Fatalf("pending = %d, want %d", len(pending), len(others))
	}
	for index, request := range pending {
		if request.Subject != others[index].Subject {
			t.Fatalf("pending %d = %+v", index, request)
		}
	}

	conversation.ResolvePermission(PermissionAllowSession)
	if pending := conversation.Permissions(); len(pending) != 2 || pending[0].Subject != "folder" || pending[1].Subject != "unsandboxed" {
		t.Fatalf("pending = %+v", pending)
	}
	later := sandbox.AccessRequest{Network: true, Write: []string{"/cache"}}
	if err := awaitAuthorization(t, authorizeAsync(context.Background(), conversation, later)); err != nil {
		t.Fatal(err)
	}
}

func TestInterruptDeniesAccess(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	conversation := openTestSession(t, createTestHandle(t), testProvider{generate: func(ctx context.Context, _ agent.Request) (agent.Response, error) {
		close(started)
		<-release
		return agent.Response{}, ctx.Err()
	}})
	defer conversation.Close()
	defer close(release)

	pending := authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	awaitPermissions(t, conversation, 1)
	if _, err := conversation.Send(agent.TextContent("prompt")); err != nil {
		t.Fatal(err)
	}
	<-started
	conversation.Interrupt()
	if err := awaitAuthorization(t, pending); !errors.Is(err, errAccessDenied) {
		t.Fatalf("pending = %v", err)
	}
	if err := awaitAuthorization(t, authorizeAsync(context.Background(), conversation, networkAccess("ssh host"))); !errors.Is(err, errAccessDenied) || len(conversation.Permissions()) != 0 {
		t.Fatalf("while canceling = %v, pending = %d", err, len(conversation.Permissions()))
	}
}

func TestAuthorizeHonorsCancellation(t *testing.T) {
	conversation := openTestSession(t, createTestHandle(t), nil)
	defer conversation.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := authorizeAsync(ctx, conversation, networkAccess("ssh host"))
	awaitPermissions(t, conversation, 1)
	cancel()
	if err := awaitAuthorization(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}
