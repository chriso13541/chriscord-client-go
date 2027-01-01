package main

// textcrypt.go — end-to-end encrypted text messages.
//
// Each channel has a key, in numbered generations. Every message is
// encrypted with the newest generation before it leaves this app; the
// server stores and forwards only ciphertext. The keys themselves never
// reach the server in the clear — it stores one sealed copy ("box") of each
// generation per member, which only that member can open.
//
//   - Your encryption key (X25519) is derived from your account's identity
//     seed, so it's the same on every device you sign in on and survives
//     exporting/importing your account. Its public half is published to the
//     server signed by your identity key, and everyone checks that signature
//     before sealing anything for it.
//   - Joining a channel (or the server): whoever's online and already has
//     the channel's keys seals every generation for you (runPending), so
//     you can read the whole history.
//   - Losing access (kicked, banned, a role or channel change): the next
//     message sent in that channel first makes a new generation, sealed only
//     for the people who still have access. What you could read before, you
//     keep; nothing after.
//   - A message whose key hasn't reached you yet shows as locked, and opens
//     by itself once someone shares the key.
//   - Quantum-safe boxes (pqcrypt.go): each box is sealed with X25519 and
//     ML-KEM-768 together, so boxes the server keeps can't be opened later
//     by a quantum computer. Your ML-KEM key is derived from your identity
//     seed like your X25519 key, and published signed together with it.
//     This app only ever seals that kind: someone whose app hasn't
//     published an ML-KEM key gets no new keys until it does (an older box
//     sealed for them would undo it for everyone — it's the same channel
//     key). Older X25519-only boxes still open, for old history only — not
//     for any generation newer than this app knew of when it first checked
//     the channel (pqsign.go: classicalAllowed) — and when the newest
//     generation reached this app in one, sending starts a new generation
//     first — that one may have been kept to open later.
//
// Who counts as a member of a channel comes from the server (its roles and
// channel access). A dishonest server could add someone to that list — the
// same limit as voice. Signed membership (with the central account system)
// is what closes that; everything here keys on identity keys, not names,
// so that slots in without changing the stored data.
//
// Around the messages themselves (each in its own file):
//   - attachments are encrypted before upload, with their keys inside the
//     encrypted message (filecrypt.go);
//   - link previews are made by the sender's app and travel inside the
//     encrypted message, so the server never sees the link (linkpreview.go);
//   - search runs on this computer, over a local encrypted copy of the
//     history (search.go, history.go).
// Still visible to the server: who sends when, in which channel, how big
// messages and files are (files are padded), and who's in which channel.

