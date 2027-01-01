package terminal

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/text"
)

func TestConversationEntriesHaveLabelsAndColors(t *testing.T) {
	you := lineStyle{foreground: currentTheme.you, bold: true}
	muted := lineStyle{foreground: currentTheme.muted}
	for _, test := range []struct {
		entry session.Entry
		label string
		color terminalColor
		style lineStyle
	}{
		{entry: session.Entry{Kind: session.EntryUser, Text: "content"}, style: you},
		{entry: session.Entry{Kind: session.EntryAssistant, Text: "content"}, style: lineStyle{foreground: currentTheme.text}},
		{entry: session.Entry{Kind: session.EntryReasoning, Text: "content"}, style: lineStyle{foreground: currentTheme.thought, italic: true}},
		{entry: session.Entry{Kind: session.EntryToolPending, Call: agent.ToolCall{Name: "read"}, Tool: agent.ToolPresentation{Arguments: "content"}}, label: "read", color: currentTheme.working, style: lineStyle{foreground: currentTheme.text}},
		{entry: session.Entry{Kind: session.EntryTool, Call: agent.ToolCall{Name: "read"}, Tool: agent.ToolPresentation{Arguments: "content"}}, label: "read", color: currentTheme.tool, style: lineStyle{foreground: currentTheme.text}},
		{entry: session.Entry{Kind: session.EntryToolError, Call: agent.ToolCall{Name: "read"}, Tool: agent.ToolPresentation{Arguments: "content"}}, label: "read", color: currentTheme.failure, style: lineStyle{foreground: currentTheme.text}},
		{entry: session.Entry{Kind: session.EntryContext, Text: "content"}, style: muted},
		{entry: session.Entry{Kind: session.EntryInfo, Text: "content"}, style: muted},
		{entry: session.Entry{Kind: session.EntryError, Text: "content"}, style: lineStyle{foreground: currentTheme.failure}},
	} {
		t.Run(string(test.entry.Kind), func(t *testing.T) {
			lines := blockLines(test.entry, 80)
			if len(lines) != 1 || lines[0].text != "content" || lines[0].style != test.style || lines[0].label.Text != test.label {
				t.Fatalf("lines = %+v", lines)
			}
			if test.label != "" && !strings.Contains(encodeLine(lines[0], 80), ansiForeground(test.color)) {
				t.Fatalf("label color is missing: %q", encodeLine(lines[0], 80))
			}
		})
	}
}

func TestUserMessagesRenderInlineMarkdown(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryUser,
		Text: "Use **bold**, *italic*, and `code`",
	}}, 80)
	if len(lines) != 1 || lines[0].text != "Use bold, italic, and code" {
		t.Fatalf("lines = %+v", lines)
	}

	rendered := encodeLine(lines[0], 80)
	if want := ansiItalic + "italic" + ansiNotItalic; !strings.Contains(rendered, want) || !strings.Contains(rendered, ansiBold) {
		t.Fatalf("rendered line %q omits %q", rendered, want)
	}
}

func TestConversationProseWrapsAtWordBoundaries(t *testing.T) {
	lines := conversationLines([]session.Entry{{Kind: session.EntryAssistant, Text: "alpha beta"}}, 10)
	if len(lines) != 2 || lines[0].text != "alpha" || lines[1].text != "beta" {
		t.Fatalf("lines = %+v", lines)
	}
	if !lines[1].breakBefore.Continuation || lines[1].breakBefore.Separator != " " {
		t.Fatalf("soft-wrapped line = %+v", lines[1])
	}
}

func TestRawToolOutputRemainsHardWrapped(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryToolError,
		Call: agent.ToolCall{Name: "bash"}, Tool: agent.ToolPresentation{Lines: []string{"abc def"}},
	}}, 7)
	if !slices.ContainsFunc(lines, func(line styledLine) bool { return line.text == "abc d" }) {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestToolDiffRemainsHardWrapped(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryTool,
		Call: agent.ToolCall{Name: "edit"},
		Tool: agent.ToolPresentation{
			Diff: []agent.ToolDiffLine{{Kind: agent.ToolDiffLineContext, OldLine: 1, NewLine: 1, Text: "abc def"}},
		},
	}}, 12)
	if !slices.ContainsFunc(lines, func(line styledLine) bool { return line.text == "abc de" && line.label.Text == "1  " }) {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestAssistantFencedCodeUsesCodePresentation(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryAssistant,
		Text: "before\n```go\n**literal**\n```\nafter",
	}}, 80)
	if len(lines) != 3 || lines[0].text != "before" || lines[1].text != "**literal**" || lines[2].text != "after" {
		t.Fatalf("lines = %+v", lines)
	}

	code := lines[1]
	if code.style.foreground != currentTheme.code || len(code.spans) != 1 || code.spans[0].Style != (text.Style{}) {
		t.Fatalf("code style = %+v", code)
	}

	rendered := encodeLine(code, 80)
	if !strings.HasPrefix(rendered, ansiForeground(currentTheme.code)) || !strings.Contains(rendered, "**literal**") {
		t.Fatalf("rendered code = %q", rendered)
	}
}

