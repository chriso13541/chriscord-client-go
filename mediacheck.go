package main

// mediacheck.go — Linux: what the web view needs to play chat media, and
// video thumbnails made without it.
//
// The web view (WebKitGTK) plays <video>/<audio> through the distro's
// GStreamer plugins. A system missing the basic ones — Gentoo without
// gst-plugins-good, say — doesn't just fail to play: WebKit asks for an
// "autoaudiosink" that isn't there and carries on with nothing, and the
// video is dead ("GStreamer element autoaudiosink not found", then GLib
// criticals). LinuxMediaSupport looks for the plugin files first, so the
// page can say what to install instead of trying (and offer "Open in video
// player" meanwhile).
//
// Thumbnails: on Linux a chat video isn't loaded until it's played (each
// one is a GStreamer pipeline — a channel of them made slow computers
// crawl), so it had no first frame to show. VideoPoster makes one with the
// app's own FFmpeg instead, reading just the start of the file from the
// local media server (localmedia.go) — it fetches only the bytes it needs
// — and keeps it in the cache folder.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MediaSupport: for the page (Linux only; elsewhere OK).
type MediaSupport struct {
	OK      bool     `json:"ok"`      // the web view can play media at all
	Convert bool     `json:"convert"` // and plays the app's converted copies (WebM: VP8 + Opus)
	Missing []string `json:"missing"` // GStreamer plugins not found, by name
	Install string   `json:"install"` // what to install, for this distro
	// H264: the web view can decode H.264 video and AAC sound — what
	// almost every video sent from Windows (and phones) is. Without it
	// those are converted before they play (localmedia.go); H264Install
	// says what to install so they play straight away.
	H264        bool   `json:"h264"`
	H264Install string `json:"h264Install"`
}

var mediaSupport struct {
	once sync.Once
	v    MediaSupport
}

// LinuxMediaSupport: whether this computer's GStreamer has what the web
// view needs for chat videos and audio.
func (a *App) LinuxMediaSupport() MediaSupport {
	if goruntime.GOOS != "linux" {
		return MediaSupport{OK: true, Convert: true}
	}
	mediaSupport.once.Do(func() { mediaSupport.v = checkGStreamer() })
	return mediaSupport.v
}

