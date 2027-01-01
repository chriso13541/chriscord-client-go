package main

// SavedServer is the on-disk record for one host we've joined. Identity now
// lives at the account level (see account.go), not here — every host uses
// whichever account is currently unlocked, so this just tracks connection
// details: the join key, a display name, and the username we last joined as.
type SavedServer struct {
	Domain       string `json:"domain"`
	ServerKey    string `json:"server_key"`
	DisplayName  string `json:"display_name"`
	LastUsername string `json:"last_username"`
	// CustomName is a name you gave the server yourself (Edit on the server
	// list). It's shown instead of the server's own name and survives
	// reconnects, which refresh DisplayName from the server.
	CustomName   string `json:"custom_name,omitempty"`
}

// ServerTheme is a server's own theme, set in its admin panel (Theme).
// Base/Accent are "#rrggbb" or "" for the default.
type ServerTheme struct {
	Base        string `json:"base"`
	Accent      string `json:"accent"`
	Blur        int    `json:"blur"` // 0–100 (%)
	Dim         int    `json:"dim"`  // 0–90 (%)
	BgUpdatedAt int64  `json:"bg_updated_at"`
}

type ServerInfo struct {
	Name            string `json:"name"`
	RequiresKey     bool   `json:"requires_key"`
	Description     string `json:"description"`
	BannerUpdatedAt int64  `json:"banner_updated_at"` // 0 = no banner
	IconUpdatedAt   int64  `json:"icon_updated_at"`   // 0 = no icon (coloured letter)
	Theme           *ServerTheme `json:"theme"`       // nil = the server uses the default look
	Owner           string `json:"owner"`             // crowned member, "" if none
	MaxUploadMB     *uint64 `json:"max_upload_mb"`    // largest file it takes (0: no limit; nil: an older server that doesn't say)
	PQSigs          bool   `json:"pq_sigs"`           // it carries ML-DSA signatures (pqsign.go)
	RequireJoinV2   bool   `json:"require_join_v2"`   // it refuses the old sign-in: its member list should be quantum-safe only (roster.go: opPQOnly)
	Build           *ServerBuild `json:"build,omitempty"` // which program and commit it runs (nil: an older server that doesn't say)
}

// ServerBuild is what a server says it was built from (chriscord-server
// build_info.rs). CheckServerBuild (servermanage.go) checks the commit.
type ServerBuild struct {
	Name       string `json:"name"`        // "chriscord-server"
	Version    string `json:"version"`     // its Cargo.toml version
	Commit     string `json:"commit"`      // full git hash, "" if built outside git
	CommitDate string `json:"commit_date"` // RFC 3339
	Modified   bool   `json:"modified"`    // built with uncommitted changes
	Repository string `json:"repository"`  // where it says it comes from
}

type ChallengeResponse struct {
	Nonce string `json:"nonce"`
}

type JoinResponse struct {
	Token       string `json:"token"`
	Username    string `json:"username"`
	Fingerprint string `json:"fingerprint"`
	// The server takes statuses as encrypted blobs (presence.go).
	EncryptedPresence bool `json:"encrypted_presence"`
	// Joined, but nobody's put you on the signed member list yet: the server
	// says nothing about who or what is there until they do. Roster is the
	// list's id, to join it with a signed invite (roster_app.go).
	Waiting bool   `json:"waiting"`
	Roster  string `json:"roster"`
}

// AccountView is what's safe to expose to the frontend for the active
// account — never the public key, and nothing from identity.json.
type AccountView struct {
	Username    string `json:"username"`
	Fingerprint string `json:"fingerprint"`
	HasAvatar   bool   `json:"has_avatar"`
	// Set only by ImportAccount: whether the key carried the app's
	// appearance settings (theme, wallpaper…), so the UI can say so.
	ImportedSettings bool `json:"imported_settings,omitempty"`
}

// AccountSummary describes a locally saved account without unlocking it.
// account.json is stored in plaintext (it's just a display name), so this
// is available before any passphrase is entered — enough to list accounts
// for a future switcher.
type AccountSummary struct {
	Slug      string `json:"slug"`
	Username  string `json:"username"`
	HasAvatar bool   `json:"has_avatar"`
	// Hint tells it from another account here with the same username: the
	// servers it's on, and the start of its key. "" when none has.
	Hint string `json:"hint"`
}

