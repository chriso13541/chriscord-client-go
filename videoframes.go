package main

// videoframes.go — someone's video packets back into whole frames.
//
// This used to be pion's samplebuilder, which hands a frame over only once
// the first packet of the NEXT frame has arrived (it wants to know how long
// the frame lasts). Cameras send frames steadily, so that only cost one
// frame of delay. Screens don't: a captured screen only produces a frame
// when something on it changes, so the last change before the screen went
// still (the end of a scroll, the last letter typed, the keyframe a new
// viewer is sent) sat in the builder until the screen changed again —
// for a still screen, indefinitely. That's a frozen stream.
//
// Every sender here (pion's sample track, and rtpOut in avsync.go) sets the
// RTP marker bit on a frame's last packet, so a frame is complete the moment
// its marker packet arrives, and is passed on then.
//
// Packets arriving out of order are put back in order. A missing packet gets
// asmMaxWait to turn up (a retransmission: the NACK/RTX interceptors on both
// ends ask for it); after that its frame is given up and the next whole
// frame starts. Given-up frames are reported (dropped), so the caller can
// wait for — and ask for — a keyframe rather than feed the decoder frames
// that build on a picture it never got, which shows as a frozen or smeared
// picture until the next keyframe happens to come along.

import (
	"time"

	"github.com/pion/rtp"
)

const (
	asmMaxWait = 250 * time.Millisecond // how long a missing packet may take before its frame is given up
	asmMaxSpan = 1024                   // packets held at most while one is missing
)

type frameAssembler struct {
	newDep func() rtp.Depacketizer // a fresh one per frame (H.264's keeps fragments between packets)

	buf     map[uint16]*rtp.Packet
	next    uint16 // the first packet not yet passed on (or given up)
	newest  uint16
	started bool
	resync  bool // gave up mid-frame with its end not here yet: skip to after the next marker

	// When each missing packet was first seen to be missing (a later one
	// arrived): its wait counts from then, so losses close together are
	// waited for side by side, not one after another.
	missingAt map[uint16]time.Time
	gapSince  time.Time // the wait under way, for wait()
	// The newest frame still missing its end, with nothing after it: if
	// that end was lost and the screen has gone still, no later packet will
	// ever show the loss. stuck says how long it's been, so the caller can
	// ask for a fresh picture.
	tailSince time.Time

	dropped bool // a frame was given up since the last one passed on
}

func newFrameAssembler(newDep func() rtp.Depacketizer) *frameAssembler {
	return &frameAssembler{newDep: newDep, buf: map[uint16]*rtp.Packet{}, missingAt: map[uint16]time.Time{}}
}

// after: a comes after b (sequence numbers wrap).
func seqAfter(a, b uint16) bool { return a != b && a-b < 0x8000 }

// push takes one packet as it arrived (at now).
func (f *frameAssembler) push(p *rtp.Packet, now time.Time) {
	sn := p.SequenceNumber
	if f.resync {
		// Waiting for the end of a frame that was given up: everything up to
		// and including its marker packet belongs to it.
		if !f.started || !seqAfter(sn, f.next-1) {
			return
		}
		if p.Marker {
			f.resync = false
			f.tailSince = time.Time{}
			f.next = sn + 1
			f.newest = sn
			f.clearUpTo(f.next)
		}
		return
	}
	if !f.started {
		f.started = true
		f.next, f.newest = sn, sn
		// The first packet seen may be the middle of a frame: begin with a
		// clean frame, after the first marker.
		if p.Marker {
			f.next = sn + 1
			return
		}
		f.startResync()
		return
	}
	if !seqAfter(sn, f.next-1) {
		return // already passed on or given up: a late duplicate
	}
	if sn-f.next > asmMaxSpan {
		// Far ahead of where we are (the sender restarted, or a long gap):
		// drop everything held and start again at the next frame.
		clear(f.buf)
		clear(f.missingAt)
		f.dropped = true
		f.next, f.newest = sn, sn
		if p.Marker {
			f.next = sn + 1
		} else {
			f.startResync()
		}
		return
	}
	f.buf[sn] = p
	delete(f.missingAt, sn)
	if seqAfter(sn, f.newest) {
		for m := f.newest + 1; m != sn; m++ {
			f.missingAt[m] = now // skipped over: missing from now on
		}
		f.newest = sn
	}
}

