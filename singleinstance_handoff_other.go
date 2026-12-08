//go:build !linux

package main

// handOffToRunningCopy: Linux only (singleinstance_linux.go). Elsewhere
// Wails' own lock already exits a second copy with status 0.
func handOffToRunningCopy() bool { return false }
