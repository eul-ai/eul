package terminal

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestPermissionsAreAnsweredInOrder(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.requestNetwork("git push", "ssh host")
	terminal.requireScreen("git push", "1 of 2")
	terminal.requireReady()

	terminal.press(keys.Down)
	terminal.typeText("a")
	terminal.requireScreen("ssh host")
	if strings.Contains(terminal.screen(), " of 2") {
		t.Fatalf("screen = %s", terminal.screen())
	}

	terminal.press(keys.Enter)
	if want := []session.PermissionDecision{session.PermissionAllowOnce, session.PermissionAllowOnce}; !slices.Equal(terminal.session.decisions, want) {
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
		{name: "enter", keys: []keys.Event{code(keys.Enter)}, want: session.PermissionAllowOnce},
		{name: "ignored text", keys: []keys.Event{text("x"), code(keys.Enter)}, want: session.PermissionAllowOnce},
		{name: "escape", keys: []keys.Event{code(keys.Escape)}, want: session.PermissionDenyOnce},
		{name: "down", keys: []keys.Event{code(keys.Down), code(keys.Enter)}, want: session.PermissionAllowSession},
		{name: "up", keys: []keys.Event{code(keys.Down), code(keys.Down), code(keys.Up), code(keys.Enter)}, want: session.PermissionAllowSession},
		{name: "up wraps", keys: []keys.Event{code(keys.Up), code(keys.Enter)}, want: session.PermissionDenyOnce},
		{name: "tab wraps", keys: []keys.Event{code(keys.Tab), code(keys.Tab), code(keys.Tab), code(keys.Enter)}, want: session.PermissionAllowOnce},
		{name: "shift tab wraps", keys: []keys.Event{code(keys.ShiftTab), code(keys.Enter)}, want: session.PermissionDenyOnce},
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
	terminal.requireScreen("git push")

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
	terminal.requireScreen("git push")

	terminal.typeText("a")
	terminal.requireReady()
}

func TestKeysMeantForInputDoNotDecide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		terminal := newTestTerminal(t, 80, 24, nil)
		enter := keys.Event{Code: keys.Enter}
		press := func(want ...session.PermissionDecision) {
			t.Helper()
			if _, err := terminal.key(enter); err != nil || !slices.Equal(terminal.session.decisions, want) {
				t.Fatalf("decisions = %v, want %v, error = %v", terminal.session.decisions, want, err)
			}
		}
		terminal.requestNetwork("git push", "ssh host")
		press()
		time.Sleep(permissionPause)
		press(session.PermissionAllowOnce)
		press(session.PermissionAllowOnce)
		time.Sleep(permissionPause)
		press(session.PermissionAllowOnce, session.PermissionAllowOnce)
	})
}

func TestLongPermissionCommandScrolls(t *testing.T) {
	terminal := newTestTerminal(t, 40, 14, nil)
	words := make([]string, 60)
	for index := range words {
		words[index] = "word" + string(rune('A'+index/26)) + string(rune('a'+index%26))
	}
	terminal.requestNetwork(strings.Join(words, "\n"))
	terminal.requireScreen(words[0], "more lines")

	seen := terminal.screen()
	for range words {
		terminal.press(keys.PageDown)
		seen += terminal.screen()
	}
	for _, word := range words {
		if !strings.Contains(seen, word) {
			t.Fatalf("%q was never visible", word)
		}
	}
	terminal.requireScreen(words[len(words)-1])
	if strings.Contains(terminal.screen(), "more lines") {
		t.Fatalf("screen = %s", terminal.screen())
	}

	for range words {
		terminal.press(keys.PageUp)
	}
	terminal.requireScreen(words[0], "more lines")
}

func TestPermissionFitsEveryHeight(t *testing.T) {
	for height := 1; height <= 24; height++ {
		terminal := newTestTerminal(t, 72, height, nil)
		terminal.requestNetwork("git push origin main")
		if height >= 2 {
			terminal.requireScreen("Allow once")
		}
		if height >= 5 {
			terminal.requireScreen("git push origin main")
		}
		if height >= 8 {
			terminal.requireScreen("Needs network access", "Allow network access for this session", "Deny")
		}
		if rows := len(terminal.frame().rows); rows != height {
			t.Fatalf("height %d drew %d rows", height, rows)
		}
	}
}

func TestPermissionShortensHome(t *testing.T) {
	t.Setenv("HOME", "/home/user")
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: "/home/user/.config/app.json", Write: []string{"/home/user/.config", "/home/username"}})
	terminal.requireScreen(" ~/.config/app.json", "changes in ~/.config, /home/username for this session")
}

func TestSessionPermissionStaysClearInNarrowWindow(t *testing.T) {
	terminal := newTestTerminal(t, 40, 24, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: "make", Write: []string{"/opt/a-rather-long-name\nfor-a-folder"}})
	terminal.requireScreen("Allow for this session")
	terminal.typeText("s")
	if want := []session.PermissionDecision{session.PermissionAllowSession}; !slices.Equal(terminal.session.decisions, want) {
		t.Fatalf("decisions = %v, want %v", terminal.session.decisions, want)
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
	terminal.requireScreen("docker ps", "without the sandbox", "Allow once")
	if strings.Contains(terminal.screen(), "session") {
		t.Fatalf("screen = %s", terminal.screen())
	}

	terminal.typeText("s")
	if len(terminal.session.decisions) != 0 {
		t.Fatalf("decisions = %v", terminal.session.decisions)
	}
	terminal.press(keys.Down, keys.Enter)
	if want := []session.PermissionDecision{session.PermissionDenyOnce}; !slices.Equal(terminal.session.decisions, want) {
		t.Fatalf("decisions = %v, want %v", terminal.session.decisions, want)
	}
}

func TestPermissionShowsReviewBeforeLongCommand(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	access := sandbox.AccessRequest{Subject: strings.Repeat("command ", 200), Network: true}
	terminal.receive(terminal.session.request(&session.PermissionRequest{AccessRequest: access, ReviewReason: "uploads private keys"}))
	terminal.requireScreen("uploads private keys", "command")
}
