package terminal

import (
	"slices"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/text"
)

const (
	// entryQueued shows a prompt that the session has not taken yet.
	entryQueued session.EntryKind = "queued"

	// resizeHistoryRows is how much of the conversation above the screen is
	// rendered again when the width changes.
	resizeHistoryRows = 200
)

// conversationView shows the entries and queued prompts of a session. It keeps
// their rendered rows, which may leave out the oldest entries until the view is
// scrolled up to them.
type conversationView struct {
	entries []session.Entry
	queued  []agent.Content
	// open has the commands that the user opened or closed, by call ID.
	open    map[string]bool
	version uint64

	blocks          []renderedConversationBlock
	firstBlock      int
	rows            []conversationRow
	renderedVersion uint64
	width           int
	height          int

	top       int
	following bool
	expand    bool
}

func (v *conversationView) setEntries(entries []session.Entry) {
	v.entries = entries
	v.version++
}

func (v *conversationView) setQueued(queued []agent.Content) {
	v.queued = queued
	v.version++
}

// layout renders what changed and places the view, which has the given size. It
// returns the number of rows added above those that were there.
func (v *conversationView) layout(width, height int) int {
	resized := v.width != width
	keepEnd := resized && v.firstBlock > 0 && !v.following
	rowsToEnd := v.bottom() - v.top
	minimumRows := height + resizeHistoryRows
	incomplete := v.firstBlock > 0 && (v.expand || v.blockRows() < minimumRows)

	added := 0
	if resized || incomplete || v.renderedVersion != v.version {
		added = v.renderBlocks(width, minimumRows)
		v.joinBlocks()
	}
	v.height = height

	switch {
	case v.following:
		v.top = v.bottom()
	case keepEnd:
		v.top = v.bottom() - rowsToEnd
	default:
		v.top += added
	}
	v.top = max(0, min(v.top, v.bottom()))
	return added
}

func (v *conversationView) renderBlocks(width, minimumRows int) int {
	complete := v.expand
	if v.width == width {
		v.updateBlocks()
	} else {
		complete = complete || v.width == 0 || !v.following
		v.width = width
		v.blocks, v.firstBlock = nil, len(v.entries)
	}
	v.expand = false
	v.renderedVersion = v.version
	return v.prependBlocks(minimumRows, complete)
}

func (v *conversationView) updateBlocks() {
	if v.firstBlock > len(v.entries) {
		v.blocks, v.firstBlock = nil, len(v.entries)
	}

	entries := v.entries[v.firstBlock:]
	v.blocks = v.blocks[:min(len(v.blocks), len(entries))]
	for index, entry := range entries {
		switch {
		case index == len(v.blocks):
			v.blocks = append(v.blocks, v.renderEntry(entry))
		case v.blocks[index].open != v.isOpen(entry) || !conversationBlocksEqual(v.blocks[index].block, entry):
			v.blocks[index] = v.renderEntry(entry)
		}
	}
}

func (v *conversationView) renderEntry(entry session.Entry) renderedConversationBlock {
	return renderConversationBlock(entry, v.width, v.isOpen(entry))
}

func (v *conversationView) isOpen(entry session.Entry) bool {
	if open, chosen := v.open[entry.ToolCallID]; chosen && isCommand(entry) {
		return open
	}
	return startsOpen(entry)
}

// toggleCommand opens or closes the command that has its first line at row.
func (v *conversationView) toggleCommand(row int) {
	id := v.rows[row].command
	index := slices.IndexFunc(v.blocks, func(block renderedConversationBlock) bool {
		return block.block.ToolCallID == id
	})
	if id == "" || index < 0 {
		return
	}

	if v.open == nil {
		v.open = make(map[string]bool)
	}
	v.open[id] = !v.blocks[index].open
	v.version++
}

// prependBlocks renders older entries until there are enough rows, or all of
// them. It returns the number of rows added above the existing ones.
func (v *conversationView) prependBlocks(minimumRows int, complete bool) int {
	rows := v.blockRows()
	added := 0
	var blocks []renderedConversationBlock
	for v.firstBlock > 0 && (complete || rows+added < minimumRows) {
		v.firstBlock--
		block := v.renderEntry(v.entries[v.firstBlock])
		blocks = append(blocks, block)
		added += len(block.rows)
		if v.firstBlock+1 < len(v.entries) {
			added += rowsBetween(v.entries[v.firstBlock], v.entries[v.firstBlock+1])
		}
	}

	if len(v.blocks) == 0 {
		added = 0
	}
	slices.Reverse(blocks)
	v.blocks = append(blocks, v.blocks...)
	return added
}

// blockRows counts the rows of the blocks, and the blank ones between and above
// them.
func (v *conversationView) blockRows() int {
	rows := 1
	for index, block := range v.blocks {
		rows += len(block.rows)
		if index > 0 {
			rows += rowsBetween(v.blocks[index-1].block, block.block)
		}
	}
	return rows
}

// rowsBetween returns the number of blank rows between two entries. Tools that
// follow each other form a list.
func rowsBetween(previous, next session.Entry) int {
	if isToolBlock(previous.Kind) && isToolBlock(next.Kind) {
		return 0
	}
	return 1
}

func (v *conversationView) joinBlocks() {
	blocks := v.blocks
	for _, content := range v.queued {
		blocks = append(blocks, renderConversationBlock(session.Entry{Kind: entryQueued, Content: content}, v.width, false))
	}

	blank := newConversationRow(styledLine{}, v.width)
	rows := append(v.rows[:0], blank)
	for index, block := range blocks {
		if index > 0 && rowsBetween(blocks[index-1].block, block.block) > 0 {
			rows = append(rows, blank)
		}
		rows = append(rows, block.rows...)
	}
	v.rows = rows
}

func (v *conversationView) bottom() int {
	return max(0, len(v.rows)-v.height)
}

func (v *conversationView) visibleRows() []conversationRow {
	return v.rows[v.top:min(len(v.rows), v.top+v.height)]
}

func (v *conversationView) scrollPages(pages int) {
	v.scroll(pages * v.height)
}

func (v *conversationView) scroll(rows int) {
	if v.height == 0 {
		return
	}

	v.top += rows
	if v.top <= 0 && v.firstBlock > 0 {
		v.expand = true
	} else {
		v.top = max(0, min(v.top, v.bottom()))
	}
	v.following = v.top == v.bottom()
}

func (v *conversationView) scrollToBottom() {
	if v.height > 0 {
		v.top = v.bottom()
		v.following = true
	}
}

// selectedText returns the source of the selected rows.
func (v *conversationView) selectedText(bounds selectionBounds) string {
	endRow := min(len(v.rows)-1, bounds.end.row)
	var selected strings.Builder
	for row := bounds.start.row; row <= endRow; row++ {
		current := v.rows[row]
		if row > bounds.start.row {
			selected.WriteString(current.breakBefore.SourceSeparator())
		}
		if current.markdown == nil {
			selected.WriteString(selectedLineText(current.screen.text, row, bounds, current.screen.content))
			continue
		}

		firstRow := row - current.markdownRow
		selected.WriteString(text.MarkdownSelection(
			current.markdown.source,
			contentWidth(v.width, current.screen.content.start),
			current.markdown.spaced,
			bounds.start.row-firstRow,
			bounds.start.column-current.screen.content.start,
			bounds.end.row-firstRow,
			bounds.end.column-current.screen.content.start,
		))
		row = firstRow + current.markdown.rows - 1
	}
	return selected.String()
}