// gstPluginDirs: where GStreamer looks for its plugins.
func gstPluginDirs() []string {
	var dirs []string
	for _, env := range []string{"GST_PLUGIN_SYSTEM_PATH_1_0", "GST_PLUGIN_PATH_1_0", "GST_PLUGIN_SYSTEM_PATH", "GST_PLUGIN_PATH"} {
		for _, d := range strings.Split(os.Getenv(env), ":") {
			if d != "" {
				dirs = append(dirs, d)
			}
		}
	}
	for _, lib := range []string{"/usr/lib64", "/usr/lib", "/usr/local/lib64", "/usr/local/lib",
		"/usr/lib/x86_64-linux-gnu", "/usr/lib/aarch64-linux-gnu", "/usr/lib/i386-linux-gnu", "/usr/lib/arm-linux-gnueabihf"} {
		dirs = append(dirs, filepath.Join(lib, "gstreamer-1.0"))
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			continue
		}
		seen[d] = true
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

func checkGStreamer() MediaSupport {
	dirs := gstPluginDirs()
	if len(dirs) == 0 {
		// Can't tell (an unusual layout): let the web view try.
		return MediaSupport{OK: true, Convert: true}
	}
	have := func(plugin string) bool {
		for _, d := range dirs {
			if _, err := os.Stat(filepath.Join(d, "libgst"+plugin+".so")); err == nil {
				return true
			}
		}
		return false
	}
	var missing []string
	need := func(plugin string) bool {
		if have(plugin) {
			return true
		}
		missing = append(missing, plugin)
		return false
	}
	ok := need("playback")        // playbin (gst-plugins-base)
	ok = need("autodetect") && ok // autoaudiosink / autovideosink (gst-plugins-good)
	// Somewhere for the sound to go.
	if !have("pulseaudio") && !have("pipewire") && !have("alsa") {
		missing = append(missing, "pulseaudio")
		ok = false
	}
	conv := need("matroska") // WebM (gst-plugins-good)
	conv = need("vpx") && conv
	conv = need("opus") && conv
	s := MediaSupport{OK: ok, Convert: ok && conv, Missing: missing}
	if len(missing) > 0 {
		s.Install = gstInstallHint(missing)
	}
	s.H264 = gstDecodesH264(have)
	if !s.H264 {
		s.H264Install = gstInstallHint([]string{"libav"})
	}
	return s
}

// gstDecodesH264: whether GStreamer can decode H.264 and AAC, the way the
// web view would. OpenH264 doesn't count: it's ranked out for the web view
// (webview_linux.go), since it locks the window up.
//
// gst-inspect-1.0 asks GStreamer itself, which also catches gst-libav
// built on an FFmpeg without H.264 (Fedora's ffmpeg-free: the plugin is
// there, avdec_h264 isn't). Without the tool, the plugin file has to do.
func gstDecodesH264(have func(string) bool) bool {
	if p, err := exec.LookPath("gst-inspect-1.0"); err == nil {
		exists := func(el string) bool { return exec.Command(p, "--exists", el).Run() == nil }
		video := exists("avdec_h264") || exists("nvh264dec") || exists("vah264dec")
		sound := exists("avdec_aac") || exists("fdkaacdec") || exists("faad")
		return video && sound
	}
	return have("libav")
}

// gstInstallHint: the packages with those plugins, for this distro.
func gstInstallHint(missing []string) string {
	// ID and ID_LIKE from os-release: "gentoo", "ubuntu debian", …
	var ids []string
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "ID="); ok {
			ids = append(ids, strings.Fields(strings.ToLower(strings.Trim(v, `"'`)))...)
		} else if v, ok := strings.CutPrefix(l, "ID_LIKE="); ok {
			ids = append(ids, strings.Fields(strings.ToLower(strings.Trim(v, `"'`)))...)
		}
	}
	is := func(id string) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	type pk struct{ gentoo, debian, fedora, arch string }
	pkgs := map[string]pk{
		"playback":   {"media-libs/gst-plugins-base", "gstreamer1.0-plugins-base", "gstreamer1-plugins-base", "gst-plugins-base"},
		"autodetect": {"media-libs/gst-plugins-good", "gstreamer1.0-plugins-good", "gstreamer1-plugins-good", "gst-plugins-good"},
		"matroska":   {"media-libs/gst-plugins-good", "gstreamer1.0-plugins-good", "gstreamer1-plugins-good", "gst-plugins-good"},
		"vpx":        {"media-plugins/gst-plugins-vpx", "gstreamer1.0-plugins-good", "gstreamer1-plugins-good", "gst-plugins-good"},
		"opus":       {"media-plugins/gst-plugins-opus", "gstreamer1.0-plugins-base", "gstreamer1-plugins-base", "gst-plugins-base"},
		"pulseaudio": {"media-plugins/gst-plugins-pulse (or media-video/pipewire with USE=gstreamer)", "gstreamer1.0-pulseaudio", "gstreamer1-plugins-good", "gst-plugin-pipewire"},
		// Fedora's own FFmpeg (ffmpeg-free) has no H.264: its gst-libav
		// needs RPM Fusion's full FFmpeg underneath.
		"libav": {"media-plugins/gst-plugins-libav", "gstreamer1.0-libav", "gstreamer1-plugin-libav with RPM Fusion's FFmpeg (sudo dnf swap ffmpeg-free ffmpeg --allowerasing)", "gst-libav"},
	}
	var list []string
	seen := map[string]bool{}
	for _, m := range missing {
		p, ok := pkgs[m]
		if !ok {
			continue
		}
		var name string
		switch {
		case is("gentoo"):
			name = p.gentoo
		case is("debian") || is("ubuntu"):
			name = p.debian
		case is("fedora") || is("rhel"):
			name = p.fedora
		case is("arch"):
			name = p.arch
		default:
			name = "GStreamer's " + strings.TrimPrefix(strings.TrimPrefix(p.arch, "gst-plugins-"), "gst-plugin-") + " plugins"
		}
		if !seen[name] {
			seen[name] = true
			list = append(list, name)
		}
	}
	return strings.Join(list, ", ")
}

