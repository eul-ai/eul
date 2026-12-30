package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal"
)

type scriptedSessionRunner struct {
	steps   []func(context.Context, terminal.Options) (terminal.RunOutcome, error)
	options []terminal.Options
}

func (runner *scriptedSessionRunner) Run(ctx context.Context, options terminal.Options) (terminal.RunOutcome, error) {
	runner.options = append(runner.options, options)
	index := len(runner.options) - 1
	if index >= len(runner.steps) {
		return terminal.RunOutcome{}, errors.New("unexpected session run")
	}
	return runner.steps[index](ctx, options)
}

func TestRunSessionsStartsNewSessionAfterClosingOldSession(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	opened := 0
	launcher := newLifecycleLauncher(t, cwd, testBackendRuntime(emptyProvider()), &opened)
	initialSession := startTestSession(t, launcher, session.Settings{
		Model:            "main-model",
		ThinkingLevel:    agent.ThinkingHigh,
		WorkingDirectory: cwd,
	})
	initialID := initialSession.Info().ID

	runner := &scriptedSessionRunner{steps: []func(context.Context, terminal.Options) (terminal.RunOutcome, error){
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			if options.Session.Info().ID != initialID || options.Session.Settings().Model != "main-model" || options.Session.Settings().ThinkingLevel != agent.ThinkingHigh {
				t.Fatalf("initial options = session %q, model %q, thinking %q", options.Session.Info().ID, options.Session.Settings().Model, options.Session.Settings().ThinkingLevel)
			}
			if err := options.Session.Remember("initial session prompt"); err != nil {
				t.Fatal(err)
			}
			if err := options.Session.SetThinkingLevel(agent.ThinkingLow); err != nil {
				t.Fatal(err)
			}
			options.Session.SetFastMode(true)
			return terminal.RunOutcome{Action: terminal.RunNewSession}, nil
		},
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			if !sessionClosed(initialSession) {
				t.Fatal("old session was not closed before the new session started")
			}
			if options.Session.Info().ID == "" || options.Session.Info().ID == initialID {
				t.Fatalf("new session ID = %q, initial = %q", options.Session.Info().ID, initialID)
			}
			if !slices.Equal(options.Session.Info().History, []string{"initial session prompt"}) {
				t.Fatalf("message history = %q", options.Session.Info().History)
			}
			if options.Session.Settings().Model != "main-model" || options.Session.Settings().ThinkingLevel != agent.ThinkingLow || !options.Session.Settings().FastMode {
				t.Fatalf("new options = model %q, thinking %q, fast %v", options.Session.Settings().Model, options.Session.Settings().ThinkingLevel, options.Session.Settings().FastMode)
			}
			savePrompt(t, options.Session, "new session prompt")
			return terminal.RunOutcome{Action: terminal.RunExit}, nil
		},
	}}

	if err := runSessions(ctx, runner.Run, initialSession.Session, launcher); err != nil {
		t.Fatal(err)
	}
	if len(runner.options) != 2 || opened != 1 {
		t.Fatalf("runner calls = %d, backend opens = %d", len(runner.options), opened)
	}
	if !sessionClosed(runner.options[1].Session) {
		t.Fatal("new session was not closed")
	}
	newRecord, err := launcher.store.Open(cwd, runner.options[1].Session.Info().ID)
	if err != nil {
		t.Fatalf("open new session record: %v", err)
	}
	if record := newRecord.Record(); record.Model != "main-model" || record.ThinkingLevel != agent.ThinkingLow || !record.FastMode {
		t.Fatalf("new session record = %+v", record)
	}
	if err := newRecord.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunSessionsResumesStoredSessionAfterClosingOldSession(t *testing.T) {
	ctx := context.Background()
	initialCWD := t.TempDir()
	targetCWD := t.TempDir()
	backendRuntime := testBackendRuntime(emptyProvider())
	backendRuntime.Catalog = testCatalog("initial-model", "resume-model")
	opened := 0
	launcher := newLifecycleLauncher(t, initialCWD, backendRuntime, &opened)
	targetID := createTargetSession(t, launcher, targetCWD, "resume target prompt")

	initialSession := startTestSession(t, launcher, session.Settings{
		Model:            "initial-model",
		ThinkingLevel:    agent.ThinkingHigh,
		WorkingDirectory: initialCWD,
	})
	initialID := initialSession.Info().ID

	runner := &scriptedSessionRunner{steps: []func(context.Context, terminal.Options) (terminal.RunOutcome, error){
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			if options.Session.Info().ID != initialID || options.Session.Settings().Model != "initial-model" || options.Session.Settings().ThinkingLevel != agent.ThinkingHigh {
				t.Fatalf("initial options = session %q, model %q, thinking %q", options.Session.Info().ID, options.Session.Settings().Model, options.Session.Settings().ThinkingLevel)
			}
			return terminal.RunOutcome{Action: terminal.RunResumeSession, SessionID: targetID}, nil
		},
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			if !sessionClosed(initialSession) {
				t.Fatal("old session was not closed before the resumed session started")
			}
			if options.Session.Info().ID != targetID {
				t.Fatalf("resumed session ID = %q, want %q", options.Session.Info().ID, targetID)
			}
			if options.Session.Settings().Model != "resume-model" || options.Session.Settings().ThinkingLevel != agent.ThinkingMedium || !options.Session.Settings().FastMode || options.Session.Settings().WorkingDirectory != targetCWD {
				t.Fatalf("resumed options = model %q, thinking %q, fast %v, cwd %q", options.Session.Settings().Model, options.Session.Settings().ThinkingLevel, options.Session.Settings().FastMode, options.Session.Settings().WorkingDirectory)
			}
			if !transcriptHas(options.Session, session.EntryUser, "resume target prompt") {
				t.Fatal("resumed transcript omits the target prompt")
			}
			return terminal.RunOutcome{Action: terminal.RunExit}, nil
		},
	}}

	if err := runSessions(ctx, runner.Run, initialSession.Session, launcher); err != nil {
		t.Fatal(err)
	}
	if len(runner.options) != 2 || opened != 1 {
		t.Fatalf("runner calls = %d, backend opens = %d", len(runner.options), opened)
	}
	if !sessionClosed(runner.options[1].Session) {
		t.Fatal("resumed session was not closed")
	}

	reopened, err := launcher.store.Open(targetCWD, targetID)
	if err != nil {
		t.Fatalf("reopen resumed record: %v", err)
	}
	if record := reopened.Record(); record.ID != targetID || record.Model != "resume-model" || record.ThinkingLevel != agent.ThinkingMedium || !record.FastMode {
		t.Fatalf("resumed record = %+v", record)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRunSessionsExitClosesSession(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	launcher := testLauncher(t, cwd, testBackendRuntime(emptyProvider()))
	initialSession := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd, ThinkingLevel: agent.ThinkingHigh})
	runner := &scriptedSessionRunner{steps: []func(context.Context, terminal.Options) (terminal.RunOutcome, error){
		func(context.Context, terminal.Options) (terminal.RunOutcome, error) {
			return terminal.RunOutcome{Action: terminal.RunExit}, nil
		},
	}}

	if err := runSessions(ctx, runner.Run, initialSession.Session, launcher); err != nil {
		t.Fatal(err)
	}
	if !sessionClosed(initialSession) {
		t.Fatal("session was not closed")
	}
}

