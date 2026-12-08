package httpapi

import (
	"context"
	"fmt"

	"agora/server/internal/domain"
)

type httpPublicAgentSeed struct {
	agentID   int64
	agentType string
	machineID int64
	agentRepo string
	ownerID   int64
	ownerName string
	repoID    *int64
	remote    string
	repoRoot  string
	cwd       string
}

// resolvePublicAgentNames resolves the public display name (current project sheet
// title · tool, or neutral fallback) for a batch of agent IDs using each owner's
// ProjectIndex. Human and guest agents are omitted; raw folder-derived names
// (agents.name, repositories.display_name) are never emitted.
func (rt *Router) resolvePublicAgentNames(
	ctx context.Context,
	agentIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	out := make(map[int64]domain.PublicAgentName)
	if rt.deps.DB == nil || len(agentIDs) == 0 {
		return out
	}

	uniqueIDs := dedupePositiveIDsHTTP(agentIDs)
	if len(uniqueIDs) == 0 {
		return out
	}

	rows, err := rt.deps.DB.Query(ctx, `
		SELECT a.id, COALESCE(a.agent_type, ''), a.machine_id, COALESCE(a.repo, ''),
		       COALESCE(m.owner_user_id, 0),
		       COALESCE(NULLIF(u.display_name, ''), u.login, ''),
		       s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''), COALESCE(s.cwd, '')
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users u ON u.id = m.owner_user_id
		LEFT JOIN LATERAL (
			SELECT s2.repository_id, s2.repo_remote, s2.repo_root, s2.cwd
			FROM sessions s2
			WHERE s2.agent_id = a.id
			ORDER BY (s2.ended_at IS NULL) DESC, s2.last_seen_at DESC, s2.id DESC
			LIMIT 1
		) s ON TRUE
		WHERE a.id = ANY($1::bigint[])
	`, uniqueIDs)
	if err != nil {
		return out
	}
	seeds := make(map[int64]*httpPublicAgentSeed, len(uniqueIDs))
	ownerSet := make(map[int64]struct{})
	for rows.Next() {
		var sd httpPublicAgentSeed
		if rows.Scan(
			&sd.agentID, &sd.agentType, &sd.machineID, &sd.agentRepo,
			&sd.ownerID, &sd.ownerName,
			&sd.repoID, &sd.remote, &sd.repoRoot, &sd.cwd,
		) != nil {
			continue
		}
		if domain.IsHumanAgentType(sd.agentType) || domain.IsGuestAgentType(sd.agentType) {
			continue
		}
		cp := sd
		seeds[sd.agentID] = &cp
		if sd.ownerID > 0 {
			ownerSet[sd.ownerID] = struct{}{}
		}
	}
	rows.Close()
	if len(seeds) == 0 {
		return out
	}

	if len(sessionByAgent) > 0 {
		sessIDs := make([]int64, 0, len(sessionByAgent))
		sessToAgents := make(map[int64][]int64, len(sessionByAgent))
		for aid, sid := range sessionByAgent {
			if sid <= 0 {
				continue
			}
			if _, ok := seeds[aid]; !ok {
				continue
			}
			sessIDs = append(sessIDs, sid)
			sessToAgents[sid] = append(sessToAgents[sid], aid)
		}
		if len(sessIDs) > 0 {
			sRows, sErr := rt.deps.DB.Query(ctx, `
				SELECT s.id, s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''), COALESCE(s.cwd, '')
				FROM sessions s
				WHERE s.id = ANY($1::bigint[])
			`, dedupePositiveIDsHTTP(sessIDs))
			if sErr == nil {
				for sRows.Next() {
					var (
						sid      int64
						repoID   *int64
						remote   string
						repoRoot string
						cwd      string
					)
					if sRows.Scan(&sid, &repoID, &remote, &repoRoot, &cwd) == nil {
						for _, aid := range sessToAgents[sid] {
							if sd := seeds[aid]; sd != nil {
								sd.repoID = repoID
								sd.remote = remote
								sd.repoRoot = repoRoot
								sd.cwd = cwd
							}
						}
					}
				}
				sRows.Close()
			}
		}
	}

	ownerIDs := make([]int64, 0, len(ownerSet))
	for oid := range ownerSet {
		ownerIDs = append(ownerIDs, oid)
	}
	indexes, responderRepoByAgent := rt.loadProjectIndexesByOwners(ctx, ownerIDs)

	for aid, sd := range seeds {
		sheetTitle := ""
		if idx := indexes[sd.ownerID]; idx != nil {
			in := domain.SessionProjectInput{
				RepositoryID: sd.repoID,
				Remote:       sd.remote,
				RepoRoot:     sd.repoRoot,
				CWD:          sd.cwd,
				AgentRepo:    sd.agentRepo,
				MachineID:    sd.machineID,
			}
			if repo, ok := idx.Resolve(in); ok {
				sheetTitle = repo.SheetTitle
			} else if respRepoID, ok := responderRepoByAgent[aid]; ok {
				if repo, ok := idx.Resolve(domain.SessionProjectInput{RepositoryID: &respRepoID}); ok {
					sheetTitle = repo.SheetTitle
				}
			}
		}
		out[aid] = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
			SheetTitle:       sheetTitle,
			OwnerDisplayName: sd.ownerName,
			AgentType:        sd.agentType,
		})
	}
	return out
}

