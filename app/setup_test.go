package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/terminal"
)

const testKeyVariable = "EUL_TEST_API_KEY"

// keyBackend opens with the API key "valid" and records the keys it is given.
func keyBackend(keys *[]string) backend.Backend {
	selected := testBackend("keyed", nil)
	selected.KeyVariable = testKeyVariable
	selected.Open = func(_ context.Context, _, apiKey string) (*backend.Runtime, error) {
		*keys = append(*keys, apiKey)
		if apiKey != "valid" {
			return nil, errors.New("invalid API key")
		}
		return testBackendRuntime(emptyProvider()), nil
	}
	return selected
}

func keyLauncher(t *testing.T, saved testKeychain) (*launcher, *[]string) {
	t.Helper()
	t.Setenv(testKeyVariable, "")
	keys := &[]string{}
	launcher := testLauncher(t, t.TempDir(), testBackendRuntime(emptyProvider()))
	launcher.backends = append(launcher.backends, keyBackend(keys))
	launcher.keychain = saved
	return launcher, keys
}

type failingKeychain struct{}

func (failingKeychain) Get(context.Context, string) (string, error) {
	return "", errors.New("locked")
}

func (failingKeychain) Set(context.Context, string, string) error {
	return errors.New("locked")
}

func TestLaunchNeedsSetupWithoutProvider(t *testing.T) {
	launcher := testLauncher(t, t.TempDir(), testBackendRuntime(emptyProvider()))
	_, err := launcher.launch(context.Background(), Options{})
	if !errors.Is(err, errNotConfigured) || !needsSetup(err, Options{}) {
		t.Fatalf("launch() error = %v", err)
	}
}

func TestLaunchUsesSavedPreferences(t *testing.T) {
	launcher, keys := keyLauncher(t, testKeychain{"keyed": "valid"})
	saved := preferences{Provider: "keyed", Models: map[string]string{"keyed": "main-model", "test": "model"}}
	if err := saved.save(launcher.home); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name         string
		options      Options
		wantProvider string
		wantModel    string
	}{
		{name: "saved", wantProvider: "keyed", wantModel: "main-model"},
		{name: "model argument", options: Options{Model: "other-model"}, wantProvider: "keyed", wantModel: "other-model"},
		{name: "provider argument", options: Options{Provider: "test"}, wantProvider: "test", wantModel: "model"},
	} {
		t.Run(test.name, func(t *testing.T) {
			conversation, err := launcher.launch(context.Background(), test.options)
			if err != nil {
				t.Fatal(err)
			}
			defer conversation.Close()
			if settings := conversation.Settings(); settings.Provider != test.wantProvider || settings.Model != test.wantModel {
				t.Fatalf("settings = %+v", settings)
			}
		})
	}
	if !slices.Equal(*keys, []string{"valid"}) {
		t.Fatalf("keys = %q", *keys)
	}
}

