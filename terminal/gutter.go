package terminal

import "github.com/eul-ai/eul/terminal/text"

const (
	gutterWidth = 12
	// gutterMinimumScreen is the narrowest screen with a gutter. On narrower ones
	// a label only takes the space it needs.
	gutterMinimumScreen = 60
	// maximumDetailWidth is the widest outcome shown next to a title instead of
	// below it.
	maximumDetailWidth = 30
	detailSeparator    = "  "
)

// gutterSpacing returns the space between a label and its content, and the
// space right of the content.
func gutterSpacing(width int) (gap, margin int) {
	if width < gutterMinimumScreen {
		return 1, 1
	}
	return 2, 2
}

// contentColumn returns where the content next to label starts.
func contentColumn(width int, label string) int {
	gap, _ := gutterSpacing(width)
	column := gutterWidth + gap
	if width < gutterMinimumScreen {
		column = gap
		if label != "" {
			column += text.Width(label) + gap
		}
	}
	return max(0, min(column, width-1))
}

func contentWidth(width, column int) int {
	_, margin := gutterSpacing(width)
	return max(1, width-column-margin)
}

// toolLabel shortens the names that do not fit in the gutter.
func toolLabel(name string) string {
	switch name {
	case "launch_subagents":
		return "launch"
	case "update_goal":
		return "goal"
	default:
		return name
	}
}

func mutedSpan(value string) text.Span {
	return text.Span{Text: value, Style: text.Style{Foreground: text.ForegroundMuted}}
}

// joinDetails arranges the details shown on the right of a line.
func joinDetails(details ...[]text.Span) []text.Span {
	var joined []text.Span
	for _, detail := range details {
		if len(detail) == 0 {
			continue
		}
		if len(joined) > 0 {
			joined = append(joined, text.Span{Text: detailSeparator})
		}
		joined = append(joined, detail...)
	}
	return joined
}

func spansWidth(spans []text.Span) int {
	return text.Width(text.Plain(spans))
}

// reserveDetails returns the details that fit next to a title, and the width
// left for that title.
func reserveDetails(details []text.Span, available int) ([]text.Span, int) {
	width := spansWidth(details) + len(detailSeparator)
	if len(details) == 0 || width > available/2 {
		return nil, available
	}
	return details, available - width
}
