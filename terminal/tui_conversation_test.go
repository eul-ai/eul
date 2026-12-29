package terminal

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func (terminal *testTerminal) requireOrder(wants ...string) {
	terminal.t.Helper()
	rest := terminal.screen()
	for _, want := range wants {
		_, after, found := strings.Cut(rest, want)
		if !found {
			terminal.t.Fatalf("screen does not show %q in order:\n%s", wants, terminal.screen())
		}
		rest = after
	}
}

func TestQueuedPromptFollowsConversationUntilDelivered(t *testing.T) {
	content := agent.Content{textPart("describe "), imagePart("png")}
	terminal := newTestTerminal(t, 60, 20, nil)
	terminal.startTurn()
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	terminal.typeText("describe ")
	terminal.pasteImage([]byte("png"))
	terminal.press(keys.Enter)
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: " continues"})
	terminal.requireOrder("work", "answer continues", "Queued: describe "+imageAttachmentLabel, "alt+↑")
	if !terminal.frame().cursorVisible {
		t.Fatal("cursor hidden while agent is running")
	}

	terminal.events(
		agent.Event{Kind: agent.EventSteering, Content: content},
		agent.Event{Kind: agent.EventAssistantText, Text: "adjusted"},
	)
	terminal.requireOrder("work", "answer continues", "describe "+imageAttachmentLabel, "adjusted")
	if strings.Contains(terminal.screen(), "Queued") {
		t.Fatalf("screen = %s", terminal.screen())
	}
}

func TestGoalContinuationSeparatesResponses(t *testing.T) {
	terminal := newTestTerminal(t, 60, 20, nil)
	terminal.startTurn()
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "first response"})
	terminal.submit("same text")
	terminal.events(
		agent.Event{Kind: agent.EventGoalContinuation, Text: "same text"},
		agent.Event{Kind: agent.EventAssistantText, Text: "second response"},
	)
	terminal.requireOrder("first response", "Goal", "second response", "Queued: same text")
}

func TestConversationIsSanitized(t *testing.T) {
	terminal := newTestTerminal(t, 40, 10, nil)
	terminal.startTurn()
	terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "safe\x1b[31m\rrewrite"})
	terminal.requireScreen("safe�[31m�rewrite")
	if strings.Contains(terminal.output.String(), "safe\x1b[31m") {
		t.Fatalf("unsafe output = %q", terminal.output.String())
	}
}

func TestStreamingToolsUpdateTheirOwnBlock(t *testing.T) {
	first := agent.ToolCall{ID: "one", Name: "write"}
	second := agent.ToolCall{ID: "two", Name: "launch_subagents"}
	terminal := newTestTerminal(t, 80, 30, nil)
	terminal.startTurn()
	terminal.events(
		agent.Event{Kind: agent.EventToolStart, Call: first, Presentation: agent.ToolPresentation{Lines: []string{"partial"}}},
		agent.Event{Kind: agent.EventToolStart, Call: second, Presentation: agent.ToolPresentation{Lines: []string{"running"}}},
	)
	terminal.requireStatus("launch_subagents")
	terminal.events(
		agent.Event{Kind: agent.EventToolUpdate, Call: first, Presentation: agent.ToolPresentation{
			Arguments: "first\n" + strings.Repeat("x", 1_000),
			Lines:     []string{"safe\x1b[31m"},
			Diff:      []agent.ToolDiffLine{{Kind: agent.ToolDiffLineAdded, NewLine: 1, Text: "new\x1b[32m"}},
		}},
		agent.Event{Kind: agent.EventToolEnd, Call: second, Presentation: agent.ToolPresentation{Lines: []string{"complete"}}, Result: agent.ToolResult{Tool: "launch_subagents"}},
	)
	terminal.requireOrder("write first", "xxx...", "safe�[31m", "new�[32m", "launch_subagents", "complete")
	terminal.requireStatus("write")

	terminal.events(agent.Event{Kind: agent.EventToolEnd, Call: first, Result: agent.ToolResult{Tool: "write", IsError: true, Output: "failed"}})
	terminal.requireStatus("thinking")
}

