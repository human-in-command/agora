package installation

// The instruction files of the selected repositories that still describe
// Agora v1. Finding (on a Windows machine): the AGENTS.md of a repository
// told the agent that Agora had no authentication and forbade it to identify
// itself otherwise than by `X-Agora-Agent`; the old skill is not the only
// source of outdated instructions.
//
// Reporting only: read only, no file opened for writing, nothing is
// rewritten. A symbolic link is never followed.
//
// The step uses the connector's detection (perimes.Guides) — the instruction
// files of the root, those they import by `@path` under the root, those of
// the parent folders up to the home directory, and the patterns of the old
// Agora (stale.Patterns) instead of the v1 marks alone: a repository's
// `regles.md`, imported by `@AGENT_GUIDES/regles.md` and describing
// `agora-watch.sh` and `AGORA_AUTHOR`, went unnoticed.

import (
	"fmt"
	"sort"
	"strings"

	"agora/connector/internal/connector"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/stale"
)

// LinesText: "l. 3, 8, 12" (empty: no line).
func LinesText(l []int) string {
	if len(l) == 0 {
		return ""
	}
	n := make([]string, len(l))
	for i, x := range l {
		n[i] = fmt.Sprint(x)
	}
	return " l. " + strings.Join(n, ", ")
}

// ListInstructions: one line per guide of the `depots` that describes the
// old Agora (perimes.Guides, `home`: the home directory, where the walk up
// the parents stops), in the order of repositories then files.
func ListInstructions(repos []string, home string) []string {
	var out []string
	for _, p := range stale.Guides(repos, home) {
		out = append(out, fmt.Sprintf("%s%s: describes legacy Agora (%s), review recommended",
			p.Path, LinesText(p.Lines), strings.Join(p.Patterns, ", ")))
	}
	return out
}

// ExplicitRepositories: the repositories declared by hand
// (`outils.<outil>.depots` of config.json) of the selected tools, existing,
// real paths, without duplicate. They are the only ones a Windows machine
// knows.
func ExplicitRepositories(conf *pyjson.Object, retained map[string]bool) []string {
	var out []string
	seenSet := map[string]bool{}
	tools := pyjson.Obj(conf.Get("outils"))
	for _, name := range tools.Keys() {
		if !retained[name] {
			continue
		}
		dep := pyjson.Obj(pyjson.Obj(tools.Get(name)).Get("depots"))
		for _, k := range dep.Keys() {
			real := machine.RealPath(machine.Expand(pyjson.Str(dep.Get(k))))
			if machine.IsDir(real) && !seenSet[real] {
				seenSet[real] = true
				out = append(out, real)
			}
		}
	}
	return out
}

// rootRepositories: the git repositories under the selected roots
// (`gardee`), sorted, without duplicate.
func rootRepositories(rules *contract.Rules, kept func(string) bool) []string {
	if rules == nil {
		return nil
	}
	seenSet := map[string]bool{}
	for _, r := range rules.Roots {
		if !kept(r) {
			continue
		}
		sub := *rules
		sub.Roots = []string{r}
		for _, d := range machine.FindRepositories(&sub, nil) {
			seenSet[d] = true
		}
	}
	out := make([]string, 0, len(seenSet))
	for d := range seenSet {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// reportInstructions: the step at the end of the installation — displayed
// only if there is something to review. `keptRoot`: is the root
// selected?
func (in *installation) reportInstructions(retained map[string]bool, keptRoot func(string) bool, av *Progress) {
	conf := in.localConf()
	rules := connector.New(conf, "", in.o.Computer, silent).RawRules()
	repos := append(rootRepositories(rules, keptRoot), ExplicitRepositories(conf, retained)...)
	lines := ListInstructions(repos, machine.PersonalFolder())
	if len(lines) == 0 {
		return
	}
	av.Start("Instructions des projets")
	for _, l := range lines {
		av.Row(l)
		av.Report("instructions : " + l)
	}
	av.Succeed()
}
