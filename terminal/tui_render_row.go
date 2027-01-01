package terminal

import (
	"slices"
	"strconv"
	"strings"

	"github.com/eul-ai/eul/terminal/text"
)

const (
	ansiReset           = "\x1b[0m"
	ansiBold            = "\x1b[1m"
	ansiNormalIntensity = "\x1b[22m"
	ansiItalic          = "\x1b[3m"
	ansiNotItalic       = "\x1b[23m"
	ansiUnderline       = "\x1b[4m"
	ansiNotUnderline    = "\x1b[24m"
	ansiReverse         = "\x1b[7m"
	ansiNotReverse      = "\x1b[27m"
)

type textStyle struct {
	foreground terminalColor
	bold       bool
	italic     bool
	underline  bool
	link       string
	reversed   bool
}

// textRun styles the text from the end of the previous run up to end.
type textRun struct {
	end   int
	style textStyle
}

// screenRow is a row of text that fills the width of the screen.
type screenRow struct {
	text  string
	runs  []textRun
	style lineStyle
	// content are the cells between the label and the details.
	content cellRange
}

func (style textStyle) withSpan(span text.Style) textStyle {
	switch span.Foreground {
	case text.ForegroundStrong:
		style.foreground = currentTheme.strong
	case text.ForegroundMuted:
		style.foreground = currentTheme.muted
	case text.ForegroundHeading:
		style.foreground = currentTheme.heading
	case text.ForegroundTool:
		style.foreground = currentTheme.tool
	case text.ForegroundYou:
		style.foreground = currentTheme.you
	case text.ForegroundWorking:
		style.foreground = currentTheme.working
	case text.ForegroundWarning:
		style.foreground = currentTheme.warning
	case text.ForegroundFailure:
		style.foreground = currentTheme.failure
	case text.ForegroundAdded:
		style.foreground = currentTheme.added
	case text.ForegroundRemoved:
		style.foreground = currentTheme.removed
	}
	if span.Code {
		style.foreground = currentTheme.code
	}
	style.bold = style.bold || span.Bold
	style.italic = style.italic || span.Italic
	style.underline = style.underline || span.Underline
	style.link = span.Link
	if style.link != "" {
		style.foreground = currentTheme.link
		style.underline = true
	}
	return style
}

// appendRun extends the last run when it has the same style, so that rows that
// look the same are equal.
func appendRun(runs []textRun, end int, style textStyle) []textRun {
	last := len(runs) - 1
	switch {
	case end == 0 || last >= 0 && end <= runs[last].end:
		return runs
	case last >= 0 && runs[last].style == style:
		runs[last].end = end
		return runs
	default:
		return append(runs, textRun{end: end, style: style})
	}
}

func (row screenRow) equal(other screenRow) bool {
	return row.text == other.text && row.style == other.style && slices.Equal(row.runs, other.runs)
}

// reverse returns the row with the cells in columns reversed.
func (row screenRow) reverse(columns cellRange) screenRow {
	start, end := cellOffset(row.text, columns.start), cellOffset(row.text, columns.end)
	var runs []textRun
	for _, run := range row.runs {
		reversed := run.style
		reversed.reversed = true
		runs = appendRun(runs, min(run.end, start), run.style)
		runs = appendRun(runs, min(run.end, end), reversed)
		runs = appendRun(runs, run.end, run.style)
	}
	row.runs = runs
	return row
}

// cellOffset returns where the character at column starts in line.
func cellOffset(line string, column int) int {
	position := 0
	for index, character := range line {
		width := text.RuneWidth(character)
		if width > 0 && position >= column {
			return index
		}
		position += width
	}
	return len(line)
}

func (row screenRow) write(output *strings.Builder) {
	output.WriteString(ansiForeground(row.style.foreground))
	start := 0
	current := textStyle{foreground: row.style.foreground}
	for _, run := range row.runs {
		writeTextStyle(output, run.style, current)
		output.WriteString(row.text[start:run.end])
		start, current = run.end, run.style
	}
	if current.link != "" {
		writeLink(output, "")
	}
	output.WriteString(ansiReset)
}

func writeTextStyle(output *strings.Builder, next, current textStyle) {
	if next.foreground != current.foreground {
		output.WriteString(ansiForeground(next.foreground))
	}
	writeAttribute(output, next.bold, current.bold, ansiBold, ansiNormalIntensity)
	writeAttribute(output, next.italic, current.italic, ansiItalic, ansiNotItalic)
	writeAttribute(output, next.underline, current.underline, ansiUnderline, ansiNotUnderline)
	if next.link != current.link {
		writeLink(output, next.link)
	}
	writeAttribute(output, next.reversed, current.reversed, ansiReverse, ansiNotReverse)
}

func writeLink(output *strings.Builder, link string) {
	output.WriteString("\x1b]8;;")
	output.WriteString(link)
	output.WriteString("\x1b\\")
}

func writeAttribute(output *strings.Builder, next, current bool, on, off string) {
	switch {
	case next && !current:
		output.WriteString(on)
	case current && !next:
		output.WriteString(off)
	}
}

func writeCursorPosition(output *strings.Builder, row, column int) {
	output.WriteString("\x1b[")
	output.WriteString(strconv.Itoa(row))
	output.WriteByte(';')
	output.WriteString(strconv.Itoa(column))
	output.WriteByte('H')
}
