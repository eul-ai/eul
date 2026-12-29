package terminal

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

const (
	maxAttachedImages           = 10
	maxAttachedImagesTotalBytes = 10 * 1024 * 1024
)

var (
	errTooManyImages  = fmt.Errorf("a prompt can include at most %d images", maxAttachedImages)
	errImagesTooLarge = fmt.Errorf("attached images exceed %d MiB", maxAttachedImagesTotalBytes/(1024*1024))
)

type editorItemKind uint8

const (
	editorItemRune editorItemKind = iota
	editorItemImage
	editorItemPendingImage
)

type editorItem struct {
	kind      editorItemKind
	character rune
	image     *agent.Image
	requestID uint64
}

// editorChange is what a key did to the input.
type editorChange uint8

const (
	editorUnchanged editorChange = iota
	editorMoved
	editorEdited
	editorReplaced
)

// editor holds the prompt being written.
type editor struct {
	items   []editorItem
	cursor  int
	history promptHistory
}

// promptHistory recalls earlier prompts. back counts how far the shown prompt
// is from the draft, which is kept to return to.
type promptHistory struct {
	prompts     []string
	last        string
	back        int
	draft       []editorItem
	draftCursor int
}

func newEditor(draft session.Draft, prompts []string) editor {
	e := editor{history: promptHistory{prompts: slices.Clone(prompts)}}
	if len(draft.QueuedInputs) == 0 {
		e.items = editorItemsFromText(draft.Input)
		e.cursor = min(max(draft.Cursor, 0), len(e.items))
		return e
	}

	input := strings.Join(draft.QueuedInputs, "\n\n")
	if strings.TrimSpace(draft.Input) != "" {
		input += "\n\n" + draft.Input
	}
	e.set(input)
	return e
}

func (e *editor) handleKey(key keys.Event) (editorChange, error) {
	switch key.Code {
	case keys.Text:
		return e.insertText(key.Text)
	case keys.Newline:
		return e.insertNewline()
	case keys.Backspace:
		if e.cursor > 0 {
			return e.deleteAt(e.cursor - 1), nil
		}
	case keys.Delete:
		if e.cursor < len(e.items) {
			return e.deleteAt(e.cursor), nil
		}
	case keys.Left:
		if e.cursor > 0 {
			return e.moveTo(e.cursor - 1), nil
		}
	case keys.Right:
		if e.cursor < len(e.items) {
			return e.moveTo(e.cursor + 1), nil
		}
	case keys.Home:
		return e.moveTo(e.lineStart(e.cursor)), nil
	case keys.End:
		return e.moveTo(e.lineEnd(e.cursor)), nil
	case keys.Up:
		return e.moveUp(), nil
	case keys.Down:
		return e.moveDown(), nil
	}
	return editorUnchanged, nil
}

func (e *editor) text() string {
	return editorText(e.items)
}

func (e *editor) draft() session.Draft {
	return session.Draft{Input: e.text(), Cursor: utf8.RuneCountInString(editorText(e.items[:e.cursor]))}
}

// prompt returns the input to submit, if there is any.
func (e *editor) prompt() (agent.Content, bool) {
	content := editorContent(e.items)
	return content, content.HasImage() || strings.TrimSpace(content.Text()) != ""
}

// references returns the input with a space in place of every image, which
// ends the references to commands and files around it.
func (e *editor) references() []rune {
	characters := make([]rune, len(e.items))
	for index, item := range e.items {
		characters[index] = ' '
		if item.kind == editorItemRune {
			characters[index] = item.character
		}
	}
	return characters
}

func (e *editor) spaceAt(index int) bool {
	return index < len(e.items) && e.items[index].kind == editorItemRune && unicode.IsSpace(e.items[index].character)
}

func (e *editor) set(text string) {
	e.items = editorItemsFromText(text)
	e.cursor = len(e.items)
}

func (e *editor) clear() {
	e.items = nil
	e.cursor = 0
	e.leaveHistory()
}

// prepend puts prompts ahead of the input.
func (e *editor) prepend(prompts []agent.Content) {
	var items []editorItem
	for index, prompt := range prompts {
		if index > 0 {
			items = append(items, editorItemsFromText("\n\n")...)
		}
		items = append(items, editorItemsFromContent(prompt)...)
	}
	if len(e.items) > 0 {
		items = append(items, editorItemsFromText("\n\n")...)
		items = append(items, e.items...)
	}
	e.items = items
	e.cursor = len(e.items)
	e.leaveHistory()
}

func (e *editor) insertText(text string) (editorChange, error) {
	if !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return editorUnchanged, keys.ErrInvalidInput
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.Map(func(character rune) rune {
		switch character {
		case '\n':
			return '\n'
		case '\t':
			return ' '
		}
		if unicode.IsControl(character) {
			return '�'
		}
		return character
	}, text)
	if err := e.replace(e.cursor, e.cursor, text); err != nil {
		return editorUnchanged, err
	}
	return editorEdited, nil
}

func (e *editor) insertNewline() (editorChange, error) {
	if err := e.replace(e.cursor, e.cursor, "\n"); err != nil {
		return editorUnchanged, err
	}
	return editorReplaced, nil
}

// replace puts text in place of the items from start to end.
func (e *editor) replace(start, end int, text string) error {
	if len(e.text())-len(editorText(e.items[start:end]))+len(text) > maxInputBytes {
		return keys.ErrInputTooLong
	}

	e.leaveHistory()
	inserted := editorItemsFromText(text)
	e.items = slices.Replace(e.items, start, end, inserted...)
	e.cursor = start + len(inserted)
	return nil
}

