//go:build linux

package main

// Finding the games you have open on Linux.
//
// There's no portable way to list windows (X11 and Wayland differ, and
// Wayland doesn't let one app see another's), so this looks at your own
// processes in /proc instead. Only programs installed as games count, as on
// Windows — never a browser or anything else:
//
//   - Steam (native and Proton): the game Steam launched, by the app id it
//     gives the game's processes (SteamAppId), named from the library's
//     appmanifest; else anything under a library's steamapps/common.
//   - Epic and GOG through Heroic or Legendary: inside an install those
//     launchers list as installed.
//   - Minecraft: Java Edition (the official launcher, Prism, MultiMC,
//     ATLauncher, modded or not) and Bedrock through mcpelauncher.
//   - Everything games_match.go knows by folder or program name (GOG's
//     goggame-*.info, well-known games…) — for Proton and Wine games, by
//     the Windows program they're running, not by Wine.
//
// Your own games (games.go) match a process's program, or the Windows
// program a Wine or Proton process is running, by full path.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const gameDetectionSupported = true

// gameProc is one of your processes, as much as detection needs.
type gameProc struct {
	pid   uint32
	exe   string   // its program (/proc/<pid>/exe)
	paths []string // exe, and the Windows program a Wine/Proton process runs (as a Linux path)
	args  []string // its command line
	env   map[string]string
}

// readProcs lists your own processes (other users' can't be read anyway).
func readProcs(withEnv bool) []gameProc {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	self := os.Getpid()
	var out []gameProc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := "/proc/" + e.Name()
		if fi, err := os.Stat(dir); err != nil || !ownedBy(fi, uid) {
			continue
		}
		exe, err := os.Readlink(dir + "/exe")
		if err != nil || exe == "" {
			continue // a kernel thread, or gone
		}
		exe = strings.TrimSuffix(exe, " (deleted)") // updated while running: still the same program
		raw, _ := os.ReadFile(dir + "/cmdline")
		args := splitNul(raw)
		p := gameProc{pid: uint32(pid), exe: exe, args: args}
		if withEnv {
			p.env = readEnviron(dir + "/environ")
		}
		p.paths = append(p.paths, exe)
		if w := wineProgram(args, p.env); w != "" {
			p.paths = append(p.paths, w)
		}
		out = append(out, p)
	}
	return out
}

