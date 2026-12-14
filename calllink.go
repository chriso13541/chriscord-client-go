package main

// calllink.go — staying in a call on one server while looking at another.
//
// The app has at most two server connections:
//
//   - ws: the server on screen (Connect, Disconnect), and
//   - link: the server your call is on, only while that's a different one.
//
// A call is always joined on the server on screen. Picking another server
// on the rail then doesn't close that connection: it becomes the link and
// carries the call (its signalling, its key exchange and its signed member
// list) while ws goes to the new server. Picking the call's server again
// takes the link back as ws, with no new sign-in, and hanging up closes the
// link. So the app has nothing open, one server, or one server plus the
// call's — never more than two. Picking a third server while away from the
// call just replaces ws.
//
// The two are kept apart: nothing from the call goes to the server on
// screen, and the call's server only hears about the call (no messages,
// statuses or anything else from what you're looking at). While there's a
// link, the server on screen's voice messages are only for showing who's in
// its voice channels — its call signalling is about calls this app isn't
// in (yours on another device, say) and is dropped.
//
// The page hears the call's server's voice_state as "call:state" (the
// server on screen's stays "voice:state"); the rest of the call's events
// (speaking, mute states, viewers) keep their names — they're keyed by the
// call's channel, which no other server has.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// callLink is the call's server while the app shows another one.
type callLink struct {
	domain      string
	token       string
	username    string
	fingerprint string
	encPresence bool
	ws          *websocket.Conn
	// The call's server's signed member list: who may be given the call's
	// keys. A copy of the one the app had when it moved away, kept up to
	// date over the link.
	roster *rosterClient

	// What the server said while it was off screen, played again when it's
	// back on screen (takeBackLink): its member list and the statuses that
	// changed after it, and who's in which call. Guarded by App.mu.
	users      []byte
	presence   [][]byte
	voiceState []byte
}

// Most status changes kept while away (the member list after them is resent).
const maxKeptPresence = 500

// shownState is the same three things for the server on screen, kept as
// its messages arrive (noteShown). A server sends its member list and
// voice channels when the connection opens, then only what changes — so a
// link that started empty and heard nothing while away (nobody came or
// went) had nothing to show on the way back: an empty member list and
// empty voice channels, your own call included. Guarded by App.mu.
type shownState struct {
	users      []byte
	presence   [][]byte
	voiceState []byte
}

// messageType: a server message's "type", without decoding the rest.
func messageType(raw []byte) string {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return ""
	}
	return head.Type
}

// noteShown keeps a message from the server on screen if it's one to show
// again later (see shownState).
func (a *App) noteShown(raw []byte) {
	t := messageType(raw)
	if t != "users" && t != "presence" && t != "presence_gone" && t != "voice_state" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	keep(&a.shown, t, raw)
}

// keep records one message in s (the caller holds App.mu).
func keep(s *shownState, t string, raw []byte) {
	switch t {
	case "users":
		s.users, s.presence = raw, nil // the full list: what came before it is in it
	case "presence", "presence_gone":
		if len(s.presence) < maxKeptPresence {
			s.presence = append(s.presence, raw)
		}
	case "voice_state":
		s.voiceState = raw
	}
}

// How long to keep trying to get the link back after it drops.
var linkRetryWaits = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// Connections whose reader ending isn't the server on screen dropping, so
// the page isn't told it was: links (and former links), and the server on
// screen's connection when the app closes it to open another server.
var linkConns sync.Map // *websocket.Conn → true

// ── Where the call is ─────────────────────────────────────────────────────

func (a *App) hasLink() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.link != nil
}

// linkFor: the link, if conn is its connection.
func (a *App) linkFor(conn *websocket.Conn) *callLink {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link != nil && a.link.ws == conn {
		return a.link
	}
	return nil
}

// sameServer: a and b are the same server, however they're written.
func sameServer(a, b string) bool {
	key := func(d string) string {
		d = strings.ToLower(strings.TrimRight(strings.TrimSpace(d), "/"))
		return strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
	}
	return a != "" && b != "" && key(a) == key(b)
}

// callRoster: the member list that decides who gets the call's keys — the
// call's server's, wherever the app is looking.
func (a *App) callRoster() *rosterClient {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link != nil {
		return a.link.roster
	}
	return a.roster
}

// callIdentity: your name on the call's server, and that server.
func (a *App) callIdentity() (username, domain string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link != nil {
		return a.link.username, a.link.domain
	}
	return a.username, a.domain
}

