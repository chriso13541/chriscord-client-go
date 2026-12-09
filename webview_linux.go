//go:build linux

package main

import (
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

// The window on Linux: a GTK window holding a WebKitGTK web view.
//
// Rendering. WebKitGTK's DMA-BUF renderer (2.42 and later; the only
// graphics-card path from 2.44) is its fast path — without it a weak
// computer draws everything on the CPU and the app crawls (an AMD A4
// laptop: 100% CPU, smooth with it on). But on some systems its buffer
// sharing loses the page (the window turns plain grey): NVIDIA's own
// driver drawing the window, and virtual machines' graphics. And several
// distributions' WebKitGTK switch the graphics card off altogether for
// NVIDIA. Settings > Performance chooses (renderer.go); "auto" uses the
// graphics card everywhere but a virtual machine, copying through memory
// where NVIDIA draws the window (setupRenderer). Variables set by hand win.
//
// Looks. Chriscord keeps its own look rather than the desktop's:
//   - The title bar is the app's own (#titlebar in index.html), as on
//     Windows: the window has no frame from the window manager or GTK.
//     CHRISCORD_SYSTEM_TITLEBAR=1 brings the desktop's bar back, for a
//     window manager that doesn't get along with frameless windows.
//   - The few things GTK still draws itself — <select> drop-down lists,
//     the right-click menu, file pickers, scroll bars WebKit doesn't style —
//     use GTK's own dark Adwaita, not whatever theme the desktop has (a
//     light theme, a bright custom one), so they match the app everywhere.
//     That's GTK_THEME, set for this process only: programs Chriscord opens
//     (xdg-open, the file manager) get the environment as it was
//     (childEnv). CHRISCORD_GTK_THEME picks another GTK theme, or "system"
//     leaves the desktop's.

// originalEnv: the environment as Chriscord was started, before any of the
// settings above — what programs it opens should get.
var originalEnv []string

//go:embed build/appicon.png
var linuxAppIcon []byte

func init() {
	originalEnv = os.Environ()

	setupRenderer()

	// H.264 is decoded by the app's FFmpeg, not the web view (videodec.go):
	// unless CHRISCORD_VIDEO_DECODE=webview.
	nativeH264 = !strings.EqualFold(strings.TrimSpace(os.Getenv("CHRISCORD_VIDEO_DECODE")), "webview")
	// GStreamer's OpenH264 decoder (Fedora's only H.264 decoder by default)
	// locks the window up when the web view uses it. Switched off for this
	// app, an H.264 video the distro can't otherwise play just counts as
	// unplayable, and is converted instead (localmedia.go).
	if rank := os.Getenv("GST_PLUGIN_FEATURE_RANK"); !strings.Contains(rank, "openh264dec") {
		if rank != "" {
			rank += ","
		}
		os.Setenv("GST_PLUGIN_FEATURE_RANK", rank+"openh264dec:NONE")
	}
	// GStreamer's Vulkan elements aren't needed (nothing here plays through
	// Vulkan), and starting Vulkan on an old chip — Intel Haswell ("Haswell
	// Vulkan support is incomplete"), Ivy Bridge — can be slow or worse.
	// Ranked out so nothing picks them when a video or camera list is set up.
	if rank := os.Getenv("GST_PLUGIN_FEATURE_RANK"); !strings.Contains(rank, "vulkan") {
		os.Setenv("GST_PLUGIN_FEATURE_RANK", rank+",vulkandeviceprovider:NONE,vulkanh264dec:NONE,vulkanh265dec:NONE,vulkansink:NONE,vulkanupload:NONE,vulkancolorconvert:NONE")
	}

	switch theme := strings.TrimSpace(os.Getenv("CHRISCORD_GTK_THEME")); {
	case strings.EqualFold(theme, "system"):
		// leave the desktop's theme
	case theme != "":
		os.Setenv("GTK_THEME", theme)
	default:
		os.Setenv("GTK_THEME", "Adwaita:dark")
	}
}

// setupRenderer sets WebKitGTK's drawing variables from the mode chosen in
// Settings (renderer.go), before the web view starts.
//
// The variables (WebKitGTK 2.44 and later):
//
//	WEBKIT_FORCE_DMABUF_RENDERER=1     Debian, Ubuntu, openSUSE and Gentoo
//	    patch WebKitGTK (disable-nvidia-dmabuf.patch) to switch the
//	    graphics card off entirely — hardware acceleration policy "never",
//	    the page painted by the CPU into shared memory — whenever the GL
//	    vendor is NVIDIA. This is that patch's way out; WebKit builds
//	    without the patch ignore it. Set in every graphics-card mode.
//	WEBKIT_DMABUF_RENDERER_FORCE_SHM=1 the page is still drawn on the
//	    graphics card, but handed to the window through ordinary shared
//	    memory instead of DMA-BUF buffers: a copy per frame, but no GBM
//	    buffers, which NVIDIA's driver refuses to make for WebKit (blank
//	    window). Always on with NVIDIA's driver.
//	WEBKIT_DISABLE_DMABUF_RENDERER=1   before 2.44, WebKit's older drawing
//	    path; from 2.44 on (which removed that path) it switches the
//	    graphics card off entirely, like the patch above.
//	WEBKIT_DISABLE_COMPOSITING_MODE=1  no compositing at all.
//	WEBKIT_SKIA_ENABLE_CPU_RENDERING=1 Skia paints on the CPU; the graphics
//	    card still puts the layers together.
func setupRenderer() {
	mode := savedRendererMode()
	legacyOK := webkitHasLegacyRenderer()
	if mode == "legacy" && !legacyOK {
		// "Older way" no longer exists (2.44+): what it was for — a working
		// window on drivers where DMA-BUF turns it grey — is gpu-copy now.
		mode = "gpu-copy"
	}
	rendererState.Running = mode
	rendererState.GPUs = describeGPUs()
	if major, minor := webkitVersion(); major > 0 {
		rendererState.WebKit = strconv.Itoa(major) + "." + strconv.Itoa(minor)
	}
	rendererState.LegacyAvailable = legacyOK
	nvidia := nvidiaDrawsWindow() != ""

	set := map[string]string{} // variable → value
	renderNode := windowGPURenderNode()
	gpu := func() {
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "0"
		set["WEBKIT_FORCE_DMABUF_RENDERER"] = "1"
		if renderNode != "" {
			set["WEBKIT_WEB_RENDER_DEVICE_FILE"] = renderNode
		}
	}
	switch mode {
	case "gpu":
		gpu()
		if nvidia {
			// NVIDIA's GBM refuses the buffers WebKit asks for ("Failed to
			// create GBM buffer of size …: Invalid argument", WebKitGTK
			// 2.54, driver 620, X11 and Wayland alike): the window would
			// stay blank, with Settings out of reach. So here "Graphics
			// card" copies through memory too — the page is still drawn on
			// the graphics card. WEBKIT_DMABUF_RENDERER_FORCE_SHM=0 set by
			// hand tries the buffers anyway, for a driver that has fixed it.
			set["WEBKIT_DMABUF_RENDERER_FORCE_SHM"] = "1"
		}
	case "gpu-copy":
		gpu()
		set["WEBKIT_DMABUF_RENDERER_FORCE_SHM"] = "1"
	case "gpu-cpu":
		gpu()
		set["WEBKIT_SKIA_ENABLE_CPU_RENDERING"] = "1"
	case "legacy": // only reached before WebKitGTK 2.44
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
	case "cpu":
		set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
		set["WEBKIT_DISABLE_COMPOSITING_MODE"] = "1"
	default: // auto
		switch why := nvidiaDrawsWindow(); {
		case why != "" && legacyOK:
			set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
			rendererState.Reason = why + ": WebKit's older way"
		case why != "":
			gpu()
			set["WEBKIT_DMABUF_RENDERER_FORCE_SHM"] = "1"
			rendererState.Reason = why + ": the graphics card, copied through memory"
		case inVirtualMachine():
			set["WEBKIT_DISABLE_DMABUF_RENDERER"] = "1"
			rendererState.Reason = "a virtual machine"
		default:
			gpu()
			rendererState.Reason = "nothing known to have trouble with it"
		}
	}
	var byHand []string
	for _, k := range rendererVars {
		if v, ok := os.LookupEnv(k); ok {
			byHand = append(byHand, k+"="+v)
		} else if v, ok := set[k]; ok {
			os.Setenv(k, v)
		}
	}
	rendererState.EnvSet = strings.Join(byHand, " ")

	on := func(k string) bool { v := os.Getenv(k); return v != "" && v != "0" }
	switch {
	case on("WEBKIT_DISABLE_COMPOSITING_MODE"):
		rendererState.Active = "without the graphics card (CPU only)"
	case on("WEBKIT_DISABLE_DMABUF_RENDERER") && legacyOK:
		rendererState.Active = "with the graphics card, WebKit's older way (no DMA-BUF)"
	case on("WEBKIT_DISABLE_DMABUF_RENDERER"):
		rendererState.Active = "without the graphics card (CPU only: WEBKIT_DISABLE_DMABUF_RENDERER switches it off in WebKitGTK 2.44 and later)"
	case nvidia && !on("WEBKIT_FORCE_DMABUF_RENDERER"):
		rendererState.Active = "probably without the graphics card (many distributions' WebKitGTK switches it off for NVIDIA unless WEBKIT_FORCE_DMABUF_RENDERER=1)"
	case on("WEBKIT_SKIA_ENABLE_CPU_RENDERING"):
		rendererState.Active = "with the graphics card (DMA-BUF), the page painted by the CPU"
	case on("WEBKIT_DMABUF_RENDERER_FORCE_SHM"):
		rendererState.Active = "with the graphics card, copied to the window through memory"
	default:
		rendererState.Active = "with the graphics card (DMA-BUF)"
	}
	msg := "webview: drawing " + rendererState.Active + " — mode " + mode
	if mode == "auto" {
		msg += " (" + rendererState.Reason + ")"
	}
	if len(byHand) > 0 {
		msg += "; set by hand: " + rendererState.EnvSet
	}
	if d := os.Getenv("WEBKIT_WEB_RENDER_DEVICE_FILE"); d != "" {
		msg += " (drawing on " + d + ")"
	}
	log.Printf("%s. WebKitGTK %s. Graphics: %s. Settings > Performance changes it.", msg, rendererState.WebKit, rendererState.GPUs)
}

// rendererVars: the variables setupRenderer may set. One already in the
// environment when Chriscord starts was set by hand, and wins.
var rendererVars = []string{
	"WEBKIT_DISABLE_DMABUF_RENDERER",
	"WEBKIT_DISABLE_COMPOSITING_MODE",
	"WEBKIT_SKIA_ENABLE_CPU_RENDERING",
	"WEBKIT_FORCE_DMABUF_RENDERER",
	"WEBKIT_DMABUF_RENDERER_FORCE_SHM",
	"WEBKIT_WEB_RENDER_DEVICE_FILE",
}

// gpuVendors: the PCI vendor ids of the graphics cards the kernel drives
// (0x8086 Intel, 0x1002 AMD, 0x10de NVIDIA, …), one per card.
func gpuVendors() []string {
	ents, _ := os.ReadDir("/sys/class/drm")
	var out []string
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, "card") || strings.Contains(n, "-") {
			continue // a connector (card0-eDP-1), not a card
		}
		b, err := os.ReadFile(filepath.Join("/sys/class/drm", n, "device", "vendor"))
		if err == nil {
			out = append(out, strings.ToLower(strings.TrimSpace(string(b))))
		}
	}
	return out
}

