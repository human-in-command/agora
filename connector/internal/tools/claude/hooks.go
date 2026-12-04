package claude

// Claude Code's pointer 2: its three hooks in `<claude>/settings.json`,
// `hooks.<Event>` — moved from `installation/hooks.go`: it is a trait of the
// tool, not of installation in general (see `internal/hooks` for what is common
// to the tools, and contrat.Hooks for what `installation` expects from it).

import (
	"path/filepath"

	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// quoteBinary: the agent binary, quoted for a shell line.
func quoteBinary(bin string) string { return hooks.Quote(bin) }

// ClaudeHooks: Claude Code's five hooks. PermissionRequest waits for Agora's
// answer until its deadline (PermissionDeadline); its `timeout` is longer, so
// that the hook shim hands back control itself. Stop checks whether work was
// merged into the main branch to ask the at-most-once repository question.
func ClaudeHooks(bin string) []hooks.Hook {
	b := quoteBinary(bin)
	return []hooks.Hook{
		{Event: "SessionStart", Command: b + " cale claude demarrer"},
		{Event: "PreCompact", Command: b + " cale claude pause"},
		{Event: "PreToolUse", Matcher: "Bash", Command: b + " cale claude avant-outil", Timeout: 10},
		{Event: "PermissionRequest", Command: b + " cale claude permission", Timeout: PermissionHookTimeout},
		{Event: "Stop", Command: b + " cale claude stop", Timeout: 10},
	}
}

func claudeEntry(h hooks.Hook) *pyjson.Object {
	o := pyjson.O("type", "command", "command", h.Command)
	if h.Timeout > 0 {
		o.Set("timeout", h.Timeout)
	}
	return o
}

// ClaudeFile: `<directory>/settings.json`, `hooks`.
func ClaudeFile(folder string) hooks.ToolFile {
	return hooks.ToolFile{Name: "claude", Path: filepath.Join(folder, "settings.json"), Factory: claudeEntry,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			return hooks.SubObject(r, "hooks", create, nil)
		}}
}

// Install: contrat.Hooks.
func (c *Claude) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ClaudeFile(c.root).InstallHooks(ClaudeHooks(binary), ch.Backups)
}

// Verify: contrat.Hooks — "en place", "absent", "incomplets (path)" or
// "aucun (outil non branché)" (`agora installer`, pointer report).
func (c *Claude) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return hooks.State(ClaudeFile(c.root), ClaudeHooks(ch.Binary)), nil
}

// Remove: contrat.Hooks.
func (c *Claude) Remove() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ClaudeFile(c.root).InstallHooks(nil, ch.Backups)
}

// OldHooks: contract.OldHooksCleaner.
func (c *Claude) OldHooks() (string, []string, error) {
	f := ClaudeFile(c.root)
	l, err := f.Old(hooks.IsOldAgora)
	return f.Path, l, err
}

// RemoveOldHooks: contract.OldHooksCleaner.
func (c *Claude) RemoveOldHooks() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ClaudeFile(c.root).RemoveOld(hooks.IsOldAgora, ch.Backups)
}
