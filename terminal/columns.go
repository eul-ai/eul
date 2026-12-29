package terminal

import "github.com/eul-ai/eul/terminal/text"

const (
	// sideMargin is the space left and right of all text.
	sideMargin = 1
	// maxToolRowWidth keeps tool calls short in wide windows, unless they fail.
	maxToolRowWidth = 100
	detailSeparator = "  "
)

// contentColumn returns where the content next to label starts.
func contentColumn(width int, label string) int {
	column := sideMargin
	if label != "" {
		column += text.Width(label) + 1
	}
	return max(0, min(column, width-1))
}

func contentWidth(width, column int) int {
	return max(1, width-column-sideMargin)
}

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