func describeGPUs() string {
	names := map[string]string{"0x8086": "Intel", "0x1002": "AMD", "0x10de": "NVIDIA", "0x1af4": "virtual (virtio)", "0x15ad": "VMware", "0x80ee": "VirtualBox", "0x1234": "QEMU", "0x1b36": "QEMU"}
	var parts []string
	for _, v := range gpuVendors() {
		n := names[v]
		if n == "" {
			n = v
		}
		parts = append(parts, n)
	}
	if _, err := os.Stat("/proc/driver/nvidia/version"); err == nil {
		parts = append(parts, "NVIDIA's own driver loaded")
	}
	if len(parts) == 0 {
		return "none found"
	}
	return strings.Join(parts, ", ")
}

// windowGPURenderNode: on a laptop with NVIDIA's driver loaded and another
// graphics chip drawing the window (Optimus: Intel or AMD draws the
// desktop, nvidiaDrawsWindow is ""), that chip's render node, for
// WEBKIT_WEB_RENDER_DEVICE_FILE. "" anywhere else (WebKit's own pick).
//
// Left to itself WebKit can pick the NVIDIA card's node (when GTK's GL
// display can't name its device, as on X11, it takes the first DRM device
// with a render node). Mesa has no driver for that node, and NVIDIA's own
// GBM needs driver 495 or later, so Mesa falls back to llvmpipe: the page
// "on the graphics card", really drawn by the CPU (a ThinkPad W540: HD
// 4600 drawing the desktop, a Kepler Quadro on driver 470). Drawing on
// the chip that shows the window is also what WebKit wants anyway: its
// buffers go to that chip without crossing between the two.
func windowGPURenderNode() string {
	if _, err := os.Stat("/proc/driver/nvidia/version"); err != nil {
		return "" // no NVIDIA driver: WebKit's pick is fine
	}
	if nvidiaDrawsWindow() != "" {
		return "" // NVIDIA draws the window: handled in setupRenderer
	}
	return otherRenderNodeIn("/sys/class/drm")
}

