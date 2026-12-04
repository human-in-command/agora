package machine

// Repository discovery on Windows, according to the specification measured
// on a real Windows machine: pure logic on Windows paths, the disk and git
// injected (WindowsDisk) — compiled everywhere, and tested on Linux.
// discovery_windows.go plugs it into the real disk.
//
//   - roots: %USERPROFILE% and, if it exists, <system drive>\Sources, plus those of `decouverte.racines` in config.json; never all drives, never a volume whose name suggests the cloud;
//   - pruning: the common exclusions and the Windows ones (WindowsExclusions), the OneDrive folders of the environment, reparse points (junctions, links);
//   - depth WindowsDepth; we do not go down into a folder that has a `.git` (folder or file);
//   - validation by `git rev-parse --show-toplevel --git-common-dir`; a worktree is a repository of its own, attached to its main one;
//   - normalized paths (WindowsPath), compared without case (WindowsKey), displayed with the disk's spelling;
//   - names: Name, as on Unix (`parent-name` in case of duplicate).

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// WindowsDepth: the default depth on Windows (measured on a real
// machine: 6 finds as many repositories as 12, in 1.5 s instead of 7.5 s).
const WindowsDepth = 6

// WindowsExclusions: added to the common exclusions on Windows. The patterns
// with `~\` are under the profile (the repositories of tools: Scoop, Cargo,
// Go modules); the others are folder names, compared without case.
var WindowsExclusions = []string{"AppData", "$RECYCLE.BIN", "System Volume Information", ".venv",
	"OneDrive*", "Google Drive*", "Dropbox*", "iCloud*", `~\scoop`, `~\.cargo`, `~\go\pkg`}

// OneDriveVariables: the OneDrive folders Windows announces in the
// environment, always excluded.
var OneDriveVariables = []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"}

