package codex

// Approval of Agora's hooks in Codex. Codex only runs a new or changed hook once
// it is approved (`/hooks`); the approval is the hook's hash (`trusted_hash`)
// written into `config.toml`, `[hooks.state."<key>"]`. Neither YOLO mode
// (`--dangerously-bypass-approvals-and-sandbox`, `approval_policy = never`) nor
// directory trust skips it (measured).
//
// Rule (the human's decision): Agora approves ITS hooks on its own, when
// installing them (Set: installation, and repair at startup when the command has
// changed — the hash changes with it, Codex then considers it "modified"). It only
// approves OUR hooks (command recognized by hooks.IsOurs, in the user's
// hooks.json, never a managed hook), never other people's; it backs up
// config.toml before writing, and writes through the daemon itself
// (config/batchWrite, upsert of `hooks.state`: the rest of the file is kept,
// measured), with the hash the daemon computes (hooks/list, currentHash —
// re-read on each call, measured) — never a hash recomputed here. Daemon absent
// or refusing: installation succeeds anyway and the report says "to be approved
// in Codex (/hooks)". And each time the daemon is joined (approveOnJunction),
// our hooks still unapproved are approved: a daemon absent at installation leaves
// no gap. The connector joins the daemon as soon as it starts (Join, through
// RepairHooks), even without a Codex session — without approved hooks, none
// would declare itself. Verify stays read-only (`agora etat`).
//
// The trust of a directory (`[projects."<path>"] trust_level`) is never written
// here: it will be tied to Agora's "repository ticked" box
// (contract.RepositoryApproval) together with spawning, if the human decides so.

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"agora/connector/internal/hooks"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// ListedHook: a hook from hooks/list (the part that is used).
type ListedHook struct {
	Key         string `json:"key"`
	EventName   string `json:"eventName"`
	Command     string `json:"command"`
	SourcePath  string `json:"sourcePath"`
	Source      string `json:"source"`
	IsManaged   bool   `json:"isManaged"`
	CurrentHash string `json:"currentHash"`
	TrustStatus string `json:"trustStatus"`
}

// ListHooks: hooks/list for `cwd` (the home directory is enough for the
// user's hooks).
func (d *Daemon) ListHooks(cwd string) ([]ListedHook, error) {
	r, err := d.Do("hooks/list", map[string]any{"cwds": []string{cwd}}, requestTimeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []struct {
			Hooks []ListedHook `json:"hooks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r, &resp); err != nil {
		return nil, fmt.Errorf("hooks/list: unreadable response (%v)", err)
	}
	var out []ListedHook
	for _, x := range resp.Data {
		out = append(out, x.Hooks...)
	}
	return out, nil
}

// ourHooks: Agora's hooks from the user's hooks.json.
func ourHooks(l []ListedHook, file string) []ListedHook {
	var out []ListedHook
	for _, h := range l {
		if h.IsManaged || filepath.Clean(h.SourcePath) != filepath.Clean(file) || !hooks.IsOurs(h.Command) {
			continue
		}
		if h.Key == "" || !strings.HasPrefix(h.CurrentHash, "sha256:") {
			continue
		}
		out = append(out, h)
	}
	return out
}

// HooksToApprove: our hooks that Codex considers unapproved, and the number of
// ours it sees (read-only).
func (c *Codex) HooksToApprove() ([]ListedHook, int, error) {
	d := c.Daemon()
	if !d.AwaitReady(readyWait) {
		return nil, 0, ErrDaemonMissing
	}
	l, err := d.ListHooks(machine.PersonalFolder())
	if err != nil {
		return nil, 0, err
	}
	us := ourHooks(l, filepath.Join(c.home, "hooks.json"))
	var out []ListedHook
	for _, h := range us {
		if h.TrustStatus != "trusted" {
			out = append(out, h)
		}
	}
	return out, len(us), nil
}

// The approval refusals that are not refusals for the join: nothing of ours to
// approve here, or already written without effect (never twice).
var (
	errNoneOfOurs     = errors.New("hooks/list shows none of ours")
	errAlreadyWritten = errors.New("approval already written, no effect on Codex")
)

// ApproveOurHooks: writes the hash of our unapproved hooks (new or modified);
// `sauvegardes`: the machine's backup directory. Returns a report line. The same
// hash is never written twice by the same connector: if Codex still considers it
// unapproved after the write, Agora does not insist (no approval loop).
func (c *Codex) ApproveOurHooks(backups string) (string, error) {
	c.amu.Lock()
	defer c.amu.Unlock()
	all, seenSet, err := c.HooksToApprove()
	if err != nil {
		return "", err
	}
	if seenSet == 0 {
		return "", errNoneOfOurs
	}
	if len(all) == 0 {
		return "codex hooks: already approved", nil
	}
	var a []ListedHook
	for _, h := range all {
		if c.attempted[h.Key] != h.CurrentHash {
			a = append(a, h)
		}
	}
	if len(a) == 0 {
		return "", errAlreadyWritten
	}
	config := filepath.Join(c.home, "config.toml")
	saved := ""
	if machine.IsRegularFile(config) {
		if saved, err = machine.Backup(config, backups); err != nil {
			return "", fmt.Errorf("cannot back up %s (%v): nothing written", config, err)
		}
	}
	fingerprints := map[string]any{}
	for _, h := range a {
		fingerprints[h.Key] = map[string]any{"trusted_hash": h.CurrentHash}
	}
	_, err = c.Daemon().Do("config/batchWrite", map[string]any{
		"edits":            []map[string]any{{"keyPath": "hooks.state", "mergeStrategy": "upsert", "value": fingerprints}},
		"reloadUserConfig": true,
	}, requestTimeout)
	if err != nil {
		if errors.Is(err, ErrDaemonMissing) {
			return "", err
		}
		return "", fmt.Errorf("config/batchWrite : %v", err)
	}
	if c.attempted == nil {
		c.attempted = map[string]string{}
	}
	for _, h := range a {
		c.attempted[h.Key] = h.CurrentHash
	}
	l := fmt.Sprintf("codex hooks: %d approved by Agora (%s)", len(a), config)
	if saved != "" {
		l += ", sauvegarde " + saved
	}
	return l, nil
}

// approveOnJunction: each time the daemon is joined (Daemon.OnJunction), our
// hooks still unapproved are approved — the case of a daemon absent at
// installation (at that moment it often is not running yet: the TUI starts it).
// Never blocking; in the log: one line per approval made, a failure once (the same
// one is not repeated); nothing when everything is approved, when our hooks are
// not installed, or when the hash has already been written.
func (c *Codex) approveOnJunction() {
	ch, err := state.Here()
	if err != nil {
		c.junctionNotice("codex hooks: approval failed (" + err.Error() + ")")
		return
	}
	l, err := c.ApproveOurHooks(ch.Backups)
	switch {
	case err == nil && strings.Contains(l, "approved by Agora"):
		c.say(l + " — on daemon connect")
	case err == nil, errors.Is(err, errNoneOfOurs), errors.Is(err, errAlreadyWritten):
	default:
		c.junctionNotice("codex hooks: approve in Codex (/hooks) (" + err.Error() + ")")
	}
}

// junctionNotice: a failure of the approval on join, logged once.
func (c *Codex) junctionNotice(m string) {
	c.amu.Lock()
	said := c.lastNotice == m
	c.lastNotice = m
	c.amu.Unlock()
	if !said {
		c.say(m)
	}
}

func (c *Codex) say(m string) {
	if c.journal != nil {
		c.journal(m)
	}
}