import (
	"bytes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

const (
	textPrefix      = "e2ee:1:" // content = textPrefix + generation + ":" + base64(nonce|ciphertext)
	textRefetchGap  = 5 * time.Second
	textPendingGap  = 1500 * time.Millisecond
	textPendingTick = 60 * time.Second

	textLockedMsg   = "\U0001F512 Encrypted message — waiting for someone in this channel to share its key with you"
	textBrokenMsg   = "\U0001F512 This message couldn’t be decrypted"
	textNoKeyNotice = "couldn't encrypt the message: "
)

// textMember is someone the server says is on the server (or can see a
// channel), with their published encryption key.
type textMember struct {
	Username  string  `json:"username"`
	PublicKey string  `json:"public_key"` // identity key (Ed25519), hex
	EncKey    *string `json:"enc_key"`    // X25519, hex; nil if not published yet
	Sig       *string `json:"sig"`        // identity key's signature over it, hex
	// PQKey, PQSig: their ML-KEM-768 key (hex), and the identity key's
	// signature over it together with EncKey (encBundleMessage). nil from an
	// older app or server — no keys can be sealed for them then.
	PQKey *string `json:"pq_key,omitempty"`
	PQSig *string `json:"pq_sig,omitempty"`
	// PQID, PQIDBind, PQIDSig: their ML-DSA-65 key (base64), their identity
	// key's signature over it (hex), and its own signature over both keys
	// and the encryption keys (base64) — pqsign.go. nil from older apps.
	PQID     *string `json:"pq_id,omitempty"`
	PQIDBind *string `json:"pq_id_bind,omitempty"`
	PQIDSig  *string `json:"pq_id_sig,omitempty"`
}

type boardKeys struct {
	keys      map[int][]byte // generation → key
	// classical: generations that reached this app in a box only classical
	// crypto vouches for — X25519-only, or (on a server that carries them)
	// without its sealer's ML-DSA signature. Readable, but sending first
	// makes a new generation (sealWith).
	classical map[int]bool
	latest    int            // the newest generation (0: none yet)
	rotate    bool           // someone who had the newest one has lost access
	members   []textMember
	fetchedAt time.Time
}

type textIdentity struct {
	idHex   string
	idPriv  ed25519.PrivateKey
	encPriv [32]byte
	encPub  [32]byte
	pqDK    *mlkem.DecapsulationKey768 // ML-KEM half of the encryption key (pqcrypt.go)
	me      string
	domain  string
}

type textCrypto struct {
	app *App

	mu        sync.Mutex
	scope     string                 // domain|identity the cached keys belong to
	boards    map[string]*boardKeys  // board → its keys
	msgBoard  map[string]string      // message id → board (for edits)
	msgUser   map[string]string      // message id → author (for checking edits)
	locked    map[string]bool        // boards with messages that didn't open yet
	triedAt   map[string]time.Time   // board → when its keys were last fetched for opening
	curBoard  string                 // the board the page is showing
	boardLock map[string]*sync.Mutex // one key change per board at a time
	published string                 // scope whose key has been published
	files     map[string]*fileEntry  // stored file name → its key and details (filecrypt.go)
	msgFiles  map[string][]fileMeta  // message id → its encrypted attachments
	pendingT  *time.Timer
	historyT  *time.Timer // a coming reload of the open channel (historyChanged)
	tickStop  chan struct{}

	// The server, over HTTP (swapped out in tests).
	call func(method, path string, body, out interface{}) error
}

func newTextCrypto(a *App) *textCrypto {
	t := &textCrypto{app: a}
	t.call = a.doJSON
	t.resetLocked("")
	return t
}

func (t *textCrypto) resetLocked(scope string) {
	t.scope = scope
	t.boards = map[string]*boardKeys{}
	t.msgBoard = map[string]string{}
	t.msgUser = map[string]string{}
	t.locked = map[string]bool{}
	t.triedAt = map[string]time.Time{}
	t.boardLock = map[string]*sync.Mutex{}
	t.files = map[string]*fileEntry{}
	t.msgFiles = map[string][]fileMeta{}
	t.curBoard = ""
}

// doJSON makes one request to the server with the session token.
func (a *App) doJSON(method, path string, body, out interface{}) error {
	a.mu.Lock()
	domain, token := a.domain, a.token
	a.mu.Unlock()
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, normaliseHTTP(domain)+path, rd)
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
		json.NewDecoder(resp.Body).Decode(&e)
		if msg, ok := e["error"]; ok {
			return &httpError{resp.StatusCode, msg}
		}
		return &httpError{resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func isConflict(err error) bool {
	var h *httpError
	return errors.As(err, &h) && h.code == http.StatusConflict
}

// ── Keys ──────────────────────────────────────────────────────────────────────

// encKeyFromSeed derives the account's encryption key from its identity
// seed: the same account gets the same key everywhere.
func encKeyFromSeed(seed []byte) (priv, pub [32]byte) {
	io.ReadFull(hkdf.New(sha256.New, seed, nil, []byte("chriscord-e2ee-v1/x25519")), priv[:])
	p, _ := curve25519.X25519(priv[:], curve25519.Basepoint)
	copy(pub[:], p)
	return
}

// encKeyMessage is what the identity key signs to vouch for an encryption key.
func encKeyMessage(encPub []byte) []byte {
	return append([]byte("chriscord-e2ee-v1/enc-key\x00"), encPub...)
}

// identity is this account's keys, or ok=false when signed out.
func (t *textCrypto) identity() (id textIdentity, ok bool) {
	a := t.app
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.account == nil || len(a.account.PrivateKey) != ed25519.PrivateKeySize {
		return id, false
	}
	id.idPriv = a.account.PrivateKey
	id.idHex = hex.EncodeToString(a.account.PublicKey)
	id.encPriv, id.encPub = encKeyFromSeed(a.account.PrivateKey.Seed())
	dk, err := pqKeyFromSeed(a.account.PrivateKey.Seed())
	if err != nil {
		return id, false
	}
	id.pqDK = dk
	id.me, id.domain = a.username, a.domain
	return id, true
}

// memberEncKey checks a member's published encryption key against their
// identity key, and returns it.
func (t *textCrypto) memberEncKey(m textMember, domain string) ([32]byte, bool) {
	var enc [32]byte
	if m.EncKey == nil || m.Sig == nil {
		return enc, false
	}
	id, err1 := hex.DecodeString(m.PublicKey)
	e, err2 := hex.DecodeString(*m.EncKey)
	sig, err3 := hex.DecodeString(*m.Sig)
	if err1 != nil || err2 != nil || err3 != nil || len(id) != ed25519.PublicKeySize || len(e) != 32 ||
		!ed25519.Verify(id, encKeyMessage(e), sig) {
		return enc, false
	}
	if m.Username != "" && !pinIdentity(domain, m.Username, strings.ToLower(m.PublicKey)) {
		log.Printf("e2ee: WARNING: %s's identity key is different from the one seen before", m.Username)
	}
	copy(enc[:], e)
	return enc, true
}

// memberPQKey is memberEncKey plus the member's ML-KEM key, checked against
// their identity key together with the X25519 one. ok is false if they
// haven't published one (an older app) or it isn't signed properly — no
// key may be sealed for them then.
func (t *textCrypto) memberPQKey(m textMember, domain string) ([32]byte, *mlkem.EncapsulationKey768, bool) {
	enc, ok := t.memberEncKey(m, domain)
	if !ok || m.PQKey == nil || m.PQSig == nil {
		return enc, nil, false
	}
	id, err1 := hex.DecodeString(m.PublicKey)
	ek, err2 := hex.DecodeString(*m.PQKey)
	sig, err3 := hex.DecodeString(*m.PQSig)
	if err1 != nil || err2 != nil || err3 != nil || len(id) != ed25519.PublicKeySize ||
		len(ek) != mlkem.EncapsulationKeySize768 || !ed25519.Verify(id, encBundleMessage(enc[:], ek), sig) {
		return enc, nil, false
	}
	// The quantum-safe signature over the same keys (pqsign.go): required
	// once this account's ML-DSA key is pinned.
	if !pqCheckMember(strings.ToLower(m.PublicKey), m.PQID, m.PQIDBind, m.PQIDSig, enc[:], ek) {
		return enc, nil, false
	}
	k, err := mlkem.NewEncapsulationKey768(ek)
	if err != nil {
		return enc, nil, false
	}
	return enc, k, true
}

// boxContext is what a channel-key box is bound to: the channel, the
// generation and both people (identity and X25519 keys).
func boxContext(version string, board string, gen int, senderID, recipientID string, senderEnc, recipientEnc [32]byte) []byte {
	var info bytes.Buffer
	fmt.Fprintf(&info, "chriscord-e2ee-%s/channel-key\x00%s\x00%d\x00%s\x00%s\x00", version, board, gen,
		strings.ToLower(senderID), strings.ToLower(recipientID))
	info.Write(senderEnc[:])
	info.Write(recipientEnc[:])
	return info.Bytes()
}

// boxCipher is the one-off cipher of an older, X25519-only box: X25519
// between the two people's encryption keys, through HKDF bound to
// boxContext. Only opened now, never made.
func boxCipher(myPriv, peerPub [32]byte, board string, gen int, senderID, recipientID string, senderEnc, recipientEnc [32]byte) (cipher.AEAD, error) {
	shared, err := curve25519.X25519(myPriv[:], peerPub[:])
	if err != nil {
		return nil, err
	}
	info := boxContext("v1", board, gen, senderID, recipientID, senderEnc, recipientEnc)
	k := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(hkdf.New(sha256.New, shared, nil, info), k); err != nil {
		return nil, err
	}
	return chacha20poly1305.New(k)
}

// sealBox seals a channel key for one member: hybrid X25519 + ML-KEM-768
// (pqcrypt.go). The X25519 half, between this account's key and theirs, is
// what shows them it came from this account.
func sealBox(id textIdentity, recipientID string, recipientEnc [32]byte, recipientEK *mlkem.EncapsulationKey768, board string, gen int, key []byte) (string, error) {
	dh, err := curve25519.X25519(id.encPriv[:], recipientEnc[:])
	if err != nil {
		return "", err
	}
	defer clear(dh)
	blob, err := pqSeal(dh, recipientEK, boxContext("v2", board, gen, id.idHex, recipientID, id.encPub, recipientEnc), key)
	if err != nil {
		return "", err
	}
	return pqBoxPrefix + base64.StdEncoding.EncodeToString(blob), nil
}

// openBox opens a channel key sealed for this account. classical is true
// for an older X25519-only box: its key may have been kept by whoever
// stored it, to open with a quantum computer later.
func openBox(id textIdentity, senderID string, senderEnc [32]byte, board string, gen int, box string) (key []byte, classical bool, err error) {
	if b64, ok := strings.CutPrefix(box, pqBoxPrefix); ok {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, false, err
		}
		dh, err := curve25519.X25519(id.encPriv[:], senderEnc[:])
		if err != nil {
			return nil, false, err
		}
		defer clear(dh)
		key, err = pqOpen(dh, id.pqDK, boxContext("v2", board, gen, senderID, id.idHex, senderEnc, id.encPub), raw)
		if err == nil && len(key) != chacha20poly1305.KeySize {
			err = errors.New("wrong key size")
		}
		return key, false, err
	}
	raw, err := base64.StdEncoding.DecodeString(box)
	if err != nil {
		return nil, true, err
	}
	c, err := boxCipher(id.encPriv, senderEnc, board, gen, senderID, id.idHex, senderEnc, id.encPub)
	if err != nil {
		return nil, true, err
	}
	if len(raw) < c.NonceSize() {
		return nil, true, errors.New("short box")
	}
	key, err = c.Open(nil, raw[:c.NonceSize()], raw[c.NonceSize():], nil)
	if err == nil && len(key) != chacha20poly1305.KeySize {
		err = errors.New("wrong key size")
	}
	return key, true, err
}

// ── Messages ──────────────────────────────────────────────────────────────────

// textPlain is what's inside an encrypted message: who wrote it (so the
// server can't pass one person's message off as another's), the text, and
// its encrypted attachments — where each is, what it really is, and its key
// (filecrypt.go).
type textPlain struct {
	U string      `json:"u"`
	T string      `json:"t"`
	A []fileMeta  `json:"a,omitempty"`
	I *textImport `json:"i,omitempty"`
	// RH: the signed member list's head as the sender saw it (roster.go),
	// so apps shown different lists notice.
	RH string `json:"rh,omitempty"`
	// L: its link's preview, made by the sender's app (linkpreview.go).
	L *textLinkPreview `json:"l,omitempty"`
	// K, S: the writer's identity key and signature (msgsig.go).
	K string `json:"k,omitempty"`
	S string `json:"s,omitempty"`
}

// textImport marks a message brought over from elsewhere by chriscord-import:
// where from, and who wrote it there. Such a message is checked against the
// message's imported_from instead of its username — the username changes
// when a member claims that person, the original author doesn't.
type textImport struct {
	S  string `json:"s"`  // "discord"
	ID string `json:"id"` // their id there
	N  string `json:"n"`  // their name there
}

func textAAD(board string, gen int) []byte {
	return []byte(fmt.Sprintf("chriscord-e2ee-v1/msg\x00%s\x00%d", board, gen))
}

func sealText(key []byte, board string, gen int, author, text string) (string, error) {
	return sealPlain(key, board, gen, textPlain{U: author, T: text})
}

func sealPlain(key []byte, board string, gen int, p textPlain) (string, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", err
	}
	pt, _ := json.Marshal(p)
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(pt)+aead.Overhead())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := aead.Seal(nonce, nonce, pt, textAAD(board, gen))
	return textPrefix + strconv.Itoa(gen) + ":" + base64.StdEncoding.EncodeToString(ct), nil
}