// ownedBy: the /proc entry belongs to this user.
func ownedBy(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

func splitNul(b []byte) []string {
	var out []string
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// gameEnv is all that's looked at of a program's environment: the rest
// (which can have passwords and keys in it) isn't kept.
var gameEnv = map[string]bool{"DISPLAY": true, "WAYLAND_DISPLAY": true, "WINEPREFIX": true, "STEAM_COMPAT_DATA_PATH": true,
	"SteamAppId": true, "SteamGameId": true, "STEAM_COMPAT_APP_ID": true}

func readEnviron(path string) map[string]string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	env := map[string]string{}
	for _, kv := range splitNul(raw) {
		if i := strings.IndexByte(kv, '='); i > 0 && gameEnv[kv[:i]] {
			env[kv[:i]] = kv[i+1:]
		}
	}
	return env
}

var winDrivePath = regexp.MustCompile(`^([A-Za-z]):[\\/](.*)$`)

// wineProgram: the Windows program a Wine or Proton process is running, as
// a Linux path ("" if it isn't one, or its drive can't be placed). Z: is
// the whole filesystem; C: is the prefix's drive_c.
func wineProgram(args []string, env map[string]string) string {
	for _, a := range args {
		if !strings.HasSuffix(strings.ToLower(a), ".exe") {
			continue
		}
		if strings.HasPrefix(a, "/") {
			return a // already a Linux path (Proton is often given one)
		}
		m := winDrivePath.FindStringSubmatch(a)
		if m == nil {
			continue
		}
		rest := strings.ReplaceAll(m[2], `\`, "/")
		switch strings.ToUpper(m[1]) {
		case "Z":
			return "/" + rest
		case "C":
			prefix := env["WINEPREFIX"]
			if prefix == "" && env["STEAM_COMPAT_DATA_PATH"] != "" {
				prefix = filepath.Join(env["STEAM_COMPAT_DATA_PATH"], "pfx")
			}
			if prefix != "" {
				return filepath.Join(prefix, "drive_c", rest)
			}
		}
	}
	return ""
}

// ── Which game ────────────────────────────────────────────────────────────────

// Java Minecraft, whichever launcher started it: what's on its command line.
var minecraftMarkers = []string{
	"net.minecraft.client.main.main", "net.minecraft.launchwrapper.launch", "net.fabricmc.loader",
	"org.quiltmc.loader", "cpw.mods.", "net.minecraftforge", "org.prismlauncher.entrypoint",
	"org.multimc.entrypoint", "org.polymc.entrypoint",
}

// identifyLinuxGame: the game process p is ("" if none).
func identifyLinuxGame(p gameProc, custom map[string]string) string {
	// One you've added yourself counts whatever it is, by your name for it
	// ("" for one you've hidden).
	for _, path := range p.paths {
		if g, ok := custom[strings.ToLower(path)]; ok {
			return g
		}
	}
	base := strings.ToLower(filepath.Base(p.exe))
	// Minecraft: Java Edition is "java" running the game's classes; Bedrock
	// runs through mcpelauncher.
	if base == "java" || strings.HasPrefix(base, "java") {
		cmd := strings.ToLower(strings.Join(p.args, " "))
		for _, m := range minecraftMarkers {
			if strings.Contains(cmd, m) {
				return "Minecraft"
			}
		}
		return ""
	}
	if strings.HasPrefix(base, "mcpelauncher-client") {
		return "Minecraft"
	}
	// Steam's own processes (the client, its web helper, the runtime)
	// aren't games, even with an app id around them.
	if steamClientProcess(p) {
		return ""
	}
	// Launched by Steam: the app id it gave the game.
	for _, k := range []string{"SteamAppId", "SteamGameId", "STEAM_COMPAT_APP_ID"} {
		if id := p.env[k]; id != "" && id != "0" && isDigits(id) {
			if name := steamAppName(id); name != "" && !isNotGame(name) {
				return name
			}
		}
	}
	for _, path := range p.paths {
		if gameHelperExe.MatchString(strings.ToLower(filepath.Base(path))) {
			continue
		}
		if name, ok := heroicGameName(path); ok {
			return name // "" for an install that isn't a game
		}
		if g := identifyGame(path, ""); g != "" {
			return g
		}
	}
	return ""
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// steamClientProcess: Steam itself, not a game it launched.
func steamClientProcess(p gameProc) bool {
	base := strings.ToLower(filepath.Base(p.exe))
	switch base {
	case "steam", "steamwebhelper", "steam-runtime-launcher-service", "srt-bwrap", "pressure-vessel-wrap",
		"pressure-vessel-adverb", "reaper", "steam-launch-wrapper", "fossilize_replay", "gameoverlayui":
		return true
	}
	lp := strings.ToLower(p.exe)
	return strings.Contains(lp, "/steamapps/common/steamlinuxruntime") || strings.Contains(lp, "/steamapps/common/proton")
}

// ── Steam's libraries ─────────────────────────────────────────────────────────

var steamLinux struct {
	mu    sync.Mutex
	read  time.Time
	names map[string]string // app id → name
}

var (
	vdfPath = regexp.MustCompile(`"path"\s+"([^"]*)"`)
	acfApp  = regexp.MustCompile(`appmanifest_(\d+)\.acf$`)
)

// steamRoots: where Steam keeps itself (native, the Debian/Ubuntu package's
// link, Flatpak, Snap).
func steamRoots() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".local/share/Steam"),
		filepath.Join(home, ".steam/steam"),
		filepath.Join(home, ".steam/debian-installation"),
		filepath.Join(home, ".var/app/com.valvesoftware.Steam/.local/share/Steam"),
		filepath.Join(home, "snap/steam/common/.local/share/Steam"),
	}
}

