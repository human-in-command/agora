package cursor

// The mailbox of an IDE conversation: the connector drops messages there
// (ideDelivery.Deliver) and the welcome sheet (the `sessionStart` hook shim); the
// turn hook shim collects them and moves them into `read/`, which counts as an
// actual entry (the connector's acknowledgement). Same shape as the ZCode box:
// one file per message, written aside then renamed (never read half written),
// collected only once (the rename to `read/` is the lock: two concurrent hooks do
// not deliver twice).
//
// 	<etat>/cursor/<conversation>/unread/<ms>-agora-<id>.json  {"id", "text"}
// 	<etat>/cursor/<conversation>/unread/<ms>-accueil.json     the welcome sheet
// 	<etat>/cursor/<conversation>/session                      the Agora code

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// CursorMailboxes: the root of the boxes (`~/.agora/etat/cursor`).
func CursorMailboxes() string { return filepath.Join(machine.Expand(state.StateDir()), "cursor") }

// mailboxOf: the box of a conversation.
func mailboxOf(root, conv string) string { return filepath.Join(root, state.Safe(conv)) }

type letter struct {
	ID   string `json:"id,omitempty"`
	Text string `json:"text"`
}

func subfolders(mailbox string) (unread, read, tmp string) {
	return filepath.Join(mailbox, "unread"), filepath.Join(mailbox, "read"), filepath.Join(mailbox, "tmp")
}

// prepare: the three directories of the box (0700).
func prepare(mailbox string) error {
	u, r, t := subfolders(mailbox)
	for _, d := range []string{u, r, t} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// identOf: the Agora id of a file name (`…-agora-<id>.json`), "" otherwise.
func identOf(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if i := strings.Index(base, "-agora-"); i >= 0 {
		return base[i+len("-agora-"):]
	}
	return ""
}

func jsonFiles(d string) []string {
	e, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, x := range e {
		if !x.IsDir() && filepath.Ext(x.Name()) == ".json" {
			out = append(out, filepath.Join(d, x.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// already: is a message with this id in that directory?
func already(d, ident string) bool {
	for _, f := range jsonFiles(d) {
		if identOf(filepath.Base(f)) == ident {
			return true
		}
	}
	return false
}

// deposit: a letter into the box; empty `ident`: the welcome sheet.
func deposit(mailbox, ident, text string) error {
	if err := prepare(mailbox); err != nil {
		return err
	}
	u, _, t := subfolders(mailbox)
	name := fmt.Sprintf("%019d-accueil.json", time.Now().UnixNano())
	if ident != "" {
		name = fmt.Sprintf("%019d-agora-%s.json", time.Now().UnixNano(), state.Safe(ident))
	}
	b, err := json.Marshal(letter{ID: ident, Text: text})
	if err != nil {
		return err
	}
	tmp := filepath.Join(t, name)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(u, name))
}

// collect: the waiting letters, in order, moved into `read/`. A letter another
// hook has already taken (the rename fails) is skipped.
func collect(mailbox string) []string {
	u, r, _ := subfolders(mailbox)
	var out []string
	for _, f := range jsonFiles(u) {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if os.Rename(f, filepath.Join(r, filepath.Base(f))) != nil {
			continue
		}
		var l letter
		if state.Unmarshal(b, &l) == nil && strings.TrimSpace(l.Text) != "" {
			out = append(out, strings.TrimRight(l.Text, "\n"))
		}
	}
	return out
}

// writeSession / readSession: the Agora code of the conversation (or its
// number), set by the connector at declaration, which the hook shim recalls on
// each delivery: the conversation has no environment of its own (all those of a
// window share its process), and an inherited AGORA_SESSION_* would designate
// another session.
func writeSession(mailbox, code string) error {
	if err := os.MkdirAll(mailbox, 0o700); err != nil {
		return err
	}
	return machine.WriteAtomic(filepath.Join(mailbox, "session"), []byte(code+"\n"), 0o600)
}

func readSession(mailbox string) string {
	b, err := os.ReadFile(filepath.Join(mailbox, "session"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// purgeRead: the letters read more than a day ago.
func purgeRead(mailbox string) {
	_, r, _ := subfolders(mailbox)
	threshold := time.Now().Add(-24 * time.Hour)
	for _, f := range jsonFiles(r) {
		if st, err := os.Stat(f); err == nil && st.ModTime().Before(threshold) {
			_ = os.Remove(f)
		}
	}
}
