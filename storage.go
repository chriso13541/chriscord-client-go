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

// claimLegacyServers starts the account slug's own list, the first time it
// signs in since lists became per-account: from the old shared list, the
// servers it last joined as its own username — or, if it's the only
// account on this computer, all of them (they can only have been its own).
// The old file itself is never changed or deleted: anything not picked up
// here is offered on the server list (OldServers), for you to add to
// whichever account it belongs to. Called with serversMu held; always
// leaves the account a file, so this happens once per account.
func claimLegacyServers(slug string) []SavedServer {
	legacy := readLegacyServers()
	mine := []SavedServer{}
	if len(legacy) > 0 {
		username := ""
		if meta, err := readAccountMeta(filepath.Join(accountsDir(), slug)); err == nil {
			username = meta.Username
		}
		onlyAccount := len(ListAccounts()) <= 1
		for _, s := range legacy {
			last := strings.TrimSpace(s.LastUsername)
			if onlyAccount || (username != "" && strings.EqualFold(last, username)) {
				mine = append(mine, s)
			}
		}
	}
	writeServersFile(slug, mine)
	forgetSyncedServerBase(slug)
	return mine
}

// forgetSyncedServerBase: an online account's sync remembers which servers
// it had last time, and one missing now counts as removed — everywhere.
// The list has just moved to a new file (maybe with fewer servers in it,
// for now), so that memory is dropped: the next sync adds the synced ones
// back rather than deleting them.
func forgetSyncedServerBase(slug string) {
	st, err := readCloudState(slug)
	if err != nil || st == nil || len(st.Base.Servers) == 0 {
		return
	}
	st.Base.Servers = nil
	writeCloudState(slug, st)
}

func legacyServersPath() string { return filepath.Join(chriscordConfigDir(), legacyServersFile) }

// readLegacyServers: the old shared list (or, older still, the bare file
// next to the exe — moved to where the shared one lived).
func readLegacyServers() []SavedServer {
	data, err := os.ReadFile(legacyServersPath())
	if err != nil {
		if data, err = os.ReadFile(legacyServersFile); err != nil {
			return nil
		}
		if os.MkdirAll(chriscordConfigDir(), 0700) == nil && os.WriteFile(legacyServersPath(), data, 0600) == nil {
			os.Remove(legacyServersFile)
		}
	}
	var legacy []SavedServer
	json.Unmarshal(data, &legacy)
	return legacy
}

const oldServersDismissedFile = "old_servers_dismissed"

// dismissOldServers: this account has chosen (added its old servers, or
// said none are its). Once every account on this computer has, nothing
// needs the old shared list any more — and it holds join keys in a file
// of its own — so it's deleted.
func dismissOldServers(slug string) {
	if !validSlug(slug) {
		return
	}
	os.WriteFile(filepath.Join(accountsDir(), slug, oldServersDismissedFile), []byte("1"), 0600)
	for _, acc := range ListAccounts() {
		if _, err := os.Stat(filepath.Join(accountsDir(), acc.Slug, oldServersDismissedFile)); err != nil {
			return
		}
	}
	serversMu.Lock()
	os.Remove(legacyServersPath())
	serversMu.Unlock()
}

// oldServersFor: the servers in the old shared list that aren't in this
// account's list, unless you've said none of them are yours.
func oldServersFor(slug string, have []SavedServer) []SavedServer {
	if !validSlug(slug) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(accountsDir(), slug, oldServersDismissedFile)); err == nil {
		return nil
	}
	serversMu.Lock()
	legacy := readLegacyServers()
	serversMu.Unlock()
	in := map[string]bool{}
	for _, s := range have {
		in[serverKey(s.Domain)] = true
	}
	var out []SavedServer
	for _, s := range legacy {
		if !in[serverKey(s.Domain)] {
			in[serverKey(s.Domain)] = true
			out = append(out, s)
		}
	}
	return out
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
