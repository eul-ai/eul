package terminal

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

type fileSearcher interface {
	Search(context.Context, filesearch.Request)
	Cancel()
}

// filePicker completes the @ reference at the cursor. It keeps showing the
// matches for the previous query until those for the current one arrive.
type filePicker struct {
	pickerList[filesearch.Match]
	searcher       fileSearcher
	requestID      uint64
	query          string
	start          int
	end            int
	matchesCurrent bool
	state          filesearch.State
	err            string
	active         bool
}

// refresh follows the reference at the cursor. Only reopen shows a picker that
// is closed.
func (p *filePicker) refresh(ctx context.Context, input *editor, reopen bool) {
	start, end, query, ok := fileReferenceToken(input.references(), input.cursor)
	switch {
	case !ok:
		p.clear()
		return
	case !p.active && !reopen:
		return
	}

	opening := !p.active
	p.active = true
	p.start, p.end = start, end
	if !opening && query == p.query {
		return
	}

	p.query = query
	p.matchesCurrent = false
	p.requestID++
	p.searcher.Search(ctx, filesearch.Request{ID: p.requestID, Query: query, Refresh: opening})
}

func (p *filePicker) clear() {
	if p.active {
		p.searcher.Cancel()
	}
	*p = filePicker{searcher: p.searcher, requestID: p.requestID}
}

// show reports whether result is for the current query.
func (p *filePicker) show(result filesearch.Result) bool {
	if !p.active || result.ID != p.requestID {
		return false
	}

	selected, hadSelection := p.current()
	p.items = slices.Clone(result.Matches)
	p.selected = 0
	if hadSelection {
		p.selected = max(0, slices.IndexFunc(p.items, func(match filesearch.Match) bool {
			return fileSearchMatchIdentity(match) == fileSearchMatchIdentity(selected)
		}))
	}
	p.matchesCurrent = true
	p.state = result.State
	p.err = ""
	if result.Err != nil {
		p.err = result.Err.Error()
	}
	return true
}

func (p *filePicker) handleKey(ctx context.Context, key keys.Event, input *editor) (bool, error) {
	switch key.Code {
	case keys.Up, keys.Down, keys.Enter, keys.Tab, keys.Right:
	default:
		return false, nil
	}

	match, ok := p.current()
	switch {
	case !p.matchesCurrent || !ok && p.state == filesearch.StateDiscovering:
		return true, nil
	case !ok:
		return false, nil
	case key.Code == keys.Up:
		p.move(-1)
	case key.Code == keys.Down:
		p.move(1)
	case match.IsDir && key.Code != keys.Enter:
		return true, p.browse(ctx, match, input)
	case key.Code == keys.Right:
		return false, nil
	default:
		return true, p.choose(match, input)
	}
	return true, nil
}

func (p *filePicker) choose(match filesearch.Match, input *editor) error {
	if err := validateFileSearchMatch(match); err != nil {
		p.items = slices.Delete(p.items, p.selected, p.selected+1)
		p.selected = min(p.selected, max(0, len(p.items)-1))
		return err
	}

	reference := formatFileReference(match.Reference)
	if !input.spaceAt(p.end) {
		reference += " "
	}
	if err := input.replace(p.start, p.end, reference); err != nil {
		return err
	}
	p.clear()
	return nil
}

// browse lists the contents of a directory.
func (p *filePicker) browse(ctx context.Context, directory filesearch.Match, input *editor) error {
	if err := validateFileSearchMatch(directory); err != nil {
		return err
	}
	if err := input.replace(p.start, p.end, formatFileReference(directory.BrowseQuery)); err != nil {
		return err
	}
	p.refresh(ctx, input, true)
	return nil
}

func (p *filePicker) height() int {
	return pickerMaxVisible
}

func (p *filePicker) render(width, height int) []styledLine {
	if len(p.items) == 0 {
		return []styledLine{{text: "  " + p.emptyText(), style: lineStyle{foreground: currentTheme.muted}}}
	}

	status := p.status()
	return renderPickerRows(p.pickerList, height, func(match filesearch.Match, index int) styledLine {
		parent := filePickerParent(match.Display)
		if index == 0 && status != "" {
			if parent != "" {
				parent += " · "
			}
			parent += status
		}
		return styledLine{
			spans:           filePickerNameSpans(match),
			rightText:       text.Truncate(parent, max(0, width/2), true),
			rightForeground: &currentTheme.muted,
			style:           lineStyle{foreground: currentTheme.foreground},
		}
	})
}

