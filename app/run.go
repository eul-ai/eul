package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal"
)

type launcher struct {
	backends   backend.Registry
	interrupts <-chan os.Signal
	home       string
	keychain   Keychain
	openURL    func(string) error
	store      *session.Store
	history    *session.History
	noSandbox  bool
	mcpHTTP    *http.Client
	runtimes   map[string]*backend.Runtime
}

func newLauncher(dependencies Dependencies, noSandbox bool) *launcher {
	return &launcher{
		backends:   dependencies.Backends,
		interrupts: dependencies.Interrupts,
		home:       dependencies.Home,
		keychain:   dependencies.Keychain,
		openURL:    dependencies.OpenURL,
		store:      session.NewStore(dependencies.Home),
		history:    session.NewHistory(dependencies.Home),
		noSandbox:  noSandbox,
		runtimes:   make(map[string]*backend.Runtime),
	}
}

func Run(ctx context.Context, options Options, dependencies Dependencies) error {
	launcher := newLauncher(dependencies, options.NoSandbox)
	conversation, launchErr := launcher.launch(ctx, options)
	if launchErr != nil && !needsSetup(launchErr, options) {
		return launchErr
	}

	runner, err := terminal.NewRunner(dependencies.Input, dependencies.Output)
	if err != nil {
		if conversation == nil {
			return err
		}
		return errors.Join(err, conversation.Close())
	}
	if launchErr != nil {
		conversation, err = launcher.launchAfterSetup(ctx, runner.Setup, options, launchErr)
		if err != nil {
			return errors.Join(err, runner.Close())
		}
	}
	runErr := runSessions(ctx, runner.Run, conversation, launcher)
	return errors.Join(runErr, runner.Close())
}

func runSessions(
	ctx context.Context,
	run func(context.Context, terminal.Options) (terminal.RunOutcome, error),
	conversation *session.Session,
	launcher *launcher,
) error {
	for {
		outcome, err := run(ctx, terminal.Options{
			Session:    conversation,
			Setup:      launcher.setup,
			OpenURL:    launcher.openURL,
			Interrupts: launcher.interrupts,
		})
		if err := errors.Join(err, conversation.Close()); err != nil {
			return err
		}

		settings := conversation.Settings()
		switch outcome.Action {
		case terminal.RunExit:
			return nil
		case terminal.RunNewSession:
			conversation, err = launcher.start(ctx, settings, "")
		case terminal.RunResumeSession:
			conversation, err = launcher.resume(ctx, settings.WorkingDirectory, outcome.SessionID, "")
		case terminal.RunConfigured:
			conversation, err = launcher.launch(ctx, Options{ThinkingLevel: settings.ThinkingLevel, WorkingDirectory: settings.WorkingDirectory})
		default:
			return fmt.Errorf("session: unknown terminal run action %d", outcome.Action)
		}
		if err != nil {
			return err
		}
	}
}

func (launcher *launcher) launch(ctx context.Context, options Options) (*session.Session, error) {
	if options.Resume {
		return launcher.resume(ctx, "", options.SessionID, options.Prompt)
	}

	saved, err := loadPreferences(launcher.home)
	if err != nil {
		return nil, err
	}
	provider := cmp.Or(options.Provider, saved.Provider)
	if provider == "" {
		return nil, errNotConfigured
	}
	return launcher.start(ctx, session.Settings{
		Provider:         provider,
		Model:            cmp.Or(options.Model, saved.Models[provider]),
		ThinkingLevel:    options.ThinkingLevel,
		FastMode:         options.FastMode,
		WorkingDirectory: options.WorkingDirectory,
	}, options.Prompt)
}

func (launcher *launcher) start(ctx context.Context, settings session.Settings, prompt string) (*session.Session, error) {
	return launcher.open(ctx, settings, nil, prompt)
}

func (launcher *launcher) resume(ctx context.Context, cwd, id, prompt string) (*session.Session, error) {
	cwd, err := resolveCWD(cwd)
	if err != nil {
		return nil, err
	}
	handle, err := launcher.store.Open(cwd, id)
	if err != nil {
		return nil, err
	}

	resumed, err := launcher.open(ctx, handle.Record().Settings, handle, prompt)
	if err != nil {
		return nil, errors.Join(err, handle.Close())
	}
	return resumed, nil
}

func (launcher *launcher) open(ctx context.Context, settings session.Settings, handle *session.Handle, prompt string) (*session.Session, error) {
	selected, err := launcher.backends.Lookup(settings.Provider)
	if err != nil {
		return nil, err
	}
	config, err := resolveConfig(settings, selected)
	if err != nil {
		return nil, err
	}

	runtime, err := launcher.runtime(ctx, selected)
	if err != nil {
		return nil, connectionError{err}
	}
	if handle == nil {
		handle, err = launcher.store.Create(config.Settings)
		if err != nil {
			return nil, err
		}
	}

	opened, err := launcher.newSession(ctx, config, runtime, handle, prompt)
	if err != nil {
		return nil, errors.Join(err, handle.Close())
	}
	return opened, nil
}

func (launcher *launcher) runtime(ctx context.Context, selected backend.Backend) (*backend.Runtime, error) {
	if runtime, ok := launcher.runtimes[selected.ID]; ok {
		return runtime, nil
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	runtime, err := launcher.connect(ctx, selected)
	if err != nil {
		return nil, err
	}
	launcher.runtimes[selected.ID] = runtime
	return runtime, nil
}
