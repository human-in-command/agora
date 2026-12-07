package hooks

// The hooks of an earlier installation of Agora (Python client, v1:
// `~/.local/share/agora/agora-hook`, relay `agora-relay.py`…), left in a
// tool's settings after a re-enrollment. They are recognized one by one: the
// command contains "agora" and is not the hook shim of the Go binary. The
// removal only touches these entries: the rest of the file (other hooks,
// other settings, key order) is rewritten as is.

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// reShim: the hook shim of the Go binary, whatever its path (PATH link
// included) — never an "old" hook.
var reShim = regexp.MustCompile(`(^|[/\\\s'"])agora(\.exe)?['"]? (cale|shim) `)

// IsOldAgora: the command of a hook from an earlier installation of
// Agora (contains "agora", without being the hook shim of the Go binary).
func IsOldAgora(cmd string) bool {
	return strings.Contains(strings.ToLower(cmd), "agora") && !reShim.MatchString(cmd) && !IsOurs(cmd)
}

// RemoveIf: removes from `ev` (the events object, modified in place) the
// entries whose command satisfies `pred`; an emptied group disappears, an
// emptied event too (like `Merge`). Returns the removed commands, in
// file order.
func RemoveIf(ev *pyjson.Object, match func(string) bool) []string {
	var removedOnes []string
	for _, evt := range ev.Keys() {
		groups, ok := ev.Get(evt).([]any)
		if !ok {
			continue // not a list: not ours, left as is
		}
		var guard []any
		touched := false
		for _, gv := range groups {
			g := pyjson.Obj(gv)
			if g == nil || pyjson.List(g.Get("hooks")) == nil {
				guard = append(guard, gv)
				continue
			}
			var remaining []any
			removed := false
			for _, hv := range pyjson.List(g.Get("hooks")) {
				h := pyjson.Obj(hv)
				cmd, _ := h.Get("command").(string)
				if h != nil && match(cmd) {
					removedOnes = append(removedOnes, cmd)
					removed = true
					continue
				}
				remaining = append(remaining, hv)
			}
			if !removed {
				guard = append(guard, gv)
				continue
			}
			touched = true
			if len(remaining) == 0 {
				continue
			}
			g.Set("hooks", remaining)
			guard = append(guard, g)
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
	return removedOnes
}

// Old: the commands of the hooks that satisfy `pred` (read only; missing
// file: none).
func (f ToolFile) Old(match func(string) bool) ([]string, error) {
	r, exists, err := readSettings(f.Path)
	if err != nil || !exists {
		return nil, err
	}
	ev, err := f.Events(r, false)
	if err != nil || ev == nil {
		return nil, err
	}
	return RemoveIf(ev, match), nil // on the copy that was read: nothing is written
}

// RemoveOld: removes from the file the hooks that satisfy `pred`, a
// backup before writing (file mode kept), nothing written if there is
// nothing to remove. Returns what was done (one line).
func (f ToolFile) RemoveOld(match func(string) bool, backups string) (string, error) {
	r, exists, err := readSettings(f.Path)
	if err != nil {
		return "", err
	}
	if !exists {
		return fmt.Sprintf("hooks %s: nothing to remove (%s missing)", f.Name, f.Path), nil
	}
	ev, err := f.Events(r, false)
	if err != nil {
		return "", fmt.Errorf("%s: %v; nothing written", f.Path, err)
	}
	var removedOnes []string
	if ev != nil {
		removedOnes = RemoveIf(ev, match)
	}
	if len(removedOnes) == 0 {
		return fmt.Sprintf("hooks %s: nothing to remove (%s)", f.Name, f.Path), nil
	}
	saved, err := machine.Backup(f.Path, backups)
	if err != nil {
		return "", fmt.Errorf("cannot back up %s (%v): nothing written", f.Path, err)
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(f.Path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := machine.WriteAtomic(f.Path, []byte(pyjson.Dumps(r, 2)+"\n"), mode); err != nil {
		return "", err
	}
	return fmt.Sprintf("hooks %s: %d entry(ies) from previous installation removed from %s, backup %s",
		f.Name, len(removedOnes), f.Path, saved), nil
}
