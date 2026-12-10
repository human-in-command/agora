package cursor

// Cursor's pointer 2: the IDE's four hooks, and the CLI's two, in `~/.cursor/hooks.json` (the
// user's file, absent by default), in the form measured on a Windows machine:
//
// 	{"version": 1, "hooks": {"sessionStart": [{"command": "…"}], …}}
//
// A FLAT list of entries per event (no `matcher`/`hooks` group like Claude
// Code). The file is shared with the user: our entries are merged (recognized by
// hooks.IsOurs, updated in place, without duplicates), the file is never
// overwritten; removal only takes them out. If only what installation had created
// remains (version 1, empty hooks), the file goes: it did not exist before.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// quote: the binary for the command line of a hook. On Windows, Cursor runs its
// hooks through powershell (measured): a quoted path is a string there, the call
// operator `&` is needed.
func quote(bin, goos string) string {
	if goos == "windows" {
		return "& '" + strings.ReplaceAll(bin, "'", "''") + "'"
	}
	return hooks.Quote(bin)
}

// CursorHooks: the IDE's hooks.
func CursorHooks(bin, goos string) []hooks.Hook {
	b := quote(bin, goos) + " shim " + IDETool + " "
	return []hooks.Hook{
		{Event: "sessionStart", Command: b + "start"},
		{Event: "beforeSubmitPrompt", Command: b + "prompt"},
		{Event: "postToolUse", Command: b + "after-tool"},
		{Event: "stop", Command: b + "stop"},
	}
}

// AgentHooks: the CLI's hooks, for the conversations the connector spawned —
// which conversation the turn is, then its waiting messages between two tools.
// Entries of their own, beside the IDE's: the owner confirms the two tools apart.
func AgentHooks(bin, goos string) []hooks.Hook {
	b := quote(bin, goos) + " shim " + AgentTool + " "
	return []hooks.Hook{
		{Event: "sessionStart", Command: b + "start"},
		{Event: "postToolUse", Command: b + "after-tool"},
	}
}

// isAgentHook, isIDEHook: our entry, and that of this tool.
func isAgentHook(cmd string) bool {
	return hooks.IsOurs(cmd) && strings.Contains(cmd, " "+AgentTool+" ")
}

func isIDEHook(cmd string) bool { return hooks.IsOurs(cmd) && !isAgentHook(cmd) }

func cursorEntry(h hooks.Hook) *pyjson.Object { return pyjson.O("command", h.Command) }

// flatMerge: hooks.Merge for a flat list `[{command, …}]` per event —
// other people's entries are kept as they are and in their place, ours updated in
// place (its other settings kept), added at the end otherwise, removed if no
// longer wanted (the event with it, if it only carried ours). Error if a wanted
// event is not a list: nothing is written then.
func flatMerge(ev *pyjson.Object, wanted []hooks.Hook, build func(hooks.Hook) *pyjson.Object, ours func(string) bool) error {
	byEvent := map[string]*hooks.Hook{}
	for i := range wanted {
		v := &wanted[i]
		if x := ev.Get(v.Event); x != nil {
			if _, ok := x.([]any); !ok {
				return fmt.Errorf("`%s` is not a list", v.Event)
			}
		}
		byEvent[v.Event] = v
	}
	placed := map[string]bool{}
	for _, evt := range ev.Keys() {
		l, ok := ev.Get(evt).([]any)
		if !ok {
			continue // not a list: not ours, left as is
		}
		var guard []any
		touched := false
		for _, x := range l {
			o := pyjson.Obj(x)
			cmd := ""
			if o != nil {
				cmd, _ = o.Get("command").(string)
			}
			if o == nil || !ours(cmd) {
				guard = append(guard, x)
				continue
			}
			touched = true
			if v := byEvent[evt]; v != nil && !placed[evt] {
				n := build(*v)
				for _, k := range o.Keys() { // our extra settings are kept
					if !n.Has(k) {
						n.Set(k, o.Get(k))
					}
				}
				guard = append(guard, n)
				placed[evt] = true
			}
		}
		if !touched {
			continue
		}
		if len(guard) == 0 {
			ev.Del(evt)
			continue
		}
		ev.Set(evt, guard)
	}
	for _, v := range wanted {
		if !placed[v.Event] {
			ev.Set(v.Event, append(pyjson.List(ev.Get(v.Event)), build(v)))
		}
	}
	return nil
}

