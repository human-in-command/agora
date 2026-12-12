package domain

import (
	"sort"
	"strings"
)

// ProjectIndexRepo is one of a user's repositories (projects), as the session resolver
// needs it.
type ProjectIndexRepo struct {
	ID           int64
	CanonicalKey string
	DisplayName  string
	SheetTitle   string
	MergedIntoID *int64
	Spaces       []string
	AllSpaces    bool
	ClientZDR    bool
	NoSupervised bool
}

// ProjectIndexPresence is a declared, non-archived folder of a repository on a machine.
type ProjectIndexPresence struct {
	RepositoryID int64
	MachineID    int64
	Path         string
}

// SessionProjectInput is what a session says about where it works.
type SessionProjectInput struct {
	RepositoryID *int64 // the linked repository, often unset
	Remote       string // git remote URL of the working copy
	RepoRoot     string // main git root
	CWD          string // working directory
	AgentRepo    string // repository name the agent declared
	MachineID    int64
}

// ProjectIndex resolves the project of a session among one user's repositories, in bulk,
// with the same cascade as the project of a thread participant: the linked repository,
// then the git remote normalized through the forge host aliases and looked up by
// canonical key or key alias, then the git root and working directory against declared
// presences on the session's machine (longest folder wins), and finally the agent's
// repository name against project names. A merged project resolves to the project it was
// merged into. Pure: the caller loads the user's data once.
type ProjectIndex struct {
	byID      map[int64]ProjectIndexRepo
	byKey     map[string]int64
	forge     map[string]string
	presences map[int64][]ProjectIndexPresence // by machine
	active    []ProjectIndexRepo
	pathsOf   map[int64][]string
}

// NewProjectIndex builds the index from the user's repositories, their key aliases
// (alias key -> repository id), the forge host aliases (alias host -> canonical host) and
// the declared presences.
func NewProjectIndex(repos []ProjectIndexRepo, keyAliases map[string]int64, forgeAliases map[string]string, presences []ProjectIndexPresence) *ProjectIndex {
	x := &ProjectIndex{
		byID:      make(map[int64]ProjectIndexRepo, len(repos)),
		byKey:     make(map[string]int64, len(repos)+len(keyAliases)),
		forge:     forgeAliases,
		presences: make(map[int64][]ProjectIndexPresence),
		pathsOf:   make(map[int64][]string),
	}
	for _, r := range repos {
		x.byID[r.ID] = r
		if k := strings.ToLower(strings.TrimSpace(r.CanonicalKey)); k != "" {
			x.byKey[k] = r.ID
		}
		if r.MergedIntoID == nil {
			x.active = append(x.active, r)
		}
	}
	for k, id := range keyAliases {
		k = strings.ToLower(strings.TrimSpace(k))
		if _, taken := x.byKey[k]; k != "" && !taken {
			x.byKey[k] = id
		}
	}
	for _, p := range presences {
		if r, ok := x.byID[p.RepositoryID]; !ok || r.MergedIntoID != nil {
			continue
		}
		x.presences[p.MachineID] = append(x.presences[p.MachineID], p)
		x.pathsOf[p.RepositoryID] = append(x.pathsOf[p.RepositoryID], p.Path)
	}
	return x
}

// activeOf follows merge links (at most 5 hops) to the active project.
func (x *ProjectIndex) activeOf(id int64) (ProjectIndexRepo, bool) {
	r, ok := x.byID[id]
	for hops := 0; ok && r.MergedIntoID != nil && hops < 5; hops++ {
		next, found := x.byID[*r.MergedIntoID]
		if !found {
			break
		}
		r = next
	}
	return r, ok
}

func cleanPresencePath(p string) string {
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/"))
}

