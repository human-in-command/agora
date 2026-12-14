package gemini

// Gemini's pointer 2 (Antigravity CLI, `agy`): its hooks in
// `~/.gemini/config/hooks.json`, under the set named `"odea"`:
//
// 	{
// 	  "agora": {
// 	    "PreToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "command": "…", "timeout": 10}]}],
// 	    "PostInvocation": [{"type": "command", "command": "…", "timeout": 10}]
// 	  }
// 	}
//
// Measured on agy 1.5.14 (Linux server): `PreToolUse` and `PostToolUse` have the
// grouped form `[{matcher, hooks: […]}]`; the lifecycle events (`SessionStart`,
// `PreInvocation`, `PostInvocation`, `Stop`) have the flat form
// `[{type, command, timeout}]`. The file is shared with the user: the other sets
// at the root and the other entries of each event stay intact; removal takes out
// our entries only, removes the `"odea"` key if it is empty, and deletes
// `hooks.json` if it contained nothing else.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"agora/connector/internal/contract"
	"agora/connector/internal/hooks"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

const geminiHookTimeout = 10

// GeminiHooks: the agy hooks installed by Odea.
func GeminiHooks(bin string) []hooks.Hook {
	b := hooks.Quote(bin) + " shim " + Tool + " "
	return []hooks.Hook{
		{Event: "PreToolUse", Matcher: "run_command", Command: b + "pre-tool", Timeout: geminiHookTimeout},
		{Event: "PostInvocation", Command: b + "after-invocation", Timeout: geminiHookTimeout},
	}
}

func geminiEntry(h hooks.Hook) *pyjson.Object {
	o := pyjson.O("type", "command", "command", h.Command)
	if h.Timeout > 0 {
		o.Set("timeout", h.Timeout)
	}
	return o
}

func isGeminiGroup(evt string) bool {
	return evt == "PreToolUse" || evt == "PostToolUse"
}

