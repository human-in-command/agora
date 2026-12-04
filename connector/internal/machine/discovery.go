//go:build !windows

package machine

// Repository discovery and the bounds of the browser, ported as is from
// `agora_machine.py`: functions on POSIX paths, nothing specific to an
// installation — the folders of past sessions, and the git repositories
// under ROOTS, to a bounded depth, outside exclusions.
//
// This whole file assumes POSIX paths (joindre, decouper, Base, Dir:
// paths_unix.go). Windows has its own discovery
// (discovery_windows_pure.go, discovery_windows.go); Pair and Row, used
// outside `machine`, are declared apart (discovery_types.go), and what is
// common to both (reading the configuration, Name) lives in
// discovery_common.go.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// DiscoveryConf follows `conf_decouverte`: the `decouverte` section of the
// configuration, completed with its defaults; nil if `"decouverte": false`.
func DiscoveryConf(conf *pyjson.Object) *contract.Rules {
	var raw any = pyjson.New()
	if conf.Has("decouverte") {
		raw = conf.Get("decouverte")
	}
	if b, ok := raw.(bool); ok && !b {
		return nil
	}
	d := pyjson.Obj(raw)
	if d == nil {
		d = pyjson.New()
	}
	fallback := !pyjson.Truthy(d.Get("racines"))
	var sources []string
	if fallback {
		sources = []string{PersonalFolder()}
	} else {
		sources = iterate(d.Get("racines"))
	}
	roots := []string{}
	for _, r := range sources {
		c := Canonical(r)
		if c != "/" && IsDir(c) && !contract.Contains(roots, c) {
			roots = append(roots, c)
		}
	}
	prof := Depth
	if d.Has("profondeur") {
		if n, ok := pyInt(d.Get("profondeur")); ok {
			prof = n
		}
	}
	period := DiscoveryS
	if v := d.Get("toutes_les_s"); pyjson.Truthy(v) {
		if f, ok := pyFloat(v); ok {
			period = f
		}
	}
	excl := Exclusions
	if d.Get("exclusions") != nil {
		excl = iterate(d.Get("exclusions"))
	}
	sessions := true
	if d.Has("sessions") {
		sessions = pyjson.Truthy(d.Get("sessions"))
	}
	return &contract.Rules{
		Roots:        roots,
		DefaultRoots: fallback,
		Depth:        max(0, min(MaxDepth, prof)),
		Exclusions:   append([]string(nil), excl...),
		Hidden:       pyjson.Truthy(d.Get("caches")),
		Sessions:     sessions,
		EveryS:       math.Max(MinDiscoveryS, period),
	}
}

// IsExcluded follows `exclu`: hidden (name with `.`, except caches), name
// matching a pattern, or path under an absolute exclusion (`/…` or `~…`).
func IsExcluded(path string, r *contract.Rules, hidden bool) bool {
	name := Base(path)
	if strings.HasPrefix(name, ".") && !hidden {
		return true
	}
	for _, pattern := range r.Exclusions {
		if strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, "~") {
			m := Canonical(pattern)
			if path == m || strings.HasPrefix(path, strings.TrimRight(m, "/")+"/") {
				return true
			}
		} else if Fnmatch(name, pattern) {
			return true
		}
	}
	return false
}

// UnderRoot follows `sous_racine`: the root that contains `chemin` (already
// canonical), by components; "" otherwise.
func UnderRoot(path string, roots []string) (string, bool) {
	for _, r := range roots {
		if path == r || strings.HasPrefix(path, strings.TrimRight(r, "/")+"/") {
			return r, true
		}
	}
	return "", false
}

// AllowedPath follows `chemin_permis`: the REAL path of a folder under an
// allowed root, of which no component under the root is excluded.
func AllowedPath(path string, r *contract.Rules) (string, bool) {
	if !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
		return "", false
	}
	real := RealPath(path)
	root, ok := UnderRoot(real, r.Roots)
	if !ok || !IsDir(real) {
		return "", false
	}
	current := root
	for _, part := range strings.Split(real[len(root):], "/") {
		if part == "" {
			continue
		}
		current = joinPath(current, part)
		if IsExcluded(current, r, r.Hidden) {
			return "", false
		}
	}
	return real, true
}

// ExcludedUnder: is a component of `reel` under `base` (its ancestor) excluded —
// hidden, pattern, absolute exclusion? Like the loop of AllowedPath, but
// from `base`: a subfolder of a worktree (kept under `.claude/`) is worth
// what a subfolder of a repository is worth.
func ExcludedUnder(base, real string, r *contract.Rules) bool {
	if r == nil {
		r = &contract.Rules{}
	}
	current := base
	for _, part := range strings.Split(strings.TrimPrefix(real, base), "/") {
		if part == "" {
			continue
		}
		current = joinPath(current, part)
		if IsExcluded(current, r, r.Hidden) {
			return true
		}
	}
	return false
}

// GitNature follows `nature_git`: `depot` (.git folder), `worktree` (.git
// file), "" (no .git).
func GitNature(path string) string {
	g := joinPath(path, ".git")
	if IsDir(g) {
		return "depot"
	}
	if IsRegularFile(g) {
		return "worktree"
	}
	return ""
}

