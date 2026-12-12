package httpapi

import (
	"context"

	"agora/server/internal/domain"
)

// The user's project of a session, resolved in bulk: one load of the user's repositories,
// key aliases, forge host aliases and presences (`loadProjectIndex`), then
// `domain.ProjectIndex.Resolve` per session, the same cascade as the project of a thread
// participant. Sessions are often not linked to a repository (`repository_id` unset): a
// lookup on the link alone reads their projects as untagged.

// sessionProjectColumnsSQL / sessionProjectJoinsSQL select, for a session `s`, what
// `scanSessionProject` reads.
const sessionProjectColumnsSQL = `
	s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''), COALESCE(s.cwd, ''),
	COALESCE(spa.repo, ''), spa.machine_id, spm.owner_user_id`

const sessionProjectJoinsSQL = `
	JOIN agents spa ON spa.id = s.agent_id
	JOIN machines spm ON spm.id = spa.machine_id`

// sessionProjectRow is what a session says about where it works, and who owns its machine.
type sessionProjectRow struct {
	in           domain.SessionProjectInput
	machineOwner int64
}

func (sp *sessionProjectRow) dest() []any {
	return []any{&sp.in.RepositoryID, &sp.in.Remote, &sp.in.RepoRoot, &sp.in.CWD, &sp.in.AgentRepo,
		&sp.in.MachineID, &sp.machineOwner}
}

// resolve gives the user's project of the session. On another user's machine (a teammate's
// session in a shared thread) only the linked repository counts, and only if it is the
// user's: nothing is inferred from a foreign working copy.
func (sp *sessionProjectRow) resolve(userID int64, idx *domain.ProjectIndex) (domain.ProjectIndexRepo, bool) {
	in := sp.in
	if sp.machineOwner != userID {
		in = domain.SessionProjectInput{RepositoryID: in.RepositoryID}
	}
	return idx.Resolve(in)
}

// loadProjectIndex loads, once, what resolves sessions to the user's projects. Empty (no
// match) without a database or on a read error.
func (rt *Router) loadProjectIndex(ctx context.Context, userID int64) *domain.ProjectIndex {
	var repos []domain.ProjectIndexRepo
	keyAliases := map[string]int64{}
	forge := map[string]string{}
	var presences []domain.ProjectIndexPresence
	if rt.deps.DB == nil || userID <= 0 {
		return domain.NewProjectIndex(nil, nil, nil, nil)
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT r.id, r.canonical_key, r.display_name, COALESCE(sv.title, ''), r.merged_into_id,
		       ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = r.id ORDER BY s.key ASC),
		       r.all_spaces
		FROM repositories r
		LEFT JOIN repository_sheet_versions sv
		       ON sv.repository_id = r.id
		      AND sv.version = r.current_version
		      AND r.current_version > 0
		WHERE r.owner_user_id = $1 ORDER BY r.id`, userID); err == nil {
		for rows.Next() {
			var r domain.ProjectIndexRepo
			if rows.Scan(&r.ID, &r.CanonicalKey, &r.DisplayName, &r.SheetTitle, &r.MergedIntoID, &r.Spaces, &r.AllSpaces) == nil {
				repos = append(repos, r)
			}
		}
		rows.Close()
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT alias_key, repository_id FROM repository_key_aliases WHERE owner_user_id = $1`, userID); err == nil {
		for rows.Next() {
			var k string
			var id int64
			if rows.Scan(&k, &id) == nil {
				keyAliases[k] = id
			}
		}
		rows.Close()
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1 ORDER BY id`, userID); err == nil {
		for rows.Next() {
			var a, c string
			if rows.Scan(&a, &c) == nil {
				forge[a] = c
			}
		}
		rows.Close()
	}
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT p.repository_id, p.machine_id, p.path
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		WHERE r.owner_user_id = $1 AND p.archived_at IS NULL`, userID); err == nil {
		for rows.Next() {
			var p domain.ProjectIndexPresence
			if rows.Scan(&p.RepositoryID, &p.MachineID, &p.Path) == nil {
				presences = append(presences, p)
			}
		}
		rows.Close()
	}
	return domain.NewProjectIndex(repos, keyAliases, forge, presences)
}