type Room struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"is_private"`
	RoomType  string `json:"room_type"` // "text" or "voice"
}

type Board struct {
	ID        string `json:"id"`
	RoomID    string `json:"room_id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"is_private"` // limited to certain roles: shown with a lock
}

// Attachment is a single file attached to a message.
type Attachment struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	// Spoiler: shown blurred until clicked. omitempty, so servers from
	// before spoilers just see an ordinary attachment.
	Spoiler bool `json:"spoiler,omitempty"`
	// Missing: set by this app for an imported attachment the export
	// didn't have (filecrypt.go) — shown as "not found", nothing to load.
	Missing bool `json:"missing,omitempty"`
	// Width, Height: a picture or video's shape as shown, when the app
	// that sent it said (filecrypt.go) — the chat keeps its space with them.
	// Only ever local to this app: never sent in a plain attachment.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

type ChatMessage struct {
	ID          string       `json:"id"`
	BoardID     string       `json:"board_id"`
	Username    string       `json:"username"`
	Content     string       `json:"content"`
	Attachments []Attachment `json:"attachments"`
	Edited      bool         `json:"edited"`
	CreatedAt   string       `json:"created_at"`
	Pinned      bool         `json:"pinned"`
	Reactions   []Reaction   `json:"reactions"`
	ReplyTo     string        `json:"reply_to,omitempty"` // the message this replies to
	Reply       *ReplyPreview `json:"reply,omitempty"`    // and a preview of it
	Kind        string        `json:"kind,omitempty"`     // "join" / "leave" = "<username> joined / left the server."
	// Imported history (chriscord-import): whose it originally was,
	// "discord:<their id>". The encrypted message says the same inside.
	ImportedFrom string `json:"imported_from,omitempty"`
	// Set by this app, not the server (textcrypt.go): "" plain text, "ok"
	// decrypted, "locked" (no key yet), "error", or "forged".
	E2EE        string        `json:"e2ee,omitempty"`
	// Also set by this app: an imported message's author's name where it
	// came from (from inside the encrypted message).
	ImportedName string `json:"imported_name,omitempty"`
	// And its link's preview, as the sender's app made it (linkpreview.go).
	Preview *LinkPreview `json:"preview,omitempty"`
	// Who wrote it, as its signature and the signed member list say
	// (msgsig.go): "bot" or "plugin" for one of those; Unverified for an
	// unsigned one sent when it should have been signed.
	AuthorKind string `json:"author_kind,omitempty"`
	Unverified bool   `json:"unverified,omitempty"`
}

// ReplyPreview is what a reply shows of the message it answers.
type ReplyPreview struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Content     string `json:"content"`
	Attachments int    `json:"attachments"`
	Deleted     bool   `json:"deleted"`
	ImportedFrom string `json:"imported_from,omitempty"` // see ChatMessage
}

// Reaction is one emoji's reactions on a message, in the order that emoji
// was first used there.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Count int      `json:"count"`
	Users []string `json:"users"`
	// Reactions that came with imported history, whose names aren't known:
	// part of Count, not of Users.
	Imported int `json:"imported,omitempty"`
}

// SearchResult is a ChatMessage plus which board (and its room) it came
// from — only meaningful for server-wide search, which spans every
// channel. The embedded ChatMessage's fields are promoted into the same
// JSON object by encoding/json, matching the server's #[serde(flatten)].
type SearchResult struct {
	ChatMessage
	BoardName string `json:"board_name"`
	RoomID    string `json:"room_id"`
}

type UploadResult struct {
	URL      string `json:"url"`
	Filename string `json:"filename"`
	Mime     string `json:"mime"`
}

type LinkPreview struct {
	URL         string  `json:"url"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Image       *string `json:"image"`
	SiteName    *string `json:"site_name"`
	// "image" or "video" when the link is that media file itself ("" for
	// a page); Video is a file the page offers to play (og:video).
	Kind        string  `json:"kind,omitempty"`
	Video       *string `json:"video,omitempty"`
}
