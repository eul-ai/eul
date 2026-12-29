package terminal

import (
	"strings"

	"github.com/eul-ai/eul/terminal/text"
)

type lineStyle struct {
	foreground      terminalColor
	background      terminalColor
	paintBackground bool
	bold            bool
	italic          bool
}

type styledLine struct {
	prefixText       string
	prefixForeground *terminalColor
	text             string
	rightText        string
	rightForeground  *terminalColor
	spans            []text.Span
	style            lineStyle
	padding          int
	breakBefore      text.Break
}

func (line styledLine) baseStyle() lineStyle {
	if line.style == (lineStyle{}) {
		return lineStyle{foreground: currentTheme.foreground}
	}
	return line.style
}

// fit lays the line out over the whole width.
func (line styledLine) fit(width int) screenRow {
	leftPadding := min(line.padding, width)
	rightPadding := min(line.padding, width-leftPadding)
	contentWidth := width - leftPadding - rightPadding
	right := text.Truncate(line.rightText, contentWidth, false)
	remaining := contentWidth - text.Width(right)
	prefix := text.Truncate(line.prefixText, remaining, false)
	remaining -= text.Width(prefix)

	style := line.baseStyle()
	base := textStyle{foreground: style.foreground, bold: style.bold, italic: style.italic}
	var value strings.Builder
	var runs []textRun
	write := func(part string, style textStyle) {
		value.WriteString(part)
		runs = appendRun(runs, value.Len(), style)
	}

	write(strings.Repeat(" ", leftPadding), base)
	write(prefix, base.colored(line.prefixForeground))
	if len(line.spans) == 0 {
		plain := text.Truncate(line.text, remaining, false)
		remaining -= text.Width(plain)
		write(plain, base)
	}
	for _, span := range text.TruncateSpans(line.spans, remaining) {
		remaining -= text.Width(span.Text)
		write(span.Text, base.withSpan(span.Style))
	}
	write(strings.Repeat(" ", remaining), base)
	write(right, base.colored(line.rightForeground))
	write(strings.Repeat(" ", rightPadding), base)
	return screenRow{text: value.String(), runs: runs, style: style}
}
