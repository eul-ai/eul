package terminal

import (
	"strconv"
	"strings"
)

const (
	ansiHideCursor              = "\x1b[?25l"
	ansiShowCursor              = "\x1b[?25h"
	ansiBeginSynchronizedOutput = "\x1b[?2026h"
	ansiEndSynchronizedOutput   = "\x1b[?2026l"
	ansiClearScreen             = "\x1b[2J"
	ansiScrollUp                = "\x1b[1S"
	ansiScrollDown              = "\x1b[1T"
	ansiResetScrollRegion       = "\x1b[r"
)

type tuiRenderer struct {
	frame terminalFrame
}

func (r *tuiRenderer) renderPending(model *tuiModel, forceRedraw bool) (string, terminalFrame) {
	if model.width < 1 || model.height < 1 {
		return "", terminalFrame{}
	}

	previous, next := r.frame, newTerminalFrame(model)
	resized := previous.width != 0 && (previous.width != next.width || previous.height != next.height)
	full := previous.width == 0 || resized || forceRedraw || len(previous.rows) != len(next.rows)
	scroll, scrolling := conversationScrollUpdate(previous, next, full)
	changed := make([]int, 0, len(next.rows))
	for index, row := range next.rows {
		if scrolling && index < next.layout.conversationHeight {
			if index == scroll.exposedRow {
				changed = append(changed, index)
			}
			continue
		}
		if full || !row.equal(previous.rows[index]) {
			changed = append(changed, index)
		}
	}
	cursorChanged := previous.cursorRow != next.cursorRow || previous.cursorColumn != next.cursorColumn || previous.cursorVisible != next.cursorVisible
	if len(changed) == 0 && !cursorChanged {
		return "", next
	}

	var output strings.Builder
	output.WriteString(ansiBeginSynchronizedOutput)
	output.WriteString(ansiHideCursor)
	if resized || forceRedraw {
		output.WriteString(ansiClearScreen)
	}
	if scrolling {
		writeConversationScroll(&output, next.layout.conversationHeight, scroll.delta)
	}
	for _, index := range changed {
		writeCursorPosition(&output, index+1, 1)
		next.rows[index].write(&output)
	}
	if next.cursorVisible {
		writeCursorPosition(&output, next.cursorRow, next.cursorColumn)
		output.WriteString(ansiShowCursor)
	}
	output.WriteString(ansiEndSynchronizedOutput)
	return output.String(), next
}

type conversationScroll struct {
	delta      int
	exposedRow int
}

func conversationScrollUpdate(previous, next terminalFrame, full bool) (conversationScroll, bool) {
	height := next.layout.conversationHeight
	if full || height < 2 || previous.layout != next.layout || previous.conversationVersion != next.conversationVersion {
		return conversationScroll{}, false
	}

	delta := next.conversationTop - previous.conversationTop
	switch delta {
	case 1:
		for row := 0; row < height-1; row++ {
			if !next.rows[row].equal(previous.rows[row+1]) {
				return conversationScroll{}, false
			}
		}
		return conversationScroll{delta: delta, exposedRow: height - 1}, true
	case -1:
		for row := 1; row < height; row++ {
			if !next.rows[row].equal(previous.rows[row-1]) {
				return conversationScroll{}, false
			}
		}
		return conversationScroll{delta: delta}, true
	default:
		return conversationScroll{}, false
	}
}

func writeConversationScroll(output *strings.Builder, height, delta int) {
	output.WriteString("\x1b[1;")
	output.WriteString(strconv.Itoa(height))
	output.WriteByte('r')
	if delta > 0 {
		output.WriteString(ansiScrollUp)
	} else {
		output.WriteString(ansiScrollDown)
	}
	output.WriteString(ansiResetScrollRegion)
}

func (r *tuiRenderer) commit(frame terminalFrame) {
	r.frame = frame
}
