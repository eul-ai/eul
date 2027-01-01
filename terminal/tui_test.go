package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestScreenModesRestoreEnhancedKeyboardReporting(t *testing.T) {
	if !strings.Contains(enterScreen, "\x1b[>1u") || !strings.Contains(leaveScreen, "\x1b[<u") {
		t.Fatalf("enter=%q leave=%q", enterScreen, leaveScreen)
	}
}

func TestTerminalTitleNamesSessionAndDirectory(t *testing.T) {
	directory := filepath.Join("home", "daniel", "Code", "eul")
	for _, test := range []struct{ session, want string }{
		{want: "\x1b]2;ℯ - eul\x07"},
		{session: "Fix the \x1blogin", want: "\x1b]2;ℯ - Fix the  login - eul\x07"},
	} {
		var output bytes.Buffer
		if err := setTerminalTitle(&output, test.session, directory); err != nil {
			t.Fatal(err)
		}
		if got := output.String(); got != test.want {
			t.Errorf("terminal title = %q, want %q", got, test.want)
		}
	}
}

func TestSessionTitleUpdatesTerminalTitle(t *testing.T) {
	fake := newFakeSession()
	fake.settings.WorkingDirectory = filepath.Join("home", "daniel", "Code", "eul")
	terminal := newTestTerminal(t, 80, 24, fake)
	terminal.output.Reset()
	terminal.receive(session.Update{Kind: session.UpdateTitle, Title: "Fix the login"})
	if got := terminal.output.String(); !strings.Contains(got, "Fix the login - eul\x07") {
		t.Fatalf("output = %q", got)
	}
}

func TestRunTUIParentCancellationWinsOverEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var output bytes.Buffer
	_, err := runTest(ctx, strings.NewReader(""), &output, Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runTest() error = %v", err)
	}
}

func TestRunTUIParentCancellationWinsAfterActiveEOF(t *testing.T) {
	fake := newFakeSession()
	fake.calls = make(chan string, 2)
	reader, writer := io.Pipe()
	defer reader.Close()
	var output bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := runTest(ctx, reader, &output, Options{Session: fake})
		done <- err
	}()
	if _, err := io.WriteString(writer, "wait\r"); err != nil {
		t.Fatal(err)
	}
	if call := <-fake.calls; call != "start" {
		t.Fatalf("call = %q", call)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if call := <-fake.calls; call != "interrupt" {
		t.Fatalf("call = %q", call)
	}
	cancel()
	fake.updates <- fake.settle(context.Canceled)

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("runTest() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runTest() did not return")
	}
}

func TestRunTUIRendersSubagentUpdatesWhileIdle(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	fake := newFakeSession()
	output := newSignalingWriter("subagent-1")

	done := make(chan error, 1)
	go func() {
		_, err := runTest(context.Background(), reader, output, Options{Session: fake})
		done <- err
	}()

	fake.updates <- session.Update{Kind: session.UpdateBackground, Background: background.Status{
		Active: []background.JobStatus{{ID: "subagent-1", Description: "inspect", State: background.StateRunning}},
	}}
	select {
	case <-output.seen:
	case <-time.After(2 * time.Second):
		t.Fatal("subagent status was not rendered")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runTest did not stop")
	}
}

func TestRunTUILoadsProviderUsageAtStartupAndAfterTurn(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	calls := make(chan struct{}, 3)
	output := newSignalingWriter("usage 25%")
	fake := newFakeSession()
	fake.calls = make(chan string, 1)
	fake.usage = func(context.Context) (backend.AccountUsage, error) {
		calls <- struct{}{}
		return backend.AccountUsage{Windows: []backend.UsageWindow{{Duration: 5 * time.Hour, UsedPercent: 25}}}, nil
	}
	options := Options{Session: fake}

	done := make(chan error, 1)
	go func() {
		_, err := runTest(context.Background(), reader, output, options)
		done <- err
	}()

	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("startup usage request did not start")
	}
	select {
	case <-output.seen:
	case <-time.After(2 * time.Second):
		t.Fatal("startup usage was not rendered")
	}
	if _, err := io.WriteString(writer, "hello\r"); err != nil {
		t.Fatal(err)
	}
	<-fake.calls
	fake.updates <- fake.settle(nil)
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("post-turn usage request did not start")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runTest did not stop")
	}
}

func TestRunTUIWaitsForProviderUsageCleanup(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	done := make(chan error, 1)
	go func() {
		fake := newFakeSession()
		fake.usage = func(ctx context.Context) (backend.AccountUsage, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
			return backend.AccountUsage{}, ctx.Err()
		}
		_, err := runTest(context.Background(), reader, io.Discard, Options{Session: fake})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider usage request did not start")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("provider usage request was not canceled")
	}
	select {
	case err := <-done:
		t.Fatalf("runTest returned before usage cleanup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runTest did not return after usage cleanup")
	}
}

func TestRunTUIReturnsInputReadFailure(t *testing.T) {
	readErr := errors.New("read failed")
	var output bytes.Buffer
	_, err := runTest(context.Background(), terminalErrorReader{err: readErr}, &output, Options{})
	if !errors.Is(err, readErr) {
		t.Fatalf("runTest() error = %v", err)
	}
}

func runTest(ctx context.Context, input io.Reader, output io.Writer, options Options) (RunOutcome, error) {
	if options.Session == nil {
		options.Session = newFakeSession()
	}
	runner := &Runner{output: output, outputFD: -1, keys: make(chan keys.Event, 64), stopped: make(chan struct{})}
	defer close(runner.stopped)
	go keys.Read(input, runner.keys, runner.stopped)
	return runner.run(ctx, options, 80, 24)
}

type signalingWriter struct {
	mu    sync.Mutex
	text  string
	match string
	seen  chan struct{}
}

func newSignalingWriter(match string) *signalingWriter {
	return &signalingWriter{match: match, seen: make(chan struct{}, 1)}
}

func (writer *signalingWriter) Write(content []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	writer.text += string(content)
	if strings.Contains(writer.text, writer.match) {
		select {
		case writer.seen <- struct{}{}:
		default:
		}
	}
	return len(content), nil
}

type terminalErrorReader struct {
	err error
}

func (r terminalErrorReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestRunTUISubmitsInitialPrompt(t *testing.T) {
	fake := newFakeSession()
	fake.calls = make(chan string, 2)
	fake.info.Prompt = "investigate the store"
	options := Options{Session: fake}
	done := make(chan error, 1)
	go func() {
		_, err := runTest(context.Background(), strings.NewReader(""), io.Discard, options)
		done <- err
	}()

	if call := <-fake.calls; call != "start" {
		t.Fatalf("call = %q", call)
	}
	fake.updates <- fake.settle(nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if sent := contentTexts(fake.sent); !slices.Equal(sent, []string{"investigate the store"}) {
		t.Fatalf("sent = %q", sent)
	}
}