// parseText splits an encrypted message's content; ok is false for a
// plain (unencrypted) one.
func parseText(content string) (gen int, blob []byte, ok bool) {
	rest, found := strings.CutPrefix(content, textPrefix)
	if !found {
		return 0, nil, false
	}
	g, b64, found := strings.Cut(rest, ":")
	if !found {
		return 0, nil, false
	}
	gen, err := strconv.Atoi(g)
	if err != nil || gen < 1 {
		return 0, nil, false
	}
	blob, err = base64.StdEncoding.DecodeString(b64)
	return gen, blob, err == nil
}

func openText(key []byte, board string, gen int, blob []byte) (textPlain, error) {
	var p textPlain
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return p, err
	}
	if len(blob) < aead.NonceSize() {
		return p, errors.New("short message")
	}
	pt, err := aead.Open(nil, blob[:aead.NonceSize()], blob[aead.NonceSize():], textAAD(board, gen))
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(pt, &p)
}

// ── Talking to the server ─────────────────────────────────────────────────────

type keysResp struct {
	Latest int  `json:"latest"`
	Rotate bool `json:"rotate"`
	Boxes  []struct {
		Generation int        `json:"generation"`
		Box        string     `json:"box"`
		PQ         string     `json:"pq"` // the sealer's ML-DSA signature (pqsign.go)
		Sender     textMember `json:"sender"`
	} `json:"boxes"`
	Members []textMember `json:"members"`
}

