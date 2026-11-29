//go:build !windows && !linux

package main

import "errors"

// macOS: watching keys in other apps needs the Accessibility/Input
// Monitoring permission and a signed app, which Chriscord doesn't have yet,
// so keybinds work while its window has focus (the page watches for them).

func keybindSupport() KeybindSupport {
	return KeybindSupport{Reason: "On this system keybinds work while Chriscord is the focused window."}
}

func newKeyPoller() (keyPoller, error) { return nil, errors.New("not supported here") }