// geminiFlatMerge: merge of flat-list events `[{type, command, timeout}]`.
func geminiFlatMerge(ev *pyjson.Object, wanted []hooks.Hook, build func(hooks.Hook) *pyjson.Object) error {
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
			continue
		}
		var guard []any
		touched := false
		for _, x := range l {
			o := pyjson.Obj(x)
			cmd := ""
			if o != nil {
				cmd, _ = o.Get("command").(string)
			}
			if o == nil || !hooks.IsOurs(cmd) {
				guard = append(guard, x)
				continue
			}
			touched = true
			if v := byEvent[evt]; v != nil && !placed[evt] {
				n := build(*v)
				for _, k := range o.Keys() {
					if !n.Has(k) && k != "timeout" {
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

// geminiMerge: agy's mixed merge (grouped on PreToolUse/PostToolUse, flat on the
// invocation and stop events).
func geminiMerge(ev *pyjson.Object, wanted []hooks.Hook, build func(hooks.Hook) *pyjson.Object) error {
	var groups, flats []hooks.Hook
	for _, v := range wanted {
		if x := ev.Get(v.Event); x != nil {
			if _, ok := x.([]any); !ok {
				return fmt.Errorf("`%s` is not a list", v.Event)
			}
		}
		if isGeminiGroup(v.Event) {
			groups = append(groups, v)
		} else {
			flats = append(flats, v)
		}
	}
	evG, evP := pyjson.New(), pyjson.New()
	for _, k := range ev.Keys() {
		if isGeminiGroup(k) {
			evG.Set(k, ev.Get(k))
		} else {
			evP.Set(k, ev.Get(k))
		}
	}
	if err := hooks.Merge(evG, groups, build); err != nil {
		return err
	}
	if err := geminiFlatMerge(evP, flats, build); err != nil {
		return err
	}
	for _, k := range ev.Keys() {
		src := evP
		if isGeminiGroup(k) {
			src = evG
		}
		if src.Has(k) {
			ev.Set(k, src.Get(k))
		} else {
			ev.Del(k)
		}
	}
	for _, src := range []*pyjson.Object{evG, evP} {
		for _, k := range src.Keys() {
			if !ev.Has(k) {
				ev.Set(k, src.Get(k))
			}
		}
	}
	return nil
}

// GeminiFile: `<configFolder>/hooks.json`, set `"odea"`.
func GeminiFile(configFolder string) hooks.ToolFile {
	return hooks.ToolFile{
		Name:    Tool,
		Path:    filepath.Join(configFolder, "hooks.json"),
		Factory: geminiEntry,
		Merge:   geminiMerge,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			return hooks.SubObject(r, "odea", create, nil)
		},
	}
}

func (a *Agent) configPath() string {
	if a.configFolder != "" {
		return a.configFolder
	}
	return filepath.Join(a.home, ".gemini", "config")
}

// hooksInPlace: Odea's hooks (in particular PostInvocation for injection in the
// middle of a turn) are in place in `<configFolder>/hooks.json`.
func (a *Agent) hooksInPlace() bool {
	var binary string
	if a.home != "" {
		goos := a.goos
		if goos == "" {
			goos = "linux"
		}
		binary = state.For(a.home, goos).Binary
	} else if ch, err := state.Here(); err == nil {
		binary = ch.Binary
	}
	if binary == "" {
		return false
	}
	return hooks.State(GeminiFile(a.configPath()), GeminiHooks(binary)) == "in place"
}

// Install: contrat.Hooks.
func (a *Agent) Install(binary string) (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	f := GeminiFile(a.configPath())
	line, err := f.InstallHooks(GeminiHooks(binary), ch.Backups)
	if err != nil {
		return "", err
	}
	_ = removeLegacyGeminiBatch(f.Path, ch.Backups)
	return line, nil
}

// legacyGeminiFile points to the pre-0.4.0 `"agora"` hook batch in
// `<configFolder>/hooks.json`.
func legacyGeminiFile(path string) hooks.ToolFile {
	return hooks.ToolFile{
		Name:    Tool,
		Path:    path,
		Factory: geminiEntry,
		Merge:   geminiMerge,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			return hooks.SubObject(r, "agora", false, nil)
		},
	}
}

// removeLegacyGeminiBatch removes our hooks from the pre-0.4.0 `"agora"` set
// in hooks.json and deletes `"agora"` when empty, preserving any user hooks.
func removeLegacyGeminiBatch(path, backups string) error {
	legacyFile := legacyGeminiFile(path)
	if _, err := legacyFile.InstallHooks(nil, backups); err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := pyjson.Load(b)
	r := pyjson.Obj(v)
	if err != nil || r == nil || !r.Has("agora") {
		return nil
	}
	ag := pyjson.Obj(r.Get("agora"))
	if ag == nil || len(ag.Keys()) > 0 {
		return nil
	}
	r.Del("agora")
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return machine.WriteAtomic(path, []byte(pyjson.Dumps(r, 2)+"\n"), mode)
}

// Verify: contrat.Hooks.
func (a *Agent) Verify() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	f := GeminiFile(a.configPath())
	st := hooks.State(f, GeminiHooks(ch.Binary))
	if st == "none (tool not wired)" && legacyGeminiFile(f.Path).VerifyHooks(nil) != "" {
		return "incomplete (" + f.Path + ")", nil
	}
	return st, nil
}

// Remove: contrat.Hooks — removes our entries, takes out the `"odea"` set if it
// became empty, and deletes `hooks.json` if no other set remains.
func (a *Agent) Remove() (string, error) {
	ch, err := state.Here()
	if err != nil {
		return "", err
	}
	f := GeminiFile(a.configPath())
	l, err := f.InstallHooks(nil, ch.Backups)
	if err != nil {
		return "", err
	}
	deleted, err := cleanAgoraBatch(f.Path)
	if err != nil {
		return "", err
	}
	if deleted {
		return fmt.Sprintf("hooks %s: removed, file deleted (%s)", f.Name, f.Path), nil
	}
	return l, nil
}

// cleanAgoraBatch: if `"odea"` is an empty object in `chemin`, removes the key;
// if the root becomes empty, deletes the file.
func cleanAgoraBatch(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	v, err := pyjson.Load(b)
	r := pyjson.Obj(v)
	if err != nil || r == nil || !r.Has("odea") {
		return false, nil
	}
	ag := pyjson.Obj(r.Get("odea"))
	if ag == nil || len(ag.Keys()) > 0 {
		return false, nil
	}
	r.Del("odea")
	if len(r.Keys()) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		return true, nil
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := machine.WriteAtomic(path, []byte(pyjson.Dumps(r, 2)+"\n"), mode); err != nil {
		return false, err
	}
	return false, nil
}

var _ contract.Hooks = (*Agent)(nil)
