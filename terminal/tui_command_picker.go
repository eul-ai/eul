package terminal

import (
	"slices"
	"strings"
	"unicode"

	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

const (
	descriptionGap      = 3
	minDescriptionWidth = 30
)

type commandCompletion struct {
	text               string
	description        string
	availableDuringRun bool
}

// commandPicker completes the command at the start of the input. It is inline
// when its only match is shown behind the cursor instead of in a list.
type commandPicker struct {
	pickerList[commandCompletion]
	completions []commandCompletion
	query       string
	start       int
	end         int
	inline      bool
	active      bool
	dismissed   bool
}

// refresh follows the command at the cursor. Only reopen shows a picker that
// is closed.
func (p *commandPicker) refresh(input *editor, running, reopen bool) {
	start, end, query, ok := commandReference(input.references(), input.cursor)
	switch {
	case !ok:
		p.clear()
		return
	case !p.active && !reopen:
		return
	}

	matches := make([]commandCompletion, 0, len(p.completions))
	for _, completion := range p.completions {
		if (!running || completion.availableDuringRun) && strings.HasPrefix(completion.text, query) {
			matches = append(matches, completion)
		}
	}
	if len(matches) == 0 {
		p.clear()
		return
	}

	selected, _ := p.current()
	p.items = matches
	p.selected = max(0, slices.IndexFunc(matches, func(match commandCompletion) bool {
		return match.text == selected.text
	}))
	p.query, p.start, p.end = query, start, end
	p.inline = len(matches) == 1 && input.cursor == len(input.items)
	p.active, p.dismissed = true, false
}

// refreshAvailability shows the commands that apply now that a turn started or
// ended.
func (p *commandPicker) refreshAvailability(input *editor, running bool) {
	if !p.dismissed {
		p.refresh(input, running, true)
	}
}

func (p *commandPicker) clear() {
	*p = commandPicker{completions: p.completions}
}

func (p *commandPicker) dismiss() {
	*p = commandPicker{completions: p.completions, dismissed: true}
}

func (p *commandPicker) handleKey(key keys.Event, input *editor) (bool, error) {
	switch key.Code {
	case keys.Up:
		p.move(-1)
	case keys.Down:
		p.move(1)
	case keys.Tab:
		return true, p.choose(input)
	case keys.Enter:
		if selected, _ := p.current(); selected.text == p.query {
			return false, nil
		}
		err := p.choose(input)
		return err != nil, err
	case keys.Escape:
		p.dismiss()
	default:
		return false, nil
	}
	return true, nil
}

func (p *commandPicker) choose(input *editor) error {
	selected, _ := p.current()
	if err := input.replace(p.start, p.end, selected.text); err != nil {
		return err
	}
	p.dismiss()
	return nil
}

func (p *commandPicker) height() int {
	if p.inline {
		return 0
	}
	return min(pickerMaxVisible, len(p.items))
}

// hint is what an inline picker shows behind the cursor.
func (p *commandPicker) hint(width int) string {
	if !p.inline {
		return ""
	}

	match := p.items[0]
	hint := strings.TrimPrefix(match.text, p.query)
	if width >= minDescriptionWidth {
		hint += strings.Repeat(" ", descriptionGap) + match.description
	}
	return hint
}

func (p *commandPicker) render(width, height int) []styledLine {
	widest := 0
	for _, completion := range p.items {
		widest = max(widest, text.Width(completion.text))
	}
	available := contentWidth(width, contentColumn(width, pickerMarker)) - widest - descriptionGap
	return renderPickerRows(p.pickerList, width, height, func(completion commandCompletion, _ int, style text.Style) styledLine {
		spans := []text.Span{{Text: completion.text, Style: style}}
		if width >= minDescriptionWidth {
			description := strings.Repeat(" ", widest-text.Width(completion.text)+descriptionGap) + text.Truncate(completion.description, available, true)
			spans = append(spans, text.Span{Text: description, Style: text.Style{Foreground: text.ForegroundMuted}})
		}
		return styledLine{spans: spans}
	})
}

func commandReference(input []rune, cursor int) (int, int, string, bool) {
	if cursor < 0 || cursor > len(input) {
		return 0, 0, "", false
	}

	start := 0
	for start < len(input) && unicode.IsSpace(input[start]) {
		start++
	}
	if start >= len(input) || start >= cursor || input[start] != '/' {
		return 0, 0, "", false
	}

	end := cursor
	for end < len(input) && !unicode.IsSpace(input[end]) {
		end++
	}
	return start, end, string(input[start:cursor]), true
}
