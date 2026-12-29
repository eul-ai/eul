package terminal

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func testFileSearchMatches(values ...string) []filesearch.Match {
	matches := make([]filesearch.Match, 0, len(values))
	for _, value := range values {
		matches = append(matches, filesearch.Match{
			Display:     value,
			Reference:   value,
			BrowseQuery: value,
			Name:        path.Base(value),
			IsDir:       strings.HasSuffix(value, "/"),
		})
	}
	return matches
}

func requireSent(t *testing.T, terminal *testTerminal, want agent.Content) {
	t.Helper()
	sent := terminal.session.sent
	if len(sent) != 1 || !equalContent(sent[0], want) {
		t.Fatalf("sent = %+v, want %+v", sent, want)
	}
}

func equalContent(left, right agent.Content) bool {
	return slices.EqualFunc(left, right, func(left, right agent.ContentPart) bool {
		if left.Kind != right.Kind || left.Text != right.Text || (left.Image == nil) != (right.Image == nil) {
			return false
		}
		return left.Image == nil || left.Image.MediaType == right.Image.MediaType && slices.Equal(left.Image.Data, right.Image.Data)
	})
}

func TestFilePickerKeepsSearchQueriesLiteral(t *testing.T) {
	for _, query := range []string{"~", "~/Code", "/var/log", "../other"} {
		terminal := newTestTerminal(t, 80, 24, nil)
		terminal.typeText("@" + query)
		if request := terminal.lastSearch(); request.Query != query || !request.Refresh {
			t.Fatalf("request = %+v, want initial query %q with refresh", request, query)
		}
	}
}

func TestFileReferenceTokenParsesCompleteAndQuotedToken(t *testing.T) {
	tests := []struct {
		input  string
		cursor int
		start  int
		end    int
		query  string
		ok     bool
	}{
		{input: "@", cursor: 1, start: 0, end: 1, ok: true},
		{input: "inspect @tui", cursor: len([]rune("inspect @tui")), start: 8, end: 12, query: "tui", ok: true},
		{input: "first\n@read", cursor: len([]rune("first\n@read")), start: 6, end: 11, query: "read", ok: true},
		{input: "say @foo/bar then", cursor: len([]rune("say @fo")), start: 4, end: 12, query: "foo/bar", ok: true},
		{input: `inspect @"my folder/file.go"`, cursor: len([]rune(`inspect @"my folder/file.go"`)), start: 8, end: 28, query: "my folder/file.go", ok: true},
		{input: "mail@example.com", cursor: len([]rune("mail@example.com"))},
		{input: "(@file", cursor: len([]rune("(@file"))},
	}
	for _, test := range tests {
		input := []rune(test.input)
		start, end, query, ok := fileReferenceToken(input, test.cursor)
		if start != test.start || end != test.end || query != test.query || ok != test.ok {
			t.Fatalf("token for %q at %d = %d,%d,%q,%t, want %d,%d,%q,%t", test.input, test.cursor, start, end, query, ok, test.start, test.end, test.query, test.ok)
		}
	}
}

func TestFilePickerAppliesSelection(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("inspect @tui")
	if query := terminal.lastSearch().Query; query != "tui" {
		t.Fatalf("query = %q", query)
	}
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("terminal/tui.go", "terminal/tui_model.go")...)
	if picker := terminal.pickerRows(); !strings.HasPrefix(picker[0], "> tui.go") || !strings.HasPrefix(picker[1], "  tui_model.go") {
		t.Fatalf("picker = %q", picker)
	}

	terminal.press(keys.Down, keys.Enter)
	terminal.requireInput("inspect @terminal/tui_model.go ")
	if draft := terminal.session.draft; draft.Cursor != len(draft.Input) || terminal.pickerRows() != nil || len(terminal.session.sent) != 0 {
		t.Fatalf("draft=%+v picker=%q sent=%+v", draft, terminal.pickerRows(), terminal.session.sent)
	}
	if terminal.search.canceled == 0 {
		t.Fatal("search kept running after the selection")
	}
}

func TestFilePickerRemainsUsableWhileRunning(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.typeText("@")
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("a.go", "b.go")...)
	terminal.press(keys.Down, keys.Tab)
	terminal.requireInput("@b.go ")
	if len(terminal.session.queue) != 0 {
		t.Fatalf("queue = %+v", terminal.session.queue)
	}
}

func TestFilePickerPreservesSelectionAcrossSearchUpdates(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@")
	terminal.answerSearch(filesearch.StateDiscovering, testFileSearchMatches("a.go", "b.go")...)
	terminal.press(keys.Down)
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("b.go", "c.go")...)
	terminal.press(keys.Enter)
	terminal.requireInput("@b.go ")
}

func TestFilePickerKeepsCurrentResultsSelectableDuringRefresh(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@")
	terminal.answerSearch(filesearch.StateDiscovering, testFileSearchMatches("a.go", "b.go", "c.go")...)
	terminal.press(keys.Enter)
	terminal.requireInput("@a.go ")
}

func TestFilePickerDoesNotApplyPreviousQueryResults(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@")
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("a.go", "b.go")...)
	terminal.typeText("missing")
	terminal.requireScreen("a.go", "b.go")

	terminal.press(keys.Enter, keys.Tab, keys.Right, keys.Up, keys.Down)
	terminal.requireInput("@missing")
	if len(terminal.session.sent) != 0 {
		t.Fatalf("sent = %+v", terminal.session.sent)
	}
}

func TestFilePickerShowsEmptyResultsUpdatingWhileRescoring(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@missing")
	searching := terminal.pickerRows()
	terminal.answerSearch(filesearch.StateComplete)
	settled := terminal.pickerRows()
	terminal.typeText("x")
	if pending := terminal.pickerRows(); !slices.Equal(pending, searching) || slices.Equal(pending, settled) {
		t.Fatalf("searching=%q settled=%q pending=%q", searching, settled, pending)
	}
}

