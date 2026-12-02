package main

// chatplayer.go — chat videos and audio played by the app itself (Linux).
//
// The web view on Linux (WebKitGTK) plays <video>/<audio> through the
// distro's GStreamer plugins, so whether a video in chat plays depends on
// what the distro installed: Gentoo without gst-plugins-good plays nothing,
// most distros can't play H.264 without an extra package, and the
// fallback was converting the whole file to a format GStreamer has, and
// keeping that copy. Instead, the app plays them with what it brings
// along on every platform: its own FFmpeg decodes, PortAudio (as in calls)
// plays the sound, and the pictures go to the page as JPEGs the way call
// video does on Linux (media.go, kind mediaChatPlayer), drawn on a canvas
// over the page's <video>. The page's player keeps its controls; its
// <video> just has these behind it (see the page's nativeMedia).
//
// FFmpeg reads the file from the app's local media server (localmedia.go:
// encrypted files decrypted on the fly, only the parts it asks for —
// nothing is stored). One FFmpeg per playing video, started where you
// press play and stopped on pause; seeking starts a new one there. Its
// output: JPEG pictures at a steady 30 a second (so each one's time is
// known: start + n/30) on stdout, and 48 kHz stereo sound on pipe 3. The
// sound sets the pace — pictures are shown when the sound reaches their
// time, and skipped if they fall behind — so they stay in step whatever
// the computer's speed.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gordonklaus/portaudio"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	mediaChatPlayer byte = 4  // frames of a chat video, for the page (media.go)
	playerFPS            = 30 // pictures a second, at most
	playerMaxW           = 1280
	playerChunk          = 960 // audio frames per write: 20 ms at 48 kHz
)

// PlayerInfo: what's known about a video or audio file before it plays.
type PlayerInfo struct {
	ID       string  `json:"id"`
	Duration float64 `json:"duration"` // seconds (0: unknown)
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	HasVideo bool    `json:"hasVideo"`
	HasAudio bool    `json:"hasAudio"`
}

type chatPlayer struct {
	PlayerInfo
	src     string
	speaker string
	volume  atomic.Uint64 // float64 bits, 0–1

	mu   sync.Mutex
	run  *playerRun // the pipeline playing now (nil: paused)
	pos  float64    // where it is when paused
	ends bool       // reached the end
}

// playerRun: one FFmpeg (from `at`) and the goroutines around it.
type playerRun struct {
	p       *chatPlayer
	at      float64
	cmd     *exec.Cmd
	stop    chan struct{}
	stopped sync.Once
	written atomic.Int64 // audio frames handed to the speaker
	latency float64      // the speaker's, seconds
	started time.Time    // (no sound: the clock is the wall clock)
	audioOn atomic.Bool  // the sound has started

	// The clock goes by the wall clock from wallFrom at wallAt on: no
	// sound, the speaker wouldn't open, or the sound ended first.
	mu       sync.Mutex
	wall     bool
	wallFrom float64
	wallAt   time.Time
}

var players = struct {
	sync.Mutex
	m map[string]*chatPlayer
	n int
}{m: map[string]*chatPlayer{}}

// PlayerOpen gets a file of the chat ready to play (path as for
// GetFileLink): its length and size. speaker: the device chosen in
// Settings ("" for the default). kind "audio": just its sound, even if
// the file has pictures too.
func (a *App) PlayerOpen(path, speaker, kind string) (PlayerInfo, error) {
	if goruntime.GOOS != "linux" {
		return PlayerInfo{}, errors.New("only on Linux")
	}
	if !ffmpegHasHTTP() {
		return PlayerInfo{}, errors.New("this FFmpeg can't play chat media — rebuild it (ffmpeg/build-ffmpeg.sh linux)")
	}
	var src string
	if strings.HasPrefix(path, fileLocalPrefix) {
		base, err := a.mediaServer()
		if err != nil {
			return PlayerInfo{}, err
		}
		src = base + path
	} else {
		link, err := a.GetFileLink(path)
		if err != nil {
			return PlayerInfo{}, err
		}
		if !strings.HasPrefix(link, "http://") {
			return PlayerInfo{}, errors.New("not over plain http") // the page plays it itself
		}
		src = link
	}
	info, err := probePlayerMedia(src)
	if err != nil {
		return PlayerInfo{}, err
	}
	if kind == "audio" {
		if !info.HasAudio {
			return PlayerInfo{}, errors.New("no sound in it")
		}
		info.HasVideo = false
	}
	p := &chatPlayer{PlayerInfo: info, src: src, speaker: speaker}
	p.volume.Store(math.Float64bits(1))
	players.Lock()
	players.n++
	p.ID = "p" + strconv.Itoa(players.n)
	players.m[p.ID] = p
	players.Unlock()
	return p.PlayerInfo, nil
}

