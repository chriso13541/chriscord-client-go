package main

// Keybinds on Windows: GetAsyncKeyState says whether a key (or mouse
// button) is down right now, whichever window has focus. Nothing is
// hooked or swallowed.
//
// One limit, the same one Discord has: while a program running as
// administrator has focus, Windows hides its keys from programs that
// aren't. Running a game as administrator means running Chriscord as
// administrator too for keybinds to work in it.

import (
	"strconv"
	"sync"
)

var (
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procMapVirtualKeyW   = user32.NewProc("MapVirtualKeyW")
)

func keybindSupport() KeybindSupport { return KeybindSupport{Global: true, Mouse: true} }

func newKeyPoller() (keyPoller, error) { return &winKeys{vk: map[string]uintptr{}}, nil }

type winKeys struct {
	mu sync.Mutex
	vk map[string]uintptr // code → virtual-key code, looked up once each
}

func (w *winKeys) poll() error { return nil } // each key is read as it's asked for
func (w *winKeys) close()      {}

func (w *winKeys) down(code string) bool {
	vk := w.vkFor(code)
	if vk == 0 {
		return false
	}
	r, _, _ := procGetAsyncKeyState.Call(vk)
	return uint16(r)&0x8000 != 0
}

func (w *winKeys) vkFor(code string) uintptr {
	w.mu.Lock()
	defer w.mu.Unlock()
	if vk, ok := w.vk[code]; ok {
		return vk
	}
	vk := winVK[code]
	// Letters, digits and punctuation: ask Windows which virtual key sits at
	// that place on the keyboard with the user's own layout (on AZERTY the
	// key where US keyboards have Q is A), so the key recorded in Settings
	// is the key watched here.
	if layoutKeys[code] {
		if sc, ok := keyEvdev[code]; ok {
			const mapvkVscToVk = 1
			if r, _, _ := procMapVirtualKeyW.Call(uintptr(sc), mapvkVscToVk); r != 0 {
				vk = r
			}
		}
	}
	w.vk[code] = vk
	return vk
}

// The keys whose meaning follows the keyboard layout.
var layoutKeys = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		m["Key"+string(c)] = true
	}
	for _, c := range "0123456789" {
		m["Digit"+string(c)] = true
	}
	for _, k := range []string{"Minus", "Equal", "BracketLeft", "BracketRight", "Backslash",
		"Semicolon", "Quote", "Backquote", "Comma", "Period", "Slash", "IntlBackslash"} {
		m[k] = true
	}
	return m
}()

// Virtual-key codes (US positions; layoutKeys are corrected above).
var winVK = func() map[string]uintptr {
	m := map[string]uintptr{
		"Mouse3": 0x04, "Mouse4": 0x05, "Mouse5": 0x06,
		"Backspace": 0x08, "Tab": 0x09, "Enter": 0x0D, "NumpadEnter": 0x0D,
		"Pause": 0x13, "CapsLock": 0x14, "Escape": 0x1B, "Space": 0x20,
		"PageUp": 0x21, "PageDown": 0x22, "End": 0x23, "Home": 0x24,
		"ArrowLeft": 0x25, "ArrowUp": 0x26, "ArrowRight": 0x27, "ArrowDown": 0x28,
		"PrintScreen": 0x2C, "Insert": 0x2D, "Delete": 0x2E,
		"MetaLeft": 0x5B, "MetaRight": 0x5C, "ContextMenu": 0x5D,
		"NumpadMultiply": 0x6A, "NumpadAdd": 0x6B, "NumpadSubtract": 0x6D,
		"NumpadDecimal": 0x6E, "NumpadDivide": 0x6F,
		"NumLock": 0x90, "ScrollLock": 0x91,
		"ShiftLeft": 0xA0, "ShiftRight": 0xA1, "ControlLeft": 0xA2, "ControlRight": 0xA3,
		"AltLeft": 0xA4, "AltRight": 0xA5,
		"AudioVolumeMute": 0xAD, "AudioVolumeDown": 0xAE, "AudioVolumeUp": 0xAF,
		"MediaTrackNext": 0xB0, "MediaTrackPrevious": 0xB1, "MediaStop": 0xB2, "MediaPlayPause": 0xB3,
		"Semicolon": 0xBA, "Equal": 0xBB, "Comma": 0xBC, "Minus": 0xBD, "Period": 0xBE,
		"Slash": 0xBF, "Backquote": 0xC0, "BracketLeft": 0xDB, "Backslash": 0xDC,
		"BracketRight": 0xDD, "Quote": 0xDE, "IntlBackslash": 0xE2,
	}
	for i := 0; i < 26; i++ {
		m["Key"+string(rune('A'+i))] = uintptr('A' + i)
	}
	for i := 0; i < 10; i++ {
		m["Digit"+string(rune('0'+i))] = uintptr('0' + i)
		m["Numpad"+string(rune('0'+i))] = uintptr(0x60 + i)
	}
	for i := 1; i <= 24; i++ {
		m["F"+strconv.Itoa(i)] = uintptr(0x70 + i - 1)
	}
	return m
}()
