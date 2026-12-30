package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/keychain"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal"
)

var errNotConfigured = errors.New("no provider is configured")

// connectionError means that the provider, its credentials or a model does not
// work, which the setup can change.
type connectionError struct {
	error
}

func (err connectionError) Unwrap() error {
	return err.error
}

// needsSetup leaves out what was asked for with arguments, since the setup does
// not change those.
func needsSetup(err error, options Options) bool {
	var connection connectionError
	switch {
	case errors.Is(err, errNotConfigured):
		return true
	case options.Resume, options.Provider != "", options.Model != "", errors.Is(err, context.Canceled):
		return false
	default:
		return errors.As(err, &connection)
	}
}

func (launcher *launcher) launchAfterSetup(
	ctx context.Context,
	run func(context.Context, terminal.Setup, error, <-chan os.Signal) error,
	options Options,
	reason error,
) (*session.Session, error) {
	setup, err := launcher.setup()
	if err != nil {
		return nil, err
	}
	if errors.Is(reason, errNotConfigured) {
		reason = nil
	}
	if err := run(ctx, setup, reason, launcher.interrupts); err != nil {
		return nil, err
	}
	return launcher.launch(ctx, options)
}

func (launcher *launcher) setup() (terminal.Setup, error) {
	saved, err := loadPreferences(launcher.home)
	if err != nil {
		return terminal.Setup{}, err
	}
	return terminal.Setup{
		Providers: launcher.backends,
		Provider:  saved.Provider,
		Models:    saved.Models,
		FindKey: func(ctx context.Context, selected backend.Backend) (terminal.KeySource, error) {
			_, source, err := launcher.findKey(ctx, selected)
			return source, err
		},
		Connect: launcher.connectFromSetup,
		Save:    launcher.savePreferences,
	}, nil
}

// savePreferences also keeps the runtime, so that the next session uses the
// credentials from the setup.
func (launcher *launcher) savePreferences(selected backend.Backend, model string, runtime *backend.Runtime) error {
	saved, err := loadPreferences(launcher.home)
	if err != nil {
		return err
	}
	saved.Provider = selected.ID
	saved.Models[selected.ID] = model
	if err := saved.save(launcher.home); err != nil {
		return err
	}

	launcher.runtimes[selected.ID] = runtime
	return nil
}

func (launcher *launcher) connectFromSetup(ctx context.Context, selected backend.Backend, apiKey string, presentURL func(string)) (*backend.Runtime, error) {
	if apiKey != "" {
		return launcher.connectWithNewKey(ctx, selected, apiKey)
	}

	runtime, err := launcher.connect(ctx, selected)
	if !errors.Is(err, backend.ErrLoginRequired) || ctx.Err() != nil {
		return runtime, err
	}
	if err := selected.Auth(launcher.home).LoginBrowser(ctx, func(url string) error {
		presentURL(url)
		_ = launcher.openURL(url)
		return nil
	}); err != nil {
		return nil, err
	}
	return launcher.connect(ctx, selected)
}

func (launcher *launcher) connectWithNewKey(ctx context.Context, selected backend.Backend, apiKey string) (*backend.Runtime, error) {
	runtime, err := selected.Open(ctx, launcher.home, apiKey)
	if err != nil {
		return nil, err
	}
	if err := launcher.keychain.Set(ctx, selected.ID, apiKey); err != nil {
		return nil, suggestKeyVariable(err, selected)
	}
	return runtime, nil
}

func (launcher *launcher) connect(ctx context.Context, selected backend.Backend) (*backend.Runtime, error) {
	apiKey, source, err := launcher.findKey(ctx, selected)
	switch {
	case err != nil:
		return nil, err
	case selected.KeyVariable != "" && source == terminal.KeyMissing:
		return nil, fmt.Errorf("%s: no API key is saved; add one with /config or set %s", selected.ID, selected.KeyVariable)
	}
	return selected.Open(ctx, launcher.home, apiKey)
}

func (launcher *launcher) findKey(ctx context.Context, selected backend.Backend) (string, terminal.KeySource, error) {
	if selected.KeyVariable == "" {
		return "", terminal.KeyMissing, nil
	}
	if apiKey := strings.TrimSpace(os.Getenv(selected.KeyVariable)); apiKey != "" {
		return apiKey, terminal.KeyFromEnvironment, nil
	}

	apiKey, err := launcher.keychain.Get(ctx, selected.ID)
	switch {
	case errors.Is(err, keychain.ErrNotFound):
		return "", terminal.KeyMissing, nil
	case err != nil:
		return "", terminal.KeyMissing, suggestKeyVariable(err, selected)
	}
	return apiKey, terminal.KeySaved, nil
}

func suggestKeyVariable(err error, selected backend.Backend) error {
	return fmt.Errorf("%w; set %s instead", err, selected.KeyVariable)
}
