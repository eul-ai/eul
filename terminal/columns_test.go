package terminal

import (
	"errors"
	"strings"
	"testing"

	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

func TestContentStartsAtTheLeft(t *testing.T) {
	for _, test := range []struct {
		width   int
		label   string
		column  int
		content int
	}{
		{width: 112, column: 1, content: 110},
		{width: 112, label: "bash", column: 6, content: 105},
		{width: 5, label: "bash", column: 4, content: 1},
		{width: 1, label: "bash", column: 0, content: 1},
	} {
		column := contentColumn(test.width, test.label)
		if content := contentWidth(test.width, column); column != test.column || content != test.content {
			t.Errorf("width %d label %q: column = %d, content = %d", test.width, test.label, column, content)
		}
	}
}

func TestLineFillsScreenAroundItsContent(t *testing.T) {
	for _, width := range []int{1, 2, 5, 12, 20, 60, 112} {
		for _, content := range []string{"", "short", strings.Repeat("too long ", 20)} {
			for _, behind := range []bool{false, true} {
				line := styledLine{
					label:         text.Span{Text: "a label that is too long"},
					column:        contentColumn(width, "bash"),
					text:          content,
					details:       []text.Span{{Text: "3.4s"}},
					detailsBehind: behind,
				}
				if row := line.fit(width); text.Width(row.text) != width {
					t.Errorf("row at width %d is %d wide: %q", width, text.Width(row.text), row.text)
				}
			}
		}
	}
}

func TestRuleFillsRowAfterMessage(t *testing.T) {
	for _, width := range []int{1, 4, 20, 112} {
		for _, message := range []string{"", "update failed", strings.Repeat("too long ", 20)} {
			row := inputRule(styledLine{column: contentColumn(width, ""), spans: []text.Span{{Text: message}}}, width)
			if text.Width(row.text) != width {
				t.Errorf("rule at width %d is %d wide: %q", width, text.Width(row.text), row.text)
			}
			if message == "" && row.text != strings.Repeat("─", width) {
				t.Errorf("rule at width %d = %q", width, row.text)
			}
		}
	}

	row := inputRule(styledLine{column: 1, spans: []text.Span{{Text: "update failed"}}}, 20)
	if row.text != " update failed ─────" {
		t.Fatalf("rule = %q", row.text)
	}
	if first, last := row.runs[0].style.foreground, row.runs[len(row.runs)-1].style.foreground; first == last {
		t.Fatalf("rule has one color: %+v", row.runs)
	}
}

func TestRulesEncloseInputAndPicker(t *testing.T) {
	terminal := newTestTerminal(t, 40, 24, nil)
	rule := strings.Repeat("─", 40)
	requireRules := func() {
		t.Helper()
		layout := terminal.frame().layout
		if above, below := terminal.rowsAt(layout.messageRow, 1)[0], terminal.rowsAt(layout.statusRow-1, 1)[0]; above != rule || below != rule {
			t.Fatalf("rules = %q and %q\n%s", above, below, terminal.screen())
		}
		if want := layout.inputRow + layout.inputHeight + layout.pickerHeight; layout.statusRow-1 != want {
			t.Fatalf("lower rule is at row %d, want %d", layout.statusRow-1, want)
		}
	}

	terminal.render()
	requireRules()
	terminal.typeText("/")
	if len(terminal.pickerRows()) == 0 {
		t.Fatal("picker is closed")
	}
	requireRules()
}

func TestBlankRowSeparatesInputFromContentAbove(t *testing.T) {
	for _, test := range []struct {
		name   string
		height int
		jobs   int
		blank  int
	}{
		{name: "conversation", height: 24, blank: 1},
		{name: "jobs", height: 24, jobs: 3, blank: 1},
		{name: "small", height: 7},
		{name: "small with jobs", height: 9, jobs: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			layout := calculateLayout(test.height, 1, 0, test.jobs)
			if blank := layout.messageRow - 1 - layout.conversationHeight - layout.jobHeight; blank != test.blank || layout.jobHeight != test.jobs {
				t.Fatalf("layout = %+v, blank rows = %d, want %d", layout, blank, test.blank)
			}
		})
	}
}

func TestInputErrorDoesNotHideRunningTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 12, &fakeSession{thinkingErr: errors.New("update failed")})
	terminal.startTurn()
	terminal.press(keys.ShiftTab)
	terminal.requireMessage("update failed")
	terminal.requireActivity("thinking")
	terminal.requireScreen("thinking ── update failed ──")
}
