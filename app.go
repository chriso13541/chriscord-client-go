package main

import (
	"bytes"
	"crypto/tls"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gordonklaus/portaudio"
	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx              context.Context
	mu               sync.Mutex
	writeMu          sync.Mutex
	connMu           sync.Mutex // one sign-in to a server at a time (connect)
	ws               *websocket.Conn
	// link: the call's server while another one's on screen (calllink.go);
	// nil when there's no call, or it's on ws.
	link             *callLink
	// What the server on screen last said about who's here and who's in
	// which call (calllink.go: shownState) — handed to the link when the
	// app moves away with the call, so coming back shows it at once.
	shown shownState
	token            string
	domain           string
	username         string
	waiting     bool   // joined the server on screen, not approved there yet
	waitRoster  string // its member list's id, then
	nameNext    string // the username for the next connect (UseNameNext)
	fingerprint      string
	account          *Account
	servers          []SavedServer
	voice            *VoiceSession
	voiceMu          sync.Mutex
	voiceMuted       atomic.Bool
	voiceDeafened    atomic.Bool
	// presence is the status this client shows ("online", "idle" or
	// "invisible") — sent on connect and whenever the frontend changes it.
	// Stored in an atomic.Value so it can be read while a.mu is held.
	presence         atomic.Value
	// pendingExport holds a built, encrypted account key between
	// PrepareAccountExport and SaveAccountExport (see those).
	pendingExport    []byte
	pendingExportAs  string
	// updates watches for a newer build (the title bar's update arrow);
	// see update.go.
	updates          updateWatcher
	// e2ee is the current call's end-to-end encryption (e2ee.go).
	e2ee             *callCrypto
	// text is end-to-end encryption for messages (textcrypt.go).
	text             *textCrypto
	// cloud is the optional chriscord.app online account (cloud.go).
	cloud            *cloudClient
	// roster is the server's signed member list (roster_app.go).
	roster           *rosterClient
	lanes            *laneClient
	// dl is the downloads manager (downloads.go).
	dlOnce           sync.Once
	dlm              *downloadManager
	// Server "something changed" notices, bundled and flood-limited
	// (notices.go): the server on screen's, the call's server's, and
	// pictures/profile cards on the server on screen.
	serverNotices    *noticeGate
	linkNotices      *noticeGate
	memberNotices    *noticeGate
}

func NewApp() *App {
	a := &App{}
	a.e2ee = newCallCrypto(a)
	a.text = newTextCrypto(a)
	a.roster = newRosterClient(a)
	a.lanes = newLaneClient(a)
	a.cloud = newCloudClient(a)
	theCloud = a.cloud
	// After a flood's pause: one refresh to catch up on what was ignored.
	a.serverNotices = newServerNoticeGate(func(domain string) { a.emitServerUpdated(domain, nil) })
	a.linkNotices = newServerNoticeGate(func(domain string) { a.emitServerUpdated(domain, []string{"icon"}) })
	a.memberNotices = newMemberNoticeGate(func(domain string) {
		pfpIndexStaleFor(domain)
		runtime.EventsEmit(a.ctx, "pfp:all", nil)
	})
	return a
}

// serverUpdatedEvent is a server's look changing ("server:updated"): which
// server, and what changed ("settings", "icon", "banner", "theme"; empty:
// anything — re-read it all).
type serverUpdatedEvent struct {
	Domain  string   `json:"domain"`
	Changed []string `json:"changed"`
}

func (a *App) emitServerUpdated(domain string, changed []string) {
	if changed == nil {
		changed = []string{}
	}
	runtime.EventsEmit(a.ctx, "server:updated", serverUpdatedEvent{Domain: domain, Changed: changed})
}

func (a *App) startup(ctx context.Context) {
	a.ctx    = ctx
	// (Saved servers are loaded when an account signs in: each has its own.)
	if err := portaudio.Initialize(); err != nil {
		runtime.LogWarningf(ctx, "portaudio init failed, voice audio won't work: %v", err)
	}
	a.startUpdateWatcher()
	go a.placeWindowAtStart()
	keepFrameless() // KDE on Wayland: no second title bar (decor_linux.go)
	a.startGameWatcher()
	a.startNetWatcher() // VPN on/off, Wi-Fi switches: reconnect in seconds (netwatch.go)
	startOpenedSweeper() // decrypted copies opened in other apps (openfile.go)
}

// onSecondInstanceLaunch runs when Chriscord is started while it's already
// open (see SingleInstanceLock in main.go): show this window instead. The
// second copy exits by itself.
func (a *App) onSecondInstanceLaunch(options.SecondInstanceData) {
	if a.ctx == nil {
		return // still starting up; the window is about to appear anyway
	}
	a.showWindow() // from the tray, or restored if minimised, and to the front
	a.updates.onSecondLaunch()
}

// normaliseHTTP is a server's base URL. An address without a scheme is
// https:// — plain http:// only when it says so (servertls.go).
func normaliseHTTP(domain string) string {
	d := strings.TrimRight(domain, "/")
	l := strings.ToLower(d)
	if !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "https://") {
		return "https://" + d
	}
	return d
}
func httpToWS(u string) string {
	u = strings.Replace(u, "https://", "wss://", 1)
	return strings.Replace(u, "http://", "ws://", 1)
}

func (a *App) doGET(path string, out interface{}) error {
	req, err := http.NewRequest("GET", normaliseHTTP(a.domain)+path, nil)
	if err != nil { return err }
	req.Header.Set("X-Session-Token", a.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string
		json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func postJSON(url string, body, out interface{}) error {
	return postJSONCtx(context.Background(), url, body, out)
}

// postJSONCtx is postJSON, given up on when ctx ends.
func postJSONCtx(ctx context.Context, url string, body, out interface{}) error {
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil { return err }
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string
		json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil { return json.NewDecoder(resp.Body).Decode(out) }
	return nil
}

// ── Exposed to frontend ───────────────────────────────────────────────────────

// slugLocked: the signed-in account's slug ("" if none), for callers that
// already hold a.mu (unlockedSlug takes it).
func (a *App) slugLocked() string {
	if a.account == nil {
		return ""
	}
	return a.account.Slug
}

func (a *App) GetServers() []SavedServer {
	if a.servers == nil { return []SavedServer{} }
	return a.servers
}

// ── Account ──────────────────────────────────────────────────────────────

// HasAccount reports whether an account is set up locally — the frontend
// uses this at startup to decide between onboarding and the unlock prompt.
func (a *App) HasAccount() bool { return HasAnyAccount() }

// ListAccounts is available for a future account switcher; not wired into
// any UI flow yet, but doesn't unlock anything to produce its answer.
func (a *App) ListAccounts() []AccountSummary {
	list := ListAccounts()
	for i := range list {
		for j := range list {
			if i == j || !strings.EqualFold(list[i].Username, list[j].Username) { continue }
			var on []string
			var servers []SavedServer // (only read: it isn't signed in to)
			if data, err := os.ReadFile(accountServersPath(list[i].Slug)); err == nil { _ = json.Unmarshal(data, &servers) }
			for _, s := range servers {
				n := s.Domain
				if s.CustomName != "" { n = s.CustomName } else if s.DisplayName != "" { n = s.DisplayName }
				on = append(on, n)
			}
			if len(on) == 0 { on = []string{"no servers yet"} }
			list[i].Hint = strings.Join(on, ", ") + " · " + list[i].Slug[:min(8, len(list[i].Slug))]
			break
		}
	}
	return list
}

func (a *App) CreateAccount(username, passphrase, pfpPath string) (*AccountView, error) {
	acct, err := CreateAccount(username, passphrase, pfpPath)
	if err != nil { return nil, err }
	a.mu.Lock(); a.account = acct; a.servers = loadServers(acct.Slug); a.mu.Unlock()
	return acct.View(), nil
}

func (a *App) ImportAccount(sourcePath, passphrase string) (*AccountView, error) {
	acct, err := ImportAccount(sourcePath, passphrase)
	if err != nil { return nil, err }
	a.mu.Lock()
	a.account = acct
	// This account's own saved servers, the bundle's merged in by the
	// import (and only this account's: see storage.go).
	a.servers = loadServers(acct.Slug)
	a.mu.Unlock()
	a.cloud.afterUnlock()
	view := acct.View()
	if _, err := os.Stat(filepath.Join(accountsDir(), acct.Slug, clientSettingsFile)); err == nil && bundleHasClientSettings(sourcePath, passphrase) {
		view.ImportedSettings = true
	}
	log.Printf("import: account %s imported (appearance settings included: %v)", acct.Slug, view.ImportedSettings)
	return view, nil
}

// UnlockAccount decrypts the active account into memory for this session.
// Called once per launch; after this, every Connect() reuses the decrypted
// key without touching disk again.
func (a *App) UnlockAccount(passphrase string) (*AccountView, error) {
	acct, err := UnlockActiveAccount(passphrase)
	if err != nil { return nil, err }
	a.mu.Lock(); a.account = acct; a.servers = loadServers(acct.Slug); a.mu.Unlock()
	a.cloud.afterUnlock()
	return acct.View(), nil
}

// RememberAvailable says whether "Keep me signed in" can be offered here
// (Windows and Linux, for now: remember.go).
func (a *App) RememberAvailable() bool { return rememberSupported }

// RememberDescription is the "Keep me signed in" tooltip: where the saved
// sign-in is kept on this system.
func (a *App) RememberDescription() string { return rememberDescription() }

// RememberAccount turns "Keep me signed in" on or off for the account
// that's signed in now.
func (a *App) RememberAccount(on bool) error {
	a.mu.Lock()
	acct := a.account
	a.mu.Unlock()
	if acct == nil {
		return fmt.Errorf("not signed in")
	}
	if !on {
		forgetRemembered(acct.Slug)
		return nil
	}
	return saveRemembered(acct)
}

// AutoLogin signs in with the saved sign-in of the account the unlock
// screen would unlock, if it was kept signed in on this computer. nil
// (and no error) means there isn't one: show the unlock screen. A saved
// sign-in that no longer works is deleted, so it's only tried once.
func (a *App) AutoLogin() *AccountView {
	a.mu.Lock()
	signedIn := a.account != nil
	a.mu.Unlock()
	slug, err := getActiveSlug()
	if signedIn || err != nil || slug == "" || !isRemembered(slug) {
		return nil
	}
	acct, err := loadRemembered(slug)
	if err != nil {
		log.Printf("account: automatic sign-in failed, asking for the passphrase: %v", err)
		if !errors.Is(err, errRememberTemporary) {
			forgetRemembered(slug) // broken for good; a temporary failure keeps it for next time
		}
		return nil
	}
	a.mu.Lock()
	a.account = acct
	a.servers = loadServers(acct.Slug)
	a.mu.Unlock()
	a.cloud.afterUnlock()
	log.Printf("account: signed in automatically as %s", acct.Slug)
	return acct.View()
}

// ActiveAccount describes the account the unlock screen will unlock,
// without unlocking it (nil if there's none).
func (a *App) ActiveAccount() *AccountSummary {
	slug, err := getActiveSlug()
	if err != nil || slug == "" {
		return nil
	}
	for _, s := range ListAccounts() {
		if s.Slug == slug {
			return &s
		}
	}
	return nil
}

// SetActiveAccount picks which saved account the unlock screen unlocks
// (switching accounts). Only while signed out: the one in use stays put.
func (a *App) SetActiveAccount(slug string) error {
	a.mu.Lock(); signedIn := a.account != nil; a.mu.Unlock()
	if signedIn {
		return fmt.Errorf("sign out first")
	}
	if slug == "" || strings.ContainsAny(slug, `/\.`) {
		return fmt.Errorf("unknown account")
	}
	if _, err := os.Stat(filepath.Join(accountsDir(), slug, "identity.json")); err != nil {
		return fmt.Errorf("that account isn't on this computer any more")
	}
	return setActiveSlug(slug)
}

// AccountAvatar returns a saved account's profile picture as a data URL
// ("" if it has none) — for the account list on the unlock screen. The
// picture is stored unencrypted, so no unlocking is needed.
func (a *App) AccountAvatar(slug string) string {
	if slug == "" || strings.ContainsAny(slug, `/\.`) {
		return ""
	}
	path, ok := pfpIfExists(filepath.Join(accountsDir(), slug))
	if !ok {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return sizedDataURL(data, pfpMaxDim)
}

// LogOut signs the current account out: leaves the server (and any call,
// camera or screen share), and forgets the unlocked key — the page then
// goes back to the unlock screen, where another account can be picked.
func (a *App) LogOut() {
	a.StopScreenShare()
	a.StopCamera()
	a.Disconnect()
	a.cloud.signOut()
	a.mu.Lock()
	if a.account != nil {
		// Logging out also stops this computer keeping you signed in;
		// otherwise the next start would sign straight back in.
		forgetRemembered(a.account.Slug)
		for i := range a.account.PrivateKey {
			a.account.PrivateKey[i] = 0
		}
	}
	a.account = nil
	a.servers = nil // the next account brings its own list
	a.pendingExport, a.pendingExportAs = nil, ""
	a.mu.Unlock()
	log.Printf("account: signed out")
}

func (a *App) ExportAccount(passphrase string) (string, error) {
	a.mu.Lock(); slug := ""; if a.account != nil { slug = a.account.Slug }; a.mu.Unlock()
	if slug == "" { return "", fmt.Errorf("no account unlocked") }
	encrypted, finalName, err := buildAccountExport(slug, passphrase)
	if err != nil {
		return "", err
	}
	destPath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: "Export account key", DefaultFilename: finalName,
		Filters: []runtime.FileFilter{{DisplayName: "Account key", Pattern: "*.zip"}},
	})
	if err != nil {
		return "", err
	}
	if destPath == "" {
		return "", nil // user canceled the dialog — not an error, just nothing to save
	}
	if err := os.WriteFile(destPath, encrypted, 0600); err != nil {
		return "", err
	}
	return destPath, nil
}

// PrepareAccountExport checks the passphrase and builds the encrypted
// account key (the slow part — key derivation), keeping it in memory, and
// returns the file name it will be saved as. SaveAccountExport then asks
// where to save it. Split in two so the save dialog is opened by a mouse
// click on its own button, not straight from pressing Enter in the
// passphrase box: on Windows, typing hides the pointer, and a dialog that
// opens while it's hidden could come up with no visible cursor.
//
// settingsJSON is the app's current appearance settings; they're written
// into the account folder right here, so the key always carries exactly
// what you see now (rather than relying on an earlier save having worked).
func (a *App) PrepareAccountExport(passphrase, settingsJSON string) (string, error) {
	a.mu.Lock(); slug := ""; if a.account != nil { slug = a.account.Slug }; a.mu.Unlock()
	if slug == "" { return "", fmt.Errorf("no account unlocked") }
	if settingsJSON != "" {
		if err := a.SaveClientSettings(settingsJSON); err != nil {
			return "", fmt.Errorf("could not include your appearance settings: %w", err)
		}
		log.Printf("export: including appearance settings (%d bytes)", len(settingsJSON))
	}
	encrypted, finalName, err := buildAccountExport(slug, passphrase)
	if err != nil {
		return "", err
	}
	a.mu.Lock(); a.pendingExport, a.pendingExportAs = encrypted, finalName; a.mu.Unlock()
	return finalName, nil
}

// SaveAccountExport shows the save dialog for the key built by
// PrepareAccountExport and writes it. Returns "" if the dialog was
// cancelled (the prepared key is kept, so Save can be tried again).
func (a *App) SaveAccountExport() (string, error) {
	a.mu.Lock(); data, name := a.pendingExport, a.pendingExportAs; a.mu.Unlock()
	if data == nil {
		return "", fmt.Errorf("nothing to save — enter your passphrase first")
	}
	destPath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: "Export account key", DefaultFilename: name,
		Filters: []runtime.FileFilter{{DisplayName: "Account key", Pattern: "*.zip"}},
	})
	if err != nil || destPath == "" {
		return "", err
	}
	if err := os.WriteFile(destPath, data, 0600); err != nil {
		return "", err
	}
	a.mu.Lock(); a.pendingExport, a.pendingExportAs = nil, ""; a.mu.Unlock()
	return destPath, nil
}

