//go:build linux

package main

// The clipboard as GTK sees it — the app's own toolkit — for pasting
// pictures and files on a Wayland desktop.
//
// On Wayland the clipboard is the compositor's, and only the window with
// the keyboard gets to read it. Reading it through XWayland (the X11 code
// in clipboard_linux.go) only works when the desktop copies it across, and
// KDE's KWin does that only while an X11 window is focused — Chriscord's
// window is a Wayland one, so a picture copied in Gwenview, or a file in
// Dolphin, never got there: the paste found nothing (or what was copied
// before). GTK reads it the Wayland way, as the focused window, and the
// same on X11. wl-paste (also tried) isn't installed everywhere.
//
// GTK's clipboard may only be touched on its own thread: the request is
// started there (g_idle_add) and its answer handed back here.

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>
#include <string.h>
#include <stdlib.h>

typedef struct {
	GMutex m;
	GCond c;
	int done, abandoned;
	char *kind;      // "uris" or an image type, once known
	guchar *data;
	gsize len;
} cc_clip;

static const char *cc_uri_types[] = {"text/uri-list", "x-special/gnome-copied-files", NULL};
static const char *cc_img_types[] = {"image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", NULL};

static void cc_clip_free(cc_clip *r) {
	g_free(r->kind);
	g_free(r->data);
	g_mutex_clear(&r->m);
	g_cond_clear(&r->c);
	g_free(r);
}

static void cc_finish(cc_clip *r) {
	g_mutex_lock(&r->m);
	int gone = r->abandoned;
	r->done = 1;
	g_cond_signal(&r->c);
	g_mutex_unlock(&r->m);
	if (gone) cc_clip_free(r); // Go stopped waiting: nobody else will
}

static void cc_got_data(GtkClipboard *cb, GtkSelectionData *sd, gpointer p) {
	cc_clip *r = p;
	if (sd) {
		gint len = gtk_selection_data_get_length(sd);
		const guchar *d = gtk_selection_data_get_data(sd);
		if (len > 0 && d && len <= (64 << 20)) {
			r->data = g_malloc(len);
			memcpy(r->data, d, len);
			r->len = len;
		}
	}
	cc_finish(r);
}

static gboolean cc_has(GdkAtom *targets, gint n, const char *name) {
	for (gint i = 0; i < n; i++) {
		gchar *t = gdk_atom_name(targets[i]);
		gboolean same = t && strcmp(t, name) == 0;
		g_free(t);
		if (same) return TRUE;
	}
	return FALSE;
}

// The formats it's on offer in: a file list first, else a picture.
static void cc_got_targets(GtkClipboard *cb, GdkAtom *targets, gint n, gpointer p) {
	cc_clip *r = p;
	if (targets && n > 0) {
		for (int i = 0; cc_uri_types[i]; i++) {
			if (cc_has(targets, n, cc_uri_types[i])) {
				r->kind = g_strdup("uris");
				gtk_clipboard_request_contents(cb, gdk_atom_intern(cc_uri_types[i], FALSE), cc_got_data, r);
				return;
			}
		}
		for (int i = 0; cc_img_types[i]; i++) {
			if (cc_has(targets, n, cc_img_types[i])) {
				r->kind = g_strdup(cc_img_types[i]);
				gtk_clipboard_request_contents(cb, gdk_atom_intern(cc_img_types[i], FALSE), cc_got_data, r);
				return;
			}
		}
	}
	cc_finish(r); // nothing to attach
}

static gboolean cc_start(gpointer p) {
	gtk_clipboard_request_targets(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD), cc_got_targets, p);
	return G_SOURCE_REMOVE;
}

static cc_clip *cc_clip_read(void) {
	cc_clip *r = g_new0(cc_clip, 1);
	g_mutex_init(&r->m);
	g_cond_init(&r->c);
	g_idle_add(cc_start, r); // (safe from any thread)
	return r;
}

// 1: answered (r is the caller's to free); 0: timed out (r frees itself
// when GTK's answer does come).
static int cc_clip_wait(cc_clip *r, int ms) {
	gint64 until = g_get_monotonic_time() + (gint64)ms * 1000;
	g_mutex_lock(&r->m);
	while (!r->done) {
		if (!g_cond_wait_until(&r->c, &r->m, until)) break;
	}
	int done = r->done;
	if (!done) r->abandoned = 1;
	g_mutex_unlock(&r->m);
	return done;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// gtkClipboardAttachments: copied files, or a copied picture, read through
// GTK. An error if GTK didn't answer in time (its main loop busy, or not
// running yet).
func gtkClipboardAttachments() (ClipboardFiles, error) {
	r := C.cc_clip_read()
	if C.cc_clip_wait(r, 10000) == 0 {
		return ClipboardFiles{}, errors.New("the clipboard didn't answer")
	}
	defer C.cc_clip_free(r)
	var out ClipboardFiles
	if r.kind == nil || r.data == nil || r.len == 0 {
		return out, nil // nothing to attach
	}
	kind := C.GoString(r.kind)
	data := C.GoBytes(unsafe.Pointer(r.data), C.int(r.len))
	if kind == "uris" {
		out.Paths = fileURIs(string(data))
	} else {
		out.Image, out.Mime = data, kind
	}
	return out, nil
}
