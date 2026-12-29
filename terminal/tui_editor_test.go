package terminal

import (
	"slices"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func textPart(value string) agent.ContentPart {
	return agent.ContentPart{Kind: agent.ContentPartText, Text: value}
}

func imagePart(data string) agent.ContentPart {
	return agent.ContentPart{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte(data)}}
}

func (terminal *testTerminal) requireCursor(want int) {
	terminal.t.Helper()
	if got := terminal.session.draft.Cursor; got != want {
		terminal.t.Fatalf("cursor = %d, want %d", got, want)
	}
}

func TestEditorEditsAtCursor(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.press(keys.Backspace, keys.Delete, keys.Left, keys.Right)
	terminal.typeText("ab")
	terminal.press(keys.Left)
	terminal.typeText("界")
	terminal.requireInput("a界b")
	terminal.press(keys.Delete)
	terminal.requireInput("a界")
	terminal.press(keys.Backspace)
	terminal.requireInput("a")
	terminal.requireCursor(1)
}

func TestEditorInsertsNewlineAtCursor(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("second")
	terminal.press(keys.Home)
	terminal.typeText("first")
	terminal.press(keys.Newline, keys.Enter)
	requireSent(t, terminal, agent.Content{textPart("first\nsecond")})
}

func TestEditorEditsInlineImages(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("before after")
	for range len("after") {
		terminal.press(keys.Left)
	}
	terminal.pasteImage([]byte("one"))
	terminal.pasteImage([]byte("two"))
	terminal.press(keys.Backspace)
	terminal.pasteImage([]byte("three"))
	terminal.press(keys.Left, keys.Left, keys.Delete, keys.Enter)
	requireSent(t, terminal, agent.Content{textPart("before "), imagePart("three"), textPart("after")})
}

func TestEditorSubmitsImageWithoutText(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.pasteImage([]byte("png"))
	terminal.press(keys.Enter)
	requireSent(t, terminal, agent.Content{imagePart("png")})
}

func TestEditorIgnoresBlankPrompt(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.press(keys.Enter)
	terminal.submit(" \t ")
	if len(terminal.session.sent) != 0 {
		t.Fatalf("sent = %+v", terminal.session.sent)
	}
}

func TestImageTurnsCommandIntoPrompt(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/help")
	terminal.pasteImage([]byte("png"))
	terminal.press(keys.Enter)
	requireSent(t, terminal, agent.Content{textPart("/help"), imagePart("png")})
}

func TestEditorMovesBetweenLinesWithImages(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("ab")
	terminal.pasteImage([]byte("png"))
	terminal.typeText("c\nxy")

	terminal.press(keys.Up)
	terminal.typeText("1")
	terminal.press(keys.End)
	terminal.typeText("2")
	terminal.press(keys.Home)
	terminal.typeText("3")
	terminal.press(keys.Down)
	terminal.typeText("4")
	terminal.press(keys.Enter)
	requireSent(t, terminal, agent.Content{textPart("3ab1"), imagePart("png"), textPart("c2\nx4y")})
}

func TestEditorHomeAndEndStayOnLine(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("first\nsecond\nthird")
	terminal.press(keys.Up, keys.Home)
	terminal.requireCursor(len("first\n"))
	terminal.press(keys.End)
	terminal.requireCursor(len("first\nsecond"))
}

func TestHistoryShowsSessionThenGlobalPrompts(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{History: []string{"global old", "global new"}}})
	terminal.submit("session old")
	terminal.submit("session new")
	terminal.typeText("draft")

	for _, want := range []string{"session new", "session old", "global new", "global old", "global old"} {
		terminal.press(keys.Up)
		terminal.requireInput(want)
	}
	for _, want := range []string{"global new", "session old", "session new", "draft", "draft"} {
		terminal.press(keys.Down)
		terminal.requireInput(want)
	}
}

func TestHistoryRestoresInlineDraft(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{History: []string{"old prompt"}}})
	terminal.typeText("draft ")
	terminal.pasteImage([]byte("png"))
	terminal.typeText("!")
	terminal.press(keys.Left, keys.Up)
	terminal.requireInput("old prompt")
	terminal.press(keys.Down)
	terminal.typeText("?")
	terminal.press(keys.Enter)
	requireSent(t, terminal, agent.Content{textPart("draft "), imagePart("png"), textPart("?!")})
}

func TestEditingRecalledPromptLeavesHistory(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{History: []string{"old prompt"}}})
	terminal.typeText("draft")
	terminal.press(keys.Up)
	terminal.typeText("!")
	terminal.press(keys.Down)
	terminal.requireInput("old prompt!")
}

func TestArrowsCrossInputLinesBeforeHistory(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{History: []string{"old one\nold two"}}})
	terminal.typeText("first\nsecond")
	terminal.press(keys.Up)
	terminal.requireInput("first\nsecond")
	terminal.requireCursor(len("first"))
	terminal.press(keys.Up)
	terminal.requireInput("old one\nold two")

	terminal.press(keys.Up)
	terminal.requireCursor(len("old one"))
	terminal.press(keys.Down)
	terminal.requireInput("old one\nold two")
	terminal.requireCursor(len("old one\nold two"))
	terminal.press(keys.Down)
	terminal.requireInput("first\nsecond")
}

func TestPastedTextIsSanitized(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("one\r\n\r\ntwo\tthree\x1b")
	terminal.requireInput("one\n\ntwo three�")
	terminal.typeText("bad\x00")
	terminal.requireInput("one\n\ntwo three�")
	terminal.requireMessage("")
}

