//go:build linux

package main

// usage_linux.go — how much of the computer Chriscord is using, for
// Settings → About, the Linux side of usage_windows.go: memory, CPU and GPU,
// added up over this app and every process it started (WebKit's processes
// that draw the window and do its networking, their sandbox, an ffmpeg it
// runs…), read from /proc:
//
//   - memory: each process's private memory in RAM (Private_Clean +
//     Private_Dirty in smaps_rollup — "USS", nearest to Task Manager's
//     private working set); without smaps_rollup (kernels before 4.14),
//     resident minus shared from statm;
//   - CPU: user + system time since the last reading, as a share of all
//     the computer's cores;
//   - GPU: the per-process counters GPU drivers publish in
//     /proc/<pid>/fdinfo (drm-engine-*: amdgpu, i915/xe, msm, panfrost,
//     v3d…, what nvtop and gputop read), its busiest engine. NVIDIA's own
//     driver doesn't publish them: GPU is then unknown.
//
// Nothing runs in the background: each GetUsage call takes a reading and
// compares it with the last one, so the page calls it every couple of
// seconds while About is open.

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const usageSupported = true

// Clock ticks per second for /proc/<pid>/stat's times: USER_HZ, 100 on
// every architecture Linux runs desktops on.
const clockTicks = 100

// UsagePart is one kind of Chriscord's processes.
type UsagePart struct {
	Name      string `json:"name"`
	Processes int    `json:"processes"`
	Memory    uint64 `json:"memory"` // bytes
}

// Usage is what Chriscord is using right now.
type Usage struct {
	Supported bool        `json:"supported"`
	Memory    uint64      `json:"memory"`    // bytes, all its processes
	CPU       *float64    `json:"cpu"`       // percent of the whole computer; nil on the first reading
	GPU       *float64    `json:"gpu"`       // percent of the busiest GPU engine; nil when unknown
	Parts     []UsagePart `json:"parts"`     // the app, its window (WebKit), anything else it runs
	Processes int         `json:"processes"` // how many in all
}

type usageSampler struct {
	mu      sync.Mutex
	lastAt  time.Time
	lastCPU map[int]uint64    // pid → user+system ticks at the last reading
	lastGPU map[string]uint64 // "client|engine" → busy ns at the last reading
	procDir string            // "/proc" (tests point it elsewhere)
}

var usage = usageSampler{procDir: "/proc"}

// GetUsage is Chriscord's memory, CPU and GPU use now (Settings → About).
func (a *App) GetUsage() Usage { return usage.sample() }

type procInfo struct {
	pid, parent int
	name        string
	cpu         uint64 // user + system ticks
}

// readStat: a process's parent, name and CPU time from /proc/<pid>/stat.
// The name is in parentheses and can hold spaces and ")": everything after
// the last ")" is the numbered fields.
func readStat(dir string, pid int) (procInfo, bool) {
	data, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(pid), "stat"))
	if err != nil {
		return procInfo{}, false
	}
	open, close := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if open < 0 || close < open {
		return procInfo{}, false
	}
	f := strings.Fields(string(data[close+1:]))
	// f[0] is field 3 (state): ppid is field 4, utime 14, stime 15.
	if len(f) < 13 {
		return procInfo{}, false
	}
	ppid, _ := strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	return procInfo{pid: pid, parent: ppid, name: string(data[open+1 : close]), cpu: ut + st}, true
}

// ourProcesses: this process and everything it started, and theirs. A
// process's parent is always a live one (an orphan's becomes init), so
// following children from here finds only ours.
func (s *usageSampler) ourProcesses() []procInfo {
	entries, err := os.ReadDir(s.procDir)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	children := map[int][]procInfo{}
	var me procInfo
	found := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		p, ok := readStat(s.procDir, pid)
		if !ok {
			continue
		}
		if pid == self {
			me, found = p, true
			continue
		}
		children[p.parent] = append(children[p.parent], p)
	}
	if !found {
		return nil
	}
	me.name = "self"
	out := []procInfo{me}
	for i := 0; i < len(out) && len(out) < 256; i++ {
		out = append(out, children[out[i].pid]...)
	}
	return out
}

// privateMemory: a process's private memory in RAM, in bytes.
func (s *usageSampler) privateMemory(pid int) uint64 {
	base := filepath.Join(s.procDir, strconv.Itoa(pid))
	if f, err := os.Open(filepath.Join(base, "smaps_rollup")); err == nil {
		defer f.Close()
		var kb uint64
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "Private_Clean:") || strings.HasPrefix(line, "Private_Dirty:") {
				if fs := strings.Fields(line); len(fs) >= 2 {
					n, _ := strconv.ParseUint(fs[1], 10, 64)
					kb += n
				}
			}
		}
		return kb * 1024
	}
	// Older kernels: resident minus shared (pages).
	data, err := os.ReadFile(filepath.Join(base, "statm"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(data))
	if len(f) < 3 {
		return 0
	}
	res, _ := strconv.ParseUint(f[1], 10, 64)
	shared, _ := strconv.ParseUint(f[2], 10, 64)
	if shared > res {
		return 0
	}
	return (res - shared) * uint64(os.Getpagesize())
}