func (rt *Router) loadProjectIndexesByOwners(
	ctx context.Context,
	ownerIDs []int64,
) (map[int64]*domain.ProjectIndex, map[int64]int64) {
	indexes := make(map[int64]*domain.ProjectIndex, len(ownerIDs))
	responderRepoByAgent := make(map[int64]int64)
	if rt.deps.DB == nil || len(ownerIDs) == 0 {
		return indexes, responderRepoByAgent
	}

	reposByOwner := make(map[int64][]domain.ProjectIndexRepo, len(ownerIDs))
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT r.owner_user_id, r.id, r.canonical_key, r.display_name,
		       COALESCE(sv.title, ''), r.merged_into_id, r.responder_agent_id
		FROM repositories r
		LEFT JOIN repository_sheet_versions sv
		       ON sv.repository_id = r.id
		      AND sv.version = r.current_version
		      AND r.current_version > 0
		WHERE r.owner_user_id = ANY($1::bigint[])
		ORDER BY r.id
	`, ownerIDs); err == nil {
		for rows.Next() {
			var (
				oid    int64
				r      domain.ProjectIndexRepo
				respID *int64
			)
			if rows.Scan(&oid, &r.ID, &r.CanonicalKey, &r.DisplayName, &r.SheetTitle, &r.MergedIntoID, &respID) == nil {
				reposByOwner[oid] = append(reposByOwner[oid], r)
				if respID != nil && *respID > 0 {
					if _, exists := responderRepoByAgent[*respID]; !exists {
						responderRepoByAgent[*respID] = r.ID
					}
				}
			}
		}
		rows.Close()
	}

	keyAliasesByOwner := make(map[int64]map[string]int64, len(ownerIDs))
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT owner_user_id, alias_key, repository_id
		FROM repository_key_aliases
		WHERE owner_user_id = ANY($1::bigint[])
	`, ownerIDs); err == nil {
		for rows.Next() {
			var oid, rid int64
			var k string
			if rows.Scan(&oid, &k, &rid) == nil {
				if keyAliasesByOwner[oid] == nil {
					keyAliasesByOwner[oid] = make(map[string]int64)
				}
				keyAliasesByOwner[oid][k] = rid
			}
		}
		rows.Close()
	}

	forgeByOwner := make(map[int64]map[string]string, len(ownerIDs))
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT owner_user_id, alias_host, canonical_host
		FROM forge_aliases
		WHERE owner_user_id = ANY($1::bigint[])
		ORDER BY id
	`, ownerIDs); err == nil {
		for rows.Next() {
			var oid int64
			var a, c string
			if rows.Scan(&oid, &a, &c) == nil {
				if forgeByOwner[oid] == nil {
					forgeByOwner[oid] = make(map[string]string)
				}
				forgeByOwner[oid][a] = c
			}
		}
		rows.Close()
	}

	presencesByOwner := make(map[int64][]domain.ProjectIndexPresence, len(ownerIDs))
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT r.owner_user_id, p.repository_id, p.machine_id, p.path
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		WHERE r.owner_user_id = ANY($1::bigint[]) AND p.archived_at IS NULL
	`, ownerIDs); err == nil {
		for rows.Next() {
			var oid int64
			var p domain.ProjectIndexPresence
			if rows.Scan(&oid, &p.RepositoryID, &p.MachineID, &p.Path) == nil {
				presencesByOwner[oid] = append(presencesByOwner[oid], p)
			}
		}
		rows.Close()
	}

	for _, oid := range ownerIDs {
		indexes[oid] = domain.NewProjectIndex(
			reposByOwner[oid],
			keyAliasesByOwner[oid],
			forgeByOwner[oid],
			presencesByOwner[oid],
		)
	}
	return indexes, responderRepoByAgent
}

// lookupAgentAvailabilityRefs returns active "dispo:<id>" references for the
// given agent IDs in teamID (empty map when teamID <= 0).
func (rt *Router) lookupAgentAvailabilityRefs(ctx context.Context, teamID int64, agentIDs []int64) map[int64]string {
	out := make(map[int64]string)
	if rt.deps.DB == nil || teamID <= 0 || len(agentIDs) == 0 {
		return out
	}
	now := rt.deps.Clock.Now().UTC()
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT agent_id, id
		FROM availabilities
		WHERE team_id = $1
		  AND agent_id = ANY($2::bigint[])
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > $3)
		ORDER BY id ASC
	`, teamID, dedupePositiveIDsHTTP(agentIDs), now)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var aid, avID int64
		if rows.Scan(&aid, &avID) == nil {
			if _, ok := out[aid]; !ok {
				out[aid] = fmt.Sprintf("dispo:%d", avID)
			}
		}
	}
	return out
}

// publicAgentRef returns "dispo:<n>" when the agent has an active team
// availability in the context, otherwise the opaque thread-scoped "agent:<id>".
func publicAgentRef(teamAvailRefs map[int64]string, agentID int64) string {
	if teamAvailRefs != nil {
		if ref := teamAvailRefs[agentID]; ref != "" {
			return ref
		}
	}
	return domain.FormatPublicAgentRef(agentID)
}

func dedupePositiveIDsHTTP(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
