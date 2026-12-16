package domain

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Canonical keys, forge hosts, slugs and display names of project repositories.

// -- Key & remote normalization ----------------------------------------------

var scpRemoteRe = regexp.MustCompile(`^(?:[^@/\s]+@)?([A-Za-z0-9._-]+):([^/].*)$`)

// NormalizeForgeHost strips scheme, userinfo, port, and path from a forge host.
func NormalizeForgeHost(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	var host string
	if strings.Contains(text, "://") {
		if u, err := url.Parse(text); err == nil {
			host = u.Hostname()
		}
	} else {
		if idx := strings.LastIndex(text, "@"); idx >= 0 {
			text = text[idx+1:]
		}
		if idx := strings.Index(text, "/"); idx >= 0 {
			text = text[:idx]
		}
		if strings.HasPrefix(text, "[") {
			if end := strings.Index(text, "]"); end > 1 {
				host = text[1:end]
			}
		} else if idx := strings.Index(text, ":"); idx >= 0 {
			host = text[:idx]
		} else {
			host = text
		}
	}
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

// ResolveForgeHost applies user-defined forge host aliases with cycle protection.
func ResolveForgeHost(host string, aliases map[string]string) string {
	current := NormalizeForgeHost(host)
	if current == "" || len(aliases) == 0 {
		return current
	}
	norm := make(map[string]string, len(aliases))
	for k, v := range aliases {
		nk := NormalizeForgeHost(k)
		nv := NormalizeForgeHost(v)
		if nk != "" && nv != "" {
			norm[nk] = nv
		}
	}
	seen := map[string]struct{}{current: {}}
	for {
		next, ok := norm[current]
		if !ok {
			return current
		}
		if _, dup := seen[next]; dup {
			return current
		}
		seen[next] = struct{}{}
		current = next
	}
}

// NormalizeRemote normalizes a git remote URL to canonical_host/owner/repo.
// Returns an empty string when raw cannot be parsed as a git remote.
func NormalizeRemote(remoteURL string, forgeAliases map[string]string) string {
	raw := strings.TrimSpace(remoteURL)
	if raw == "" {
		return ""
	}
	var host, path string
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			host = u.Hostname()
			path = u.Path
		}
	} else if m := scpRemoteRe.FindStringSubmatch(raw); len(m) == 3 {
		host = m[1]
		path = m[2]
	} else if strings.Contains(raw, "/") && !strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "~") && !strings.HasPrefix(raw, ".") {
		first, rest, _ := strings.Cut(raw, "/")
		if strings.Contains(first, ".") || strings.Contains(first, ":") {
			host, _, _ = strings.Cut(first, ":")
			path = rest
		}
	}

	host = ResolveForgeHost(host, forgeAliases)
	parts := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	cleanParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			cleanParts = append(cleanParts, p)
		}
	}
	cleanPath := strings.Join(cleanParts, "/")
	cleanPath = strings.TrimSuffix(cleanPath, ".git")
	cleanPath = strings.Trim(cleanPath, "/")
	if host == "" || cleanPath == "" {
		return ""
	}
	return host + "/" + strings.ToLower(cleanPath)
}

// FallbackRepoKey builds the canonical key local:<machine>:<path> when no git remote exists.
func FallbackRepoKey(machine, path string) string {
	m := strings.ToLower(strings.TrimSpace(machine))
	p := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
	if m == "" || p == "" {
		return ""
	}
	return fmt.Sprintf("local:%s:%s", m, p)
}

var slugSepRe = regexp.MustCompile(`[\s_]+`)

// NormalizeRepoSlug folds a repository name or path basename to a lowercase hyphenated slug.
func NormalizeRepoSlug(text string) string {
	base := strings.TrimRight(strings.TrimSpace(text), "/")
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	return strings.Trim(slugSepRe.ReplaceAllString(strings.ToLower(base), "-"), "-")
}

// CheckNewDisplayName validates the name a project is renamed to. Digits alone are
// refused: the commands would read them as the id of another project.
func CheckNewDisplayName(name string) *Refusal {
	problem := ""
	switch {
	case name == "":
		problem = "must not be empty"
	case utf8.RuneCountInString(name) > ProjectDisplayNameMax:
		problem = fmt.Sprintf("at most %d characters", ProjectDisplayNameMax)
	case strings.ContainsFunc(name, unicode.IsControl):
		problem = "must be a single line"
	case strings.Trim(name, "0123456789") == "":
		problem = "must not be a number, which reads as a project id"
	default:
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		"This name cannot be given to a project: "+problem+".",
		"Provide another display_name.",
		apiv3.FieldProblem{Name: "display_name", Problem: problem},
	)
}

