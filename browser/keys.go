package browser

import (
	"fmt"
	"unicode/utf8"
)

// keys is each key that is not a character, by the name KeyboardEvent.key gives it, as the code point the engine
// takes it by: WebDriver's (W3C WebDriver, keyboard actions). The engine types any other string as text, a key's
// name too.
var keys = map[string]rune{
	"Backspace": 0xE003, "Tab": 0xE004, "Enter": 0xE006, "Escape": 0xE00C, "PageUp": 0xE00E, "PageDown": 0xE00F,
	"End": 0xE010, "Home": 0xE011, "ArrowLeft": 0xE012, "ArrowUp": 0xE013, "ArrowRight": 0xE014, "ArrowDown": 0xE015,
	"Insert": 0xE016, "Delete": 0xE017,
}

// Key is the key event of one character, or of a key by its KeyboardEvent.key name: Enter, Tab, Escape,
// Backspace, Delete, Insert, Home, End, PageUp, PageDown, ArrowLeft, ArrowRight, ArrowUp or ArrowDown. Pass it to
// [InputEventKeyDown] and [InputEventKeyUp].
func Key(name string) (KeyEvent, error) {
	if code, named := keys[name]; named {
		return KeyEvent{Key: string(code)}, nil
	}
	if utf8.RuneCountInString(name) != 1 {
		return KeyEvent{}, fmt.Errorf("TinyBrowser: no key %q", name)
	}
	return KeyEvent{Key: name}, nil
}
