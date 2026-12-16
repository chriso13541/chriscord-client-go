package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Saved servers belong to an account: each account keeps its own list
// (with the join keys) in its own folder, accounts/<slug>/servers.json.
// Signing in as one account never shows, joins or syncs another's servers.
//
// Before this the list was one file for the whole computer
// (chriscord_servers.json, and before that a bare file next to the exe),
// so a second account on the same install got the first one's servers —
// join keys included. That old file is split up the first time each
// account signs in (claimLegacyServers).
const (
	accountServersFile = "servers.json"
	legacyServersFile  = "chriscord_servers.json"
)

var serversMu sync.Mutex // the per-account files and the old shared one

func accountServersPath(slug string) string {
	return filepath.Join(accountsDir(), slug, accountServersFile)
}

func validSlug(slug string) bool {
	return slug != "" && slug != "." && slug != ".." && !strings.ContainsAny(slug, `/\`)
}

// loadServers reads the saved servers of the account slug (none when no
// account is signed in).
func loadServers(slug string) []SavedServer {
	if !validSlug(slug) {
		return []SavedServer{}
	}
	serversMu.Lock()
	defer serversMu.Unlock()
	data, err := os.ReadFile(accountServersPath(slug))
	if err != nil {
		return claimLegacyServers(slug)
	}
	var servers []SavedServer
	if err := json.Unmarshal(data, &servers); err != nil || servers == nil {
		return []SavedServer{}
	}
	return servers
}

// saveServers writes the saved servers of the account slug. Without an
// account it does nothing: there's nowhere a list could belong.
func saveServers(slug string, servers []SavedServer) {
	if !validSlug(slug) {
		return
	}
	serversMu.Lock()
	writeServersFile(slug, servers)
	serversMu.Unlock()
	theCloud.changed() // an online account syncs its server list (cloud.go)
}

func writeServersFile(slug string, servers []SavedServer) {
	if servers == nil {
		servers = []SavedServer{}
	}
	data, err := json.MarshalIndent(servers, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Join(accountsDir(), slug)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	// Join keys are in here: readable by you only. Written beside and
	// renamed into place, so a crash can't leave half a list.
	tmp := accountServersPath(slug) + ".tmp"
	if os.WriteFile(tmp, data, 0600) != nil {
		return
	}
	if os.Rename(tmp, accountServersPath(slug)) != nil {
		os.Remove(tmp)
	}
}

// claimLegacyServers gives the account slug its share of the old shared
// list, the first time it signs in since lists became per-account. The
// share: the servers it last joined as its own username, plus — if it's
// the only account on this computer — everything else too (it can only
// have been its own). Servers last joined by another account stay in the
// old file for that account to claim; once nothing's left, the old file
// goes. Called with serversMu held; always leaves the account a file, so
// this happens once per account.
func claimLegacyServers(slug string) []SavedServer {
	legacyPath := filepath.Join(chriscordConfigDir(), legacyServersFile)
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		// Older still: a bare file next to the exe (the working directory).
		if data, err = os.ReadFile(legacyServersFile); err == nil {
			os.Remove(legacyServersFile)
		}
	}
	var legacy []SavedServer
	if err == nil {
		json.Unmarshal(data, &legacy)
	}
	mine := []SavedServer{}
	if len(legacy) > 0 {
		username := ""
		if meta, err := readAccountMeta(filepath.Join(accountsDir(), slug)); err == nil {
			username = meta.Username
		}
		onlyAccount := len(ListAccounts()) <= 1
		var rest []SavedServer
		for _, s := range legacy {
			last := strings.TrimSpace(s.LastUsername)
			if onlyAccount || (username != "" && strings.EqualFold(last, username)) {
				mine = append(mine, s)
			} else {
				rest = append(rest, s)
			}
		}
		if len(rest) == 0 {
			os.Remove(legacyPath)
		} else if out, err := json.MarshalIndent(rest, "", "  "); err == nil {
			os.WriteFile(legacyPath, out, 0600)
		}
	}
	writeServersFile(slug, mine)
	return mine
}

func upsertServer(servers []SavedServer, s SavedServer) []SavedServer {
	for i, existing := range servers {
		if existing.Domain == s.Domain {
			servers[i] = s
			return servers
		}
	}
	return append(servers, s)
}

// renameSavedServer moves a saved server to a new address (http:// to
// https://), keeping its place and everything else about it.
func renameSavedServer(slug string, servers []SavedServer, from, to string) []SavedServer {
	for i := range servers {
		if servers[i].Domain == from {
			servers[i].Domain = to
			saveServers(slug, servers)
		}
	}
	return servers
}

func removeServer(servers []SavedServer, domain string) []SavedServer {
	out := servers[:0]
	for _, s := range servers {
		if s.Domain != domain {
			out = append(out, s)
		}
	}
	return out
}