// partOf: which line of the readout a process is counted in.
func partOf(p procInfo) string {
	switch {
	case p.name == "self":
		return "Chriscord"
	case strings.HasPrefix(p.name, "WebKitWebProces"), strings.HasPrefix(p.name, "WebKitGPUProces"):
		return "Window (WebKit)" // (names are cut to 15 characters)
	case strings.HasPrefix(p.name, "WebKitNetworkPr"):
		return "Network (WebKit)"
	}
	return "Other" // WebKit's sandbox (bwrap, xdg-dbus-proxy), ffmpeg…
}

func (s *usageSampler) sample() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	procs := s.ourProcesses()
	out := Usage{Supported: true}
	order := []string{"Chriscord", "Window (WebKit)", "Network (WebKit)", "Other"}
	parts := map[string]*UsagePart{}
	for _, n := range order {
		parts[n] = &UsagePart{Name: n}
	}
	cpuNow := map[int]uint64{}
	var cpuDelta uint64
	for _, p := range procs {
		mem := s.privateMemory(p.pid)
		part := parts[partOf(p)]
		part.Processes++
		part.Memory += mem
		out.Memory += mem
		out.Processes++
		cpuNow[p.pid] = p.cpu
		// Only what a process used since it was last seen: one seen for
		// the first time counts from the next reading.
		if last, seen := s.lastCPU[p.pid]; seen && p.cpu >= last {
			cpuDelta += p.cpu - last
		}
	}
	var wall time.Duration
	if !s.lastAt.IsZero() {
		wall = now.Sub(s.lastAt)
	}
	if s.lastCPU != nil && wall > 0 {
		pct := float64(cpuDelta) / clockTicks / wall.Seconds() / float64(goruntime.NumCPU()) * 100
		pct = min(max(pct, 0), 100)
		out.CPU = &pct
	}
	s.lastCPU = cpuNow
	out.GPU = s.gpu(procs, wall)
	s.lastAt = now
	for _, n := range order {
		if parts[n].Processes > 0 {
			out.Parts = append(out.Parts, *parts[n])
		}
	}
	return out
}

// gpu: the busiest GPU engine's use by these processes since the last
// reading, in percent (nil on the first reading, or when no driver
// publishes the counters).
func (s *usageSampler) gpu(procs []procInfo, wall time.Duration) *float64 {
	busyNow := map[string]uint64{}  // "client|engine" → busy ns so far
	capacity := map[string]uint64{} // "client|engine" → how many of that engine (i915)
	for _, p := range procs {
		dir := filepath.Join(s.procDir, strconv.Itoa(p.pid), "fdinfo")
		fds, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			data, err := os.ReadFile(filepath.Join(dir, fd.Name()))
			if err != nil || !bytes.Contains(data, []byte("drm-client-id:")) {
				continue // not a GPU device, or a driver without the counters
			}
			readDRM(data, busyNow, capacity)
		}
	}
	if len(busyNow) == 0 {
		s.lastGPU = nil
		return nil // no counters: unknown, not 0%
	}
	last := s.lastGPU
	s.lastGPU = busyNow
	if last == nil || wall <= 0 {
		return nil // a rate needs two readings
	}
	engines := map[string]float64{} // engine (across our clients) → percent busy
	for key, ns := range busyNow {
		prev, seen := last[key]
		if !seen || ns < prev {
			continue // a new client: counts from the next reading
		}
		_, engine, _ := strings.Cut(key, "|")
		pct := float64(ns-prev) / float64(wall.Nanoseconds()) * 100
		if c := capacity[key]; c > 1 {
			pct /= float64(c)
		}
		engines[engine] += pct
	}
	busiest := 0.0
	for _, v := range engines {
		busiest = max(busiest, v)
	}
	busiest = min(busiest, 100)
	return &busiest
}

// readDRM adds one fdinfo's engine counters: "drm-engine-<name>: <ns> ns"
// per engine, for the client "drm-client-id" (several fds can share one
// client: it's counted once). Keys are "<pdev>/<client>|<engine>".
func readDRM(data []byte, busy, capacity map[string]uint64) {
	var client, pdev string
	type kv struct {
		engine string
		v      uint64
	}
	var engines, caps []kv
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case k == "drm-client-id":
			client = v
		case k == "drm-pdev":
			pdev = v
		case strings.HasPrefix(k, "drm-engine-capacity-"):
			n, _ := strconv.ParseUint(v, 10, 64)
			caps = append(caps, kv{strings.TrimPrefix(k, "drm-engine-capacity-"), n})
		case strings.HasPrefix(k, "drm-engine-"):
			num, unit, _ := strings.Cut(v, " ")
			if unit != "ns" && unit != "" {
				continue
			}
			n, err := strconv.ParseUint(num, 10, 64)
			if err == nil {
				engines = append(engines, kv{strings.TrimPrefix(k, "drm-engine-"), n})
			}
		}
	}
	if client == "" {
		return
	}
	for _, e := range engines {
		busy[pdev+"/"+client+"|"+e.engine] = e.v // the same client again: the same value
	}
	for _, c := range caps {
		capacity[pdev+"/"+client+"|"+c.engine] = c.v
	}
}