// CancelAccountExport drops a prepared, unsaved account key.
func (a *App) CancelAccountExport() {
	a.mu.Lock(); a.pendingExport, a.pendingExportAs = nil, ""; a.mu.Unlock()
}

// ── Client settings (theme etc.), stored with the account ──────────────

// clientSettingsFile holds the app's look-and-feel settings (theme,
// background, elastic scroll…) inside the account folder, so they travel
// in the exported account key and come back on import.
const clientSettingsFile = "client-settings.json"

// SaveClientSettings stores the frontend's settings JSON for this account.
func (a *App) SaveClientSettings(settingsJSON string) error {
	a.mu.Lock(); slug := ""; if a.account != nil { slug = a.account.Slug }; a.mu.Unlock()
	if slug == "" { return fmt.Errorf("no account unlocked") }
	if !json.Valid([]byte(settingsJSON)) { return fmt.Errorf("settings aren't valid JSON") }
	if len(settingsJSON) > 16<<20 { return fmt.Errorf("settings are too large") }
	path := filepath.Join(accountsDir(), slug, clientSettingsFile)
	if old, err := os.ReadFile(path); err == nil && string(old) == settingsJSON {
		return nil // unchanged: don't make it look like a newer edit to sync
	}
	if err := os.WriteFile(path, []byte(settingsJSON), 0600); err != nil { return err }
	a.cloud.changed()
	return nil
}

// GetClientSettings returns this account's stored settings JSON, or "".
func (a *App) GetClientSettings() string {
	a.mu.Lock(); slug := ""; if a.account != nil { slug = a.account.Slug }; a.mu.Unlock()
	if slug == "" { return "" }
	data, err := os.ReadFile(filepath.Join(accountsDir(), slug, clientSettingsFile))
	if err != nil { return "" }
	return string(data)
}

func (a *App) GetAccountInfo() *AccountView {
	a.mu.Lock(); defer a.mu.Unlock()
	return a.account.View()
}

func (a *App) PickAccountFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Select account_key.zip",
		Filters: []runtime.FileFilter{{DisplayName: "Account key", Pattern: "*.zip"}},
	})
}

func (a *App) PickAccountFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Select account folder"})
}

func (a *App) PickPfp() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Select profile picture",
		Filters: []runtime.FileFilter{{DisplayName: "Images", Pattern: profileImagePattern}},
	})
}

// ReadImageAsDataURL reads an arbitrary image file — typically one just
// picked via PickPfp — and returns it as a data URL, so the frontend can
// load it into an <img>/canvas for cropping. Wails doesn't give JS direct
// filesystem access to a path picked from a native file dialog, so this
// is the bridge for that.
func (a *App) ReadImageAsDataURL(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return sizedDataURL(data, pickedMaxDim), nil
}

// GetProfilePicture returns the current account's own profile picture as
// a data URL, or "" if it doesn't have one — an account without a pfp is
// a completely normal, expected state, not a failure, so this returns a
// nil error either way; a read failure is treated the same as "no pfp"
// rather than surfaced, since there's nothing actionable the caller could
// do about it besides showing the same empty state anyway.
func (a *App) GetProfilePicture() (string, error) {
	a.mu.Lock()
	path := ""
	if a.account != nil && a.account.HasAvatar {
		path = a.account.AvatarPath
	}
	a.mu.Unlock()
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("pfp is set (%s) but couldn't be read: %w", path, err)
	}
	return pfpDataURL(data), nil // full size: shown for editing and cropping
}

// maxPfpBytes caps a saved/uploaded pfp. The cropper's output is far
// smaller than this (1024px max); it mainly guards against an oversized
// file copied in raw at account creation. Matches the server's own cap.
const maxPfpBytes = 8 << 20

// pfpMime sniffs the real image type from the bytes themselves rather than
// trusting a file name — pfp.png keeps its name inside account bundles for
// compatibility with existing exports, but may hold a JPEG now.
func pfpMime(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	case len(data) > 26 && bytes.HasPrefix(data, []byte("BM")):
		return "image/bmp"
	case len(data) >= 12 && string(data[4:8]) == "ftyp" && (string(data[8:12]) == "avif" || string(data[8:12]) == "avis"):
		return "image/avif"
	}
	return ""
}

// isProfileImage reports whether data is a type allowed for profile
// pictures and banners — the common still formats plus animated GIF,
// WebP and APNG (animated files are kept byte-for-byte so they keep
// moving). Matches the server's is_profile_image.
func isProfileImage(data []byte) bool { return pfpMime(data) != "" }

// profileImagePattern is the file-dialog filter for pfps and banners.
const profileImagePattern = "*.png;*.apng;*.jpg;*.jpeg;*.gif;*.webp;*.bmp;*.avif"