// pop returns the next whole frame, if one is ready. dropped says frames
// were given up before it.
func (f *frameAssembler) pop(now time.Time) (frame []byte, ts uint32, dropped bool, ok bool) {
	for !f.resync && len(f.buf) > 0 {
		// The run of packets from next up to a marker, all one frame.
		first := f.buf[f.next]
		missing, haveMissing := uint16(0), false
		end := f.next
		complete := false
		if first == nil {
			missing, haveMissing = f.next, true
		} else {
			for sn := f.next; ; sn++ {
				p := f.buf[sn]
				if p == nil {
					missing, haveMissing = sn, true
					break
				}
				if p.Timestamp != first.Timestamp {
					// A new frame began with no marker on the last one
					// (shouldn't happen): give up the unfinished one.
					f.giveUpBefore(sn)
					break
				}
				if p.Marker {
					end, complete = sn, true
					break
				}
				if sn == f.newest {
					missing, haveMissing = sn+1, true // the rest isn't here yet
					break
				}
			}
		}
		if complete {
			f.gapSince, f.tailSince = time.Time{}, time.Time{}
			frame, ts = f.build(f.next, end)
			f.clearUpTo(end + 1)
			f.next = end + 1
			dropped, f.dropped = f.dropped, false
			if frame == nil {
				f.dropped = true
				continue
			}
			return frame, ts, dropped, true
		}
		if !haveMissing {
			continue // gave up an unfinished frame above: look again
		}
		// Waiting on a packet. Nothing after it is held: it's simply the
		// newest packet still on the way, not a loss.
		if !seqAfter(f.newest, missing-1) || missing == f.newest+1 {
			f.gapSince = time.Time{}
			if f.tailSince.IsZero() {
				f.tailSince = now
			}
			return nil, 0, false, false
		}
		f.tailSince = time.Time{}
		since, ok := f.missingAt[missing]
		if !ok {
			since = now
			f.missingAt[missing] = now
		}
		f.gapSince = since
		if now.Sub(since) < asmMaxWait {
			return nil, 0, false, false
		}
		// It's not coming: give up the frame it's in.
		f.gapSince = time.Time{}
		if first != nil {
			f.giveUpFrameAt(missing, first.Timestamp)
		} else {
			f.giveUpFrameAt(missing, f.tsAfter(missing))
		}
	}
	return nil, 0, false, false
}

// wait is how long until pop should be tried again even with no new packets
// (a missing packet's time running out); 0 if there's nothing to wait for.
func (f *frameAssembler) wait(now time.Time) time.Duration {
	if f.gapSince.IsZero() {
		return 0
	}
	if d := asmMaxWait - now.Sub(f.gapSince); d > time.Millisecond {
		return d
	}
	return time.Millisecond
}

// stuck: how long the newest frame has been waiting for its end with
// nothing arriving after it (0 if it isn't).
func (f *frameAssembler) stuck(now time.Time) time.Duration {
	if f.tailSince.IsZero() {
		return 0
	}
	return now.Sub(f.tailSince)
}

// giveUpBefore drops the packets before sn (an unfinished frame).
func (f *frameAssembler) giveUpBefore(sn uint16) {
	f.clearUpTo(sn)
	f.next = sn
	f.dropped = true
}

// tsAfter: the timestamp of the first packet held after sn.
func (f *frameAssembler) tsAfter(sn uint16) uint32 {
	for ; ; sn++ {
		if p := f.buf[sn]; p != nil {
			return p.Timestamp
		}
		if sn == f.newest {
			return 0
		}
	}
}

// giveUpFrameAt drops the frame (timestamp ts) the missing packet belongs
// to. The next frame starts at the first packet held after it with another
// timestamp that begins a frame — so a frame whose last packet was lost
// doesn't take the next one (often the very keyframe sent to recover) with
// it — or, failing that, after the next marker packet. If neither is here
// yet, packets are skipped until a marker goes by (resync).
func (f *frameAssembler) giveUpFrameAt(missing uint16, ts uint32) {
	f.dropped = true
	dep := f.newDep()
	for sn := missing; ; sn++ {
		if p := f.buf[sn]; p != nil {
			if p.Timestamp != ts && dep.IsPartitionHead(p.Payload) {
				f.clearUpTo(sn)
				f.next = sn
				return
			}
			if p.Marker {
				f.clearUpTo(sn + 1)
				f.next = sn + 1
				return
			}
		}
		if sn == f.newest {
			break
		}
	}
	clear(f.buf)
	clear(f.missingAt)
	f.next = f.newest + 1
	f.startResync()
}

// startResync: skip packets until a frame's last one has gone by. Counted
// as stuck while it lasts (the marker packet may itself have been lost).
func (f *frameAssembler) startResync() {
	f.resync = true
	f.tailSince = time.Now()
}

// clearUpTo forgets held (and missing) packets before sn.
func (f *frameAssembler) clearUpTo(sn uint16) {
	for k := range f.buf {
		if !seqAfter(k, sn-1) {
			delete(f.buf, k)
		}
	}
	for k := range f.missingAt {
		if !seqAfter(k, sn-1) {
			delete(f.missingAt, k)
		}
	}
}

// build depacketises packets from..to (one frame) into its bytes.
func (f *frameAssembler) build(from, to uint16) ([]byte, uint32) {
	dep := f.newDep()
	var out []byte
	ts := f.buf[from].Timestamp
	for sn := from; ; sn++ {
		p := f.buf[sn]
		if len(p.Payload) > 0 {
			b, err := dep.Unmarshal(p.Payload)
			if err != nil {
				return nil, ts
			}
			out = append(out, b...)
		}
		if sn == to {
			break
		}
	}
	return out, ts
}
