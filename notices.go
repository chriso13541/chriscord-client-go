package main

// notices.go — the server's "something changed" notices, taken with a grain
// of salt.
//
// A server says when its look changes (server_updated, with what changed:
// "settings", "icon", "banner", "theme") and when someone's picture or
// profile card changes (pfp_updated, profile_updated). Each makes the app
// fetch something, so a server sending them in floods — broken, or set on
// it — would have the app downloading all the time. These gates sit between
// the connection and the page:
//
//   - At most one of a kind (per person, for pictures) every so often: a
//     burst becomes one, when the burst is over, with what each said
//     changed put together.
//   - A server sending more than its share in a minute is flooding: its
//     notices are ignored for a while (said once in the log), then one
//     catch-up refresh puts things right.
//
// Only connected servers send these: the one on screen, and the call's
// while you're on another (calllink.go). Servers you aren't on aren't asked
// anything.

import (
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

type noticeGate struct {
	name  string        // for the log
	every time.Duration // at most one per key this often
	limit int           // more than this many (all keys) in `per`...
	per   time.Duration
	pause time.Duration // ...and they're ignored this long
	// After a pause, for the server it was about (may be nil).
	onResume func(domain string)

	mu      sync.Mutex
	domain  string
	last    map[string]time.Time
	pending map[string]*pendingNotice
	recent  []time.Time
	paused  time.Time // ignoring until then
}

type pendingNotice struct {
	items map[string]bool
	fire  func(items []string)
}

// note takes one notice from domain about key, carrying items (what it
// says changed; may be nil). fire runs now, or once the burst is over with
// everything the burst said — or not at all if the server's flooding.
func (g *noticeGate) note(domain, key string, items []string, fire func(items []string)) {
	g.mu.Lock()
	if g.domain != domain || g.last == nil {
		// Another server: its notices start from nothing.
		g.domain, g.last, g.pending, g.recent, g.paused = domain, map[string]time.Time{}, map[string]*pendingNotice{}, nil, time.Time{}
	}
	now := time.Now()
	if now.Before(g.paused) {
		g.mu.Unlock()
		return
	}
	cut := now.Add(-g.per)
	i := 0
	for i < len(g.recent) && g.recent[i].Before(cut) {
		i++
	}
	g.recent = append(g.recent[i:], now)
	if len(g.recent) > g.limit {
		g.paused = now.Add(g.pause)
		g.recent, g.pending = nil, map[string]*pendingNotice{}
		log.Printf("notices: %s sent more than %d %s in %v; ignoring them for %v", domain, g.limit, g.name, g.per, g.pause)
		resume := g.onResume
		g.mu.Unlock()
		if resume != nil {
			time.AfterFunc(g.pause, func() {
				g.mu.Lock()
				same := g.domain == domain
				g.mu.Unlock()
				if same {
					resume(domain)
				}
			})
		}
		return
	}
	if p := g.pending[key]; p != nil { // one's already waiting: this joins it
		for _, it := range items {
			p.items[it] = true
		}
		p.fire = fire
		g.mu.Unlock()
		return
	}
	if t, ok := g.last[key]; ok && now.Sub(t) < g.every {
		p := &pendingNotice{items: map[string]bool{}, fire: fire}
		for _, it := range items {
			p.items[it] = true
		}
		g.pending[key] = p
		wait := g.every - now.Sub(t)
		g.mu.Unlock()
		time.AfterFunc(wait, func() { g.flush(domain, key) })
		return
	}
	g.last[key] = now
	if len(g.last) > 2000 { // pictures: one per person; drop the ones long done
		for k, t := range g.last {
			if now.Sub(t) > g.every {
				delete(g.last, k)
			}
		}
	}
	g.mu.Unlock()
	fire(items)
}

func (g *noticeGate) flush(domain, key string) {
	g.mu.Lock()
	p := g.pending[key]
	if p == nil || g.domain != domain || time.Now().Before(g.paused) {
		g.mu.Unlock()
		return
	}
	delete(g.pending, key)
	g.last[key] = time.Now()
	g.mu.Unlock()
	items := make([]string, 0, len(p.items))
	for it := range p.items {
		items = append(items, it)
	}
	sort.Strings(items)
	p.fire(items)
}

// pfpIndexStaleFor: after a pause in picture notices, the server on
// screen's picture index is asked for again (what changed meanwhile).
func pfpIndexStaleFor(domain string) {
	pfpIdx.mu.Lock()
	if strings.EqualFold(pfpIdx.domain, domain) {
		pfpIdx.stale = true
	}
	pfpIdx.mu.Unlock()
}

// Both connections have their own, so one server's floods never cost the
// other's notices.
func newServerNoticeGate(onResume func(domain string)) *noticeGate {
	return &noticeGate{name: "server_updated notices", every: 3 * time.Second, limit: 15, per: time.Minute, pause: 10 * time.Minute, onResume: onResume}
}

func newMemberNoticeGate(onResume func(domain string)) *noticeGate {
	return &noticeGate{name: "picture/profile changes", every: 10 * time.Second, limit: 60, per: time.Minute, pause: 5 * time.Minute, onResume: onResume}
}
