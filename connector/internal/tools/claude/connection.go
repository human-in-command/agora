package claude

// The Claude Code CLI login (after a real incident: a login of the Desktop
// application was taken for a CLI login). Two separate credential worlds: this
// one only speaks of the CLI (`~/.claude/.credentials.json`); the Desktop
// application keeps its own elsewhere, which the connector never reads.
//
// The CLI daemon writes `~/.claude/daemon-auth-status.json`
// (`{"status":"auth_required","since":<ms>}`) when its token no longer renews.
// MEASURED: this file is NOT reset by a successful login (it still carried
// auth_required, from the evening before, after a login the next morning). Alone,
// it would lie permanently: it only counts if the credentials have not been
// rewritten since. ASSUMED, untested: that a rewrite of `.credentials.json` after
// `since` means a successful login.

import (
	"encoding/json"
	"os"
	"time"

	"agora/connector/internal/machine"
)

// DaemonStatus: the path of the daemon's authentication status file.
const DaemonStatus = "~/.claude/daemon-auth-status.json"

// ReconnectionReason: the text shown (account, capabilities) when the CLI must
// run `claude login` again.
const ReconnectionReason = "reconnection needed (claude login)"

// ReconnectionRequired: must the CLI run `claude login` again?
//   - statut: the content of daemon-auth-status.json (nil: absent);
//   - identifiants: the content of .credentials.json (nil: absent);
//   - credentialsModTime: the last write date of that file.
//
// Pure: neither file nor clock.
func ReconnectionRequired(status, credentials []byte, credentialsModTime time.Time) bool {
	if credentials != nil && !tokenPresent(credentials) {
		return true // file there, without a token: logged out (message of the incident)
	}
	var s struct {
		Status string `json:"status"`
		Since  int64  `json:"since"`
	}
	if status == nil || json.Unmarshal(status, &s) != nil || s.Status != "auth_required" {
		return false
	}
	if credentials == nil {
		return true
	}
	// Credentials rewritten after the daemon's observation: stale status.
	return s.Since <= 0 || !credentialsModTime.After(time.UnixMilli(s.Since))
}

func tokenPresent(credentials []byte) bool {
	var f struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
	}
	return json.Unmarshal(credentials, &f) == nil && f.ClaudeAiOauth.AccessToken != ""
}

// LoginToRedo reads the two files (`~` paths expanded; "": the defaults)
// and returns ReconnectionReason, or "" if nothing indicates a new login. An
// unreadable file counts as absent: never a false alarm.
func LoginToRedo(credentialsPath, statusPath string) string {
	if credentialsPath == "" {
		credentialsPath = Credentials
	}
	if statusPath == "" {
		statusPath = DaemonStatus
	}
	ci, cs := machine.Expand(credentialsPath), machine.Expand(statusPath)
	var modTime time.Time
	ident, err := os.ReadFile(ci)
	if err != nil {
		ident = nil
	} else if st, e := os.Stat(ci); e == nil {
		modTime = st.ModTime()
	}
	status, err := os.ReadFile(cs)
	if err != nil {
		status = nil
	}
	if ReconnectionRequired(status, ident, modTime) {
		return ReconnectionReason
	}
	return ""
}
