package keys

import (
	"bytes"
	"strconv"
	"strings"
)

const (
	kittyKeypadEnter  = 57414
	kittyEventRelease = 3
)

const (
	kittyShift = 1 << iota
	kittyAlt
	kittyControl
	kittySuper
)

var (
	kittyLetterCodes = map[byte]Code{'A': Up, 'B': Down, 'C': Right, 'D': Left, 'H': Home, 'F': End}

	kittyFunctionalCodes = map[int]Code{3: Delete, 5: PageUp, 6: PageDown, 7: Home, 8: End}

	kittyControlCodes = map[int]Code{'a': Home, 'c': CtrlC, 'd': CtrlD, 'e': End, 'l': CtrlL, 'v': CtrlV}
)

// kittyKey is a key reported by the kitty keyboard protocol.
type kittyKey struct {
	final     byte
	codepoint int
	modifiers int
	event     int
}

func matchKittyKey(buffer []byte) match {
	prefix := []byte("\x1b[")
	if !bytes.HasPrefix(buffer, prefix) {
		return match{}
	}
	final := finalByteIndex(buffer, len(prefix))
	switch {
	case final < 0:
		return match{partial: true}
	case !strings.ContainsRune("u~ABCDFHZ", rune(buffer[final])):
		return match{}
	}

	size := final + 1
	key, ok := parseKittyKey(buffer[final], string(buffer[len(prefix):final]))
	if !ok || key.event == kittyEventRelease {
		return ignored(size)
	}
	event, ok := key.decode()
	if !ok {
		return ignored(size)
	}
	return matched(size, event)
}

// parseKittyKey reads "codepoint[:...][;modifiers[:event]]".
func parseKittyKey(final byte, encoded string) (kittyKey, bool) {
	parameters := strings.Split(encoded, ";")
	codepoint, _, _ := strings.Cut(parameters[0], ":")
	key := kittyKey{final: final}

	var err error
	if key.codepoint, err = strconv.Atoi(codepoint); err != nil {
		return kittyKey{}, false
	}
	if len(parameters) == 1 {
		return key, true
	}

	fields := strings.Split(parameters[1], ":")
	modifiers, err := strconv.Atoi(fields[0])
	if err != nil || modifiers < 1 {
		return kittyKey{}, false
	}
	key.modifiers = modifiers - 1
	if len(fields) == 1 {
		return key, true
	}
	key.event, err = strconv.Atoi(fields[1])
	return key, err == nil
}

func (key kittyKey) decode() (Event, bool) {
	alt := key.modifiers&kittyAlt != 0
	switch {
	case key.final == 'u':
		return key.decodeCodepoint()
	case key.final == '~':
		code, ok := kittyFunctionalCodes[key.codepoint]
		return Event{Code: code}, ok
	case key.final == 'Z':
		return Event{Code: ShiftTab}, key.modifiers&kittyShift != 0
	case key.final == 'A' && alt:
		return Event{Code: AltUp}, true
	case key.final == 'B' && alt:
		return Event{Code: AltDown}, true
	default:
		return Event{Code: kittyLetterCodes[key.final]}, true
	}
}

func (key kittyKey) decodeCodepoint() (Event, bool) {
	shift := key.modifiers&kittyShift != 0
	switch key.codepoint {
	case ' ':
		return Event{Code: Text, Text: " "}, shift
	case '\r', kittyKeypadEnter:
		if shift {
			return Event{Code: Newline}, true
		}
		return Event{Code: Enter}, true
	case '\t':
		if shift {
			return Event{Code: ShiftTab}, true
		}
		return Event{Code: Tab}, true
	case 0x1b:
		return Event{Code: Escape}, true
	case 0x7f:
		return Event{Code: Backspace}, true
	}

	letter := key.codepoint
	control := key.modifiers&kittyControl != 0 || key.modifiers&kittySuper != 0 && letter == 'v'
	if letter < ' ' {
		letter += 'a' - 1
		control = true
	}
	code, ok := kittyControlCodes[letter]
	return Event{Code: code}, ok && control
}
