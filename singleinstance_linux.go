//go:build linux

package main

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v2/pkg/options"
)

// handOffToRunningCopy: if Chriscord is already open, pass it this start's
// arguments (it comes to the front: onSecondInstanceLaunch) and report
// true, for main to exit with status 0.
//
// Wails' own single-instance lock (SingleInstanceLock in main.go) does
// exactly this on Linux, but then exits with status 1 (wails v2.17.1,
// internal/frontend/desktop/linux/single_instance.go; on Windows it's 0).
// The launcher takes 1 for a crash on start and shows "Chriscord stopped as
// it was starting" — for clicking the shortcut while it's open. So the
// same hand-off is done here first, with the same D-Bus name, path and
// message, and the copy that's already open can't tell the difference.
//
// Anything that goes wrong (no session bus, the open copy not answering):
// false, and starting carries on as before, Wails' lock and all.
func handOffToRunningCopy() bool {
	id := "wails_app_" + strings.ReplaceAll(strings.ReplaceAll(singleInstanceID, "-", "_"), ".", "_")
	name := "org." + id + ".SingleInstance"
	path := dbus.ObjectPath("/org/" + id + "/SingleInstance")

	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return false
	}
	defer conn.Close()
	if conn.Auth(nil) != nil || conn.Hello() != nil {
		return false
	}
	var open bool
	if conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, name).Store(&open) != nil || !open {
		return false // not open (or can't tell): start normally
	}
	data := options.SecondInstanceData{Args: os.Args[1:]}
	data.WorkingDirectory, _ = os.Getwd()
	msg, err := json.Marshal(data)
	if err != nil {
		return false
	}
	return conn.Object(name, path).Call(name+".SendMessage", 0, string(msg)).Err == nil
}
