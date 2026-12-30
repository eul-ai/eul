package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

// fakeSetup has a provider with a login and one with the API key "valid-key".
type fakeSetup struct {
	keySource KeySource
	keyErr    error
	loginURL  string
	block     bool
	canceled  chan struct{}
	connected []string
	saved     []string
	saveErr   error
}

func (fake *fakeSetup) setup() Setup {
	fake.canceled = make(chan struct{})
	return Setup{
		Providers: []backend.Backend{
			{ID: "login", Name: "Login Provider"},
			{ID: "keyed", Name: "Keyed Provider", KeyVariable: "KEYED_API_KEY"},
		},
		Provider: "keyed",
		Models:   map[string]string{"keyed": "vendor/beta"},
		FindKey: func(context.Context, backend.Backend) (KeySource, error) {
			return fake.keySource, fake.keyErr
		},
		Connect: func(ctx context.Context, selected backend.Backend, apiKey string, presentURL func(string)) (*backend.Runtime, error) {
			fake.connected = append(fake.connected, selected.ID+" "+apiKey)
			if fake.loginURL != "" {
				presentURL(fake.loginURL)
			}
			if fake.block {
				<-ctx.Done()
				close(fake.canceled)
				return nil, ctx.Err()
			}
			if apiKey == "wrong-key" {
				return nil, errors.New("key was rejected")
			}
			return &backend.Runtime{Catalog: map[string]backend.ModelMetadata{"vendor/alpha": {}, "vendor/beta": {}, "other/alpha": {}}}, nil
		},
		Save: func(selected backend.Backend, model string, _ *backend.Runtime) error {
			if fake.saveErr != nil {
				return fake.saveErr
			}
			fake.saved = append(fake.saved, selected.ID+" "+model)
			return nil
		},
	}
}

func openTestSetup(t *testing.T, fake *fakeSetup) *testTerminal {
	t.Helper()
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.controller.loadSetup = func() (Setup, error) { return fake.setup(), nil }
	terminal.submit("/config")
	terminal.requireScreen("› Keyed Provider", "Login Provider")
	return terminal
}

// awaitSetup applies updates until the running operation ends.
func (terminal *testTerminal) awaitSetup() {
	terminal.t.Helper()
	for terminal.controller.setupUpdates() != nil {
		terminal.awaitSetupUpdate()
	}
}

func (terminal *testTerminal) awaitSetupUpdate() {
	terminal.t.Helper()
	select {
	case update := <-terminal.controller.setupUpdates():
		update()
	case <-time.After(2 * time.Second):
		terminal.t.Fatal("setup did not finish")
	}
	terminal.redraw()
}

func (terminal *testTerminal) omitsScreen(unwanted string) {
	terminal.t.Helper()
	if strings.Contains(terminal.screen(), unwanted) {
		terminal.t.Fatalf("screen shows %q:\n%s", unwanted, terminal.screen())
	}
}

func TestConfigCommandSavesProviderKeyAndModel(t *testing.T) {
	fake := &fakeSetup{}
	terminal := openTestSetup(t, fake)
	terminal.press(keys.Enter)
	terminal.awaitSetup()

	terminal.press(keys.Enter)
	if len(fake.connected) != 0 {
		t.Fatalf("connected without a key: %q", fake.connected)
	}
	terminal.typeText("valid-key\n")
	terminal.requireScreen("•••••••••")
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	terminal.requireScreen("› vendor/beta", "vendor/alpha", "other/alpha")

	terminal.typeText("Alpha vendor")
	terminal.requireScreen("› vendor/alpha")
	terminal.omitsScreen("other/alpha")
	exit, err := terminal.key(keys.Event{Code: keys.Enter})
	if err != nil || !exit || terminal.controller.outcome != (RunOutcome{Action: RunConfigured}) {
		t.Fatalf("exit=%t outcome=%+v error=%v", exit, terminal.controller.outcome, err)
	}
	if !slices.Equal(fake.connected, []string{"keyed valid-key"}) || !slices.Equal(fake.saved, []string{"keyed vendor/alpha"}) {
		t.Fatalf("connected = %q, saved = %q", fake.connected, fake.saved)
	}
	if strings.Contains(terminal.output.String(), "valid-key") || slices.ContainsFunc(terminal.session.remembered, func(prompt string) bool { return strings.Contains(prompt, "valid-key") }) {
		t.Fatal("the API key was shown or remembered")
	}
}

func TestSetupReplacesRejectedKey(t *testing.T) {
	fake := &fakeSetup{}
	terminal := openTestSetup(t, fake)
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	terminal.typeText("wrong-key")
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	terminal.requireScreen("key was rejected")

	terminal.typeText("valid-key")
	terminal.omitsScreen("key was rejected")
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	if !slices.Equal(fake.connected, []string{"keyed wrong-key", "keyed valid-key"}) {
		t.Fatalf("connected = %q", fake.connected)
	}
}

