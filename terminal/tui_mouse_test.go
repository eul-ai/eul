package terminal

import (
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func (terminal *testTerminal) requireCopied(wants ...string) {
	terminal.t.Helper()
	if copied := terminal.copied(); !slices.Equal(copied, wants) {
		terminal.t.Fatalf("copied %q, want %q", copied, wants)
	}
}

func TestReverseSplitsRunsAtCells(t *testing.T) {
	plain, link := textStyle{}, textStyle{link: "https://example.com"}
	row := screenRow{text: "a界e\u0301link", runs: []textRun{{end: 7, style: plain}, {end: 11, style: link}}}

	got := row.reverse(cellRange{start: 1, end: 6})
	want := []textRun{
		{end: 1, style: plain},
		{end: 7, style: textStyle{reversed: true}},
		{end: 9, style: textStyle{link: link.link, reversed: true}},
		{end: 11, style: link},
	}
	if got.text != row.text || !slices.Equal(got.runs, want) {
		t.Fatalf("row = %+v, want runs %+v", got, want)
	}
}

func TestDragHighlightsAndCopiesText(t *testing.T) {
	terminal := newTestTerminal(t, 20, 10, nil)
	terminal.append(session.EntryAssistant, "alpha beta")
	terminal.typeText("draft")

	terminal.mouse(keys.MousePress, 1, 1)
	terminal.mouse(keys.MouseDrag, 5, 1)
	if row := encodeRow(terminal.frame().rows[1]); !strings.Contains(row, ansiReverse+"alpha"+ansiNotReverse) {
		t.Fatalf("selected row = %q", row)
	}
	terminal.requireCopied()

	terminal.mouse(keys.MouseRelease, 5, 1)
	terminal.requireCopied("alpha")
	if row := encodeRow(terminal.frame().rows[1]); strings.Contains(row, ansiReverse) {
		t.Fatalf("selection remains after copy: %q", row)
	}
	terminal.requireInput("draft")
}

func TestDragDoesNotHighlightConversationPadding(t *testing.T) {
	terminal := newTestTerminal(t, 20, 10, nil)
	terminal.append(session.EntryAssistant, "alpha")
	terminal.render()
	terminal.mouse(keys.MousePress, 0, 1)
	terminal.mouse(keys.MouseDrag, 15, 1)
	if row := encodeRow(terminal.frame().rows[1]); !strings.Contains(row, ansiReverse+"alpha"+ansiNotReverse) {
		t.Fatalf("selected row highlights padding: %q", row)
	}
	terminal.mouse(keys.MouseRelease, 15, 1)
	terminal.requireCopied("alpha")
}

func TestDragCopiesConversationSource(t *testing.T) {
	for _, test := range []struct {
		name  string
		width int
		text  string
		drag  [4]int
		want  string
	}{
		{name: "markdown", width: 40, text: "Here is **some** text.\n\n- first **item**\n- second item", drag: [4]int{9, 1, 7, 3}, want: "**some** text.\n\n- first"},
		{name: "backwards", width: 40, text: "alpha beta", drag: [4]int{5, 1, 1, 1}, want: "alpha"},
		{name: "wrapped word", width: 8, text: "abcdefghij", drag: [4]int{0, 1, 7, 2}, want: "abcdefghij"},
		{name: "wrapped spaces", width: 8, text: "abc  def", drag: [4]int{0, 1, 7, 2}, want: "abc  def"},
		{name: "newline", width: 8, text: "abc\ndef", drag: [4]int{0, 1, 7, 2}, want: "abc\ndef"},
		{name: "past the end", width: 20, text: "alpha", drag: [4]int{1, 1, 19, 1}, want: "alpha"},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, test.width, 10, nil)
			terminal.append(session.EntryAssistant, test.text)
			terminal.render()
			terminal.drag(test.drag[0], test.drag[1], test.drag[2], test.drag[3])
			terminal.requireCopied(test.want)
		})
	}
}

func TestDragCopiesAcrossBlocks(t *testing.T) {
	terminal := newTestTerminal(t, 40, 16, nil)
	terminal.append(session.EntryAssistant, "the **first** answer")
	terminal.append(session.EntryInfo, "plain notice")
	terminal.append(session.EntryAssistant, "the **last** answer")
	terminal.render()
	terminal.drag(5, 1, 8, 5)
	terminal.requireCopied("**first** answer\n\nplain notice\n\nthe **last**")
}

func TestDragCopiesShownTextForImageMessages(t *testing.T) {
	terminal := newTestTerminal(t, 40, 10, nil)
	terminal.typeText("see **this** ")
	terminal.pasteImage([]byte("png"))
	terminal.press(keys.Enter)
	terminal.drag(0, 1, 39, 1)
	terminal.requireCopied("see this " + imageAttachmentLabel)
}

func TestDragOutsideConversationCopiesScreen(t *testing.T) {
	terminal := newTestTerminal(t, 40, 10, nil)
	terminal.typeText("a界b\nsecond")
	row := terminal.frame().layout.inputRow - 1
	terminal.drag(3, row, 4, row)
	terminal.drag(2, row, 7, row+1)
	terminal.requireCopied("界", "a界b\n  second")
}

func TestClickDoesNotCopy(t *testing.T) {
	terminal := newTestTerminal(t, 20, 10, nil)
	terminal.append(session.EntryAssistant, "alpha")
	terminal.render()
	terminal.drag(1, 1, 1, 1)
	terminal.mouse(keys.MouseRelease, 4, 1)
	terminal.requireCopied()
}

func TestDragSelectsShownConversation(t *testing.T) {
	terminal := newTestTerminal(t, 20, 10, nil)
	terminal.startTurn()
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "alpha"})
	terminal.deliver(terminal.session.event(agent.Event{Kind: agent.EventAssistantText, Text: "bet"}))
	terminal.mouse(keys.MousePress, 1, 3)
	terminal.deliver(terminal.session.event(agent.Event{Kind: agent.EventAssistantText, Text: "unseen"}))
	terminal.mouse(keys.MouseRelease, 19, 3)
	terminal.requireCopied("alphabet")
}

func TestFullScreenModeEnablesAndDisablesMouseReporting(t *testing.T) {
	for _, sequence := range []string{"\x1b[?1000h", "\x1b[?1002h", "\x1b[?1006h"} {
		if !strings.Contains(enterScreen, sequence) {
			t.Fatalf("enter screen is missing %q", sequence)
		}
	}
	for _, sequence := range []string{"\x1b[?1006l", "\x1b[?1002l", "\x1b[?1000l"} {
		if !strings.Contains(leaveScreen, sequence) {
			t.Fatalf("leave screen is missing %q", sequence)
		}
	}
}
