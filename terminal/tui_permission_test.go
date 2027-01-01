package terminal

import (
	"errors"
	"fmt"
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
	if want := []bool{true, true}; !slices.Equal(terminal.session.decisions, want) {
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
		want bool
	}{
		{name: "allow", keys: []keys.Event{text("a")}, want: true},
		{name: "deny", keys: []keys.Event{text("d")}, want: false},
		{name: "enter", keys: []keys.Event{code(keys.Enter)}, want: true},
		{name: "ignored text", keys: []keys.Event{text("x"), code(keys.Enter)}, want: true},
		{name: "escape", keys: []keys.Event{code(keys.Escape)}, want: false},
		{name: "down", keys: []keys.Event{code(keys.Down), code(keys.Enter)}, want: false},
		{name: "up", keys: []keys.Event{code(keys.Down), code(keys.Up), code(keys.Enter)}, want: true},
		{name: "up wraps", keys: []keys.Event{code(keys.Up), code(keys.Enter)}, want: false},
		{name: "tab wraps", keys: []keys.Event{code(keys.Tab), code(keys.Tab), code(keys.Enter)}, want: true},
		{name: "shift tab wraps", keys: []keys.Event{code(keys.ShiftTab), code(keys.Enter)}, want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, nil)
			terminal.startTurn()
			terminal.typeText("queued steering")
			terminal.requestNetwork("git push")
			for _, key := range test.keys {
				terminal.send(key)
			}
			if !slices.Equal(terminal.session.decisions, []bool{test.want}) {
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
	if !slices.Equal(terminal.session.decisions, []bool{false}) {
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
		press := func(want ...bool) {
			t.Helper()
			if _, err := terminal.key(enter); err != nil || !slices.Equal(terminal.session.decisions, want) {
				t.Fatalf("decisions = %v, want %v, error = %v", terminal.session.decisions, want, err)
			}
		}
		terminal.requestNetwork("git push", "ssh host")
		press()
		time.Sleep(permissionPause)
		press(true)
		press(true)
		time.Sleep(permissionPause)
		press(true, true)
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
			terminal.requireScreen("Allow")
		}
		if height >= 5 {
			terminal.requireScreen("git push origin main")
		}
		if height >= 8 {
			terminal.requireScreen("Needs network access", "Allow", "Deny")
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
	terminal.requireScreen(" ~/.config/app.json", "change files in ~/.config, /home/username")
}

func TestPermissionShowsFoldersBeforeLongCommand(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: strings.Repeat("command ", 200), Network: true, Write: []string{"/first", "/second"}})
	terminal.requireScreen("/first", "/second", "command", "network access")
}

func TestManyPermissionFoldersScroll(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	folders := make([]string, 60)
	for index := range folders {
		folders[index] = fmt.Sprintf("/folder-%02d", index)
	}
	terminal.requestAccess(sandbox.AccessRequest{Subject: "first\nsecond\nthird", Write: folders})
	terminal.requireScreen("first", folders[0], "more lines")

	unwrapped := func() string { return strings.Join(strings.Fields(terminal.screen()), "") }
	seen := unwrapped()
	for range folders {
		terminal.press(keys.PageDown)
		seen += unwrapped()
	}
	for _, want := range append(folders, "second", "third") {
		if !strings.Contains(seen, want) {
			t.Fatalf("%q was never visible", want)
		}
	}
	terminal.requireScreen("third", folders[len(folders)-1], "Allow", "Deny")

	for range folders {
		terminal.press(keys.PageUp)
	}
	terminal.requireScreen("first", folders[0])
}

func TestUnsandboxedPermissionWarns(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	terminal.requestAccess(sandbox.AccessRequest{Subject: "docker ps", Unsandboxed: true})
	terminal.requireScreen("docker ps", "without the sandbox", "Allow", "Deny")
}

func TestPermissionShowsReviewBeforeLongCommand(t *testing.T) {
	terminal := newTestTerminal(t, 72, 14, nil)
	access := sandbox.AccessRequest{Subject: strings.Repeat("command ", 200), Network: true}
	terminal.receive(terminal.session.request(&session.PermissionRequest{AccessRequest: access, ReviewReason: "uploads private keys"}))
	terminal.requireScreen("uploads private keys", "command")
}