// begin starts over for a newly connected server (keys are per server and
// account), publishes this account's encryption key, and looks for anyone
// waiting on keys this app can share.
func (t *textCrypto) begin() {
	id, ok := t.identity()
	if !ok {
		return
	}
	scope := id.domain + "|" + id.idHex
	t.mu.Lock()
	if t.scope != scope {
		t.resetLocked(scope)
	}
	if t.tickStop != nil {
		close(t.tickStop)
	}
	stop := make(chan struct{})
	t.tickStop = stop
	t.mu.Unlock()
	go func() {
		t.ensurePublished()
		t.runPending()
		tick := time.NewTicker(textPendingTick)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				t.runPending()
			}
		}
	}()
}

// publishOnly: on a server that hasn't approved this account yet. Its key
// goes up, so there's one to send channel keys to; nothing else is asked.
func (t *textCrypto) publishOnly() {
	id, ok := t.identity()
	if !ok {
		return
	}
	t.end()
	t.mu.Lock()
	if scope := id.domain + "|" + id.idHex; t.scope != scope {
		t.resetLocked(scope)
	}
	t.mu.Unlock()
	t.ensurePublished()
}

// end stops the background key sharing (leaving the server).
func (t *textCrypto) end() {
	t.mu.Lock()
	if t.tickStop != nil {
		close(t.tickStop)
		t.tickStop = nil
	}
	if t.pendingT != nil {
		t.pendingT.Stop()
	}
	t.mu.Unlock()
}