func TestActivityFollowsEvents(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	for _, test := range []struct {
		event  agent.Event
		status string
	}{
		{event: agent.Event{Kind: agent.EventGenerationRetry, Attempt: 2}, status: "retrying (attempt 2)"},
		{event: agent.Event{Kind: agent.EventAssistantReasoning, Text: "hmm"}, status: "thinking"},
		{event: agent.Event{Kind: agent.EventAssistantText, Text: "answer"}, status: "responding"},
		{event: agent.Event{Kind: agent.EventCompactionStart}, status: "compacting"},
		{event: agent.Event{Kind: agent.EventCompactionEnd}, status: "thinking"},
	} {
		terminal.events(test.event)
		terminal.requireStatus(test.status)
	}
}

// newScrollTerminal shows the end of a conversation that does not fit.
func newScrollTerminal(t *testing.T) *testTerminal {
	t.Helper()
	terminal := newTestTerminal(t, 20, 8, nil)
	for index := range 8 {
		terminal.append(session.EntryInfo, fmt.Sprintf("line %d", index))
	}
	terminal.render()
	terminal.requireScreen("line 7")
	return terminal
}

func TestConversationKeepsItsPlaceUntilScrolledToTheEnd(t *testing.T) {
	const more = "↓ more (alt+↓)"
	terminal := newScrollTerminal(t)
	terminal.press(keys.PageUp)
	terminal.requireScreen(more)
	scrolled := terminal.rowsAt(1, terminal.frame().layout.conversationHeight)

	terminal.append(session.EntryInfo, "new output")
	terminal.render()
	if rows := terminal.rowsAt(1, terminal.frame().layout.conversationHeight); strings.Join(rows, "\n") != strings.Join(scrolled, "\n") {
		t.Fatalf("viewport moved from %q to %q", scrolled, rows)
	}

	terminal.press(keys.PageDown, keys.PageDown)
	terminal.requireScreen("new output")
	if strings.Contains(terminal.screen(), more) {
		t.Fatalf("screen = %s", terminal.screen())
	}
	terminal.append(session.EntryInfo, "newer output")
	terminal.render()
	terminal.requireScreen("newer output")
}

func TestTallerWindowThatShowsTheEndHasNothingMoreBelow(t *testing.T) {
	const more = "↓ more (alt+↓)"
	terminal := newScrollTerminal(t)
	terminal.mouse(keys.MouseWheelUp, 0, 0)
	terminal.requireScreen(more)
	terminal.resize(20, 40)
	if strings.Contains(terminal.screen(), more) {
		t.Fatalf("screen = %s", terminal.screen())
	}
}

func TestAltDownJumpsConversationToBottom(t *testing.T) {
	terminal := newScrollTerminal(t)
	bottom := terminal.frame().conversationTop
	for range bottom + 3 {
		terminal.mouse(keys.MouseWheelUp, 0, 0)
	}
	if top := terminal.frame().conversationTop; top != 0 {
		t.Fatalf("top = %d", top)
	}
	terminal.requireScreen("line 0")

	terminal.press(keys.AltDown)
	terminal.requireScreen("line 7")
	terminal.mouse(keys.MouseWheelUp, 0, 0)
	if top := terminal.frame().conversationTop; top != bottom-mouseWheelScrollLines {
		t.Fatalf("top = %d, want %d", top, bottom-mouseWheelScrollLines)
	}
}

func TestWheelScrollsConversationWithoutNavigatingHistory(t *testing.T) {
	terminal := newScrollTerminal(t)
	terminal.typeText("draft")
	bottom := terminal.frame().conversationTop
	terminal.mouse(keys.MouseWheelUp, 1, 1)
	if top := terminal.frame().conversationTop; top != bottom-mouseWheelScrollLines {
		t.Fatalf("top = %d, bottom = %d", top, bottom)
	}
	terminal.mouse(keys.MouseWheelDown, 1, 1)
	if top := terminal.frame().conversationTop; top != bottom {
		t.Fatalf("top = %d, bottom = %d", top, bottom)
	}
	terminal.requireInput("draft")
}

func TestWheelUsesShownConversationBounds(t *testing.T) {
	terminal := newScrollTerminal(t)
	shown := terminal.frame().conversationTop
	for range 8 {
		terminal.append(session.EntryInfo, "unseen line")
	}
	terminal.mouse(keys.MouseWheelUp, 0, 0)
	if top := terminal.frame().conversationTop; top != shown-mouseWheelScrollLines {
		t.Fatalf("top = %d, want %d", top, shown-mouseWheelScrollLines)
	}
}
