package terminal

import (
	"strings"

	"github.com/eul-ai/eul/terminal/text"
)

type terminalFrame struct {
	width               int
	height              int
	rows                []string
	plainRows           []string
	cursorRow           int
	cursorColumn        int
	cursorVisible       bool
	layout              tuiLayout
	conversationTop     int
	conversationVersion uint64
}

func newTerminalFrame(model *tuiModel) terminalFrame {
	input, layout := modelInputLayout(model)
	added := model.conversation.layout(model.width, layout.conversationHeight)
	model.selection.shiftConversation(added)

	rows, plainRows := encodeFrameRows(model, layout, composeFrameRows(model, input, layout))
	return terminalFrame{
		width:               model.width,
		height:              model.height,
		rows:                rows,
		plainRows:           plainRows,
		cursorRow:           layout.inputRow + input.cursorRow,
		cursorColumn:        input.cursorColumn,
		cursorVisible:       layout.inputRow > 0 && !model.permission.active(),
		layout:              layout,
		conversationTop:     model.conversation.top,
		conversationVersion: model.conversation.version,
	}
}

func composeFrameRows(model *tuiModel, input renderedInput, layout tuiLayout) []styledLine {
	width := model.width
	rows := make([]styledLine, model.height)
	for index, row := range model.conversation.visibleRows() {
		rows[index] = row.line
	}

	if layout.subagentRow > 0 {
		for index, line := range renderSubagents(model, layout.subagentHeight) {
			rows[layout.subagentRow-1+index] = line
		}
	}

	rule := strings.Repeat("─", width)
	ruleStyle := lineStyle{foreground: currentTheme.thinkingColor(model.session.Settings().ThinkingLevel)}
	if model.permission.active() {
		ruleStyle.foreground = currentTheme.orange
	}
	if layout.topRuleRow > 0 {
		topRule := styledLine{text: rule, style: ruleStyle}
		switch {
		case model.permission.active():
			topRule.text = model.permission.rule(width)
		case model.conversation.top < model.conversation.bottom():
			indicator := text.Truncate(" ↓ more (alt+↓) ", width, false)
			remaining := width - text.Width(indicator)
			left := remaining / 2
			topRule.text = strings.Repeat("─", left) + indicator + strings.Repeat("─", remaining-left)
		}
		rows[layout.topRuleRow-1] = topRule
	}
	if layout.inputRow > 0 {
		copy(rows[layout.inputRow-1:], input.lines)
	}
	if layout.bottomRuleRow > 0 {
		rows[layout.bottomRuleRow-1] = styledLine{text: rule, style: ruleStyle}
	}
	if layout.pickerRow > 0 {
		for index, line := range model.visiblePicker().render(width, layout.pickerHeight) {
			rows[layout.pickerRow-1+index] = line
		}
	}
	if layout.statusRow > 0 {
		spinner, activity, right := renderStatus(model, width)
		rows[layout.statusRow-1] = styledLine{
			prefixText:       spinner,
			prefixForeground: &currentTheme.accent,
			text:             activity,
			rightText:        right,
			style:            lineStyle{foreground: currentTheme.muted},
		}
	}
	return rows
}

func encodeFrameRows(model *tuiModel, layout tuiLayout, rows []styledLine) ([]string, []string) {
	renderedRows := make([]string, len(rows))
	plainRows := make([]string, len(rows))
	for row, line := range rows {
		plainRows[row] = renderedLineText(line, model.width)
		var rendered strings.Builder
		renderLine(&rendered, row+1, model.width, line)
		renderedRow := rendered.String()
		if selection, ok := selectionForScreenRow(model, layout, row, plainRows[row]); ok {
			renderedRow = highlightCells(renderedRow, selection.start, selection.end)
		}
		renderedRows[row] = renderedRow
	}
	return renderedRows, plainRows
}
