package main

// outbox.go — messages waiting on their files.
//
// Pressing Send while files are still converting or uploading doesn't make
// you wait: the message goes into the "outbox" and shows at the bottom of
// the chat with each file's progress (the page does that part), and it's
// posted as soon as its files are up. Other people see it then — the
// server only ever gets finished messages.
//
// So a message isn't lost if the upload fails, the connection drops or the
// app is closed part way, each one is also kept here, on this computer
// (<config>/outbox/<server+account>/<id>.json), until it's sent or you
// delete it. Next time you open that server it's shown again as "not sent",
// with Retry: each file is uploaded again from where it was picked, if it's
// still there (OutboxFileStatus). A pasted picture has no file of its own,
// so its bytes are kept in the outbox too (OutboxStash) until then.
//
// Files already uploaded aren't reused after a restart: an upload's key
// lives only in this app's memory until the message carrying it is sent,
// and isn't written to disk. Retrying uploads them again.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// OutboxFile is one file of a waiting message: where it is on this
// computer, and what it was when picked (to tell if it's been changed).
type OutboxFile struct {
	Path    string `json:"path"`              // as picked (or the stashed copy of a pasted one)
	Name    string `json:"name"`              // shown name
	Size    int64  `json:"size"`              // when picked
	ModTime int64  `json:"mtime"`             // unix ms, when picked
	Spoiler bool   `json:"spoiler,omitempty"` //
	Convert bool   `json:"convert,omitempty"` // a video to convert before uploading
	Stashed bool   `json:"stashed,omitempty"` // Path is our own copy (removed with the message)
}

// OutboxEntry is one waiting message.
type OutboxEntry struct {
	ID        string       `json:"id"`
	BoardID   string       `json:"board"`
	Content   string       `json:"content"`           // as sent (tokens)
	Display   string       `json:"display,omitempty"` // as typed, for showing it while it waits
	ReplyTo   string       `json:"replyTo,omitempty"`
	Files     []OutboxFile `json:"files"`
	CreatedAt int64        `json:"created"` // unix ms
}

var outboxIDOK = regexp.MustCompile(`^[a-z0-9-]{6,64}$`)

// outboxDir: this server and account's outbox ("" if not connected).
func (a *App) outboxDir() string {
	a.mu.Lock()
	domain, user := a.domain, a.username
	a.mu.Unlock()
	if domain == "" || user == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(domain) + "\x00" + user))
	return filepath.Join(chriscordConfigDir(), "outbox", hex.EncodeToString(sum[:12]))
}

// OutboxSave keeps (or updates) a waiting message.
func (a *App) OutboxSave(e OutboxEntry) error {
	dir := a.outboxDir()
	if dir == "" {
		return errors.New("not connected")
	}
	if !outboxIDOK.MatchString(e.ID) {
		return errors.New("bad outbox id")
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = time.Now().UnixMilli()
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, e.ID+".json"), b, 0600)
}

// OutboxRemove forgets a waiting message (sent, or deleted), and any
// pasted files kept for it.
func (a *App) OutboxRemove(id string) error {
	dir := a.outboxDir()
	if dir == "" || !outboxIDOK.MatchString(id) {
		return nil
	}
	p := filepath.Join(dir, id+".json")
	if b, err := os.ReadFile(p); err == nil {
		var e OutboxEntry
		if json.Unmarshal(b, &e) == nil {
			for _, f := range e.Files {
				if f.Stashed && isInside(filepath.Join(dir, "files"), f.Path) {
					os.Remove(f.Path)
					os.Remove(filepath.Dir(f.Path)) // its own folder (see OutboxStash)
				}
			}
		}
	}
	err := os.Remove(p)
	if os.IsNotExist(err) {
		err = nil
	}
	return err
}

// OutboxList: this server and account's waiting messages, oldest first.
func (a *App) OutboxList() []OutboxEntry {
	dir := a.outboxDir()
	if dir == "" {
		return nil
	}
	ents, _ := os.ReadDir(dir)
	var out []OutboxEntry
	for _, de := range ents {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, de.Name()))
		if err != nil {
			continue
		}
		var e OutboxEntry
		if json.Unmarshal(b, &e) != nil || !outboxIDOK.MatchString(e.ID) {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}

// OutboxStash keeps a pasted file's bytes (base64) in the outbox, so the
// message can be retried after a restart; returns its path there.
func (a *App) OutboxStash(name, dataBase64 string) (string, error) {
	dir := a.outboxDir()
	if dir == "" {
		return "", errors.New("not connected")
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", err
	}
	name = strings.TrimLeft(filepath.Base(strings.ReplaceAll(name, "\\", "/")), ".")
	if name == "" || name == "/" {
		name = "pasted-file"
	}
	var r [6]byte
	rand.Read(r[:])
	sub := filepath.Join(dir, "files", hex.EncodeToString(r[:]))
	if err := os.MkdirAll(sub, 0700); err != nil {
		return "", err
	}
	p := filepath.Join(sub, name) // its own folder, so it keeps its own name for the upload
	if err := os.WriteFile(p, data, 0600); err != nil {
		return "", err
	}
	return p, nil
}

// OutboxFileInfo: a file as it is now, for a waiting message.
type OutboxFileInfo struct {
	Status  string `json:"status"` // "ok", "changed" (still there, but not as it was) or "missing"
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime"`
}

// OutboxFileStatus checks a file is still where it was picked from (and
// whether it's been changed since — size or time). With size 0, it just
// reports the file's size and time (for a newly picked one).
func (a *App) OutboxFileStatus(path string, size, mtime int64) OutboxFileInfo {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return OutboxFileInfo{Status: "missing"}
	}
	info := OutboxFileInfo{Status: "ok", Size: st.Size(), ModTime: st.ModTime().UnixMilli()}
	if size > 0 && (st.Size() != size || (mtime > 0 && st.ModTime().UnixMilli() != mtime)) {
		info.Status = "changed"
	}
	return info
}

// isInside: p is in (or under) dir.
func isInside(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// OutboxUnstash removes a pasted file's kept copy (OutboxStash) that won't
// be needed: taken out of the message box before sending, or sent.
func (a *App) OutboxUnstash(path string) {
	dir := a.outboxDir()
	if dir == "" || !isInside(filepath.Join(dir, "files"), path) {
		return
	}
	os.Remove(path)
	os.Remove(filepath.Dir(path))
}
