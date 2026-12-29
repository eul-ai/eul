package terminal

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/text"
)

// conversationRow is a rendered row of the conversation.
type conversationRow struct {
	screen screenRow
	// breakBefore is what separates the row from the previous one in the source.
	breakBefore text.Break
	markdown    *conversationMarkdown
	// markdownRow is the position of the row among those of its markdown.
	markdownRow int
	// command is the call ID on the first row of a command.
	command string
}

// conversationMarkdown is the source that a number of rows were rendered from.
type conversationMarkdown struct {
	source string
	spaced bool
	rows   int
}

type renderedConversationBlock struct {
	block session.Entry
	open  bool
	rows  []conversationRow
}

func newConversationRow(line styledLine, width int) conversationRow {
	return conversationRow{screen: line.fit(width), breakBefore: line.breakBefore}
}

func renderConversationBlock(block session.Entry, width int, open bool) renderedConversationBlock {
	sanitized := sanitizeEntry(block)
	lines := conversationBlockLines(sanitized, width, open)
	var markdown *conversationMarkdown
	if source, ok := markdownSource(sanitized); ok && source != "" {
		markdown = &conversationMarkdown{source: source, spaced: spacesMarkdown(block.Kind), rows: len(lines)}
	}

	rows := make([]conversationRow, len(lines))
	for index, line := range lines {
		rows[index] = newConversationRow(line, width)
		rows[index].markdown = markdown
		rows[index].markdownRow = index
	}
	if isCommand(block) {
		rows[0].command = block.ToolCallID
	}
	return renderedConversationBlock{block: block, open: open, rows: rows}
}

func conversationBlocksEqual(left, right session.Entry) bool {
	return left.Kind == right.Kind &&
		left.Text == right.Text &&
		slices.Equal(left.Content, right.Content) &&
		left.ToolCallID == right.ToolCallID &&
		left.ToolName == right.ToolName &&
		left.Tool.Equal(right.Tool)
}

func styledLines(lines []text.Line, style lineStyle) []styledLine {
	styled := make([]styledLine, len(lines))
	for index, line := range lines {
		styled[index] = styledLine{text: line.Text(), spans: line.Spans, style: style, breakBefore: line.Break}
	}
	return styled
}

func hardWrappedLines(value string, width int, style lineStyle) []styledLine {
	var lines []styledLine
	for _, paragraph := range strings.Split(value, "\n") {
		for index, wrapped := range text.Wrap(paragraph, width) {
			lines = append(lines, styledLine{text: wrapped, style: style, breakBefore: text.Break{Continuation: index > 0}})
		}
	}
	return lines
}

func contentDisplaySpans(content agent.Content) []text.Span {
	var spans []text.Span
	for _, part := range content {
		switch part.Kind {
		case agent.ContentPartText:
			for _, span := range text.ParseInline(part.Text) {
				spans = text.AppendSpan(spans, span.Text, span.Style)
			}
		case agent.ContentPartImage:
			spans = append(spans, text.Span{Text: imageAttachmentLabel, Atomic: true})
		}
	}
	return spans
}

func conversationBlockLines(block session.Entry, width int, open bool) []styledLine {
	if isToolBlock(block.Kind) {
		return toolConversationLines(block, width, open)
	}

	label, style := blockPresentation(block.Kind)
	column := contentColumn(width, label.Text)
	available := contentWidth(width, column)
	markdown, isMarkdown := markdownSource(block)

	var lines []styledLine
	switch {
	case block.Kind == entryQueued:
		details, titleWidth := reserveDetails([]text.Span{{Text: "alt+↑ to restore"}}, available)
		lines = styledLines(text.WrapSpans(contentDisplaySpans(block.Content), titleWidth), style)
		lines[0].details = details
		lines[0].detailsBehind = true
	case isMarkdown:
		lines = markdownConversationLines(markdown, available, spacesMarkdown(block.Kind), style)
		if block.Kind == session.EntryReasoning {
			lines = inOneColor(lines, style.foreground)
		}
	case block.Kind == session.EntryUser:
		lines = styledLines(text.WrapSpans(contentDisplaySpans(block.Content), available), style)
	default:
		lines = styledLines(text.WrapSpans([]text.Span{{Text: block.Text}}, available), style)
	}
	return inColumn(lines, label, column)
}