// ensurePublished puts this account's encryption key on the server (once
// per connection's scope; the server ignores a key it already has).
func (t *textCrypto) ensurePublished() {
	id, ok := t.identity()
	if !ok {
		return
	}
	scope := id.domain + "|" + id.idHex
	t.mu.Lock()
	done := t.published == scope
	t.mu.Unlock()
	if done {
		return
	}
	sig := ed25519.Sign(id.idPriv, encKeyMessage(id.encPub[:]))
	ek := id.pqDK.EncapsulationKey().Bytes()
	pqSig := ed25519.Sign(id.idPriv, encBundleMessage(id.encPub[:], ek))
	body := map[string]string{
		"enc_key": hex.EncodeToString(id.encPub[:]), "sig": hex.EncodeToString(sig),
		"pq_key": hex.EncodeToString(ek), "pq_sig": hex.EncodeToString(pqSig),
	}
	// And the ML-DSA key vouching for them (pqsign.go).
	if f, err := pqIdentityFields(id.idPriv, id.encPub[:], ek); err == nil {
		for k, v := range f {
			body[k] = v
		}
	}
	err := t.call("PUT", "/api/e2ee/enc-key", body, nil)
	if err != nil {
		log.Printf("e2ee: publishing this account's encryption key: %v", err)
		return
	}
	t.mu.Lock()
	t.published = scope
	t.mu.Unlock()
}

// fetch gets a board's keys from the server — opening every generation
// sealed for this account — plus who can see it and whether it needs a new
// generation.
func (t *textCrypto) fetch(board string) (*boardKeys, error) {
	id, ok := t.identity()
	if !ok {
		return nil, errors.New("not signed in")
	}
	var r keysResp
	if err := t.call("GET", "/api/boards/"+url.PathEscape(board)+"/keys", nil, &r); err != nil {
		return nil, err
	}
	bk := &boardKeys{keys: map[int][]byte{}, classical: map[int]bool{}, latest: r.Latest, rotate: r.Rotate, members: r.Members, fetchedAt: time.Now()}
	for _, b := range r.Boxes {
		senderEnc, ok := t.memberEncKey(b.Sender, id.domain)
		if !ok {
			log.Printf("e2ee: a key for %s from %s isn't signed properly — ignored", board, b.Sender.PublicKey)
			continue
		}
		// The sealer's ML-DSA signature (pqsign.go): a bad one means
		// someone else made this box; none (an older app, an older box)
		// leaves it readable but not to send with.
		sender := strings.ToLower(b.Sender.PublicKey)
		t.memberPQKey(b.Sender, id.domain) // pins their ML-DSA key, if they've published one
		pqOK := false
		if b.PQ != "" {
			if pk, pinned := pqIdentityOf(sender); pinned {
				if pqOK = pqVerify64(pk, boxSigMessage(board, b.Generation, sender, id.idHex, b.Box), b.PQ); !pqOK {
					log.Printf("e2ee: a key for %s (generation %d) has a bad quantum-safe signature — ignored", board, b.Generation)
					continue
				}
			}
		}
		// An X25519-only box: only for old history (pqsign.go).
		if !strings.HasPrefix(b.Box, pqBoxPrefix) && !classicalAllowed(id.domain, board, r.Latest, b.Generation) {
			log.Printf("e2ee: an X25519-only key for %s (generation %d) is newer than any app makes them — refused", board, b.Generation)
			continue
		}
		key, classical, err := openBox(id, b.Sender.PublicKey, senderEnc, board, b.Generation, b.Box)
		if err != nil {
			log.Printf("e2ee: a key for %s (generation %d) didn't open: %v", board, b.Generation, err)
			continue
		}
		bk.keys[b.Generation] = key
		if classical || (!pqOK && sender != id.idHex && serverPQSigs.Load()) {
			bk.classical[b.Generation] = true
		}
	}
	t.mu.Lock()
	if old := t.boards[board]; old != nil {
		for g, k := range old.keys { // keep what's already open (e.g. made here)
			if bk.keys[g] == nil {
				bk.keys[g] = k
				if old.classical[g] {
					bk.classical[g] = true
				}
			}
		}
	}
	t.boards[board] = bk
	t.mu.Unlock()
	return bk, nil
}

func (t *textCrypto) key(board string, gen int) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if bk := t.boards[board]; bk != nil {
		return bk.keys[gen]
	}
	return nil
}

func (t *textCrypto) lockFor(board string) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.boardLock[board]
	if l == nil {
		l = &sync.Mutex{}
		t.boardLock[board] = l
	}
	return l
}

