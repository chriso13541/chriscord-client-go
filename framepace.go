package main

import (
	"fmt"
	"strconv"
	"time"
)

// framePace: when a screen share's next raw frame goes to FFmpeg (the
// feeds made in this app: the Wayland portal's, Windows' GDI copies, and
// the smaller second version of a share). Frames are due on a fixed
// schedule, start + i × interval, so small sleep errors don't add up.
//
// A slow computer can fall behind it: making a frame (copying, scaling)
// takes longer than its slot, or the encoder can't keep up and FFmpeg
// stops reading for a while. Sending every missed frame late would only
// put the share further behind, so once the loop is a whole slot or more
// late, the missed slots are dropped and it carries on with the frame due
// now. Viewers get fewer frames a second, but no delay that keeps growing.
//
// Dropping slots is only right because these inputs carry
// -use_wallclock_as_timestamps 1 (wallclockInput): FFmpeg stamps each
// frame with when it arrived. Without it FFmpeg counts frames at the
// nominal rate, every dropped slot would put its timestamps 1/fps further
// behind for good, and shareClock.videoCapture (avsync.go) would see the
// picture drift from its sound and re-anchor with a jump every few seconds.
type framePace struct {
	start    time.Time
	interval time.Duration
	i        int64 // the slot being waited for
	timer    *time.Timer

	dropped int // slots skipped since the caller last read it
}

func newFramePace(fps int) *framePace {
	if fps <= 0 {
		fps = 30
	}
	t := time.NewTimer(time.Hour)
	t.Stop()
	return &framePace{start: time.Now(), interval: time.Second / time.Duration(fps), timer: t}
}

// next waits until the next frame is due, then reports true; false if stop
// was closed meanwhile. Behind by a slot or more: the slots missed are
// dropped (counted in dropped) and it returns at once, for the frame due
// now.
func (p *framePace) next(stop <-chan struct{}) bool {
	due := p.start.Add(time.Duration(p.i) * p.interval)
	if late := time.Since(due); late >= p.interval {
		skip := int64(late / p.interval)
		p.i += skip
		p.dropped += int(skip)
		due = p.start.Add(time.Duration(p.i) * p.interval)
	}
	p.i++
	if d := time.Until(due); d > 0 {
		p.timer.Reset(d)
		select {
		case <-stop:
			p.timer.Stop()
			return false
		case <-p.timer.C:
			return true
		}
	}
	select {
	case <-stop:
		return false
	default:
		return true
	}
}

// takeDropped: slots dropped since the last call (for the feeds' logs).
func (p *framePace) takeDropped() int {
	n := p.dropped
	p.dropped = 0
	return n
}

func (p *framePace) stop() { p.timer.Stop() }

// wallclockInput: FFmpeg's options for a raw-video pipe this app feeds,
// before "-i pipe:0". -framerate is only the nominal rate; the timestamps
// are when each frame arrived (see framePace).
func wallclockInput(pixFmt string, w, h, fps int) []string {
	return []string{"-f", "rawvideo", "-pixel_format", pixFmt, "-video_size", fmt.Sprintf("%dx%d", w, h),
		"-framerate", strconv.Itoa(fps), "-use_wallclock_as_timestamps", "1"}
}
