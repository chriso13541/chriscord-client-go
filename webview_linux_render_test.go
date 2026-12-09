//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOtherRenderNodeIn(t *testing.T) {
	mk := func(root, node, vendor, bootVGA string) {
		dev := filepath.Join(root, node, "device")
		os.MkdirAll(dev, 0o755)
		os.WriteFile(filepath.Join(dev, "vendor"), []byte(vendor+"\n"), 0o644)
		if bootVGA != "" {
			os.WriteFile(filepath.Join(dev, "boot_vga"), []byte(bootVGA+"\n"), 0o644)
		}
	}
	// A W540: NVIDIA's node first, Intel's second.
	w540 := t.TempDir()
	mk(w540, "card0", "0x10de", "")
	mk(w540, "renderD128", "0x10de", "0")
	mk(w540, "renderD129", "0x8086", "1")
	if got := otherRenderNodeIn(w540); got != "/dev/dri/renderD129" {
		t.Fatalf("W540: %q", got)
	}
	// NVIDIA only: nothing to switch to.
	nv := t.TempDir()
	mk(nv, "renderD128", "0x10de", "1")
	if got := otherRenderNodeIn(nv); got != "" {
		t.Fatalf("NVIDIA only: %q", got)
	}
	// Two others: the boot screen's.
	two := t.TempDir()
	mk(two, "renderD128", "0x1002", "0")
	mk(two, "renderD129", "0x8086", "1")
	mk(two, "renderD130", "0x10de", "0")
	if got := otherRenderNodeIn(two); got != "/dev/dri/renderD129" {
		t.Fatalf("two others: %q", got)
	}
}
