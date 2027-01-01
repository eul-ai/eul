package terminal

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

const permissionLabel = "allow?"

func TestPermissionsAreAnsweredInOrder(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.requestNetwork("git push", "ssh host")
	terminal.requireScreen("git push", "1 of 2")
	terminal.requireReady()

	terminal.press(keys.Right, keys.Right)
	terminal.typeText("a")
	terminal.requireScreen("ssh host")
	if strings.Contains(terminal.screen(), " of 2") {
		t.Fatalf("screen = %s", terminal.screen())
	}

	terminal.press(keys.Enter)
	if want := []session.PermissionDecision{session.PermissionAllowOnce, session.PermissionDenyOnce}; !slices.Equal(terminal.session.decisions, want) {
		t.Fatalf("decisions = %v, want %v", terminal.session.decisions, want)
	}
	terminal.requireActivity("thinking")
}

func TestPermissionKeysDecide(t *testing.T) {
	text := func(value string) keys.Event { return keys.Event{Code: keys.Text, Text: value} }
	code := func(value keys.Code) keys.Event { return keys.Event{Code: value} }
	for _, test := range []struct {
		name string
		keys []keys.Event
		want session.PermissionDecision
	}{
		{name: "allow", keys: []keys.Event{text("a")}, want: session.PermissionAllowOnce},
		{name: "allow session", keys: []keys.Event{text("S")}, want: session.PermissionAllowSession},
		{name: "deny", keys: []keys.Event{text("d")}, want: session.PermissionDenyOnce},
		{name: "ignored text", keys: []keys.Event{text("x"), code(keys.Enter)}, want: session.PermissionDenyOnce},
		{name: "escape", keys: []keys.Event{code(keys.Right), code(keys.Escape)}, want: session.PermissionDenyOnce},
		{name: "right", keys: []keys.Event{code(keys.Right), code(keys.Enter)}, want: session.PermissionAllowOnce},
		{name: "right end", keys: []keys.Event{code(keys.Right), code(keys.Right), code(keys.Right), code(keys.Enter)}, want: session.PermissionAllowSession},
		{name: "left", keys: []keys.Event{code(keys.Right), code(keys.Right), code(keys.Left), code(keys.Enter)}, want: session.PermissionAllowOnce},
		{name: "left end", keys: []keys.Event{code(keys.Left), code(keys.Enter)}, want: session.PermissionDenyOnce},
		{name: "tab wraps", keys: []keys.Event{code(keys.Tab), code(keys.Tab), code(keys.Tab), code(keys.Enter)}, want: session.PermissionDenyOnce},
		{name: "shift tab wraps", keys: []keys.Event{code(keys.ShiftTab), code(keys.Enter)}, want: session.PermissionAllowSession},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, nil)
			terminal.startTurn()
			terminal.typeText("queued steering")
			terminal.requestNetwork("git push")
			for _, key := range test.keys {
				terminal.send(key)
			}
			if !slices.Equal(terminal.session.decisions, []session.PermissionDecision{test.want}) {
				t.Fatalf("decisions = %v, want %v", terminal.session.decisions, test.want)
			}
			terminal.requireInput("queued steering")
		})
	}
}

func TestCancelingTurnDropsPermissions(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.requestNetwork("git push")
	terminal.press(keys.CtrlC)
	if !terminal.session.interrupted || len(terminal.session.decisions) != 0 {
		t.Fatalf("interrupted=%t decisions=%v", terminal.session.interrupted, terminal.session.decisions)
	}
	terminal.requireActivity("canceling")
}

func TestPermissionWhileIdleKeepsActivity(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{thinkingErr: errors.New("update failed")})
	terminal.press(keys.ShiftTab)
	terminal.requestNetwork("git push")
	terminal.requireScreen(permissionLabel)

	terminal.press(keys.CtrlC)
	if !slices.Equal(terminal.session.decisions, []session.PermissionDecision{session.PermissionDenyOnce}) {
		t.Fatalf("decisions = %v", terminal.session.decisions)
	}
	terminal.requireMessage("update failed")
}

func TestPermissionOutlivesTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.requestNetwork("git push")
	terminal.receive(terminal.session.settle(nil))
	terminal.requireScreen(permissionLabel)

	terminal.typeText("a")
	terminal.requireReady()
}

func TestLongPermissionCommandScrolls(t *testing.T) {
	terminal := newTestTerminal(t, 40, 14, nil)
	words := make([]string, 60)
	for index := range words {
		words[index] = "word" + string(rune('A'+index/26)) + string(rune('a'+index%26))
	}
	const end = "∎"
	terminal.requestNetwork(strings.Join(words, " ") + end)
	terminal.requireScreen("wordAa", "lines 1–")

	terminal.press(keys.Down)
	terminal.requireScreen("lines 2–")
	terminal.press(keys.PageDown, keys.PageDown, keys.PageDown, keys.PageDown, keys.PageDown, keys.PageDown)
	terminal.requireScreen(end)
	terminal.press(keys.PageUp, keys.PageUp, keys.PageUp, keys.PageUp, keys.PageUp, keys.PageUp, keys.Up)
	terminal.requireScreen("wordAa", "lines 1–")
}

func TestPermissionFitsEveryHeight(t *testing.T) {
	for height := 1; height <= 24; height++ {
		terminal := newTestTerminal(t, 72, height, nil)
		terminal.requestNetwork("git push origin main")
		if height >= 2 {
			terminal.requireScreen("[d]eny once", "[a]llow once", "allow for [s]ession")
		}
		if height >= 5 {
			terminal.requireScreen("git push origin main")
		}
		if height >= 12 {
			terminal.requireScreen("network access", "git push origin main", "for the session")
		}
		if rows := len(terminal.frame().rows); rows != height {
			t.Fatalf("height %d drew %d rows", height, rows)
		}
	}
}

func TestPermissionShowsFoldersBeforeLongCommand(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: strings.Repeat("command ", 200), Network: true, Write: []string{"/first", "/second"}})
	terminal.requireScreen("/first", "/second", "command", "network access")
}

func TestUnsandboxedPermissionCannotBeAllowedForSession(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: "docker ps", Unsandboxed: true})
	terminal.requireScreen("docker ps", "outside the sandbox", "[a]llow once")
	if strings.Contains(terminal.screen(), "[s]ession") {
		t.Fatalf("screen = %s", terminal.screen())
	}

	terminal.typeText("s")
	if len(terminal.session.decisions) != 0 {
		t.Fatalf("decisions = %v", terminal.session.decisions)
	}
	terminal.press(keys.Right, keys.Right, keys.Enter)
	if want := []session.PermissionDecision{session.PermissionAllowOnce}; !slices.Equal(terminal.session.decisions, want) {
		t.Fatalf("decisions = %v, want %v", terminal.session.decisions, want)
	}
}

func TestPermissionShowsReviewBeforeLongCommand(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	access := sandbox.AccessRequest{Subject: strings.Repeat("command ", 200), Network: true}
	terminal.receive(terminal.session.request(&session.PermissionRequest{AccessRequest: access, ReviewReason: "uploads private keys"}))
	terminal.requireScreen("uploads private keys", "command")
}