// Resolve gives the active project of a session; false when none of the user's projects
// matches (a repository without a project sheet, a session linked to a foreign repository).
func (x *ProjectIndex) Resolve(in SessionProjectInput) (ProjectIndexRepo, bool) {
	if x == nil {
		return ProjectIndexRepo{}, false
	}
	if in.RepositoryID != nil {
		// an explicit link wins: to another user's repository, the session is not in one
		// of the user's projects, whatever its folder or name say.
		return x.activeOf(*in.RepositoryID)
	}
	if key := NormalizeRemote(in.Remote, x.forge); key != "" {
		if id, ok := x.byKey[strings.ToLower(key)]; ok {
			if r, ok := x.activeOf(id); ok {
				return r, true
			}
		}
	}
	var cwds []string
	for _, c := range []string{in.RepoRoot, in.CWD} {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		cwds = append(cwds, c)
		clean := cleanPresencePath(c)
		bestID, bestLen := int64(0), -1
		for _, p := range x.presences[in.MachineID] {
			pp := cleanPresencePath(p.Path)
			if pp == "" {
				continue
			}
			if (clean == pp || strings.HasPrefix(clean, pp+"/")) && len(pp) > bestLen {
				bestID, bestLen = p.RepositoryID, len(pp)
			}
		}
		if bestID != 0 {
			return x.activeOf(bestID)
		}
	}
	// Declared presence on another machine (longest path wins) before falling back to
	// directory basename or agent repo name matching.
	for _, c := range cwds {
		clean := cleanPresencePath(c)
		bestID, bestLen := int64(0), -1
		for _, r := range x.active {
			for _, p := range x.pathsOf[r.ID] {
				pp := cleanPresencePath(p)
				if pp == "" {
					continue
				}
				if (clean == pp || strings.HasPrefix(clean, pp+"/")) && len(pp) > bestLen {
					bestID, bestLen = r.ID, len(pp)
				}
			}
		}
		if bestID != 0 {
			return x.activeOf(bestID)
		}
	}
	for _, r := range x.active {
		if AgentMatchesRepository(in.AgentRepo, cwds, r.DisplayName, x.pathsOf[r.ID]) {
			return r, true
		}
	}
	// Context-only fallback: when a session's CWD/RepoRoot matches no declared presence
	// path, fall back to its directory basename against active project display names.
	// This stays scoped to ProjectIndex.Resolve (context tagging only) and never widens
	// AgentMatchesRepository, which gates sheet write/verify permissions.
	for _, cwd := range cwds {
		slug := NormalizeRepoSlug(SessionRepoName(cwd, ""))
		if slug == "" {
			continue
		}
		for _, r := range x.active {
			if targetSlug := NormalizeRepoSlug(r.DisplayName); targetSlug != "" && targetSlug == slug {
				return r, true
			}
		}
	}
	return ProjectIndexRepo{}, false
}

// DeriveThreadContext computes a thread's derived SpaceSet and sorted project display
// names from the user's projects resolved for its sessions.
// `current` holds the projects resolved for the thread's active agent participants and
// `hasCurrent` says whether the thread has any active agent participant at all, resolved or
// not. Active participants decide alone: when there are some but none resolves to one of the
// user's projects (a repository that moved to another host, a teammate's session), the thread
// stays unclassified, so the filter never hides it on the strength of departed sessions.
// Historical sessions (message authors, opening session, ended participants) decide only
// when the thread has no active agent participant (e.g. closed or idle threads). Projects
// are deduplicated by repository ID.
func DeriveThreadContext(current, historical []ProjectIndexRepo, hasCurrent bool) (spaces SpaceSet, projects []string) {
	chosen := current
	if !hasCurrent && len(chosen) == 0 {
		chosen = historical
	}
	if len(chosen) == 0 {
		return SpaceSet{Keys: []string{}}, []string{}
	}
	byID := make(map[int64]ProjectIndexRepo, len(chosen))
	for _, p := range chosen {
		byID[p.ID] = p
	}
	sets := make([]SpaceSet, 0, len(byID))
	names := make([]string, 0, len(byID))
	for _, p := range byID {
		sets = append(sets, SpaceSet{Keys: p.Spaces, AllSpaces: p.AllSpaces})
		names = append(names, p.DisplayName)
	}
	sort.Strings(names)
	return ThreadSpaceSet(sets), names
}