func markdownConversationLines(source string, width int, spaced bool, style lineStyle) []styledLine {
	lines := text.WrapMarkdown(source, width, spaced)
	styled := styledLines(lines, style)
	for index, line := range lines {
		switch {
		case line.FencedCode:
			styled[index].style.foreground = currentTheme.code
		case line.ThematicBreak:
			styled[index].style.foreground = currentTheme.muted
		default:
			continue
		}
		styled[index].style.bold = false
		styled[index].style.italic = false
	}
	return styled
}

func inOneColor(lines []styledLine, foreground terminalColor) []styledLine {
	for index := range lines {
		lines[index].style.foreground = foreground
		for span := range lines[index].spans {
			lines[index].spans[span].Style.Foreground = text.ForegroundDefault
			lines[index].spans[span].Style.Code = false
		}
	}
	return lines
}

// toolConversationLines shows a tool call on one line, followed by its output and
// changes. The output of a command, and the command itself, only show when open.
func toolConversationLines(block session.Entry, width int, open bool) []styledLine {
	outcomeStyle, outcomeColor := text.Style{Foreground: text.ForegroundMuted}, currentTheme.muted
	labelStyle := text.Style{Foreground: text.ForegroundTool, Bold: true}
	elapsed := block.Tool.Elapsed
	switch block.Kind {
	case session.EntryToolPending:
		labelStyle.Foreground = text.ForegroundWorking
		elapsed = elapsed.Truncate(time.Second)
	case session.EntryToolError:
		outcomeStyle, outcomeColor = text.Style{Foreground: text.ForegroundFailure}, currentTheme.failure
		labelStyle.Foreground = text.ForegroundFailure
	}
	label := text.Span{Text: toolLabel(block.ToolName), Style: labelStyle}
	column := contentColumn(width, label.Text)
	available := contentWidth(min(width, maxToolRowWidth), column)
	title := cmp.Or(block.Tool.Label, block.Tool.Arguments)

	outcome := text.AppendSpan(nil, block.Tool.Outcome, outcomeStyle)
	measures := joinDetails(diffCounts(block.Tool.Diff), elapsedDetail(elapsed))
	details := joinDetails(outcome, measures)
	room := max(available/2, available-text.Width(title)) - len(detailSeparator)
	var outcomeBelow []styledLine
	if len(outcome) > 0 && spansWidth(details) > room {
		outcomeBelow = styledLines(text.WrapSpans([]text.Span{{Text: block.Tool.Outcome}}, contentWidth(width, sideMargin)), lineStyle{foreground: outcomeColor})
		details = measures
	}
	if spansWidth(details) > room {
		details = nil
	}
	if len(details) > 0 {
		available -= spansWidth(details) + len(detailSeparator)
	}
	title = text.Truncate(title, available, true)

	lines := []styledLine{{
		label:         label,
		column:        column,
		text:          title,
		details:       details,
		detailsBehind: true,
		style:         lineStyle{foreground: currentTheme.text},
	}}
	lines = append(lines, inColumn(outcomeBelow, text.Span{}, contentColumn(width, ""))...)
	if open && title != block.Tool.Arguments {
		lines = append(lines, commandLines(block.Tool.Arguments, width)...)
	}
	if open || !isCommand(block) {
		lines = append(lines, toolOutputLines(block.Tool, width)...)
	}
	return append(lines, toolDiffLines(block.Tool.Diff, width)...)
}

func commandLines(command string, width int) []styledLine {
	prompt := mutedSpan("$")
	column := contentColumn(width, prompt.Text)
	wrapped := text.WrapSpans([]text.Span{{Text: command}}, contentWidth(width, column))
	return inColumn(styledLines(wrapped, lineStyle{foreground: currentTheme.muted}), prompt, column)
}

func diffCounts(diff []agent.ToolDiffLine) []text.Span {
	added, removed := 0, 0
	for _, line := range diff {
		switch line.Kind {
		case agent.ToolDiffLineAdded:
			added++
		case agent.ToolDiffLineRemoved:
			removed++
		}
	}

	var counts []text.Span
	if added > 0 {
		counts = append(counts, text.Span{Text: "+" + strconv.Itoa(added), Style: text.Style{Foreground: text.ForegroundAdded}})
	}
	if removed > 0 {
		if added > 0 {
			counts = append(counts, text.Span{Text: " "})
		}
		counts = append(counts, text.Span{Text: "-" + strconv.Itoa(removed), Style: text.Style{Foreground: text.ForegroundRemoved}})
	}
	return counts
}