func pfpDataURL(data []byte) string {
	mime := pfpMime(data)
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// SaveProfilePicture decodes an image data URL — the cropped result from the
// frontend's own canvas — and saves it as the current account's pfp.png,
// overwriting any existing one.
func (a *App) SaveProfilePicture(dataURL string) error {
	a.mu.Lock()
	slug := ""
	if a.account != nil {
		slug = a.account.Slug
	}
	a.mu.Unlock()
	if slug == "" {
		return fmt.Errorf("no account unlocked")
	}
	comma := strings.Index(dataURL, ",")
	if !strings.HasPrefix(dataURL, "data:image/") || comma < 0 || !strings.HasSuffix(dataURL[:comma], ";base64") {
		return fmt.Errorf("expected a base64 image data URL")
	}
	data, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil {
		return fmt.Errorf("invalid image data: %w", err)
	}
	if !isProfileImage(data) {
		return fmt.Errorf("profile pictures can be PNG, JPEG, GIF, WebP, BMP or AVIF")
	}
	if len(data) > maxPfpBytes {
		return fmt.Errorf("profile picture is too large (%d MB max)", maxPfpBytes>>20)
	}
	dir := filepath.Join(accountsDir(), slug)
	dest := filepath.Join(dir, "pfp.png")
	if err := os.WriteFile(dest, data, 0600); err != nil {
		return err
	}
	updatedAt := time.Now().Unix()
	_ = updatePfpTimestamp(dir, updatedAt) // best-effort — the pfp itself is already saved regardless
	a.mu.Lock()
	if a.account != nil {
		a.account.HasAvatar = true
		a.account.AvatarPath = dest
		a.account.PfpUpdatedAt = updatedAt
	}
	a.mu.Unlock()
	a.sendPfpInfo(updatedAt) // tell the server right away, rather than waiting for the next reconnect
	a.cloud.changed()
	return nil
}

// sendPfpInfo reports this account's own pfp timestamp to the server, so
// it can tell whether its cached copy (if any) is still current — sent
// once on every connect, and again immediately whenever the picture
// changes while already connected. Best-effort: silently does nothing if
// not currently connected, matching the other send helpers in this file.
func (a *App) sendPfpInfo(updatedAt int64) {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.ws == nil {
		return
	}
	msg, _ := json.Marshal(map[string]interface{}{"type": "pfp_info", "pfp_updated_at": updatedAt})
	_ = a.ws.WriteMessage(websocket.TextMessage, msg)
}

// handlePfpRequest reads this account's own current pfp and uploads it —
// called when the server reports it doesn't have a current cached copy
// (see sendPfpInfo above for the other half of this handshake).
func (a *App) handlePfpRequest() {
	a.mu.Lock()
	path := ""
	updatedAt := int64(0)
	if a.account != nil && a.account.HasAvatar {
		path = a.account.AvatarPath
		updatedAt = a.account.PfpUpdatedAt
	}
	a.mu.Unlock()
	if path == "" {
		return // nothing to upload — the server asked before we had anything, or we don't have a pfp at all
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("pfp: failed to read own pfp for upload: %v", err)
		return
	}
	if len(data) > maxPfpBytes {
		log.Printf("pfp: own pfp is %d bytes, over the %d byte limit — re-save it from settings to shrink it", len(data), maxPfpBytes)
		return
	}
	log.Printf("pfp: uploading %d bytes read from %s", len(data), path)
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.ws == nil {
		return
	}
	msg, _ := json.Marshal(map[string]interface{}{
		"type": "pfp_upload", "pfp_data": base64.StdEncoding.EncodeToString(data), "pfp_updated_at": updatedAt,
	})
	_ = a.ws.WriteMessage(websocket.TextMessage, msg)
}

// ── Profile card (bio + banner) ─────────────────────────────────────────

// maxBioChars matches the server's MAX_BIO_CHARS.
const maxBioChars = 500

// OwnProfile is what the profile settings page edits.
type OwnProfile struct {
	Nickname string `json:"nickname"` // global nickname, "" = none
	Bio    string `json:"bio"`
	Banner string `json:"banner"` // data URL, "" = no banner (colour from the pfp instead)
	Tint   string `json:"tint"`   // card colour, "#rrggbb" or "" for the default
}

// GetOwnProfile returns this account's own bio and banner.
func (a *App) GetOwnProfile() (*OwnProfile, error) {
	a.mu.Lock()
	if a.account == nil {
		a.mu.Unlock()
		return nil, fmt.Errorf("no account unlocked")
	}
	dir := filepath.Join(accountsDir(), a.account.Slug)
	p := &OwnProfile{Bio: a.account.Bio, Tint: a.account.Tint, Nickname: a.account.Nickname}
	a.mu.Unlock()
	if data, err := os.ReadFile(bannerPath(dir)); err == nil {
		p.Banner = sizedDataURL(data, bannerMaxDim)
	}
	return p, nil
}

// SaveProfile stores a new bio, banner, card tint and global nickname for
// this account and pushes them to the connected server. banner is the
// complete desired state: a data URL to set, or "" for no banner; tint is
// "#rrggbb", or "" for the default colour; nickname "" means none (your
// username shows).
func (a *App) SaveProfile(bio, banner, tint, nickname string) error {
	nickname, err := cleanNickname(nickname)
	if err != nil {
		return err
	}
	bio = strings.TrimSpace(bio)
	if n := len([]rune(bio)); n > maxBioChars {
		return fmt.Errorf("bio is %d characters — %d max", n, maxBioChars)
	}
	tint = strings.ToLower(strings.TrimSpace(tint))
	if tint != "" && !isHexColour(tint) {
		return fmt.Errorf("the card colour should look like #5865f2")
	}
	a.mu.Lock()
	slug := ""
	if a.account != nil {
		slug = a.account.Slug
	}
	a.mu.Unlock()
	if slug == "" {
		return fmt.Errorf("no account unlocked")
	}
	dir := filepath.Join(accountsDir(), slug)
	if banner == "" {
		if err := os.Remove(bannerPath(dir)); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		comma := strings.Index(banner, ",")
		if !strings.HasPrefix(banner, "data:image/") || comma < 0 || !strings.HasSuffix(banner[:comma], ";base64") {
			return fmt.Errorf("expected a base64 image data URL for the banner")
		}
		data, err := base64.StdEncoding.DecodeString(banner[comma+1:])
		if err != nil {
			return fmt.Errorf("invalid banner data: %w", err)
		}
		if !isProfileImage(data) {
			return fmt.Errorf("banners can be PNG, JPEG, GIF, WebP, BMP or AVIF")
		}
		if len(data) > maxPfpBytes {
			return fmt.Errorf("banner is too large (%d MB max)", maxPfpBytes>>20)
		}
		if err := os.WriteFile(bannerPath(dir), data, 0600); err != nil {
			return err
		}
	}
	updatedAt := time.Now().Unix()
	if err := updateProfileMeta(dir, bio, tint, nickname, updatedAt); err != nil {
		return err
	}
	a.mu.Lock()
	if a.account != nil {
		a.account.Bio = bio
		a.account.Tint = tint
		a.account.Nickname = nickname
		a.account.ProfileUpdatedAt = updatedAt
	}
	a.mu.Unlock()
	a.sendProfileInfo(updatedAt)
	a.cloud.changed()
	return nil
}

// sendProfileInfo reports this account's profile timestamp so the server
// can ask for an upload if its cached copy is stale — the profile
// equivalent of sendPfpInfo.
func (a *App) sendProfileInfo(updatedAt int64) {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.ws == nil || updatedAt == 0 {
		return
	}
	msg, _ := json.Marshal(map[string]interface{}{"type": "profile_info", "profile_updated_at": updatedAt})
	_ = a.ws.WriteMessage(websocket.TextMessage, msg)
}

// handleProfileRequest uploads this account's bio and banner.
func (a *App) handleProfileRequest() {
	a.mu.Lock()
	if a.account == nil || a.account.ProfileUpdatedAt == 0 {
		a.mu.Unlock()
		return
	}
	dir := filepath.Join(accountsDir(), a.account.Slug)
	bio, tint, nickname, updatedAt := a.account.Bio, a.account.Tint, a.account.Nickname, a.account.ProfileUpdatedAt
	a.mu.Unlock()
	banner := ""
	if data, err := os.ReadFile(bannerPath(dir)); err == nil && len(data) <= maxPfpBytes {
		banner = base64.StdEncoding.EncodeToString(data)
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.ws == nil {
		return
	}
	msg, _ := json.Marshal(map[string]interface{}{
		"type": "profile_upload", "profile_updated_at": updatedAt, "bio": bio, "tint": tint, "nickname": nickname, "banner_data": banner,
	})
	_ = a.ws.WriteMessage(websocket.TextMessage, msg)
}

// isHexColour: "#rrggbb" (lower-case), nothing else.
func isHexColour(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// UserProfile is another user's profile card as fetched from the server.
type UserProfile struct {
	Username    string `json:"username"`
	Nickname       string `json:"nickname"`        // on this server, "" = none
	GlobalNickname string `json:"global_nickname"` // from their profile, "" = none
	Bio         string `json:"bio"`
	Tint        string `json:"tint"` // card colour, "" for the default
	Banner      string `json:"banner"` // data URL, or "" for none
	MemberSince string `json:"member_since"`
	// Someone imported from Discord whom no member has claimed yet.
	Imported *ImportedProfile `json:"imported,omitempty"`
}

// ImportedProfile: who an imported (not yet claimed) name was on Discord.
type ImportedProfile struct {
	Source       string `json:"source"`
	Name         string `json:"name"`
	Handle       string `json:"handle"`
	FirstMessage string `json:"first_message"`
	Requested    bool   `json:"requested"` // you've asked to claim them
}

// RequestClaim asks the server's owner to give you an imported person's
// messages ("This is me" on their profile card).
func (a *App) RequestClaim(username string) error {
	return a.doJSON("POST", "/api/claims", map[string]string{"username": username}, nil)
}

// FetchUserProfile fetches a user's bio, banner and join date from the
// connected server.
func (a *App) FetchUserProfile(username string) (*UserProfile, error) {
	var raw struct {
		Username    string `json:"username"`
		Bio         string `json:"bio"`
		Tint        string `json:"tint"`
		Nickname       string `json:"nickname"`
		GlobalNickname string `json:"global_nickname"`
		HasBanner   bool   `json:"has_banner"`
		UpdatedAt   int64  `json:"updated_at"`
		MemberSince string `json:"member_since"`
		Imported    *ImportedProfile `json:"imported"`
	}
	if err := a.doGET("/api/profile/"+url.PathEscape(username), &raw); err != nil {
		return nil, err
	}
	p := &UserProfile{Username: raw.Username, Nickname: raw.Nickname, GlobalNickname: raw.GlobalNickname, Bio: raw.Bio, MemberSince: raw.MemberSince, Imported: raw.Imported}
	if isHexColour(strings.ToLower(raw.Tint)) {
		p.Tint = strings.ToLower(raw.Tint)
	}
	if raw.HasBanner {
		fetch := func() ([]byte, error) { return a.fetchAuthed("/api/banner/" + url.PathEscape(username)) }
		var data []byte
		var err error
		if e, known, supported := a.pfpLookup(username); supported && known && raw.UpdatedAt > 0 {
			data, err = cachedImage("banner", e.id, raw.UpdatedAt, fetch) // pfpcache.go
		} else {
			data, err = fetch()
		}
		if err == nil && len(data) > 0 {
			p.Banner = sizedDataURL(data, bannerMaxDim)
		}
	}
	return p, nil
}

// fetchAuthed GETs a server path with the session token and returns the
// raw body (nil, nil on 404).
func (a *App) fetchAuthed(path string) ([]byte, error) {
	a.mu.Lock()
	domain, token := a.domain, a.token
	a.mu.Unlock()
	if domain == "" || token == "" {
		return nil, fmt.Errorf("not connected")
	}
	req, err := http.NewRequest("GET", normaliseHTTP(domain)+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// PickBanner opens a file dialog for a profile banner image.
func (a *App) PickBanner() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Select profile banner",
		Filters: []runtime.FileFilter{{DisplayName: "Images", Pattern: profileImagePattern}},
	})
}

// PickBackgroundImage opens a file dialog for the app background image
// (Settings → Appearance).
func (a *App) PickBackgroundImage() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Select background image",
		Filters: []runtime.FileFilter{{DisplayName: "Images", Pattern: "*.png;*.jpg;*.jpeg;*.webp;*.bmp;*.avif;*.gif"}},
	})
}

// FetchUserPfp fetches another user's cached profile picture from the
// server and returns it as a data URL, or "" if they have none cached —
// nil error either way, since "no pfp" is a normal state, not a failure.
func (a *App) FetchUserPfp(username string) (string, error) {
	data, err := a.fetchUserPfpBytes(username)
	if err != nil || data == nil {
		return "", err
	}
	return sizedDataURL(data, pfpMaxDim), nil
}

// FetchUserPfpFull is FetchUserPfp at the picture's full size — for
// looking at it on its own (clicking someone's picture on their profile).
func (a *App) FetchUserPfpFull(username string) (string, error) {
	data, err := a.fetchUserPfpBytes(username)
	if err != nil || data == nil {
		return "", err
	}
	return pfpDataURL(data), nil
}