func player(id string) (*chatPlayer, error) {
	players.Lock()
	defer players.Unlock()
	p := players.m[id]
	if p == nil {
		return nil, errors.New("no such player")
	}
	return p, nil
}

// PlayerPlay plays from `at` seconds (pausing any other player).
func (a *App) PlayerPlay(id string, at float64) error {
	p, err := player(id)
	if err != nil {
		return err
	}
	players.Lock()
	others := []*chatPlayer{}
	for _, o := range players.m {
		if o != p {
			others = append(others, o)
		}
	}
	players.Unlock()
	for _, o := range others {
		o.halt()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != nil {
		p.run.end()
		p.run = nil
	}
	if p.Duration > 0 && at >= p.Duration-0.05 {
		at = 0
	}
	p.pos, p.ends = math.Max(0, at), false
	r, err := a.startRun(p, p.pos)
	if err != nil {
		return err
	}
	p.run = r
	return nil
}

// PlayerPause stops it where it is; returns that position.
func (a *App) PlayerPause(id string) float64 {
	p, err := player(id)
	if err != nil {
		return 0
	}
	return p.halt()
}

func (p *chatPlayer) halt() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != nil {
		p.pos = p.run.clock()
		p.run.end()
		p.run = nil
	}
	return p.pos
}

// PlayerSeek moves to `to` seconds: playing on from there if it was
// playing, else showing that moment's picture.
func (a *App) PlayerSeek(id string, to float64) error {
	p, err := player(id)
	if err != nil {
		return err
	}
	p.mu.Lock()
	playing := p.run != nil
	p.mu.Unlock()
	if playing {
		return a.PlayerPlay(id, to)
	}
	p.mu.Lock()
	p.pos, p.ends = math.Max(0, to), false
	p.mu.Unlock()
	if p.HasVideo {
		go func() {
			if jpg, err := posterAt(p.src, to); err == nil && len(jpg) > 0 {
				videoOut.add(mediaFrame{kind: mediaChatPlayer, key: true, jpeg: true, user: p.ID, data: jpg})
			}
		}()
	}
	return nil
}

// PlayerVolume sets its volume, 0–1.
func (a *App) PlayerVolume(id string, v float64) {
	if p, err := player(id); err == nil {
		p.volume.Store(math.Float64bits(math.Max(0, math.Min(1, v))))
	}
}

// PlayerClose stops it for good (its message went off screen).
func (a *App) PlayerClose(id string) {
	p, err := player(id)
	if err != nil {
		return
	}
	p.halt()
	players.Lock()
	delete(players.m, id)
	players.Unlock()
}

// ── Playing ─────────────────────────────────────────────────────────────

