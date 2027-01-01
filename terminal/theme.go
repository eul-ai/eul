package terminal

import "fmt"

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
	heading terminalColor
	code    terminalColor
	link    terminalColor
	tool    terminalColor
	thought terminalColor
	you     terminalColor
	working terminalColor
	warning terminalColor
	failure terminalColor
	added   terminalColor
	removed terminalColor
}

// eulTheme takes its blue and purple from the logo, lightened to be readable as
// text on a dark background.
var eulTheme = theme{
	text:    rgb(0xd9dce6),
	strong:  rgb(0xf1f3fb),
	muted:   rgb(0x8c92a4),
	heading: rgb(0xb79bff),
	code:    rgb(0x7cc9e8),
	link:    rgb(0x80b6ff),
	tool:    rgb(0xa9a4f7),
	thought: rgb(0x757b8f),
	you:     rgb(0x5c9dff),
	working: rgb(0xab86ff),
	warning: rgb(0xf0b35e),
	failure: rgb(0xf4756c),
	added:   rgb(0x8fcf9f),
	removed: rgb(0xee8d86),
}

var currentTheme = eulTheme

func rgb(value uint32) terminalColor {
	return terminalColor{
		red:   uint8(value >> 16),
		green: uint8(value >> 8),
		blue:  uint8(value),
	}
}

// blend returns the color at step out of steps on the way to other.
func (c terminalColor) blend(other terminalColor, step, steps int) terminalColor {
	channel := func(from, to uint8) uint8 {
		return uint8(int(from) + (int(to)-int(from))*step/steps)
	}
	return terminalColor{
		red:   channel(c.red, other.red),
		green: channel(c.green, other.green),
		blue:  channel(c.blue, other.blue),
	}
}

func ansiForeground(color terminalColor) string {
	return fmt.Sprintf(
		"\x1b[38;2;%d;%d;%dm",
		color.red,
		color.green,
		color.blue,
	)
}
