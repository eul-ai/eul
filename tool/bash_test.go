package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

func TestMain(m *testing.M) {
	sandbox.RunHelper()
	os.Exit(m.Run())
}

// answerAll returns a policy for cwd that answers every request with err. Temp
// folders are behind a symlink on macOS.
func answerAll(cwd string, err error) sandbox.Policy {
	folder, resolveErr := filepath.EvalSymlinks(cwd)
	if resolveErr != nil {
		panic(resolveErr)
	}
	return sandbox.Policy{
		Writable:   []string{folder},
		Cache:      filepath.Join(cwd, "cache"),
		Authorizer: func(context.Context, sandbox.AccessRequest) error { return err },
	}
}

func newTestBash(cwd string) agent.Tool {
	return NewBash(cwd, answerAll(cwd, nil), nil)
}

func TestBashAccessRequiresApproval(t *testing.T) {
	cwd := t.TempDir()
	marker := filepath.Join(cwd, "started")
	command := `: > "$EUL_NETWORK_MARKER"`
	t.Setenv("EUL_NETWORK_MARKER", marker)

	denied := NewBash(cwd, answerAll(cwd, errors.New("denied")), nil)
	for _, arguments := range []map[string]any{
		{"command": command, "network": true},
		{"command": command, "write": []string{"/"}},
		{"command": command, "unsandboxed": true},
	} {
		if result := executeJSON(t, denied, arguments); !result.IsError || !strings.Contains(result.Output, "denied") {
			t.Fatalf("arguments = %v, result = %+v", arguments, result)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("command started without approval: %v", err)
	}
}

func TestBashReportsCombinedOutputStatusCWDAndEnvironment(t *testing.T) {
	cwd := t.TempDir()
	resolvedCWD, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EUL_TEST", "value")
	bashTool := newTestBash(cwd)
	command := `printf 'stdout:%s:%s\n' "$PWD" "$EUL_TEST"; printf 'stderr\n' >&2`

	result := executeJSON(t, bashTool, map[string]any{"command": command, "network": true})
	if result.IsError {
		t.Fatalf("bash result = %+v", result)
	}
	for _, want := range []string{"stdout:" + resolvedCWD + ":value", "stderr", "[exit status: 0]"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("bash output = %q, want %q", result.Output, want)
		}
	}
}

