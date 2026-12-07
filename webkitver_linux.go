//go:build linux

package main

// The version of the WebKitGTK library actually loaded (not the one the app
// was built against: the 4.0 and 4.1 builds use whatever the system has).
// Looked up by name rather than linked, so this file needs no WebKit
// headers and works the same in both builds.

/*
#cgo LDFLAGS: -ldl
#define _GNU_SOURCE // RTLD_DEFAULT (older glibc only has it with this)
#include <dlfcn.h>
#include <stdlib.h>

typedef unsigned int (*cc_ver_fn)(void);

static unsigned int cc_webkit_ver(const char *name) {
	cc_ver_fn f = (cc_ver_fn)dlsym(RTLD_DEFAULT, name);
	return f ? f() : 0;
}
*/
import "C"

import "unsafe"

// webkitVersion: the loaded WebKitGTK's major and minor version (2, 54),
// or 0, 0 if it can't be told.
func webkitVersion() (major, minor int) {
	get := func(name string) int {
		c := C.CString(name)
		defer C.free(unsafe.Pointer(c))
		return int(C.cc_webkit_ver(c))
	}
	return get("webkit_get_major_version"), get("webkit_get_minor_version")
}

// webkitHasLegacyRenderer: whether WebKitGTK still has its drawing path
// from before DMA-BUF. 2.44 removed it: from then on
// WEBKIT_DISABLE_DMABUF_RENDERER=1 doesn't mean "the older way" any more,
// it means no graphics card at all. Unknown counts as new.
func webkitHasLegacyRenderer() bool {
	major, minor := webkitVersion()
	if major == 0 {
		return false
	}
	return major < 2 || (major == 2 && minor < 44)
}