// fetchUserPfpBytes: their picture as stored, or nil if they have none —
// from the disk cache when this version is there (pfpcache.go).
func (a *App) fetchUserPfpBytes(username string) ([]byte, error) {
	e, known, supported := a.pfpLookup(username)
	if !supported {
		return a.fetchUserPfpNet(username) // an older server: no index
	}
	if !known || e.pfp == 0 {
		return nil, nil // no picture
	}
	return cachedImage("pfp", e.id, e.pfp, func() ([]byte, error) { return a.fetchUserPfpNet(username) })
}

// fetchUserPfpNet downloads their picture from the server.
func (a *App) fetchUserPfpNet(username string) ([]byte, error) {
	a.mu.Lock()
	domain, token := a.domain, a.token
	a.mu.Unlock()
	if domain == "" || token == "" {
		return nil, fmt.Errorf("not connected")
	}
	req, err := http.NewRequest("GET", normaliseHTTP(domain)+"/api/pfp/"+url.PathEscape(username), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil // this user simply has no pfp cached — not an error
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	log.Printf("pfp: fetched %d bytes for %s", len(data), username)
	return data, nil
}

func (a *App) GetServerInfo(domain string) (*ServerInfo, error) {
	ctx, cancel := netAwareContext(15 * time.Second)
	defer cancel()
	a.mu.Lock()
	token := ""
	if domain == a.domain { token = a.token } // who owns a server is only for its members
	a.mu.Unlock()
	return getServerInfoCtx(ctx, domain, token)
}

func getServerInfoCtx(ctx context.Context, domain, token string) (*ServerInfo, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", normaliseHTTP(domain)+"/api/info", nil)
	if err != nil { return nil, err }
	if token != "" { req.Header.Set("X-Session-Token", token) }
	sent := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return nil, fmt.Errorf("cannot reach server: %w", err) }
	defer resp.Body.Close()
	noteServerDate(resp.Header, sent, time.Now()) // how far this computer's clock is from the server's (clock.go)
	var info ServerInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil { return nil, err }
	return &info, nil
}

// ConnectionSecurity describes how the app talks to the connected server:
// over HTTPS (encrypted, with a certificate the system trusts — a bad one
// would have stopped the connection entirely) or plain HTTP.
type ConnectionSecurity struct {
	HTTPS      bool   `json:"https"`
	TLSVersion string `json:"tls_version,omitempty"`
	Issuer     string `json:"issuer,omitempty"`     // who issued the certificate
	Subject    string `json:"subject,omitempty"`    // the name it was issued for
	ExpiresAt  string `json:"expires_at,omitempty"` // RFC 3339
}

// GetConnectionSecurity checks the connected server's address and, for
// HTTPS, the certificate it presents.
func (a *App) GetConnectionSecurity() (*ConnectionSecurity, error) {
	a.mu.Lock(); domain := a.domain; a.mu.Unlock()
	if domain == "" { return nil, fmt.Errorf("not connected") }
	base := normaliseHTTP(domain)
	if !strings.HasPrefix(strings.ToLower(base), "https://") {
		return &ConnectionSecurity{HTTPS: false}, nil
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(base + "/api/info")
	if err != nil { return nil, fmt.Errorf("cannot reach server: %w", err) }
	defer resp.Body.Close()
	sec := &ConnectionSecurity{HTTPS: resp.TLS != nil}
	if resp.TLS == nil {
		return sec, nil
	}
	sec.TLSVersion = map[uint16]string{tls.VersionTLS10: "TLS 1.0", tls.VersionTLS11: "TLS 1.1", tls.VersionTLS12: "TLS 1.2", tls.VersionTLS13: "TLS 1.3"}[resp.TLS.Version]
	if len(resp.TLS.PeerCertificates) > 0 {
		cert := resp.TLS.PeerCertificates[0]
		sec.Issuer = cert.Issuer.CommonName
		if len(cert.Issuer.Organization) > 0 { sec.Issuer = cert.Issuer.Organization[0] }
		sec.Subject = cert.Subject.CommonName
		if sec.Subject == "" && len(cert.DNSNames) > 0 { sec.Subject = cert.DNSNames[0] }
		sec.ExpiresAt = cert.NotAfter.UTC().Format(time.RFC3339)
	}
	return sec, nil
}

// PingServer times a real round trip to the currently connected host, in
// milliseconds. Reuses the existing unauthenticated /api/info endpoint
// rather than needing a dedicated ping route.
func (a *App) PingServer() (int64, error) {
	a.mu.Lock(); domain := a.domain; a.mu.Unlock()
	if domain == "" { return 0, fmt.Errorf("not connected") }
	client := &http.Client{Timeout: 5 * time.Second}
	start := time.Now()
	resp, err := client.Get(normaliseHTTP(domain) + "/api/info")
	if err != nil { return 0, fmt.Errorf("ping failed: %w", err) }
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return time.Since(start).Milliseconds(), nil
}

// requestChallenge asks the host for a nonce to sign, proving control of
// publicKeyHex without ever sending the private key over the wire.
func requestChallenge(ctx context.Context, base, publicKeyHex string) (string, error) {
	var resp ChallengeResponse
	body := map[string]string{"public_key": publicKeyHex}
	if err := postJSONCtx(ctx, base+"/api/challenge", body, &resp); err != nil {
		return "", fmt.Errorf("challenge failed: %w", err)
	}
	return resp.Nonce, nil
}

// Connect joins domain using whichever account is currently unlocked (see
// UnlockAccount). The username comes from the account, not per-server —
// one identity, same name everywhere, same as Discord.
func (a *App) Connect(domain, serverKey string) error {
	return a.connect(domain, serverKey, "")
}

// JoinWithInvite joins a server through an invite link's code instead of
// its join key (which invite links never contain). After that you're a
// member, so later connections need neither.
func (a *App) JoinWithInvite(domain, inviteCode string) error {
	return a.connect(domain, "", inviteCode)
}

// UseNameNext: the username for the server connected to next, where yours
// is taken. It's the one that server knows this account by from then on;
// the account keeps its own. ("" goes back to the account's.)
func (a *App) UseNameNext(name string) {
	a.mu.Lock()
	a.nameNext = strings.TrimSpace(name)
	a.mu.Unlock()
}

// WaitingApproval: joined the server on screen, but not approved there yet.
func (a *App) WaitingApproval() bool { _, w := a.waitingFor(); return w }

// waitingFor: the member list this account is waiting to be put on.
func (a *App) waitingFor() (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.waitRoster, a.waiting
}

func (a *App) connect(domain, serverKey, invite string) error {
	a.mu.Lock()
	nameNext := a.nameNext
	a.nameNext = ""
	a.mu.Unlock()
	// The call's server, while it's off screen: its connection's still
	// open, so it just comes back on screen (calllink.go).
	if a.takeBackLink(domain) { return nil }

	// Make before break: the server on screen stays connected (and usable)
	// while the new one's signed in to and its connection opened. Only once
	// that's worked is the old one closed — or, with your call on it, kept
	// as the link (calllink.go). A server that's offline costs nothing but
	// the wait. One sign-in at a time.
	a.connMu.Lock()
	defer a.connMu.Unlock()
	a.mu.Lock()
	if a.account == nil { a.mu.Unlock(); return fmt.Errorf("no account unlocked") }
	priv := a.account.PrivateKey
	pubHex := hex.EncodeToString(a.account.PublicKey)
	username := a.account.Username
	if nameNext != "" { username = nameNext }
	pfpAt, profileAt := a.account.PfpUpdatedAt, a.account.ProfileUpdatedAt
	a.mu.Unlock()

	// Every step below is bounded (and dropped if the network changes under
	// it). Fresh connections only: pooled ones may be from before a VPN
	// went on or off (netwatch.go).
	ctx, cancel := netAwareContext(connectTimeout)
	defer cancel()
	dropPooledConnections()

	// This connect may pin the server's certificate the first time
	// (servertls.go), and goes over HTTPS whenever the server can.
	release := allowPinning(hostPortOf(domain))
	defer release()
	base, err := secureBase(ctx, domain)
	if err != nil { return err }
	if hp := hostPortOf(base); hp != hostPortOf(domain) {
		defer allowPinning(hp)() // https on another port than the address implied
	}
	if !strings.EqualFold(base, normaliseHTTP(domain)) {
		log.Printf("tls: %s now takes encrypted connections — using %s", domain, base)
		a.mu.Lock()
		a.servers = renameSavedServer(a.slugLocked(), a.servers, domain, base)
		a.mu.Unlock()
		domain = base
	}

	// A server knows a key by the name it first joined with. After the
	// username is changed (an online account can rename), servers joined
	// before keep the old one: the server says which, and we join as that.
	var joinResp JoinResponse
	for attempt := 0; ; attempt++ {
		// 1. Get a nonce bound to our public key.
		nonce, err := requestChallenge(ctx, base, pubHex)
		if err != nil { return explainHTTPSRequired(domain, friendlyNetError(err)) }
		if b, err := hex.DecodeString(nonce); err != nil || len(b) < 16 {
			return fmt.Errorf("server sent a malformed nonce")
		}

		// 2. Sign that this is a sign-in, to this server (the certificate
		// the challenge just came over), with this nonce — never the
		// server's bytes on their own (servertls.go).
		binding, err := joinBinding(base)
		if err != nil { return err }
		signature := ed25519.Sign(priv, joinMessage(binding, nonce, pubHex))

		// 3. Join with it.
		joinBody := map[string]interface{}{
			"username":   username,
			"public_key": pubHex,
			"nonce":      nonce,
			"signature":  hex.EncodeToString(signature),
			"sig_v":      2,
			"binding":    binding,
		}
		if serverKey != "" { joinBody["server_key"] = serverKey }
		if invite != "" { joinBody["invite"] = invite }
		err = postJSONCtx(ctx, base+"/api/join", joinBody, &joinResp)
		if err == nil { break }
		if registered := registeredAs(err.Error()); attempt == 0 && registered != "" && registered != username {
			username = registered
			continue
		}
		return err
	}

	displayName := domain
	says, joinV2 := false, false
	if info, err := getServerInfoCtx(ctx, domain, joinResp.Token); err == nil { displayName = info.Name; says = info.PQSigs; joinV2 = info.RequireJoinV2 }

	// With encrypted statuses the server isn't told yours, not even here.
	status := a.currentPresence()
	if joinResp.EncryptedPresence {
		status = "online"
	}
	wsURL := httpToWS(base) + "/ws?token=" + joinResp.Token + "&status=" + url.QueryEscape(status)
	conn, _, err := wsDialer.DialContext(ctx, wsURL, nil)
	if err != nil { return fmt.Errorf("websocket failed: %w", err) }
	watchConnection(conn)

	// ── The new server's connected: switch over ──
	// The old one goes now: kept as the link if your call's on it, else
	// closed (on purpose — not reported as a drop).
	if !a.detachCall(domain) {
		a.mu.Lock()
		old := a.ws
		a.ws = nil
		a.mu.Unlock()
		if old != nil {
			linkConns.Store(old, true)
			a.writeMu.Lock()
			_ = old.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"), time.Now().Add(time.Second))
			a.writeMu.Unlock()
			old.Close()
		}
	}
	a.mu.Lock()
	a.shown       = shownState{} // filled from the new server's first messages
	a.ws          = conn
	a.domain      = domain
	a.token       = joinResp.Token
	a.username    = joinResp.Username
	a.fingerprint = joinResp.Fingerprint
	a.waiting, a.waitRoster = joinResp.Waiting, joinResp.Roster
	encPresence.Store(joinResp.EncryptedPresence)
	customName := ""
	for _, s := range a.servers {
		if s.Domain == domain { customName = s.CustomName } // keep a name you set yourself
	}
	a.servers = upsertServer(a.servers, SavedServer{
		Domain: domain, ServerKey: serverKey, DisplayName: displayName, LastUsername: joinResp.Username, CustomName: customName,
	})
	saveServers(a.slugLocked(), a.servers)
	a.mu.Unlock()

	notePQServer(domain, says) // whether ML-DSA signatures are required here (pqsign.go)
	a.rosterWantStrict(joinV2) // and whether its member list should be quantum-safe only (roster_app.go)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "clock:off", a.ClockWarning()) // this computer's clock, compared with the server's (clock.go)
		// Before the new connection's first message: the page clears the
		// old server's members and voice channels now.
		runtime.EventsEmit(a.ctx, "server:switched", domain)
	}
	go a.wsReader(conn)
	if joinResp.Waiting {
		// Who's asking, for the approvers to see, and the key they'll be
		// given channel keys with; and an invite, if there's one to use.
		go a.text.publishOnly()
		go a.roster.begin()
		a.sendPfpInfo(pfpAt)
		a.sendProfileInfo(profileAt)
		return nil
	}
	if joinResp.EncryptedPresence {
		a.startPresence() // your status, sealed (presence.go)
	} else {
		go a.announceGame() // what you're playing, to this server too
	}
	// Message encryption: publish this account's key, share keys others need.
	go a.text.begin()
	go a.roster.begin() // the signed member list: who may be given keys
	go a.laneClient().begin() // plugin lanes (lanes_app.go)
	a.sendPfpInfo(pfpAt)
	a.sendProfileInfo(profileAt)
	pfpIndexStale() // pictures may have changed while not connected (pfpcache.go)
	return nil
}

