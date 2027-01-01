package terminal

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

const (
	maximumPermissionHeight = 12
	permissionPause         = 500 * time.Millisecond
)

type permissionOption struct {
	decision   session.PermissionDecision
	label      string
	shortLabel string
	keyWord    string
}

func (option permissionOption) key() string {
	return strings.ToLower(option.keyWord[:1])
}

// permissionOptions leaves out allowing for the session when the request is to
// run without the sandbox, which takes a new approval every time.
func permissionOptions(request sandbox.AccessRequest) []permissionOption {
	once := permissionOption{decision: session.PermissionAllowOnce, label: "Allow once", keyWord: "Allow"}
	deny := permissionOption{decision: session.PermissionDenyOnce, label: "Deny", keyWord: "Deny"}
	if request.Unsandboxed {
		return []permissionOption{once, deny}
	}

	var access []string
	if request.Network {
		access = append(access, "network access")
	}
	if len(request.Write) > 0 {
		access = append(access, "changes in "+permissionFolders(request))
	}
	return []permissionOption{once, {
		decision:   session.PermissionAllowSession,
		label:      "Allow " + strings.Join(access, " and ") + " for this session",
		shortLabel: "Allow for this session",
		keyWord:    "session",
	}, deny}
}

// permissionPrompt asks about the first of the session's pending requests.
type permissionPrompt struct {
	requests []*session.PermissionRequest
	options  pickerList[permissionOption]
	scroll   int
	shown    time.Time
}

func (p *permissionPrompt) active() bool {
	return len(p.requests) > 0
}

// follow shows the pending requests, starting over when the first one changes.
func (p *permissionPrompt) follow(requests []*session.PermissionRequest) {
	switch {
	case len(requests) == 0:
		*p = permissionPrompt{}
	case !p.active() || requests[0] != p.requests[0]:
		*p = permissionPrompt{
			options: pickerList[permissionOption]{items: permissionOptions(requests[0].AccessRequest)},
			shown:   time.Now(),
		}
	}
	p.requests = requests
}

// handleKey reports the user's decision once there is one. It ignores keys right
// after a request appears, because they were meant for the input.
func (p *permissionPrompt) handleKey(key keys.Event, width, height int) (session.PermissionDecision, bool) {
	if time.Since(p.shown) < permissionPause {
		return session.PermissionDenyOnce, false
	}

	switch key.Code {
	case keys.Text:
		pressed := strings.ToLower(strings.TrimSpace(key.Text))
		for _, option := range p.options.items {
			if option.key() == pressed {
				return option.decision, true
			}
		}
	case keys.Enter:
		selected, ok := p.options.current()
		return selected.decision, ok
	case keys.Escape, keys.CtrlC:
		return session.PermissionDenyOnce, true
	case keys.Up, keys.ShiftTab:
		p.options.move(-1)
	case keys.Down, keys.Tab:
		p.options.move(1)
	case keys.PageUp:
		p.scrollPages(-1, width, height)
	case keys.PageDown:
		p.scrollPages(1, width, height)
	}
	return session.PermissionDenyOnce, false
}

func (p *permissionPrompt) scrollPages(pages, width, height int) {
	rows := p.layout(width, height).commandRows
	maximum := max(0, len(p.command(width))-rows)
	p.scroll = max(0, min(maximum, p.scroll+pages*max(1, rows-1)))
}

func permissionNeed(request sandbox.AccessRequest) string {
	write := "to change files in " + permissionFolders(request)
	switch {
	case request.Unsandboxed:
		return "Needs to run without the sandbox, so it can change and reach everything you can"
	case request.Network && len(request.Write) > 0:
		return "Needs network access and " + write
	case request.Network:
		return "Needs network access"
	default:
		return "Needs " + write
	}
}

func permissionFolders(request sandbox.AccessRequest) string {
	folders := make([]string, len(request.Write))
	for index, folder := range request.Write {
		folders[index] = replaceControls(shortenHome(folder))
	}
	return strings.Join(folders, ", ")
}