// voiceDomain: the server the call's connection goes to.
func (a *App) voiceDomain() string {
	_, d := a.callIdentity()
	return d
}

// linkAuth: the link's address and session, if rc is its member list (its
// fetches go to the call's server, not the one on screen).
func (a *App) linkAuth(rc *rosterClient) (domain, token string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link != nil && a.link.roster == rc {
		return a.link.domain, a.link.token, true
	}
	return "", "", false
}

// meIn: which name in a voice_state's keys (username → public key) is this
// account ("" if none, or the server's too old to send keys).
func (a *App) meIn(keys map[string]string) string {
	a.mu.Lock()
	var mine string
	if a.account != nil {
		mine = hex.EncodeToString(a.account.PublicKey)
	}
	a.mu.Unlock()
	if mine == "" {
		return ""
	}
	for u, k := range keys {
		if strings.EqualFold(k, mine) {
			return u
		}
	}
	return ""
}

// CallIsAway reports whether the call is on another server than the one on
// screen (its connection is the link).
func (a *App) CallIsAway() bool { return a.hasLink() }

// voiceConn: the connection the call's messages go over.
func (a *App) voiceConn() *websocket.Conn {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.link != nil {
		return a.link.ws
	}
	return a.ws
}

// writeVoice sends one of the call's messages: over the link while there
// is one, else to the server on screen.
func (a *App) writeVoice(v interface{}) error {
	msg, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	conn := a.voiceConn()
	if conn == nil {
		return fmt.Errorf("not connected")
	}
	return conn.WriteMessage(websocket.TextMessage, msg)
}

// sendMainJSON sends a message to the server on screen, wherever the call
// is (moderation: it's about that server's members).
func (a *App) sendMainJSON(v interface{}) error {
	msg, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.mu.Lock()
	conn := a.ws
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("not connected")
	}
	return conn.WriteMessage(websocket.TextMessage, msg)
}

// ── Moving away and back ──────────────────────────────────────────────────

// detachCall keeps the connection to the server on screen open as the
// link, when this app's call is on it and the app's about to open target (a
// different server). True if it did: ws is then empty, ready for target.
func (a *App) detachCall(target string) bool {
	a.voiceMu.Lock()
	inCall := a.voice != nil
	a.voiceMu.Unlock()
	if !inCall {
		return false
	}
	a.mu.Lock()
	ok := a.ws != nil && a.link == nil && !sameServer(a.domain, target)
	a.mu.Unlock()
	if !ok {
		return false
	}
	// The member list first, so there's no moment where the call's keys
	// would be checked against an empty one.
	rc := newRosterClient(a)
	rc.copyFrom(a.roster)

	a.mu.Lock()
	if a.ws == nil || a.link != nil {
		a.mu.Unlock()
		return false
	}
	l := &callLink{domain: a.domain, token: a.token, username: a.username, fingerprint: a.fingerprint,
		encPresence: encPresence.Load(), ws: a.ws, roster: rc,
		// What it's shown so far: the link adds to it while away.
		users: a.shown.users, presence: a.shown.presence, voiceState: a.shown.voiceState}
	a.shown = shownState{} // the next server's own, from its first message
	a.link = l
	// Nothing on screen until the next server's connected: requests made
	// meanwhile fail ("not connected") rather than go to the call's server.
	a.ws = nil
	a.domain, a.token, a.username, a.fingerprint = "", "", "", ""
	a.mu.Unlock()
	linkConns.Store(l.ws, true)
	a.text.end() // message keys are the server on screen's: the next one starts its own
	log.Printf("call: staying in the call on %s while another server's opened", l.domain)
	return true
}

