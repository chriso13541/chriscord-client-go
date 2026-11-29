package main

// ── Keybinds ───────────────────────────────────────────────────────────
//
// Like Discord's Settings → Keybinds: a list of (action, key combination)
// pairs that work while Chriscord is in the background — in a game, a
// browser, anywhere. The list lives in the frontend (localStorage) and is
// handed over with SetKeybinds whenever it changes.
//
// How keys are seen: instead of a keyboard hook that sits in the middle of
// every key press on the computer, the app simply looks at which keys are
// held down, every keyPollEvery (keybinds_windows.go: GetAsyncKeyState;
// keybinds_linux.go: the X server's keymap). That's what Discord does on
// Linux too. Nothing is swallowed — the game still gets the key — and
// there's nothing to install or allow.
//
// Where that isn't possible (a Wayland session, macOS), GlobalKeybinds says
// so and the frontend watches keys itself while the window has focus,
// sending them here through KeybindEvent.
//
// Keys are named the way the browser names physical keys
// (KeyboardEvent.code: "KeyM", "Backquote", "F13", "ControlRight"…), plus
// "Mouse3" (middle button), "Mouse4" and "Mouse5" (the side buttons).
// Modifiers are "Ctrl", "Shift", "Alt" and "Meta", either side.
//
// Push to talk and push to mute are handled right here — the microphone
// opens the moment the key goes down, without a trip through the page.
// Every other action is passed to the frontend as "keybind:fire" and runs
// exactly as clicking its button would.