func TestBashAcceptsIntegerAndNumericStringWait(t *testing.T) {
	for _, test := range []struct {
		name      string
		arguments json.RawMessage
	}{
		{name: "integer", arguments: json.RawMessage(`{"command":"printf ok","wait":1,"network":true}`)},
		{name: "numeric string", arguments: json.RawMessage(`{"command":"printf ok","wait":"1","network":true}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			bashTool := newTestBash(t.TempDir())
			result, err := bashTool.Execute(context.Background(), testRun(string(test.arguments)))
			if err != nil || result.IsError || !strings.Contains(result.Output, "ok") {
				t.Fatalf("result = %+v, err = %v", result, err)
			}
		})
	}
}

func TestBashWaitErrorIncludesRequestedValue(t *testing.T) {
	bashTool := newTestBash(t.TempDir())
	requested := int(maximumBashWait/time.Second) + 1

	result := executeJSON(t, bashTool, map[string]any{"command": "printf ok", "wait": requested})
	if !result.IsError || !strings.Contains(result.Output, fmt.Sprintf("%ds", requested)) {
		t.Fatalf("bash wait result = %+v", result)
	}
}

func TestBashFinalPresentationShowsOutputTailAndDuration(t *testing.T) {
	bashTool := newTestBash(t.TempDir())
	arguments, err := json.Marshal(map[string]any{"command": `printf 'one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n'`, "network": true})
	if err != nil {
		t.Fatal(err)
	}
	result, err := bashTool.Execute(context.Background(), testRun(string(arguments)))
	if err != nil || result.IsError || result.Presentation == nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}

	presentation := *result.Presentation
	wantLines := []string{"one", "two", "three", "four", "five", "six", "seven", "eight"}
	if !slices.Equal(presentation.Lines, wantLines) || presentation.TailLines != bashPreviewLines || presentation.Elapsed <= 0 {
		t.Fatalf("presentation = %+v", presentation)
	}
	if presentation.Outcome != "" || !strings.Contains(result.Output, "one") || !strings.Contains(result.Output, "eight") {
		t.Fatalf("presentation = %+v, result = %+v", presentation, result)
	}
}

func TestBashPresentationHasLabelAndCommand(t *testing.T) {
	cwd := t.TempDir()
	for _, test := range []struct {
		name string
		args bashArguments
		want agent.ToolPresentation
	}{
		{name: "label", args: bashArguments{Label: "List files", Command: "ls"}, want: agent.ToolPresentation{Label: "List files", Arguments: "ls"}},
		{name: "no label", args: bashArguments{Command: "ls"}, want: agent.ToolPresentation{Arguments: "ls"}},
		{name: "several lines", args: bashArguments{Command: "cd app\ngo test ./...\n"}, want: agent.ToolPresentation{Arguments: "cd app ↵ go test ./..."}},
		{name: "working directory", args: bashArguments{Command: "cd " + cwd + " && ls"}, want: agent.ToolPresentation{Arguments: "ls"}},
		{name: "other directory", args: bashArguments{Command: "cd " + cwd + "/app && ls"}, want: agent.ToolPresentation{Arguments: "cd " + cwd + "/app && ls"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(test.args)
			if err != nil {
				t.Fatal(err)
			}
			if got := newTestBash(cwd).Presentation(string(raw)); !got.Equal(test.want) {
				t.Fatalf("presentation = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestBashPresentationNormalizesCRLF(t *testing.T) {
	presentation := bashTool{}.presentOutput(bashArguments{Command: "printf"}, "one\r\ntwo\r\n", "", time.Second)

	if !slices.Equal(presentation.Lines, []string{"one", "two"}) {
		t.Fatalf("presentation lines = %q", presentation.Lines)
	}
}

func TestBashStreamsOutputBeforeCommandCompletes(t *testing.T) {
	bashTool := newTestBash(t.TempDir())
	arguments := json.RawMessage(`{"command":"printf 'first\\n'; sleep 0.4; printf 'second\\n'","network":true}`)
	updates := make(chan agent.ToolPresentation, 16)
	type outcome struct {
		result agent.ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := bashTool.Execute(context.Background(), agent.ToolRun{
			Arguments: arguments,
			Update: func(update agent.ToolPresentation) {
				updates <- update
			},
		})
		done <- outcome{result: result, err: err}
	}()

	select {
	case update := <-updates:
		if !slices.Equal(update.Lines, []string{"first"}) || update.Outcome != "" || update.Elapsed <= 0 {
			t.Fatalf("streamed presentation = %+v", update)
		}
	case result := <-done:
		t.Fatalf("command completed before streaming output: %+v", result)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for streamed bash output")
	}

	select {
	case completed := <-done:
		if completed.err != nil || completed.result.IsError || !strings.Contains(completed.result.Output, "second") {
			t.Fatalf("completed result = %+v, err = %v", completed.result, completed.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bash completion")
	}
}

func TestBashSupportsMVPDiscoveryCommands(t *testing.T) {
	cwd := t.TempDir()
	bashTool := newTestBash(cwd)
	command := `mkdir -p nested; printf 'TODO\n' > nested/note.txt; grep -R TODO .; find . -name '*.txt'; ls nested`

	result := executeJSON(t, bashTool, map[string]any{"command": command, "network": true})
	if result.IsError {
		t.Fatalf("discovery command result = %+v", result)
	}
	for _, want := range []string{"TODO", "./nested/note.txt", "note.txt", "[exit status: 0]"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("discovery output = %q, want %q", result.Output, want)
		}
	}
}

func TestBashReportsNonzeroExitAndNilStdin(t *testing.T) {
	cwd := t.TempDir()
	bashTool := newTestBash(cwd)

	result := executeJSON(t, bashTool, map[string]any{"command": `printf 'failure'; exit 7`, "network": true})
	if !result.IsError || !strings.Contains(result.Output, "failure") || !strings.Contains(result.Output, "[exit status: 7]") {
		t.Fatalf("nonzero result = %+v", result)
	}
	result = executeJSON(t, bashTool, map[string]any{"command": `if read value; then printf 'input:%s' "$value"; else printf 'eof'; fi`, "network": true})
	if result.IsError || !strings.Contains(result.Output, "eof") || !strings.Contains(result.Output, "[exit status: 0]") {
		t.Fatalf("stdin result = %+v", result)
	}
}

func TestBashTimeoutIsRecoverableAndRetainsOutput(t *testing.T) {
	cwd := t.TempDir()
	readyPath := filepath.Join(cwd, "child-ready")
	releasePath := filepath.Join(cwd, "child-release")
	survivedPath := filepath.Join(cwd, "child-survived")
	t.Setenv("EUL_CHILD_READY", readyPath)
	t.Setenv("EUL_CHILD_RELEASE", releasePath)
	t.Setenv("EUL_CHILD_SURVIVED", survivedPath)
	bashTool := newTestBash(cwd)

	command := `printf 'before-timeout\n'; (: > "$EUL_CHILD_READY"; while [ ! -e "$EUL_CHILD_RELEASE" ]; do sleep 0.01; done; : > "$EUL_CHILD_SURVIVED") & wait`
	arguments, err := json.Marshal(map[string]any{"command": command, "wait": 1, "network": true})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result, err := bashTool.Execute(context.Background(), testRun(string(arguments)))
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
	if !result.IsError || !strings.Contains(result.Output, "before-timeout") || !strings.Contains(result.Output, "exit status:") {
		t.Fatalf("timeout result = %+v", result)
	}
	if presentation := result.Presentation; presentation == nil || !slices.Equal(presentation.Lines, []string{"before-timeout"}) || presentation.Elapsed <= 0 {
		t.Fatalf("timeout presentation = %+v", presentation)
	}
	if _, err := os.Stat(readyPath); err != nil {
		t.Fatalf("child did not start: %v", err)
	}
	assertBashChildStopped(t, releasePath, survivedPath)
}

func TestBashParentCancellationIsFatalAndReported(t *testing.T) {
	cwd := t.TempDir()
	readyPath := filepath.Join(cwd, "child-ready")
	releasePath := filepath.Join(cwd, "child-release")
	survivedPath := filepath.Join(cwd, "child-survived")
	t.Setenv("EUL_CHILD_READY", readyPath)
	t.Setenv("EUL_CHILD_RELEASE", releasePath)
	t.Setenv("EUL_CHILD_SURVIVED", survivedPath)
	bashTool := newTestBash(cwd)
	ctx, cancel := context.WithCancel(context.Background())
	type outcome struct {
		result agent.ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		arguments := json.RawMessage(`{"command":"printf ready; (: > \"$EUL_CHILD_READY\"; while [ ! -e \"$EUL_CHILD_RELEASE\" ]; do sleep 0.01; done; : > \"$EUL_CHILD_SURVIVED\") & wait","network":true}`)
		result, runErr := bashTool.Execute(ctx, testRun(string(arguments)))
		done <- outcome{result: result, err: runErr}
	}()
	waitForPath(t, readyPath)
	cancel()

	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("cancellation error = %v", got.err)
		}
		if !got.result.IsError || !strings.Contains(got.result.Output, "exit status:") {
			t.Fatalf("cancellation result = %+v", got.result)
		}
		if presentation := got.result.Presentation; presentation == nil || !slices.Equal(presentation.Lines, []string{"ready"}) || presentation.Elapsed <= 0 {
			t.Fatalf("cancellation presentation = %+v", presentation)
		}
		assertBashChildStopped(t, releasePath, survivedPath)
	case <-time.After(2 * time.Second):
		t.Fatal("bash did not stop after parent cancellation")
	}
}

func TestBashOutputKeepsBoundedTail(t *testing.T) {
	cwd := t.TempDir()
	bashTool := newTestBash(cwd)
	command := `printf 'START-MARKER\n'; i=0; while [ "$i" -lt 7000 ]; do printf 'line-%04d-xxxxxxxx\n' "$i"; i=$((i+1)); done; printf 'END-MARKER\n'`

	result := executeJSON(t, bashTool, map[string]any{"command": command, "network": true})
	if result.IsError {
		t.Fatalf("bash result = %+v", result)
	}
	if len(result.Output) > defaultMaxBytes || countLines(result.Output) > defaultMaxLines {
		t.Fatalf("bash output is not bounded: %d bytes, %d lines", len(result.Output), countLines(result.Output))
	}
	if !utf8.ValidString(result.Output) || !strings.Contains(result.Output, "END-MARKER") || !strings.Contains(result.Output, "[exit status: 0]") {
		t.Fatalf("bounded tail missing metadata/end: prefix=%q suffix=%q", result.Output[:min(len(result.Output), 100)], result.Output[len(result.Output)-min(len(result.Output), 100):])
	}
	if strings.Contains(result.Output, "START-MARKER") {
		t.Fatal("bounded tail retained the beginning of oversized output")
	}
}

func TestBashValidationAndStartFailuresAreRecoverableAndBounded(t *testing.T) {
	cwd := t.TempDir()
	bashTool := newTestBash(cwd)
	t.Setenv("PATH", t.TempDir())

	result, err := bashTool.Execute(context.Background(), testRun(`{"command":"echo no","network":true}`))
	if err != nil || !result.IsError || !strings.Contains(result.Output, "exit status: unavailable") {
		t.Fatalf("start failure = %+v, err = %v", result, err)
	}
	if result.Presentation == nil || result.Presentation.Elapsed <= 0 {
		t.Fatalf("start failure presentation = %+v", result.Presentation)
	}

	regular := newTestBash(cwd)
	for _, test := range []struct {
		name string
		json string
	}{
		{name: "empty command", json: `{"command":""}`},
		{name: "zero wait", json: `{"command":"echo no","wait":0}`},
		{name: "unknown", json: `{"command":"echo no","extra":true}`},
		{name: "wrong type", json: `{"command":3}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, runErr := regular.Execute(context.Background(), testRun(test.json))
			if runErr != nil || !result.IsError {
				t.Fatalf("validation result = %+v err=%v", result, runErr)
			}
		})
	}

	largeField := strings.Repeat("x", defaultMaxBytes*2)
	encoded := fmt.Sprintf(`{"command":"echo no",%q:true}`, largeField)
	result, err = regular.Execute(context.Background(), testRun(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || len(result.Output) > defaultMaxBytes || countLines(result.Output) > defaultMaxLines {
		t.Fatalf("large validation error is not bounded: %+v", result)
	}
}

func assertBashChildStopped(t *testing.T, releasePath, survivedPath string) {
	t.Helper()

	if err := os.WriteFile(releasePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(survivedPath); err == nil {
			t.Fatal("descendant process survived cancellation")
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitForPath(t *testing.T, path string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := os.Stat(path)
		if err == nil {
			return
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