func TestDraftIsRestored(t *testing.T) {
	for _, test := range []struct {
		name  string
		draft session.Draft
		want  session.Draft
	}{
		{name: "cursor", draft: session.Draft{Input: "draft", Cursor: 2}, want: session.Draft{Input: "dr!aft", Cursor: 3}},
		{name: "invalid cursor", draft: session.Draft{Input: "ab", Cursor: 9}, want: session.Draft{Input: "ab!", Cursor: 3}},
		{
			name:  "queued prompts",
			draft: session.Draft{Input: "draft", QueuedInputs: []string{"accepted", "deferred"}},
			want:  session.Draft{Input: "accepted\n\ndeferred\n\ndraft!", Cursor: len("accepted\n\ndeferred\n\ndraft!")},
		},
		{
			name:  "queued prompts without a draft",
			draft: session.Draft{Input: " ", QueuedInputs: []string{"accepted"}},
			want:  session.Draft{Input: "accepted!", Cursor: len("accepted!")},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Draft: test.draft}})
			terminal.requireLabel("you")
			terminal.typeText("!")
			if draft := terminal.session.draft; draft.Input != test.want.Input || draft.Cursor != test.want.Cursor {
				t.Fatalf("draft = %+v, want %+v", draft, test.want)
			}
		})
	}
}

func TestDraftLeavesImagesOut(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("before ")
	terminal.pasteImage([]byte("png"))
	terminal.typeText("after")
	terminal.press(keys.Left)
	terminal.requireInput("before after")
	terminal.requireCursor(len("before afte"))
}

func (terminal *testTerminal) requireInputRows(wants ...string) {
	terminal.t.Helper()
	if rows := terminal.inputRows(); !slices.Equal(rows, wants) {
		terminal.t.Fatalf("input = %q, want %q", rows, wants)
	}
}

func (terminal *testTerminal) requireInputCursor(row, column int) {
	terminal.t.Helper()
	frame := terminal.frame()
	if frame.cursorRow != frame.layout.inputRow+row || frame.cursorColumn != column || !frame.cursorVisible {
		terminal.t.Fatalf("cursor = %d,%d visible=%t, want input row %d column %d", frame.cursorRow-frame.layout.inputRow, frame.cursorColumn, frame.cursorVisible, row, column)
	}
}

func TestInputBoxGrowsWithLines(t *testing.T) {
	terminal := newTestTerminal(t, 20, 8, nil)
	terminal.typeText("first")
	terminal.press(keys.Newline)
	terminal.typeText("second")
	terminal.requireInputRows("you first", "second")
	terminal.requireInputCursor(1, 12)
	if layout := terminal.frame().layout; layout.conversationHeight != 3 || layout.inputRow != 5 {
		t.Fatalf("layout = %+v", layout)
	}
}

func TestInputBoxIsAtMostHalfTheTerminal(t *testing.T) {
	terminal := newTestTerminal(t, 40, 20, nil)
	for range 30 {
		terminal.typeText("line\n")
	}
	if rows := terminal.inputRows(); len(rows) != 10 || rows[8] != "line" {
		t.Fatalf("input = %q", rows)
	}
	terminal.requireInputCursor(9, 6)
}

func TestInputBoxWraps(t *testing.T) {
	for _, test := range []struct {
		name   string
		width  int
		input  string
		rows   []string
		row    int
		column int
	}{
		{name: "characters", width: 12, input: "1234567", rows: []string{"you 123456", "7"}, row: 1, column: 7},
		{name: "cursor after full row", width: 12, input: "123456", rows: []string{"you 123456", ""}, row: 1, column: 6},
		{name: "words", width: 14, input: "hello world", rows: []string{"you hello", "world"}, row: 1, column: 11},
		{name: "blank lines", width: 20, input: "abc\n\ndef", rows: []string{"you abc", "", "def"}, row: 2, column: 9},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, test.width, 8, nil)
			terminal.typeText(test.input)
			terminal.requireInputRows(test.rows...)
			terminal.requireInputCursor(test.row, test.column)
		})
	}
}

func TestInputBoxShowsImagesInline(t *testing.T) {
	terminal := newTestTerminal(t, 120, 8, nil)
	terminal.typeText("Look at this: ")
	terminal.pasteImage([]byte("one"))
	terminal.typeText(". Compare it to this: ")
	terminal.pasteImage([]byte("two"))
	want := "Look at this: " + imageAttachmentLabel + ". Compare it to this: " + imageAttachmentLabel
	terminal.requireInputRows("you " + want)
	end := contentColumn(120, "you") + len(want) + 1
	terminal.requireInputCursor(0, end)
	terminal.press(keys.Left)
	terminal.requireInputCursor(0, end-len(imageAttachmentLabel))
}

func TestInputBoxWrapsImageAsUnit(t *testing.T) {
	terminal := newTestTerminal(t, 24, 8, nil)
	terminal.typeText("12345")
	terminal.pasteImage([]byte("png"))
	terminal.requireInputRows("you 12345", imageAttachmentLabel)
	terminal.requireInputCursor(1, 6+len(imageAttachmentLabel))
}

func TestInputBoxSeparatesCursorPositionsAroundNarrowImage(t *testing.T) {
	terminal := newTestTerminal(t, 3, 8, nil)
	terminal.pasteImage([]byte("png"))
	after := terminal.frame()
	terminal.press(keys.Left)
	before := terminal.frame()
	if before.cursorRow == after.cursorRow && before.cursorColumn == after.cursorColumn {
		t.Fatalf("cursor stayed at %d,%d", before.cursorRow, before.cursorColumn)
	}
}

func TestRestoredQueueReachesSessionBeforeItSaves(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Draft: session.Draft{Input: "draft", QueuedInputs: []string{"queued"}}}})
	terminal.requireInput("queued\n\ndraft")
}