// currentDomain is the server this app is connected to ("" if none).
func (a *App) currentDomain() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.domain
}

type serverMsg struct {
	Type          string              `json:"type"`
	BoardID       string              `json:"board_id"`
	Data          *ChatMessage        `json:"data"`
	Messages      []ChatMessage       `json:"messages"`
	Online        []string            `json:"online"`
	// Presence on "users" messages: username → "online" | "idle". Its own
	// key — "statuses" is already the voice status list below.
	Presence      map[string]string   `json:"presence"`
	Owner         string              `json:"owner"`  // on "users": the crowned member
	// On "users": what to call people — this server's nicknames, and the
	// global ones from their profiles (username → nickname, only those set).
	Nicknames       map[string]string `json:"nicknames"`
	GlobalNicknames map[string]string `json:"global_nicknames"`
	Bots            map[string]BotTag `json:"bots"`       // users: who's a bot, and who made it (bots.go)
	Activities      map[string]Activity `json:"activities"` // users: what people are playing
	PresenceBlobs   map[string]string   `json:"presence_blobs"` // users: everyone's encrypted status (presence.go)
	Blob            string              `json:"blob"`           // presence: someone's encrypted status
	Conn            uint64              `json:"conn"`           // presence: which of their devices sent it
	PresenceDevices map[string]map[string]string `json:"presence_devices"` // users: each device's status blob, per person
	DeniedMsg     string              `json:"message"` // on "action_denied": what you weren't allowed to do
	Banned        bool                `json:"banned"` // on "kicked"
	Reason        string              `json:"reason"` // on "kicked"
	Left          bool                `json:"left"`   // on "kicked": you left yourself (LeaveServer)
	Denied        bool                `json:"denied"`  // on "kicked": turned away while waiting to be approved
	Waiting       bool                `json:"waiting"` // on "approval"
	Typing        bool                `json:"typing"`
	All           []string            `json:"all"`
	ID            string              `json:"id"`
	Content       string              `json:"content"`
	Channels      map[string][]string `json:"channels"`
	Reconnecting  map[string][]string `json:"reconnecting"` // voice_state: dropped mid-call, expected back
	MuteStates    map[string]MuteState `json:"mute_states"` // voice_state: everyone's current mute/deafen
	VideoOn       []string            `json:"video_on"`    // voice_state: who has their camera on
	ScreenOn      []string            `json:"screen_on"`   // voice_state: who's sharing their screen
	ScreenWindow  map[string]string   `json:"screen_window"` // voice_state: sharers whose window is "background" or "minimized"
	ServerMuted    []string           `json:"server_muted"`    // voice_state: not heard (no Speak, or server-muted)
	ServerDeafened []string           `json:"server_deafened"` // voice_state: server-deafened
	SDP           string              `json:"sdp"`
	Candidate     string              `json:"candidate"`
	SDPMid        string              `json:"sdp_mid"`
	SDPMLineIndex *uint16             `json:"sdp_mline_index"`
	Username      string              `json:"username"`
	Speaking      bool                `json:"speaking"`
	Muted         bool                `json:"muted"`
	Deafened      bool                `json:"deafened"`
	Statuses      []VoiceStatusEntry  `json:"statuses"`
	PfpUpdatedAt  int64               `json:"updated_at"`
	Changed       []string            `json:"changed"` // server_updated: what changed (older servers: absent)
	Pinned        bool                `json:"pinned"`
	Emoji         string              `json:"emoji"`
	On            bool                `json:"on"`
	By            string              `json:"by"`
	Height        int                 `json:"height"` // voice_screen_low: the smaller version wanted (0: none)
	Viewers       []string            `json:"viewers"` // voice_screen_viewers: who's watching your screen
	FPS           int                 `json:"fps"`
	Keys          map[string]string   `json:"keys"` // voice_state: each person in a call's public key (username → key); users: every member's (handle.go)
}

// VoiceStatusEntry is one participant's mute/deafen status, as sent in a
// voice_status_snapshot when joining a voice channel already in progress.
type VoiceStatusEntry struct {
	Username string `json:"username"`
	Muted    bool   `json:"muted"`
	Deafened bool   `json:"deafened"`
}

type historyEvent struct {
	BoardID  string        `json:"board_id"`
	Messages []ChatMessage `json:"messages"`
}
type usersEvent  struct { Online []string `json:"online"`; Statuses map[string]string `json:"statuses"`; All []string `json:"all"`; Owner string `json:"owner"`; Nicknames map[string]string `json:"nicknames"`; GlobalNicknames map[string]string `json:"global_nicknames"`; Activities map[string]Activity `json:"activities"`; Custom map[string]CustomStatusView `json:"custom"`; Sharing map[string]string `json:"sharing"`; Bots map[string]BotTag `json:"bots"`; Mobile []string `json:"mobile,omitempty"`; Handles map[string]Handle `json:"handles"` }
// Activity is what someone's playing (users messages): the game and since when.
type Activity struct { Name string `json:"name"`; Since string `json:"since"` }
type kickedEvent struct { Banned bool `json:"banned"`; Reason string `json:"reason"`; Left bool `json:"left"`; Denied bool `json:"denied"` }
type typingEvent struct { Username string `json:"username"`; Typing bool `json:"typing"` }
// Keys: each person in a call's public key; Me: which name in it is this
// account, found by key (a name is only unique on one server, and a server
// keeps the name a key first joined with, even after a rename).
type voiceStateEvent struct { Keys map[string]string `json:"keys,omitempty"`; Me string `json:"me,omitempty"`; Channels map[string][]string `json:"channels"`; Reconnecting map[string][]string `json:"reconnecting"`; MuteStates map[string]MuteState `json:"mute_states"`; VideoOn []string `json:"video_on"`; ScreenOn []string `json:"screen_on"`; ScreenWindow map[string]string `json:"screen_window"`; ServerMuted []string `json:"server_muted"`; ServerDeafened []string `json:"server_deafened"` }

// MuteState is one person's mute/deafen in a voice_state update.
type MuteState struct {
	Muted    bool `json:"muted"`
	Deafened bool `json:"deafened"`
}
type editEvent   struct { ID string `json:"id"`; BoardID string `json:"board_id"`; Content string `json:"content"`; E2EE string `json:"e2ee,omitempty"` }
type deleteEvent struct { ID string `json:"id"`; BoardID string `json:"board_id"` }
type pinEvent    struct { ID string `json:"id"`; BoardID string `json:"board_id"`; Pinned bool `json:"pinned"`; By string `json:"by"` }
type reactionEvent struct {
	ID       string `json:"id"`
	BoardID  string `json:"board_id"`
	Emoji    string `json:"emoji"`
	Username string `json:"username"`
	On       bool   `json:"on"`
}
type voiceSpeakingEvent struct {
	BoardID  string `json:"board_id"`
	Username string `json:"username"`
	Speaking bool   `json:"speaking"`
}
type voiceMuteStateEvent struct {
	BoardID  string `json:"board_id"`
	Username string `json:"username"`
	Muted    bool   `json:"muted"`
	Deafened bool   `json:"deafened"`
}
type voiceStatusSnapshotEvent struct {
	BoardID  string             `json:"board_id"`
	Statuses []VoiceStatusEntry `json:"statuses"`
}
type pfpUpdatedEvent struct {
	Username string `json:"username"`
}

// ── Noticing a dead connection from this side ─────────────────────────
//
// When the network goes away (Wi-Fi drops, cable pulled, laptop sleeps),
// nothing tells the app: TCP just goes quiet, and a read can sit waiting
// for many minutes. So the app pings the server every wsPingEvery, and
// any frame from the server — a message, its pong, or its own ping —
// pushes a deadline wsDeadAfter into the future. If the deadline passes,
// the read fails, wsReader ends, and the frontend gets ws:disconnected
// (stopping a call's audio and starting to reconnect) within seconds.
const (
	wsPingEvery = 5 * time.Second
	wsDeadAfter = 15 * time.Second
)

func watchConnection(conn *websocket.Conn) {
	alive := func() { _ = conn.SetReadDeadline(time.Now().Add(wsDeadAfter)) }
	alive()
	conn.SetPongHandler(func(string) error { alive(); return nil })
	conn.SetPingHandler(func(data string) error {
		alive()
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
}

func keepAlive(conn *websocket.Conn, done <-chan struct{}) {
	t := time.NewTicker(wsPingEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			// WriteControl is safe alongside other writes (gorilla).
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
				conn.Close() // can't even send: the read will fail and report the disconnect
				return
			}
		}
	}
}

// hangUpAndClose ends this client's side of a connection on purpose: hangs
// up any call (telling the server, so it removes us straight away instead
// of showing us as "reconnecting"), then sends a proper WebSocket close
// frame — which the server also treats as "left on purpose" — and closes.
func (a *App) hangUpAndClose(conn *websocket.Conn) {
	if conn == nil {
		return
	}
	a.voiceMu.Lock()
	inCall := a.voice != nil
	a.voiceMu.Unlock()
	away := a.hasLink() // the call's on another server (calllink.go): it carries on
	if away {
		inCall = false
	}
	if inCall {
		a.stopVoiceSession()
	}
	if !away {
		a.e2ee.end()
	}
	a.writeMu.Lock()
	if inCall {
		msg, _ := json.Marshal(map[string]string{"type": "leave_voice"})
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, msg)
	}
	err := conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"), time.Now().Add(time.Second))
	a.writeMu.Unlock()
	if err == nil {
		// Give the server a moment to read the close frame before the socket
		// goes away — closing at once can make it see a plain drop instead.
		time.Sleep(250 * time.Millisecond)
	}
	conn.Close()
}

