package codex

// Codex's pointer 2: its four hooks in `$CODEX_HOME/hooks.json`, of the same
// shape as Claude Code's (measured, 0.167.2):
//
// 	{"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "…"}]}], …}}
//
// The file belongs to the user: our entries are merged (hooks.Merge,
// recognized by hooks.IsOurs), the file is never overwritten; removal only takes
// them out; a backup precedes every write.
//
// Codex only runs a new or changed hook once it is approved (`/hooks` in Codex):
// when installing, Agora approves its own through the daemon (trust.go).
// Daemon absent or refusing: installation holds, and the report says they remain
// to be approved in Codex.

import (
	"path/filepath"
	"strings"

	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// contextLimit: additionalContextLimit of SessionStart, in tokens (Codex
// default 2,500: beyond it, only a preview reaches the model).
const contextLimit = 5000

// CodexHooks: Codex's hooks. SessionEnd: 3 s at most (Codex).
func CodexHooks(bin string) []hooks.Hook {
	b := hooks.Quote(bin) + " cale codex "
	return []hooks.Hook{
		{Event: "SessionStart", Command: b + "demarrer", Timeout: 60},
		{Event: "Stop", Command: b + "stop", Timeout: 10},
		{Event: "SessionEnd", Command: b + "fin", Timeout: 3},
		{Event: "PermissionRequest", Command: b + "permission", Timeout: 5},
	}
}

func codexEntry(h hooks.Hook) *pyjson.Object {
	o := pyjson.O("type", "command", "command", h.Command)
	if h.Timeout > 0 {
		o.Set("timeout", h.Timeout)
	}
	if h.Event == "SessionStart" {
		o.Set("additionalContextLimit", contextLimit)
	}
	return o
}

// CodexFile: `<directory>/hooks.json`, `hooks`.
func CodexFile(folder string) hooks.ToolFile {
	return hooks.ToolFile{Name: "codex", Path: filepath.Join(folder, "hooks.json"), Factory: codexEntry,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			return hooks.SubObject(r, "hooks", create, nil)
		}}
}

// approvalNote: what installation could not do.
const approvalNote = " — approve in Codex (/hooks)"

// Install: contrat.Hooks. Once the hooks are installed, Agora approves its own
// (trust.go); a failed approval does not fail the installation.
func (c *Codex) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	l, err := CodexFile(c.home).InstallHooks(CodexHooks(binary), ch.Backups)
	if err != nil {
		return "", err
	}
	a, err := c.ApproveOurHooks(ch.Backups)
	if err != nil {
		return l + approvalNote + " (" + err.Error() + ")", nil
	}
	return l + " — " + strings.TrimPrefix(a, "hooks codex : "), nil
}

// Verify: contrat.Hooks. Read-only: neither a daemon connection, nor a write
// (`agora etat` calls it on all tools).
func (c *Codex) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return hooks.State(CodexFile(c.home), CodexHooks(ch.Binary)), nil
}

// Join: contract.Joins — when the connector starts (RepairHooks), the
// daemon client is started in the background, without waiting: the connector thus
// joins the daemon even without a Codex session, and on that join our hooks still
// unapproved are approved (trust.go).
func (c *Codex) Join() { c.Daemon() }

// Remove: contrat.Hooks — our entries only.
func (c *Codex) Remove() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return CodexFile(c.home).InstallHooks(nil, ch.Backups)
}
