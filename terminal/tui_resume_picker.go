package terminal

import (
	"strings"

	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

// resumePicker lists the saved sessions.
type resumePicker struct {
	pickerList[session.Summary]
	active bool
}

func (p *resumePicker) open(summaries []session.Summary) {
	*p = resumePicker{pickerList: pickerList[session.Summary]{items: summaries}, active: true}
}

func (p *resumePicker) clear() {
	*p = resumePicker{}
}

// handleKey also returns the ID of the session to resume once one is chosen.
func (p *resumePicker) handleKey(key keys.Event) (string, bool) {
	switch key.Code {
	case keys.Up:
		p.move(-1)
	case keys.Down:
		p.move(1)
	case keys.Enter:
		summary, _ := p.current()
		return summary.ID, true
	case keys.Escape:
		p.clear()
	case keys.EOF, keys.CtrlC, keys.CtrlD:
		return "", false
	}
	return "", true
}

func (p *resumePicker) height() int {
	return max(1, min(pickerMaxVisible, len(p.items)))
}

func (p *resumePicker) render(width, height int) []styledLine {
	if len(p.items) == 0 {
		return emptyPickerRow(width, "no saved sessions")
	}

	available := contentWidth(width, contentColumn(width, pickerMarker))
	return renderPickerRows(p.pickerList, width, height, func(summary session.Summary, _ int, style text.Style) styledLine {
		name := resumeSummaryLabel(summary)
		detail := summary.UpdatedAt.Local().Format("Jan 2 15:04")
		if summary.Active {
			detail += " · interrupted"
		}
		if withID := summary.ID + " · " + detail; text.Width(name)+len(detailSeparator)+text.Width(withID) <= available {
			detail = withID
		}
		return styledLine{
			spans:   []text.Span{{Text: text.Truncate(name, available-len(detailSeparator)-text.Width(detail), true), Style: style}},
			details: []text.Span{{Text: detail}},
		}
	})
}

func resumeSummaryLabel(summary session.Summary) string {
	if description := strings.TrimSpace(summary.Description); description != "" {
		return description
	}
	return summary.ID
}