// WindowsPath: the normalized spelling of an absolute Windows path with a
// drive letter, wherever it comes from — `C:\…` (Windows), `C:/…` (git),
// `/c/…` (Git Bash), `/c:/…` (Cursor URI): `\` separators, uppercase letter,
// no final `\` (except `C:\`), no empty or `.` component; the case of the
// rest kept. "" if it is not one (relative, `C:relative`, `\\server\…`,
// `\\?\…`, `..`, null character).
func WindowsPath(p string) string {
	var letter byte
	var rest string
	switch {
	case len(p) >= 3 && isLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/'):
		letter, rest = p[0], p[3:]
	case len(p) >= 4 && p[0] == '/' && isLetter(p[1]) && p[2] == ':' && p[3] == '/':
		letter, rest = p[1], p[4:]
	case len(p) >= 2 && p[0] == '/' && isLetter(p[1]) && (len(p) == 2 || p[2] == '/'):
		letter, rest = p[1], p[2:]
	default:
		return ""
	}
	if strings.ContainsRune(rest, 0) {
		return ""
	}
	var parts []string
	for _, x := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		switch x {
		case ".":
			continue
		case "..":
			return ""
		}
		parts = append(parts, x)
	}
	return strings.ToUpper(string(letter)) + `:\` + strings.Join(parts, `\`)
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// WindowsKey: the comparison key of a Windows path (NTFS ignores case); ""
// if it is not one.
func WindowsKey(p string) string { return strings.ToLower(WindowsPath(p)) }

// RepositoryKey: the key of a repository in the machine's choices, the same as
// the server's `cle_depot` — a POSIX path cleaned, a Windows path through
// WindowsKey (without case); never `/` nor a drive root; "" if it is not an
// absolute path. A path with `/` stays POSIX (no Git Bash `/c/…` reading:
// the key does not depend on the machine that computes it).
func RepositoryKey(p string) string {
	if strings.HasPrefix(p, "/") {
		if strings.ContainsRune(p, 0) {
			return ""
		}
		if c := path.Clean(p); c != "/" {
			return c
		}
		return ""
	}
	if k := WindowsKey(p); len(k) > 3 {
		return k
	}
	return ""
}

// UnderRepositoryRoot (B): the root (among `racines`, as Agora names them) that
// contains repository `depot`, by components, on any machine: POSIX as is,
// Windows without case; a POSIX path is never under a Windows root, nor the
// reverse. The counterpart of the server's `sous_racine`.
func UnderRepositoryRoot(repo string, roots []string) (string, bool) {
	k := RepositoryKey(repo)
	if k == "" {
		return "", false
	}
	windows := !strings.HasPrefix(k, "/")
	for _, r := range roots {
		rk, sep := "", "/"
		switch {
		case strings.HasPrefix(r, "/") && !windows:
			rk = path.Clean(r)
		case !strings.HasPrefix(r, "/") && windows:
			rk, sep = WindowsKey(r), `\`
		}
		if rk != "" && (k == rk || strings.HasPrefix(k, strings.TrimSuffix(rk, sep)+sep)) {
			return r, true
		}
	}
	return "", false
}

// windowsBase, windowsDir, joinWindows: on an already normalized path.
func windowsBase(p string) string {
	if len(p) <= 3 {
		return ""
	}
	return p[strings.LastIndexByte(p, '\\')+1:]
}

func windowsDir(p string) string {
	i := strings.LastIndexByte(p, '\\')
	if i <= 2 {
		return p[:min(len(p), 3)]
	}
	return p[:i]
}

func joinWindows(a, b string) string {
	if strings.HasSuffix(a, `\`) {
		return a + b
	}
	return a + `\` + b
}

// subKey: is `cle` equal to `racine` or below it, by components?
func subKey(key, root string) bool {
	return key == root || strings.HasPrefix(key, strings.TrimSuffix(root, `\`)+`\`)
}

// UnderWindowsRoot follows UnderRoot: the root that contains `chemin`,
// without case, by components; "" otherwise.
func UnderWindowsRoot(path string, roots []string) (string, bool) {
	c := WindowsKey(path)
	if c == "" {
		return "", false
	}
	for _, r := range roots {
		if k := WindowsKey(r); k != "" && subKey(c, k) {
			return r, true
		}
	}
	return "", false
}

// expandWindows: `~`, `~\…` and `~/…` under the profile.
func expandWindows(p, profile string) string {
	if p == "~" || strings.HasPrefix(p, `~\`) || strings.HasPrefix(p, "~/") {
		return profile + p[1:]
	}
	return p
}

// IsExcludedWindows follows IsExcluded: hidden (name with `.`, except caches), name
// matching a pattern (without case), or path under an absolute exclusion
// (`C:\…`, `~\…`).
func IsExcludedWindows(path string, r *contract.Rules, hidden bool, profile string) bool {
	name := windowsBase(WindowsPath(path))
	if strings.HasPrefix(name, ".") && !hidden {
		return true
	}
	key := WindowsKey(path)
	for _, pattern := range r.Exclusions {
		if m := WindowsKey(expandWindows(pattern, profile)); m != "" {
			if key != "" && subKey(key, m) {
				return true
			}
		} else if !strings.HasPrefix(pattern, "~") && Fnmatch(strings.ToLower(name), strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

// CloudVolume: does the name of a volume suggest a cloud drive? (Google
// Drive for desktop calls itself a "fixed disk": only its name gives it
// away.)
func CloudVolume(name string) bool {
	n := strings.ToLower(name)
	for _, x := range []string{"google drive", "onedrive", "dropbox", "icloud"} {
		if strings.Contains(n, x) {
			return true
		}
	}
	return false
}

// WindowsEnv: what WindowsDiscoveryConf reads from the system, injected.
type WindowsEnv struct {
	Profile string              // %USERPROFILE%
	Drive   string              // %SystemDrive% ("C:")
	Exists  func(string) bool   // a folder
	Cloud   func(string) bool   // on a cloud volume (CloudVolume)
	Env     func(string) string // os.Getenv
}

// WindowsDiscoveryConf follows DiscoveryConf on Windows: nil if
// `"decouverte": false`. The roots of the configuration are ADDED to the
// default roots; past sessions are not used (not ported); the period is that
// of Unix.
func WindowsDiscoveryConf(conf *pyjson.Object, e WindowsEnv) *contract.Rules {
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
	reader := e.Drive
	if reader == "" {
		reader = "C:"
	}
	sources := []string{e.Profile, reader + `\Sources`}
	if !fallback {
		sources = append(sources, iterate(d.Get("racines"))...)
	}
	roots, keys := []string{}, map[string]bool{}
	for _, s := range sources {
		c := WindowsPath(expandWindows(s, e.Profile))
		if c == "" || keys[strings.ToLower(c)] || !e.Exists(c) || e.Cloud(c) {
			continue
		}
		keys[strings.ToLower(c)] = true
		roots = append(roots, c)
	}
	prof := WindowsDepth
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
	excl := append(append([]string(nil), Exclusions...), WindowsExclusions...)
	if d.Get("exclusions") != nil {
		excl = iterate(d.Get("exclusions"))
	}
	for _, v := range OneDriveVariables {
		if p := WindowsPath(e.Env(v)); p != "" && !contract.Contains(excl, p) {
			excl = append(excl, p)
		}
	}
	return &contract.Rules{
		Roots:        roots,
		DefaultRoots: fallback,
		Depth:        max(0, min(MaxDepth, prof)),
		Exclusions:   excl,
		Hidden:       pyjson.Truthy(d.Get("caches")),
		Sessions:     false,
		EveryS:       math.Max(MinDiscoveryS, period),
	}
}

// WindowsEntry: a folder entry (os.ReadDir); Reparse: junction, symbolic link,
// mount point (FILE_ATTRIBUTE_REPARSE_POINT).
type WindowsEntry struct {
	Name    string
	Folder  bool
	Reparse bool
}

// WindowsDisk: the disk and git, injected. Git nil: no git on this
// machine, each folder with `.git` counts, without attachment. Stat (lstat,
// without following a reparse point) is only used by the browser
// (ListWindowsDir); nil: no folder is said to be a repository there.
type WindowsDisk struct {
	Read func(folder string) ([]WindowsEntry, error)
	Git  func(folder string) (toplevel, common string, err error)
	Stat func(path string) (WindowsEntry, error)
}

// WindowsRepository: a found repository; Main: the repository of a worktree.
type WindowsRepository struct {
	Path string
	Main string
}

// WindowsGitArguments: the command that validates a repository, the path as
// ONE argument (never in a concatenated line: 22 repositories out of 37 on a
// real machine had a space in their path).
func WindowsGitArguments(folder string) []string {
	return []string{"-C", folder, "rev-parse", "--show-toplevel", "--git-common-dir"}
}

// FindWindowsRepositories follows FindRepositories: breadth first, to a bounded
// depth, without following reparse points or going down into a folder with
// `.git`, bounded to MaxVisits folders read; then validated by git. Sorted
// (without case).
func FindWindowsRepositories(r *contract.Rules, profile string, d WindowsDisk, journal func(string)) []WindowsRepository {
	type step struct {
		d    string
		prof int
	}
	var file []step
	for _, x := range r.Roots {
		if c := WindowsPath(x); c != "" {
			file = append(file, step{c, 0})
		}
	}
	seenSet := map[string]bool{}
	var candidates []string
	visits := 0
	for len(file) > 0 && visits < MaxVisits {
		p := file[0]
		file = file[1:]
		visits++
		entries, err := d.Read(p.d)
		if err != nil {
			continue
		}
		repo := false
		var children []string
		for _, e := range entries {
			if strings.EqualFold(e.Name, ".git") {
				repo = true
				break
			}
			if !e.Folder || e.Reparse {
				continue
			}
			c := joinWindows(p.d, e.Name)
			if !IsExcludedWindows(c, r, r.Hidden, profile) {
				children = append(children, c)
			}
		}
		if repo {
			if k := strings.ToLower(p.d); !seenSet[k] {
				seenSet[k] = true
				candidates = append(candidates, p.d)
			}
			continue
		}
		if p.prof >= r.Depth {
			continue
		}
		sort.Slice(children, func(i, j int) bool { return strings.ToLower(children[i]) < strings.ToLower(children[j]) })
		for _, c := range children {
			file = append(file, step{c, p.prof + 1})
		}
	}
	if len(file) > 0 && journal != nil {
		journal(fmt.Sprintf("decouverte : arretee apres %d dossiers lus (borne)", MaxVisits))
	}
	sort.Slice(candidates, func(i, j int) bool { return strings.ToLower(candidates[i]) < strings.ToLower(candidates[j]) })
	out := []WindowsRepository{}
	for _, c := range candidates {
		if d.Git == nil {
			out = append(out, WindowsRepository{Path: c})
			continue
		}
		high, common, err := d.Git(c)
		if err != nil || WindowsKey(high) != strings.ToLower(c) {
			if journal != nil {
				why := fmt.Sprintf("racine git %q", high)
				if err != nil {
					why = err.Error()
				}
				journal(fmt.Sprintf("decouverte : %s ignore (git : %s)", c, strings.TrimSpace(why)))
			}
			continue
		}
		out = append(out, WindowsRepository{Path: c, Main: windowsPrincipal(c, common)})
	}
	return out
}

// windowsPrincipal: the main repository of a worktree according to its
// `--git-common-dir` (relative to the repository, or absolute); "" for a
// main repository.
func windowsPrincipal(path, common string) string {
	common = strings.TrimSpace(common)
	c := WindowsPath(common)
	if c == "" && common != "" {
		c = WindowsPath(joinWindows(path, common))
	}
	if c == "" || !strings.EqualFold(windowsBase(c), ".git") {
		return ""
	}
	p := windowsDir(c)
	if strings.EqualFold(p, path) {
		return ""
	}
	return p
}

// DiscoverWindows follows Discover: the configuration (`resoudre`: the
// real path of an existing folder), then the roots; a path (without case)
// only appears once. The attached worktrees are said in the log.
func DiscoverWindows(r *contract.Rules, profile string, d WindowsDisk, explicitList []Pair,
	resolve func(string) (string, bool), journal func(string)) []Row {
	seenSet := map[string]bool{}
	var lines []Row
	for _, e := range explicitList {
		real, ok := resolve(e.Path)
		if k := strings.ToLower(real); ok && !seenSet[k] {
			seenSet[k] = true
			lines = append(lines, Row{Name: e.Name, Path: real, Source: "configuration"})
		}
	}
	if r == nil {
		return lines
	}
	taken := map[string]bool{}
	for _, l := range lines {
		taken[l.Name] = true
	}
	var freshOnes []string
	for _, dep := range FindWindowsRepositories(r, profile, d, journal) {
		k := strings.ToLower(dep.Path)
		if seenSet[k] || IsExcludedWindows(dep.Path, r, true, profile) {
			continue
		}
		seenSet[k] = true
		freshOnes = append(freshOnes, dep.Path)
		if dep.Main != "" && journal != nil {
			journal("decouverte : worktree " + dep.Path + " rattache a " + dep.Main)
		}
	}
	for _, p := range nameWith(freshOnes, taken, windowsBase, windowsDir) {
		taken[p.Name] = true
		lines = append(lines, Row{Name: p.Name, Path: p.Path, Source: "racine"})
	}
	return lines
}
