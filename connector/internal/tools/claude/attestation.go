// Attestation of the permission mode of a Claude Code session served by the
// connector. Claude Code only injects a peer message into a conversation that
// bypasses permission prompts (bypassPermissions) if the sender attests its mode
// class in the envelope (`from-mode`); without it, it holds the message for
// approval (`crossSessionInbound`) — a background session will never see it, and
// nothing says so on the messaging socket.
//
// The hook shim does not always see the mode: `permission_mode` is missing from
// the SessionStart hook input of a `--bg` session born from a spare process of
// the daemon, and the `claude --bg --permission-mode …` CLI is not in its
// ancestry (spare → pty host → daemon → systemd). The connector therefore also
// attests from what it knows about the conversation: the mode Claude Code writes
// itself into the transcript (`permission-mode`, on each turn), and the one of
// the spawn when the connector made it (`mode_vu`: a measured fact, never the
// resume default).
package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// errUnknownMode: delivering without attestation means counting as "dropped" a
// message that Claude Code will hold for approval without ever showing it to a
// background session (observed on a real session).
var errUnknownMode = contract.NewFailure("unknown permission mode: without attestation, " +
	"Claude Code holds the message for approval instead of delivering it — deposit refused")

// confirmationError: the channel took the write but the conversation did not
// show the message — held for approval, refused. Like errUnknownMode, the failure
// propagates without going through the resume wait: the session is alive and its
// channel works, no turn will take the message.
type confirmationError struct{ marker string }

func (e *confirmationError) Error() string {
	return fmt.Sprintf("delivery unconfirmed: %q does not appear in transcript "+
		"(held or refused by session)", e.marker)
}

// modeClass: the attestable class of a permission mode (`bypassPermissions`
// → bypass, any other known mode → prompting), or "" — local mirror of
// delivery.ModeClass (the core does not import the tools).
func modeClass(mode string) string {
	if mode == "bypassPermissions" {
		return "bypass"
	}
	for _, p := range Permissions {
		if p == mode {
			return "prompting"
		}
	}
	return ""
}

// TranscriptMode: the last permission mode a transcript records (one
// `permission-mode` line per turn, written by Claude Code itself: it is the
// freshest source, resumes included); ok is false if it says nothing.
func TranscriptMode(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimRight(lines[i], "\r")
		if !strings.Contains(l, `"permission-mode"`) {
			continue
		}
		v, err := pyjson.Load([]byte(l))
		if err != nil {
			continue
		}
		d := pyjson.Obj(v)
		if t, _ := d.Get("type").(string); t != "permission-mode" {
			continue
		}
		if m, _ := d.Get("permissionMode").(string); m != "" {
			return m, true
		}
	}
	return "", false
}

// transcriptPath: the transcript of a conversation by its key (the same glob
// as transcript(), without the session cache).
func (c *Claude) transcriptPath(key string) string {
	if foundSet := c.transcriptPaths(key); len(foundSet) > 0 {
		return foundSet[0]
	}
	return ""
}

// transcriptPaths: every transcript file of a conversation, sorted — the same
// key may live under more than one project folder (a conversation resumed
// from another directory), and the delivery proof may land in any of them.
func (c *Claude) transcriptPaths(key string) []string {
	if key == "" {
		return nil
	}
	foundSet, _ := filepath.Glob(filepath.Join(escapedGlob(c.root, c.machine.Name()),
		"projects", "*", escapedGlob(key, c.machine.Name())+".jsonl"))
	sort.Strings(foundSet)
	return foundSet
}

// knownMode: the mode class that the connector can truthfully attest for this
// conversation when the hook shim says nothing: the last one written to the
// transcript (Claude Code keeps it up to date, resumes included), otherwise the
// one of the spawn if the connector made it itself (`mode_vu`). "" otherwise.
func (c *Claude) knownMode(key string) string {
	if path := c.transcriptPath(key); path != "" {
		for _, end := range endTranscript {
			text, err := endOfFile(path, end)
			if err != nil {
				break
			}
			if m, ok := TranscriptMode(text); ok {
				return modeClass(m)
			}
			if st, err := os.Stat(path); err != nil || st.Size() <= end {
				break
			}
		}
	}
	if r := c.launchedByKey(key); r != nil && r.SeenMode {
		return modeClass(r.Mode)
	}
	return ""
}
