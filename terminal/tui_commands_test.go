package terminal

import (
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/skill"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestCommandReferenceRequiresCommandPositionAndTracksReplacement(t *testing.T) {
	tests := []struct {
		input  string
		cursor int
		start  int
		end    int
		query  string
		ok     bool
	}{
		{input: "/", cursor: 1, start: 0, end: 1, query: "/", ok: true},
		{input: "  /hexx argument", cursor: 5, start: 2, end: 7, query: "/he", ok: true},
		{input: "explain /", cursor: 9},
		{input: "/help", cursor: 0},
	}
	for _, test := range tests {
		input := []rune(test.input)
		start, end, query, ok := commandReference(input, test.cursor)
		if start != test.start || end != test.end || query != test.query || ok != test.ok {
			t.Fatalf("commandReference(%q, %d) = %d,%d,%q,%t, want %d,%d,%q,%t", test.input, test.cursor, start, end, query, ok, test.start, test.end, test.query, test.ok)
		}
	}
}

func TestFastCommandOnlyAppearsWhenAvailable(t *testing.T) {
	unavailable := newTestTerminal(t, 80, 24, nil)
	unavailable.typeText("/fast")
	unavailable.requireInputRow("/fast")
	unavailable.press(keys.Enter)
	if unavailable.session.Settings().FastMode {
		t.Fatal("unavailable fast mode was enabled")
	}

	available := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Model: backend.ModelMetadata{FastMode: true}}})
	available.typeText("/fast")
	available.requireInputRow("/fast   toggle fast inference mode")
}

func TestAutoCommandNeedsSandbox(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/auto")
	terminal.requireInputRow("/auto")
}

func TestCommandPickerFiltersCommandsAndSkills(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Skills: []skill.Skill{
		{Name: "review", Description: "Review code"},
		{Name: "refactor"},
		{Name: "Invalid Name", Description: "Cannot be invoked"},
	}}})
	terminal.typeText("/skill:re")
	picker := terminal.pickerRows()
	if len(picker) != 2 || !strings.HasPrefix(picker[0], "› /skill:review") || !strings.HasSuffix(picker[0], "Review code") || picker[1] != "/skill:refactor" {
		t.Fatalf("picker = %q", picker)
	}

	terminal.press(keys.CtrlC)
	terminal.typeText("/skill:I")
	terminal.requireInputRow("/skill:I")
}

func TestOnlyMatchingCommandIsShownBehindCursor(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/re")
	terminal.requireInputRow("/resume   resume a saved session")
	terminal.requireInput("/re")
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}
	row := terminal.frame().rows[terminal.frame().layout.inputRow-1]
	typed := strings.Index(row.text, "/re") + len("/re")
	if !slices.ContainsFunc(row.runs, func(run textRun) bool {
		return run.end == typed && run.style.foreground == currentTheme.text
	}) {
		t.Fatalf("typed text ends at %d, runs = %+v", typed, row.runs)
	}

	terminal.press(keys.Tab)
	terminal.requireInput("/resume")
	terminal.requireInputRow("/resume")
}

func TestLongHintEndsWithEllipsis(t *testing.T) {
	terminal := newTestTerminal(t, 34, 12, nil)
	terminal.typeText("/config")
	terminal.requireInputRow("/config   choose the provider, …")
}

func TestOnlyMatchingCommandIsListedWhenTextFollowsCursor(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/re")
	terminal.press(keys.Left)
	terminal.requireInputRow("/re")
	if picker := terminal.pickerRows(); len(picker) != 1 || !strings.HasPrefix(picker[0], "› /resume") {
		t.Fatalf("picker = %q", picker)
	}
}

func TestCommandPickerEnterRunsSelection(t *testing.T) {
	for _, test := range []struct {
		name string
		text string
		keys []keys.Code
		want string
	}{
		{name: "completes", text: "/co", want: "/compact"},
		{name: "exact", text: "/compact", want: "/compact"},
		{name: "arrows", text: "/", keys: []keys.Code{keys.Down, keys.Down, keys.Down}, want: "/compact"},
		{name: "arrows wrap", text: "/", keys: []keys.Code{keys.Up, keys.Up, keys.Up, keys.Up}, want: "/compact"},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, nil)
			terminal.typeText(test.text)
			terminal.press(test.keys...)
			terminal.press(keys.Enter)
			if terminal.session.compactions != 1 || !slices.Equal(terminal.session.remembered, []string{test.want}) {
				t.Fatalf("compactions=%d remembered=%q", terminal.session.compactions, terminal.session.remembered)
			}
			terminal.requireInput("")
		})
	}
}

func TestCommandPickerTabReplacesCommandFragment(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Skills: []skill.Skill{{Name: "review"}, {Name: "refactor"}}}})
	terminal.typeText("XX existing")
	terminal.press(keys.Home)
	terminal.typeText("/sk")
	terminal.press(keys.Down, keys.Tab)
	terminal.requireInput("/skill:refactor existing")
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}
}

func TestCommandPickerReplacementStopsBeforeImage(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/h")
	terminal.pasteImage([]byte("image"))
	terminal.press(keys.Left)
	terminal.typeText("e")
	terminal.press(keys.Tab, keys.Enter)

	want := agent.Content{
		{Kind: agent.ContentPartText, Text: "/help"},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("image")}},
	}
	requireSent(t, terminal, want)
}

func TestCommandPickerStaysDismissedUntilEdit(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/c")
	terminal.press(keys.Escape)
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker = %q", picker)
	}
	terminal.press(keys.Left, keys.Right)
	if picker := terminal.pickerRows(); picker != nil {
		t.Fatalf("picker reopened without an edit: %q", picker)
	}
	terminal.typeText("o")
	if picker := terminal.pickerRows(); len(picker) != 2 {
		t.Fatalf("picker = %q", picker)
	}
}

func TestHiddenCommandPickerDoesNotInterceptEscape(t *testing.T) {
	terminal := newTestTerminal(t, 80, 5, nil)
	terminal.startTurn()
	terminal.typeText("/")
	terminal.press(keys.Escape)
	if !terminal.session.interrupted {
		t.Fatal("escape did not reach the turn")
	}
}

func TestCommandPickerFollowsAvailabilityDuringTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.typeText("/")
	if picker := terminal.pickerRows(); len(picker) != 2 || !strings.Contains(picker[0], "/help") || !strings.Contains(picker[1], "/goal") {
		t.Fatalf("running picker = %q", picker)
	}

	terminal.receive(terminal.session.settle(nil))
	if picker := terminal.pickerRows(); len(picker) != pickerMaxVisible {
		t.Fatalf("idle picker = %q", picker)
	}
}

func TestFilePickerCanOpenInCommandArguments(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/goal inspect @")
	if terminal.lastSearch().Query != "" || len(terminal.pickerRows()) != pickerMaxVisible {
		t.Fatalf("search=%+v picker=%q", terminal.lastSearch(), terminal.pickerRows())
	}
}

func TestCommandPickerHidesDescriptionsOnNarrowScreens(t *testing.T) {
	terminal := newTestTerminal(t, 29, 12, nil)
	terminal.typeText("/co")
	if picker := terminal.pickerRows(); !slices.Equal(picker, []string{"› /compact", "/config"}) {
		t.Fatalf("picker = %q", picker)
	}
	terminal.typeText("m")
	terminal.requireInputRow("/compact")
}
