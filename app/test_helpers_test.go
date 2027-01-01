package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/keychain"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal"
)

func TestMain(m *testing.M) {
	sandbox.RunHelper()
	os.Exit(m.Run())
}

type providerFunction func(context.Context, agent.Request, agent.TextSink) (agent.Response, error)

func (function providerFunction) Generate(ctx context.Context, request agent.Request, observer agent.StreamObserver) (agent.Response, error) {
	return function(ctx, request, observer.Text)
}

func (providerFunction) Compact(context.Context, agent.Request) (agent.CompactResponse, error) {
	return agent.CompactResponse{}, errors.New("compaction is unavailable")
}

func emptyProvider() providerFunction {
	return func(context.Context, agent.Request, agent.TextSink) (agent.Response, error) {
		return agent.Response{}, nil
	}
}

func testCatalog(models ...string) map[string]backend.ModelMetadata {
	levels := backend.ThinkingEfforts([]string{"none", "minimal", "low", "medium", "high", "xhigh", "max"})
	catalog := make(map[string]backend.ModelMetadata, len(models))
	for _, model := range models {
		catalog[model] = backend.ModelMetadata{ThinkingLevels: levels, FastMode: true}
	}
	return catalog
}

// untitledProvider keeps title requests away from the provider under test.
type untitledProvider struct {
	agent.Provider
}

func (provider untitledProvider) Generate(ctx context.Context, request agent.Request, observer agent.StreamObserver) (agent.Response, error) {
	if len(request.Tools) == 1 && request.Tools[0].Name == "set_title" {
		return agent.Response{}, nil
	}
	return provider.Provider.Generate(ctx, request, observer)
}

func testBackendRuntime(provider agent.Provider) *backend.Runtime {
	return &backend.Runtime{
		Provider: untitledProvider{provider},
		Catalog:  testCatalog("model", "main-model", "other-model"),
	}
}

func testBackend(id string, runtime *backend.Runtime) backend.Backend {
	return backend.Backend{
		ID:   id,
		Name: "Test Provider",
		Open: func(context.Context, string, string) (*backend.Runtime, error) {
			return runtime, nil
		},
	}
}

// testLauncher runs in cwd with an empty user home.
func testLauncher(t *testing.T, cwd string, runtime *backend.Runtime) *launcher {
	t.Helper()
	t.Chdir(cwd)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
	return newLauncher(Dependencies{
		Home:     t.TempDir(),
		Backends: backend.Registry{testBackend("test", runtime)},
		Keychain: make(testKeychain),
		OpenURL:  func(string) error { return nil },
	}, false)
}

type testKeychain map[string]string

func (saved testKeychain) Get(_ context.Context, account string) (string, error) {
	secret, ok := saved[account]
	if !ok {
		return "", keychain.ErrNotFound
	}
	return secret, nil
}

func (saved testKeychain) Set(_ context.Context, account, secret string) error {
	saved[account] = secret
	return nil
}

// testSession stands in for the terminal: it runs prompts on an opened
// session and follows its updates.
type testSession struct {
	*session.Session
	jobs background.Status
}

func startTestSession(t *testing.T, launcher *launcher, settings session.Settings) *testSession {
	t.Helper()
	opened, err := launcher.start(context.Background(), settings, "")
	if err != nil {
		t.Fatal(err)
	}
	return &testSession{Session: opened}
}

func (s *testSession) next() (session.Update, error) {
	select {
	case update := <-s.Updates():
		if update.Kind == session.UpdateBackground {
			s.jobs = update.Background
		}
		return update, nil
	case <-time.After(5 * time.Second):
		return session.Update{}, errors.New("session sent no update")
	}
}

// run sends prompt and waits for its turn to settle.
func (s *testSession) run(prompt string) error {
	if _, err := s.Send(agent.Content{{Kind: agent.ContentPartText, Text: prompt}}); err != nil {
		return err
	}
	for {
		update, err := s.next()
		switch {
		case err != nil:
			return err
		case update.Kind == session.UpdateSettled:
			return update.Err
		}
	}
}

