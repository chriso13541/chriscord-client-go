//go:build !linux

package main

// keepFrameless: only needed on Linux (decor_linux.go).
func keepFrameless() {}