func TestAssistantThematicBreakUsesMutedPresentation(t *testing.T) {
	lines := conversationLines([]session.Entry{{Kind: session.EntryAssistant, Text: "---"}}, 10)
	if len(lines) != 1 || lines[0].text != "────────" {
		t.Fatalf("lines = %+v", lines)
	}
	if lines[0].style.foreground != currentTheme.muted || lines[0].style.bold || lines[0].style.italic {
		t.Fatalf("thematic break style = %+v", lines[0].style)
	}
}

func TestAssistantBlockQuoteUsesMutedGutter(t *testing.T) {
	lines := conversationLines([]session.Entry{{Kind: session.EntryAssistant, Text: "> quote"}}, 20)
	if len(lines) != 1 || lines[0].text != "│ quote" {
		t.Fatalf("lines = %+v", lines)
	}

	rendered := encodeLine(lines[0], 20)
	want := "│ " + ansiForeground(currentTheme.text) + "quote"
	if !strings.Contains(rendered, want) {
		t.Fatalf("rendered quote = %q, want %q", rendered, want)
	}
}

func TestAssistantLinksAreClickable(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryAssistant,
		Text: "Read [the docs](https://example.com/docs)",
	}}, 80)
	if len(lines) != 1 || lines[0].text != "Read the docs" {
		t.Fatalf("lines = %+v", lines)
	}

	rendered := encodeLine(lines[0], 80)
	open := "\x1b]8;;https://example.com/docs\x1b\\"
	start := ansiForeground(currentTheme.link) + ansiUnderline + open
	end := ansiForeground(currentTheme.text) + ansiNotUnderline + "\x1b]8;;\x1b\\"
	if !strings.Contains(rendered, start+"the docs"+end) {
		t.Fatalf("rendered line = %q", rendered)
	}
}

func TestAssistantAndReasoningRenderInlineMarkdown(t *testing.T) {
	lines := conversationLines([]session.Entry{
		{Kind: session.EntryReasoning, Text: "**Planning**"},
		{Kind: session.EntryAssistant, Text: "Use *care* and **`code`**"},
	}, 80)
	if lines[0].text != "Planning" || lines[2].text != "Use care and code" {
		t.Fatalf("lines = %+v", lines)
	}

	reasoning := encodeLine(lines[0], 80)
	if !strings.Contains(reasoning, ansiBold) || !strings.Contains(reasoning, ansiItalic) {
		t.Fatalf("reasoning line = %q", reasoning)
	}
	assistant := encodeLine(lines[2], 80)
	if !strings.Contains(assistant, ansiItalic+"care"+ansiNotItalic) {
		t.Fatalf("assistant italic = %q", assistant)
	}
	code := ansiForeground(currentTheme.code) + ansiBold + "code" + ansiForeground(currentTheme.text) + ansiNormalIntensity
	if !strings.Contains(assistant, code) {
		t.Fatalf("assistant code = %q", assistant)
	}
}

func TestReasoningHasOneColor(t *testing.T) {
	const reasoning = "# Plan\n- run `go vet`\n> quote\n---\n| a | b |\n|---|---|\n| c | d |\n```\ncode\n```"
	for _, line := range blockLines(session.Entry{Kind: session.EntryReasoning, Text: reasoning}, 80) {
		for _, run := range line.fit(80).runs {
			if run.style.foreground != currentTheme.thought {
				t.Errorf("line = %+v, color = %+v", line, run.style.foreground)
			}
		}
	}
}

func TestFailedCommandShowsOutputTailAndDuration(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryToolError,
		Call: agent.ToolCall{Name: "bash"},
		Tool: agent.ToolPresentation{
			Arguments: "go test ./...",
			Lines:     []string{"one", "two", "three", "ok github.com/eul-ai/eul/cmd", "ok github.com/eul-ai/eul/provider", "ok github.com/eul-ai/eul/terminal", "ok github.com/eul-ai/eul/tool", "ok github.com/eul-ai/eul/terminal race"},
			TailLines: 5,
			Elapsed:   2*time.Second + 900*time.Millisecond,
		},
	}}, 80)

	var texts []string
	for _, line := range lines {
		texts = append(texts, line.text)
	}
	for _, want := range []string{"ok github.com/eul-ai/eul/cmd", "ok github.com/eul-ai/eul/terminal race"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("lines = %+v, missing %q", lines, want)
		}
	}
	if details := text.Plain(lines[0].details); details != "2.9s" {
		t.Fatalf("details = %q", details)
	}
	for _, hidden := range []string{"one", "two", "three"} {
		if slices.Contains(texts, hidden) {
			t.Fatalf("lines = %+v, retained hidden line %q", lines, hidden)
		}
	}
}

