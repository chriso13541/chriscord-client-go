package main

import (
	"testing"
	"time"
)

// On time: one frame a slot, nothing dropped.
func TestFramePaceOnTime(t *testing.T) {
	p := newFramePace(100) // 10 ms slots
	defer p.stop()
	stop := make(chan struct{})
	t0 := time.Now()
	for k := 0; k < 20; k++ {
		if !p.next(stop) {
			t.Fatal("stopped")
		}
	}
	if el := time.Since(t0); el < 180*time.Millisecond || el > 400*time.Millisecond {
		t.Fatalf("20 frames at 100/s took %v", el)
	}
	if d := p.takeDropped(); d != 0 {
		t.Fatalf("dropped %d on time", d)
	}
}

// A stall: the missed slots are dropped, not sent in a burst, and the loop
// is back on the schedule straight after.
func TestFramePaceDropsAfterStall(t *testing.T) {
	p := newFramePace(100)
	defer p.stop()
	stop := make(chan struct{})
	p.next(stop)
	time.Sleep(105 * time.Millisecond) // ~10 slots
	t0 := time.Now()
	p.next(stop) // the frame due now: at once
	if el := time.Since(t0); el > 5*time.Millisecond {
		t.Fatalf("after a stall it waited %v", el)
	}
	if d := p.takeDropped(); d < 8 || d > 11 {
		t.Fatalf("dropped %d slots, want ~9", d)
	}
	t0 = time.Now()
	p.next(stop) // and the one after waits for its slot again
	if el := time.Since(t0); el < 2*time.Millisecond {
		t.Fatalf("no wait after catching up (%v): it's sending a backlog", el)
	}
}

// Steadily too slow (each frame takes 1.3 slots): frames go out at the
// rate the computer manages, the rest dropped, never a growing backlog.
func TestFramePaceSlowSteady(t *testing.T) {
	p := newFramePace(100)
	defer p.stop()
	stop := make(chan struct{})
	t0 := time.Now()
	sent := 0
	for time.Since(t0) < 500*time.Millisecond {
		p.next(stop)
		time.Sleep(13 * time.Millisecond)
		sent++
	}
	dropped := p.takeDropped()
	// lag: how far the slot being waited for is behind the clock
	lag := time.Since(p.start.Add(time.Duration(p.i) * p.interval))
	if lag > p.interval+15*time.Millisecond {
		t.Fatalf("fell %v behind (sent %d, dropped %d)", lag, sent, dropped)
	}
	if dropped == 0 {
		t.Fatal("nothing dropped while too slow")
	}
}

func TestFramePaceStop(t *testing.T) {
	p := newFramePace(1) // a second a slot
	defer p.stop()
	stop := make(chan struct{})
	p.next(stop)
	go func() { time.Sleep(20 * time.Millisecond); close(stop) }()
	t0 := time.Now()
	if p.next(stop) {
		t.Fatal("next didn't see stop")
	}
	if time.Since(t0) > 500*time.Millisecond {
		t.Fatal("stop took the whole slot")
	}
}

func TestWallclockInput(t *testing.T) {
	got := wallclockInput("bgra", 1920, 1080, 60)
	want := []string{"-f", "rawvideo", "-pixel_format", "bgra", "-video_size", "1920x1080",
		"-framerate", "60", "-use_wallclock_as_timestamps", "1"}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%q", got)
		}
	}
}
