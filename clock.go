package main

// ── This computer's clock ──
//
// A plugin lane's hello carries the time, and a plugin refuses one more
// than 10 minutes from its own clock (lane.go). A computer whose clock is
// off — a dual boot where Windows reads the hardware clock as local time
// and Linux keeps it in UTC, before Windows has synced — had every lane
// refused: plugin commands went nowhere and a music bot didn't play, with
// nothing saying why.
//
// The app still only ever signs this computer's own time: the server isn't
// trusted to say what time it is (it could have hellos stamped for later,
// to replay them then). What it does:
//
//   - Says so. Each connect compares this computer's clock with the
//     server's Date header and, if they're further apart than clockWarnOver,
//     shows a warning ("clock:off"). The server's word only decides whether
//     a warning shows — a lying server gets a needless warning, nothing
//     more.
//   - Notices the clock changing under the app (Windows syncing, a manual
//     change, waking from sleep): the wall clock moving apart from the
//     monotonic one (watchClock). Then it reconnects, as if restarted:
//     lanes are opened again with the corrected time, the member list and
//     channel keys are fetched again, and the clock is compared again.

import (
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	clockWarnOver  = 2 * time.Minute  // further than this from the server's: say so (plugins refuse past 10)
	clockJumpOver  = 30 * time.Second // a jump bigger than this is the clock changing
	clockMaxOffset = 30 * 24 * time.Hour
)

var (
	clockMu     sync.Mutex
	clockOffset time.Duration // server − this computer, as last measured (0: close enough, or unknown)
)

// noteServerDate: the server's Date header from a response that left at
// about sent and came back at got (this computer's clock).
func noteServerDate(h http.Header, sent, got time.Time) {
	d, err := http.ParseTime(h.Get("Date"))
	if err != nil {
		return
	}
	// The header has whole seconds and was stamped somewhere in the round
	// trip: the middle of it, plus half a second.
	local := sent.Add(got.Sub(sent) / 2)
	off := d.Add(500 * time.Millisecond).Sub(local.Round(0))
	if off > -clockWarnOver && off < clockWarnOver || off < -clockMaxOffset || off > clockMaxOffset {
		off = 0
	}
	clockMu.Lock()
	before := clockOffset
	clockOffset = off
	clockMu.Unlock()
	if off != before && off != 0 {
		log.Printf("clock: this computer's clock is %v from the server's — plugins will refuse its lanes", (-off).Round(time.Second))
	}
}

// ClockWarning is what the page shows about this computer's clock, if
// anything: "" when it's within clockWarnOver of the server's.
func (a *App) ClockWarning() string {
	clockMu.Lock()
	off := clockOffset
	clockMu.Unlock()
	if off == 0 {
		return ""
	}
	way := "ahead of"
	if off > 0 {
		way = "behind"
	}
	return "This computer's clock is " + roughDuration(off) + " " + way + " the server's, by the server's reckoning. " +
		"Plugins (a music bot, say) refuse connections from it until it's set right — check the system's date, time and time zone. " +
		"The app reconnects by itself once it's fixed."
}

// roughDuration: "5 h", "12 min" — about how far.
func roughDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d >= 48*time.Hour:
		return strconv.Itoa(int(d.Hours()/24+0.5)) + " days"
	case d >= 90*time.Minute:
		return strconv.Itoa(int(d.Hours()+0.5)) + " h"
	default:
		return strconv.Itoa(int(d.Minutes()+0.5)) + " min"
	}
}

// watchClock calls onJump whenever this computer's clock is changed under
// the app. Go's time.Now carries a monotonic reading beside the wall clock:
// set the clock and the wall clock moves, the monotonic one doesn't.
// (Coming back from sleep can look the same on some systems — reconnecting
// then does no harm.)
func watchClock(every time.Duration, onJump func(time.Duration)) {
	go func() {
		prev := time.Now()
		for {
			time.Sleep(every)
			now := time.Now()
			mono := now.Sub(prev)                   // monotonic
			wall := now.Round(0).Sub(prev.Round(0)) // wall clock (Round(0) drops the monotonic reading)
			prev = now
			if jump := wall - mono; jump > clockJumpOver || jump < -clockJumpOver {
				onJump(jump)
			}
		}
	}()
}