func TestSetupUsesKeyThatExists(t *testing.T) {
	for _, test := range []struct {
		name   string
		source KeySource
		keys   []keys.Code
	}{
		{name: "saved", source: KeySaved, keys: []keys.Code{keys.Enter}},
		{name: "environment", source: KeyFromEnvironment},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeSetup{keySource: test.source}
			terminal := openTestSetup(t, fake)
			terminal.press(keys.Enter)
			terminal.awaitSetup()
			terminal.press(test.keys...)
			terminal.awaitSetup()
			terminal.requireScreen("› vendor/beta")
			if !slices.Equal(fake.connected, []string{"keyed "}) {
				t.Fatalf("connected = %q", fake.connected)
			}
		})
	}
}

func TestSetupShowsFailures(t *testing.T) {
	fake := &fakeSetup{keyErr: errors.New("keyring is locked"), saveErr: errors.New("disk is full")}
	terminal := openTestSetup(t, fake)
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	terminal.requireScreen("keyring is locked", "› Keyed Provider")

	terminal.press(keys.Up, keys.Enter)
	terminal.awaitSetup()
	terminal.press(keys.Enter)
	terminal.requireScreen("disk is full", "vendor/alpha")
}

func TestSetupShowsLoginAndCancelsIt(t *testing.T) {
	fake := &fakeSetup{loginURL: "https://example.test/login?" + strings.Repeat("state", 30), block: true}
	terminal := openTestSetup(t, fake)
	terminal.press(keys.Up, keys.Enter)
	terminal.awaitSetupUpdate()
	terminal.requireScreen("https://example.test/login?")
	if !strings.Contains(terminal.output.String(), "\x1b]8;;"+fake.loginURL+"\x1b\\") {
		t.Fatal("login is not a link")
	}

	terminal.typeText("ignored")
	terminal.press(keys.Escape)
	select {
	case <-fake.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("login was not canceled")
	}
	terminal.omitsScreen("https://example.test/login?")
	terminal.requireScreen("› Login Provider")
}

func TestClosingSetupReturnsToConversation(t *testing.T) {
	fake := &fakeSetup{}
	terminal := openTestSetup(t, fake)
	terminal.append(session.EntryInfo, "still here")
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	terminal.press(keys.Escape)
	terminal.requireScreen("› Keyed Provider")

	terminal.press(keys.Escape)
	terminal.requireScreen("still here")
	terminal.omitsScreen("Keyed Provider")
	terminal.typeText("next")
	terminal.requireInput("next")
}

func TestSetupEndsWithInput(t *testing.T) {
	terminal := openTestSetup(t, &fakeSetup{})
	exit, err := terminal.key(keys.Event{Code: keys.EOF})
	if err != nil || !exit || terminal.controller.outcome.Action != RunExit {
		t.Fatalf("exit=%t outcome=%+v error=%v", exit, terminal.controller.outcome, err)
	}
}

func TestSetupFitsSmallTerminals(t *testing.T) {
	fake := &fakeSetup{keySource: KeyFromEnvironment}
	terminal := openTestSetup(t, fake)
	resizeAll := func() {
		for height := 0; height <= 12; height++ {
			for _, width := range []int{0, 1, 2, 7, 20} {
				terminal.resize(width, height)
				if rows := len(terminal.frame().rows); width > 0 && rows != height {
					t.Fatalf("%dx%d has %d rows", width, height, rows)
				}
			}
		}
		terminal.resize(80, 24)
	}
	resizeAll()
	terminal.press(keys.Enter)
	terminal.awaitSetup()
	resizeAll()
	terminal.requireScreen("› vendor/beta")
}

func TestConfigCommandReportsUnreadableConfiguration(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.controller.loadSetup = func() (Setup, error) { return Setup{}, errors.New("invalid configuration") }
	terminal.submit("/config")
	terminal.requireMessage("invalid configuration")
}

func TestConfigCommandWaitsForTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.submit("/config")
	if terminal.controller.setup != nil {
		t.Fatal("setup opened during a turn")
	}
	terminal.requireInput("/config")
}

func TestRunnerSetupWithoutSession(t *testing.T) {
	for _, test := range []struct {
		name  string
		final keys.Code
		want  error
	}{
		{name: "saved", final: keys.Enter},
		{name: "canceled", final: keys.CtrlC, want: ErrInterrupted},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeSetup{keySource: KeyFromEnvironment}
			output := newSignalingWriter("vendor/beta")
			runner := &Runner{output: output, outputFD: -1, keys: make(chan keys.Event, 4)}
			done := make(chan error, 1)
			go func() {
				done <- runner.runSetup(context.Background(), newSetupScreen(fake.setup(), errors.New("no longer works")), nil, 80, 24)
			}()

			runner.keys <- keys.Event{Code: keys.Enter}
			select {
			case <-output.seen:
			case err := <-done:
				t.Fatalf("setup ended early: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("models were not shown")
			}
			runner.keys <- keys.Event{Code: test.final}
			if err := <-done; !errors.Is(err, test.want) {
				t.Fatalf("runSetup() error = %v, want %v", err, test.want)
			}
			if !strings.Contains(output.text, "no longer works") {
				t.Fatal("the reason for the setup was not shown")
			}
			if saved := len(fake.saved) == 1; saved != (test.want == nil) {
				t.Fatalf("saved = %q", fake.saved)
			}
		})
	}
}
