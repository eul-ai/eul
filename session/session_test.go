package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/skill"
)

type testProvider struct {
	generate func(context.Context, agent.Request) (agent.Response, error)
	compact  func(context.Context, agent.Request) (agent.CompactResponse, error)
}

func (provider testProvider) Generate(ctx context.Context, request agent.Request, _ agent.StreamObserver) (agent.Response, error) {
	return provider.generate(ctx, request)
}

func (provider testProvider) Compact(ctx context.Context, request agent.Request) (agent.CompactResponse, error) {
	return provider.compact(ctx, request)
}

func createTestHandle(t *testing.T) *Handle {
	t.Helper()
	handle, err := NewStore(t.TempDir()).Create(Settings{WorkingDirectory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func openTestSession(t *testing.T, handle *Handle, provider agent.Provider, warnings ...string) *Session {
	t.Helper()
	return openConfiguredSession(t, Config{Handle: handle, Warnings: warnings}, provider)
}

func openConfiguredSession(t *testing.T, config Config, provider agent.Provider) *Session {
	t.Helper()
	config.History = NewHistory(t.TempDir())
	config.AgentSettings = agent.NewSettings(agent.ThinkingMedium, false)
	if config.Title == nil {
		config.Title = func(context.Context, string) (string, error) { return "", nil }
	}
	conversation, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	record := config.Handle.Record()
	conversation.Start(agent.New(provider, nil, agent.Options{Checkpoint: record.Agent, Prompts: conversation}), background.NewManager(record.Background))
	return conversation
}

func send(t *testing.T, s *Session, text string) {
	t.Helper()
	running := s.Running()
	if started, err := s.Send(agent.TextContent(text)); err != nil || started == running {
		t.Fatalf("started = %v, was running = %v, error = %v", started, running, err)
	}
}

func waitSettled(t *testing.T, s *Session) error {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case update := <-s.Updates():
			if update.Kind == UpdateSettled {
				return update.Err
			}
		case <-timeout:
			t.Fatal("turn did not settle")
		}
	}
}

func userTexts(s *Session) []string {
	entries, _ := s.Sync(nil)
	var texts []string
	for _, entry := range entries {
		if entry.Kind == EntryUser {
			texts = append(texts, entry.Text)
		}
	}
	return texts
}

func countNotices(entries []Entry) int {
	count := 0
	for _, entry := range entries {
		if entry.Kind == EntryNotice {
			count++
		}
	}
	return count
}

func TestResumingDoesNotAccumulateNotices(t *testing.T) {
	store := NewStore(t.TempDir())
	cwd := t.TempDir()
	handle, err := store.Create(Settings{WorkingDirectory: cwd})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.save(state{Transcript: []Entry{{Kind: EntryUser, Text: "prompt"}}}, true, agent.ThinkingMedium, false); err != nil {
		t.Fatal(err)
	}
	id := handle.Record().ID
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}

	for _, wantNotices := range []int{2, 1, 1} {
		handle, err := store.Open(cwd, id)
		if err != nil {
			t.Fatal(err)
		}
		conversation := openTestSession(t, handle, nil, "config warning")
		entries, _ := conversation.Sync(nil)
		if len(entries) != 1+wantNotices || entries[0].Kind != EntryUser || countNotices(entries) != wantNotices {
			t.Fatalf("entries = %+v, want %d notices", entries, wantNotices)
		}
		if err := conversation.Close(); err != nil {
			t.Fatal(err)
		}
	}

	handle, err = store.Open(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if transcript := handle.Record().Transcript; len(transcript) != 1 || countNotices(transcript) != 0 {
		t.Fatalf("persisted transcript = %+v", transcript)
	}
}

func TestSessionSavesTurnCheckpointsWithLastDraft(t *testing.T) {
	handle := createTestHandle(t)
	conversation := openTestSession(t, handle, nil)
	defer conversation.Close()

	conversation.transcript.AppendUser(agent.TextContent("prompt"))
	conversation.SetDraft(Draft{Input: "draft"})
	conversation.queue = []agent.Content{
		agent.TextContent("queued"),
		{{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("png")}}},
	}
	conversation.sink(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	if err := conversation.SaveCheckpoint(agent.Checkpoint{State: []byte("state")}); err != nil {
		t.Fatal(err)
	}

	record := handle.Record()
	if !record.Active || string(record.Agent.State) != "state" || record.Draft.Input != "draft" || !slices.Equal(record.Draft.QueuedInputs, []string{"queued"}) {
		t.Fatalf("record = %+v", record)
	}
	if len(record.Transcript) != 2 || record.Transcript[1].Text != "answer" || record.Description != "prompt" {
		t.Fatalf("transcript = %+v, description = %q", record.Transcript, record.Description)
	}
}

func TestSendStartsTurnAfterSavingActiveSession(t *testing.T) {
	handle := createTestHandle(t)
	started := make(chan struct{})
	release := make(chan struct{})
	conversation := openTestSession(t, handle, testProvider{generate: func(context.Context, agent.Request) (agent.Response, error) {
		close(started)
		<-release
		return agent.Response{Text: "done"}, nil
	}})
	defer conversation.Close()

	handle.closed = true
	if started, err := conversation.Send(agent.TextContent("prompt")); err == nil || started || conversation.Running() || len(userTexts(conversation)) != 0 {
		t.Fatalf("error = %v, running = %v, prompts = %q", err, conversation.Running(), userTexts(conversation))
	}
	handle.closed = false

	send(t, conversation, "prompt")
	<-started
	if !handle.Record().Active || !conversation.Running() || !slices.Equal(userTexts(conversation), []string{"prompt"}) {
		t.Fatalf("active = %v, running = %v, prompts = %q", handle.Record().Active, conversation.Running(), userTexts(conversation))
	}
	close(release)
	if err := waitSettled(t, conversation); err != nil || handle.Record().Active || conversation.Running() {
		t.Fatalf("error = %v, active = %v, running = %v", err, handle.Record().Active, conversation.Running())
	}
}

func TestPromptsQueuedDuringCompactionReachModelInOrder(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var prompts []string
	conversation := openTestSession(t, createTestHandle(t), testProvider{
		generate: func(_ context.Context, request agent.Request) (agent.Response, error) {
			prompts = append(prompts, request.Inputs[len(request.Inputs)-1].PlainText())
			return agent.Response{Text: "done", State: []byte("state")}, nil
		},
		compact: func(context.Context, agent.Request) (agent.CompactResponse, error) {
			close(started)
			<-release
			return agent.CompactResponse{State: []byte("compacted")}, nil
		},
	})
	defer conversation.Close()

	send(t, conversation, "first")
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if err := conversation.Compact(); err != nil {
		t.Fatal(err)
	}
	<-started
	for _, prompt := range []string{"second", "third"} {
		send(t, conversation, prompt)
	}
	close(release)
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prompts, []string{"first", "second", "third"}) || !slices.Equal(userTexts(conversation), prompts) || len(conversation.Queued()) != 0 {
		t.Fatalf("prompts = %q, transcript = %q, queued = %d", prompts, userTexts(conversation), len(conversation.Queued()))
	}
}

