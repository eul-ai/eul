package terminal

import (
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
}

// conversationMarkdown is the source that a number of rows were rendered from.
type conversationMarkdown struct {
	source string
	rows   int
}

type renderedConversationBlock struct {
	block session.Entry
	rows  []conversationRow
}

func newConversationRow(line styledLine, width int) conversationRow {
	return conversationRow{screen: line.fit(width), breakBefore: line.breakBefore}
}

func renderConversationBlock(block session.Entry, width int) renderedConversationBlock {
	sanitized := sanitizeEntry(block)
	lines := conversationBlockLines(sanitized, width)
	var markdown *conversationMarkdown
	if source, ok := markdownSource(sanitized); ok && source != "" {
		markdown = &conversationMarkdown{source: source, rows: len(lines)}
	}

	rows := make([]conversationRow, len(lines))
	for index, line := range lines {
		rows[index] = newConversationRow(line, width)
		rows[index].markdown = markdown
		rows[index].markdownRow = index
	}
	return renderedConversationBlock{block: block, rows: rows}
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

func conversationBlockLines(block session.Entry, width int) []styledLine {
	if isToolBlock(block.Kind) {
		return toolConversationLines(block, width)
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
	case isMarkdown:
		lines = markdownConversationLines(markdown, available, style)
	case block.Kind == session.EntryUser:
		lines = styledLines(text.WrapSpans(contentDisplaySpans(block.Content), available), style)
	default:
		lines = styledLines(text.WrapSpans([]text.Span{{Text: block.Text}}, available), style)
	}
	return inColumn(lines, label, column)
}

func markdownConversationLines(source string, width int, style lineStyle) []styledLine {
	lines := text.WrapMarkdown(source, width)
	styled := styledLines(lines, style)
	for index, line := range lines {
		switch {
		case line.FencedCode:
			styled[index].style.foreground = currentTheme.strong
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

// toolConversationLines shows what a tool works on, how it went, and its
// output.
func toolConversationLines(block session.Entry, width int) []styledLine {
	outcomeStyle, outcomeColor := text.Style{Foreground: text.ForegroundMuted}, currentTheme.muted
	if block.Kind == session.EntryToolError {
		outcomeStyle, outcomeColor = text.Style{Foreground: text.ForegroundFailure}, currentTheme.failure
	}
	label := text.Span{Text: toolLabel(block.ToolName), Style: outcomeStyle}
	column := contentColumn(width, label.Text)
	available := contentWidth(width, column)

	outcome := text.AppendSpan(nil, block.Tool.Outcome, outcomeStyle)
	measures := joinDetails(diffCounts(block.Tool.Diff), elapsedDetail(block.Tool.Elapsed))
	details, titleWidth := reserveDetails(joinDetails(outcome, measures), available)
	var outcomeBelow []styledLine
	if len(outcome) > 0 && (details == nil || spansWidth(outcome) > maximumDetailWidth) {
		outcomeBelow = styledLines(text.WrapSpans([]text.Span{{Text: block.Tool.Outcome}}, available), lineStyle{foreground: outcomeColor})
		details, titleWidth = reserveDetails(measures, available)
	}

	title := styledLines(text.WrapSpans([]text.Span{{Text: block.Tool.Arguments}}, titleWidth), lineStyle{foreground: currentTheme.text})
	title[0].details = details

	lines := inColumn(append(title, outcomeBelow...), label, column)
	lines = append(lines, toolOutputLines(block.Tool, width)...)
	return append(lines, toolDiffLines(block.Tool.Diff, width)...)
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
	case elapsed <= 0:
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
		return text.Span{Text: "+ " + strconv.Itoa(line.NewLine), Style: text.Style{Foreground: text.ForegroundAdded}}
	case agent.ToolDiffLineRemoved:
		return text.Span{Text: "- " + strconv.Itoa(line.OldLine), Style: text.Style{Foreground: text.ForegroundRemoved}}
	case agent.ToolDiffLineContext:
		return mutedSpan(strconv.Itoa(line.OldLine))
	default:
		return text.Span{}
	}
}

func isToolBlock(kind session.EntryKind) bool {
	return kind == session.EntryToolPending || kind == session.EntryTool || kind == session.EntryToolError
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
	case session.EntryAssistant:
		return block.Text, true
	case session.EntryReasoning:
		return strings.Trim(block.Text, "\n"), true
	default:
		return "", false
	}
}

func blockPresentation(kind session.EntryKind) (text.Span, lineStyle) {
	switch kind {
	case session.EntryUser:
		return youLabel(), lineStyle{foreground: currentTheme.strong, bold: true}
	case entryQueued:
		return mutedSpan("queued"), lineStyle{foreground: currentTheme.text}
	case session.EntryAssistant:
		return text.Span{}, lineStyle{foreground: currentTheme.text}
	case session.EntryReasoning:
		return text.Span{}, lineStyle{foreground: currentTheme.muted, italic: true}
	case session.EntryError:
		return text.Span{Text: "error", Style: text.Style{Bold: true, Foreground: text.ForegroundFailure}}, lineStyle{foreground: currentTheme.failure}
	default:
		return text.Span{}, lineStyle{foreground: currentTheme.muted}
	}
}

func youLabel() text.Span {
	return text.Span{Text: "you", Style: text.Style{Bold: true, Foreground: text.ForegroundYou}}
}
