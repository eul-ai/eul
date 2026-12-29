package terminal

import (
	"strings"

	"github.com/eul-ai/eul/terminal/text"
)

type lineStyle struct {
	foreground terminalColor
	bold       bool
	italic     bool
}

// styledLine is a line of content that starts at column, with a label before it.
// Its details are at the right edge, or behind the content. The first indent cells
// of the content only lay it out.
type styledLine struct {
	label         text.Span
	column        int
	indent        int
	text          string
	spans         []text.Span
	details       []text.Span
	detailsBehind bool
	style         lineStyle
	breakBefore   text.Break
}

func (line styledLine) baseStyle() lineStyle {
	if line.style == (lineStyle{}) {
		return lineStyle{foreground: currentTheme.text}
	}
	return line.style
}

// inColumn starts all lines at column and puts label before the first one.
func inColumn(lines []styledLine, label text.Span, column int) []styledLine {
	for index := range lines {
		lines[index].column = column
	}
	if len(lines) > 0 {
		lines[0].label = label
	}
	return lines
}

// fit lays the line out over the whole width.
func (line styledLine) fit(width int) screenRow {
	column := min(line.column, width)
	labelWidth := max(0, column-1)
	label := text.Truncate(line.label.Text, labelWidth, false)
	remaining := min(contentWidth(width, column), width-column)
	margin := width - column - remaining
	details := text.TruncateSpans(line.details, remaining)
	remaining -= spansWidth(details)
	limit := remaining
	if len(details) > 0 {
		limit = max(0, remaining-len(detailSeparator))
	}

	style := line.baseStyle()
	base := textStyle{foreground: style.foreground, bold: style.bold, italic: style.italic}
	muted := textStyle{foreground: currentTheme.muted}
	var value strings.Builder
	var runs []textRun
	write := func(part string, style textStyle) {
		value.WriteString(part)
		runs = appendRun(runs, value.Len(), style)
	}

	write(strings.Repeat(" ", labelWidth-text.Width(label)), base)
	write(label, muted.withSpan(line.label.Style))
	write(strings.Repeat(" ", column-labelWidth), base)
	content := cellRange{start: column, end: column}
	if len(line.spans) == 0 {
		plain := text.Truncate(line.text, limit, true)
		content.end += text.Width(plain)
		write(plain, base)
	}
	for _, span := range text.TruncateSpans(line.spans, limit) {
		content.end += text.Width(span.Text)
		write(span.Text, base.withSpan(span.Style))
	}
	gap := remaining - (content.end - content.start)
	if line.detailsBehind {
		behind := min(gap, len(detailSeparator))
		margin += gap - behind
		gap = behind
	}
	write(strings.Repeat(" ", gap), base)
	for _, span := range details {
		write(span.Text, muted.withSpan(span.Style))
	}
	write(strings.Repeat(" ", margin), base)
	content.start = min(content.end, content.start+line.indent)
	return screenRow{text: value.String(), runs: runs, style: style, content: content}
}
