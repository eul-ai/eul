package session

import (
	"context"
	"errors"
	"sync/atomic"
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

// openReviewedSession reviews requests with answer and counts them.
func openReviewedSession(t *testing.T, answer func(sandbox.AccessRequest) (bool, string)) (*Session, *atomic.Int32) {
	t.Helper()
	reviews := &atomic.Int32{}
	conversation := openConfiguredSession(t, Config{
		Handle:   createTestHandle(t),
		AutoMode: true,
		Review: func(_ context.Context, _ []Entry, access sandbox.AccessRequest) (bool, string) {
			reviews.Add(1)
			return answer(access)
		},
		SaveAutoMode: func(bool) error { return nil },
	}, testProvider{generate: func(context.Context, agent.Request) (agent.Response, error) {
		return agent.Response{Text: "done"}, nil
	}})
	t.Cleanup(func() { conversation.Close() })
	return conversation, reviews
}

func TestReviewAnswersInPlaceOfUser(t *testing.T) {
	conversation, reviews := openReviewedSession(t, func(access sandbox.AccessRequest) (bool, string) {
		return access.Subject == "git push", "check this"
	})
	if err := awaitAuthorization(t, authorizeAsync(context.Background(), conversation, networkAccess("git push"))); err != nil || len(conversation.Permissions()) != 0 {
		t.Fatalf("error = %v, pending = %d", err, len(conversation.Permissions()))
	}

	done := authorizeAsync(context.Background(), conversation, networkAccess("curl host"))
	if requests := awaitPermissions(t, conversation, 1); requests[0].Reason != "check this" {
		t.Fatalf("request = %+v", requests[0])
	}
	conversation.ResolvePermission(PermissionAllowSession)
	if err := awaitAuthorization(t, done); err != nil {
		t.Fatal(err)
	}
	if err := awaitAuthorization(t, authorizeAsync(context.Background(), conversation, networkAccess("ssh host"))); err != nil || reviews.Load() != 2 {
		t.Fatalf("covered request: error = %v, reviews = %d", err, reviews.Load())
	}
}

func TestDenialStopsReviewsUntilNextPrompt(t *testing.T) {
	allow := false
	conversation, reviews := openReviewedSession(t, func(sandbox.AccessRequest) (bool, string) { return allow, "" })
	first := authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	awaitPermissions(t, conversation, 1)
	conversation.ResolvePermission(PermissionDenyOnce)
	if err := awaitAuthorization(t, first); !errors.Is(err, errAccessDenied) {
		t.Fatalf("error = %v", err)
	}

	allow = true
	retry := authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	awaitPermissions(t, conversation, 1)
	conversation.ResolvePermission(PermissionDenyOnce)
	if err := awaitAuthorization(t, retry); !errors.Is(err, errAccessDenied) || reviews.Load() != 1 {
		t.Fatalf("retry = %v, reviews = %d", err, reviews.Load())
	}

	send(t, conversation, "push after all")
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if err := awaitAuthorization(t, authorizeAsync(context.Background(), conversation, networkAccess("git push"))); err != nil || reviews.Load() != 2 {
		t.Fatalf("after prompt = %v, reviews = %d", err, reviews.Load())
	}
}

func TestDenialDuringReviewAsksUser(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	conversation, _ := openReviewedSession(t, func(access sandbox.AccessRequest) (bool, string) {
		if access.Subject != "git push" {
			return false, ""
		}
		close(started)
		<-release
		return true, ""
	})
	other := authorizeAsync(context.Background(), conversation, networkAccess("curl host"))
	awaitPermissions(t, conversation, 1)
	push := authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	<-started
	conversation.ResolvePermission(PermissionDenyOnce)
	if err := awaitAuthorization(t, other); !errors.Is(err, errAccessDenied) {
		t.Fatalf("error = %v", err)
	}

	close(release)
	awaitPermissions(t, conversation, 1)
	conversation.ResolvePermission(PermissionDenyOnce)
	if err := awaitAuthorization(t, push); !errors.Is(err, errAccessDenied) {
		t.Fatalf("error = %v", err)
	}
}

func TestAutoModeOffAsksWithoutReview(t *testing.T) {
	conversation, reviews := openReviewedSession(t, func(sandbox.AccessRequest) (bool, string) { return true, "" })
	if err := conversation.SetAutoMode(false); err != nil || conversation.AutoMode() {
		t.Fatalf("auto mode = %t, error = %v", conversation.AutoMode(), err)
	}
	authorizeAsync(context.Background(), conversation, networkAccess("git push"))
	awaitPermissions(t, conversation, 1)
	if reviews.Load() != 0 {
		t.Fatalf("reviews = %d", reviews.Load())
	}
	conversation.ResolvePermission(PermissionDenyOnce)
}

func TestCancellationDuringReviewDoesNotAsk(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	conversation, _ := openReviewedSession(t, func(sandbox.AccessRequest) (bool, string) {
		cancel()
		return true, ""
	})
	if err := awaitAuthorization(t, authorizeAsync(ctx, conversation, networkAccess("git push"))); !errors.Is(err, context.Canceled) || len(conversation.Permissions()) != 0 {
		t.Fatalf("error = %v, pending = %d", err, len(conversation.Permissions()))
	}
}
