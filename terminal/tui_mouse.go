package terminal

import (
	"strings"
	"unicode"

	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

const mouseWheelScrollLines = 1

type selectionPoint struct {
	row          int
	column       int
	conversation bool
}

type textSelection struct {
	anchor   selectionPoint
	focus    selectionPoint
	set      bool
	pressing bool
}

type selectionBounds struct {
	start selectionPoint
	end   selectionPoint
}

type cellRange struct {
	start int
	end   int
}

// selectWithMouse scrolls and selects. It returns the selected text when the
// selection is finished.
func selectWithMouse(model *tuiModel, event keys.Mouse, frame terminalFrame) string {
	switch event.Kind {
	case keys.MouseWheelUp:
		model.conversation.scroll(-mouseWheelScrollLines)
	case keys.MouseWheelDown:
		model.conversation.scroll(mouseWheelScrollLines)
	case keys.MousePress:
		point := selectionPointAt(event, false, model, frame)
		model.selection = textSelection{anchor: point, focus: point, set: true, pressing: true}
	case keys.MouseDrag:
		if model.selection.pressing {
			model.selection.focus = selectionPointAt(event, model.selection.anchor.conversation, model, frame)
		}
	case keys.MouseRelease:
		if !model.selection.pressing {
			return ""
		}
		model.selection.focus = selectionPointAt(event, model.selection.anchor.conversation, model, frame)
		text := selectedText(model, frame)
		model.selection = textSelection{}
		return text
	}
	return ""
}

func selectionPointAt(event keys.Mouse, forceConversation bool, model *tuiModel, frame terminalFrame) selectionPoint {
	layout := frame.layout
	column := max(0, min(frame.width-1, event.Column))
	if forceConversation || event.Row >= 0 && event.Row < layout.conversationHeight {
		viewportRow := max(0, min(layout.conversationHeight-1, event.Row))
		contentRow := frame.conversationTop + viewportRow
		contentRow = max(0, min(len(model.conversation.rows)-1, contentRow))
		return selectionPoint{row: contentRow, column: column, conversation: true}
	}

	row := max(0, min(frame.height-1, event.Row))
	return selectionPoint{row: row, column: column}
}

// shiftConversation keeps the selection on the same text when rows are added
// above it.
func (selection *textSelection) shiftConversation(rows int) {
	if selection.anchor.conversation {
		selection.anchor.row += rows
		selection.focus.row += rows
	}
}

func (selection textSelection) bounds() (selectionBounds, bool) {
	if !selection.set || selection.anchor.conversation != selection.focus.conversation {
		return selectionBounds{}, false
	}
	if selection.anchor.row == selection.focus.row && selection.anchor.column == selection.focus.column {
		return selectionBounds{}, false
	}

	anchorBeforeFocus := selection.anchor.row < selection.focus.row ||
		selection.anchor.row == selection.focus.row && selection.anchor.column < selection.focus.column
	if anchorBeforeFocus {
		return selectionBounds{start: selection.anchor, end: selection.focus}, true
	}
	return selectionBounds{start: selection.focus, end: selection.anchor}, true
}

func selectedText(model *tuiModel, frame terminalFrame) string {
	bounds, ok := model.selection.bounds()
	if !ok {
		return ""
	}

	if bounds.start.conversation {
		return model.conversation.selectedText(bounds)
	}
	return selectedTextFromRows(frame.rows, bounds)
}

func selectedTextFromRows(rows []screenRow, bounds selectionBounds) string {
	if len(rows) == 0 || bounds.start.row >= len(rows) || bounds.end.row < 0 {
		return ""
	}

	startRow := max(0, bounds.start.row)
	endRow := min(len(rows)-1, bounds.end.row)
	var selected strings.Builder
	for row := startRow; row <= endRow; row++ {
		if row > startRow {
			selected.WriteByte('\n')
		}
		selected.WriteString(selectedLineText(rows[row].text, row, bounds, 0))
	}
	return selected.String()
}

func selectedLineText(line string, row int, bounds selectionBounds, leftPadding int) string {
	columns := selectedColumns(line, row, bounds)
	selected := text.Slice(line, columns.start, columns.end)
	selected = strings.TrimRightFunc(selected, unicode.IsSpace)
	return trimLeftPadding(selected, leftPadding)
}

func trimLeftPadding(line string, padding int) string {
	for padding > 0 && strings.HasPrefix(line, " ") {
		line = line[1:]
		padding--
	}
	return line
}

func selectedColumns(line string, row int, bounds selectionBounds) cellRange {
	width := text.Width(line)
	start := 0
	end := width
	if row == bounds.start.row {
		start, _ = cellRangeAt(line, bounds.start.column)
	}
	if row == bounds.end.row {
		_, end = cellRangeAt(line, bounds.end.column)
	}
	return cellRange{start: max(0, min(width, start)), end: max(0, min(width, end))}
}

func cellRangeAt(line string, column int) (int, int) {
	column = max(0, column)
	position := 0
	for _, character := range line {
		width := text.RuneWidth(character)
		if width == 0 {
			continue
		}
		if column < position+width {
			return position, position + width
		}
		position += width
	}
	return position, position
}

// highlightSelection reverses the selected cells of the rows on the screen.
func highlightSelection(model *tuiModel, layout tuiLayout, rows []screenRow) {
	bounds, ok := model.selection.bounds()
	if !ok {
		return
	}

	firstRow, padding := 0, 0
	if bounds.start.conversation {
		firstRow, padding = model.conversation.top, conversationPadding
		rows = rows[:layout.conversationHeight]
	}
	for index, row := range rows {
		if firstRow+index < bounds.start.row || firstRow+index > bounds.end.row {
			continue
		}
		line := strings.TrimRightFunc(row.text, unicode.IsSpace)
		columns := selectedColumns(line, firstRow+index, bounds)
		columns.start = max(columns.start, min(padding, text.Width(line)))
		if columns.start < columns.end {
			rows[index] = row.reverse(columns)
		}
	}
}
