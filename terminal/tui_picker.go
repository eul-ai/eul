package terminal

import "github.com/eul-ai/eul/terminal/text"

const (
	pickerMaxVisible = 5
	pickerMarker     = "›"
)

// picker is a list to choose from, shown below the input.
type picker interface {
	height() int
	render(width, height int) []styledLine
}

type pickerList[T any] struct {
	items    []T
	selected int
}

func (list *pickerList[T]) move(direction int) {
	count := len(list.items)
	if count == 0 {
		return
	}
	list.selected = (list.selected + direction + count) % count
}

func (list pickerList[T]) current() (T, bool) {
	if list.selected < 0 || list.selected >= len(list.items) {
		var zero T
		return zero, false
	}
	return list.items[list.selected], true
}

func (list pickerList[T]) window(maximum int) ([]T, int) {
	start := 0
	if len(list.items) > maximum {
		start = max(0, min(list.selected-maximum/2, len(list.items)-maximum))
	}
	end := min(len(list.items), start+maximum)
	return list.items[start:end], list.selected - start
}

// renderPickerRows marks the selected row in the gutter. It tells row the style
// for the name of the item.
func renderPickerRows[T any](list pickerList[T], width, height int, row func(item T, index int, style text.Style) styledLine) []styledLine {
	visible, selected := list.window(height)
	marker := text.Span{Text: pickerMarker, Style: text.Style{Foreground: text.ForegroundYou}}
	column := contentColumn(width, marker.Text)
	lines := make([]styledLine, len(visible))
	for index, item := range visible {
		style := text.Style{Foreground: text.ForegroundMuted}
		if index == selected {
			style = text.Style{Bold: true, Foreground: text.ForegroundStrong}
		}
		lines[index] = row(item, index, style)
		lines[index].column = column
		if index == selected {
			lines[index].label = marker
		}
	}
	return lines
}

func emptyPickerRow(width int, message string) []styledLine {
	return []styledLine{{
		column: contentColumn(width, pickerMarker),
		text:   message,
		style:  lineStyle{foreground: currentTheme.muted},
	}}
}