func TestFilePickerReplacesWholeTokenFromMiddle(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("inspect @f.go next")
	for range len(".go next") {
		terminal.press(keys.Left)
	}
	terminal.typeText("oo")
	if query := terminal.lastSearch().Query; query != "foo.go" {
		t.Fatalf("query = %q", query)
	}
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("foo_test.go")...)
	terminal.press(keys.Enter)
	terminal.requireInput("inspect @foo_test.go next")
}

func TestFilePickerDrillsIntoDirectory(t *testing.T) {
	for _, code := range []keys.Code{keys.Tab, keys.Right} {
		terminal := newTestTerminal(t, 80, 24, nil)
		terminal.typeText("@../ot")
		match := testFileSearchMatches("../other/")[0]
		match.Reference = "/tmp/other/"
		terminal.answerSearch(filesearch.StateComplete, match)

		terminal.press(code)
		terminal.requireInput("@../other/")
		if next := terminal.lastSearch(); next.Query != "../other/" || next.Refresh {
			t.Fatalf("drill request = %+v", next)
		}
	}
}

func TestFilePickerRemovesStaleSelection(t *testing.T) {
	directory := t.TempDir()
	gone := filepath.Join(directory, "gone.go")
	if err := os.WriteFile(gone, []byte("package gone"), 0o644); err != nil {
		t.Fatal(err)
	}
	terminal := newTestTerminal(t, 80, 24, &fakeSession{settings: session.Settings{WorkingDirectory: directory}})
	terminal.typeText("@gone")
	match := testFileSearchMatches("gone.go")[0]
	match.Path = gone
	terminal.answerSearch(filesearch.StateComplete, match)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	terminal.press(keys.Enter)
	terminal.requireInput("@gone")
	terminal.requireStatus("error")
	if strings.Contains(strings.Join(terminal.pickerRows(), "\n"), "gone.go") {
		t.Fatalf("picker = %q", terminal.pickerRows())
	}
}

func TestFilePickerReplacementStopsBeforeImage(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@t")
	terminal.pasteImage([]byte("image"))
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}
	terminal.press(keys.Left)
	terminal.typeText("u")
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("terminal/tui.go")...)
	terminal.press(keys.Enter, keys.Enter)
	requireSent(t, terminal, agent.Content{
		{Kind: agent.ContentPartText, Text: "@terminal/tui.go "},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("image")}},
	})
}

func TestFilePickerRejectsStaleSearchResults(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@")
	stale := terminal.lastSearch()
	terminal.typeText("term")
	terminal.findFiles(filesearch.Result{ID: stale.ID, Matches: testFileSearchMatches("stale.go")})
	if strings.Contains(terminal.screen(), "stale.go") {
		t.Fatal("stale search result was accepted")
	}
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("terminal/tui.go")...)
	terminal.requireScreen("tui.go")
}

func TestFormatFileReferenceQuotesUnicodeWhitespaceAndBackslashes(t *testing.T) {
	if got, want := formatFileReference("my\u00a0folder/file.go"), "@\"my\u00a0folder/file.go\""; got != want {
		t.Fatalf("reference = %q, want %q", got, want)
	}
	if got, want := formatFileReference(`folder\file".go`), `@"folder\\file\".go"`; got != want {
		t.Fatalf("escaped reference = %q, want %q", got, want)
	}
	for _, value := range []string{`folder\`, `folder"`, `folder\"`, "my folder/file.go"} {
		formatted := formatFileReference(value)
		decoded := decodeFileReferenceQuery(formatted[1:])
		if decoded != value {
			t.Fatalf("round trip for %q = %q via %q", value, decoded, formatted)
		}
	}
}

func TestFilePickerStaysDismissedUntilEdit(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("@m")
	terminal.press(keys.Escape, keys.Left, keys.Right)
	terminal.requireInput("@m")
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}

	terminal.typeText("y")
	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("my folder/file.go")...)
	terminal.press(keys.Enter)
	terminal.requireInput(`@"my folder/file.go" `)
}

func TestHiddenFilePickerDoesNotInterceptEditorKeys(t *testing.T) {
	terminal := newTestTerminal(t, 80, 5, nil)
	terminal.submit("@")
	if sent := contentTexts(terminal.session.sent); !slices.Equal(sent, []string{"@"}) {
		t.Fatalf("sent = %q", sent)
	}
}

func TestFilePickerKeepsHeightWhileSearching(t *testing.T) {
	terminal := newTestTerminal(t, 30, 12, nil)
	terminal.typeText("@")
	layout := terminal.frame().layout
	if layout.conversationHeight != 3 || layout.inputRow != 5 || layout.bottomRuleRow != 6 || layout.pickerRow != 7 || layout.pickerHeight != 5 || layout.statusRow != 12 {
		t.Fatalf("layout = %+v", layout)
	}

	terminal.answerSearch(filesearch.StateComplete, testFileSearchMatches("a.go", "b.go", "c.go", "d.go", "e.go", "f.go")...)
	if picker := terminal.pickerRows(); terminal.frame().layout != layout || picker[0] != "> a.go" || picker[4] != "  e.go" {
		t.Fatalf("layout = %+v, picker = %q", terminal.frame().layout, picker)
	}
	terminal.press(keys.Up)
	if picker := terminal.pickerRows(); picker[4] != "> f.go" {
		t.Fatalf("picker = %q", picker)
	}

	terminal.typeText("missing")
	terminal.answerSearch(filesearch.StateComplete)
	if terminal.frame().layout != layout || terminal.frame().cursorRow != layout.inputRow {
		t.Fatalf("layout = %+v", terminal.frame().layout)
	}
}