// steamAppName: an installed Steam app's name, from its library's
// appmanifest ("" if it isn't installed here).
func steamAppName(id string) string {
	steamLinux.mu.Lock()
	defer steamLinux.mu.Unlock()
	if steamLinux.names == nil || time.Since(steamLinux.read) > 2*time.Minute {
		steamLinux.read = time.Now()
		steamLinux.names = map[string]string{}
		seen := map[string]bool{}
		for _, root := range steamRoots() {
			libs := []string{filepath.Join(root, "steamapps")}
			if data, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf")); err == nil {
				for _, m := range vdfPath.FindAllSubmatch(data, -1) {
					libs = append(libs, filepath.Join(string(m[1]), "steamapps"))
				}
			}
			for _, lib := range libs {
				real, err := filepath.EvalSymlinks(lib)
				if err != nil || seen[real] {
					continue
				}
				seen[real] = true
				files, _ := filepath.Glob(filepath.Join(real, "appmanifest_*.acf"))
				for _, f := range files {
					m := acfApp.FindStringSubmatch(f)
					if m == nil {
						continue
					}
					data, err := os.ReadFile(f)
					if err != nil {
						continue
					}
					if n := acfName.FindSubmatch(data); n != nil {
						steamLinux.names[m[1]] = string(n[1])
					}
				}
			}
		}
	}
	return steamLinux.names[id]
}

// ── Heroic and Legendary (Epic, GOG) ──────────────────────────────────────────

type heroicInstall struct{ title, path string }

var heroicCache struct {
	mu    sync.Mutex
	read  time.Time
	items []heroicInstall
}

// heroicGameName: ok when path is inside a game Heroic or Legendary lists
// as installed; name is "" if it's a launcher's own folder that isn't one.
func heroicGameName(path string) (name string, ok bool) {
	heroicCache.mu.Lock()
	defer heroicCache.mu.Unlock()
	if time.Since(heroicCache.read) > 2*time.Minute {
		heroicCache.read = time.Now()
		heroicCache.items = readHeroicInstalls()
	}
	lp := strings.ToLower(path)
	for _, it := range heroicCache.items {
		loc := strings.ToLower(strings.TrimRight(it.path, "/")) + "/"
		if strings.HasPrefix(lp, loc) {
			if isNotGame(it.title) {
				return "", true
			}
			return it.title, true
		}
	}
	return "", false
}

func readHeroicInstalls() []heroicInstall {
	home, _ := os.UserHomeDir()
	cfgs := []string{
		filepath.Join(home, ".config"),
		filepath.Join(home, ".var/app/com.heroicgameslauncher.hgl/config"),
	}
	var out []heroicInstall
	// Epic (Legendary, Heroic's own copy and the standalone one):
	// installed.json, app name → {title, install_path}.
	for _, c := range cfgs {
		for _, f := range []string{
			filepath.Join(c, "heroic/legendaryConfig/legendary/installed.json"),
			filepath.Join(c, "legendary/installed.json"),
		} {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var m map[string]struct {
				Title       string `json:"title"`
				InstallPath string `json:"install_path"`
			}
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			for _, g := range m {
				if g.Title != "" && g.InstallPath != "" {
					out = append(out, heroicInstall{g.Title, g.InstallPath})
				}
			}
		}
		// GOG through Heroic: its install list has the folders; the name
		// is the install folder's goggame-*.info (games_match.go) or, failing
		// that, the folder.
		if data, err := os.ReadFile(filepath.Join(c, "heroic/gog_store/installed.json")); err == nil {
			var m struct {
				Installed []struct {
					InstallPath string `json:"install_path"`
				} `json:"installed"`
			}
			if json.Unmarshal(data, &m) == nil {
				for _, g := range m.Installed {
					if g.InstallPath == "" {
						continue
					}
					name := gogGameName(filepath.Join(g.InstallPath, "x"))
					if name == "" {
						name = filepath.Base(g.InstallPath)
					}
					out = append(out, heroicInstall{name, g.InstallPath})
				}
			}
		}
	}
	return out
}