func elapsedDetail(elapsed time.Duration) []text.Span {
	switch {
	case elapsed < time.Second:
		return nil
	case elapsed < time.Minute:
		return []text.Span{{Text: fmt.Sprintf("%.1fs", elapsed.Seconds())}}
	default:
		return []text.Span{{Text: elapsed.Truncate(time.Second).String()}}
	}
}

func toolOutputLines(tool agent.ToolPresentation, width int) []styledLine {
	if len(tool.Lines) == 0 {
		return nil
	}

	column := contentColumn(width, "")
	available := contentWidth(width, column)
	style := lineStyle{foreground: currentTheme.muted}
	lines := hardWrappedLines(sanitizeAssistantText(strings.Join(tool.Lines, "\n")), available, style)
	if omitted := len(lines) - tool.TailLines; tool.TailLines > 0 && omitted > 0 {
		marker := styledLine{text: toolOmissionMarker(omitted, available), style: style}
		lines = append([]styledLine{marker}, lines[omitted:]...)
	}
	return inColumn(lines, text.Span{}, column)
}

func toolOmissionMarker(omitted, width int) string {
	marker := fmt.Sprintf("... (%d earlier lines)", omitted)
	if text.Width(marker) <= width {
		return marker
	}
	return text.Truncate(fmt.Sprintf("... (+%d)", omitted), width, false)
}

func toolDiffLines(diff []agent.ToolDiffLine, width int) []styledLine {
	labels := make([]text.Span, len(diff))
	widest := ""
	for index, line := range diff {
		labels[index] = diffLabel(line)
		if text.Width(labels[index].Text) > text.Width(widest) {
			widest = labels[index].Text
		}
	}

	column := contentColumn(width, widest)
	var lines []styledLine
	for index, line := range diff {
		style := lineStyle{foreground: currentTheme.muted}
		switch line.Kind {
		case agent.ToolDiffLineAdded:
			style.foreground = currentTheme.added
		case agent.ToolDiffLineRemoved:
			style.foreground = currentTheme.removed
		}
		wrapped := hardWrappedLines(sanitizeAssistantText(line.Text), contentWidth(width, column), style)
		lines = append(lines, inColumn(wrapped, labels[index], column)...)
	}
	return lines
}

func diffLabel(line agent.ToolDiffLine) text.Span {
	switch line.Kind {
	case agent.ToolDiffLineAdded:
		return text.Span{Text: strconv.Itoa(line.NewLine) + " +", Style: text.Style{Foreground: text.ForegroundAdded}}
	case agent.ToolDiffLineRemoved:
		return text.Span{Text: strconv.Itoa(line.OldLine) + " -", Style: text.Style{Foreground: text.ForegroundRemoved}}
	case agent.ToolDiffLineContext:
		return mutedSpan(strconv.Itoa(line.OldLine) + "  ")
	default:
		return text.Span{}
	}
}

func isCommand(entry session.Entry) bool {
	return isToolBlock(entry.Kind) && entry.ToolName == "bash"
}

// startsOpen reports whether a command shows in full until the user closes it.
func startsOpen(entry session.Entry) bool {
	return isCommand(entry) && entry.Kind == session.EntryToolError
}

func isToolBlock(kind session.EntryKind) bool {
	return kind == session.EntryToolPending || kind == session.EntryTool || kind == session.EntryToolError
}

// spacesMarkdown reports whether the blank lines of an entry are evened out. Those
// of the user stay as typed.
func spacesMarkdown(kind session.EntryKind) bool {
	return kind != session.EntryUser
}

func markdownSource(block session.Entry) (string, bool) {
	switch block.Kind {
	case session.EntryUser:
		switch {
		case len(block.Content) == 0:
			return block.Text, true
		case block.Content.HasImage():
			return "", false
		default:
			return block.Content.Text(), true
		}
	case session.EntryAssistant, session.EntryReasoning:
		return block.Text, true
	default:
		return "", false
	}
}

func blockPresentation(kind session.EntryKind) (text.Span, lineStyle) {
	switch kind {
	case session.EntryUser:
		return text.Span{}, lineStyle{foreground: currentTheme.you, bold: true}
	case entryQueued:
		return mutedSpan("queued"), lineStyle{foreground: currentTheme.text}
	case session.EntryAssistant:
		return text.Span{}, lineStyle{foreground: currentTheme.text}
	case session.EntryReasoning:
		return text.Span{}, lineStyle{foreground: currentTheme.thought, italic: true}
	case session.EntryError:
		return text.Span{}, lineStyle{foreground: currentTheme.failure}
	default:
		return text.Span{}, lineStyle{foreground: currentTheme.muted}
	}
}