func TestLaunchResumeKeepsPrompt(t *testing.T) {
	cwd := t.TempDir()
	backendRuntime := testBackendRuntime(emptyProvider())
	backendRuntime.Catalog = testCatalog("resume-model")
	launcher := testLauncher(t, cwd, backendRuntime)
	targetID := createTargetSession(t, launcher, cwd, "resume target prompt")

	session, err := launcher.launch(context.Background(), Options{Resume: true, SessionID: targetID, Prompt: "continue"})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if session.Info().ID != targetID || session.Info().Prompt != "continue" {
		t.Fatalf("resumed session = %q, prompt = %q", session.Info().ID, session.Info().Prompt)
	}
}

func TestRunSessionsStartsConfiguredSession(t *testing.T) {
	cwd := t.TempDir()
	launcher := testLauncher(t, cwd, testBackendRuntime(emptyProvider()))
	initialSession := startTestSession(t, launcher, session.Settings{
		Model:         "main-model",
		ThinkingLevel: agent.ThinkingHigh,
	})
	configured := testBackend("configured", nil)
	launcher.backends = append(launcher.backends, configured)

	runner := &scriptedSessionRunner{steps: []func(context.Context, terminal.Options) (terminal.RunOutcome, error){
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			setup, err := options.Setup()
			if err != nil {
				t.Fatal(err)
			}
			if err := setup.Save(configured, "model", testBackendRuntime(emptyProvider())); err != nil {
				t.Fatal(err)
			}
			return terminal.RunOutcome{Action: terminal.RunConfigured}, nil
		},
		func(_ context.Context, options terminal.Options) (terminal.RunOutcome, error) {
			want := session.Settings{
				Provider:         "configured",
				Model:            "model",
				ThinkingLevel:    agent.ThinkingHigh,
				WorkingDirectory: cwd,
			}
			if got := options.Session.Settings(); got != want {
				t.Fatalf("settings = %+v, want %+v", got, want)
			}
			return terminal.RunOutcome{Action: terminal.RunExit}, nil
		},
	}}
	if err := runSessions(context.Background(), runner.Run, initialSession.Session, launcher); err != nil {
		t.Fatal(err)
	}
}

func TestRunSessionsFinishesSessionAfterRunFailure(t *testing.T) {
	runFailure := errors.New("run failed")
	cwd := t.TempDir()
	launcher := testLauncher(t, cwd, testBackendRuntime(emptyProvider()))
	failing := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd, ThinkingLevel: agent.ThinkingHigh})

	err := runSessions(context.Background(), func(context.Context, terminal.Options) (terminal.RunOutcome, error) {
		return terminal.RunOutcome{}, runFailure
	}, failing.Session, launcher)
	if closed := sessionClosed(failing); !errors.Is(err, runFailure) || !closed {
		t.Fatalf("run error = %v, session closed = %v", err, closed)
	}
}

func newLifecycleLauncher(t *testing.T, cwd string, runtime *backend.Runtime, opened *int) *launcher {
	t.Helper()
	selected := testBackend("test", runtime)
	selected.Open = func(context.Context, string, string) (*backend.Runtime, error) {
		*opened++
		return runtime, nil
	}
	launcher := testLauncher(t, cwd, runtime)
	launcher.backends = backend.Registry{selected}
	return launcher
}

func createTargetSession(t *testing.T, launcher *launcher, cwd string, prompt string) string {
	t.Helper()
	target := startTestSession(t, launcher, session.Settings{
		Provider:         "test",
		WorkingDirectory: cwd,
		Model:            "resume-model",
		ThinkingLevel:    agent.ThinkingMedium,
		FastMode:         true,
	})
	savePrompt(t, target, prompt)
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
	return target.Info().ID
}
