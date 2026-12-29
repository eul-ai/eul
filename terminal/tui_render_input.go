package terminal

import (
	"strings"
	"unicode"

	"github.com/eul-ai/eul/terminal/text"
)

type tuiLayout struct {
	conversationHeight int
	subagentRow        int
	subagentHeight     int
	topRuleRow         int
	inputRow           int
	inputHeight        int
	bottomRuleRow      int
	pickerRow          int
	pickerHeight       int
	statusRow          int
}

type renderedInput struct {
	lines        []styledLine
	cursorRow    int
	cursorColumn int
}

func calculateLayout(height, inputHeight, pickerHeight, subagentHeight int) tuiLayout {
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
	subagentHeight = max(0, min(subagentHeight, height-pickerHeight-5))
	inputHeight = max(1, min(inputHeight, height-pickerHeight-subagentHeight-3))
	conversationHeight := height - inputHeight - pickerHeight - subagentHeight - 3
	subagentRow := 0
	if subagentHeight > 0 {
		subagentRow = conversationHeight + 1
	}
	topRuleRow := conversationHeight + subagentHeight + 1
	bottomRuleRow := topRuleRow + inputHeight + 1
	pickerRow := 0
	if pickerHeight > 0 {
		pickerRow = bottomRuleRow + 1
	}
	return tuiLayout{
		conversationHeight: conversationHeight,
		subagentRow:        subagentRow,
		subagentHeight:     subagentHeight,
		topRuleRow:         topRuleRow,
		inputRow:           topRuleRow + 1,
		inputHeight:        inputHeight,
		bottomRuleRow:      bottomRuleRow,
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

func (m *tuiModel) subagentHeight() int {
	return min(len(m.subagentStatus.Active)+len(m.subagentStatus.PendingCompletions), max(0, m.height-5))
}

func modelInputLayout(model *tuiModel) (renderedInput, tuiLayout) {
	subagentHeight := model.subagentHeight()
	pickerHeight := 0
	if picker := model.visiblePicker(); picker != nil {
		pickerHeight = min(picker.height(), max(0, maximumPickerHeight(model.height)-subagentHeight))
	}
	availableHeight := model.height - subagentHeight

	var input renderedInput
	if model.permission.active() {
		input.lines = model.permission.render(model.width, permissionHeight(availableHeight))
	} else {
		maximumHeight := min(maximumInputHeight(availableHeight, pickerHeight), model.height/2)
		input = renderInput(&model.editor, model.width, maximumHeight)
	}
	return input, calculateLayout(model.height, len(input.lines), pickerHeight, subagentHeight)
}

func renderInput(editor *editor, width, maximumHeight int) renderedInput {
	if width < 1 || maximumHeight < 1 {
		return renderedInput{}
	}

	const firstPrefix, continuationPrefix = "> ", "  "
	prefixWidth := min(len(firstPrefix), width-1)
	wrapped := wrapInput(editor.items, editor.cursor, width-prefixWidth)
	style := lineStyle{foreground: currentTheme.foreground}
	lines := make([]styledLine, len(wrapped.lines))
	for index, content := range wrapped.lines {
		prefix := continuationPrefix
		if index == 0 {
			prefix = firstPrefix
		}
		lines[index] = styledLine{text: text.Truncate(prefix[:prefixWidth]+content, width, false), style: style}
	}

	height := min(maximumHeight, len(lines))
	start := max(0, wrapped.cursorRow-height+1)
	return renderedInput{
		lines:        lines[start : start+height],
		cursorRow:    wrapped.cursorRow - start,
		cursorColumn: prefixWidth + wrapped.cursorOffset + 1,
	}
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
