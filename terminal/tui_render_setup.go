package terminal

import (
	"strings"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/terminal/text"
)

const maxKeyRows = 3

// setupPage collects the lines of the setup screen from top to bottom.
type setupPage struct {
	width  int
	height int
	lines  []styledLine
	cursor renderedInput
}

func (p *setupPage) add(value string, style lineStyle) {
	p.addSpan(text.Span{Text: value}, style)
}

func (p *setupPage) addSpan(span text.Span, style lineStyle) {
	column := contentColumn(p.width, "")
	lines := styledLines(text.WrapSpans([]text.Span{span}, contentWidth(p.width, column)), style)
	p.lines = append(p.lines, inColumn(lines, text.Span{}, column)...)
}

func (p *setupPage) addBlank() {
	p.lines = append(p.lines, styledLine{})
}

func (p *setupPage) addInput(input *editor, maximumHeight int) {
	rendered := renderInput(input, p.width, maximumHeight)
	p.cursor = renderedInput{cursorRow: len(p.lines) + 1 + rendered.cursorRow, cursorColumn: rendered.cursorColumn}
	p.lines = append(p.lines, rendered.lines...)
}

// remaining leaves room for a blank row and the help.
func (p *setupPage) remaining() int {
	return max(1, p.height-len(p.lines)-2)
}

func (s *setupScreen) frame(width, height int) terminalFrame {
	if width < 1 || height < 1 {
		return terminalFrame{}
	}

	page := &setupPage{width: width, height: height}
	page.addBlank()
	page.add("Set up eul", lineStyle{foreground: currentTheme.heading, bold: true})
	page.addBlank()
	if s.err != nil {
		reason, _, _ := strings.Cut(s.err.Error(), "\n")
		page.add(clip.SingleLine(reason, 300), lineStyle{foreground: currentTheme.failure})
		page.addBlank()
	}
	help := s.renderStep(page)

	rows := make([]screenRow, height)
	for index := range rows {
		var line styledLine
		if index < len(page.lines) {
			line = page.lines[index]
		}
		rows[index] = line.fit(width)
	}
	rows[height-1] = styledLine{column: contentColumn(width, ""), text: help, style: lineStyle{foreground: currentTheme.muted}}.fit(width)
	return terminalFrame{
		width:         width,
		height:        height,
		rows:          rows,
		cursorRow:     page.cursor.cursorRow,
		cursorColumn:  page.cursor.cursorColumn,
		cursorVisible: page.cursor.cursorRow > 0 && page.cursor.cursorRow < height,
	}
}

// renderStep returns the help for the keys that work in the step.
func (s *setupScreen) renderStep(page *setupPage) string {
	provider, _ := s.providers.current()
	strong := lineStyle{foreground: currentTheme.strong}
	switch {
	case s.updates != nil:
		s.renderActivity(page)
		return "esc cancel"
	case s.step == setupStepKey:
		question := "Paste your API key for " + provider.Name + ". It is saved in the keychain of your system."
		if s.keySource == KeySaved {
			question = "An API key for " + provider.Name + " is saved. Press enter to keep it, or paste another."
		}
		page.add(question, strong)
		page.addBlank()
		page.addInput(s.maskedKey(), maxKeyRows)
		return "enter continue · esc back"
	case s.step == setupStepModel:
		page.add("Choose a model from "+provider.Name, strong)
		page.addInput(&s.filter, 1)
		page.addBlank()
		page.lines = append(page.lines, s.renderModels(page.width, page.remaining())...)
		return "type to filter · ↑↓ choose · enter save · esc back"
	default:
		page.add("Choose a provider", strong)
		page.addBlank()
		page.lines = append(page.lines, renderPickerRows(s.providers, page.width, page.remaining(), renderProvider)...)
		return "↑↓ choose · enter continue · esc close"
	}
}

func (s *setupScreen) renderActivity(page *setupPage) {
	page.add(spinnerFrame(s.spinner)+" "+s.activity, lineStyle{foreground: currentTheme.working})
	if s.loginURL == "" {
		return
	}

	page.addBlank()
	page.add("Open this link if your browser did not:", lineStyle{})
	page.addSpan(text.Span{Text: s.loginURL, Style: text.Style{Foreground: text.ForegroundYou, Link: s.loginURL}}, lineStyle{})
	page.addBlank()
	page.add("Without a browser on this machine, cancel and run: eul login --device-auth", lineStyle{foreground: currentTheme.muted})
}

func (s *setupScreen) maskedKey() *editor {
	return &editor{items: editorItemsFromText(strings.Repeat("•", len(s.key.items))), cursor: s.key.cursor}
}

func (s *setupScreen) renderModels(width, height int) []styledLine {
	if len(s.models.items) == 0 {
		return emptyPickerRow(width, "no matching models")
	}
	return renderPickerRows(s.models, width, height, func(model string, _ int, style text.Style) styledLine {
		return styledLine{spans: []text.Span{{Text: clip.SingleLine(model, 200), Style: style}}}
	})
}

func renderProvider(provider backend.Backend, _ int, style text.Style) styledLine {
	access := "API key"
	if provider.KeyVariable == "" {
		access = "sign in with your browser"
	}
	return styledLine{
		spans:         []text.Span{{Text: provider.Name, Style: style}},
		details:       []text.Span{{Text: access}},
		detailsBehind: true,
	}
}
