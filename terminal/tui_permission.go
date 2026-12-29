package terminal

import (
	"fmt"
	"strings"

	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

const maximumPermissionHeight = 12

type permissionButton struct {
	key        string
	label      string
	foreground text.Foreground
}

var permissionButtons = [...]permissionButton{
	session.PermissionDenyOnce:     {key: "d", label: "[d]eny once", foreground: text.ForegroundFailure},
	session.PermissionAllowOnce:    {key: "a", label: "[a]llow once", foreground: text.ForegroundYou},
	session.PermissionAllowSession: {key: "s", label: "allow for [s]ession", foreground: text.ForegroundYou},
}

// permissionPrompt asks about the first of the session's pending requests.
type permissionPrompt struct {
	requests []*session.PermissionRequest
	selected session.PermissionDecision
	scroll   int
}

func (p *permissionPrompt) active() bool {
	return len(p.requests) > 0
}

// follow shows the pending requests, starting over when the first one changes.
func (p *permissionPrompt) follow(requests []*session.PermissionRequest) {
	if len(requests) == 0 || !p.active() || requests[0] != p.requests[0] {
		*p = permissionPrompt{}
	}
	p.requests = requests
}

// handleKey reports the user's decision once there is one.
func (p *permissionPrompt) handleKey(key keys.Event, width, height int) (session.PermissionDecision, bool) {
	const count = session.PermissionDecision(len(permissionButtons))

	switch key.Code {
	case keys.Text:
		pressed := strings.ToLower(strings.TrimSpace(key.Text))
		for decision, button := range permissionButtons {
			if button.key == pressed {
				return session.PermissionDecision(decision), true
			}
		}
	case keys.Enter:
		return p.selected, true
	case keys.Escape, keys.CtrlC:
		return session.PermissionDenyOnce, true
	case keys.Left:
		p.selected -= min(p.selected, 1)
	case keys.Right:
		p.selected = min(p.selected+1, count-1)
	case keys.Tab:
		p.selected = (p.selected + 1) % count
	case keys.ShiftTab:
		p.selected = (p.selected + count - 1) % count
	case keys.Up:
		p.scrollBy(-1, width, height)
	case keys.Down:
		p.scrollBy(1, width, height)
	case keys.PageUp:
		p.scrollBy(-permissionCommandHeight(height), width, height)
	case keys.PageDown:
		p.scrollBy(permissionCommandHeight(height), width, height)
	}
	return session.PermissionDenyOnce, false
}

func (p *permissionPrompt) scrollBy(rows, width, height int) {
	maximum := max(0, len(p.commandLines(width))-permissionCommandHeight(height))
	p.scroll = max(0, min(maximum, p.scroll+rows))
}

func (p *permissionPrompt) commandLines(width int) []string {
	command := sanitizeAssistantText(p.requests[0].Command)
	return text.Wrap(command, contentWidth(width, contentColumn(width, "")))
}

// permissionHeight returns the height of the prompt when available rows are
// left for the conversation, the input box and the status.
func permissionHeight(available int) int {
	switch {
	case available <= 1:
		return 0
	case available < 5:
		return 1
	default:
		return min(maximumPermissionHeight, available-3)
	}
}

// permissionPanel arranges a prompt of the given height around the command,
// which gets the rows that remain: at least one unless only the buttons fit.
func permissionPanel(height int, description, notice, buttons styledLine) (above, below []styledLine) {
	switch {
	case height <= 2:
		return nil, []styledLine{buttons}
	case height == 3:
		return []styledLine{description}, []styledLine{buttons}
	case height == 4:
		return []styledLine{description}, []styledLine{notice, buttons}
	default:
		return []styledLine{description}, []styledLine{notice, {}, buttons}
	}
}

func permissionCommandHeight(height int) int {
	above, below := permissionPanel(height, styledLine{}, styledLine{}, styledLine{})
	return max(0, height-len(above)-len(below))
}

func (p *permissionPrompt) render(width, height int) []styledLine {
	muted := lineStyle{foreground: currentTheme.muted}
	command := p.commandLines(width)
	visible := permissionCommandHeight(height)
	start := min(p.scroll, max(0, len(command)-visible))
	end := min(len(command), start+visible)

	label := text.Span{Text: "allow?", Style: text.Style{Bold: true, Foreground: text.ForegroundWarning}}
	column := contentColumn(width, "")
	description := styledLine{label: label, column: contentColumn(width, label.Text), text: "This needs network access:"}
	if len(p.requests) > 1 {
		description.details = []text.Span{{Text: fmt.Sprintf("1 of %d", len(p.requests))}}
	}
	notice := styledLine{column: column, text: "Everything it starts will have network access too.", style: muted}
	if len(command) > visible {
		notice.details = []text.Span{{Text: fmt.Sprintf("lines %d–%d of %d", start+1, end, len(command))}}
	}

	lines, below := permissionPanel(height, description, notice, p.buttons(width))
	for _, line := range command[start:end] {
		lines = append(lines, styledLine{column: column, text: line, style: lineStyle{foreground: currentTheme.strong, bold: true}})
	}
	return append(lines, below...)
}

func (p *permissionPrompt) buttons(width int) styledLine {
	column := contentColumn(width, "")
	spans := p.buttonSpans("   ")
	if spansWidth(spans) > contentWidth(width, column) {
		spans = p.buttonSpans("")
	}
	return styledLine{column: column, spans: spans, style: lineStyle{foreground: currentTheme.muted}}
}

func (p *permissionPrompt) buttonSpans(separator string) []text.Span {
	spans := make([]text.Span, len(permissionButtons))
	for index, button := range permissionButtons {
		span := text.Span{Text: "  " + button.label}
		if session.PermissionDecision(index) == p.selected {
			span = text.Span{Text: "› " + button.label, Style: text.Style{Bold: true, Foreground: button.foreground}}
		}
		if index > 0 {
			span.Text = separator + span.Text
		}
		spans[index] = span
	}
	return spans
}
