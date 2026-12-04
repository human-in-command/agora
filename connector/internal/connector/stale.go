package connector

// What, on the machine, still describes the old Agora — the skills each
// served tool reads and the guides of its repositories (package perimes).
// Detected at the pace of discovery (end of Reread), never at each session;
// declared with the installation (`stale` of PUT /api/v3/connector/installations),
// which the welcome sheet reads; served to `agora etat` by the `outils`
// signal. Reporting only: nothing is erased or rewritten.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/stale"
)

// detectStale: for each served tool, its skills (contract.SkillsRead) and
// the guides of the repositories of its last discovery, perimes.Max at most;
// true if something changed.
func (c *Connector) detectStale() bool {
	home := machine.PersonalFolder()
	newList := map[string][]stale.Finding{}
	var report []string
	for _, name := range c.ServedTools() {
		var l []stale.Finding
		if s, ok := c.tool(name).(contract.SkillsRead); ok {
			l = append(l, stale.Skills(s.SkillDirs())...)
		}
		c.mu.Lock()
		var paths []string
		for _, d := range c.repos[name].detail {
			paths = append(paths, d.Path)
		}
		c.mu.Unlock()
		l = append(l, stale.Guides(paths, home)...)
		if len(l) > stale.Max {
			l = l[:stale.Max]
		}
		newList[name] = l
		if len(l) > 0 {
			report = append(report, fmt.Sprintf("%s %d", name, len(l)))
		}
	}
	c.mu.Lock()
	change := !reflect.DeepEqual(c.perimes, newList)
	c.perimes = newList
	c.mu.Unlock()
	if change {
		if len(report) == 0 {
			c.Journal("stale: no legacy Agora files")
		} else {
			c.Journal("perimes : fichiers de l'ancien Agora : " + strings.Join(report, ", "))
		}
	}
	return change
}

// Stale: what the last detection found for tool `nom`.
func (c *Connector) Stale(name string) []stale.Finding {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]stale.Finding(nil), c.perimes[name]...)
}

func anyList[T any](l []T) []any {
	out := make([]any, len(l))
	for i, x := range l {
		out[i] = x
	}
	return out
}

// staleViewOf: the declared form, `{kind, path, repository, lines, reasons}`
// and NO other field (the server route is `extra=forbid`).
func staleViewOf(l []stale.Finding) []any {
	out := []any{}
	for _, p := range l {
		out = append(out, pyjson.O("kind", p.Kind, "path", p.Path, "repository", textOrNone(p.Repository),
			"lines", anyList(p.Lines), "reasons", anyList(p.Patterns)))
	}
	return out
}

// StaleView: for `agora etat`, each file once, with the tools that read it,
// sorted by path.
func (c *Connector) StaleView() []any {
	type entry struct {
		p     stale.Finding
		tools []any
	}
	par := map[string]*entry{}
	for _, name := range c.ServedTools() {
		for _, p := range c.Stale(name) {
			if e, ok := par[p.Path]; ok {
				e.tools = append(e.tools, name)
				continue
			}
			par[p.Path] = &entry{p, []any{name}}
		}
	}
	paths := make([]string, 0, len(par))
	for k := range par {
		paths = append(paths, k)
	}
	sort.Strings(paths)
	out := []any{}
	for _, k := range paths {
		e := par[k]
		out = append(out, pyjson.O("kind", e.p.Kind, "path", e.p.Path, "lines", anyList(e.p.Lines),
			"reasons", anyList(e.p.Patterns), "tools", e.tools))
	}
	return out
}

// StaleLines: the "Périmés sur cette machine" section of `agora etat`,
// one file per line with its lines and patterns.
func StaleLines(view []any) []string {
	if len(view) == 0 {
		return []string{"stale on this machine: none"}
	}
	out := []string{fmt.Sprintf("Stale on this machine (%d): they describe the old Agora; the welcome sheet and agora help are authoritative", len(view))}
	for _, x := range view {
		o := pyjson.Obj(x)
		l := "  " + pyjson.Str(o.Get("path"))
		var lines []string
		for _, n := range pyjson.List(o.Get("lines")) {
			lines = append(lines, fmt.Sprint(n))
		}
		if len(lines) > 0 {
			l += " l. " + strings.Join(lines, ", ")
		}
		var patterns, tools []string
		for _, m := range pyjson.List(o.Get("reasons")) {
			patterns = append(patterns, pyjson.Str(m))
		}
		for _, m := range pyjson.List(o.Get("tools")) {
			tools = append(tools, pyjson.Str(m))
		}
		what := "Agora skill"
		if len(patterns) > 0 {
			what = strings.Join(patterns, ", ")
		}
		l += ": " + what
		if len(tools) > 0 {
			l += " (" + pyjson.Str(o.Get("kind")) + ", " + strings.Join(tools, ", ") + ")"
		}
		out = append(out, l)
	}
	return out
}