// takeBackLink makes the link the connection to the server on screen again
// (the call's server was picked). Whatever's on screen now is closed first.
// True if there was a link for domain.
func (a *App) takeBackLink(domain string) bool {
	a.mu.Lock()
	l := a.link
	if l == nil || !sameServer(l.domain, domain) {
		a.mu.Unlock()
		return false
	}
	old := a.ws
	a.link = nil
	a.ws, a.domain, a.token, a.username, a.fingerprint = l.ws, l.domain, l.token, l.username, l.fingerprint
	users, presence, voiceState := l.users, l.presence, l.voiceState
	// On screen again: what it's said is what's shown (and kept, for the
	// next time the app moves away with the call).
	a.shown = shownState{users: users, presence: presence, voiceState: voiceState}
	a.mu.Unlock()
	linkConns.Delete(l.ws)
	encPresence.Store(l.encPresence)
	if old != nil { // the other server: there's no call on it
		linkConns.Store(old, true) // closed on purpose: not a drop
		a.writeMu.Lock()
		_ = old.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"), time.Now().Add(time.Second))
		a.writeMu.Unlock()
		old.Close()
	}
	log.Printf("call: back on %s, the call's server — using the call's connection", l.domain)
	runtime.EventsEmit(a.ctx, "server:switched", l.domain) // the page clears the other server's members first

	// What connect does for a new connection, except the socket itself
	// (its reader's been running all along) and the call's keys (it's the
	// same call).
	a.roster.copyFrom(l.roster)
	go a.roster.refresh() // anything that changed since the copy
	go a.text.begin()
	go a.laneClient().begin()
	if l.encPresence {
		a.startPresence()
	} else {
		go a.announceGame()
	}
	a.mu.Lock()
	pfpAt, profileAt := int64(0), int64(0)
	if a.account != nil {
		pfpAt, profileAt = a.account.PfpUpdatedAt, a.account.ProfileUpdatedAt
	}
	a.mu.Unlock()
	a.sendPfpInfo(pfpAt)
	a.sendProfileInfo(profileAt)
	pfpIndexStale()

	// What it said while it was off screen, so the members, their statuses
	// and the voice channels show at once.
	if users != nil {
		a.handleMessage(users)
	}
	for _, p := range presence {
		a.handleMessage(p)
	}
	if voiceState != nil {
		a.handleMessage(voiceState)
	}
	return true
}

// closeLink ends the link (the call's over, or the app's closing). leave
// tells the server we hung up, so it takes us out straight away.
func (a *App) closeLink(leave bool) {
	a.mu.Lock()
	l := a.link
	a.link = nil
	a.mu.Unlock()
	if l == nil {
		return
	}
	a.writeMu.Lock()
	if leave {
		msg, _ := json.Marshal(map[string]string{"type": "leave_voice"})
		_ = l.ws.SetWriteDeadline(time.Now().Add(time.Second))
		_ = l.ws.WriteMessage(websocket.TextMessage, msg)
	}
	_ = l.ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"), time.Now().Add(time.Second))
	a.writeMu.Unlock()
	l.ws.Close()
	log.Printf("call: closed the call's connection to %s", l.domain)
}

// endAwayCall: the call on the link is over from the server's side (taken
// out, kicked, or the connection couldn't be got back). The page hears it
// as voice:removed, with why.
func (a *App) endAwayCall(why string) {
	a.stopVoiceSession()
	a.e2ee.end()
	a.closeLink(false)
	runtime.EventsEmit(a.ctx, "voice:removed", why)
}

// serverLabel: a server as people know it (your name for it, else its own,
// else its address).
func (a *App) serverLabel(domain string) string {
	a.mu.Lock()
	servers := a.servers
	a.mu.Unlock()
	for _, s := range servers {
		if sameServer(s.Domain, domain) {
			if s.CustomName != "" {
				return s.CustomName
			}
			if s.DisplayName != "" {
				return s.DisplayName
			}
		}
	}
	d := strings.TrimRight(domain, "/")
	return strings.TrimPrefix(strings.TrimPrefix(d, "https://"), "http://")
}

// ── The link's messages ───────────────────────────────────────────────────

