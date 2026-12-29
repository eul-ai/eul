package terminal

import (
	"fmt"

	"github.com/eul-ai/eul/agent"
)

type terminalColor struct {
	red   uint8
	green uint8
	blue  uint8
}

// theme names colors by what they are used for. The rest of the package only
// asks for a role, so a new look is a new value of theme.
type theme struct {
	text    terminalColor
	strong  terminalColor
	muted   terminalColor
	you     terminalColor
	working terminalColor
	warning terminalColor
	failure terminalColor
	added   terminalColor
	removed terminalColor

	toolPendingBackground terminalColor
	toolSuccessBackground terminalColor
	toolErrorBackground   terminalColor
	editorLine            terminalColor
	selectedBackground    terminalColor
}

// eulTheme takes its blue and purple from the logo, lightened to be readable as
// text on a dark background.
var eulTheme = theme{
	text:    rgb(0xd9dce6),
	strong:  rgb(0xf1f3fb),
	muted:   rgb(0x8c92a4),
	you:     rgb(0x5c9dff),
	working: rgb(0xab86ff),
	warning: rgb(0xf0b35e),
	failure: rgb(0xf4756c),
	added:   rgb(0x8fcf9f),
	removed: rgb(0xee8d86),

	toolPendingBackground: rgb(0x1a2030),
	toolSuccessBackground: rgb(0x1f282f),
	toolErrorBackground:   rgb(0x252029),
	editorLine:            rgb(0x1e2430),
	selectedBackground:    rgb(0x161a24),
}

var currentTheme = eulTheme

func rgb(value uint32) terminalColor {
	return terminalColor{
		red:   uint8(value >> 16),
		green: uint8(value >> 8),
		blue:  uint8(value),
	}
}

func (t theme) thinkingColor(level agent.ThinkingLevel) terminalColor {
	switch level {
	case agent.ThinkingOff:
		return t.muted
	case agent.ThinkingLow:
		return t.you
	case agent.ThinkingMedium:
		return t.working
	case agent.ThinkingHigh:
		return t.warning
	case agent.ThinkingXHigh, agent.ThinkingMax:
		return t.failure
	default:
		return t.muted
	}
}

func ansiColors(foreground, background terminalColor, paintBackground bool) string {
	colors := ansiForeground(foreground)
	if !paintBackground {
		return colors + "\x1b[49m"
	}
	return colors + fmt.Sprintf(
		"\x1b[48;2;%d;%d;%dm",
		background.red,
		background.green,
		background.blue,
	)
}

func ansiForeground(color terminalColor) string {
	return fmt.Sprintf(
		"\x1b[38;2;%d;%d;%dm",
		color.red,
		color.green,
		color.blue,
	)
}