func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == home {
		return "~"
	}
	if inHome, found := strings.CutPrefix(path, home+"/"); found {
		return "~/" + inHome
	}
	return path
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

type permissionLayout struct {
	commandRows int
	notes       []styledLine
	noteRows    int
	optionRows  int
}

// layout gives the command the rows that the notes and options leave: at least
// one unless only an option fits.
func (p *permissionPrompt) layout(width, height int) permissionLayout {
	optionRows := max(min(height, 1), min(len(p.options.items), height-2))
	remaining := height - optionRows
	notes := p.notes(width)
	if len(notes) < remaining-1 {
		notes = append(notes, styledLine{})
	}
	noteRows := max(0, min(len(notes), remaining-1))
	return permissionLayout{
		commandRows: remaining - noteRows,
		notes:       notes,
		noteRows:    noteRows,
		optionRows:  optionRows,
	}
}

func (p *permissionPrompt) render(width, height int) []styledLine {
	layout := p.layout(width, height)
	lines := linesFrom(p.command(width), p.scroll, layout.commandRows)
	lines = append(lines, linesFrom(layout.notes, 0, layout.noteRows)...)
	return append(lines, p.renderOptions(width, layout.optionRows)...)
}

// linesFrom returns the lines that fit in height, ending with the number of
// lines that follow them.
func linesFrom(lines []styledLine, start, height int) []styledLine {
	start = max(0, min(start, len(lines)-height))
	end := min(len(lines), start+height)
	visible := slices.Clone(lines[start:end])
	if end < len(lines) && height > 1 {
		visible[height-1] = styledLine{
			column: visible[height-1].column,
			text:   fmt.Sprintf("… %d more lines", len(lines)-end+1),
			style:  lineStyle{foreground: currentTheme.muted},
		}
	}
	return visible
}

func (p *permissionPrompt) command(width int) []styledLine {
	style := lineStyle{foreground: currentTheme.strong, bold: true}
	return permissionText(shortenHome(p.requests[0].Subject), style, width, 0)
}

func (p *permissionPrompt) notes(width int) []styledLine {
	request := p.requests[0]
	style := lineStyle{foreground: currentTheme.warning}
	if request.Unsandboxed {
		style.foreground = currentTheme.failure
	}

	position := ""
	if len(p.requests) > 1 {
		position = fmt.Sprintf("1 of %d", len(p.requests))
	}
	lines := permissionText(permissionNeed(request.AccessRequest), style, width, len(detailSeparator)+len(position))
	if position != "" {
		lines[0].details = []text.Span{{Text: position}}
	}
	if request.ReviewReason != "" {
		lines = append(lines, permissionText(request.ReviewReason, lineStyle{foreground: currentTheme.muted}, width, 0)...)
	}
	return lines
}

func permissionText(content string, style lineStyle, width, reserved int) []styledLine {
	column := contentColumn(width, "")
	wrapped := text.Wrap(sanitizeAssistantText(content), max(1, contentWidth(width, column)-reserved))
	lines := make([]styledLine, len(wrapped))
	for index, line := range wrapped {
		lines[index] = styledLine{column: column, text: line, style: style}
	}
	return lines
}

func (p *permissionPrompt) renderOptions(width, height int) []styledLine {
	available := contentWidth(width, contentColumn(width, pickerMarker))
	return renderPickerRows(p.options, width, height, func(option permissionOption, _ int, style text.Style) styledLine {
		label := option.label
		if option.shortLabel != "" && text.Width(label) > available {
			label = option.shortLabel
		}
		key := strings.LastIndex(label, option.keyWord)
		underlined := style
		underlined.Underline = true
		return styledLine{spans: []text.Span{
			{Text: label[:key], Style: style},
			{Text: label[key : key+1], Style: underlined},
			{Text: label[key+1:], Style: style},
		}}
	})
}
