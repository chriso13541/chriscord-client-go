//go:build linux

package main

// Keybinds on X11: QueryKeymap asks the X server which keys are down right
// now, whichever window has focus — what Discord does on Linux too. Nothing
// is grabbed, so the key still reaches the game.
//
// The middle mouse button comes from QueryPointer. The side buttons (4 and
// 5 in the browser, 8 and 9 to X) aren't in X's core button state, so on
// Linux they only work while Chriscord's window has focus.
//
// Wayland deliberately lets no program see keys meant for another, so there
// keybinds work while Chriscord has focus (the page watches for them).

import (
	"fmt"
	"os"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func keybindSupport() KeybindSupport {
	if isWayland() {
		return KeybindSupport{Reason: "Wayland doesn't let apps see keys pressed in other windows, so keybinds work while Chriscord is the focused window."}
	}
	if os.Getenv("DISPLAY") == "" {
		return KeybindSupport{Reason: "No X display, so keybinds work while Chriscord is the focused window."}
	}
	return KeybindSupport{Global: true}
}

type xKeys struct {
	c    *xgb.Conn
	root xproto.Window
	keys [32]byte
	mask uint16
}

func newKeyPoller() (keyPoller, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	setup := xproto.Setup(c)
	if setup == nil || len(setup.Roots) == 0 {
		c.Close()
		return nil, fmt.Errorf("no X screen")
	}
	return &xKeys{c: c, root: setup.DefaultScreen(c).Root}, nil
}

func (x *xKeys) poll() error {
	km, err := xproto.QueryKeymap(x.c).Reply()
	if err != nil {
		return err
	}
	copy(x.keys[:], km.Keys)
	if ptr, err := xproto.QueryPointer(x.c, x.root).Reply(); err == nil {
		x.mask = ptr.Mask
	}
	return nil
}

func (x *xKeys) down(code string) bool {
	if code == "Mouse3" {
		return x.mask&xproto.KeyButMaskButton2 != 0
	}
	ev, ok := keyEvdev[code]
	if !ok {
		return false
	}
	kc := int(ev) + 8
	if kc/8 >= len(x.keys) {
		return false
	}
	return x.keys[kc/8]&(1<<(kc%8)) != 0
}

func (x *xKeys) close() { x.c.Close() }
