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
	pointer  keys.Mouse
	link     string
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

func (c *tuiController) updatePointer() error {
	pointing := c.openURL != nil && c.setup == nil && !c.model.permission.active() &&
		c.renderer.frame.linkAt(c.mouse) != ""
	if pointing == c.pointing {
		return nil
	}

	shape := resetPointer
	if pointing {
		shape = linkPointer
	}
	if err := writeOutput(c.output, "%s", shape); err != nil {
		return err
	}
	c.pointing = pointing
	return nil
}

func (frame terminalFrame) linkAt(event keys.Mouse) string {
	if event.Row < 0 || event.Row >= len(frame.rows) || event.Column < 0 {
		return ""
	}
	row := frame.rows[event.Row]
	start, column := 0, 0
	for _, run := range row.runs {
		column += text.Width(row.text[start:run.end])
		if event.Column < column {
			return run.style.link
		}
		start = run.end
	}
	return ""
}

func selectWithMouse(model *tuiModel, event keys.Mouse, frame terminalFrame) (copied, link string) {
	switch event.Kind {
	case keys.MouseWheelUp:
		model.conversation.scroll(-mouseWheelScrollLines)
	case keys.MouseWheelDown:
		model.conversation.scroll(mouseWheelScrollLines)
	case keys.MousePress:
		point := selectionPointAt(event, false, model, frame)
		model.selection = textSelection{anchor: point, focus: point, link: frame.linkAt(event), set: true, pressing: true}
	case keys.MouseDrag:
		if model.selection.pressing {
			model.selection.link = ""
			model.selection.pointer = event
			model.selection.focus = selectionPointAt(event, model.selection.anchor.conversation, model, frame)
		}
	case keys.MouseRelease:
		if !model.selection.pressing {
			return "", ""
		}
		model.selection.focus = selectionPointAt(event, model.selection.anchor.conversation, model, frame)
		copied = selectedText(model, frame)
		selection := model.selection
		model.selection = textSelection{}
		clicked := selection.anchor
		if clicked == selection.focus {
			switch {
			case selection.link != "" && selection.link == frame.linkAt(event):
				link = selection.link
			case clicked.conversation && clicked.row == frame.conversationTop+event.Row:
				model.conversation.toggleCommand(clicked.row)
			}
		}
	}
	return copied, link
}

// scrollSelection scrolls down and extends the selection while the mouse is held
// below the conversation. It reports whether it did.
func scrollSelection(model *tuiModel, frame terminalFrame) bool {
	selection := &model.selection
	if !selection.pressing || !selection.anchor.conversation || selection.pointer.Row < frame.layout.conversationHeight {
		return false
	}

	model.conversation.scroll(1)
	frame.conversationTop = model.conversation.top
	selection.focus = selectionPointAt(selection.pointer, true, model, frame)
	return true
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
		content := cellRange{start: rows[row].content.start, end: text.Width(rows[row].text)}
		selected.WriteString(selectedLineText(rows[row].text, row, bounds, content))
	}
	return selected.String()
}

func selectedLineText(line string, row int, bounds selectionBounds, content cellRange) string {
	columns := selectedColumns(line, row, bounds, content)
	return strings.TrimRightFunc(text.Slice(line, columns.start, columns.end), unicode.IsSpace)
}

// selectedColumns returns the selected cells among those of the content.
func selectedColumns(line string, row int, bounds selectionBounds, content cellRange) cellRange {
	selected := content
	if row == bounds.start.row {
		start, _ := cellRangeAt(line, bounds.start.column)
		selected.start = max(selected.start, start)
	}
	if row == bounds.end.row {
		_, end := cellRangeAt(line, bounds.end.column)
		selected.end = min(selected.end, end)
	}
	selected.end = max(selected.start, selected.end)
	return selected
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

	firstRow := 0
	if bounds.start.conversation {
		firstRow = model.conversation.top
		rows = rows[:layout.conversationHeight]
	}
	for index, row := range rows {
		if firstRow+index < bounds.start.row || firstRow+index > bounds.end.row {
			continue
		}
		content := row.content
		if !bounds.start.conversation {
			content.end = max(content.start, text.Width(strings.TrimRightFunc(row.text, unicode.IsSpace)))
		}
		columns := selectedColumns(row.text, firstRow+index, bounds, content)
		if columns.start < columns.end {
			rows[index] = row.reverse(columns)
		}
	}
}