// newGeneration makes the board's next key and seals it for everyone who
// can see the board (this account included).
func (t *textCrypto) newGeneration(board string, bk *boardKeys) error {
	id, ok := t.identity()
	if !ok {
		return errors.New("not signed in")
	}
	gen := bk.latest + 1
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return err
	}
	boxes := []map[string]string{}
	haveSelf := false
	for _, m := range bk.members {
		if !t.app.rosterAllows(m.PublicKey, board) {
			continue // the signed member list doesn't let them read it (roster_app.go)
		}
		enc, ek, ok := t.memberPQKey(m, id.domain)
		if !ok {
			// Not on an app with quantum-safe keys yet: they get it once
			// they are (runPending). Never an X25519-only box — that would
			// let whoever keeps it open this channel key later.
			continue
		}
		box, err := sealBox(id, m.PublicKey, enc, ek, board, gen, key)
		if err != nil {
			continue
		}
		haveSelf = haveSelf || strings.EqualFold(m.PublicKey, id.idHex)
		rcpt := strings.ToLower(m.PublicKey)
		boxes = append(boxes, map[string]string{"recipient": rcpt, "box": box,
			"pq": pqSign64(id.idPriv, boxSigMessage(board, gen, id.idHex, rcpt, box))})
	}
	if !haveSelf {
		box, err := sealBox(id, id.idHex, id.encPub, id.pqDK.EncapsulationKey(), board, gen, key)
		if err != nil {
			return err
		}
		boxes = append(boxes, map[string]string{"recipient": id.idHex, "box": box,
			"pq": pqSign64(id.idPriv, boxSigMessage(board, gen, id.idHex, id.idHex, box))})
	}
	if err := t.call("POST", "/api/boards/"+url.PathEscape(board)+"/keys", map[string]interface{}{
		"generation": gen, "boxes": boxes,
	}, nil); err != nil {
		return err
	}
	t.mu.Lock()
	if cur := t.boards[board]; cur != nil {
		cur.keys[gen] = key
		delete(cur.classical, gen)
		cur.latest, cur.rotate = gen, false
	}
	t.mu.Unlock()
	t.app.rosterMadeNewKey(board)
	log.Printf("e2ee: new key (generation %d) for %s, for %d member(s)", gen, board, len(boxes))
	return nil
}

// seal encrypts a message's text for sending in board. Empty text stays
// empty (a files-only message).
func (t *textCrypto) seal(board, text string) (string, error) {
	return t.sealWith(board, text, nil, nil)
}

// sealWith encrypts a message's text and its encrypted attachments'
// details. Nothing at all stays empty.
func (t *textCrypto) sealWith(board, text string, files []fileMeta, preview *textLinkPreview) (string, error) {
	if text == "" && len(files) == 0 {
		return "", nil
	}
	id, ok := t.identity()
	if !ok {
		return "", errors.New("not signed in")
	}
	t.ensurePublished()
	if why := t.app.rosterWhyNoKeys(); why != "" {
		return "", errors.New(textNoKeyNotice + why)
	}
	if !t.app.rosterAllows(id.idHex, board) {
		return "", errors.New(textNoKeyNotice + "the server's signed member list doesn't (yet) say who may read this channel — " +
			"an approver has to approve it (Server info → Member list)")
	}
	l := t.lockFor(board)
	l.Lock()
	defer l.Unlock()
	for attempt := 0; ; attempt++ {
		// Fresh every time: whether someone just lost access matters here.
		bk, err := t.fetch(board)
		if err != nil {
			return "", fmt.Errorf("%s%w", textNoKeyNotice, err)
		}
		if bk.latest == 0 || bk.rotate || t.key(board, bk.latest) == nil || bk.classical[bk.latest] || t.app.rosterNeedsNewKey(board) {
			// No key yet, someone lost access, the newest key hasn't been
			// shared with this account, or it only reached it in an
			// X25519-only box (it may have been kept to open later): start
			// a new generation.
			err := t.newGeneration(board, bk)
			if isConflict(err) && attempt < 2 {
				continue // someone else just made it: use theirs
			}
			if err != nil {
				return "", fmt.Errorf("%s%w", textNoKeyNotice, err)
			}
		}
		t.mu.Lock()
		gen := t.boards[board].latest
		key := t.boards[board].keys[gen]
		t.mu.Unlock()
		p := textPlain{U: id.me, T: text, A: files, RH: t.app.rosterHead(), L: preview}
		signPlain(&p, board, gen, id)
		return sealPlain(key, board, gen, p)
	}
}

// openContent decrypts one message's content for showing. state is "" for
// a plain (unencrypted) message, "ok", "locked" (no key yet), "error" or
// "forged" (it says it's from someone other than who the server says).
func (t *textCrypto) openContent(board, author, importedFrom, content string) (string, string) {
	text, state, _, _ := t.openFull(board, author, importedFrom, content)
	return text, state
}

// openFull is openContent plus the message's encrypted attachments, and
// for imported history who wrote it originally.
func (t *textCrypto) openFull(board, author, importedFrom, content string) (string, string, []fileMeta, *textImport) {
	text, state, files, imp, _, _ := t.openFullP(board, author, importedFrom, content)
	return text, state, files, imp
}