func (s *testSession) waitJobs(t *testing.T, done func(background.Status) bool) background.Status {
	t.Helper()
	for !done(s.jobs) {
		if _, err := s.next(); err != nil {
			t.Fatalf("%v; jobs = %+v", err, s.jobs)
		}
	}
	return s.jobs
}

func waitForSubagentCompletions(t *testing.T, s *testSession, count int) {
	t.Helper()
	s.waitJobs(t, func(status background.Status) bool { return len(status.PendingCompletions) == count })
}

func savePrompt(t *testing.T, conversation terminal.Session, prompt string) {
	t.Helper()
	conversation.Append(session.EntryUser, prompt)
	if err := conversation.SaveDraft(session.Draft{}); err != nil {
		t.Fatal(err)
	}
}

// markActive rewrites saved session metadata as if a turn was running.
func markActive(t *testing.T, encoded []byte) []byte {
	t.Helper()
	var metadata map[string]any
	if err := json.Unmarshal(encoded, &metadata); err != nil {
		t.Fatal(err)
	}
	metadata["active"] = true
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func sessionClosed(conversation terminal.Session) bool {
	return conversation.SaveDraft(session.Draft{}) != nil
}

func transcriptHas(conversation terminal.Session, kind session.EntryKind, text string) bool {
	entries, _ := conversation.Sync(nil)
	return slices.ContainsFunc(entries, func(entry session.Entry) bool {
		return entry.Kind == kind && strings.Contains(entry.Text, text)
	})
}

func hasJob(entries []session.Entry, kind session.EntryKind, id string) bool {
	return slices.ContainsFunc(entries, func(entry session.Entry) bool {
		return entry.Kind == kind && entry.Call.Name == id
	})
}

func sessionDirectory(t *testing.T, launcher *launcher, id string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(launcher.home, "sessions", "*", id))
	if err != nil || len(paths) != 1 {
		t.Fatalf("session %s directories = %v, error = %v", id, paths, err)
	}
	return paths[0]
}

// toolCaller is a provider for driving session tools. A main agent prompt of the
// form "call <tool> <arguments>" calls that tool, and the turn ends after its
// result. Subagent requests go to the subagent provider.
type toolCaller struct {
	subagent providerFunction
	review   func(agent.Request) agent.Response
	request  agent.Request
	result   agent.Input
}

func (caller *toolCaller) generate(ctx context.Context, request agent.Request, sink agent.TextSink) (agent.Response, error) {
	switch {
	case strings.Contains(request.Instructions, subagentInstructions):
		return caller.subagent(ctx, request, sink)
	case len(request.Tools) == 1 && request.Tools[0].Name == "decide":
		if caller.review == nil {
			return agent.Response{}, nil
		}
		return caller.review(request), nil
	}

	caller.request = request
	for _, input := range request.Inputs {
		if input.Kind == agent.InputToolResult {
			caller.result = input
			return agent.Response{Text: "done"}, nil
		}
		call, ok := strings.CutPrefix(input.PlainText(), "call ")
		if input.Kind == agent.InputUser && ok {
			name, arguments, _ := strings.Cut(call, " ")
			return agent.Response{ToolCalls: []agent.ToolCall{{ID: "call", Name: name, Arguments: json.RawMessage(arguments)}}}, nil
		}
	}
	return agent.Response{Text: "done"}, nil
}

func (caller *toolCaller) runtime() *backend.Runtime {
	return testBackendRuntime(providerFunction(caller.generate))
}

func (caller *toolCaller) call(s *testSession, name, arguments string) (agent.Input, error) {
	err := s.run("call " + name + " " + arguments)
	return caller.result, err
}

type testPrompts struct {
	prompts <-chan agent.Content
	queued  <-chan struct{}
}

func (queue testPrompts) NextPrompt() (agent.Content, bool) {
	select {
	case prompt := <-queue.prompts:
		return prompt, true
	default:
		return nil, false
	}
}

func (queue testPrompts) PromptQueued() <-chan struct{} {
	return queue.queued
}
