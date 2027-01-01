package terminal

import (
	"strings"
	"unicode"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/session"
)

const (
	maxToolPresentationSummaryBytes = 500
	maxToolArgumentsBytes           = 2000
)

func sanitizeEntry(entry session.Entry) session.Entry {
	entry.Text = sanitizeAssistantText(entry.Text)
	entry.Call.Name = clip.SingleLine(entry.Call.Name, maxToolPresentationSummaryBytes)
	entry.Tool.Label = clip.SingleLine(entry.Tool.Label, maxToolPresentationSummaryBytes)
	entry.Tool.Arguments = clip.SingleLine(entry.Tool.Arguments, maxToolArgumentsBytes)
	entry.Tool.Outcome = clip.SingleLine(entry.Tool.Outcome, maxToolPresentationSummaryBytes)
	content := make(agent.Content, len(entry.Content))
	for index, part := range entry.Content {
		part.Text = sanitizeAssistantText(part.Text)
		content[index] = part
	}
	entry.Content = content
	return entry
}

func sanitizeAssistantText(value string) string {
	return strings.Map(func(character rune) rune {
		if character == '\n' || character == '\t' {
			return character
		}
		if unicode.IsControl(character) {
			return '�'
		}
		return character
	}, value)
}

func replaceControls(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
}