// shutdown runs when the app window closes: leave any call and close the
// connection cleanly, so nobody sees a stale "still in the call" after
// you've quit.
//
// If that hasn't finished within shutdownGrace — something stuck, like a
// lock that's never released — the app exits anyway. Otherwise the process
// would stay running with no window: the next launch would hand over to it
// (one copy at a time) and seem to close at once, and "Restart to update"
// would wait for it forever.
func (a *App) shutdown(ctx context.Context) {
	sweepOpened(0) // decrypted copies opened in other apps (openfile.go)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.mu.Lock()
		conn := a.ws
		a.ws = nil
		a.mu.Unlock()
		a.hangUpAndClose(conn)
		if a.hasLink() { // a call on another server
			a.stopVoiceSession()
			a.e2ee.end()
			a.closeLink(true)
		}
	}()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
		log.Printf("shutdown: didn't finish cleanly within %v — exiting anyway", shutdownGrace)
		os.Exit(0)
	}
}

// How long closing cleanly may take before the app exits regardless (it
// normally takes well under a second).
const shutdownGrace = 3 * time.Second

func (a *App) wsReader(conn *websocket.Conn) {
	done := make(chan struct{})
	go keepAlive(conn, done)
	defer func() {
		close(done)
		a.mu.Lock()
		if a.ws == conn { a.ws = nil }
		var lost *callLink // the call's server's connection, gone by itself
		if a.link != nil && a.link.ws == conn { lost = a.link }
		a.mu.Unlock()
		if _, wasLink := linkConns.LoadAndDelete(conn); wasLink {
			// The call's server's connection (calllink.go), not the server
			// on screen: get it back if it dropped by itself.
			if lost != nil { go a.linkDropped(lost) }
			return
		}
		runtime.EventsEmit(a.ctx, "ws:disconnected")
	}()
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil { return }
		_ = conn.SetReadDeadline(time.Now().Add(wsDeadAfter)) // heard from the server: still alive
		if l := a.linkFor(conn); l != nil {
			a.linkMessage(l, raw) // the call's server, off screen (calllink.go)
			continue
		}
		a.mu.Lock()
		current := a.ws == conn
		a.mu.Unlock()
		if !current { continue } // a server just switched away from: what it says now is nothing to the page
		a.noteShown(raw) // (calllink.go)
		a.handleMessage(raw)
	}
}

// handleMessage handles one message from the server on screen.
func (a *App) handleMessage(raw []byte) {
	// With the call on another server (calllink.go), this server's voice
	// messages only show who's in its channels: its call signalling is
	// about calls this app isn't in, and must never reach this one.
	away := a.hasLink()
	{
		if a.pluginEvent(raw) { // plugins.go
			return
		}
		var msg serverMsg
		if err := json.Unmarshal(raw, &msg); err != nil {
			// A voice_e2ee message's "data" is call-encryption key exchange,
			// not a chat message, and a hello's "reply": true/false doesn't
			// fit ChatMessage's "reply" (a preview) — so it lands here.
			var head struct{ Type string `json:"type"` }
			if json.Unmarshal(raw, &head) == nil && head.Type == "voice_e2ee" && !away {
				a.handleVoiceE2EE(raw)
			}
			return
		}
		switch msg.Type {
		case "message":
			if msg.Data != nil {
				a.text.open(msg.Data) // decrypt (textcrypt.go)
				runtime.EventsEmit(a.ctx, "chat:message", *msg.Data)
			}
		case "history":
			a.text.openAll(msg.Messages)
			runtime.EventsEmit(a.ctx, "chat:history", historyEvent{BoardID: msg.BoardID, Messages: msg.Messages})
		case "e2ee_changed":
			a.text.changed() // keys moved: share any this app can, retry locked messages
			go a.lanes.keysChanged() // a plugin may just have published its key (lanes_app.go)
		case "history_changed":
			// Messages changed under the page (history imported, or an
			// imported person claimed): the open channel loads again.
			a.text.historyChanged(msg.BoardID)
			runtime.EventsEmit(a.ctx, "chat:history_changed", msg.BoardID)
		case "presence":
			a.presenceBlob(msg.Username, strconv.FormatUint(msg.Conn, 10), msg.Blob)
		case "presence_gone":
			a.presenceGone(msg.Username, strconv.FormatUint(msg.Conn, 10))
		case "users":
			if encPresence.Load() {
				a.presenceUsers(msg)
				break
			}
			runtime.EventsEmit(a.ctx, "chat:users", usersEvent{Online: msg.Online, Statuses: msg.Presence, All: msg.All, Owner: msg.Owner, Nicknames: msg.Nicknames, GlobalNicknames: msg.GlobalNicknames, Activities: msg.Activities, Bots: msg.Bots, Handles: a.handles(msg.Keys)})
		case "voice_removed":
			if away { break }
			// No longer allowed in the voice channel we were in (a role or
			// channel change): the server has taken us out; hang up here.
			a.stopVoiceSession()
			a.e2ee.end()
			// Mute and deafen stay as you set them: the server ending your
			// call never turns your mic on for the next one (and the
			// buttons, which aren't told, would have said muted).
			runtime.EventsEmit(a.ctx, "voice:removed", msg.DeniedMsg)
		case "voice_move":
			if away { break }
			// A moderator moved us to another voice channel: the server has
			// already taken us out of this one; the page joins the other.
			a.stopVoiceSession()
			a.e2ee.end()
			runtime.EventsEmit(a.ctx, "voice:move", map[string]string{"board_id": msg.BoardID, "by": msg.By})
		case "voice_moved":
			if away { break }
			// This account joined the call from another device: this one
			// hangs up (the server has already moved the call there).
			a.voiceMu.Lock()
			inCall := a.voice != nil
			a.voiceMu.Unlock()
			if inCall {
				a.stopVoiceSession()
			}
			a.e2ee.end()
			// (Mute and deafen stay as you set them — see voice_removed.)
			runtime.EventsEmit(a.ctx, "voice:moved", msg.BoardID)
		case "roster_changed":
			a.roster.changed() // roster_app.go (this server's: the link has its own)
		case "bots_updated":
			// A bot was added, changed or removed (bots.go): Server → Bots reloads.
			runtime.EventsEmit(a.ctx, "server:bots")
		case "roles_updated":
			a.text.changed() // who can see which channel may have changed
			runtime.EventsEmit(a.ctx, "server:roles")
		case "emojis_updated":
			a.emitEmojisUpdated()
		case "stickers_updated":
			a.emitStickersUpdated()
		case "action_denied":
			runtime.EventsEmit(a.ctx, "server:denied", msg.DeniedMsg)
		case "server_updated":
			domain := a.currentDomain()
			a.serverNotices.note(domain, "server", msg.Changed, func(changed []string) { a.emitServerUpdated(domain, changed) })
		case "approval":
			// Approved, or taken off the list. The server closes this
			// connection: the page's next one starts as what you are now.
			if !away { runtime.EventsEmit(a.ctx, "server:approval", msg.Waiting) }
		case "kicked":
			runtime.EventsEmit(a.ctx, "server:kicked", kickedEvent{Banned: msg.Banned, Reason: msg.Reason, Left: msg.Left, Denied: msg.Denied})
		case "typing":
			runtime.EventsEmit(a.ctx, "chat:typing", typingEvent{Username: msg.Username, Typing: msg.Typing})
		case "message_edit":
			content, state := a.text.openEdit(msg.ID, msg.BoardID, msg.Content)
			runtime.EventsEmit(a.ctx, "chat:edit", editEvent{ID: msg.ID, BoardID: msg.BoardID, Content: content, E2EE: state})
		case "message_delete":
			runtime.EventsEmit(a.ctx, "chat:delete", deleteEvent{ID: msg.ID, BoardID: msg.BoardID})
		case "message_reaction":
			runtime.EventsEmit(a.ctx, "chat:reaction", reactionEvent{ID: msg.ID, BoardID: msg.BoardID, Emoji: msg.Emoji, Username: msg.Username, On: msg.On})
		case "message_pin":
			runtime.EventsEmit(a.ctx, "chat:pin", pinEvent{ID: msg.ID, BoardID: msg.BoardID, Pinned: msg.Pinned, By: msg.By})
		case "rooms_updated":
			a.text.changed()
			runtime.EventsEmit(a.ctx, "rooms:updated")
		case "voice_state":
			if !away { a.e2ee.updateRoster(msg.Channels) }
			runtime.EventsEmit(a.ctx, "voice:state", voiceStateEvent{Keys: msg.Keys, Me: a.meIn(msg.Keys), Channels: msg.Channels, Reconnecting: msg.Reconnecting, MuteStates: msg.MuteStates, VideoOn: msg.VideoOn, ScreenOn: msg.ScreenOn, ScreenWindow: msg.ScreenWindow, ServerMuted: msg.ServerMuted, ServerDeafened: msg.ServerDeafened})
		case "voice_e2ee":
			if !away { a.handleVoiceE2EE(raw) }
		case "voice_answer":
			if !away { a.handleVoiceAnswer(msg.SDP) }
		case "voice_ice":
			if !away { a.handleVoiceICE(msg.Candidate, msg.SDPMid, msg.SDPMLineIndex) }
		case "voice_renegotiate":
			if !away { a.handleVoiceRenegotiate(msg.SDP) }
		case "voice_screen_low":
			if !away { a.setScreenLowWanted(msg.Height, msg.FPS) }
		case "voice_speaking":
			runtime.EventsEmit(a.ctx, "voice:peer_speaking", voiceSpeakingEvent{BoardID: msg.BoardID, Username: msg.Username, Speaking: msg.Speaking})
		case "voice_mute_state":
			runtime.EventsEmit(a.ctx, "voice:peer_mute_state", voiceMuteStateEvent{BoardID: msg.BoardID, Username: msg.Username, Muted: msg.Muted, Deafened: msg.Deafened})
		case "voice_screen_viewers":
			viewers := msg.Viewers
			if viewers == nil {
				viewers = []string{}
			}
			runtime.EventsEmit(a.ctx, "screen:viewers", map[string]interface{}{"board_id": msg.BoardID, "viewers": viewers})
		case "voice_status_snapshot":
			runtime.EventsEmit(a.ctx, "voice:status_snapshot", voiceStatusSnapshotEvent{BoardID: msg.BoardID, Statuses: msg.Statuses})
		case "pfp_request":
			a.handlePfpRequest()
		case "pfp_updated":
			domain, user, at := a.currentDomain(), msg.Username, msg.PfpUpdatedAt
			a.memberNotices.note(domain, "pfp:"+user, nil, func([]string) {
				pfpIndexSaw(domain, user, at, false) // before the page asks again
				runtime.EventsEmit(a.ctx, "pfp:updated", pfpUpdatedEvent{Username: user})
			})
		case "profile_request":
			a.handleProfileRequest()
		case "profile_updated":
			domain, user, at := a.currentDomain(), msg.Username, msg.PfpUpdatedAt
			a.memberNotices.note(domain, "profile:"+user, nil, func([]string) {
				pfpIndexSaw(domain, user, at, true)
				runtime.EventsEmit(a.ctx, "profile:updated", pfpUpdatedEvent{Username: user})
			})
		}
	}
}

func (a *App) GetRooms() ([]Room, error) {
	var rooms []Room
	return rooms, a.doGET("/api/rooms", &rooms)
}

func (a *App) GetBoards(roomID string) ([]Board, error) {
	var boards []Board
	return boards, a.doGET("/api/rooms/"+roomID+"/boards", &boards)
}

// SearchServer searches every board's message content on this host, not
// just one channel — "rooms" render as categories inside one connected
// server, not separate joinable spaces, so search spans all of them by
// default.
func (a *App) SearchServer(query string) ([]SearchResult, error) {
	var results []SearchResult
	path := "/api/search?q=" + url.QueryEscape(query)
	err := a.doGET(path, &results)
	a.openResults(results)
	return results, err
}

