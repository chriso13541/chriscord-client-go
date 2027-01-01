package main

import (
	"encoding/binary"
	"math"
	"testing"
)

// Every sound the app has is heard on both sides, and one that's different on
// each side stays that way.
func TestSoundsAreStereo(t *testing.T) {
	files, err := assets.ReadDir("frontend/sounds")
	if err != nil || len(files) == 0 {
		t.Fatal("no sounds", err)
	}
	for _, f := range files {
		b, _ := assets.ReadFile("frontend/sounds/" + f.Name())
		if ch := binary.LittleEndian.Uint16(b[22:]); ch != 2 {
			t.Errorf("%s has %d channel(s)", f.Name(), ch)
		}
		pcm, err := decodeWav48k(b)
		if err != nil {
			t.Fatal(f.Name(), err)
		}
		var q sfxQueue
		q.add(pcm, 1)
		buf := make([]int16, len(pcm)+200)
		q.mixInto(buf, 2)
		var l, r float64
		for i := 0; i+1 < len(buf); i += 2 {
			l, r = l+math.Abs(float64(buf[i])), r+math.Abs(float64(buf[i+1]))
		}
		if l == 0 || r == 0 || math.Abs(l-r) > l/100 {
			t.Errorf("%s: left %.0f, right %.0f", f.Name(), l, r)
		}
		if q.busy() {
			t.Errorf("%s never ends", f.Name())
		}
	}
	var q sfxQueue
	q.add([]float32{.5, 0, .5, 0}, 1)
	buf := make([]int16, 4)
	q.mixInto(buf, 2)
	if buf[0] < 16000 || buf[1] != 0 {
		t.Error("left only came out as", buf)
	}
}