// ── The interface games.go uses ───────────────────────────────────────────────

// detectGame: the game you're playing now ("" for none). current is the
// one being shown, kept when several are open (there's no telling which is
// in front here).
func detectGame(current string) (string, uint32) {
	custom := customGameNames()
	seen := map[string]bool{}
	var found []string
	pidOf := map[string]uint32{}
	for _, p := range readProcs(true) {
		g := identifyLinuxGame(p, custom)
		if g == "" {
			continue
		}
		if _, ok := pidOf[g]; !ok {
			pidOf[g] = p.pid
		}
		if !seen[g] {
			seen[g] = true
			found = append(found, g)
		}
	}
	sort.Strings(found)
	g := chooseGame(found, "", current)
	return g, pidOf[g]
}

// No window-in-front events to watch: games.go looks on its timer.
func startForegroundWatch(func()) bool { return false }

// processAlive: the process is still running (not gone, not a zombie).
func processAlive(pid uint32) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(int(pid)) + "/stat")
	if err != nil {
		return false
	}
	// "pid (comm) S …": the state is the first field after the last ")".
	s := string(data)
	if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) {
		return s[i+2] != 'Z' && s[i+2] != 'X'
	}
	return true
}

// watchGameExit calls kick when the game's process ends — or stops
// watching once it's no longer the game being shown.
func watchGameExit(pid uint32, kick func()) {
	for {
		time.Sleep(3 * time.Second)
		if !processAlive(pid) {
			kick()
			return
		}
		gameState.mu.Lock()
		still := gameState.pid == pid
		gameState.mu.Unlock()
		if !still {
			return
		}
	}
}

// Not offered in "Add a game": shells, desktop and system pieces, and
// Chriscord itself.
var notPrograms = regexp.MustCompile(`^(bash|zsh|fish|sh|dash|tmux|screen|sudo|su|ssh|ssh-agent|gpg-agent|systemd.*|dbus-.*|pipewire.*|wireplumber|pulseaudio|xwayland|xorg|kwin.*|plasmashell|gnome-.*|gsd-.*|mutter.*|xdg-.*|at-spi.*|ibus.*|fcitx.*|polkit.*|kded.*|kglobalaccel.*|baloo.*|tracker-.*|evolution-.*|gvfs.*|goa-.*|chriscord.*|steamwebhelper|reaper|srt-bwrap|pressure-vessel.*|wine.*server|wineserver|winedevice\.exe|services\.exe|plugplay\.exe|explorer\.exe|rpcss\.exe|svchost\.exe|tabtip\.exe|conhost\.exe)$`)

// openPrograms: your programs running now (for "Add a game"), one each, by
// path — for Wine and Proton, the Windows program, not Wine. Only ones on
// your desktop (they have a display), not background services.
func openPrograms() []RunningProgram {
	seen := map[string]bool{}
	var out []RunningProgram
	for _, p := range readProcs(true) {
		if p.env["DISPLAY"] == "" && p.env["WAYLAND_DISPLAY"] == "" {
			continue
		}
		path := p.paths[len(p.paths)-1] // the Windows program, if it's one
		lp := strings.ToLower(path)
		base := strings.ToLower(filepath.Base(path))
		if seen[lp] || notPrograms.MatchString(base) || strings.HasPrefix(lp, "/usr/libexec/") ||
			strings.HasPrefix(lp, "/usr/lib/") && !strings.Contains(lp, "/steam") {
			continue
		}
		if strings.HasPrefix(base, "wine") && len(p.paths) == 1 {
			continue // Wine's own processes
		}
		seen[lp] = true
		out = append(out, RunningProgram{Path: path, Name: programName(path), Title: programName(path)})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func programName(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func programIcon(string) string { return "" }
