package terminal

import (
	"slices"
	"strings"
	"testing"
	"time"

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

func TestHoverChangesOnlyTheMousePointer(t *testing.T) {
	terminal := newTestTerminal(t, 40, 10, nil)
	terminal.controller.openURL = func(string) error {
		t.Fatal("hover opened a link")
		return nil
	}
	terminal.append(session.EntryAssistant, "[docs](https://example.com) next")
	terminal.render()

	for _, test := range []struct {
		column int
		want   string
	}{
		{0, ""},
		{1, "\x1b]22;pointer\x1b\\"},
		{4, ""},
		{5, "\x1b]22;\x1b\\"},
		{6, ""},
	} {
		terminal.output.Reset()
		move := keys.Mouse{Kind: keys.MouseMove, Column: test.column, Row: 1}
		exit, err := terminal.controller.handleKey(t.Context(), keys.Event{Code: keys.MouseInput, Mouse: move})
		if err != nil || exit || terminal.controller.dirty {
			t.Fatalf("move to column %d: exit=%t dirty=%t error=%v", test.column, exit, terminal.controller.dirty, err)
		}
		if got := terminal.output.String(); got != test.want {
			t.Fatalf("column %d: output = %q, want %q", test.column, got, test.want)
		}
	}
}

func TestPointerFollowsLinksWhenScrolling(t *testing.T) {
	terminal := newScrollTerminal(t)
	terminal.controller.openURL = func(string) error { return nil }
	terminal.append(session.EntryAssistant, "[docs](https://example.com)")
	terminal.render()
	row := terminal.frame().layout.conversationHeight - 1
	terminal.mouse(keys.MouseMove, 1, row)

	up := terminal.drawn(func() { terminal.mouse(keys.MouseWheelUp, 1, row) })
	if !strings.Contains(up, resetPointer) {
		t.Fatalf("scrolling off link did not reset pointer: %q", up)
	}
	down := terminal.drawn(func() { terminal.mouse(keys.MouseWheelDown, 1, row) })
	if !strings.Contains(down, linkPointer) {
		t.Fatalf("scrolling onto link did not set pointer: %q", down)
	}
}

func TestClickLinkOpensButDragCopies(t *testing.T) {
	terminal := newTestTerminal(t, 40, 10, nil)
	const url = "https://example.com/docs"
	var opened []string
	terminal.controller.openURL = func(link string) error {
		opened = append(opened, link)
		return nil
	}
	terminal.append(session.EntryAssistant, "[docs界]("+url+") next")
	terminal.render()

	terminal.mouse(keys.MousePress, 6, 1)
	terminal.mouse(keys.MouseRelease, 6, 1)
	terminal.requireCopied()
	terminal.mouse(keys.MousePress, 1, 1)
	terminal.mouse(keys.MouseDrag, 4, 1)
	terminal.mouse(keys.MouseRelease, 4, 1)
	terminal.requireCopied("docs")
	if !slices.Equal(opened, []string{url}) {
		t.Fatalf("opened %q", opened)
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

func TestDragCopiesShownText(t *testing.T) {
	for _, test := range []struct {
		name  string
		width int
		text  string
		drag  [4]int
		want  string
	}{
		{name: "markdown", width: 40, text: "Here is **some** text.\n\n- first **item**\n- second item", drag: [4]int{9, 1, 7, 3}, want: "some text.\n\n- first"},
		{name: "code", width: 40, text: "Run `go vet`:\n```sh\ngo test\n```", drag: [4]int{0, 1, 39, 2}, want: "Run go vet:\ngo test"},
		{name: "wrapped list item", width: 16, text: "- first item wraps\n- second", drag: [4]int{0, 1, 15, 3}, want: "- first item wraps\n- second"},
		{name: "within wrapped list item", width: 16, text: "- first item wraps", drag: [4]int{0, 2, 15, 2}, want: "wraps"},
		{name: "wrapped quote", width: 16, text: "> first quote wraps\n>\n> end", drag: [4]int{0, 1, 15, 4}, want: "first quote wraps\n\nend"},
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

func TestOnlyAnswersAreSpacedEvenly(t *testing.T) {
	terminal := newTestTerminal(t, 40, 24, nil)
	terminal.append(session.EntryUser, "one\n\n\ntwo")
	terminal.append(session.EntryAssistant, "\nIntro\n## Features\nFast\n\n\n\nSmall\n\n")
	terminal.finishTool("read", agent.ToolPresentation{Arguments: "a.go"}, false)
	terminal.requireRows(" one", "", "", " two", "", " Intro", "", " Features", "", " Fast", "", " Small", "")
}

func TestDragCopiesAcrossBlocks(t *testing.T) {
	terminal := newTestTerminal(t, 40, 16, nil)
	terminal.append(session.EntryAssistant, "the **first** answer")
	terminal.append(session.EntryInfo, "plain notice")
	terminal.append(session.EntryAssistant, "the **last** answer")
	terminal.render()
	terminal.drag(5, 1, 8, 5)
	terminal.requireCopied("first answer\n\nplain notice\n\nthe last")
}

func TestDragCopiesContentWithoutLabelsAndDetails(t *testing.T) {
	for _, width := range []int{112, 50} {
		terminal := newTestTerminal(t, width, 30, nil)
		terminal.append(session.EntryUser, "please **fix** it")
		terminal.finishTool("edit", agent.ToolPresentation{Arguments: "client/retry.go", Diff: []agent.ToolDiffLine{
			{Kind: agent.ToolDiffLineContext, OldLine: 41, NewLine: 41, Text: "func retry() {"},
			{Kind: agent.ToolDiffLineAdded, NewLine: 42, Text: "\treturn"},
		}}, false)
		terminal.finishTool("bash", agent.ToolPresentation{Arguments: "go test ./...", Lines: []string{"FAIL"}, Outcome: "exit status: 1", Elapsed: time.Second}, true)
		terminal.append(session.EntryAssistant, "It is **fixed**.")
		terminal.render()

		last := terminal.frame().layout.conversationHeight - 1
		terminal.drag(0, 0, width-1, last)
		copied := terminal.copied()
		want := "please fix it\n\nclient/retry.go\nfunc retry() {\n    return\ngo test ./...\nFAIL\n\nIt is fixed."
		if len(copied) != 1 || strings.Trim(copied[0], "\n") != want {
			t.Fatalf("at width %d copied %q, want %q", width, copied, want)
		}
	}
}

func TestDragFromEdgeCopiesWrappedAnswer(t *testing.T) {
	answer := strings.Repeat("alpha **beta** ", 20) + "end"
	for _, width := range []int{80, 40} {
		terminal := newTestTerminal(t, width, 30, nil)
		terminal.append(session.EntryAssistant, answer)
		terminal.render()
		rows := len(terminal.conversation().blocks[0].rows)
		if rows < 2 {
			t.Fatalf("answer did not wrap at width %d", width)
		}
		terminal.drag(0, 1, width-1, rows)
		terminal.requireCopied(strings.ReplaceAll(answer, "**", ""))
	}
}

func TestDragHighlightsOnlyContent(t *testing.T) {
	terminal := newTestTerminal(t, 80, 12, nil)
	terminal.finishTool("bash", agent.ToolPresentation{Arguments: "go vet", Elapsed: time.Second}, false)
	terminal.mouse(keys.MousePress, 0, 1)
	terminal.mouse(keys.MouseDrag, 79, 1)
	if row := encodeRow(terminal.frame().rows[1]); !strings.Contains(row, ansiReverse+"go vet"+ansiNotReverse) || strings.Count(row, ansiReverse) != 1 {
		t.Fatalf("selected row = %q", row)
	}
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
	terminal.drag(2, row, 3, row)
	terminal.drag(0, row, 6, row+1)
	terminal.requireCopied("界", "a界b\nsecond")
}

func TestClickDoesNotCopy(t *testing.T) {
	terminal := newTestTerminal(t, 20, 10, nil)
	terminal.append(session.EntryAssistant, "alpha")
	terminal.render()
	terminal.drag(1, 1, 1, 1)
	terminal.mouse(keys.MouseRelease, 4, 1)
	terminal.requireCopied()
}

func (terminal *testTerminal) click(column, row int) {
	terminal.t.Helper()
	terminal.drag(column, row, column, row)
}

func (terminal *testTerminal) requireRows(wants ...string) {
	terminal.t.Helper()
	if rows := terminal.rowsAt(2, len(wants)); !slices.Equal(rows, wants) {
		terminal.t.Fatalf("rows = %q, want %q", rows, wants)
	}
}

func TestClickOpensAndClosesCommand(t *testing.T) {
	terminal := newTestTerminal(t, 40, 16, nil)
	terminal.finishTool("bash", agent.ToolPresentation{Label: "List files", Arguments: "ls", Lines: []string{"a.go"}}, false)
	terminal.finishTool("bash", agent.ToolPresentation{Label: "Test", Arguments: "go test", Lines: []string{"FAIL"}, Outcome: "exit status: 1"}, true)
	closed := []string{" bash List files", " bash Test  exit status: 1", " $ go test", " FAIL", ""}
	terminal.requireRows(closed...)

	terminal.click(30, 1)
	terminal.requireRows(" bash List files", " $ ls", " a.go", " bash Test  exit status: 1", " $ go test", " FAIL", "")
	terminal.click(3, 4)
	terminal.requireRows(" bash List files", " $ ls", " a.go", " bash Test  exit status: 1", "")
	terminal.click(3, 1)
	terminal.click(3, 2)
	terminal.requireRows(closed...)
	terminal.requireCopied()
}

func TestOnlyClickOnCommandRowOpensIt(t *testing.T) {
	terminal := newTestTerminal(t, 40, 16, nil)
	terminal.finishTool("read", agent.ToolPresentation{Arguments: "a.go"}, false)
	terminal.finishTool("bash", agent.ToolPresentation{Label: "List files", Arguments: "ls"}, false)
	terminal.click(3, 0)
	terminal.click(3, 1)
	terminal.click(3, 5)
	terminal.click(3, 15)
	terminal.drag(6, 2, 10, 2)
	terminal.requireRows(" read a.go", " bash List files", "")
	terminal.requireCopied("List")
}

func TestCommandStaysAsTheUserLeftIt(t *testing.T) {
	call := agent.ToolCall{ID: "call-1", Name: "bash"}
	running := agent.ToolPresentation{Label: "Build", Arguments: "make", Lines: []string{"step 1"}}
	finished := agent.ToolPresentation{Label: "Build", Arguments: "make", Lines: []string{"step 1", "step 2"}}
	for _, failed := range []bool{false, true} {
		terminal := newTestTerminal(t, 40, 16, nil)
		terminal.events(agent.Event{Kind: agent.EventToolStart, Call: call, Presentation: running})
		terminal.requireRows(" bash Build", "")

		terminal.click(3, 1)
		terminal.requireRows(" bash Build", " $ make", " step 1", "")
		terminal.events(agent.Event{
			Kind: agent.EventToolEnd, Call: call, Presentation: finished,
			Result: agent.ToolResult{IsError: failed, Presentation: &finished},
		})
		if rows := terminal.rowsAt(3, 3); !slices.Equal(rows, []string{" $ make", " step 1", " step 2"}) {
			t.Fatalf("failed: %t, rows = %q", failed, rows)
		}
		terminal.click(3, 1)
		if row := terminal.rowsAt(3, 1)[0]; row != "" {
			t.Fatalf("failed: %t, row below the closed command = %q", failed, row)
		}
	}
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

func TestDragBelowConversationScrollsDown(t *testing.T) {
	terminal := newScrollTerminal(t)
	bottom := terminal.frame().conversationTop
	for range bottom {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	below := terminal.frame().layout.conversationHeight

	terminal.mouse(keys.MousePress, 0, 1)
	terminal.mouse(keys.MouseDrag, 19, below-1)
	terminal.tickSelectionScroll()
	if top := terminal.frame().conversationTop; top != 0 {
		t.Fatalf("top = %d while the mouse is in the conversation", top)
	}

	terminal.mouse(keys.MouseDrag, 19, below)
	for want := 1; want <= bottom; want++ {
		terminal.tickSelectionScroll()
		if top := terminal.frame().conversationTop; top != want {
			t.Fatalf("top = %d, want %d", top, want)
		}
	}
	if row := encodeRow(terminal.frame().rows[below-1]); !strings.Contains(row, ansiReverse+"line 7"+ansiNotReverse) {
		t.Fatalf("last row = %q", row)
	}
	terminal.tickSelectionScroll()
	if top := terminal.frame().conversationTop; top != bottom {
		t.Fatalf("top = %d, want %d", top, bottom)
	}

	terminal.mouse(keys.MouseRelease, 19, below)
	terminal.requireCopied("line 0\n\nline 1\n\nline 2\n\nline 3\n\nline 4\n\nline 5\n\nline 6\n\nline 7")

	terminal.mouse(keys.MouseWheelUp, 0, 0)
	terminal.tickSelectionScroll()
	if top := terminal.frame().conversationTop; top != bottom-mouseWheelScrollLines {
		t.Fatalf("top = %d after the release, want %d", top, bottom-mouseWheelScrollLines)
	}
}

func TestPermissionRequestEndsDrag(t *testing.T) {
	terminal := newScrollTerminal(t)
	terminal.startTurn()
	terminal.press(keys.PageUp)
	terminal.mouse(keys.MousePress, 0, 0)
	terminal.mouse(keys.MouseDrag, 0, terminal.frame().layout.conversationHeight)
	terminal.requestNetwork("git push")
	terminal.press(keys.Enter)

	top := terminal.frame().conversationTop
	terminal.tickSelectionScroll()
	if got := terminal.frame().conversationTop; got != top {
		t.Fatalf("top = %d, want %d", got, top)
	}
}

func TestFullScreenModeEnablesAndDisablesMouseReporting(t *testing.T) {
	for _, sequence := range []string{"\x1b[?1003h", "\x1b[?1006h"} {
		if !strings.Contains(enterScreen, sequence) {
			t.Fatalf("enter screen is missing %q", sequence)
		}
	}
	for _, sequence := range []string{"\x1b[?1006l", "\x1b[?1003l", "\x1b]22;\x1b\\"} {
		if !strings.Contains(leaveScreen, sequence) {
			t.Fatalf("leave screen is missing %q", sequence)
		}
	}
}
