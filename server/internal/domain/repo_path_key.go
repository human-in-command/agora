package domain

import "strings"

// RepoPathKey is the single comparison key for a repository, root, or folder
// path on a host machine. Every comparison of such paths (approval, ignored
// repositories, ZDR, trusted roots, the launch check, the Machines view) goes
// through it, so that two spellings of one Windows folder never count as two.
//
// A Windows path (a drive letter such as `C:`, or any backslash) is folded to
// lowercase with `\` separators and no trailing separator (`C:/Users/x/` and
// `c:\users\x` give the same key). A POSIX path keeps its case and only loses
// its trailing slashes (`/` stays `/`). It does not validate the path: use
// CanonicalRepoPathKey to reject relative, root, or non-canonical paths.
func RepoPathKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if IsWindowsStylePath(s) {
		s = strings.ToLower(strings.ReplaceAll(s, "/", `\`))
		for len(s) > 3 && strings.HasSuffix(s, `\`) {
			s = s[:len(s)-1]
		}
		return s
	}
	for len(s) > 1 && strings.HasSuffix(s, "/") {
		s = s[:len(s)-1]
	}
	return s
}

// IsWindowsStylePath reports whether p reads as a Windows path: it starts with
// a drive letter (`C:`) or contains a backslash.
func IsWindowsStylePath(p string) bool {
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return true
	}
	return strings.Contains(p, `\`)
}

// SameRepoPath reports whether a and b name the same folder under RepoPathKey.
func SameRepoPath(a, b string) bool {
	ka := RepoPathKey(a)
	return ka != "" && ka == RepoPathKey(b)
}

// isPathChoiceKind reports whether an inventory choice kind is keyed by a path.
func isPathChoiceKind(kind string) bool {
	switch normalizeZDRChoiceKind(kind) {
	case ChoiceKindRepository, ChoiceKindRepositoryZDR, ChoiceKindRoot, ChoiceKindTrustedRoot:
		return true
	}
	return false
}

// CollapseChoiceSpellings keeps, for path-keyed choices, one choice per kind and
// RepoPathKey: the latest decided (ties: the later in the input). Rows written
// under another spelling of the same folder (`C:\Sources` next to `c:\sources`)
// thus never contradict each other. Other choices pass through unchanged; the
// input order is kept.
func CollapseChoiceSpellings(choices []InventoryChoice) []InventoryChoice {
	type slot struct{ kind, key string }
	winner := make(map[slot]int, len(choices))
	for i, c := range choices {
		if !isPathChoiceKind(c.Kind) {
			continue
		}
		s := slot{normalizeZDRChoiceKind(c.Kind), RepoPathKey(c.Key)}
		if j, ok := winner[s]; !ok || !c.DecidedAt.Before(choices[j].DecidedAt) {
			winner[s] = i
		}
	}
	out := make([]InventoryChoice, 0, len(choices))
	for i, c := range choices {
		if isPathChoiceKind(c.Kind) && winner[slot{normalizeZDRChoiceKind(c.Kind), RepoPathKey(c.Key)}] != i {
			continue
		}
		out = append(out, c)
	}
	return out
}

// AlignChoiceSpellings returns the choices with every spelling of one path
// keeping its own key but carrying the state of the latest decided spelling
// (see CollapseChoiceSpellings). It serves the connector configuration: an
// installed connector looks a root up by its own spelling (`C:\Sources`) while a
// newer decision may sit under the canonical one (`c:\sources`).
func AlignChoiceSpellings(choices []InventoryChoice) []InventoryChoice {
	type slot struct{ kind, key string }
	latest := make(map[slot]string)
	for _, c := range CollapseChoiceSpellings(choices) {
		if isPathChoiceKind(c.Kind) {
			latest[slot{normalizeZDRChoiceKind(c.Kind), RepoPathKey(c.Key)}] = c.State
		}
	}
	out := make([]InventoryChoice, len(choices))
	copy(out, choices)
	for i := range out {
		if isPathChoiceKind(out[i].Kind) {
			out[i].State = latest[slot{normalizeZDRChoiceKind(out[i].Kind), RepoPathKey(out[i].Key)}]
		}
	}
	return out
}