// DeriveDisplayNameCandidates returns the directory display names naturally derived from a
// canonical key: owner/repo (last two path segments), short name (last segment), and the full key.
func DeriveDisplayNameCandidates(canonicalKey string) (ownerRepo, shortName, fullKey string) {
	key := strings.TrimSpace(canonicalKey)
	if key == "" {
		return "", "", ""
	}
	if strings.HasPrefix(key, "local:") {
		rest := strings.TrimPrefix(key, "local:")
		if _, path, ok := strings.Cut(rest, ":"); ok {
			p := strings.Trim(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
			if p != "" {
				parts := strings.Split(p, "/")
				shortName = parts[len(parts)-1]
				if len(parts) >= 2 {
					ownerRepo = parts[len(parts)-2] + "/" + parts[len(parts)-1]
				}
			}
		}
		return ownerRepo, shortName, key
	}
	if _, rest, ok := strings.Cut(key, "/"); ok {
		rest = strings.Trim(rest, "/")
		if rest != "" {
			parts := strings.Split(rest, "/")
			shortName = parts[len(parts)-1]
			if len(parts) >= 2 {
				ownerRepo = parts[len(parts)-2] + "/" + parts[len(parts)-1]
			}
		}
	}
	return ownerRepo, shortName, key
}

func stripCollisionSuffix(name string) string {
	idx := strings.LastIndex(name, "-")
	if idx <= 0 || idx == len(name)-1 {
		return name
	}
	for i := idx + 1; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return name
		}
	}
	return name[:idx]
}

// NextDisplayNameCandidatesForRemoteChange returns ordered candidate display names for a
// repository whose primary canonical key changed from oldCanonicalKey to newCanonicalKey.
// It returns nil when oldDisplayName does not appear to be derived from oldCanonicalKey
// (i.e. the owner chose a custom display name), when newCanonicalKey is a local fallback key,
// or when the preferred derived name already matches oldDisplayName.
func NextDisplayNameCandidatesForRemoteChange(oldDisplayName, oldCanonicalKey, newCanonicalKey string) []string {
	oldName := strings.TrimSpace(oldDisplayName)
	newKey := strings.TrimSpace(newCanonicalKey)
	if oldName == "" || newKey == "" || strings.HasPrefix(newKey, "local:") {
		return nil
	}

	oldOwnerRepo, oldShort, oldFull := DeriveDisplayNameCandidates(oldCanonicalKey)
	baseOld := stripCollisionSuffix(oldName)
	matches := func(cand string) bool {
		if cand == "" {
			return false
		}
		return strings.EqualFold(oldName, cand) || strings.EqualFold(baseOld, cand)
	}

	style := ""
	switch {
	case matches(oldOwnerRepo):
		style = "owner_repo"
	case matches(oldShort):
		style = "short"
	case matches(oldFull):
		style = "full"
	default:
		return nil
	}

	newOwnerRepo, newShort, newFull := DeriveDisplayNameCandidates(newKey)
	var raw []string
	switch style {
	case "owner_repo":
		raw = []string{newOwnerRepo, newShort, newFull}
	case "short":
		raw = []string{newShort, newOwnerRepo, newFull}
	case "full":
		raw = []string{newFull, newOwnerRepo, newShort}
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, cand := range raw {
		clean := TruncateRunes(strings.TrimSpace(cand), ProjectDisplayNameMax)
		if clean == "" {
			continue
		}
		low := strings.ToLower(clean)
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 || strings.EqualFold(out[0], oldName) {
		return nil
	}
	return out
}

// RestoreReleasedCanonicalKey recovers the original canonical key of a merged repository
// whose key was temporarily prefixed with "merged:<id>:" when the surviving repository
// took over that remote. When the key was truncated to ProjectCanonicalKeyMax, it recovers
// the full key from transferredAliases[0] if it matches.
func RestoreReleasedCanonicalKey(repoID int64, currentKey string, transferredAliases []string) (originalKey string, wasReleased bool) {
	prefix := fmt.Sprintf("merged:%d:", repoID)
	if !strings.HasPrefix(currentKey, prefix) {
		return currentKey, false
	}
	rest := strings.TrimPrefix(currentKey, prefix)
	if len(transferredAliases) > 0 {
		first := strings.TrimSpace(transferredAliases[0])
		if first != "" && strings.HasPrefix(strings.ToLower(first), strings.ToLower(rest)) {
			return first, true
		}
	}
	return rest, true
}

// RestoreReleasedDisplayName recovers the original display name of a merged repository
// whose display name was temporarily suffixed with " (merged #<id>)" when the surviving
// repository took over that display name.
func RestoreReleasedDisplayName(repoID int64, currentName string) (originalName string, wasReleased bool) {
	suffix := fmt.Sprintf(" (merged #%d)", repoID)
	if !strings.HasSuffix(currentName, suffix) {
		return currentName, false
	}
	return strings.TrimSuffix(currentName, suffix), true
}

func normalizeFSPath(path string) string {
	raw := strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if raw == "" {
		return ""
	}
	if len(raw) >= 2 && raw[1] == ':' && ((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) {
		raw = strings.ToLower(raw[:1]) + raw[1:]
	}
	return strings.TrimRight(raw, "/")
}

// SessionRepoName returns the project/repository name derived from a session's own CWD
// when known, falling back to the agent's shared repo slug only when CWD is empty.
func SessionRepoName(cwd, fallbackAgentRepo string) string {
	cleaned := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(cwd), "\\", "/"), "/")
	if cleaned != "" {
		if idx := strings.LastIndex(cleaned, "/"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		if cleaned != "" && cleaned != "." {
			return cleaned
		}
	}
	return strings.TrimSpace(fallbackAgentRepo)
}