func TestOpenCommandShowsAllOfIt(t *testing.T) {
	long := "go test ./billing " + strings.Repeat("./package ", 15) + "end"
	for _, test := range []struct {
		name    string
		label   string
		command string
		repeats bool
	}{
		{name: "label", label: "Test billing", command: "go test", repeats: true},
		{name: "no label", command: "go test"},
		{name: "long without label", command: long, repeats: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, width := range []int{30, 80, 250} {
				entry := session.Entry{Kind: session.EntryTool, Call: agent.ToolCall{Name: "bash"}, Tool: agent.ToolPresentation{
					Label: test.label, Arguments: test.command, Lines: []string{"output"}, Elapsed: 2 * time.Second,
				}}
				closed := conversationBlockLines(entry, width, false)
				row := strings.TrimRight(closed[0].fit(width).text, " ")
				if len(closed) != 1 || !strings.HasSuffix(row, "  2.0s") || text.Width(row) > maxToolRowWidth {
					t.Errorf("closed at width %d = %q", width, row)
				}

				open := conversationBlockLines(entry, width, true)
				var below []string
				for _, line := range open[1:] {
					below = append(below, line.text)
				}
				want := "output"
				if test.repeats {
					want = test.command + " output"
				}
				if got := strings.Join(below, " "); got != want {
					t.Errorf("below the row at width %d = %q, want %q", width, got, want)
				}
			}
		})
	}
}

func TestToolCallIsCutToOneRow(t *testing.T) {
	lines := blockLines(session.Entry{
		Kind: session.EntryTool, Call: agent.ToolCall{Name: "bash"}, Tool: agent.ToolPresentation{Arguments: strings.Repeat("command ", 20), Elapsed: time.Second},
	}, 40)
	if len(lines) != 1 {
		t.Fatalf("lines = %+v", lines)
	}
	if row := strings.TrimSpace(lines[0].fit(40).text); !strings.HasPrefix(row, "bash command") || !strings.HasSuffix(row, "…  1.0s") {
		t.Fatalf("row = %q", row)
	}
}

func TestToolDetailsDescribeOutcome(t *testing.T) {
	added := agent.ToolDiffLine{Kind: agent.ToolDiffLineAdded, NewLine: 1, Text: "new"}
	removed := agent.ToolDiffLine{Kind: agent.ToolDiffLineRemoved, OldLine: 1, Text: "old"}
	for _, test := range []struct {
		name  string
		kind  session.EntryKind
		tool  agent.ToolPresentation
		width int
		want  string
		below string
	}{
		{name: "running", kind: session.EntryToolPending, tool: agent.ToolPresentation{Elapsed: 1200 * time.Millisecond}, width: 80, want: "1.0s"},
		{name: "short", kind: session.EntryTool, tool: agent.ToolPresentation{Elapsed: 900 * time.Millisecond}, width: 80},
		{name: "minutes", kind: session.EntryTool, tool: agent.ToolPresentation{Elapsed: 72*time.Second + 300*time.Millisecond}, width: 80, want: "1m12s"},
		{name: "changes", kind: session.EntryTool, tool: agent.ToolPresentation{Diff: []agent.ToolDiffLine{removed, added, added}}, width: 80, want: "+2 -1"},
		{name: "failure", kind: session.EntryToolError, tool: agent.ToolPresentation{Outcome: "exit status: 1", Elapsed: time.Second}, width: 80, want: "exit status: 1  1.0s"},
		{name: "long failure", kind: session.EntryToolError, tool: agent.ToolPresentation{Outcome: strings.Repeat("x", 100), Elapsed: time.Second}, width: 112, want: "1.0s", below: strings.Repeat("x", 100)},
		{name: "narrow failure", kind: session.EntryToolError, tool: agent.ToolPresentation{Outcome: "interrupted", Elapsed: 72 * time.Second}, width: 24, want: "1m12s", below: "interrupted"},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.tool.Arguments = "title"
			lines := blockLines(session.Entry{Kind: test.kind, Call: agent.ToolCall{Name: "bash"}, Tool: test.tool}, test.width)
			if got := text.Plain(lines[0].details); got != test.want || lines[0].text != "title" {
				t.Fatalf("line = %+v, details = %q, want %q", lines[0], got, test.want)
			}
			if test.below != "" && (len(lines) != 2 || lines[1].text != test.below) {
				t.Fatalf("lines = %+v, want %q below the title", lines, test.below)
			}
		})
	}
}

