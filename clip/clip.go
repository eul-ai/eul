// Package clip shortens text without splitting UTF-8 characters.
package clip

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Prefix returns the longest prefix of text that fits in maxBytes.
func Prefix(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}

	end := max(0, maxBytes)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// Suffix returns the longest suffix of text that fits in maxBytes.
func Suffix(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}

	start := len(text) - max(0, maxBytes)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

// SingleLine joins the words of text with single spaces and shortens the result
// to maxBytes, ending it with an ellipsis when it was cut.
func SingleLine(text string, maxBytes int) string {
	const ellipsis = "..."

	text = strings.Join(strings.FieldsFunc(text, func(character rune) bool {
		return unicode.IsSpace(character) || unicode.IsControl(character)
	}), " ")
	if len(text) <= maxBytes {
		return text
	}
	return Prefix(text, maxBytes-len(ellipsis)) + ellipsis
}
