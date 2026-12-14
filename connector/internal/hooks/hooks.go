package hooks

// Pointer 2: the tools' hooks. What this file carries is generic to any tool
// whose settings have the form `[{matcher?, hooks: [{type, command, …}]}]`
// per event (Claude Code: `hooks.<Event>`; ZCode: `hooks.events.<Event>`):
// the merge follows that of `agora-install` — other settings and other hooks
// kept as they are (key order included), no duplicate, an already installed
// hook updated in place. What is specific to a tool (its events, the exact
// form of its entry, its file) lives in `tools/<tool>`.

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// Hook: a wanted entry.
type Hook struct {
	Event   string
	Matcher string // "": none
	Command string
	Timeout int // s; 0: the tool's own
}

var reOurs = regexp.MustCompile(`(?:\.odea[/\\]bin[/\\]odea|\.agora[/\\]bin[/\\]agora)(\.exe)?['"]? (cale|shim) `)

// IsOurs: does the command call the Go binary's hook shim?
func IsOurs(cmd string) bool { return reOurs.MatchString(cmd) }

var reShellSafe = regexp.MustCompile(`^[A-Za-z0-9/._+:@%=-]+$`)

// Quote: a path for a shell line (between single quotes if needed).
func Quote(p string) string {
	if reShellSafe.MatchString(p) {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// QuoteCmd: a path for a cmd.exe command line — always between double
// quotes, the only ones cmd understands (Quote's single quotes would be part
// of the program name there). A Windows path carries no `"`; if it did, it
// would be doubled.
func QuoteCmd(p string) string {
	return `"` + strings.ReplaceAll(p, `"`, `""`) + `"`
}

// QuoteFor: the quoting of the binary for the tool that runs the hook.
// `viaCmd`: the tool passes the command to cmd.exe on Windows (ZCode);
// otherwise its shell is POSIX everywhere (Claude Code, Cursor) and Quote
// stays in charge. Outside Windows, cmd is not involved.
func QuoteFor(p, goos string, viaCmd bool) string {
	if viaCmd && goos == "windows" {
		return QuoteCmd(p)
	}
	return Quote(p)
}

func matcherOf(g *pyjson.Object) string {
	s, _ := g.Get("matcher").(string)
	return s
}

// Merge: puts the wanted hooks `voulus` into `ev` (the events object,
// modified in place), removes our extra entries. Error if the shape does not
// allow merging without breaking anything (nothing is then to be written).
func Merge(ev *pyjson.Object, wanted []Hook, build func(Hook) *pyjson.Object) error {
	return MergeMatching(ev, wanted, build, IsOurs)
}

// MergeMatching: Merge with the caller's own notion of "our entry" — a tool whose
// settings may hold our hooks installed from another binary path (or in the legacy
// `cale` form) recognizes them all, so exactly one entry per event remains.
func MergeMatching(ev *pyjson.Object, wanted []Hook, build func(Hook) *pyjson.Object, ours func(string) bool) error {
	for _, v := range wanted {
		if x := ev.Get(v.Event); x != nil {
			if _, ok := x.([]any); !ok {
				return fmt.Errorf("`%s` is not a list", v.Event)
			}
		}
	}
	byEvent := map[string]*Hook{}
	for i := range wanted {
		byEvent[wanted[i].Event] = &wanted[i]
	}
	place := map[string]bool{}
	for _, evt := range ev.Keys() {
		groups, ok := ev.Get(evt).([]any)
		if !ok {
			continue // not a list: not ours, left as is
		}
		var guard []any
		empty := false
		for _, gv := range groups {
			g := pyjson.Obj(gv)
			if g == nil || pyjson.List(g.Get("hooks")) == nil {
				guard = append(guard, gv)
				continue
			}
			var hooksL []any
			touched := false
			for _, hv := range pyjson.List(g.Get("hooks")) {
				h := pyjson.Obj(hv)
				cmd, _ := h.Get("command").(string)
				if h == nil || !ours(cmd) {
					hooksL = append(hooksL, hv)
					continue
				}
				touched = true
				v := byEvent[evt]
				alone := len(pyjson.List(g.Get("hooks"))) == 1
				if v != nil && !place[evt] && (matcherOf(g) == v.Matcher || alone) {
					// Updated here: the position is kept (the hook shim
					// before the other hooks of the same event, as today).
					if alone {
						if v.Matcher == "" {
							g.Del("matcher")
						} else {
							g.Set("matcher", v.Matcher)
						}
					}
					n := build(*v)
					for _, k := range h.Keys() { // our extra settings (async…) kept
						if !n.Has(k) && k != "timeout" {
							n.Set(k, h.Get(k))
						}
					}
					hooksL = append(hooksL, n)
					place[evt] = true
				}
			}
			if touched && len(hooksL) == 0 {
				empty = true
				continue
			}
			if touched {
				if hooksL == nil {
					hooksL = []any{}
				}
				g.Set("hooks", hooksL)
			}
			guard = append(guard, g)
		}
		if empty && len(guard) == 0 {
			ev.Del(evt)
			continue
		}
		if guard == nil {
			guard = []any{}
		}
		ev.Set(evt, guard)
	}
	for _, v := range wanted {
		if place[v.Event] {
			continue
		}
		g := pyjson.New()
		if v.Matcher != "" {
			g.Set("matcher", v.Matcher)
		}
		g.Set("hooks", []any{build(v)})
		ev.Set(v.Event, append(pyjson.List(ev.Get(v.Event)), g))
	}
	return nil
}

// -- the tools' files
// ---------------------------------------------------------------

// ToolFile: a tool settings file and the access to its events.
type ToolFile struct {
	Name    string // claude, zcode
	Path    string
	Factory func(Hook) *pyjson.Object
	// Events: the events object in the root (created if missing); nil
	// and an error if the shape is unexpected.
	Events func(root *pyjson.Object, create bool) (*pyjson.Object, error)
	// Merge: the merge specific to the shape of the tool's events (Cursor:
	// a flat list `[{command}]` per event); nil: Merge, the form
	// `[{matcher?, hooks: […]}]`.
	Merge func(ev *pyjson.Object, wanted []Hook, build func(Hook) *pyjson.Object) error
}

// merge: the tool's merge, Merge by default.
func (f ToolFile) merge(ev *pyjson.Object, wanted []Hook) error {
	if f.Merge != nil {
		return f.Merge(ev, wanted, f.Factory)
	}
	return Merge(ev, wanted, f.Factory)
}

// SubObject: `r[cle]`, created (empty, or with `init`) if `creer` and
// missing.
func SubObject(r *pyjson.Object, key string, create bool, init func(*pyjson.Object)) (*pyjson.Object, error) {
	v := r.Get(key)
	if v == nil {
		if !create {
			return nil, nil
		}
		o := pyjson.New()
		if init != nil {
			init(o)
		}
		r.Set(key, o)
		return o, nil
	}
	o := pyjson.Obj(v)
	if o == nil {
		return nil, fmt.Errorf("`%s` is not an object", key)
	}
	return o, nil
}

// ErrUnreadable: a settings file that is not a JSON object.
var ErrUnreadable = errors.New("unreadable settings")

func readSettings(path string) (*pyjson.Object, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyjson.New(), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(string(b)) == "" {
		return pyjson.New(), true, nil
	}
	v, err := pyjson.Load(b)
	if err != nil || pyjson.Obj(v) == nil {
		return nil, true, fmt.Errorf("%w: %s is not a valid JSON object, nothing written", ErrUnreadable, path)
	}
	return pyjson.Obj(v), true, nil
}

// InstallHooks: merges `voulus` (empty: remove our hooks) into the file, a
// backup before any write, nothing written if nothing changes. Returns what
// was done (one line).
func (f ToolFile) InstallHooks(wanted []Hook, backups string) (string, error) {
	r, exists, err := readSettings(f.Path)
	if err != nil {
		return "", err
	}
	if !exists && len(wanted) == 0 {
		return fmt.Sprintf("hooks %s: nothing to remove (%s missing)", f.Name, f.Path), nil
	}
	before := pyjson.Dumps(r, 2)
	ev, err := f.Events(r, len(wanted) > 0)
	if err != nil {
		return "", fmt.Errorf("%s: %v; nothing written", f.Path, err)
	}
	if ev != nil {
		if err = f.merge(ev, wanted); err != nil {
			return "", fmt.Errorf("%s: %v; nothing written", f.Path, err)
		}
	}
	after := pyjson.Dumps(r, 2)
	if after == before {
		if len(wanted) == 0 {
			return fmt.Sprintf("hooks %s: none, nothing to remove (%s)", f.Name, f.Path), nil
		}
		return fmt.Sprintf("hooks %s: already in place (%s)", f.Name, f.Path), nil
	}
	saved := ""
	if exists {
		if saved, err = machine.Backup(f.Path, backups); err != nil {
			return "", fmt.Errorf("cannot back up %s (%v): nothing written", f.Path, err)
		}
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(f.Path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := machine.WriteAtomic(f.Path, []byte(after+"\n"), mode); err != nil {
		return "", err
	}
	what := "installed"
	if len(wanted) == 0 {
		what = "removed"
	}
	l := fmt.Sprintf("hooks %s: %s (%s)", f.Name, what, f.Path)
	if saved != "" {
		l += ", backup " + saved
	}
	return l, nil
}

// VerifyHooks: "" if the wanted hooks are all in place, otherwise what is
// missing.
func (f ToolFile) VerifyHooks(wanted []Hook) string {
	r, exists, err := readSettings(f.Path)
	if err != nil {
		return err.Error()
	}
	if !exists {
		return f.Path + " absent"
	}
	ev, err := f.Events(r, false)
	if err != nil {
		return err.Error()
	}
	if ev == nil {
		if len(wanted) == 0 {
			return ""
		}
		return "no hooks in " + f.Path
	}
	copied := pyjson.Dumps(r, 2)
	if err := f.merge(ev, wanted); err != nil {
		return err.Error()
	}
	if pyjson.Dumps(r, 2) != copied {
		return "hooks need to be reinstalled in " + f.Path
	}
	return ""
}

// State: the summary line of a hooks file (`odea install`, the pointers):
// "in place", "<path> missing", "none (tool not wired)", or "incomplete
// (<path>)".
func State(f ToolFile, wanted []Hook) string {
	switch {
	case !machine.IsRegularFile(f.Path):
		return f.Path + " missing"
	case f.VerifyHooks(wanted) == "":
		return "in place"
	case f.VerifyHooks(nil) == "":
		return "none (tool not wired)"
	default:
		return "incomplete (" + f.Path + ")"
	}
}