// CursorFile: `<directory>/hooks.json`, `hooks` (`version` 1 set when the
// file is created), the IDE's entries.
func CursorFile(folder string) hooks.ToolFile { return cursorHooksFile("cursor", folder, isIDEHook) }

// AgentFile: the same file, the CLI's entries.
func AgentFile(folder string) hooks.ToolFile { return cursorHooksFile(AgentTool, folder, isAgentHook) }

func cursorHooksFile(name, folder string, ours func(string) bool) hooks.ToolFile {
	return hooks.ToolFile{Name: name, Path: filepath.Join(folder, "hooks.json"), Factory: cursorEntry,
		Merge: func(ev *pyjson.Object, wanted []hooks.Hook, build func(hooks.Hook) *pyjson.Object) error {
			return flatMerge(ev, wanted, build, ours)
		},
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			if create && !r.Has("hooks") && !r.Has("version") {
				r.Set("version", 1)
			}
			return hooks.SubObject(r, "hooks", create, nil)
		}}
}

// Install: contrat.Hooks.
func (i *IDE) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return CursorFile(i.cursorFolder).InstallHooks(CursorHooks(binary, i.machine.Name()), ch.Backups)
}

// Verify: contrat.Hooks — "en place", "absent", "incomplets (path)" or
// "aucun (outil non branché)".
func (i *IDE) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return hooks.State(CursorFile(i.cursorFolder), CursorHooks(ch.Binary, i.machine.Name())), nil
}

// Remove: contrat.Hooks — our entries only, the rest of the file intact. A
// file that only contains the version and empty hooks is deleted (installation
// had created it).
func (i *IDE) Remove() (string, error) { return removeHooks(CursorFile(i.cursorFolder)) }

// Install: contrat.Hooks.
func (a *Agent) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return AgentFile(a.cursorFolder).InstallHooks(AgentHooks(binary, a.goos), ch.Backups)
}

// Verify: contrat.Hooks.
func (a *Agent) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	return hooks.State(AgentFile(a.cursorFolder), AgentHooks(ch.Binary, a.goos)), nil
}

// Remove: contrat.Hooks — the CLI's entries only.
func (a *Agent) Remove() (string, error) { return removeHooks(AgentFile(a.cursorFolder)) }

func removeHooks(f hooks.ToolFile) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	l, err := f.InstallHooks(nil, ch.Backups)
	if err != nil {
		return "", err
	}
	stripped, err := removeInstallationHooks(f.Path)
	if err != nil {
		return "", err
	}
	if stripped {
		return fmt.Sprintf("hooks %s: removed, file deleted (%s)", f.Name, f.Path), nil
	}
	return l, nil
}

// installationOnly: the file only carries what installing writes into an
// absent hooks.json — `version` 1 and empty `hooks`, nothing else.
func installationOnly(r *pyjson.Object) bool {
	if r == nil || len(r.Keys()) != 2 || !r.Has("version") || !r.Has("hooks") {
		return false
	}
	if pyjson.Str(r.Get("version")) != "1" {
		return false
	}
	h := pyjson.Obj(r.Get("hooks"))
	return h != nil && len(h.Keys()) == 0
}

// removeInstallationHooks: deletes `chemin` if only the shell set at installation
// remains. A file with other hooks, or unreadable, stays. True if the file was
// deleted.
func removeInstallationHooks(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	v, err := pyjson.Load(b)
	if err != nil || !installationOnly(pyjson.Obj(v)) {
		return false, nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}

var _ contract.Hooks = (*Agent)(nil)
