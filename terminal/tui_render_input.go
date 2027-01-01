package terminal

import (
	"strings"
	"unicode"

	"github.com/eul-ai/eul/terminal/text"
)

const minimumSpacedConversation = 5

type tuiLayout struct {
	conversationHeight int
	jobRow             int
	jobHeight          int
	messageRow         int
	inputRow           int
	inputHeight        int
	pickerRow          int
	pickerHeight       int
	statusRow          int
}

type renderedInput struct {
	lines        []styledLine
	cursorRow    int
	cursorColumn int
}

// calculateLayout keeps one row above the input for a rule with messages, and
// one above the status for a rule that closes the input and its picker. A blank
// row sets these apart from the conversation, unless that is small.
func calculateLayout(height, inputHeight, pickerHeight, jobHeight int) tuiLayout {
	if height <= 0 {
		return tuiLayout{}
	}
	if height == 1 {
		return tuiLayout{statusRow: 1}
	}
	if height < 4 {
		return tuiLayout{
			conversationHeight: height - 2,
			inputRow:           height - 1,
			inputHeight:        1,
			statusRow:          height,
		}
	}

	pickerHeight = max(0, min(pickerHeight, height-4))
	jobHeight = max(0, min(jobHeight, height-pickerHeight-5))
	inputHeight = max(1, min(inputHeight, height-pickerHeight-jobHeight-3))
	conversationHeight := height - inputHeight - pickerHeight - jobHeight - 3
	messageRow := conversationHeight + jobHeight + 1
	if conversationHeight >= minimumSpacedConversation {
		conversationHeight--
	}
	jobRow := 0
	if jobHeight > 0 {
		jobRow = conversationHeight + 1
	}
	inputRow := messageRow + 1
	pickerRow := 0
	if pickerHeight > 0 {
		pickerRow = inputRow + inputHeight
	}
	return tuiLayout{
		conversationHeight: conversationHeight,
		jobRow:             jobRow,
		jobHeight:          jobHeight,
		messageRow:         messageRow,
		inputRow:           inputRow,
		inputHeight:        inputHeight,
		pickerRow:          pickerRow,
		pickerHeight:       pickerHeight,
		statusRow:          height,
	}
}

func maximumInputHeight(height, pickerHeight int) int {
	switch {
	case height <= 1:
		return 0
	case height < 5:
		return 1
	default:
		return max(1, height-pickerHeight-4)
	}
}

func maximumPickerHeight(height int) int {
	return max(0, height-5)
}

// jobHeight includes a blank row below the conversation.
func (m *tuiModel) jobHeight() int {
	if len(m.jobs) == 0 {
		return 0
	}
	return min(len(m.jobs)+1, maxJobRows+1, m.height/3)
}

func modelInputLayout(model *tuiModel) (renderedInput, tuiLayout) {
	jobHeight := model.jobHeight()
	pickerHeight := 0
	picker := model.visiblePicker()
	if picker != nil {
		pickerHeight = min(picker.height(), max(0, maximumPickerHeight(model.height)-jobHeight))
	}
	availableHeight := model.height - jobHeight

	var input renderedInput
	if model.permission.active() {
		input.lines = model.permission.render(model.width, permissionHeight(availableHeight))
	} else {
		maximumHeight := min(maximumInputHeight(availableHeight, pickerHeight), model.height/2)
		input = renderInput(&model.editor, model.width, maximumHeight)
		if picker == &model.commandPicker {
			input.addHint(model.commandPicker.hint(model.width), model.width)
		}
	}
	return input, calculateLayout(model.height, len(input.lines), pickerHeight, jobHeight)
}

// inputRule draws a line around the input, after the message if there is one.
func inputRule(message styledLine, width int) screenRow {
	row := message.fit(width)
	start := 0
	if row.content.end > row.content.start {
		start = min(width, row.content.end+1)
	}

	offset := cellOffset(row.text, start)
	var runs []textRun
	for _, run := range row.runs {
		runs = appendRun(runs, min(run.end, offset), run.style)
	}
	var value strings.Builder
	value.WriteString(row.text[:offset])
	for column := start; column < width; column++ {
		value.WriteString("─")
		runs = appendRun(runs, value.Len(), textStyle{foreground: currentTheme.you.blend(currentTheme.working, column, width)})
	}
	row.text, row.runs = value.String(), runs
	return row
}

func renderInput(editor *editor, width, maximumHeight int) renderedInput {
	if width < 1 || maximumHeight < 1 {
		return renderedInput{}
	}

	column := contentColumn(width, "")
	wrapped := wrapInput(editor.items, editor.cursor, contentWidth(width, column))
	lines := make([]styledLine, len(wrapped.lines))
	for index, content := range wrapped.lines {
		lines[index] = styledLine{column: column, text: content}
	}

	height := min(maximumHeight, len(lines))
	start := max(0, wrapped.cursorRow-height+1)
	return renderedInput{
		lines:        lines[start : start+height],
		cursorRow:    wrapped.cursorRow - start,
		cursorColumn: column + wrapped.cursorOffset + 1,
	}
}

func (input renderedInput) addHint(hint string, width int) {
	line := &input.lines[input.cursorRow]
	hint = text.Truncate(hint, contentWidth(width, line.column)-text.Width(line.text), true)
	line.spans = []text.Span{{Text: line.text}, {Text: hint, Style: text.Style{Foreground: text.ForegroundMuted}}}
}

const imageAttachmentLabel = "[image attached]"

type wrappedInput struct {
	lines        []string
	cursorRow    int
	cursorOffset int
}

func wrapInput(items []editorItem, cursor, width int) wrappedInput {
	var wrapped wrappedInput
	var line strings.Builder
	lineWidth := 0
	flush := func() {
		wrapped.lines = append(wrapped.lines, line.String())
		line.Reset()
		lineWidth = 0
	}
	markCursor := func() {
		wrapped.cursorRow, wrapped.cursorOffset = len(wrapped.lines), lineWidth
	}

	for index, item := range items {
		if lineWidth > 0 && !isEditorNewline(item) && lineWidth+unbrokenWidth(items, index) > width {
			flush()
		}
		if index == cursor {
			markCursor()
		}

		switch {
		case isEditorNewline(item):
			flush()
		case item.kind == editorItemRune:
			line.WriteRune(item.character)
			lineWidth += text.RuneWidth(item.character)
		default:
			label := text.Truncate(imageLabel(item), width, false)
			line.WriteString(label)
			lineWidth += text.Width(label)
			if lineWidth == width {
				flush()
			}
		}
	}
	if cursor == len(items) {
		if lineWidth >= width {
			flush()
		}
		markCursor()
	}
	flush()
	return wrapped
}

// unbrokenWidth returns the width that has to fit on a line for the item at
// index to stay on it, which is that of the whole word when the item starts one.
func unbrokenWidth(items []editorItem, index int) int {
	item := items[index]
	switch {
	case item.kind != editorItemRune:
		return text.Width(imageLabel(item))
	case !isEditorWord(item) || index > 0 && isEditorWord(items[index-1]):
		return text.RuneWidth(item.character)
	}

	width := 0
	for _, item := range items[index:] {
		if !isEditorWord(item) {
			break
		}
		width += text.RuneWidth(item.character)
	}
	return width
}

func isEditorWord(item editorItem) bool {
	return item.kind == editorItemRune && !unicode.IsSpace(item.character)
}

func imageLabel(item editorItem) string {
	if item.kind == editorItemPendingImage {
		return "[loading image]"
	}
	return imageAttachmentLabel
}
