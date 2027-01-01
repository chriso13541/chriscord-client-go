package main

// handle.go — usernames. An account is its key; the name on it is whatever
// its owner likes. A username puts the two together so people with the same
// name can be told apart without anyone handing out numbers:
//
//	@cascade..2345
//
// the name, and the end of their public key. Four characters, unless someone
// else on the server with the same name ends the same way: then both show
// more, until they differ (as git does with short commit ids).
//
// It's for people to read. What's relied on is the whole key. The Rust
// client works them out the same way (src/handle.rs): change them together.

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const handleDigits = 4

// Handle is someone's username, and the whole of it (name..key) to copy.
type Handle struct {
	Short string `json:"short"`
	Full  string `json:"full"`
}

// handlesOf works out everyone's username from their names and keys.
func handlesOf(keys map[string]string) map[string]Handle {
	same := map[string][]string{} // a name, whatever its capitals → its keys
	for name, key := range keys {
		n := strings.ToLower(name)
		same[n] = append(same[n], strings.ToLower(key))
	}
	out := make(map[string]Handle, len(keys))
	for name, key := range keys {
		key = strings.ToLower(key)
		if name == "" || len(key) < handleDigits {
			continue
		}
		n := handleDigits
		for _, other := range same[strings.ToLower(name)] {
			if other == key {
				continue
			}
			for n < len(key) && strings.HasSuffix(other, key[len(key)-n:]) {
				n++
			}
		}
		out[name] = Handle{Short: "@" + name + ".." + key[len(key)-n:], Full: "@" + name + ".." + key}
	}
	return out
}

// handles: the usernames of everyone on the server on screen. The server says
// what each person's key is, but the keys this app has on file for them (and
// its own) come first: a username always fits the key messages are checked
// against.
func (a *App) handles(said map[string]string) map[string]Handle {
	if len(said) == 0 {
		return map[string]Handle{} // an older server: the page shows names alone
	}
	a.mu.Lock()
	domain, me, own := a.domain, a.username, ""
	if a.account != nil {
		own = hex.EncodeToString(a.account.PublicKey)
	}
	a.mu.Unlock()
	known := pinnedIdentities(domain)
	keys := make(map[string]string, len(said))
	for name, key := range said {
		if k := known[name]; k != "" {
			key = k
		}
		if name == me && own != "" {
			key = own
		}
		keys[name] = key
	}
	return handlesOf(keys)
}

// A mention is sent as @name..<the whole key>, so it's for one person
// whatever they're called, then or later. (Apps from before this read the
// @name at its start.) The page makes and shows them: typedToMentions and
// highlightMentions in index.html.
var mentionKey = regexp.MustCompile(`(?i)(@[^@\n]{1,64}?)\.\.[0-9a-f]{64}\b`)

// withoutKeys: a message's words as they're read, for searching.
func withoutKeys(text string) string { return mentionKey.ReplaceAllString(text, "$1") }

// pinnedIdentities: every key remembered for the people on domain.
func pinnedIdentities(domain string) map[string]string {
	pinsMu.Lock()
	defer pinsMu.Unlock()
	pins := map[string]map[string]string{}
	if data, err := os.ReadFile(filepath.Join(chriscordConfigDir(), e2eePinsFile)); err == nil {
		json.Unmarshal(data, &pins)
	}
	return pins[domain]
}