import (
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// KeybindSpec is one row of Settings → Keybinds.
type KeybindSpec struct {
	ID     string   `json:"id"`
	Action string   `json:"action"`
	Key    string   `json:"key"`  // KeyboardEvent.code, or Mouse3/4/5
	Mods   []string `json:"mods"` // Ctrl, Shift, Alt, Meta
}

// KeybindSupport tells Settings what to promise.
type KeybindSupport struct {
	Global bool   `json:"global"` // keybinds work while Chriscord is in the background
	Mouse  bool   `json:"mouse"`  // mouse side buttons work in the background too
	Reason string `json:"reason"` // when not global: why, in a sentence
}

// The actions handled here rather than in the page.
const (
	actionPushToTalk = "push_to_talk"
	actionPushToMute = "push_to_mute"
)

// keyPoller reads which keys are held right now (per platform).
type keyPoller interface {
	poll() error           // read the current state of the keyboard (and mouse) once
	down(code string) bool // was this key down at the last poll? false for keys it can't see
	close()
}

const (
	keyPollEvery = 15 * time.Millisecond  // with keybinds set: quick enough that push to talk feels instant
	keyIdleEvery = 250 * time.Millisecond // with none: just waiting for some to be set
)

var (
	kbMu      sync.Mutex
	kbBinds   []KeybindSpec
	kbPaused  atomic.Bool // while Settings is recording a new key combination
	kbStarted sync.Once
)

// ── The microphone gate: input mode, push to talk, push to mute ──

var (
	inputPTT      atomic.Bool  // input mode is push to talk (otherwise voice activity)
	pttHeld       atomic.Bool  // a push-to-talk key is down
	pttReleasedAt atomic.Int64 // when it was let go (UnixNano): the release delay counts from here
	pttDelay      atomic.Int64 // push-to-talk release delay, in nanoseconds
	ptmHeld       atomic.Bool  // a push-to-mute key is down
)

// micGateOpen reports whether the microphone may transmit as far as the
// input mode and push-to-talk/mute keys are concerned. Muting is separate
// (and comes first): see the capture loop in voice.go.
func micGateOpen() bool {
	if ptmHeld.Load() {
		return false
	}
	if !inputPTT.Load() {
		return true
	}
	if pttHeld.Load() {
		return true
	}
	return time.Now().UnixNano()-pttReleasedAt.Load() < pttDelay.Load()
}

// pushToTalkMode reports whether the input mode is push to talk: then
// everything the microphone hears while the key is held is sent, whatever
// the input sensitivity (as on Discord).
func pushToTalkMode() bool { return inputPTT.Load() }

// SetInputMode chooses "voice_activity" or "push_to_talk", and how long
// the microphone stays open after the push-to-talk key is let go (so the
// end of a word isn't clipped).
func (a *App) SetInputMode(mode string, releaseDelayMs int) {
	releaseDelayMs = max(0, min(releaseDelayMs, 2000))
	pttDelay.Store(int64(releaseDelayMs) * int64(time.Millisecond))
	ptt := mode == "push_to_talk"
	if inputPTT.Swap(ptt) != ptt && !ptt {
		pttHeld.Store(false)
	}
}

// SetKeybinds replaces the list of keybinds (from Settings).
func (a *App) SetKeybinds(binds []KeybindSpec) {
	clean := make([]KeybindSpec, 0, len(binds))
	for _, b := range binds {
		if b.Key == "" || b.Action == "" {
			continue // a row still waiting for its key
		}
		clean = append(clean, b)
	}
	kbMu.Lock()
	kbBinds = clean
	kbMu.Unlock()
	kbStarted.Do(func() { go a.keybindLoop() })
}

// PauseKeybinds stops keybinds firing while Settings records a new key
// combination — pressing your mute key to rebind it shouldn't also mute you.
func (a *App) PauseKeybinds(paused bool) {
	kbPaused.Store(paused)
	if paused {
		a.releaseHeld()
	}
}

// GlobalKeybinds reports whether keybinds work with Chriscord in the
// background on this computer.
func (a *App) GlobalKeybinds() KeybindSupport { return keybindSupport() }

// KeybindEvent is how the page reports a keybind it saw itself, where they
// can't be seen in the background (GlobalKeybinds().Global is false).
func (a *App) KeybindEvent(action string, down bool) {
	if kbPaused.Load() {
		return
	}
	a.keybindAction(action, down)
}

// keybindAction runs one action going down (pressed) or up (let go).
func (a *App) keybindAction(action string, down bool) {
	switch action {
	case actionPushToTalk:
		if !down && pttHeld.Load() {
			pttReleasedAt.Store(time.Now().UnixNano())
		}
		pttHeld.Store(down)
		a.emitKeybind("keybind:ptt", down)
	case actionPushToMute:
		ptmHeld.Store(down)
		a.emitKeybind("keybind:ptm", down)
	default:
		if down {
			a.emitKeybind("keybind:fire", action)
		}
	}
}

func (a *App) emitKeybind(name string, data any) {
	if a.ctx != nil {
		wailsruntime.EventsEmit(a.ctx, name, data)
	}
}

// releaseHeld lets go of push to talk / mute — when keybinds are paused or
// the list changes under a held key, so the microphone isn't left stuck.
func (a *App) releaseHeld() {
	if pttHeld.Load() {
		a.keybindAction(actionPushToTalk, false)
	}
	if ptmHeld.Load() {
		a.keybindAction(actionPushToMute, false)
	}
}

// keybindLoop watches the keyboard for as long as the app runs.
func (a *App) keybindLoop() {
	if !keybindSupport().Global {
		return // the page watches keys itself (KeybindEvent)
	}
	var (
		p      keyPoller
		active = map[string]bool{} // keybind ID → currently held
		failAt time.Time
	)
	defer func() {
		if p != nil {
			p.close()
		}
	}()
	for {
		kbMu.Lock()
		binds := kbBinds
		kbMu.Unlock()
		if len(binds) == 0 || kbPaused.Load() {
			if len(active) > 0 {
				a.releaseAll(active)
			}
			time.Sleep(keyIdleEvery)
			continue
		}
		if p == nil {
			if time.Since(failAt) < 5*time.Second {
				time.Sleep(keyIdleEvery)
				continue
			}
			np, err := newKeyPoller()
			if err != nil {
				log.Printf("keybinds: can't watch the keyboard: %v", err)
				failAt = time.Now()
				continue
			}
			p = np
		}
		if err := p.poll(); err != nil {
			log.Printf("keybinds: lost the keyboard (%v), trying again", err)
			p.close()
			p = nil
			a.releaseAll(active)
			failAt = time.Now()
			continue
		}
		a.checkBinds(p, binds, active)
		time.Sleep(keyPollEvery)
	}
}

// checkBinds compares each keybind against the keys held now and runs the
// ones that just went down or up.
func (a *App) checkBinds(p keyPoller, binds []KeybindSpec, active map[string]bool) {
	held := heldMods(p)
	seen := make(map[string]bool, len(binds))
	// Several keybinds for the same push action: held while any of them is.
	pushNow := map[string]bool{}
	for _, b := range binds {
		seen[b.ID] = true
		now := bindHeld(b, p.down(b.Key), held)
		was := active[b.ID]
		if isPushAction(b.Action) {
			pushNow[b.Action] = pushNow[b.Action] || now
			active[b.ID] = now
			continue
		}
		if now != was {
			active[b.ID] = now
			a.keybindAction(b.Action, now)
		}
	}
	for _, act := range []string{actionPushToTalk, actionPushToMute} {
		cur := pttHeld.Load()
		if act == actionPushToMute {
			cur = ptmHeld.Load()
		}
		if pushNow[act] != cur {
			a.keybindAction(act, pushNow[act])
		}
	}
	for id := range active {
		if !seen[id] {
			delete(active, id) // removed in Settings
		}
	}
}

func (a *App) releaseAll(active map[string]bool) {
	clear(active)
	a.releaseHeld()
}

func isPushAction(action string) bool {
	return action == actionPushToTalk || action == actionPushToMute
}

var allMods = []string{"Ctrl", "Shift", "Alt", "Meta"}

// modCodes are the physical keys behind each modifier.
var modCodes = map[string][2]string{
	"Ctrl":  {"ControlLeft", "ControlRight"},
	"Shift": {"ShiftLeft", "ShiftRight"},
	"Alt":   {"AltLeft", "AltRight"},
	"Meta":  {"MetaLeft", "MetaRight"},
}

// modOf says which modifier a key is, if it is one ("" if not).
func modOf(code string) string {
	for m, c := range modCodes {
		if code == c[0] || code == c[1] {
			return m
		}
	}
	return ""
}

// heldMods is which modifiers are down (either side).
func heldMods(p keyPoller) map[string]bool {
	held := make(map[string]bool, 4)
	for _, m := range allMods {
		c := modCodes[m]
		held[m] = p.down(c[0]) || p.down(c[1])
	}
	return held
}

// bindHeld decides whether a keybind is held, given its key and the
// modifiers down. Toggles want exactly their modifiers (so Ctrl+M doesn't
// also go off on Ctrl+Shift+M); push to talk/mute only needs its own to be
// among them — holding Shift to sprint mustn't stop you talking.
func bindHeld(b KeybindSpec, keyDown bool, held map[string]bool) bool {
	if !keyDown {
		return false
	}
	self := modOf(b.Key) // a modifier bound on its own, e.g. Right Ctrl
	for _, m := range allMods {
		want := slices.Contains(b.Mods, m)
		if m == self {
			continue
		}
		if want && !held[m] {
			return false
		}
		if !want && held[m] && !isPushAction(b.Action) {
			return false
		}
	}
	return true
}
