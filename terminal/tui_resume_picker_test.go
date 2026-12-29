package terminal

import (
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestResumePickerReturnsSelection(t *testing.T) {
	const (
		oldID = "0123456789abcdef0123456789abcdef"
		newID = "fedcba9876543210fedcba9876543210"
	)
	now := time.Now()
	terminal := newTestTerminal(t, 112, 24, &fakeSession{summaries: []session.Summary{
		{ID: newID, Description: "new prompt", UpdatedAt: now, Active: true},
		{ID: oldID, Description: "old prompt", UpdatedAt: now.Add(-time.Hour)},
	}})
	terminal.submit("/resume")
	picker := terminal.pickerRows()
	if len(picker) != 2 || !strings.HasPrefix(picker[0], "› new prompt") || !strings.Contains(picker[0], newID) || !strings.Contains(picker[1], oldID) {
		t.Fatalf("picker = %q", picker)
	}

	terminal.resize(60, 24)
	if narrow := terminal.pickerRows(); !strings.HasPrefix(narrow[0], "› new prompt") || !strings.HasSuffix(narrow[0], "interrupted") {
		t.Fatalf("narrow picker = %q", narrow)
	}

	terminal.typeText("ignored")
	terminal.requireInput("")
	terminal.press(keys.Down)
	exit, err := terminal.key(keys.Event{Code: keys.Enter})
	if err != nil || !exit || terminal.controller.outcome != (RunOutcome{Action: RunResumeSession, SessionID: oldID}) {
		t.Fatalf("exit=%t outcome=%+v error=%v", exit, terminal.controller.outcome, err)
	}
}

func TestResumePickerWithoutSessions(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.submit("/resume")
	if picker := terminal.pickerRows(); len(picker) != 1 {
		t.Fatalf("picker = %q", picker)
	}
	terminal.press(keys.Up, keys.Enter, keys.Escape)
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}
}
