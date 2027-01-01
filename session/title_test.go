package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/eul-ai/eul/agent"
)

func answeringProvider() testProvider {
	return testProvider{generate: func(context.Context, agent.Request) (agent.Response, error) {
		return agent.Response{Text: "done"}, nil
	}}
}

func storedDescription(t *testing.T, handle *Handle) string {
	t.Helper()
	record, err := readRecord(handle.path)
	if err != nil {
		t.Fatal(err)
	}
	return record.Description
}

func TestTitleReplacesDescriptionOfFirstPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var prompts []string
		release := make(chan struct{})
		handle := createTestHandle(t)
		conversation := openConfiguredSession(t, Config{Handle: handle, Title: func(_ context.Context, prompt string) (string, error) {
			prompts = append(prompts, prompt)
			<-release
			return "title", nil
		}}, answeringProvider())
		defer conversation.Close()

		send(t, conversation, "first\nprompt")
		if err := waitSettled(t, conversation); err != nil {
			t.Fatal(err)
		}
		if description := storedDescription(t, handle); description != "first" {
			t.Fatalf("description before title = %q", description)
		}

		close(release)
		synctest.Wait()
		if description := storedDescription(t, handle); description != "title" {
			t.Fatalf("description after title = %q", description)
		}

		send(t, conversation, "second")
		if err := waitSettled(t, conversation); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if description := storedDescription(t, handle); description != "title" || !slices.Equal(prompts, []string{"first\nprompt"}) {
			t.Fatalf("description = %q, titled prompts = %q", description, prompts)
		}
	})
}

func TestFailedTitleKeepsDescription(t *testing.T) {
	handle := createTestHandle(t)
	conversation := openConfiguredSession(t, Config{Handle: handle, Title: func(context.Context, string) (string, error) {
		return "", errors.New("unavailable")
	}}, answeringProvider())
	send(t, conversation, "prompt")
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if err := conversation.Close(); err != nil {
		t.Fatal(err)
	}
	if description := storedDescription(t, handle); description != "prompt" {
		t.Fatalf("description = %q", description)
	}
}

func TestCloseCancelsTitle(t *testing.T) {
	handle := createTestHandle(t)
	conversation := openConfiguredSession(t, Config{Handle: handle, Title: func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}}, answeringProvider())
	send(t, conversation, "prompt")
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if err := conversation.Close(); err != nil {
		t.Fatal(err)
	}
}
