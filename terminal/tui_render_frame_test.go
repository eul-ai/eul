package terminal

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

func paintsRow(drawn string, row int) bool {
	return strings.Contains(drawn, "\x1b["+strconv.Itoa(row)+";1H")
}

func TestRendererOnlyWritesChangedRows(t *testing.T) {
	terminal := newTestTerminal(t, 40, 8, nil)
	for row := 1; row <= 8; row++ {
		if !paintsRow(terminal.output.String(), row) {
			t.Fatalf("initial frame omits row %d: %q", row, terminal.output.String())
		}
	}
	if unchanged := terminal.drawn(terminal.redraw); unchanged != "" {
		t.Fatalf("unchanged frame = %q", unchanged)
	}

	terminal.startTurn()
	update := terminal.drawn(func() {
		terminal.tickSpinner()
		terminal.render()
	})
	for row := 1; row <= 8; row++ {
		if paintsRow(update, row) != (row == terminal.frame().layout.messageRow) {
			t.Fatalf("spinner update painted the wrong rows: %q", update)
		}
	}
}

func TestRendererUsesScrollRegionForSingleConversationRow(t *testing.T) {
	terminal := newScrollTerminal(t)
	height := terminal.frame().layout.conversationHeight
	region := "\x1b[1;" + strconv.Itoa(height) + "r"

	for _, test := range []struct {
		wheel   keys.MouseKind
		scroll  string
		exposed int
	}{
		{wheel: keys.MouseWheelUp, scroll: ansiScrollDown, exposed: 1},
		{wheel: keys.MouseWheelDown, scroll: ansiScrollUp, exposed: height},
	} {
		drawn := terminal.drawn(func() { terminal.mouse(test.wheel, 0, 0) })
		if !strings.Contains(drawn, region+test.scroll+ansiResetScrollRegion) {
			t.Fatalf("scroll did not shift the terminal region: %q", drawn)
		}
		for row := 1; row <= height; row++ {
			if paintsRow(drawn, row) != (row == test.exposed) {
				t.Fatalf("scroll painted the wrong rows: %q", drawn)
			}
		}
	}
}

func TestRendererDoesNotScrollRegionWhenConversationChanges(t *testing.T) {
	terminal := newScrollTerminal(t)
	drawn := terminal.drawn(func() {
		terminal.append(session.EntryInfo, "dynamic output")
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	})
	if strings.Contains(drawn, ansiScrollUp) || strings.Contains(drawn, ansiScrollDown) {
		t.Fatalf("dynamic conversation update used terminal scrolling: %q", drawn)
	}
}

func TestRendererClearsScreenAfterResize(t *testing.T) {
	terminal := newTestTerminal(t, 20, 8, nil)
	if drawn := terminal.drawn(func() { terminal.resize(21, 8) }); !strings.Contains(drawn, ansiClearScreen) {
		t.Fatalf("resize did not clear the screen: %q", drawn)
	}
}

// newHistoryTerminal shows a conversation long enough that a width change
// leaves the oldest entries out until they are needed.
func newHistoryTerminal(t *testing.T, entries int) *testTerminal {
	t.Helper()
	terminal := newTestTerminal(t, 40, 8, nil)
	for index := range entries {
		terminal.append(session.EntryInfo, fmt.Sprintf("history %03d", index))
	}
	terminal.render()
	if terminal.conversation().firstBlock > 0 {
		t.Fatal("initial conversation is incomplete")
	}
	return terminal
}

func (terminal *testTerminal) conversationRows() []string {
	return terminal.rowsAt(1, terminal.frame().layout.conversationHeight)
}

func TestRendererLimitsHistoryAfterWidthResize(t *testing.T) {
	terminal := newHistoryTerminal(t, 300)
	full := terminal.conversationRows()
	terminal.resize(30, 8)
	view := terminal.conversation()
	if view.firstBlock == 0 || len(view.rows) < view.height+resizeHistoryRows {
		t.Fatalf("first block=%d rows=%d", view.firstBlock, len(view.rows))
	}
	if rows := terminal.conversationRows(); !slices.Equal(rows, full) {
		t.Fatalf("resized viewport = %q, want %q", rows, full)
	}
	first, last := view.rows[1].screen.text, view.rows[len(view.rows)-1].screen.text
	if strings.Contains(first, "history 000") || !strings.Contains(last, "history 299") {
		t.Fatalf("resized conversation cached the wrong history: %q to %q", first, last)
	}
}

