package terminal

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/text"
)

func TestConversationBlocksUseCurrentTheme(t *testing.T) {
	lines := conversationLines([]session.Entry{
		{Kind: session.EntryUser, Text: "user"},
		{Kind: session.EntryAssistant, Text: "assistant"},
		{Kind: session.EntryReasoning, Text: "summary"},
		{Kind: session.EntryToolPending, ToolName: "pending tool"},
		{Kind: session.EntryTool, ToolName: "successful tool"},
		{Kind: session.EntryToolError, ToolName: "failed tool"},
		{Kind: session.EntryContext, Text: "context"},
		{Kind: session.EntryError, Text: "error"},
	}, 40)
	want := map[string]lineStyle{
		"user":            {foreground: currentTheme.yellow},
		"assistant":       {foreground: currentTheme.foreground},
		"summary":         {foreground: currentTheme.muted, italic: true},
		"pending tool":    {foreground: currentTheme.foreground, background: currentTheme.toolPendingBackground, paintBackground: true},
		"successful tool": {foreground: currentTheme.foreground, background: currentTheme.toolSuccessBackground, paintBackground: true},
		"failed tool":     {foreground: currentTheme.foreground, background: currentTheme.toolErrorBackground, paintBackground: true},
		"context":         {foreground: currentTheme.muted},
		"error":           {foreground: currentTheme.error},
	}
	for _, line := range lines {
		style, ok := want[line.text]
		if !ok {
			continue
		}
		if line.style != style || line.padding != conversationPadding {
			t.Fatalf("line %q = %+v, want style %+v and padding %d", line.text, line, style, conversationPadding)
		}
		delete(want, line.text)
	}
	if len(want) != 0 {
		t.Fatalf("missing themed lines: %+v", want)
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

	var rendered strings.Builder
	renderLine(&rendered, 1, 80, lines[0])
	output := rendered.String()
	for _, want := range []string{
		ansiBold + "bold" + ansiNormalIntensity,
		ansiItalic + "italic" + ansiNotItalic,
		ansiForeground(currentTheme.markdownCode) + "code" + ansiForeground(currentTheme.yellow),
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("rendered line %q omits %q", output, want)
		}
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
		Kind:     session.EntryTool,
		ToolName: "bash", Tool: agent.ToolPresentation{Lines: []string{"abc def"}},
	}}, 7)
	if !slices.ContainsFunc(lines, func(line styledLine) bool { return line.text == "abc d" }) {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestToolDiffRemainsHardWrapped(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryTool,
		ToolName: "edit",
		Tool: agent.ToolPresentation{
			Diff: []agent.ToolDiffLine{{Kind: agent.ToolDiffLineContext, OldLine: 1, NewLine: 1, Text: "abc def"}},
		},
	}}, 10)
	if !slices.ContainsFunc(lines, func(line styledLine) bool { return line.text == " 1 abc d" }) {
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
	if code.prefixText != "" || code.style.foreground != currentTheme.markdownCode || len(code.spans) != 1 || code.spans[0].Style != (text.Style{}) {
		t.Fatalf("code style = %+v", code)
	}

	var rendered strings.Builder
	renderLine(&rendered, 1, 80, code)
	want := ansiColors(currentTheme.markdownCode, terminalColor{}, false) + " **literal**"
	if !strings.Contains(rendered.String(), want) {
		t.Fatalf("rendered code = %q, want %q", rendered.String(), want)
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

	var rendered strings.Builder
	renderLine(&rendered, 1, 20, lines[0])
	want := ansiForeground(currentTheme.muted) + "│ " + ansiForeground(currentTheme.foreground) + "quote"
	if !strings.Contains(rendered.String(), want) {
		t.Fatalf("rendered quote = %q, want %q", rendered.String(), want)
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

	var rendered strings.Builder
	renderLine(&rendered, 1, 80, lines[0])
	open := "\x1b]8;;https://example.com/docs\x1b\\"
	if !strings.Contains(rendered.String(), open+"the docs"+ansiLinkClose) {
		t.Fatalf("rendered line = %q", rendered.String())
	}
}

func TestAssistantReasoningAndToolDetailsRenderInlineMarkdown(t *testing.T) {
	lines := conversationLines([]session.Entry{
		{Kind: session.EntryReasoning, Text: "**Planning**"},
		{Kind: session.EntryAssistant, Text: "Use *care* and **`code`**"},
		{Kind: session.EntryTool, ToolName: "launch_subagents", Tool: agent.ToolPresentation{
			Arguments: "(3)", Markdown: true,
			Lines: []string{"1. complete — Read `./terminal/api.go`"}, Outcome: "ok",
		}},
	}, 80)
	if lines[0].text != "Planning" || lines[2].text != "Use care and code" {
		t.Fatalf("lines = %+v", lines)
	}

	var reasoning strings.Builder
	renderLine(&reasoning, 1, 80, lines[0])
	if !strings.Contains(reasoning.String(), ansiBold+"Planning") || !strings.Contains(reasoning.String(), ansiItalic) {
		t.Fatalf("reasoning line = %q", reasoning.String())
	}
	var assistant strings.Builder
	renderLine(&assistant, 1, 80, lines[2])
	if !strings.Contains(assistant.String(), ansiItalic+"care"+ansiNotItalic) {
		t.Fatalf("assistant italic = %q", assistant.String())
	}
	code := ansiForeground(currentTheme.markdownCode) + ansiBold + "code" + ansiForeground(currentTheme.foreground) + ansiNormalIntensity
	if !strings.Contains(assistant.String(), code) {
		t.Fatalf("assistant code = %q", assistant.String())
	}

	var heading, detail *styledLine
	for index := range lines {
		switch lines[index].text {
		case "launch_subagents (3) — ok":
			heading = &lines[index]
		case "1. complete — Read ./terminal/api.go":
			detail = &lines[index]
		}
	}
	if heading == nil || detail == nil {
		t.Fatalf("tool lines = %+v", lines)
	}
	var renderedHeading strings.Builder
	renderLine(&renderedHeading, 1, 80, *heading)
	headingText := renderedHeading.String()
	if !strings.Contains(headingText, ansiForeground(currentTheme.accent)+ansiBold+"launch_subagents") || !strings.Contains(headingText, ansiForeground(currentTheme.foreground)+ansiNormalIntensity+" (3)") {
		t.Fatalf("tool heading = %q", headingText)
	}
	var renderedDetail strings.Builder
	renderLine(&renderedDetail, 1, 80, *detail)
	if strings.Contains(detail.text, "`") || !strings.Contains(renderedDetail.String(), ansiForeground(currentTheme.markdownCode)+"./terminal/api.go"+ansiForeground(currentTheme.foreground)) {
		t.Fatalf("tool detail = %q", renderedDetail.String())
	}
}

func TestToolTruncationMarkerIsMuted(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryTool,
		ToolName: "write",
		Tool: agent.ToolPresentation{
			Arguments:      "tool/subagent.go",
			Lines:          []string{"package tool", "opaque-summary"},
			LinesTruncated: true,
		},
	}}, 80)

	if len(lines) < 2 || lines[len(lines)-2].style.foreground != currentTheme.muted {
		t.Fatalf("tool lines = %+v", lines)
	}
}

