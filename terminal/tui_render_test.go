package terminal

import (
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/text"
)

func TestScreenShowsRuledInputAndStatus(t *testing.T) {
	terminal := newTestTerminal(t, 72, 12, &fakeSession{
		settings: session.Settings{Models: backend.Models{Main: "gpt-5.6-sol"}, ThinkingLevel: agent.ThinkingXHigh, FastMode: true},
		info:     session.Info{ContextTokens: 84_320, Model: backend.ModelMetadata{ContextWindow: 272_000}},
	})
	terminal.submit("hello")
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	rule := strings.Repeat("─", 72)
	terminal.requireOrder("hello", "answer", rule, ">", rule, "responding", "gpt-5.6-sol", string(agent.ThinkingXHigh), "31%")

	drawn := terminal.drawn(func() {
		terminal.controller.forceRedraw = true
		terminal.redraw()
	})
	spinner, activity, right := renderStatus(terminal.controller.model, 72)
	status := ansiForeground(currentTheme.accent) + spinner + ansiForeground(currentTheme.muted) + activity + strings.Repeat(" ", 72-text.Width(spinner+activity)-text.Width(right)) + right
	if !strings.Contains(drawn, status) || strings.Count(drawn, "\x1b[12;") != 1 {
		t.Fatalf("status metadata is not independently right-aligned with an accented spinner: %q", drawn)
	}
	if !strings.Contains(drawn, ansiColors(currentTheme.error, terminalColor{}, false)) {
		t.Fatalf("screen does not use the xhigh thinking color: %q", drawn)
	}
	if strings.Contains(drawn, ansiColors(currentTheme.foreground, currentTheme.editorLine, true)) || !strings.Contains(drawn, "\x1b[49m") {
		t.Fatalf("screen does not preserve the terminal background: %q", drawn)
	}
	if !strings.HasPrefix(drawn, ansiBeginSynchronizedOutput+ansiHideCursor) || !strings.HasSuffix(drawn, ansiEndSynchronizedOutput) {
		t.Fatalf("screen does not use synchronized output: %q", drawn)
	}
}

func TestIncrementalConversationMatchesFreshOne(t *testing.T) {
	read := agent.ToolCall{ID: "read-1", Name: "read"}
	terminal := newTestTerminal(t, 48, 40, nil)
	terminal.startTurn()
	step := func(events ...agent.Event) {
		t.Helper()
		terminal.events(events...)
		terminal.requireFreshConversation()
	}

	step(agent.Event{Kind: agent.EventToolStart, Call: read, Presentation: agent.ToolPresentation{
		Arguments: "README.md", Lines: []string{"before"},
		Diff: []agent.ToolDiffLine{{Kind: agent.ToolDiffLineAdded, NewLine: 1, Text: "old diff"}},
	}})
	step(agent.Event{Kind: agent.EventAssistantText, Text: "Active `streaming` response"})
	step(agent.Event{Kind: agent.EventAssistantText, Text: " with another delta"})
	step(agent.Event{Kind: agent.EventToolEnd, Call: read, Presentation: agent.ToolPresentation{
		Arguments: "README.md", Lines: []string{"after"}, Outcome: "ok",
		Diff: []agent.ToolDiffLine{{Kind: agent.ToolDiffLineAdded, NewLine: 1, Text: "new diff"}},
	}, Result: agent.ToolResult{Tool: "read"}})

	terminal.resize(31, 40)
	terminal.requireFreshConversation()
	terminal.submit("inspect another file")
	terminal.requireFreshConversation()
	step(agent.Event{Kind: agent.EventSteering, Content: agent.TextContent("inspect another file")})
}

func TestUnchangedBlocksAreNotRenderedAgain(t *testing.T) {
	terminal := newTestTerminal(t, 48, 20, nil)
	terminal.startTurn()
	first := &terminal.conversation().blocks[0].rows[0]
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	if &terminal.conversation().blocks[0].rows[0] != first {
		t.Fatal("unchanged block was rendered again")
	}
	terminal.resize(31, 20)
	if &terminal.conversation().blocks[0].rows[0] == first {
		t.Fatal("width change did not render the block again")
	}
}

func TestConversationSeparatesBlocks(t *testing.T) {
	terminal := newTestTerminal(t, 40, 12, nil)
	terminal.append(session.EntryUser, "user")
	terminal.append(session.EntryReasoning, "\nsummary\n\n")
	terminal.append(session.EntryAssistant, "answer")
	terminal.render()
	if rows, want := terminal.rowsAt(1, 7), []string{"", " user", "", " summary", "", " answer", ""}; !slices.Equal(rows, want) {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
	if lines := conversationBlockLines(session.Entry{Kind: session.EntryReasoning, Text: "summary"}, 40); !lines[0].style.italic || lines[0].style.paintBackground {
		t.Fatalf("reasoning style = %+v", lines[0].style)
	}
}

func TestStatusIsSanitized(t *testing.T) {
	terminal := newTestTerminal(t, 80, 8, &fakeSession{settings: session.Settings{Models: backend.Models{Main: "safe\x1b[31m"}, ThinkingLevel: "high\a"}})
	terminal.requireStatus("safe [31m (high)")
}

func TestNarrowStatusKeepsActivityAndContext(t *testing.T) {
	terminal := newTestTerminal(t, 80, 20, &fakeSession{
		settings: session.Settings{Models: backend.Models{Main: "very-long-model"}, ThinkingLevel: agent.ThinkingMax},
		info:     session.Info{ContextTokens: 50, Model: backend.ModelMetadata{ContextWindow: 100}},
	})
	terminal.submit("/compact")
	for _, want := range []string{"compacting", "very-long-model", string(agent.ThinkingMax), "50%"} {
		terminal.requireStatus(want)
	}

	terminal.resize(33, 20)
	terminal.requireStatus("compacting")
	terminal.requireStatus("50%")
	if strings.Contains(terminal.status(), "very-long-model") {
		t.Fatalf("narrow status = %q", terminal.status())
	}
}