func TestRendererLoadsTruncatedHistoryWhenScrollingPastTop(t *testing.T) {
	terminal := newHistoryTerminal(t, 300)
	terminal.resize(30, 8)
	for terminal.frame().conversationTop > 1 {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	top := slices.Clone(terminal.conversationRows())
	if terminal.conversation().firstBlock == 0 {
		t.Fatal("history was loaded before it was needed")
	}

	terminal.mouse(keys.MouseWheelUp, 0, 0)
	if terminal.conversation().firstBlock > 0 {
		t.Fatal("scrolling past the top did not load the history")
	}
	if rows := terminal.conversationRows(); !slices.Equal(rows[1:], top[:len(top)-1]) {
		t.Fatalf("viewport moved while loading history: %q, want %q shifted by one row", rows, top)
	}
	terminal.requireFreshConversation()
}

func TestRendererPreservesViewportWhenHeightExtendsHistory(t *testing.T) {
	terminal := newHistoryTerminal(t, 400)
	terminal.resize(30, 8)
	for range 100 {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	top, rows := terminal.conversationRows()[0], len(terminal.conversation().rows)
	terminal.resize(30, 100)
	if extended := len(terminal.conversation().rows); extended <= rows {
		t.Fatalf("height resize kept %d of %d rows", extended, rows)
	}
	if got := terminal.conversationRows()[0]; got != top {
		t.Fatalf("height resize moved viewport from %q to %q", top, got)
	}
}

func TestRendererReflowsFullHistoryWhenScrolled(t *testing.T) {
	terminal := newHistoryTerminal(t, 300)
	terminal.resize(35, 8)
	for range 20 {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	rows := slices.Clone(terminal.conversationRows())
	terminal.resize(30, 8)
	if terminal.conversation().firstBlock > 0 {
		t.Fatal("scrolled conversation was truncated")
	}
	if got := terminal.conversationRows(); !slices.Equal(got, rows) {
		t.Fatalf("viewport moved from %q to %q", rows, got)
	}
}

func TestLoadingHistoryKeepsPlaceBetweenToolsAndText(t *testing.T) {
	terminal := newTestTerminal(t, 40, 8, nil)
	for index := range 200 {
		terminal.append(session.EntryAssistant, fmt.Sprintf("answer %03d", index))
		for range 1 + index%3 {
			terminal.finishTool("read", agent.ToolPresentation{Arguments: fmt.Sprintf("file-%03d.go", index)}, false)
		}
	}
	terminal.resize(30, 8)
	for terminal.frame().conversationTop > 1 {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	top := slices.Clone(terminal.conversationRows())
	if terminal.conversation().firstBlock == 0 {
		t.Fatal("history was loaded before it was needed")
	}

	terminal.mouse(keys.MouseWheelUp, 0, 0)
	if rows := terminal.conversationRows(); terminal.conversation().firstBlock > 0 || !slices.Equal(rows[1:], top[:len(top)-1]) {
		t.Fatalf("viewport moved while loading history: %q, want %q shifted by one row", rows, top)
	}
	terminal.requireFreshConversation()
}

func TestScreenHandlesTinyDimensions(t *testing.T) {
	for size := 1; size <= 4; size++ {
		terminal := newTestTerminal(t, size, size, nil)
		terminal.append(session.EntryAssistant, "界")
		terminal.render()
		if rows := len(terminal.frame().rows); rows != size || terminal.output.Len() == 0 {
			t.Fatalf("%dx%d drew %d rows", size, size, rows)
		}
	}
}

func TestCellWidthHandlesCombiningAndWideRunes(t *testing.T) {
	if got := text.Width("e\u0301界"); got != 3 {
		t.Fatalf("text.Width() = %d", got)
	}
	if got := text.Truncate("ab界cd", 4, false); got != "ab界" {
		t.Fatalf("text.Truncate() = %q", got)
	}
}
