package codex

// What the hook shim and the connector pass each other through files, per
// session (never any network in a hook):
//
// 	<etat>/codex/<thread>/unread/<ms>-agora-<id>.json  a letter {id, text}:
// 	    the "end of turn only" fallback when the daemon is not joined;
// 	    collected by the Stop hook (the rename to read/ is the lock: two
// 	    concurrent collections do not deliver twice), or poured into the daemon
// 	    as soon as it comes back;
// 	<etat>/codex/<thread>/fin             the session is over (SessionEnd hook);
// 	<etat>/codex/<thread>/permission.json the requested permission
// 	    (PermissionRequest hook): the tool and the command, for the "Pour
// 	    toi" card; only read while the daemon says the session is waiting.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/state"
)

// purgeReadOnes: collected letters are erased beyond it.
const purgeReadOnes = 24 * time.Hour

type letter struct {
	ID   string `json:"id,omitempty"`
	Text string `json:"text"`
}

func mailboxOf(root, thread string) string { return filepath.Join(root, state.Safe(thread)) }

func mailboxFolders(b string) (unread, read, tmp string) {
	return filepath.Join(b, "unread"), filepath.Join(b, "read"), filepath.Join(b, "tmp")
}

func prepareMailbox(b string) error {
	u, r, t := mailboxFolders(b)
	for _, d := range []string{u, r, t} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func lettersOf(d string) []string {
	e, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, x := range e {
		if !x.IsDir() && strings.HasSuffix(x.Name(), ".json") {
			out = append(out, filepath.Join(d, x.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func alreadyIn(d, id string) bool {
	if id == "" {
		return false
	}
	m, _ := filepath.Glob(filepath.Join(d, "*-agora-"+id+".json"))
	return len(m) > 0
}

// depositLetter: writes the letter aside then renames it (never read half
// written); a letter with the same id already dropped or collected is not dropped
// again.
func depositLetter(b, id, text string) error {
	if err := prepareMailbox(b); err != nil {
		return err
	}
	u, r, t := mailboxFolders(b)
	id = state.Safe(id)
	if alreadyIn(u, id) || alreadyIn(r, id) {
		return nil
	}
	name := fmt.Sprintf("%013d-agora-%s.json", time.Now().UnixMilli(), id)
	if id == "" {
		name = fmt.Sprintf("%013d-avis.json", time.Now().UnixNano()/1e6)
	}
	body, _ := json.Marshal(letter{ID: id, Text: text})
	tmp := filepath.Join(t, name)
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(u, name))
}

// collectLetters: the waiting letters, moved into read/ (in drop order); a
// letter another collection has taken is not returned.
func collectLetters(b string) []letter {
	u, r, _ := mailboxFolders(b)
	var out []letter
	for _, f := range lettersOf(u) {
		dest := filepath.Join(r, filepath.Base(f))
		if err := os.MkdirAll(r, 0o700); err != nil {
			return out
		}
		if os.Rename(f, dest) != nil {
			continue
		}
		body, err := os.ReadFile(dest)
		if err != nil {
			continue
		}
		var l letter
		if state.Unmarshal(body, &l) == nil && strings.TrimSpace(l.Text) != "" {
			out = append(out, l)
		}
	}
	for _, f := range lettersOf(r) {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > purgeReadOnes {
			_ = os.Remove(f)
		}
	}
	return out
}

// pending: are letters waiting?
func pending(b string) bool {
	u, _, _ := mailboxFolders(b)
	return len(lettersOf(u)) > 0
}

// markEnd: the session is over (SessionEnd hook).
func markEnd(root, thread string) error {
	b := mailboxOf(root, thread)
	if err := os.MkdirAll(b, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b, "fin"), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// finishedOne: the SessionEnd hook has marked the session.
func finishedOne(root, thread string) bool {
	_, err := os.Stat(filepath.Join(mailboxOf(root, thread), "fin"))
	return err == nil
}

// eraseEnd: a resumed session (SessionStart resume) is no longer over.
func eraseEnd(root, thread string) {
	_ = os.Remove(filepath.Join(mailboxOf(root, thread), "fin"))
}

// Permission: what the PermissionRequest hook saw of the request.
type Permission struct {
	Tool        string `json:"tool"`
	Description string `json:"description"`
	At          string `json:"at"`
}

func notePermission(root, thread string, p Permission) error {
	b := mailboxOf(root, thread)
	if err := os.MkdirAll(b, 0o700); err != nil {
		return err
	}
	body, _ := json.Marshal(p)
	tmp := filepath.Join(b, ".permission.json.tmp")
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(b, "permission.json"))
}

func readPermission(root, thread string) *Permission {
	body, err := os.ReadFile(filepath.Join(mailboxOf(root, thread), "permission.json"))
	if err != nil {
		return nil
	}
	var p Permission
	if state.Unmarshal(body, &p) != nil {
		return nil
	}
	return &p
}