func (p *filePicker) emptyText() string {
	switch {
	case !p.matchesCurrent || p.state == filesearch.StateDiscovering:
		return "searching files…"
	case p.state == filesearch.StateLimited:
		return "no matching files · search limited"
	case p.state == filesearch.StateFailed && p.err != "":
		return "file search failed: " + clip.SingleLine(p.err, 120)
	case p.state == filesearch.StateFailed:
		return "file search failed"
	default:
		return "no matching files"
	}
}

func (p *filePicker) status() string {
	if !p.matchesCurrent {
		return "updating…"
	}
	switch p.state {
	case filesearch.StateDiscovering:
		return "searching…"
	case filesearch.StateLimited:
		return "search limited"
	case filesearch.StateFailed:
		return "refresh failed"
	default:
		return ""
	}
}

func filePickerParent(display string) string {
	trimmed := strings.TrimSuffix(display, "/")
	index := strings.LastIndex(trimmed, "/")
	if index < 0 {
		return ""
	}
	if index == 0 {
		return "/"
	}
	return trimmed[:index]
}

func filePickerNameSpans(match filesearch.Match) []text.Span {
	name := match.Name
	if match.IsDir {
		name += "/"
	}
	trimmed := strings.TrimSuffix(match.Display, "/")
	baseOffset := utf8.RuneCountInString(trimmed) - utf8.RuneCountInString(match.Name)
	matched := make(map[int]struct{}, len(match.MatchPositions))
	for _, position := range match.MatchPositions {
		if position >= baseOffset {
			matched[position-baseOffset] = struct{}{}
		}
	}

	spans := make([]text.Span, 0, len([]rune(name)))
	for index, character := range []rune(name) {
		style := text.Style{}
		if _, ok := matched[index]; ok {
			style = text.Style{Bold: true, Foreground: text.ForegroundAccent}
		}
		spans = text.AppendSpan(spans, string(character), style)
	}
	return spans
}

func fileReferenceToken(input []rune, cursor int) (int, int, string, bool) {
	if cursor < 0 || cursor > len(input) {
		return 0, 0, "", false
	}

	for start := 0; start < len(input); {
		for start < len(input) && unicode.IsSpace(input[start]) {
			start++
		}
		if start >= len(input) {
			break
		}

		end := start
		quoted := false
		escaped := false
		for end < len(input) {
			character := input[end]
			switch {
			case escaped:
				escaped = false
			case quoted && character == '\\':
				escaped = true
			case character == '"':
				quoted = !quoted
			case !quoted && unicode.IsSpace(character):
				goto tokenComplete
			}
			end++
		}

	tokenComplete:
		if cursor > start && cursor <= end {
			if input[start] != '@' {
				return 0, 0, "", false
			}
			query := decodeFileReferenceQuery(string(input[start+1 : end]))
			return start, end, query, true
		}
		start = end + 1
	}
	return 0, 0, "", false
}

func decodeFileReferenceQuery(value string) string {
	if !strings.HasPrefix(value, `"`) {
		return value
	}

	value = strings.TrimPrefix(value, `"`)
	if hasUnescapedClosingQuote(value) {
		value = strings.TrimSuffix(value, `"`)
	}
	var decoded strings.Builder
	escaped := false
	for _, character := range value {
		switch {
		case escaped && (character == '\\' || character == '"'):
			decoded.WriteRune(character)
			escaped = false
		case escaped:
			decoded.WriteRune('\\')
			decoded.WriteRune(character)
			escaped = false
		case character == '\\':
			escaped = true
		default:
			decoded.WriteRune(character)
		}
	}
	if escaped {
		decoded.WriteRune('\\')
	}
	return decoded.String()
}

func hasUnescapedClosingQuote(value string) bool {
	if !strings.HasSuffix(value, `"`) {
		return false
	}
	backslashes := 0
	for index := len(value) - 2; index >= 0 && value[index] == '\\'; index-- {
		backslashes++
	}
	return backslashes%2 == 0
}

func validateFileSearchMatch(match filesearch.Match) error {
	if match.Path == "" {
		return nil
	}
	if _, err := os.Lstat(match.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("selected path no longer exists")
		}
		return err
	}
	return nil
}

func formatFileReference(path string) string {
	needsQuotes := strings.IndexFunc(path, func(character rune) bool {
		return unicode.IsSpace(character) || character == '"' || character == '\\'
	}) >= 0
	if !needsQuotes {
		return "@" + path
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path)
	return `@"` + escaped + `"`
}

func fileSearchMatchIdentity(match filesearch.Match) string {
	if match.Path != "" {
		return match.Path
	}
	return match.Reference
}
