package domain

import (
	"encoding/json"
	"path"
	"strings"
	"unicode"
)

// Inventory choice kinds and states used for repository approval checks.
const (
	ChoiceKindRepository  = "repository"
	ChoiceKindRoot        = "root"
	ChoiceKindTrustedRoot = "trusted_root"
	ChoiceStateConfirmed  = "confirmed"
	ChoiceStateExcluded   = "excluded"
)

// DeclaredRepo represents a repository entry declared by a host installation.
type DeclaredRepo struct {
	Name          string
	Path          string
	NeedsApproval bool
}

// UnapprovedRepository identifies a declared repository that has not been
// approved on the target machine.
type UnapprovedRepository struct {
	Repo string
	Key  string
	Path string
}

// ZDRAllowedProviders returns the set of providers whose every account is
// explicitly marked ZDR (fail-closed allowlist for ClientZDR arbitration).
func ZDRAllowedProviders(accounts []ToolAccount) map[string]bool {
	out := make(map[string]bool)
	for _, acc := range accounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if prov != "" && providerZDR(prov, accounts) {
			out[prov] = true
		}
	}
	return out
}

// SupervisedProviders are the providers a company supervises.
func SupervisedProviders(accounts []ToolAccount) map[string]bool {
	out := make(map[string]bool)
	for _, acc := range accounts {
		if acc.Supervised {
			out[strings.ToLower(strings.TrimSpace(acc.Provider))] = true
		}
	}
	return out
}

func isWindowsDrivePath(s string) bool {
	if len(s) < 3 {
		return false
	}
	c := s[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 32 {
			return true
		}
	}
	return false
}

