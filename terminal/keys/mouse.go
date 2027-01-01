package keys

import (
	"bytes"
	"strconv"
	"strings"
)

func matchSGRMouse(buffer []byte) match {
	prefix := []byte("\x1b[<")
	if !bytes.HasPrefix(buffer, prefix) {
		return match{partial: bytes.HasPrefix(prefix, buffer)}
	}
	final := finalByteIndex(buffer, len(prefix))
	if final < 0 {
		return match{partial: true}
	}

	size := final + 1
	parameters := strings.Split(string(buffer[len(prefix):final]), ";")
	if buffer[final] != 'M' && buffer[final] != 'm' || len(parameters) != 3 {
		return ignored(size)
	}
	button, buttonErr := strconv.Atoi(parameters[0])
	column, columnErr := strconv.Atoi(parameters[1])
	row, rowErr := strconv.Atoi(parameters[2])
	if buttonErr != nil || columnErr != nil || rowErr != nil || column < 1 || row < 1 {
		return ignored(size)
	}

	released := buffer[final] == 'm' && button&3 == 0
	return matchMouse(size, button, released, column-1, row-1)
}

func matchX10Mouse(buffer []byte) match {
	const size = 6

	prefix := []byte("\x1b[M")
	if !bytes.HasPrefix(buffer, prefix) {
		return match{partial: bytes.HasPrefix(prefix, buffer)}
	}
	if len(buffer) < size {
		return match{partial: true}
	}

	button := int(buffer[3]) - 32
	column := int(buffer[4]) - 33
	row := int(buffer[5]) - 33
	if button < 0 || column < 0 || row < 0 {
		return ignored(size)
	}
	return matchMouse(size, button, button&3 == 3, column, row)
}

func matchMouse(size, button int, released bool, column, row int) match {
	mouse := Mouse{Column: column, Row: row}
	wheel := button&64 != 0
	switch {
	case wheel && button&3 == 0:
		mouse.Kind = MouseWheelUp
	case wheel && button&3 == 1:
		mouse.Kind = MouseWheelDown
	case button&32 != 0 && button&3 == 3:
		mouse.Kind = MouseMove
	case released:
		mouse.Kind = MouseRelease
	case button&3 != 0:
		return ignored(size)
	case button&32 != 0:
		mouse.Kind = MouseDrag
	default:
		mouse.Kind = MousePress
	}
	return matched(size, Event{Code: MouseInput, Mouse: mouse})
}