func (a *App) startRun(p *chatPlayer, at float64) (*playerRun, error) {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	if at > 0 {
		args = append(args, "-ss", strconv.FormatFloat(at, 'f', 3, 64))
	}
	args = append(args, "-i", p.src)
	var audioR, audioW *os.File
	if p.HasVideo {
		args = append(args, "-map", "0:v:0", "-an",
			"-vf", fmt.Sprintf("fps=%d,scale='min(%d,iw)':-2:flags=bilinear,format=yuvj420p", playerFPS, playerMaxW),
			"-q:v", "5", "-f", "mjpeg", "pipe:1")
	}
	if p.HasAudio {
		var err error
		if audioR, audioW, err = os.Pipe(); err != nil {
			return nil, err
		}
		args = append(args, "-map", "0:a:0", "-vn", "-ac", "2", "-ar", "48000", "-f", "s16le", "pipe:3")
	}
	cmd := ffmpegCmd(args...)
	if audioW != nil {
		cmd.ExtraFiles = []*os.File{audioW}
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 2048}
	var stdout io.ReadCloser
	if p.HasVideo {
		var err error
		if stdout, err = cmd.StdoutPipe(); err != nil {
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		if audioR != nil {
			audioR.Close()
			audioW.Close()
		}
		return nil, err
	}
	if audioW != nil {
		audioW.Close() // FFmpeg has its own copy
	}
	r := &playerRun{p: p, at: at, cmd: cmd, stop: make(chan struct{}), started: time.Now()}

	// Pictures and sound come out of FFmpeg together; each is read into a
	// queue of its own (a couple of seconds' worth), so neither holds the
	// other up. When both are full, FFmpeg waits.
	type pic struct {
		n   int
		jpg []byte
	}
	pics := make(chan pic, 60)
	sound := make(chan []byte, 150)
	var wg sync.WaitGroup
	if p.HasVideo {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(pics)
			br := bufio.NewReaderSize(stdout, 256<<10)
			for n := 0; ; n++ {
				jpg, err := readJPEG(br)
				if err != nil {
					return
				}
				select {
				case pics <- pic{n, jpg}:
				case <-r.stop:
					return
				}
			}
		}()
	} else {
		close(pics)
	}
	if p.HasAudio {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(sound)
			defer audioR.Close()
			for {
				b := make([]byte, playerChunk*4)
				if _, err := io.ReadFull(audioR, b); err != nil {
					return // (a last partial chunk is dropped: 20 ms at most)
				}
				select {
				case sound <- b:
				case <-r.stop:
					return
				}
			}
		}()
	} else {
		close(sound)
	}
	go func() { // FFmpeg's end
		wg.Wait()
		cmd.Wait()
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			select {
			case <-r.stop: // stopped by us: of course it complains
			default:
				log.Printf("player: FFmpeg: %s", lastLine([]byte(msg)))
			}
		}
	}()

	done := make(chan struct{}, 2)
	// The sound, and the clock.
	go func() {
		defer func() { done <- struct{}{} }()
		if !p.HasAudio {
			return
		}
		goruntime.LockOSThread()
		defer goruntime.UnlockOSThread()
		device, err := findDeviceByName(p.speaker, false)
		if err != nil {
			log.Printf("player: no speaker: %v", err)
			r.toWall()
			for range sound { // drain, so FFmpeg isn't held up
			}
			return
		}
		buf := make([]int16, playerChunk*2)
		stream, err := openAudioStream(p.speaker, false, portaudio.StreamParameters{
			Output:          portaudio.StreamDeviceParameters{Device: device, Channels: 2, Latency: device.DefaultHighOutputLatency},
			SampleRate:      48000,
			FramesPerBuffer: playerChunk,
		}, buf)
		if err != nil {
			log.Printf("player: couldn't open the speaker: %v", err)
			r.toWall()
			for range sound {
			}
			return
		}
		defer stream.Close()
		if info := stream.Info(); info != nil {
			r.latency = info.OutputLatency.Seconds()
		}
		if err := stream.Start(); err != nil {
			return
		}
		defer stream.Stop()
		for {
			var b []byte
			var ok bool
			select {
			case b, ok = <-sound:
			case <-r.stop:
				return
			}
			if !ok {
				// The end of the sound (the pictures may go on a little):
				// let what's queued play out.
				r.toWall()
				time.Sleep(time.Duration(r.latency * float64(time.Second)))
				return
			}
			vol := math.Float64frombits(p.volume.Load())
			for i := range buf {
				buf[i] = int16(math.Max(-32768, math.Min(32767, float64(int16(binary.LittleEndian.Uint16(b[i*2:])))*vol)))
			}
			if err := stream.Write(); err != nil && !audioGlitch(err) {
				log.Printf("player: speaker stopped: %v", err)
				r.toWall()
				for range sound {
				}
				return
			}
			if r.written.Add(playerChunk) == playerChunk {
				r.audioOn.Store(true)
			}
		}
	}()
	// The pictures, each when the clock reaches it.
	go func() {
		defer func() { done <- struct{}{} }()
		for f := range pics {
			due := at + float64(f.n)/playerFPS
			for {
				now := r.clock()
				if now >= due-0.008 {
					break
				}
				select {
				case <-r.stop:
					return
				case <-time.After(time.Duration(math.Min(due-now, 0.02) * float64(time.Second))):
				}
			}
			// Fallen behind by more than a few frames, with newer ones
			// waiting: skip this one.
			if r.clock()-due > 0.1 && len(pics) > 0 {
				continue
			}
			videoOut.add(mediaFrame{kind: mediaChatPlayer, key: true, jpeg: true, cap: due * 1000, user: p.ID, data: f.jpg})
		}
	}()
	// Where it's got to, for the seek bar; and the end.
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		finished := 0
		for {
			select {
			case <-r.stop:
				return
			case <-done:
				if finished++; finished < 2 {
					continue
				}
				// Both done: played to the end (not stopped).
				select {
				case <-r.stop:
					return
				default:
				}
				p.mu.Lock()
				if p.run == r {
					p.run, p.ends = nil, true
					if p.Duration > 0 {
						p.pos = p.Duration
					} else {
						p.pos = r.clock()
					}
				}
				p.mu.Unlock()
				r.end()
				wailsruntime.EventsEmit(a.ctx, "player:ended", p.ID)
				return
			case <-t.C:
				wailsruntime.EventsEmit(a.ctx, "player:time", map[string]any{"id": p.ID, "t": r.clock()})
			}
		}
	}()
	return r, nil
}