// ── Thumbnails ─────────────────────────────────────────────────────────

var posterSlots = make(chan struct{}, 2) // FFmpegs making thumbnails at once, at most

func posterDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "chriscord", "posters")
}

// VideoPoster: a chat video's first frame (well, half a second in) as a
// JPEG data: URL, made by FFmpeg and kept for next time. Linux only: the
// other web views show the frame themselves. "" if it can't be made.
func (a *App) VideoPoster(path string) (string, error) {
	if goruntime.GOOS != "linux" {
		return "", nil
	}
	if !ffmpegHasHTTP() {
		return "", errors.New("this FFmpeg can't read the app's media server — rebuild it (ffmpeg/build-ffmpeg.sh linux)")
	}
	sum := sha256.Sum256([]byte("poster\x00" + path))
	cache := filepath.Join(posterDir(), hex.EncodeToString(sum[:16])+".jpg")
	if b, err := os.ReadFile(cache); err == nil && len(b) > 0 {
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b), nil
	}
	var src string
	if strings.HasPrefix(path, fileLocalPrefix) {
		base, err := a.mediaServer()
		if err != nil {
			return "", err
		}
		src = base + path
	} else {
		link, err := a.GetFileLink(path)
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(link, "http://") {
			return "", nil // (an older attachment over https: this FFmpeg has no TLS)
		}
		src = link
	}
	jpg, err := posterFrom(src)
	if err != nil || len(jpg) == 0 {
		return "", err
	}
	if os.MkdirAll(posterDir(), 0700) == nil {
		writeFileAtomic(cache, jpg, 0600)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpg), nil
}

// VideoPosterFile: the same for a video on this computer (one being
// attached), not kept.
func (a *App) VideoPosterFile(path string) (string, error) {
	if goruntime.GOOS != "linux" || findFFmpeg() == "" {
		return "", nil
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("not a file")
	}
	jpg, err := posterFrom(path)
	if err != nil || len(jpg) == 0 {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpg), nil
}

// posterFrom: one frame of src, at most 640 wide, as a JPEG. Half a second
// in (a first frame is often black); a video shorter than that, its first.
func posterFrom(src string) ([]byte, error) { return posterAt(src, 0.5) }

// posterAt: the same, at `at` seconds (a paused player, seeking).
func posterAt(src string, at float64) ([]byte, error) {
	posterSlots <- struct{}{}
	defer func() { <-posterSlots }()
	run := func(seek bool) ([]byte, error) {
		args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
		if seek && at > 0 {
			args = append(args, "-ss", strconv.FormatFloat(at, 'f', 3, 64))
		}
		args = append(args, "-i", src, "-an", "-frames:v", "1",
			"-vf", "scale='min(640,iw)':-2:flags=bilinear,format=yuvj420p", "-q:v", "5", "-f", "mjpeg", "pipe:1")
		cmd := ffmpegCmd(args...)
		var out bytes.Buffer
		var errb strings.Builder
		cmd.Stdout = &out
		cmd.Stderr = &limitedWriter{w: &errb, n: 2048}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		t := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
		err := cmd.Wait()
		t.Stop()
		if err != nil && out.Len() == 0 {
			if msg := strings.TrimSpace(errb.String()); msg != "" {
				return nil, errors.New(lastLine([]byte(msg)))
			}
			return nil, err
		}
		return out.Bytes(), nil
	}
	jpg, err := run(true)
	if len(jpg) == 0 {
		jpg, err = run(false)
	}
	return jpg, err
}

var ffmpegHTTP struct {
	once sync.Once
	ok   bool
}

// ffmpegHasHTTP: the bundled FFmpeg can read http:// (only ever the app's
// own media server on 127.0.0.1 — see build-ffmpeg.sh).
func ffmpegHasHTTP() bool {
	ffmpegHTTP.once.Do(func() {
		if findFFmpeg() == "" {
			return
		}
		out, _ := ffmpegCmd("-hide_banner", "-protocols").Output()
		for _, l := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(l) == "http" {
				ffmpegHTTP.ok = true
				return
			}
		}
	})
	return ffmpegHTTP.ok
}
