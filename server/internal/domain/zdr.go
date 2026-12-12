package domain

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"unicode"

	"agora/shared/apiv3"
)

// Inventory choice kinds and states used for ZDR and repository approval checks.
const (
	ChoiceKindRepositoryZDR = "repository_zdr"
	ChoiceKindRepository    = "repository"
	ChoiceKindRoot          = "root"
	ChoiceKindTrustedRoot   = "trusted_root"
	ChoiceStateConfirmed    = "confirmed"
	ChoiceStateExcluded     = "excluded"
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

// ToolGuaranteesZDR reports whether the provider backing tool guarantees Zero
// Data Retention. Unknown/unmapped tools default to true (matching the Python
// reference where None is not in NON_ZDR_PROVIDERS).
func ToolGuaranteesZDR(tool string) bool {
	return ProviderGuaranteesZDR(ProviderOfTool(tool))
}

// InstallationGuaranteesZDR reports whether the provider an installation draws
// on guarantees ZDR: its linked account's provider, else its tool's native one.
// A tool usually served by a ZDR provider but linked to a non-ZDR account does
// not guarantee ZDR, and the other way round.
func InstallationGuaranteesZDR(inst Installation, accounts []ToolAccount) bool {
	return ProviderGuaranteesZDR(InstallationProvider(inst, accounts))
}

// ToolGuaranteesZDRFor reports whether some installation of tool guarantees ZDR
// through the account it draws on. With no installation of the tool, the tool's
// native provider decides.
func ToolGuaranteesZDRFor(tool string, installations []Installation, accounts []ToolAccount) bool {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	matched := false
	for _, inst := range installations {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		matched = true
		if InstallationGuaranteesZDR(inst, accounts) {
			return true
		}
	}
	if matched {
		return false
	}
	return ToolGuaranteesZDR(tool)
}

// ModelGuaranteesZDR reports whether a candidate model's account guarantees
// ZDR; a model with no account falls back to its tool's native provider.
func ModelGuaranteesZDR(m AvailableModel) bool {
	prov := strings.ToLower(strings.TrimSpace(m.Account))
	if prov == "" {
		prov = ProviderOfTool(m.Tool)
	}
	return ProviderGuaranteesZDR(prov)
}

// ZDRInstallations keeps only the installations whose linked account provider
// guarantees ZDR (tool fallback when unlinked). Arbitration on a ZDR target
// builds its models from these alone: a model grid still indexed by tool
// would otherwise offer a non-ZDR account's tool at its native provider.
func ZDRInstallations(insts []Installation, accounts []ToolAccount) []Installation {
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if InstallationGuaranteesZDR(inst, accounts) {
			out = append(out, inst)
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
	case "repository_zdr":
		return ChoiceKindRepositoryZDR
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

// RepositoryZDRMap extracts canonical repository path keys to normalized ZDR
// choice states from a machine's inventory choices.
func RepositoryZDRMap(choices []InventoryChoice) map[string]string {
	out := make(map[string]string)
	for _, c := range CollapseChoiceSpellings(choices) {
		if normalizeZDRChoiceKind(c.Kind) != ChoiceKindRepositoryZDR {
			continue
		}
		key := CanonicalRepoPathKey(c.Key)
		if key == "" {
			continue
		}
		out[key] = normalizeZDRChoiceState(c.State)
	}
	return out
}

// RepositoryRequiresZDR reports whether repoKey requires ZDR according to the
// machine's inventory choices. Safe by default: returns true unless
// repository_zdr for repoKey is explicitly set to "excluded" (or "exclu").
func RepositoryRequiresZDR(repoKey string, choices []InventoryChoice) bool {
	key := CanonicalRepoPathKey(repoKey)
	if key == "" {
		return true
	}
	zdrChoices := RepositoryZDRMap(choices)
	return zdrChoices[key] != ChoiceStateExcluded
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

// LaunchRequiresZDR reports whether a spawn targeting repo or folder requires
// ZDR. Safe by default: returns true when neither target is known, when a
// folder lies outside every declared repository, when a repository has no
// declared path, or when any resolved repository requires ZDR on this machine.
func LaunchRequiresZDR(repo, folder string, installations []Installation, choices []InventoryChoice) bool {
	cleanFolder := strings.TrimSpace(folder)
	if cleanFolder != "" {
		repoKey := ContainingRepositoryKey(cleanFolder, installations)
		if repoKey == "" {
			return true
		}
		return RepositoryRequiresZDR(repoKey, choices)
	}
	cleanRepo := strings.TrimSpace(repo)
	if cleanRepo == "" {
		return true
	}
	keys := DeclaredRepositoryPaths(installations, cleanRepo)
	if len(keys) == 0 {
		return true
	}
	for _, k := range keys {
		if RepositoryRequiresZDR(k, choices) {
			return true
		}
	}
	return false
}

// SessionRequiresZDR reports whether an existing session requires ZDR (used for
// handoffs, metrics-triggered auto-handoffs, and credit failover).
func SessionRequiresZDR(cwd, repo string, installations []Installation, choices []InventoryChoice) bool {
	cleanCWD := strings.TrimSpace(cwd)
	hasCWD := cleanCWD != ""
	if hasCWD {
		cwdKey := ContainingRepositoryKey(cleanCWD, installations)
		if cwdKey == "" || RepositoryRequiresZDR(cwdKey, choices) {
			return true
		}
	}
	cleanRepo := strings.TrimSpace(repo)
	if cleanRepo != "" && !strings.EqualFold(cleanRepo, "aucun") && !strings.EqualFold(cleanRepo, "none") {
		keys := DeclaredRepositoryPaths(installations, cleanRepo)
		if len(keys) > 0 {
			for _, k := range keys {
				if RepositoryRequiresZDR(k, choices) {
					return true
				}
			}
			return false
		}
		if !hasCWD {
			return true
		}
	} else if !hasCWD {
		return true
	}
	return false
}

// CheckToolZDRAllowed refuses with 422 zdr_required when no installation of
// tool guarantees ZDR (through its linked account) on a launch target that
// requires ZDR.
func CheckToolZDRAllowed(tool, repo, folder string, installations []Installation, accounts []ToolAccount, choices []InventoryChoice) *Refusal {
	if ToolGuaranteesZDRFor(tool, installations, accounts) {
		return nil
	}
	if !LaunchRequiresZDR(repo, folder, installations, choices) {
		return nil
	}
	return buildZDRRefusal(tool, repo, folder, installations, accounts, choices)
}

// CheckSessionToolZDRAllowed refuses with 422 zdr_required when no installation
// of tool guarantees ZDR (through its linked account) for a session (handoff /
// successor) that requires ZDR.
func CheckSessionToolZDRAllowed(tool, cwd, repo string, installations []Installation, accounts []ToolAccount, choices []InventoryChoice) *Refusal {
	if ToolGuaranteesZDRFor(tool, installations, accounts) {
		return nil
	}
	if !SessionRequiresZDR(cwd, repo, installations, choices) {
		return nil
	}
	return buildZDRRefusal(tool, repo, cwd, installations, accounts, choices)
}

func buildZDRRefusal(tool, repo, folder string, installations []Installation, accounts []ToolAccount, choices []InventoryChoice) *Refusal {
	provider := ToolInstallationsProvider(tool, installations, accounts)
	if provider == "" {
		provider = ProviderOfTool(tool)
	}
	if provider == "" {
		provider = "unknown"
	}
	cleanFolder := strings.TrimSpace(folder)
	var why string
	if cleanFolder != "" {
		repoKey := ContainingRepositoryKey(cleanFolder, installations)
		if repoKey == "" {
			why = fmt.Sprintf(
				"Tool %q (provider %s) does not guarantee zero data retention (ZDR) and cannot run on folder %q: folders outside a declared repository always require ZDR.",
				tool, provider, cleanFolder,
			)
		} else {
			why = fmt.Sprintf(
				"Tool %q (provider %s) does not guarantee zero data retention (ZDR) and cannot run on %q (%s): ZDR is required for this repository on this machine.",
				tool, provider, cleanFolder, repoKey,
			)
		}
	} else {
		label := strings.TrimSpace(repo)
		if label == "" {
			label = "target"
		}
		keys := DeclaredRepositoryPaths(installations, repo)
		if len(keys) > 0 {
			blocking := keys[0]
			for _, k := range keys {
				if RepositoryRequiresZDR(k, choices) {
					blocking = k
					break
				}
			}
			why = fmt.Sprintf(
				"Tool %q (provider %s) does not guarantee zero data retention (ZDR) and cannot run on %q (%s): ZDR is required for this repository on this machine.",
				tool, provider, label, blocking,
			)
		} else {
			why = fmt.Sprintf(
				"Tool %q (provider %s) does not guarantee zero data retention (ZDR) and cannot run on %q: repository path is unknown (ZDR required by default).",
				tool, provider, label,
			)
		}
	}
	return InvalidInput(
		apiv3.CodeZDRRequired,
		why,
		"Choose a ZDR-compliant tool, let Agora arbitrate automatically, or mark this repository as excluded from ZDR on this machine.",
	)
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
