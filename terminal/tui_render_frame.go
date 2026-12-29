package terminal

import (
	"strings"

	"github.com/eul-ai/eul/terminal/text"
)

type terminalFrame struct {
	width               int
	height              int
	rows                []screenRow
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

	rows := composeFrameRows(model, input, layout)
	highlightSelection(model, layout, rows)
	return terminalFrame{
		width:               model.width,
		height:              model.height,
		rows:                rows,
		cursorRow:           layout.inputRow + input.cursorRow,
		cursorColumn:        input.cursorColumn,
		cursorVisible:       layout.inputRow > 0 && !model.permission.active(),
		layout:              layout,
		conversationTop:     model.conversation.top,
		conversationVersion: model.conversation.version,
	}
}

func composeFrameRows(model *tuiModel, input renderedInput, layout tuiLayout) []screenRow {
	width := model.width
	lines := make([]styledLine, model.height)

	if layout.subagentRow > 0 {
		for index, line := range renderSubagents(model, layout.subagentHeight) {
			lines[layout.subagentRow-1+index] = line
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
		lines[layout.topRuleRow-1] = topRule
	}
	if layout.inputRow > 0 {
		copy(lines[layout.inputRow-1:], input.lines)
	}
	if layout.bottomRuleRow > 0 {
		lines[layout.bottomRuleRow-1] = styledLine{text: rule, style: ruleStyle}
	}
	if layout.pickerRow > 0 {
		for index, line := range model.visiblePicker().render(width, layout.pickerHeight) {
			lines[layout.pickerRow-1+index] = line
		}
	}
	if layout.statusRow > 0 {
		spinner, activity, right := renderStatus(model, width)
		lines[layout.statusRow-1] = styledLine{
			prefixText:       spinner,
			prefixForeground: &currentTheme.accent,
			text:             activity,
			rightText:        right,
			style:            lineStyle{foreground: currentTheme.muted},
		}
	}

	rows := make([]screenRow, model.height)
	conversation := model.conversation.visibleRows()
	for index := range rows {
		if index < len(conversation) {
			rows[index] = conversation[index].screen
			continue
		}
		rows[index] = lines[index].fit(width)
	}
	return rows
}