// otherRenderNodeIn: the render node of an Intel or AMD chip under sysDRM
// (/sys/class/drm), as /dev/dri/renderD…; the boot screen's if two.
func otherRenderNodeIn(sysDRM string) string {
	ents, _ := os.ReadDir(sysDRM)
	var pick string
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, "renderD") {
			continue
		}
		dev := filepath.Join(sysDRM, n, "device")
		b, err := os.ReadFile(filepath.Join(dev, "vendor"))
		if err != nil {
			continue
		}
		if v := strings.ToLower(strings.TrimSpace(string(b))); v != "0x8086" && v != "0x1002" {
			continue
		}
		// Two of them (rare): the one the firmware showed the boot screen on.
		if bv, _ := os.ReadFile(filepath.Join(dev, "boot_vga")); strings.TrimSpace(string(bv)) == "1" || pick == "" {
			pick = "/dev/dri/" + n
		}
	}
	return pick
}

// nvidiaDrawsWindow: why NVIDIA's own driver draws this window ("" if it
// doesn't). That's where WebKit's DMA-BUF buffers have turned the window
// grey, and where patched WebKit builds switch the graphics card off.
//
// A laptop with both Intel (or AMD) graphics and an NVIDIA card (Optimus,
// like a ThinkPad W540) draws the desktop — and so this window — on the
// Intel chip unless told otherwise; the NVIDIA card only runs programs
// sent to it. So NVIDIA's driver only counts when there's no other
// graphics, or when this app was sent to the NVIDIA card.
func nvidiaDrawsWindow() string {
	if _, err := os.Stat("/proc/driver/nvidia/version"); err != nil {
		return ""
	}
	other := false
	for _, v := range gpuVendors() {
		other = other || v == "0x8086" || v == "0x1002"
	}
	offload := os.Getenv("__NV_PRIME_RENDER_OFFLOAD") == "1" || strings.EqualFold(os.Getenv("__GLX_VENDOR_LIBRARY_NAME"), "nvidia")
	switch {
	case !other:
		return "NVIDIA's driver"
	case offload:
		return "NVIDIA's driver, and this app was started on the NVIDIA card"
	}
	return ""
}