// openResults decrypts search results (the server can only match words in
// unencrypted messages, but filters like from:/in:/has: find encrypted ones).
func (a *App) openResults(rs []SearchResult) {
	for i := range rs {
		a.text.open(&rs[i].ChatMessage)
	}
}

// SearchServerFiltered is SearchServer plus the search box's filters:
// from (username), has (comma-separated: link,image,video,audio,file),
// inBoard (a channel id), and after/before (RFC 3339 instants — after
// inclusive, before exclusive). Empty strings mean "not filtered".
func (a *App) SearchServerFiltered(query, from, has, inBoard, after, before string) ([]SearchResult, error) {
	v := url.Values{}
	v.Set("q", query)
	for k, val := range map[string]string{"from": from, "has": has, "in": inBoard, "after": after, "before": before} {
		if val != "" {
			v.Set(k, val)
		}
	}
	var results []SearchResult
	err := a.doGET("/api/search?"+v.Encode(), &results)
	a.openResults(results)
	return results, err
}

// GetMessagesBefore fetches one page of messages older than beforeID, for
// "load older" when scrolling to the top of a board's history. Page size is
// fixed server-side (messages::HISTORY_PAGE) — see the matching constant in
// frontend/index.html.
func (a *App) GetMessagesBefore(boardID, beforeID string) ([]ChatMessage, error) {
	var msgs []ChatMessage
	path := "/api/boards/" + boardID + "/messages?before=" + url.QueryEscape(beforeID)
	err := a.doGET(path, &msgs)
	a.text.openAll(msgs)
	return msgs, err
}

// GetMessagesAround fetches a window of messages centered on a specific
// one, for jumping straight to a message (e.g. from a search result)
// without paging backward through history to reach it.
func (a *App) GetMessagesAround(boardID, messageID string) ([]ChatMessage, error) {
	var msgs []ChatMessage
	path := "/api/boards/" + boardID + "/messages/around/" + url.PathEscape(messageID)
	err := a.doGET(path, &msgs)
	a.text.openAll(msgs)
	return msgs, err
}

func (a *App) SubscribeBoard(boardID string) error {
	a.text.setCurrent(boardID)
	a.writeMu.Lock(); defer a.writeMu.Unlock()
	a.mu.Lock(); conn := a.ws; a.mu.Unlock()
	if conn == nil { return fmt.Errorf("not connected") }
	msg, _ := json.Marshal(map[string]string{"type": "subscribe", "board_id": boardID})
	return conn.WriteMessage(websocket.TextMessage, msg)
}

// JoinVoiceChannel and LeaveVoiceChannel now live in voice.go, alongside
// the actual WebRTC session they establish — this used to be a
// presence-only stub here.

// SendMessage posts a message; replyTo is the id of the message it replies
// to, or "".
func (a *App) SendMessage(boardID, content string, attachments []Attachment, replyTo string) error {
	// Encrypted end to end before it leaves (textcrypt.go), attachments'
	// details and keys included (filecrypt.go).
	content, attachments, err := a.text.sealMessage(boardID, content, attachments)
	if err != nil { return err }
	a.writeMu.Lock(); defer a.writeMu.Unlock()
	a.mu.Lock(); conn := a.ws; a.mu.Unlock()
	if conn == nil { return fmt.Errorf("not connected") }
	if attachments == nil { attachments = []Attachment{} }
	msg := map[string]interface{}{
		"type":        "message",
		"board_id":    boardID,
		"content":     content,
		"attachments": attachments,
	}
	if replyTo != "" {
		msg["reply_to"] = replyTo
	}
	payload, _ := json.Marshal(msg)
	return conn.WriteMessage(websocket.TextMessage, payload)
}