// linkMessage handles one message from the call's server while it's off
// screen: the call's own messages, and what to show again when it's back.
func (a *App) linkMessage(l *callLink, raw []byte) {
	t := messageType(raw)
	if t == "" {
		return
	}
	switch t {
	case "users", "presence", "presence_gone":
		a.mu.Lock()
		kept := shownState{users: l.users, presence: l.presence}
		keep(&kept, t, raw)
		l.users, l.presence = kept.users, kept.presence
		a.mu.Unlock()
		return
	case "voice_e2ee":
		a.handleVoiceE2EE(raw)
		return
	case "kicked":
		a.endAwayCall("You were removed from " + a.serverLabel(l.domain) + ", so you left its call.")
		return
	}
	var msg serverMsg
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	switch msg.Type {
	case "server_updated":
		// Only its icon shows while you're on another server (the rail).
		a.linkNotices.note(l.domain, "server", msg.Changed, func([]string) { a.emitServerUpdated(l.domain, []string{"icon"}) })
	case "voice_state":
		a.mu.Lock()
		l.voiceState = raw
		a.mu.Unlock()
		a.e2ee.updateRoster(msg.Channels)
		runtime.EventsEmit(a.ctx, "call:state", voiceStateEvent{Keys: msg.Keys, Me: a.meIn(msg.Keys), Channels: msg.Channels, Reconnecting: msg.Reconnecting, MuteStates: msg.MuteStates, VideoOn: msg.VideoOn, ScreenOn: msg.ScreenOn, ScreenWindow: msg.ScreenWindow, ServerMuted: msg.ServerMuted, ServerDeafened: msg.ServerDeafened})
	case "voice_answer":
		a.handleVoiceAnswer(msg.SDP)
	case "voice_ice":
		a.handleVoiceICE(msg.Candidate, msg.SDPMid, msg.SDPMLineIndex)
	case "voice_renegotiate":
		a.handleVoiceRenegotiate(msg.SDP)
	case "voice_screen_low":
		a.setScreenLowWanted(msg.Height, msg.FPS)
	case "voice_speaking":
		runtime.EventsEmit(a.ctx, "voice:peer_speaking", voiceSpeakingEvent{BoardID: msg.BoardID, Username: msg.Username, Speaking: msg.Speaking})
	case "voice_mute_state":
		runtime.EventsEmit(a.ctx, "voice:peer_mute_state", voiceMuteStateEvent{BoardID: msg.BoardID, Username: msg.Username, Muted: msg.Muted, Deafened: msg.Deafened})
	case "voice_status_snapshot":
		runtime.EventsEmit(a.ctx, "voice:status_snapshot", voiceStatusSnapshotEvent{BoardID: msg.BoardID, Statuses: msg.Statuses})
	case "voice_screen_viewers":
		viewers := msg.Viewers
		if viewers == nil {
			viewers = []string{}
		}
		runtime.EventsEmit(a.ctx, "screen:viewers", map[string]interface{}{"board_id": msg.BoardID, "viewers": viewers})
	case "voice_removed":
		why := msg.DeniedMsg
		if why == "" {
			why = "You were taken out of the call on " + a.serverLabel(l.domain) + "."
		}
		a.endAwayCall(why)
	case "voice_move":
		go a.followMoveAway(l, msg.BoardID, msg.By)
	case "voice_moved":
		// This account joined the call from another device: hang up here.
		a.stopVoiceSession()
		a.e2ee.end()
		a.closeLink(false)
		runtime.EventsEmit(a.ctx, "voice:moved", msg.BoardID)
	case "roster_changed":
		l.roster.changed()
	}
}

// followMoveAway: a moderator moved us to another voice channel on the
// call's server while it's off screen. The server has already taken us out
// of the old one: join the new one over the link, as the page would on
// screen, and tell the page where we are now ("call:moved").
func (a *App) followMoveAway(l *callLink, board, by string) {
	mic, speaker := "", ""
	a.voiceMu.Lock()
	if s := a.voice; s != nil {
		s.namesMu.Lock()
		mic, speaker = s.micName, s.speakerName
		s.namesMu.Unlock()
	}
	a.voiceMu.Unlock()
	a.stopVoiceSession()
	a.e2ee.end()
	if board == "" { // "moved" to nowhere: disconnected from voice
		a.closeLink(false)
		runtime.EventsEmit(a.ctx, "voice:removed", "You were disconnected from the call on "+a.serverLabel(l.domain)+".")
		return
	}
	if err := a.rejoinOnLink(l, board, mic, speaker); err != nil {
		log.Printf("call: following a move on %s: %v", l.domain, err)
		a.endAwayCall("You were moved to another voice channel on " + a.serverLabel(l.domain) + ", but couldn't join it.")
		return
	}
	runtime.EventsEmit(a.ctx, "call:moved", map[string]string{
		"board_id": board, "board_name": a.linkBoardName(l, board), "by": by,
	})
}

// linkBoardName: a channel's name on the call's server (its id if it can't
// be found).
func (a *App) linkBoardName(l *callLink, board string) string {
	var rooms []Room
	if err := doJSONAt(l.domain, l.token, "GET", "/api/rooms", nil, &rooms); err != nil {
		return board
	}
	for _, r := range rooms {
		var boards []Board
		if doJSONAt(l.domain, l.token, "GET", "/api/rooms/"+url.PathEscape(r.ID)+"/boards", nil, &boards) != nil {
			continue
		}
		for _, b := range boards {
			if b.ID == board {
				return b.Name
			}
		}
	}
	return board
}

