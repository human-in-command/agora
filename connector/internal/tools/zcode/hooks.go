package zcode

// ZCode's pointer 2 (design §2.2): its three hooks in `~/.zcode/cli/config.json`,
// `hooks.events.<Event>` (`hooks.enabled` set to true if `hooks` must be created) —
// moved from `installation/hooks.go`.

import (
	"path/filepath"
	"runtime"

	"agora/connector/internal/hooks"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// ZCodeHooks: ZCode's three hooks (SessionStart, UserPromptSubmit, Stop; the latter
// restores the watch).
func ZCodeHooks(bin string) []hooks.Hook {
	return zcodeHooksFor(bin, runtime.GOOS)
}

// zcodeHooksFor: ZCodeHooks for the OS `goos`. On Windows ZCode runs the hook
// command through cmd.exe, which only knows double quotes — with Quote's
// apostrophes the hook failed in ~100 ms (`hook.run.failed`) and the session did
// not declare itself.
func zcodeHooksFor(bin, goos string) []hooks.Hook {
	b := hooks.QuoteFor(bin, goos, true)
	return []hooks.Hook{
		{Event: "SessionStart", Command: b + " cale zcode demarrer", Timeout: 15},
		{Event: "UserPromptSubmit", Command: b + " cale zcode invite", Timeout: 10},
		{Event: "Stop", Command: b + " cale zcode stop", Timeout: 10},
	}
}

func zcodeEntry(h hooks.Hook) *pyjson.Object {
	o := pyjson.O("type", "command", "command", h.Command, "enabled", true)
	if h.Timeout > 0 {
		o.Set("timeout", h.Timeout)
	}
	return o
}

// configFolder: `~/.zcode/cli` (no known environment variant, unlike
// CLAUDE_CONFIG_DIR).
func configFolder() string { return filepath.Join(machine.PersonalFolder(), ".zcode", "cli") }

// ZCodeFile: `<directory>/config.json`, `hooks.events`.
func ZCodeFile(folder string) hooks.ToolFile {
	return hooks.ToolFile{Name: "zcode", Path: filepath.Join(folder, "config.json"), Factory: zcodeEntry,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			h, err := hooks.SubObject(r, "hooks", create, func(o *pyjson.Object) { o.Set("enabled", true) })
			if err != nil || h == nil {
				return nil, err
			}
			return hooks.SubObject(h, "events", create, nil)
		}}
}

// Install: contrat.Hooks.
func (z *ZCode) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ZCodeFile(configFolder()).InstallHooks(ZCodeHooks(binary), ch.Backups)
}

// Verify: contrat.Hooks — "en place", "absent", "incomplets (path)" or
// "aucun (outil non branché)" (`agora installer`, pointer report).
func (z *ZCode) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return hooks.State(ZCodeFile(configFolder()), ZCodeHooks(ch.Binary)), nil
}

// Remove: contrat.Hooks.
func (z *ZCode) Remove() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ZCodeFile(configFolder()).InstallHooks(nil, ch.Backups)
}

// OldHooks: contract.OldHooksCleaner.
func (z *ZCode) OldHooks() (string, []string, error) {
	f := ZCodeFile(configFolder())
	l, err := f.Old(hooks.IsOldAgora)
	return f.Path, l, err
}

// RemoveOldHooks: contract.OldHooksCleaner.
func (z *ZCode) RemoveOldHooks() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return ZCodeFile(configFolder()).RemoveOld(hooks.IsOldAgora, ch.Backups)
}