func (a *App) DeleteMessage(msgID string) error {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	req, err := http.NewRequest("DELETE", normaliseHTTP(domain)+"/api/messages/"+msgID, nil)
	if err != nil { return err }
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// GetPinnedMessages returns a board's pinned messages, most recently
// pinned first.
func (a *App) GetPinnedMessages(boardID string) ([]ChatMessage, error) {
	var out []ChatMessage
	err := a.doGET("/api/boards/"+boardID+"/pins", &out)
	a.text.openAll(out)
	return out, err
}

// SetMessagePinned pins (PUT) or unpins (DELETE) a message. The server
// broadcasts the change as message_pin, which is what updates every
// client's view — including this one.
// FetchServerIcon returns a server's icon (shown on the server list) as a
// data URL, or "" if it doesn't have one. Public — it works for any saved
// server, connected or not, so the list can show icons before joining.
func (a *App) FetchServerIcon(domain string) (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(normaliseHTTP(domain) + "/api/server/icon")
	if err != nil {
		return "", fmt.Errorf("cannot reach server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil || len(data) == 0 {
		return "", err
	}
	return sizedDataURL(data, pfpMaxDim), nil
}

// FetchServerThemeBackground returns the connected server's theme
// background image as a data URL, or "" if it doesn't have one.
func (a *App) FetchServerThemeBackground() (string, error) {
	data, err := a.fetchAuthed("/api/server/theme/background")
	if err != nil || len(data) == 0 {
		return "", err
	}
	return sizedDataURL(data, backgroundMaxDim), nil
}

// FetchServerBanner returns the connected server's banner as a data URL,
// or "" if it doesn't have one.
func (a *App) FetchServerBanner() (string, error) {
	data, err := a.fetchAuthed("/api/server/banner")
	if err != nil {
		log.Printf("server banner: fetch failed: %v", err)
		return "", err
	}
	if len(data) == 0 {
		log.Printf("server banner: none on the server (404)")
		return "", nil
	}
	log.Printf("server banner: fetched %d bytes", len(data))
	return sizedDataURL(data, bannerMaxDim), nil
}

// ── Presence ────────────────────────────────────────────────────────────

func (a *App) currentPresence() string {
	if s, ok := a.presence.Load().(string); ok && s != "" {
		return s
	}
	return "online"
}

// SetPresence sets the status others see: "online", "idle" (away) or
// "invisible" (shown as offline). The frontend works out which — your
// manual choice, or automatic away after 10 minutes idle — and calls this
// whenever it changes. It's also what the next (re)connect announces.
func (a *App) SetPresence(status string) error {
	switch status {
	case "online", "idle", "invisible":
	default:
		return fmt.Errorf("unknown status %q", status)
	}
	a.presence.Store(status)
	if encPresence.Load() {
		a.presenceChanged() // inside the next status blob
		return nil
	}
	a.sendWS(map[string]interface{}{"type": "set_status", "status": status})
	return nil
}

// SendTyping tells the server you started (true) or stopped (false)
// typing. The server doesn't pass it on while you're invisible.
func (a *App) SendTyping(typing bool) {
	// The server can't tell you're invisible any more, so it's up to here
	// not to give it away.
	if typing && encPresence.Load() && a.currentPresence() == "invisible" {
		return
	}
	a.sendWS(map[string]interface{}{"type": "typing", "typing": typing})
}

// sendWS writes one JSON message to the server if connected.
func (a *App) sendWS(v interface{}) {
	msg, err := json.Marshal(v)
	if err != nil {
		return
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if a.ws == nil {
		return
	}
	_ = a.ws.WriteMessage(websocket.TextMessage, msg)
}

// ReactToMessage adds (on=true) or removes (on=false) your emoji reaction.
// The server broadcasts the change as message_reaction, which is what
// updates every client's view — including this one.
// InviteInfo is a freshly made invite: its code and when it stops working.
type InviteInfo struct {
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
	Minutes   int    `json:"minutes"`
}

// CreateInvite makes a short-lived invite link code for this server.
func (a *App) CreateInvite() (*InviteInfo, error) { return a.CreateInviteFor(0) }

// CreateInviteFor makes an invite link code that works for minutes (0: the
// server's usual few; up to a week — for signed invites, roster_app.go).
func (a *App) CreateInviteFor(minutes int) (*InviteInfo, error) {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	var body io.Reader
	if minutes > 0 {
		body = strings.NewReader(fmt.Sprintf(`{"minutes":%d}`, minutes))
	}
	req, err := http.NewRequest("POST", normaliseHTTP(domain)+"/api/invites", body)
	if err != nil { return nil, err }
	if body != nil { req.Header.Set("Content-Type", "application/json") }
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return nil, fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return nil, fmt.Errorf("%s", msg) }
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var inv InviteInfo
	if err := json.NewDecoder(resp.Body).Decode(&inv); err != nil { return nil, err }
	return &inv, nil
}

// FetchRoles returns the server's roles, who has which, and this account's
// permissions, as the JSON from GET /api/roles.
func (a *App) FetchRoles() (string, error) {
	data, err := a.fetchAuthed("/api/roles")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// KickMember kicks (or bans) a member, if your roles allow it.
func (a *App) KickMember(username string, ban bool, reason string) error {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	data, _ := json.Marshal(map[string]interface{}{"ban": ban, "reason": reason})
	req, err := http.NewRequest("POST", normaliseHTTP(domain)+"/api/members/"+url.PathEscape(username)+"/kick", bytes.NewReader(data))
	if err != nil { return err }
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// LeaveServer leaves the server on screen for good: the server ends your
// sessions and takes away your membership (and with it the channel keys),
// and it comes off your server list. To come back you join again, with
// its join key or an invite.
func (a *App) LeaveServer() error {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	if domain == "" || token == "" { return fmt.Errorf("not connected") }
	req, err := http.NewRequest("POST", normaliseHTTP(domain)+"/api/leave", bytes.NewReader([]byte("{}")))
	if err != nil { return err }
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("this server needs updating before you can leave it — you can still remove it from your list")
	}
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	slug := a.unlockedSlug()
	a.mu.Lock()
	a.servers = removeServer(a.servers, domain)
	list := append([]SavedServer{}, a.servers...)
	a.mu.Unlock()
	saveServers(slug, list)
	return nil
}

// DepartedMember is someone who's left the server on screen (GetDeparted).
type DepartedMember struct {
	Username    string `json:"username"`
	Fingerprint string `json:"fingerprint"`
	How         string `json:"how"` // "left" or "removed" (kicked or banned)
	LeftAt      string `json:"left_at"`
}

// GetDeparted: who's left the server on screen, newest first — nil if the
// server doesn't keep that list (it needs updating).
func (a *App) GetDeparted() ([]DepartedMember, error) {
	data, err := a.fetchAuthed("/api/departed")
	if err != nil || data == nil { return nil, err }
	out := []DepartedMember{}
	if err := json.Unmarshal(data, &out); err != nil { return nil, err }
	return out, nil
}

func (a *App) ReactToMessage(msgID, emoji string, on bool) error {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	data, _ := json.Marshal(map[string]interface{}{"emoji": emoji, "on": on})
	req, err := http.NewRequest("POST", normaliseHTTP(domain)+"/api/messages/"+msgID+"/reactions", bytes.NewReader(data))
	if err != nil { return err }
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (a *App) SetMessagePinned(msgID string, pinned bool) error {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	method := "PUT"
	if !pinned {
		method = "DELETE"
	}
	req, err := http.NewRequest(method, normaliseHTTP(domain)+"/api/messages/"+msgID+"/pin", nil)
	if err != nil { return err }
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (a *App) EditMessage(msgID, content string) error {
	// Encrypted like a new message, with the channel's newest key (and the
	// message's attachments carried over).
	content, err := a.text.sealEdit(msgID, content)
	if err != nil { return err }
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	data, _ := json.Marshal(map[string]string{"content": content})
	req, err := http.NewRequest("PATCH", normaliseHTTP(domain)+"/api/messages/"+msgID, bytes.NewReader(data))
	if err != nil { return err }
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil { return fmt.Errorf("network error: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string; json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok { return fmt.Errorf("%s", msg) }
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// DropFiles is called by the frontend when files are dropped via drag & drop.
// Since Wails v2's OnFileDrop requires a newer version, the frontend uses
// the browser drag API which gives us File objects without native paths.
// Instead of paths, the frontend calls this with the filenames and we open
// a file picker pre-filtered — but actually we just expose PickFiles which
// the user can use. For true drag & drop we expose this no-op for forward compat.
func (a *App) DropFiles(paths []string) error {
	return nil
}

// PickFiles opens a native multi-file dialog.
func (a *App) PickFiles() ([]string, error) {
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Attach files",
		Filters: []runtime.FileFilter{
			{DisplayName: "All Files",   Pattern: "*"},
			{DisplayName: "Images",      Pattern: "*.png;*.jpg;*.jpeg;*.gif;*.webp"},
			{DisplayName: "Video",       Pattern: "*.mp4;*.webm;*.mov;*.mkv;*.avi"},
			{DisplayName: "Audio",       Pattern: "*.mp3;*.ogg;*.wav;*.flac;*.m4a"},
			{DisplayName: "Documents",   Pattern: "*.pdf;*.doc;*.docx;*.txt;*.zip"},
		},
	})
	if err != nil { return nil, err }
	return paths, nil
}

// UploadFile streams a file to the server without loading it all into memory.
func (a *App) UploadFile(filePath string) (*UploadResult, error) {
	return a.UploadFileWithProgress(filePath, "")
}

// UploadFileWithProgress is UploadFile that also reports how far along it
// is: "upload:progress" {id, percent} a few times a second, where id is the
// jobID the app passed in (nothing is reported for an empty jobID).
func (a *App) UploadFileWithProgress(filePath, jobID string) (*UploadResult, error) {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	if domain == "" { return nil, fmt.Errorf("not connected") }

	file, err := os.Open(filePath)
	if err != nil { return nil, fmt.Errorf("could not open file: %w", err) }
	defer file.Close()
	// Too big for this server: say so now, not after uploading most of it.
	if st, err := file.Stat(); err == nil {
		if err := a.checkUploadSize(filepath.Base(filePath), st.Size()); err != nil { return nil, err }
	}
	var f io.Reader = file
	if st, err := file.Stat(); err == nil && jobID != "" {
		f = &progressReader{r: file, total: st.Size(), report: func(pct int) {
			runtime.EventsEmit(a.ctx, "upload:progress", map[string]interface{}{"id": jobID, "percent": pct})
		}}
	}

	// Encrypted end to end while it uploads (filecrypt.go): the server only
	// ever gets a nameless encrypted blob.
	w, h := uploadShape(filePath)
	return a.uploadEncrypted(domain, token, filepath.Base(filePath), f, w, h)
}

// progressReader counts bytes as the upload reads the file and reports the
// percentage (at most every 200 ms, and once more at 100%). It measures
// what has been handed to the network, which tracks what has been sent.
type progressReader struct {
	r      io.Reader
	total  int64
	done   int64
	last   time.Time
	lastP  int
	report func(int)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.total > 0 {
		pct := int(p.done * 100 / p.total)
		if pct > 100 {
			pct = 100
		}
		if pct != p.lastP && (time.Since(p.last) > 200*time.Millisecond || pct == 100) {
			p.last, p.lastP = time.Now(), pct
			p.report(pct)
		}
	}
	return n, err
}

// UploadFileData uploads a file the frontend has in memory rather than on
// disk — e.g. an image pasted into the message box. The bytes arrive
// base64-encoded; they're written to a temporary file named filename and
// sent through the same path as UploadFile, then the temp file is removed.
func (a *App) UploadFileData(filename, dataBase64 string) (*UploadResult, error) {
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return nil, fmt.Errorf("invalid file data: %w", err)
	}
	// Just a plain file name: no directories, nothing hidden.
	name := strings.TrimLeft(filepath.Base(strings.ReplaceAll(filename, "\\", "/")), ".")
	if name == "" || name == "/" {
		name = "pasted-file"
	}
	if err := a.checkUploadSize(name, int64(len(data))); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "chriscord-paste-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	return a.UploadFile(path)
}

// GetFileLink asks the server for a short-lived link to one attachment
// (path is its "/api/files/<name>" URL from the message) and returns it as
// an absolute URL. The server only serves /api/files to a valid, unexpired
// link token — or a session token, which a plain <img>/<video> tag or the
// user's browser can't send — so every inline display and every browser
// download goes through one of these. Links last 5 minutes (server-side
// LINK_TTL), checked when each request starts.
func (a *App) GetFileLink(path string) (string, error) {
	// An encrypted attachment: this app serves it itself, decrypted (filecrypt.go).
	if strings.HasPrefix(path, fileLocalPrefix) {
		return path, nil
	}
	var resp struct {
		URL string `json:"url"`
	}
	if err := a.doGET(path+"/link", &resp); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return normaliseHTTP(a.domain) + resp.URL, nil
}

// MessageZip is a short-lived link to a zip of all of a message's files.
type MessageZip struct {
	URL  string `json:"url"`
	Name string `json:"name"` // what the browser saves it as
	Size int64  `json:"size"`
}

// GetMessageZipLink asks the server to zip every file attached to a
// message ("Download all") and returns a link to the zip, valid for the
// same 5 minutes as a single file's link. The server builds the zip if it
// doesn't have one for this message yet (which takes a moment for big
// files) and deletes it once the link has expired. Servers from before
// this feature answer HTTP 404.
func (a *App) GetMessageZipLink(messageID string) (*MessageZip, error) {
	var z MessageZip
	if err := a.doGET("/api/messages/"+url.PathEscape(messageID)+"/zip/link", &z); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	z.URL = normaliseHTTP(a.domain) + z.URL
	return &z, nil
}

// GetFileURL returns the full URL for a server-relative path.
func (a *App) GetFileURL(path string) string {
	a.mu.Lock(); defer a.mu.Unlock()
	return normaliseHTTP(a.domain) + path
}

// FetchLinkPreview fetches a link's preview via the server: a page's OG
// data, or (Kind "image"/"video") that the link is a media file itself.
// The link is query-escaped — sent raw, everything after its first "&" or
// "#" (most links with tracking parameters, Reddit's share links…) was cut
// off before the server saw it.
func (a *App) FetchLinkPreview(link string) (*LinkPreview, error) {
	a.mu.Lock(); domain := a.domain; token := a.token; a.mu.Unlock()
	if domain == "" { return nil, fmt.Errorf("not connected") }

	req, err := http.NewRequest("GET",
		normaliseHTTP(domain)+"/api/preview?url="+url.QueryEscape(link), nil)
	if err != nil { return nil, err }
	req.Header.Set("X-Session-Token", token)

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 { return nil, fmt.Errorf("preview unavailable") }

	var p LinkPreview
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil { return nil, err }
	return &p, nil
}

func (a *App) GetUsername() string { return a.username }

// GetFingerprint returns the current session's identity fingerprint
// (first 16 hex chars of the public key), as returned by /api/join.
func (a *App) GetFingerprint() string { return a.fingerprint }

func (a *App) Disconnect() {
	a.mu.Lock()
	conn := a.ws
	a.ws = nil
	a.token = ""; a.domain = ""; a.username = ""; a.fingerprint = ""
	a.mu.Unlock()
	a.text.end()
	a.hangUpAndClose(conn) // leaving the server is leaving its call too
	// And a call on another server (back to the server list: nothing open).
	if a.hasLink() {
		a.stopVoiceSession()
		a.e2ee.end()
		a.closeLink(true)
	}
}

// InVoiceCall reports whether this client currently has a call running.
func (a *App) InVoiceCall() bool {
	a.voiceMu.Lock()
	defer a.voiceMu.Unlock()
	return a.voice != nil
}

// ResolveServerAddress turns what someone typed into a full server address.
// Without a scheme it's https:// — never quietly plain http:// (anyone on
// the network could read and change that). An http:// address is moved to
// https:// when the server takes it (servertls.go: secureBase). A server
// that only speaks plain HTTP is reached only by typing http:// in front.
func (a *App) ResolveServerAddress(input string) (string, error) {
	addr := strings.TrimRight(strings.TrimSpace(input), "/")
	if addr == "" {
		return "", fmt.Errorf("enter the server's address")
	}
	lower := strings.ToLower(addr)
	switch {
	case strings.HasPrefix(lower, "https://"):
		return "https://" + addr[len("https://"):], nil
	case strings.HasPrefix(lower, "http://"):
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return secureBase(ctx, "http://"+addr[len("http://"):])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+addr+"/api/info", nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("couldn't reach a chriscord server at %s (HTTP %d)", addr, resp.StatusCode)
		}
		return "https://" + addr, nil
	}
	var cu *certUnknownError
	if errors.As(err, &cu) {
		return "https://" + addr, nil // a self-made certificate: connecting pins it
	}
	if f := friendlyNetError(err); f != err {
		return "", f
	}
	return "", fmt.Errorf("couldn't reach a chriscord server at %s (%v)", addr, err)
}

// UpdateServer edits a saved server in place (same spot in the list):
// its address, join key and your own name for it. oldDomain identifies
// which entry; the new address may differ. An empty custom name goes back
// to showing the server's own name.
func (a *App) UpdateServer(oldDomain, newDomain, serverKey, customName string) ([]SavedServer, error) {
	newDomain = strings.TrimRight(strings.TrimSpace(newDomain), "/")
	if newDomain == "" {
		return a.servers, fmt.Errorf("the address can't be empty")
	}
	idx := -1
	for i, s := range a.servers {
		if s.Domain == oldDomain {
			idx = i
		} else if s.Domain == newDomain {
			return a.servers, fmt.Errorf("%s is already in your server list", newDomain)
		}
	}
	if idx < 0 {
		return a.servers, fmt.Errorf("that server isn't in your list any more")
	}
	s := a.servers[idx]
	s.Domain, s.ServerKey, s.CustomName = newDomain, strings.TrimSpace(serverKey), strings.TrimSpace(customName)
	a.servers[idx] = s
	saveServers(a.unlockedSlug(), a.servers)
	return a.servers, nil
}

// ReorderServers saves a new order for the server list (from dragging).
// Any saved server missing from domains keeps its place at the end, so a
// stale list from the frontend can never drop one.
func (a *App) ReorderServers(domains []string) []SavedServer {
	byDomain := make(map[string]SavedServer, len(a.servers))
	for _, s := range a.servers {
		byDomain[s.Domain] = s
	}
	out := make([]SavedServer, 0, len(a.servers))
	for _, d := range domains {
		if s, ok := byDomain[d]; ok {
			out = append(out, s)
			delete(byDomain, d)
		}
	}
	for _, s := range a.servers {
		if _, left := byDomain[s.Domain]; left {
			out = append(out, s)
		}
	}
	a.servers = out
	saveServers(a.unlockedSlug(), a.servers)
	return a.servers
}

func (a *App) RemoveServer(domain string) []SavedServer {
	a.servers = removeServer(a.servers, domain)
	saveServers(a.unlockedSlug(), a.servers)
	return a.servers
}
