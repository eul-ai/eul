package terminal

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
	if model.width < 1 || model.height < 1 {
		return terminalFrame{}
	}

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
	place := func(row int, content ...styledLine) {
		if row > 0 {
			copy(lines[row-1:], content)
		}
	}

	if layout.jobRow > 0 {
		place(layout.jobRow, renderJobs(model.jobs, width, layout.jobHeight)...)
	}
	place(layout.inputRow, input.lines...)
	if layout.pickerRow > 0 {
		place(layout.pickerRow, model.visiblePicker().render(width, layout.pickerHeight)...)
	}
	place(layout.statusRow, renderStatus(model))

	rows := make([]screenRow, model.height)
	conversation := model.conversation.visibleRows()
	for index := range rows {
		if index < len(conversation) {
			rows[index] = conversation[index].screen
			continue
		}
		rows[index] = lines[index].fit(width)
	}
	if layout.messageRow > 0 {
		rows[layout.messageRow-1] = inputRule(renderMessage(model), width)
		rows[layout.statusRow-2] = inputRule(styledLine{}, width)
	}
	return rows
}