func TestBashToolShowsOutputTailAndDuration(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryTool,
		ToolName: "bash",
		Tool: agent.ToolPresentation{
			Arguments: "go test ./...",
			Lines:     []string{"one", "two", "three", "ok github.com/eul-ai/eul/cmd", "ok github.com/eul-ai/eul/provider", "ok github.com/eul-ai/eul/terminal", "ok github.com/eul-ai/eul/tool", "ok github.com/eul-ai/eul/terminal race"},
			TailLines: 5,
			Elapsed:   2*time.Second + 900*time.Millisecond,
			Timeout:   120 * time.Second,
			Outcome:   "exit status: 0",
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
	if slices.IndexFunc(texts, func(text string) bool {
		return strings.Contains(text, (2*time.Second+900*time.Millisecond).String()) && strings.Contains(text, strconv.Itoa(int((120*time.Second)/time.Second))+"s")
	}) < 0 {
		t.Fatalf("lines omit dynamic durations: %+v", lines)
	}
	for _, hidden := range []string{"one", "two", "three"} {
		if slices.Contains(texts, hidden) {
			t.Fatalf("lines = %+v, retained hidden line %q", lines, hidden)
		}
	}
}

func TestPendingBashToolShowsElapsedTime(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryToolPending,
		ToolName: "bash",
		Tool: agent.ToolPresentation{
			Lines:   []string{"running"},
			Elapsed: time.Second + 200*time.Millisecond,
		},
	}}, 80)

	var texts []string
	for _, line := range lines {
		texts = append(texts, line.text)
	}
	if !slices.Contains(texts, "running") || slices.IndexFunc(texts, func(text string) bool { return strings.Contains(text, (time.Second + 200*time.Millisecond).String()) }) < 0 {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestToolTailLimitCountsWrappedVisualLines(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryTool,
		ToolName: "bash",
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
	if bodyLines != 5 || slices.IndexFunc(lines, func(line styledLine) bool { return line.text != "" && line.style.foreground == currentTheme.muted }) < 0 {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestToolPlainTextDetailsPreserveMarkdownMarkers(t *testing.T) {
	lines := conversationLines([]session.Entry{{
		Kind:     session.EntryTool,
		ToolName: "write", Tool: agent.ToolPresentation{Arguments: "README.md", Lines: []string{"Use `literal` and **markers**"}},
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
		Kind:     session.EntryTool,
		ToolName: "edit",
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
		" 1 before":             currentTheme.diffContext,
		"-2 old":                currentTheme.diffRemoved,
		"+2 new":                currentTheme.diffAdded,
		" 3 after":              currentTheme.diffContext,
		"   … (diff truncated)": currentTheme.diffContext,
	}
	for _, line := range lines {
		color, exists := want[line.text]
		if !exists {
			continue
		}
		if line.style.foreground != color || line.style.background != currentTheme.toolSuccessBackground || !line.style.paintBackground {
			t.Fatalf("diff line %q style = %+v", line.text, line.style)
		}

		var rendered strings.Builder
		renderLine(&rendered, 1, 80, line)
		if !strings.Contains(rendered.String(), ansiForeground(color)) {
			t.Fatalf("diff line %q does not render color %+v: %q", line.text, color, rendered.String())
		}
		delete(want, line.text)
	}
	if len(want) != 0 {
		t.Fatalf("missing diff lines: %+v in %+v", want, lines)
	}
}

func TestToolBlockHasHorizontalAndVerticalPadding(t *testing.T) {
	lines := conversationLines([]session.Entry{{Kind: session.EntryTool, ToolName: "tool output"}}, 40)
	if len(lines) != 3 {
		t.Fatalf("lines = %+v", lines)
	}
	for index, line := range lines {
		if line.padding != conversationPadding || line.style.background != currentTheme.toolSuccessBackground || !line.style.paintBackground {
			t.Fatalf("line %d = %+v", index, line)
		}
	}
	if lines[0].text != "" || lines[1].text != "tool output" || lines[2].text != "" {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestSubmittedImageMarkerWrapsAtomically(t *testing.T) {
	content := agent.Content{
		{Kind: agent.ContentPartText, Text: "12345"},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png"}},
	}
	lines := conversationBlockLines(session.Entry{Kind: session.EntryUser, Content: content}, 20)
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
	lines := conversationBlockLines(session.Entry{Kind: session.EntryUser, Content: content}, 80)
	if len(lines) != 1 || !strings.Contains(lines[0].text, "before ") || !strings.Contains(lines[0].text, " after") || strings.Index(lines[0].text, "before ") >= strings.Index(lines[0].text, " after") {
		t.Fatalf("lines = %+v", lines)
	}
}

func TestPaddedBlockBackgroundFillsWidth(t *testing.T) {
	style := blockPresentation(session.EntryTool)
	var frame strings.Builder
	renderLine(&frame, 1, 6, styledLine{text: "x", style: style, padding: conversationPadding})

	want := ansiColors(style.foreground, style.background, true) + strings.Repeat(" ", conversationPadding) + "x" + strings.Repeat(" ", 6-conversationPadding-1) + ansiReset
	if !strings.Contains(frame.String(), want) {
		t.Fatalf("line = %q, want full-width background sequence %q", frame.String(), want)
	}
	if strings.Count(frame.String(), "\x1b[1;1H") != 1 {
		t.Fatalf("line was painted more than once: %q", frame.String())
	}
}

func conversationLines(entries []session.Entry, width int) []styledLine {
	var lines []styledLine
	for index, entry := range entries {
		if index > 0 {
			lines = append(lines, styledLine{})
		}
		lines = append(lines, conversationBlockLines(entry, width)...)
	}
	return lines
}
