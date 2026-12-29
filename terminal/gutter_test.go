package terminal

import (
	"errors"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

func TestGutterClosesOnNarrowScreens(t *testing.T) {
	for _, test := range []struct {
		width   int
		label   string
		column  int
		content int
	}{
		{width: 112, column: 14, content: 96},
		{width: 112, label: "you", column: 14, content: 96},
		{width: 60, label: "you", column: 14, content: 44},
		{width: 59, column: 1, content: 57},
		{width: 59, label: "you", column: 5, content: 53},
		{width: 4, label: "you", column: 3, content: 1},
		{width: 1, label: "you", column: 0, content: 1},
	} {
		column := contentColumn(test.width, test.label)
		if content := contentWidth(test.width, column); column != test.column || content != test.content {
			t.Errorf("width %d label %q: column = %d, content = %d", test.width, test.label, column, content)
		}
	}
}

func TestLineFillsScreenAroundItsContent(t *testing.T) {
	for _, width := range []int{1, 2, 5, 20, 59, 60, 112} {
		line := styledLine{
			label:   text.Span{Text: "a label that is too long"},
			column:  contentColumn(width, "bash"),
			text:    "content that does not fit on any of the narrow screens, and that is long enough for the wide ones too",
			details: []text.Span{{Text: "3.4s"}},
		}
		if row := line.fit(width); text.Width(row.text) != width {
			t.Errorf("row at width %d is %d wide: %q", width, text.Width(row.text), row.text)
		}
	}
}

func TestTypedTextStaysInPlaceWhileActivityChanges(t *testing.T) {
	for _, width := range []int{112, 40} {
		terminal := newTestTerminal(t, width, 12, nil)
		terminal.typeText("draft")
		column := terminal.frame().cursorColumn
		if column != contentColumn(width, "you")+len("draft")+1 {
			t.Fatalf("cursor column = %d", column)
		}
		terminal.press(keys.CtrlC)
		terminal.startTurn()
		terminal.typeText("draft")
		for _, event := range []agent.Event{
			{Kind: agent.EventAssistantText, Text: "answer"},
			{Kind: agent.EventToolStart, Call: agent.ToolCall{ID: "call", Name: "launch_subagents"}},
			{Kind: agent.EventGenerationRetry, Attempt: 2},
		} {
			terminal.events(event)
			if terminal.frame().cursorColumn != column {
				t.Fatalf("cursor moved from %d to %d at width %d", column, terminal.frame().cursorColumn, width)
			}
		}
		terminal.requireMessage("attempt 2")
	}
}

func TestInputErrorDoesNotHideRunningTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 12, &fakeSession{thinkingErr: errors.New("update failed")})
	terminal.startTurn()
	terminal.press(keys.ShiftTab)
	terminal.requireMessage("update failed")
	terminal.requireLabel("thinking")
}
