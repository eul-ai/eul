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

func ansiForeground(color terminalColor) string {
	return fmt.Sprintf(
		"\x1b[38;2;%d;%d;%dm",
		color.red,
		color.green,
		color.blue,
	)
}
