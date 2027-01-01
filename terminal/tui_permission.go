package terminal

import (
	"fmt"
	"strings"

	"github.com/eul-ai/eul/sandbox"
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

// buttons returns the possible decisions. Running without the sandbox cannot be
// allowed for the session.
func (p *permissionPrompt) buttons() []permissionButton {
	if p.requests[0].Unsandboxed {
		return permissionButtons[:session.PermissionAllowSession]
	}
	return permissionButtons[:]
}

// handleKey reports the user's decision once there is one.
func (p *permissionPrompt) handleKey(key keys.Event, width, height int) (session.PermissionDecision, bool) {
	buttons := p.buttons()
	count := session.PermissionDecision(len(buttons))

	switch key.Code {
	case keys.Text:
		pressed := strings.ToLower(strings.TrimSpace(key.Text))
		for decision, button := range buttons {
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
		p.scrollBy(-permissionBodyHeight(height), width, height)
	case keys.PageDown:
		p.scrollBy(permissionBodyHeight(height), width, height)
	}
	return session.PermissionDenyOnce, false
}

func (p *permissionPrompt) scrollBy(rows, width, height int) {
	maximum := max(0, len(p.body(width))-permissionBodyHeight(height))
	p.scroll = max(0, min(maximum, p.scroll+rows))
}

// body lists the review's reason and the requested folders before the command or
// path, so that a long command cannot push them out of view.
func (p *permissionPrompt) body(width int) []styledLine {
	column := contentColumn(width, "")
	var lines []styledLine
	add := func(content string, style lineStyle) {
		for _, line := range text.Wrap(sanitizeAssistantText(content), contentWidth(width, column)) {
			lines = append(lines, styledLine{column: column, text: line, style: style})
		}
	}

	request := p.requests[0]
	if request.ReviewReason != "" {
		add("Review: "+request.ReviewReason, lineStyle{foreground: currentTheme.muted})
	}
	for _, folder := range request.Write {
		add("write to "+folder, lineStyle{foreground: currentTheme.warning})
	}
	add(request.Subject, lineStyle{foreground: currentTheme.strong, bold: true})
	return lines
}

func permissionDescription(request sandbox.AccessRequest) string {
	switch {
	case request.Unsandboxed:
		return "This needs to run outside the sandbox:"
	case request.Network && len(request.Write) > 0:
		return "This needs network access and to change files elsewhere:"
	case request.Network:
		return "This needs network access:"
	default:
		return "This needs to change files outside the project:"
	}
}

func permissionNotice(request sandbox.AccessRequest) string {
	if request.Unsandboxed {
		return "It can change and reach everything your account can."
	}
	return "Allowing it for the session covers later commands and edits too."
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

// permissionPanel arranges a prompt of the given height around the body,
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

func permissionBodyHeight(height int) int {
	above, below := permissionPanel(height, styledLine{}, styledLine{}, styledLine{})
	return max(0, height-len(above)-len(below))
}

func (p *permissionPrompt) render(width, height int) []styledLine {
	muted := lineStyle{foreground: currentTheme.muted}
	request := p.requests[0].AccessRequest
	body := p.body(width)
	visible := permissionBodyHeight(height)
	start := min(p.scroll, max(0, len(body)-visible))
	end := min(len(body), start+visible)

	label := text.Span{Text: "allow?", Style: text.Style{Bold: true, Foreground: text.ForegroundWarning}}
	column := contentColumn(width, "")
	description := styledLine{label: label, column: contentColumn(width, label.Text), text: permissionDescription(request)}
	if len(p.requests) > 1 {
		description.details = []text.Span{{Text: fmt.Sprintf("1 of %d", len(p.requests))}}
	}
	notice := styledLine{column: column, text: permissionNotice(request), style: muted}
	if len(body) > visible {
		notice.details = []text.Span{{Text: fmt.Sprintf("lines %d–%d of %d", start+1, end, len(body))}}
	}

	lines, below := permissionPanel(height, description, notice, p.buttonLine(width))
	lines = append(lines, body[start:end]...)
	return append(lines, below...)
}

func (p *permissionPrompt) buttonLine(width int) styledLine {
	column := contentColumn(width, "")
	spans := p.buttonSpans("   ")
	if spansWidth(spans) > contentWidth(width, column) {
		spans = p.buttonSpans("")
	}
	return styledLine{column: column, spans: spans, style: lineStyle{foreground: currentTheme.muted}}
}

func (p *permissionPrompt) buttonSpans(separator string) []text.Span {
	buttons := p.buttons()
	spans := make([]text.Span, len(buttons))
	for index, button := range buttons {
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
