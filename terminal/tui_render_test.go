package terminal

import (
	"slices"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/session"
)

func TestScreenShowsConversationInputAndStatus(t *testing.T) {
	terminal := newTestTerminal(t, 72, 12, &fakeSession{
		settings: session.Settings{Models: backend.Models{Main: "gpt-5.6-sol"}, ThinkingLevel: agent.ThinkingXHigh, FastMode: true},
		info:     session.Info{ContextTokens: 84_320, Model: backend.ModelMetadata{ContextWindow: 272_000}},
	})
	terminal.submit("hello")
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	terminal.requireOrder("you", "hello", "answer", "responding", "31%", "gpt-5.6-sol", string(agent.ThinkingXHigh), "fast")

	drawn := terminal.drawn(func() {
		terminal.controller.forceRedraw = true
		terminal.redraw()
	})
	if strings.Count(drawn, "\x1b[12;") != 1 {
		t.Fatalf("screen does not draw its last row once: %q", drawn)
	}
	if strings.Contains(drawn, "\x1b[48;") {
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
	terminal.receive(terminal.session.takePrompt())
	terminal.requireFreshConversation()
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

func TestConversationSeparatesBlocksButNotTools(t *testing.T) {
	terminal := newTestTerminal(t, 40, 16, nil)
	terminal.append(session.EntryUser, "user")
	terminal.append(session.EntryReasoning, "\nsummary\n\n")
	terminal.finishTool("read", agent.ToolPresentation{Arguments: "a.go"}, false)
	terminal.finishTool("bash", agent.ToolPresentation{Arguments: "ls", Lines: []string{"a.go"}}, false)
	terminal.finishTool("read", agent.ToolPresentation{Arguments: "b.go"}, false)
	terminal.append(session.EntryAssistant, "answer")
	terminal.render()
	want := []string{"", " you user", "", " summary", "", " read a.go", " bash ls", " a.go", " read b.go", "", " answer", ""}
	if rows := terminal.rowsAt(1, len(want)); !slices.Equal(rows, want) {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
}

func TestStatusIsSanitized(t *testing.T) {
	terminal := newTestTerminal(t, 80, 8, &fakeSession{settings: session.Settings{Models: backend.Models{Main: "safe\x1b[31m"}, ThinkingLevel: "high\a"}})
	terminal.requireStatus("safe [31m  high")
}

func TestNarrowStatusKeepsContextAndUsage(t *testing.T) {
	terminal := newTestTerminal(t, 80, 20, &fakeSession{
		settings: session.Settings{Models: backend.Models{Main: "very-long-model"}, ThinkingLevel: agent.ThinkingMax},
		info:     session.Info{ContextTokens: 50, Model: backend.ModelMetadata{ContextWindow: 100}},
	})
	remaining := 12.34
	terminal.useAccount(providerUsageMessage{usage: backend.AccountUsage{LimitRemainingUSD: &remaining}})
	for _, want := range []string{"50%", "very-long-model", string(agent.ThinkingMax), "$12.34"} {
		terminal.requireStatus(want)
	}

	terminal.resize(33, 20)
	terminal.requireStatus("50%")
	terminal.requireStatus("$12.34")
	if strings.Contains(terminal.status(), "very-long-model") {
		t.Fatalf("narrow status = %q", terminal.status())
	}
}