func (e *editor) deleteAt(index int) editorChange {
	e.leaveHistory()
	e.items = slices.Delete(e.items, index, index+1)
	e.cursor = index
	return editorEdited
}

func (e *editor) moveTo(cursor int) editorChange {
	e.cursor = cursor
	return editorMoved
}

func (e *editor) lineStart(position int) int {
	for position > 0 && !isEditorNewline(e.items[position-1]) {
		position--
	}
	return position
}

func (e *editor) lineEnd(position int) int {
	for position < len(e.items) && !isEditorNewline(e.items[position]) {
		position++
	}
	return position
}

// moveUp goes to the previous line, or prompt when there is none.
func (e *editor) moveUp() editorChange {
	start := e.lineStart(e.cursor)
	if start == 0 {
		return e.recallPrevious()
	}
	previousEnd := start - 1
	return e.moveTo(min(e.lineStart(previousEnd)+e.cursor-start, previousEnd))
}

// moveDown goes to the next line, or prompt when there is none.
func (e *editor) moveDown() editorChange {
	end := e.lineEnd(e.cursor)
	if end == len(e.items) {
		return e.recallNext()
	}
	nextStart := end + 1
	return e.moveTo(min(nextStart+e.cursor-e.lineStart(e.cursor), e.lineEnd(nextStart)))
}

func (e *editor) recallPrevious() editorChange {
	history := &e.history
	if len(history.prompts) == 0 {
		return editorUnchanged
	}
	if history.back == 0 {
		history.draft, history.draftCursor = withoutPendingImages(e.items, e.cursor)
	}
	history.back = min(history.back+1, len(history.prompts))
	e.set(history.prompts[len(history.prompts)-history.back])
	return editorReplaced
}

func (e *editor) recallNext() editorChange {
	history := &e.history
	switch history.back {
	case 0:
		return editorUnchanged
	case 1:
		e.items, e.cursor = history.draft, history.draftCursor
		e.leaveHistory()
	default:
		history.back--
		e.set(history.prompts[len(history.prompts)-history.back])
	}
	return editorReplaced
}

func (e *editor) leaveHistory() {
	e.history.back = 0
	e.history.draft = nil
	e.history.draftCursor = 0
}

// remember adds prompt to the history, unless it repeats the last one.
func (e *editor) remember(prompt string) bool {
	if strings.TrimSpace(prompt) == "" || prompt == e.history.last {
		return false
	}
	e.history.prompts = append(e.history.prompts, prompt)
	e.history.last = prompt
	return true
}

// reserveImage holds a place at the cursor for an image that is being read.
func (e *editor) reserveImage(requestID uint64) {
	e.leaveHistory()
	e.items = slices.Insert(e.items, e.cursor, editorItem{kind: editorItemPendingImage, requestID: requestID})
	e.cursor++
}

func (e *editor) resolveImage(requestID uint64, image agent.Image) error {
	index := e.pendingImage(requestID)
	if index < 0 {
		return nil
	}

	count, size := e.images()
	switch {
	case count >= maxAttachedImages:
		return errTooManyImages
	case size+len(image.Data) > maxAttachedImagesTotalBytes:
		return errImagesTooLarge
	}
	e.items[index] = editorItem{kind: editorItemImage, image: &image}
	return nil
}

func (e *editor) removePendingImage(requestID uint64) {
	index := e.pendingImage(requestID)
	if index < 0 {
		return
	}
	e.items = slices.Delete(e.items, index, index+1)
	if e.cursor > index {
		e.cursor--
	}
}

func (e *editor) pendingImage(requestID uint64) int {
	return slices.IndexFunc(e.items, func(item editorItem) bool {
		return item.kind == editorItemPendingImage && item.requestID == requestID
	})
}

func (e *editor) images() (count, size int) {
	for _, item := range e.items {
		if item.kind == editorItemImage {
			count++
			size += len(item.image.Data)
		}
	}
	return count, size
}

func isEditorNewline(item editorItem) bool {
	return item.kind == editorItemRune && item.character == '\n'
}

func withoutPendingImages(items []editorItem, cursor int) ([]editorItem, int) {
	kept := make([]editorItem, 0, len(items))
	keptCursor := cursor
	for index, item := range items {
		switch {
		case item.kind != editorItemPendingImage:
			kept = append(kept, item)
		case index < cursor:
			keptCursor--
		}
	}
	return kept, keptCursor
}

func editorText(items []editorItem) string {
	var text strings.Builder
	for _, item := range items {
		if item.kind == editorItemRune {
			text.WriteRune(item.character)
		}
	}
	return text.String()
}

func editorItemsFromText(text string) []editorItem {
	items := make([]editorItem, 0, utf8.RuneCountInString(text))
	for _, character := range text {
		items = append(items, editorItem{kind: editorItemRune, character: character})
	}
	return items
}

func editorItemsFromContent(content agent.Content) []editorItem {
	var items []editorItem
	for _, part := range content {
		switch part.Kind {
		case agent.ContentPartText:
			items = append(items, editorItemsFromText(part.Text)...)
		case agent.ContentPartImage:
			items = append(items, editorItem{kind: editorItemImage, image: part.Image})
		}
	}
	return items
}

func editorContent(items []editorItem) agent.Content {
	var content agent.Content
	var text strings.Builder
	flushText := func() {
		if text.Len() > 0 {
			content = append(content, agent.ContentPart{Kind: agent.ContentPartText, Text: text.String()})
			text.Reset()
		}
	}

	for _, item := range items {
		switch item.kind {
		case editorItemRune:
			text.WriteRune(item.character)
		case editorItemImage:
			flushText()
			content = append(content, agent.ContentPart{Kind: agent.ContentPartImage, Image: item.image})
		}
	}
	flushText()
	return content
}