// openFullP is openFull plus the link preview the sender made (none for a
// message that isn't really theirs).
func (t *textCrypto) openFullP(board, author, importedFrom, content string) (string, string, []fileMeta, *textImport, *textLinkPreview, msgWriter) {
	gen, blob, ok := parseText(content)
	if !ok {
		return content, "", nil, nil, nil, msgWriter{}
	}
	key := t.key(board, gen)
	if key == nil {
		t.mu.Lock()
		// Ask the server again — at most every few seconds, unless it's a
		// generation newer than any seen yet (someone just started one).
		newer := t.boards[board] == nil || gen > t.boards[board].latest
		try := newer || time.Since(t.triedAt[board]) > textRefetchGap
		if try {
			t.triedAt[board] = time.Now()
		}
		t.mu.Unlock()
		if try {
			if _, err := t.fetch(board); err != nil {
				log.Printf("e2ee: fetching keys for %s: %v", board, err)
			}
			key = t.key(board, gen)
		}
	}
	if key == nil {
		t.mu.Lock()
		t.locked[board] = true
		t.mu.Unlock()
		return textLockedMsg, "locked", nil, nil, nil, msgWriter{}
	}
	p, err := openText(key, board, gen, blob)
	if err != nil {
		return textBrokenMsg, "error", nil, nil, nil, msgWriter{}
	}
	if p.I != nil {
		// Imported: it has to be shown as that same person's (whoever
		// has claimed them since).
		if !strings.EqualFold(importedFrom, p.I.S+":"+p.I.ID) {
			return fmt.Sprintf("⚠ Imported as %s's, but not shown as theirs: %s", p.I.N, p.T), "forged", p.A, p.I, nil, msgWriter{}
		}
		return p.T, "ok", p.A, p.I, p.L, msgWriter{}
	}
	if author != "" && p.U != author {
		return fmt.Sprintf("⚠ Written by %s, not %s: %s", p.U, author, p.T), "forged", p.A, nil, nil, msgWriter{}
	}
	w, why := t.checkWriter(board, gen, p)
	if why != "" {
		return fmt.Sprintf("⚠ Claims to be from %s, but %s: %s", p.U, why, p.T), "forged", p.A, nil, nil, w
	}
	w.Head = p.RH
	return p.T, "ok", p.A, nil, p.L, w
}

// open decrypts a message (and the preview of the one it replies to) in place.
func (t *textCrypto) open(m *ChatMessage) {
	if m == nil {
		return
	}
	t.mu.Lock()
	if m.ID != "" {
		t.msgBoard[m.ID] = m.BoardID
		t.msgUser[m.ID] = m.Username
	}
	scope := t.scope // the server whose keys open it (for rosterNoteHead)
	t.mu.Unlock()
	var files []fileMeta
	var imp *textImport
	var lp *textLinkPreview
	var w msgWriter
	m.Content, m.E2EE, files, imp, lp, w = t.openFullP(m.BoardID, m.Username, m.ImportedFrom, m.Content)
	m.Preview = lp.asLinkPreview()
	m.AuthorKind = w.Kind
	// The list the writer saw: only for a message that checked out (a
	// forged one could otherwise make anyone look forked), and only here —
	// with its time — not for replies' previews, edits or presence, which
	// can carry the head of a list that has since been started over.
	if m.E2EE == "ok" && !w.Unsigned {
		t.app.rosterNoteHead(m.Username, w.Head, m.CreatedAt, scope)
	}
	// Unsigned, but sent since this server's signed member list started (so
	// by an app that signs): someone with the channel's key wrote it as them.
	if w.Unsigned && m.E2EE == "ok" && t.app.rosterSignedSince(m.CreatedAt) {
		m.Unverified = true
	}
	if imp != nil {
		m.ImportedName = imp.N
	}
	m.Attachments = t.showAttachments(m.ID, m.Attachments, m.E2EE, files)
	if m.Reply != nil {
		m.Reply.Content, _ = t.openContent(m.BoardID, m.Reply.Username, m.Reply.ImportedFrom, m.Reply.Content)
		// The start of it, as the server used to send (it can't shorten an
		// encrypted one without breaking it).
		if r := []rune(m.Reply.Content); len(r) > 200 {
			m.Reply.Content = string(r[:200])
		}
	}
}

func (t *textCrypto) openAll(ms []ChatMessage) {
	for i := range ms {
		t.open(&ms[i])
	}
}

// openEdit decrypts an edited message's new content.
func (t *textCrypto) openEdit(id, board, content string) (string, string) {
	t.mu.Lock()
	author := t.msgUser[id]
	t.mu.Unlock()
	text, state, files, _ := t.openFull(board, author, "", content)
	if state == "ok" || state == "forged" {
		t.showAttachments(id, nil, state, files) // keep what an edit carries over
	}
	return text, state
}

