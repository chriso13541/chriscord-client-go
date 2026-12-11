package main

// ── Noticing the network change under us (VPN on/off, Wi-Fi switch) ──
//
// Turning a VPN on or off moves the computer to different addresses and
// routes. The connection to the server was made over the old ones, so it's
// dead — but nothing says so: TCP just goes quiet. Before, that meant:
//
//  1. up to wsDeadAfter of silence before the dead socket was noticed, then
//  2. the reconnect's first request reusing a pooled keep-alive connection
//     from before the change — just as dead, and with no timeout it waited
//     for the operating system to give up on it (minutes, on Linux), all
//     while holding the app's main lock.
//
// So the app now watches its own network addresses. When they change it:
//
//   - drops every pooled HTTP connection (they belong to the old network),
//   - checks the live connection at once: a ping that must be answered
//     within wsProbeWait, or the connection is treated as dead — and if it
//     survived (a split-tunnel VPN), the pong keeps it going as normal,
//   - cancels a reconnect stuck on the old network (netAwareContext), and
//   - tells the page ("net:changed"), which retries straight away instead
//     of waiting for its next try.
//
// Every step of connecting also has a time limit now (connectTimeout).

import (
	"context"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	netCheckEvery  = 1500 * time.Millisecond // how often the addresses are compared
	wsProbeWait    = 4 * time.Second         // after a change: how long the server has to answer a ping
	connectTimeout = 20 * time.Second        // the whole of connecting: challenge, join, info, websocket
)

// wsDialer is websocket.DefaultDialer with shorter limits: its 45 s
// handshake allowance, on a network that's gone, was 45 s of nothing.
var wsDialer = &websocket.Dialer{
	Proxy:            http.ProxyFromEnvironment,
	HandshakeTimeout: 10 * time.Second,
	NetDialContext:   (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
}

var (
	netMu      sync.Mutex
	netChanged = make(chan struct{}) // closed (and replaced) whenever the network changes
)

// netAwareContext is a context that ends after timeout, or as soon as the
// network changes — whatever was being tried was being tried on the old one.
func netAwareContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	netMu.Lock()
	ch := netChanged
	netMu.Unlock()
	go func() {
		select {
		case <-ch:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// dropPooledConnections closes idle keep-alive connections, so the next
// request opens a fresh one over the network as it is now.
func dropPooledConnections() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
}

// startNetWatcher runs for as long as the app does. It also watches the
// clock (clock.go): changed under the app, it's handled like a network
// change, except the connection is ended and made again whether or not it
// still answers — what was set up under the wrong time (lanes a plugin
// refused, the offset from the server's clock) is set up again.
func (a *App) startNetWatcher() {
	watchClock(netCheckEvery, func(jump time.Duration) {
		log.Printf("clock: this computer's clock changed by %v — reconnecting", jump.Round(time.Second))
		netMu.Lock()
		close(netChanged)
		netChanged = make(chan struct{})
		netMu.Unlock()
		dropPooledConnections()
		a.mu.Lock()
		conn := a.ws
		a.mu.Unlock()
		if conn != nil {
			conn.Close() // the usual disconnect → reconnect follows
		}
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "net:changed")
		}
	})
	go func() {
		last := netFingerprint()
		for {
			time.Sleep(netCheckEvery)
			fp := netFingerprint()
			if fp == last || fp == "" {
				continue
			}
			last = fp
			log.Printf("network: addresses changed — checking the server connection")
			netMu.Lock()
			close(netChanged)
			netChanged = make(chan struct{})
			netMu.Unlock()
			dropPooledConnections()
			a.probeConnection()
			a.probeLink() // and a call on another server's (calllink.go)
			if a.ctx != nil {
				wailsruntime.EventsEmit(a.ctx, "net:changed")
			}
		}
	}()
}

// probeConnection gives the server wsProbeWait to answer a ping. Any frame
// back pushes the read deadline out again (watchConnection); if none comes
// the read fails and the usual disconnect → reconnect follows, in seconds
// rather than wsDeadAfter.
func (a *App) probeConnection() {
	a.mu.Lock()
	conn := a.ws
	a.mu.Unlock()
	if conn == nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(wsProbeWait))
	if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(2*time.Second)); err != nil {
		conn.Close()
	}
}

// netFingerprint sums up the computer's network: each interface that's up
// (loopback aside) and its addresses. A VPN coming up adds an interface and
// an address; going down removes them; changing Wi-Fi changes the address.
func netFingerprint() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var parts []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, ad := range addrs {
			ip, _, err := net.ParseCIDR(ad.String())
			if err != nil || ip.IsLinkLocalUnicast() {
				continue // link-local addresses come and go without meaning anything
			}
			parts = append(parts, ifc.Name+"="+ip.String())
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}