func TestToolTailLimitCountsWrappedVisualLines(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryToolError,
		Call: agent.ToolCall{Name: "bash"},
		Tool: agent.ToolPresentation{
			Lines:     []string{strings.Repeat("x", 100)},
			TailLines: 5,
		},
	}}, 12)

	bodyLines := 0
	for _, line := range lines {
		if line.text == strings.Repeat("x", 10) {
			bodyLines++
		}
	}
	if bodyLines != 5 || len(lines) != bodyLines+2 {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestToolPlainTextDetailsPreserveMarkdownMarkers(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryTool,
		Call: agent.ToolCall{Name: "write"}, Tool: agent.ToolPresentation{Arguments: "README.md", Lines: []string{"Use `literal` and **markers**"}},
	}}, 80)
	for _, line := range lines {
		if line.text == "Use `literal` and **markers**" {
			if len(line.spans) != 0 {
				t.Fatalf("plain tool line has spans: %+v", line)
			}
			return
		}
	}
	t.Fatalf("plain tool line missing: %+v", lines)
}

func TestToolDiffLinesUseAddedRemovedAndContextColors(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind: session.EntryTool,
		Call: agent.ToolCall{Name: "edit"},
		Tool: agent.ToolPresentation{
			Arguments: "sample.txt",
			Diff: []agent.ToolDiffLine{
				{Kind: agent.ToolDiffLineContext, OldLine: 1, NewLine: 1, Text: "before"},
				{Kind: agent.ToolDiffLineRemoved, OldLine: 2, Text: "old"},
				{Kind: agent.ToolDiffLineAdded, NewLine: 2, Text: "new"},
				{Kind: agent.ToolDiffLineContext, OldLine: 3, NewLine: 3, Text: "after"},
				{Kind: agent.ToolDiffLineOmitted, Text: "… (diff truncated)"},
			},
		},
	}}, 80)

	want := map[string]terminalColor{
		"1   before":          currentTheme.muted,
		"2 - old":             currentTheme.removed,
		"2 + new":             currentTheme.added,
		"3   after":           currentTheme.muted,
		" … (diff truncated)": currentTheme.muted,
	}
	for _, line := range lines {
		shown := line.label.Text + " " + line.text
		color, exists := want[shown]
		if !exists {
			continue
		}
		if line.style.foreground != color || !strings.Contains(encodeLine(line, 80), ansiForeground(color)) {
			t.Fatalf("diff line %q = %+v, want color %+v", shown, line, color)
		}
		delete(want, shown)
	}
	if len(want) != 0 {
		t.Fatalf("missing diff lines: %+v in %+v", want, lines)
	}
}

func TestSubmittedImageMarkerWrapsAtomically(t *testing.T) {
	content := agent.Content{
		{Kind: agent.ContentPartText, Text: "12345"},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png"}},
	}
	lines := blockLines(session.Entry{Kind: session.EntryUser, Content: content}, 20)
	if len(lines) != 2 || lines[0].text != "12345" || lines[1].text == "" {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestSubmittedImagesRenderInline(t *testing.T) {
	content := agent.Content{
		{Kind: agent.ContentPartText, Text: "before "},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png"}},
		{Kind: agent.ContentPartText, Text: " after"},
	}
	lines := blockLines(session.Entry{Kind: session.EntryUser, Content: content}, 80)
	if len(lines) != 1 || !strings.Contains(lines[0].text, "before ") || !strings.Contains(lines[0].text, " after") || strings.Index(lines[0].text, "before ") >= strings.Index(lines[0].text, " after") {
		t.Fatalf("lines = %+v", lines)
	}
}

// blockLines shows an entry that the user has not opened or closed.
func blockLines(entry session.Entry, width int) []styledLine {
	return conversationBlockLines(entry, width, startsOpen(entry))
}

func conversationLines(entries []session.Entry, width int) []styledLine {
	var lines []styledLine
	for index, entry := range entries {
		if index > 0 {
			lines = append(lines, styledLine{})
		}
		lines = append(lines, blockLines(entry, width)...)
	}
	return lines
}

func TestAutoApprovedCallIsMarked(t *testing.T) {
	entry := session.Entry{Kind: session.EntryTool, Call: agent.ToolCall{Name: "bash"}, Tool: agent.ToolPresentation{Arguments: "git push"}}
	approved := entry
	approved.AutoApproved = true
	plain, marked := text.Plain(blockLines(entry, 80)[0].details), text.Plain(blockLines(approved, 80)[0].details)
	if plain != "" || marked == "" || conversationBlocksEqual(entry, approved) {
		t.Fatalf("details = %q, auto-approved = %q", plain, marked)
	}
}