// rejoinOnLink puts this app in board's call over the link, with a fresh
// call connection. Everyone already there is in the last voice_state it sent.
func (a *App) rejoinOnLink(l *callLink, board, mic, speaker string) error {
	if err := a.writeVoice(map[string]interface{}{"type": "join_voice", "board_id": board,
		"muted": a.voiceMuted.Load(), "deafened": a.voiceDeafened.Load()}); err != nil {
		return err
	}
	var others []string
	a.mu.Lock()
	vs, me := l.voiceState, l.username
	a.mu.Unlock()
	if vs != nil {
		var v struct {
			Channels map[string][]string `json:"channels"`
		}
		if json.Unmarshal(vs, &v) == nil {
			for _, u := range v.Channels[board] {
				if u != me {
					others = append(others, u)
				}
			}
		}
	}
	return a.startVoiceSession(board, mic, speaker, others, "rejoining on the call's server")
}

// linkDropped: the link's connection ended without the app closing it (the
// network went, the server restarted). The server keeps the call for us for
// a little while: reopen the connection with the same session and rejoin
// the call, else hang up.
func (a *App) linkDropped(l *callLink) {
	board, mic, speaker := "", "", ""
	a.voiceMu.Lock()
	if s := a.voice; s != nil {
		board = s.boardID
		s.namesMu.Lock()
		mic, speaker = s.micName, s.speakerName
		s.namesMu.Unlock()
	}
	a.voiceMu.Unlock()
	if board == "" {
		a.closeLink(false)
		return
	}
	log.Printf("call: the connection to %s (the call's server) dropped — getting it back", l.domain)
	for _, wait := range linkRetryWaits {
		time.Sleep(wait)
		// Hanging up closes the link, so it's only still l while the call's
		// still wanted.
		a.mu.Lock()
		still := a.link == l
		a.mu.Unlock()
		if !still {
			return
		}
		conn, first, err := a.redialLink(l)
		if err != nil {
			log.Printf("call: %s: %v", l.domain, err)
			continue
		}
		a.mu.Lock()
		if a.link != l {
			a.mu.Unlock()
			conn.Close()
			return
		}
		l.ws = conn
		a.mu.Unlock()
		linkConns.Store(conn, true)
		a.linkMessage(l, first)
		go a.wsReader(conn)
		if err := a.rejoinOnLink(l, board, mic, speaker); err != nil {
			log.Printf("call: rejoining on %s: %v", l.domain, err)
			a.endAwayCall("Couldn't rejoin the call on " + a.serverLabel(l.domain) + ".")
			return
		}
		log.Printf("call: back in the call on %s", l.domain)
		return
	}
	a.endAwayCall("Lost the connection to " + a.serverLabel(l.domain) + ", so you left its call.")
}

// redialLink opens the link's connection again with its session. The
// server sends the member list first; a session it doesn't know gets the
// socket closed without a word.
func (a *App) redialLink(l *callLink) (*websocket.Conn, []byte, error) {
	ctx, cancel := netAwareContext(12 * time.Second)
	defer cancel()
	status := a.currentPresence()
	if l.encPresence {
		status = "online"
	}
	wsURL := httpToWS(normaliseHTTP(l.domain)) + "/ws?token=" + l.token + "&status=" + url.QueryEscape(status)
	conn, _, err := wsDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("websocket failed: %w", err)
	}
	watchConnection(conn)
	_, first, err := conn.ReadMessage()
	if err != nil {
		conn.Close()
		return nil, nil, errors.New("the server didn't take the session back")
	}
	return conn, first, nil
}

// probeLink checks the link after a network change, as probeConnection
// does the server on screen (netwatch.go).
func (a *App) probeLink() {
	conn := func() *websocket.Conn {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.link == nil {
			return nil
		}
		return a.link.ws
	}()
	if conn == nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(wsProbeWait))
	if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(2*time.Second)); err != nil {
		conn.Close()
	}
}

// doJSONAt is doJSON (textcrypt.go) against a given server and session.
func doJSONAt(domain, token, method, path string, body, out interface{}) error {
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, normaliseHTTP(domain)+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Session-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok {
			return &httpError{resp.StatusCode, msg}
		}
		return &httpError{resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
