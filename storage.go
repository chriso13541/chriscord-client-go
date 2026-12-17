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
// Lists used to be one file for the whole computer (chriscord_servers.json,
// and before that a bare file next to the exe), which handed one account's
// servers to the next. Those aren't carried over: an account with no list
// of its own starts with an empty one, and the old files are deleted
// whenever they're seen (they held join keys).
const (
	accountServersFile = "servers.json"
	legacyServersFile  = "chriscord_servers.json"
)

var serversMu sync.Mutex // the per-account files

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
	removeLegacyServerFiles()
	data, err := os.ReadFile(accountServersPath(slug))
	if err != nil {
		writeServersFile(slug, nil) // a fresh, empty list of its own
		forgetSyncedServerBase(slug)
		return []SavedServer{}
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

// forgetSyncedServerBase: an online account's sync remembers which servers
// it had last time, and one missing now counts as removed — everywhere. A
// list that has just started empty hasn't had anything removed from it, so
// that memory is dropped: the next sync brings the synced ones back.
func forgetSyncedServerBase(slug string) {
	st, err := readCloudState(slug)
	if err != nil || st == nil || len(st.Base.Servers) == 0 {
		return
	}
	st.Base.Servers = nil
	writeCloudState(slug, st)
}

// removeLegacyServerFiles deletes the old shared server lists (and the
// marker the short-lived "servers from before" offer left in accounts).
func removeLegacyServerFiles() {
	os.Remove(filepath.Join(chriscordConfigDir(), legacyServersFile))
	os.Remove(legacyServersFile)
	for _, acc := range ListAccounts() {
		os.Remove(filepath.Join(accountsDir(), acc.Slug, "old_servers_dismissed"))
	}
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