// RepositoryOf follows `depot_de`: the repository where a session was working.
func RepositoryOf(cwd string) (string, bool) {
	if !filepath.IsAbs(cwd) {
		return "", false
	}
	real := RealPath(cwd)
	if !IsDir(real) {
		return "", false
	}
	seenWorktree := false
	d := real
	for {
		switch GitNature(d) {
		case "depot":
			return d, true
		case "worktree":
			seenWorktree = true
		}
		parent := Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	home := PersonalFolder()
	if seenWorktree || real == "/" || real == RealPath(home) {
		return "", false
	}
	return real, true
}

// FindRepositories follows `chercher_depots`: the git repositories under the
// roots, breadth first, to a bounded depth, without following links or going
// down into a repository, bounded to MaxVisits folders read. Sorted.
func FindRepositories(r *contract.Rules, journal func(string)) []string {
	type step struct {
		d    string
		prof int
	}
	var file []step
	for _, x := range r.Roots {
		file = append(file, step{x, 0})
	}
	seenSet := map[string]bool{}
	visits := 0
	for len(file) > 0 && visits < MaxVisits {
		p := file[0]
		file = file[1:]
		visits++
		if GitNature(p.d) == "depot" {
			seenSet[p.d] = true
			continue
		}
		if p.prof >= r.Depth {
			continue
		}
		entries, err := os.ReadDir(p.d)
		if err != nil {
			continue
		}
		var children []string
		for _, e := range entries {
			if !e.IsDir() { // os.ReadDir: lstat, a link is not a folder
				continue
			}
			c := joinPath(p.d, e.Name())
			if !IsExcluded(c, r, r.Hidden) {
				children = append(children, c)
			}
		}
		sort.Strings(children)
		for _, c := range children {
			file = append(file, step{c, p.prof + 1})
		}
	}
	if len(file) > 0 {
		if journal != nil {
			journal(fmt.Sprintf("decouverte : arretee apres %d dossiers lus (borne)", MaxVisits))
		}
	}
	out := make([]string, 0, len(seenSet))
	for d := range seenSet {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// Discover follows `decouvrir`: the configuration, then past sessions (from
// the most recent), then the roots; a path only appears once.
func Discover(r *contract.Rules, sessionFolders []string, explicitList []Pair, journal func(string)) []Row {
	seenSet := map[string]bool{}
	var lines []Row
	for _, e := range explicitList {
		real := RealPath(Expand(e.Path))
		if IsDir(real) && !seenSet[real] {
			seenSet[real] = true
			lines = append(lines, Row{Name: e.Name, Path: real, Source: "configuration"})
		}
	}
	taken := map[string]bool{}
	for _, l := range lines {
		taken[l.Name] = true
	}
	if r != nil {
		var sessions []string
		if r.Sessions {
			for _, c := range sessionFolders {
				d, _ := RepositoryOf(c)
				sessions = append(sessions, d)
			}
		}
		for _, src := range []struct {
			name  string
			paths []string
		}{{"session", sessions}, {"racine", FindRepositories(r, journal)}} {
			var freshOnes []string
			for _, c := range src.paths {
				if c != "" && !seenSet[c] && !IsExcluded(c, r, true) {
					seenSet[c] = true
					freshOnes = append(freshOnes, c)
				}
			}
			for _, p := range Name(freshOnes, taken) {
				taken[p.Name] = true
				lines = append(lines, Row{Name: p.Name, Path: p.Path, Source: src.name})
			}
		}
	}
	return lines
}

// ListDir follows `lister_dossier`: the subfolders of `chemin` (empty:
// the roots), never outside the roots. Error: *contract.Refusal. Returns a
// *contract.Tree (typed — neither pyjson nor `any`: the formatting for Agora
// lives at the edge, at the caller).
func ListDir(path string, r *contract.Rules, approved func(string) bool) (*contract.Tree, error) {
	type entry struct {
		name, path string
		repo       bool
	}
	var entries []entry
	var current, parent string
	if path == "" {
		for _, x := range r.Roots {
			entries = append(entries, entry{x, x, GitNature(x) == "depot"})
		}
	} else {
		c, ok := AllowedPath(path, r)
		if !ok {
			return nil, contract.NewRefusal("%q is not an allowed folder (outside roots %s, excluded, or missing)",
				path, strings.Join(r.Roots, ", "))
		}
		current = c
		root, _ := UnderRoot(c, r.Roots)
		if c != root {
			parent = Dir(c)
		}
		readList, err := os.ReadDir(c)
		if err != nil {
			return nil, contract.NewRefusal("%q unreadable (%s)", c, errorName(err))
		}
		for _, e := range readList {
			p := joinPath(c, e.Name())
			if !IsDir(p) { // is_dir(follow_symlinks=True)
				continue
			}
			if IsExcluded(p, r, r.Hidden) {
				continue
			}
			target, ok := AllowedPath(p, r)
			if !ok {
				continue
			}
			entries = append(entries, entry{e.Name(), target, GitNature(target) == "depot"})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			return strings.ToLower(entries[i].name) < strings.ToLower(entries[j].name)
		})
	}
	truncated := len(entries) > MaxEntries
	if truncated {
		entries = entries[:MaxEntries]
	}
	list := make([]contract.DirEntry, 0, len(entries))
	for _, e := range entries {
		d := contract.DirEntry{Name: e.name, Path: e.path, Repository: e.repo}
		if approved != nil {
			d.ToApprove, d.WithToApprove = !approved(e.path), true
		}
		list = append(list, d)
	}
	out := &contract.Tree{Path: current, Parent: parent, Entries: list, Truncate: truncated,
		Repository: current != "" && GitNature(current) == "depot"}
	if approved != nil && current != "" {
		out.ToApprove, out.WithToApprove = !approved(current), true
	}
	return out, nil
}