func TestLaunchRejectsInvalidPreferences(t *testing.T) {
	launcher := testLauncher(t, t.TempDir(), testBackendRuntime(emptyProvider()))
	if err := os.WriteFile(preferencesPath(launcher.home), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := launcher.launch(context.Background(), Options{Provider: "test"}); err == nil || needsSetup(err, Options{}) {
		t.Fatalf("launch() error = %v", err)
	}
}

func TestBrokenConnectionNeedsSetupUnlessRequested(t *testing.T) {
	for _, test := range []struct {
		name    string
		saved   preferences
		options Options
		want    bool
	}{
		{name: "missing key", saved: preferences{Provider: "keyed", Models: map[string]string{"keyed": "model"}}, want: true},
		{name: "missing model", saved: preferences{Provider: "test", Models: map[string]string{"test": "gone"}}, want: true},
		{name: "missing directory", saved: preferences{Provider: "test", Models: map[string]string{"test": "model"}}, options: Options{WorkingDirectory: "missing"}},
		{name: "provider argument", options: Options{Provider: "keyed", Model: "model"}},
		{name: "model argument", saved: preferences{Provider: "test"}, options: Options{Model: "gone"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			launcher, _ := keyLauncher(t, testKeychain{})
			if err := test.saved.save(launcher.home); err != nil {
				t.Fatal(err)
			}
			_, err := launcher.launch(context.Background(), test.options)
			if err == nil || needsSetup(err, test.options) != test.want {
				t.Fatalf("launch() error = %v, want setup = %t", err, test.want)
			}
		})
	}
}

func TestInterruptedConnectionDoesNotNeedSetup(t *testing.T) {
	if needsSetup(connectionError{context.Canceled}, Options{}) {
		t.Fatal("interrupting the start opens the setup")
	}
}

func TestLaunchAfterSetupStartsSessionWithNewKey(t *testing.T) {
	saved := testKeychain{}
	launcher, keys := keyLauncher(t, saved)
	ctx := context.Background()

	conversation, err := launcher.launchAfterSetup(ctx, func(_ context.Context, setup terminal.Setup, reason error, _ <-chan os.Signal) error {
		if reason != nil {
			t.Fatalf("reason = %v", reason)
		}
		selected := setup.Providers[1]
		if source, err := setup.FindKey(ctx, selected); source != terminal.KeyMissing || err != nil {
			t.Fatalf("FindKey() = %v, %v", source, err)
		}
		if _, err := setup.Connect(ctx, selected, "invalid", nil); err == nil || len(saved) != 0 {
			t.Fatalf("Connect() error = %v, saved = %v", err, saved)
		}
		runtime, err := setup.Connect(ctx, selected, "valid", nil)
		if err != nil {
			t.Fatal(err)
		}
		if source, err := setup.FindKey(ctx, selected); source != terminal.KeySaved || err != nil {
			t.Fatalf("FindKey() = %v, %v", source, err)
		}
		return setup.Save(selected, "main-model", runtime)
	}, Options{ThinkingLevel: agent.ThinkingHigh, Prompt: "start"}, errNotConfigured)
	if err != nil {
		t.Fatal(err)
	}
	defer conversation.Close()

	if settings := conversation.Settings(); settings.Provider != "keyed" || settings.Model != "main-model" || settings.ThinkingLevel != agent.ThinkingHigh || conversation.Info().Prompt != "start" {
		t.Fatalf("settings = %+v, prompt = %q", settings, conversation.Info().Prompt)
	}
	if !slices.Equal(*keys, []string{"invalid", "valid"}) || saved["keyed"] != "valid" {
		t.Fatalf("keys = %q, saved = %v", *keys, saved)
	}

	encoded, err := os.ReadFile(preferencesPath(launcher.home))
	if err != nil || strings.Contains(string(encoded), "valid") {
		t.Fatalf("configuration = %q, %v", encoded, err)
	}
}

func TestSavePreferencesKeepsModelsOfOtherProviders(t *testing.T) {
	launcher := testLauncher(t, t.TempDir(), nil)
	for provider, model := range map[string]string{"first": "a", "second": "b"} {
		if err := launcher.savePreferences(backend.Backend{ID: provider}, model, nil); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := loadPreferences(launcher.home)
	if err != nil || saved.Models["first"] != "a" || saved.Models["second"] != "b" {
		t.Fatalf("preferences = %+v, %v", saved, err)
	}
}

func TestEnvironmentKeyPrecedesKeychain(t *testing.T) {
	launcher, keys := keyLauncher(t, testKeychain{"keyed": "saved"})
	t.Setenv(testKeyVariable, " valid\n")
	selected := launcher.backends[1]
	if _, source, err := launcher.findKey(context.Background(), selected); source != terminal.KeyFromEnvironment || err != nil {
		t.Fatalf("findKey() = %v, %v", source, err)
	}
	if _, err := launcher.connect(context.Background(), selected); err != nil || !slices.Equal(*keys, []string{"valid"}) {
		t.Fatalf("connect() error = %v, keys = %q", err, *keys)
	}
}

func TestKeychainFailureSuggestsVariable(t *testing.T) {
	launcher, _ := keyLauncher(t, nil)
	launcher.keychain = failingKeychain{}
	selected := launcher.backends[1]
	_, connectErr := launcher.connect(context.Background(), selected)
	_, saveErr := launcher.connectFromSetup(context.Background(), selected, "valid", nil)
	for _, err := range []error{connectErr, saveErr} {
		if err == nil || !strings.Contains(err.Error(), testKeyVariable) {
			t.Fatalf("error = %v, want one that names %s", err, testKeyVariable)
		}
	}
}

func TestSetupDoesNotSignInForOtherFailures(t *testing.T) {
	authenticator := &testAuthenticator{}
	selected := testBackend("login", nil)
	selected.Auth = func(string) backend.Authenticator { return authenticator }
	selected.Open = func(context.Context, string, string) (*backend.Runtime, error) {
		return nil, errors.New("service is unavailable")
	}
	launcher := testLauncher(t, t.TempDir(), nil)
	if _, err := launcher.connectFromSetup(context.Background(), selected, "", nil); err == nil || authenticator.signedIn {
		t.Fatalf("error = %v, signed in = %t", err, authenticator.signedIn)
	}
}

type testAuthenticator struct {
	backend.Authenticator
	signedIn bool
}

func (authenticator *testAuthenticator) LoginBrowser(_ context.Context, presentURL func(string) error) error {
	authenticator.signedIn = true
	return presentURL("https://example.test/login")
}

func TestSetupSignsInOnlyWhenNeeded(t *testing.T) {
	authenticator := &testAuthenticator{}
	selected := testBackend("login", nil)
	selected.Auth = func(string) backend.Authenticator { return authenticator }
	selected.Open = func(context.Context, string, string) (*backend.Runtime, error) {
		if !authenticator.signedIn {
			return nil, backend.ErrLoginRequired
		}
		return testBackendRuntime(emptyProvider()), nil
	}
	launcher := testLauncher(t, t.TempDir(), nil)
	var opened, presented []string
	launcher.openURL = func(url string) error {
		opened = append(opened, url)
		return errors.New("no browser")
	}

	for range 2 {
		if _, err := launcher.connectFromSetup(context.Background(), selected, "", func(url string) { presented = append(presented, url) }); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"https://example.test/login"}
	if !slices.Equal(opened, want) || !slices.Equal(presented, want) {
		t.Fatalf("opened = %q, presented = %q", opened, presented)
	}
}