// inVirtualMachine: a virtual machine's graphics, which lose the page with
// DMA-BUF.
func inVirtualMachine() bool {
	for _, f := range []string{"/sys/class/dmi/id/sys_vendor", "/sys/class/dmi/id/product_name"} {
		b, _ := os.ReadFile(f)
		v := strings.ToLower(string(b))
		for _, vm := range []string{"qemu", "vmware", "virtualbox", "innotek", "kvm", "bochs", "parallels", "virtual machine", "xen"} { // Hyper-V: "Virtual Machine"
			if strings.Contains(v, vm) {
				return true
			}
		}
	}
	return false
}

// childEnv: the environment for a program Chriscord starts for you
// (opening a file or a folder) — the one Chriscord itself was started with.
func childEnv() []string { return originalEnv }

// linuxCustomTitlebar: the app draws its own title bar (no frame from the
// window manager), unless CHRISCORD_SYSTEM_TITLEBAR=1.
func linuxCustomTitlebar() bool {
	v := strings.TrimSpace(os.Getenv("CHRISCORD_SYSTEM_TITLEBAR"))
	return v == "" || v == "0"
}

// linuxOptions: the window's icon (the taskbar, Alt+Tab) and its program
// name — WM_CLASS on X11, the app id on Wayland — which matches
// the chriscord.desktop entry desktop_linux.go installs, so docks show its
// icon. The program name also names WebKit's data folder
// (~/.local/share/chriscord: the page's saved settings), so it stays the
// same whatever the executable is called.
func linuxOptions() *linux.Options {
	return &linux.Options{
		Icon:        linuxAppIcon,
		ProgramName: "chriscord",
	}
}
