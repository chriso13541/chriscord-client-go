//go:build linux

package main

// Keeping the window frameless on Wayland desktops that draw frames
// themselves (KDE Plasma's KWin, and others that speak KDE's decoration
// protocol).
//
// The window has no frame from GTK (Frameless in main.go): the app draws
// its own title bar. On X11 that's the end of it. On Wayland, GTK 3 tells
// KWin who draws a window's frame, and for a window it isn't decorating
// itself it says "the server": so KWin adds its own title bar on top of
// the app's (two bars, one inside the other). Telling it "the client"
// (gdk_wayland_window_announce_csd) instead leaves the window bare, as
// intended. It's said again whenever the window is shown, since hiding it
// (to the tray) and showing it again starts over.
//
// Looked up when it runs, not linked: a GTK built without Wayland (X11
// only) doesn't have those functions, and the app must still start there.

/*
#cgo pkg-config: gtk+-3.0
#cgo LDFLAGS: -ldl
#define _GNU_SOURCE // RTLD_DEFAULT (older glibc only has it with this)
#include <dlfcn.h>
#include <gtk/gtk.h>

typedef void (*cc_announce_fn)(GdkWindow *);

static void cc_announce_csd(GtkWidget *w) {
	static cc_announce_fn announce = NULL;
	static int looked = 0;
	if (!looked) {
		looked = 1;
		announce = (cc_announce_fn)dlsym(RTLD_DEFAULT, "gdk_wayland_window_announce_csd");
	}
	GdkWindow *gw = gtk_widget_get_window(w);
	if (!announce || !gw) return;
	GType wl = g_type_from_name("GdkWaylandWindow");
	if (wl == 0 || !G_TYPE_CHECK_INSTANCE_TYPE(gw, wl)) return; // X11: nothing to do
	announce(gw);
}

static void cc_on_realize_or_map(GtkWidget *w, gpointer data) { cc_announce_csd(w); }

static int cc_tries = 0;

// Find the app's frameless window (it may not exist yet when this first
// runs: try for a few seconds) and hook it.
static gboolean cc_find_window(gpointer data) {
	gboolean found = FALSE;
	GList *l = gtk_window_list_toplevels();
	for (GList *i = l; i; i = i->next) {
		GtkWindow *win = GTK_WINDOW(i->data);
		if (gtk_window_get_window_type(win) != GTK_WINDOW_TOPLEVEL || gtk_window_get_decorated(win))
			continue;
		found = TRUE;
		if (g_object_get_data(G_OBJECT(win), "cc-csd")) continue;
		g_object_set_data(G_OBJECT(win), "cc-csd", GINT_TO_POINTER(1));
		g_signal_connect(win, "realize", G_CALLBACK(cc_on_realize_or_map), NULL);
		g_signal_connect(win, "map", G_CALLBACK(cc_on_realize_or_map), NULL);
		if (gtk_widget_get_realized(GTK_WIDGET(win))) cc_announce_csd(GTK_WIDGET(win));
	}
	g_list_free(l);
	if (found || ++cc_tries >= 100) return G_SOURCE_REMOVE;
	return G_SOURCE_CONTINUE;
}

// Runs on GTK's own thread (g_timeout_add is safe from any thread).
static void cc_keep_frameless(void) {
	g_timeout_add(50, cc_find_window, NULL);
}
*/
import "C"

// keepFrameless: see above. Only when the app draws its own title bar.
func keepFrameless() {
	if useCustomTitlebar() {
		C.cc_keep_frameless()
	}
}