func TestFailedTurnKeepsQueuedPrompts(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	failure := errors.New("failed")
	conversation := openTestSession(t, createTestHandle(t), testProvider{generate: func(context.Context, agent.Request) (agent.Response, error) {
		close(started)
		<-release
		return agent.Response{}, failure
	}})
	defer conversation.Close()

	send(t, conversation, "first")
	<-started
	send(t, conversation, "retry this")
	close(release)
	if err := waitSettled(t, conversation); !errors.Is(err, failure) {
		t.Fatalf("error = %v", err)
	}
	if queued := conversation.TakeQueued(); len(queued) != 1 || queued[0].Text() != "retry this" || conversation.Running() {
		t.Fatalf("queued = %+v, running = %v", queued, conversation.Running())
	}
}

func TestQueuedPromptReachesModelOrEditorOnce(t *testing.T) {
	takes := map[string]func(*Session) []agent.Content{
		"interrupt": (*Session).Interrupt,
		"restore":   (*Session).TakeQueued,
	}
	for name, take := range takes {
		for spin := range 50 {
			started := make(chan struct{})
			release := make(chan struct{})
			var requests int
			conversation := openTestSession(t, createTestHandle(t), testProvider{generate: func(ctx context.Context, _ agent.Request) (agent.Response, error) {
				if requests++; requests == 1 {
					close(started)
					<-release
				}
				return agent.Response{}, ctx.Err()
			}})

			send(t, conversation, "first")
			<-started
			send(t, conversation, "queued")
			close(release)
			// A varying delay lands the take before, while and after the
			// engine delivers the queued prompt.
			for range spin {
				runtime.Gosched()
			}
			returned := take(conversation)
			_ = waitSettled(t, conversation)
			returned = append(returned, conversation.TakeQueued()...)

			delivered := slices.Contains(userTexts(conversation), "queued")
			if len(returned) > 1 || delivered == (len(returned) == 1) {
				t.Fatalf("%s: delivered = %v, returned = %d", name, delivered, len(returned))
			}
			if err := conversation.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPromptSentWhileCancelingIsNotDelivered(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	conversation := openTestSession(t, createTestHandle(t), testProvider{generate: func(context.Context, agent.Request) (agent.Response, error) {
		close(started)
		<-release
		return agent.Response{Text: "finished anyway"}, nil
	}})
	defer conversation.Close()

	send(t, conversation, "first")
	<-started
	conversation.Interrupt()
	send(t, conversation, "late")
	close(release)
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if queued := conversation.TakeQueued(); len(queued) != 1 || queued[0].Text() != "late" || !slices.Equal(userTexts(conversation), []string{"first"}) {
		t.Fatalf("queued = %+v, transcript = %q", queued, userTexts(conversation))
	}
}

func TestPromptQueuedAfterOthersWereTakenIsAnnounced(t *testing.T) {
	conversation := openTestSession(t, createTestHandle(t), testProvider{})
	defer conversation.Close()
	isQueued := func(queued <-chan struct{}) bool {
		select {
		case <-queued:
			return true
		default:
			return false
		}
	}

	conversation.running = true
	defer func() { conversation.running = false }()
	waiting := conversation.PromptQueued()
	conversation.TakeQueued()
	if isQueued(waiting) {
		t.Fatal("announced a prompt before one was queued")
	}
	send(t, conversation, "first")
	if !isQueued(waiting) || !isQueued(conversation.PromptQueued()) {
		t.Fatal("queued prompt was not announced")
	}

	conversation.TakeQueued()
	waiting = conversation.PromptQueued()
	if isQueued(waiting) {
		t.Fatal("announced a prompt that was taken back")
	}
	send(t, conversation, "second")
	if !isQueued(waiting) {
		t.Fatal("prompt queued after the take was not announced")
	}
}

func TestQueuedSkillPromptIsExpandedForModelOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("---\nname: review\ndescription: Review code\n---\nInstructions\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var prompts []string
	conversation := openTestSession(t, createTestHandle(t), testProvider{generate: func(_ context.Context, request agent.Request) (agent.Response, error) {
		if prompts = append(prompts, request.Inputs[len(request.Inputs)-1].PlainText()); len(prompts) == 1 {
			close(started)
			<-release
		}
		return agent.Response{Text: "done", State: []byte("state")}, nil
	}})
	defer conversation.Close()
	conversation.info.Skills, _ = skill.Load(filepath.Dir(filepath.Dir(path)))

	send(t, conversation, "first")
	<-started
	send(t, conversation, "/skill:review")
	close(release)
	if err := waitSettled(t, conversation); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 2 || !strings.Contains(prompts[1], "Instructions") || !slices.Equal(userTexts(conversation), []string{"first", "/skill:review"}) {
		t.Fatalf("prompts = %q, transcript = %q", prompts, userTexts(conversation))
	}
}

func TestExpandSkillWithoutMovingImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("---\nname: review\ndescription: Review code\n---\nInstructions\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skills, _ := skill.Load(filepath.Dir(filepath.Dir(path)))

	content, err := expandSkill(agent.Content{
		{Kind: agent.ContentPartText, Text: "  "},
		{Kind: agent.ContentPartText, Text: "/skill:review check tests"},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("png")}},
		{Kind: agent.ContentPartText, Text: " after"},
	}, skills)
	if err != nil {
		t.Fatal(err)
	}
	if len(content) != 4 || content[0].Text != "  " || !strings.Contains(content[1].Text, "Instructions") || !strings.HasSuffix(content[1].Text, "</skill>\n\ncheck tests") || content[2].Kind != agent.ContentPartImage || content[3].Text != " after" {
		t.Fatalf("content = %+v", content)
	}
}