// clock: where playback is, in seconds — by the sound when there is any
// (what's been played: handed over, less what's still in the speaker's
// buffer), else by the wall clock.
func (r *playerRun) clock() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wall {
		return r.wallFrom + time.Since(r.wallAt).Seconds()
	}
	return r.soundClock()
}

func (r *playerRun) soundClock() float64 {
	if r.p.HasAudio {
		if !r.audioOn.Load() {
			return r.at
		}
		return r.at + math.Max(0, float64(r.written.Load())/48000-r.latency)
	}
	return r.at + time.Since(r.started).Seconds()
}

// toWall: from now on the clock runs on its own, from where it is.
func (r *playerRun) toWall() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.wall {
		r.wallFrom, r.wallAt, r.wall = r.soundClock(), time.Now(), true
	}
}

func (r *playerRun) end() {
	r.stopped.Do(func() {
		close(r.stop)
		if r.cmd.Process != nil {
			r.cmd.Process.Kill()
		}
	})
}

// ── Finding out what it is ──────────────────────────────────────────────

var (
	rePlayerDuration = regexp.MustCompile(`Duration: (\d+):(\d\d):(\d\d(?:\.\d+)?)`)
	rePlayerVideo    = regexp.MustCompile(`Stream #\S+.*: Video: .*?, (\d{2,5})x(\d{2,5})`)
	rePlayerAudio    = regexp.MustCompile(`Stream #\S+.*: Audio: `)
)

// probePlayerMedia: FFmpeg describes the input before saying there's no output.
func probePlayerMedia(src string) (PlayerInfo, error) {
	out, _ := runFFmpegForPlayer(15*time.Second, "-hide_banner", "-nostdin", "-i", src)
	s := string(out)
	var info PlayerInfo
	if m := rePlayerDuration.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		sec, _ := strconv.ParseFloat(m[3], 64)
		info.Duration = float64(h*3600+mi*60) + sec
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "(attached pic)") {
			continue // an album cover, not video
		}
		if m := rePlayerVideo.FindStringSubmatch(line); m != nil && !info.HasVideo {
			info.HasVideo = true
			info.Width, _ = strconv.Atoi(m[1])
			info.Height, _ = strconv.Atoi(m[2])
		}
		if rePlayerAudio.MatchString(line) {
			info.HasAudio = true
		}
	}
	if !info.HasVideo && !info.HasAudio {
		msg := lastLine(out)
		if msg == "" {
			msg = "nothing to play"
		}
		return info, errors.New(msg)
	}
	return info, nil
}

// runFFmpegForPlayer runs FFmpeg for at most d, returning all it printed.
func runFFmpegForPlayer(d time.Duration, args ...string) ([]byte, error) {
	cmd := ffmpegCmd(args...)
	var buf strings.Builder
	w := &limitedWriter{w: &buf, n: 64 << 10}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	t := time.AfterFunc(d, func() { cmd.Process.Kill() })
	err := cmd.Wait()
	t.Stop()
	return []byte(buf.String()), err
}
