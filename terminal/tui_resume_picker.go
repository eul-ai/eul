package terminal

import (
	"strings"

	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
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

func (p *resumePicker) render(_, height int) []styledLine {
	style := lineStyle{foreground: currentTheme.muted}
	if len(p.items) == 0 {
		return []styledLine{{text: "  no saved sessions", style: style}}
	}

	return renderPickerRows(p.pickerList, height, func(summary session.Summary, _ int) styledLine {
		detail := summary.ID + " · " + summary.UpdatedAt.Local().Format("Jan 2 15:04")
		if summary.Active {
			detail += " · interrupted"
		}
		return styledLine{text: resumeSummaryLabel(summary), rightText: detail, style: style}
	})
}

func resumeSummaryLabel(summary session.Summary) string {
	if description := strings.TrimSpace(summary.Description); description != "" {
		return description
	}
	return summary.ID
}