// boardOf is the board a message is in, as far as this app knows.
func (t *textCrypto) boardOf(msgID string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if b, ok := t.msgBoard[msgID]; ok {
		return b
	}
	return t.curBoard
}

// historyChanged: the server says messages changed under the page —
// imported history arrived, or an imported person was claimed. If that's
// the channel on screen, it's loaded again once things settle (an import
// sends this after every batch).
func (t *textCrypto) historyChanged(board string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.curBoard == "" || (board != "" && board != t.curBoard) {
		return
	}
	if t.historyT != nil {
		t.historyT.Stop()
	}
	t.historyT = time.AfterFunc(2*time.Second, func() {
		if cur := t.current(); cur != "" {
			_ = t.app.SubscribeBoard(cur)
		}
	})
}

// current is the board the page is showing.
func (t *textCrypto) current() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.curBoard
}

func (t *textCrypto) setCurrent(board string) {
	t.mu.Lock()
	t.curBoard = board
	t.mu.Unlock()
}

// changed: keys moved on the server (someone published a key, a channel got
// a new generation, someone shared keys), or who can see what did.
func (t *textCrypto) changed() {
	t.mu.Lock()
	if t.pendingT != nil {
		t.pendingT.Stop()
	}
	t.pendingT = time.AfterFunc(textPendingGap, func() {
		t.runPending()
		t.retryLocked()
	})
	t.mu.Unlock()
}

// retryLocked tries again for boards with messages that didn't open; if the
// one on screen now can, the page gets its history again.
func (t *textCrypto) retryLocked() {
	t.mu.Lock()
	var boards []string
	for b := range t.locked {
		boards = append(boards, b)
	}
	cur := t.curBoard
	t.mu.Unlock()
	for _, b := range boards {
		before := 0
		t.mu.Lock()
		if bk := t.boards[b]; bk != nil {
			before = len(bk.keys)
		}
		t.mu.Unlock()
		bk, err := t.fetch(b)
		if err != nil || len(bk.keys) == before {
			continue
		}
		t.mu.Lock()
		delete(t.locked, b)
		t.mu.Unlock()
		if b == presenceKeyID {
			t.app.presenceKeysArrived() // statuses that couldn't be opened yet
			continue
		}
		if b == cur {
			_ = t.app.SubscribeBoard(b) // the server sends the history again, now readable
		}
		if t.app.ctx != nil {
			wailsruntime.EventsEmit(t.app.ctx, "chat:keys", b)
		}
	}
}

type pendingResp struct {
	Pending []struct {
		BoardID    string     `json:"board_id"`
		Generation int        `json:"generation"`
		Recipient  textMember `json:"recipient"`
	} `json:"pending"`
}

// runPending seals keys this account holds for members who can see a
// channel but don't have them yet — newcomers, or people who've just
// updated — so they can read its history.
func (t *textCrypto) runPending() {
	id, ok := t.identity()
	if !ok {
		return
	}
	var r pendingResp
	if err := t.call("GET", "/api/e2ee/pending", nil, &r); err != nil {
		if !strings.Contains(err.Error(), "network") {
			log.Printf("e2ee: checking who needs keys: %v", err)
		}
		return
	}
	fetched := map[string]bool{}
	var boxes []map[string]interface{}
	for _, p := range r.Pending {
		if !t.app.rosterAllows(p.Recipient.PublicKey, p.BoardID) {
			continue // the signed member list doesn't let them read it (roster_app.go)
		}
		enc, ek, ok := t.memberPQKey(p.Recipient, id.domain)
		if !ok {
			continue // no quantum-safe key from them yet (see newGeneration)
		}
		key := t.key(p.BoardID, p.Generation)
		if key == nil && !fetched[p.BoardID] {
			fetched[p.BoardID] = true
			t.fetch(p.BoardID)
			key = t.key(p.BoardID, p.Generation)
		}
		if key == nil {
			continue
		}
		box, err := sealBox(id, p.Recipient.PublicKey, enc, ek, p.BoardID, p.Generation, key)
		if err != nil {
			continue
		}
		rcpt := strings.ToLower(p.Recipient.PublicKey)
		boxes = append(boxes, map[string]interface{}{
			"board_id": p.BoardID, "generation": p.Generation, "recipient": rcpt, "box": box,
			"pq": pqSign64(id.idPriv, boxSigMessage(p.BoardID, p.Generation, id.idHex, rcpt, box)),
		})
	}
	if len(boxes) == 0 {
		return
	}
	if err := t.call("POST", "/api/e2ee/boxes", map[string]interface{}{"boxes": boxes}, nil); err != nil {
		log.Printf("e2ee: sharing keys: %v", err)
		return
	}
	log.Printf("e2ee: shared %d channel key(s) with members who needed them", len(boxes))
}
