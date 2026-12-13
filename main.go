package main

import (
	"embed"
	"log"
	"net/http"
	"strings"
	"os"
	"path"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend
var assets embed.FS

// singleInstanceID names Chriscord's single-instance lock. Keep it the same
// in every build, or an old and a new copy could run side by side.
const singleInstanceID = "app.chriscord.client"

// useCustomTitlebar: the window has no system frame and the page draws its
// own title bar — Windows always, Linux unless turned off (webview_linux.go).
func useCustomTitlebar() bool {
	return goruntime.GOOS == "windows" || linuxCustomTitlebar()
}

func main() {
	// The uninstaller asks the app to take out its own "open when you sign
	// in" entry (Settings > System): that code lives here, not in the
	// updater. Nothing else runs: no window, no single-instance lock.
	for _, arg := range os.Args[1:] {
		if arg == "--remove-startup" {
			_ = setStartup(false, "")
			return
		}
	}
	// Already open: bring that window to the front and leave quietly
	// (status 0, so the launcher doesn't report a failed start).
	if handOffToRunningCopy() {
		log.Printf("already open: brought that window to the front")
		os.Exit(0)
	}
	app := NewApp()
	allowOtherInstanceToFocus()

	err := wails.Run(&options.App{
		Title:     "Chriscord",
		Width:     1100,
		Height:    720,
		MinWidth:  700,
		MinHeight: 500,
		AssetServer: &assetserver.Options{
			Assets: assets,
			// The app's own page is never kept in the web view's cache: it's
			// read from inside this program, so caching saves nothing — and
			// WebKitGTK could show the page from before an update until it
			// was reloaded. Emoji, pictures and video (the handler below)
			// keep their own caching.
			Middleware: func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if isFrontendPath(r.URL.Path) {
						w.Header().Set("Cache-Control", "no-store")
					}
					next.ServeHTTP(w, r)
				})
			},
			// Anything not in the bundled frontend: custom emoji images
			// (/cc-emoji/<id>), from a disk cache or the server.
			// And encrypted attachments (/e2ee-file/<name>), decrypted here.
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, fileLocalPrefix) {
					app.serveE2EEFile(w, r)
					return
				}
				if r.URL.Path == mediaPath { // video frames, as raw bytes (media.go)
					serveMedia(w, r)
					return
				}
				app.serveEmojiAsset(w, r)
			}),
		},
		BackgroundColour: &options.RGBA{R: 14, G: 17, B: 23, A: 255},
		// The window's title bar is drawn by the app itself, in the user's
		// theme (see #titlebar in index.html):
		//   Windows — no system frame at all; the app draws minimise /
		//             maximise / close, and the window still resizes from
		//             its edges and snaps like any other.
		//   macOS   — the system title bar is hidden but the traffic-light
		//             buttons stay, over the app's own bar. (Not the
		//             "inset" style: that adds a toolbar-height strip,
		//             putting the buttons ~26 px down — below a normal-
		//             height bar, over the app itself.)
		//   Linux   — no frame from the window manager either, as on
		//             Windows: the app's own bar, drag-to-move and edge
		//             resizing come from Wails/GTK. CHRISCORD_SYSTEM_TITLEBAR=1
		//             keeps the desktop's bar instead (webview_linux.go).
		Frameless: useCustomTitlebar(),
		Linux: linuxOptions(), // icon, WM_CLASS (webview_linux.go)
		Mac: &mac.Options{
			TitleBar:   mac.TitleBarHidden(),
			Appearance: mac.NSAppearanceNameDarkAqua,
		},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		// Only one Chriscord at a time: starting it again (the shortcut, the
		// Start menu, the launcher after an update) brings the window that's
		// already open to the front instead of opening a second one, which
		// would log in twice and fight over the microphone.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               singleInstanceID,
			OnSecondInstanceLaunch: app.onSecondInstanceLaunch,
		},
		// Hidden until it's been put back where it was last time (on its
		// monitor, maximised or not — window_windows.go), so it doesn't
		// flash up on the primary monitor first.
		StartHidden:   goruntime.GOOS == "windows",
		OnBeforeClose: app.beforeClose, // minimize to tray (window.go)
		OnStartup: app.startup,
		OnShutdown: app.shutdown, // leave any call and close cleanly when the window closes
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}

// isFrontendPath: the bundled page and its files (index.html and anything
// beside it), as opposed to what the asset handler serves.
func isFrontendPath(p string) bool {
	if p == "" || p == "/" {
		return true
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".js", ".css", ".json", ".map":
		return true
	}
	return false
}