func cleanWindowsPath(v string) string {
	if len(v) == 0 || len(v) > 1024 || !isWindowsDrivePath(v) || hasControlChar(v) {
		return ""
	}
	rest := v[3:]
	if rest != "" {
		for _, part := range strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' }) {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `<>:"|?*`) {
				return ""
			}
		}
		// Reject empty segments such as double separators or trailing separators.
		if strings.Contains(rest, "//") || strings.Contains(rest, `\\`) ||
			strings.Contains(rest, `/\`) || strings.Contains(rest, `\/`) ||
			strings.HasSuffix(rest, "/") || strings.HasSuffix(rest, `\`) {
			return ""
		}
	}
	return v
}

func cleanHostPath(v string) string {
	if len(v) == 0 || len(v) > 1024 || hasControlChar(v) {
		return ""
	}
	if isWindowsDrivePath(v) {
		return cleanWindowsPath(v)
	}
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") {
		return ""
	}
	if path.Clean(v) != v {
		return ""
	}
	return v
}

// CanonicalRepoPathKey returns the canonical inventory key for a repository or
// folder path, tolerating a trailing separator on non-root paths. Returns ""
// for missing, relative, non-canonical, or root paths.
func CanonicalRepoPathKey(rawPath string) string {
	s := strings.TrimSpace(rawPath)
	if s == "" {
		return ""
	}
	if isWindowsDrivePath(s) {
		stripped := strings.TrimRight(s, `/\`)
		if len(stripped) <= 2 {
			return ""
		}
		clean := cleanWindowsPath(stripped)
		if clean == "" || len(clean) <= 3 {
			return ""
		}
		return RepoPathKey(clean)
	}
	stripped := strings.TrimRight(s, "/")
	if stripped == "" {
		return ""
	}
	clean := cleanHostPath(stripped)
	if clean == "" || clean == "/" {
		return ""
	}
	return RepoPathKey(clean)
}

// UnderRootPath reports whether child lies at or below root by path components,
// both compared through RepoPathKey (Windows paths without case and with either
// separator); Windows and POSIX paths never match each other.
func UnderRootPath(child, root string) bool {
	c, r := RepoPathKey(child), RepoPathKey(root)
	if c == "" || r == "" {
		return false
	}
	win := IsWindowsStylePath(c)
	if win != IsWindowsStylePath(r) {
		return false
	}
	sep := "/"
	if win {
		sep = `\`
	}
	return c == r || strings.HasPrefix(c, strings.TrimRight(r, sep)+sep)
}

func normalizeZDRChoiceKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "depot", "repository":
		return ChoiceKindRepository
	case "racine", "root":
		return ChoiceKindRoot
	case "racine_confiance", "trusted_root":
		return ChoiceKindTrustedRoot
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func normalizeZDRChoiceState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return ChoiceStateConfirmed
	case "exclu", "excluded":
		return ChoiceStateExcluded
	default:
		return strings.ToLower(strings.TrimSpace(state))
	}
}

func normalizeRepoNameKey(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '-' {
			b.WriteByte('_')
		} else {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// ExtractDeclaredRepos parses declared repositories from installation
// capabilities JSON (supporting both English and legacy key names).
func ExtractDeclaredRepos(rawCaps []byte) []DeclaredRepo {
	if len(rawCaps) == 0 {
		return nil
	}
	var caps map[string]any
	if json.Unmarshal(rawCaps, &caps) != nil {
		return nil
	}
	out := make([]DeclaredRepo, 0)
	seen := make(map[string]struct{})
	add := func(name, rawPath string, needsApproval bool) {
		name = strings.TrimSpace(name)
		p := strings.TrimSpace(rawPath)
		if name == "" && p == "" {
			return
		}
		k := name + "|" + p
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, DeclaredRepo{
			Name:          name,
			Path:          p,
			NeedsApproval: needsApproval,
		})
	}
	for _, field := range []string{"repositories_detail", "repositories", "depots_detail", "depots"} {
		items, ok := caps[field].([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			switch v := item.(type) {
			case string:
				add(v, "", false)
			case map[string]any:
				name, _ := v["name"].(string)
				if name == "" {
					name, _ = v["nom"].(string)
				}
				p, _ := v["path"].(string)
				if p == "" {
					p, _ = v["chemin"].(string)
				}
				needsApp, _ := v["needs_approval"].(bool)
				if !needsApp {
					needsApp, _ = v["a_approuver"].(bool)
				}
				add(name, p, needsApp)
			}
		}
	}
	return out
}

// DeclaredRepositoryKeys returns all distinct canonical repository keys
// declared across the given installations.
func DeclaredRepositoryKeys(installations []Installation) []string {
	var found []string
	seen := make(map[string]struct{})
	for _, inst := range installations {
		for _, entry := range ExtractDeclaredRepos(inst.Capabilities) {
			key := CanonicalRepoPathKey(entry.Path)
			if key == "" {
				continue
			}
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				found = append(found, key)
			}
		}
	}
	return found
}

// ContainingRepositoryKey returns the canonical key of the deepest declared
// repository containing folder, or "" if folder is invalid or outside every
// declared repository.
func ContainingRepositoryKey(folder string, installations []Installation) string {
	folderKey := CanonicalRepoPathKey(folder)
	if folderKey == "" {
		return ""
	}
	best := ""
	for _, key := range DeclaredRepositoryKeys(installations) {
		if UnderRootPath(folderKey, key) && len(key) > len(best) {
			best = key
		}
	}
	return best
}

// DeclaredRepositoryPaths returns all distinct canonical path keys declared for
// repo across the given installations.
func DeclaredRepositoryPaths(installations []Installation, repo string) []string {
	targetKey := normalizeRepoNameKey(repo)
	if targetKey == "" {
		return nil
	}
	var found []string
	seen := make(map[string]struct{})
	for _, inst := range installations {
		for _, entry := range ExtractDeclaredRepos(inst.Capabilities) {
			if normalizeRepoNameKey(entry.Name) != targetKey {
				continue
			}
			key := CanonicalRepoPathKey(entry.Path)
			if key == "" {
				continue
			}
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				found = append(found, key)
			}
		}
	}
	return found
}

// lexicalPath resolves the "." and ".." segments of a host path, POSIX or Windows.
func lexicalPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if IsWindowsStylePath(s) {
		return strings.ReplaceAll(path.Clean(strings.ReplaceAll(s, `\`, "/")), "/", `\`)
	}
	return path.Clean(s)
}

// RepositoryToApprove returns the project a launch or a handoff aims at when
// the owner has not approved it on the machine, whatever the tool. The folder
// designates the project when both are given, as it does on the machine: it
// belongs to the deepest known project that contains it. A project neither
// declared nor decided on is unknown here (nil): the machine judges it.
func RepositoryToApprove(tool string, installations []Installation, repo, folder string, choices []InventoryChoice) *UnapprovedRepository {
	// The launched tool's own names come first: they resolve the project on the machine.
	normTool := strings.ToLower(NormalizeToolAlias(tool))
	var known, others []DeclaredRepo
	for _, inst := range installations {
		declared := ExtractDeclaredRepos(inst.Capabilities)
		if strings.EqualFold(NormalizeToolAlias(inst.Tool), normTool) {
			known = append(known, declared...)
		} else {
			others = append(others, declared...)
		}
	}
	known = append(known, others...)
	for _, c := range choices {
		if normalizeZDRChoiceKind(c.Kind) == ChoiceKindRepository {
			known = append(known, DeclaredRepo{Path: c.Key})
		}
	}

	var (
		aimed   *DeclaredRepo
		repoKey string
	)
	if cd := CanonicalRepoPathKey(lexicalPath(folder)); cd != "" {
		for i := range known {
			k := CanonicalRepoPathKey(known[i].Path)
			if k != "" && len(k) > len(repoKey) && UnderRootPath(cd, k) {
				aimed, repoKey = &known[i], k
			}
		}
	}
	if want := normalizeRepoNameKey(repo); aimed == nil && want != "" {
		for i := range known {
			k := CanonicalRepoPathKey(known[i].Path)
			if k != "" && normalizeRepoNameKey(known[i].Name) == want {
				aimed, repoKey = &known[i], k
				break
			}
		}
	}
	if aimed == nil {
		return nil
	}
	if approved, _ := CheckRepositoryApproval(repoKey, choices); approved {
		return nil
	}
	return &UnapprovedRepository{
		Repo: aimed.Name,
		Key:  repoKey,
		Path: aimed.Path,
	}
}
