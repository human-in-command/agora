package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.PublicAgentNameResolver = (*MessagingRepo)(nil)

// ResolvePublicAgentNames implements ports.PublicAgentNameResolver as the
// single PostgreSQL-backed batch resolver shared by repositories and HTTP handlers.
func (r *MessagingRepo) ResolvePublicAgentNames(
	ctx context.Context,
	agentIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	return resolvePublicAgentNames(ctx, QuerierFromContext(ctx, r.pool), agentIDs, sessionByAgent)
}

// ResolveThreadAgentIDsByRefs implements ports.PublicAgentNameResolver by
// resolving legacy handles and bare agent names strictly within the agent
// scope of threadID (participants, invites, message authors/causers, and the
// thread's team availabilities for historical withdrawal lines).
func (r *MessagingRepo) ResolveThreadAgentIDsByRefs(
	ctx context.Context,
	threadID int64,
	handles []string,
	bareNames []string,
) []int64 {
	return resolveThreadAgentIDsByRefs(ctx, QuerierFromContext(ctx, r.pool), threadID, handles, bareNames)
}

type publicAgentSeed struct {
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

func resolvePublicAgentNames(
	ctx context.Context,
	q Querier,
	agentIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	out := make(map[int64]domain.PublicAgentName)
	if q == nil || len(agentIDs) == 0 {
		return out
	}

	uniqueIDs := dedupePositiveIDs(agentIDs)
	if len(uniqueIDs) == 0 {
		return out
	}
	seeds, ownerSet, ok := loadPublicAgentSeeds(ctx, q, uniqueIDs)
	if !ok {
		return out
	}
	if len(seeds) == 0 {
		return out
	}

	// If callers pinned a specific session for some agents, prefer its project context.
	applySessionProjectOverrides(ctx, q, seeds, sessionByAgent)

	ownerIDs := make([]int64, 0, len(ownerSet))
	for oid := range ownerSet {
		ownerIDs = append(ownerIDs, oid)
	}
	indexes, responderRepoByAgent := loadProjectIndexesByOwners(ctx, q, ownerIDs)

	for aid, sd := range seeds {
		out[aid] = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
			SheetTitle:       publicAgentSheetTitle(aid, sd, indexes, responderRepoByAgent),
			OwnerDisplayName: sd.ownerName,
			AgentType:        sd.agentType,
		})
	}
	return out
}

func loadPublicAgentSeeds(ctx context.Context, q Querier, uniqueIDs []int64) (map[int64]*publicAgentSeed, map[int64]struct{}, bool) {
	rows, err := q.Query(ctx, `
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
		return nil, nil, false
	}
	seeds := make(map[int64]*publicAgentSeed, len(uniqueIDs))
	ownerSet := make(map[int64]struct{})
	for rows.Next() {
		var sd publicAgentSeed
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
	return seeds, ownerSet, true
}

func applySessionProjectOverrides(ctx context.Context, q Querier, seeds map[int64]*publicAgentSeed, sessionByAgent map[int64]int64) {
	if len(sessionByAgent) == 0 {
		return
	}
	sessIDs, sessToAgents := sessionOverrideTargets(seeds, sessionByAgent)
	if len(sessIDs) == 0 {
		return
	}
	sRows, sErr := q.Query(ctx, `
		SELECT s.id, s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''), COALESCE(s.cwd, '')
		FROM sessions s
		WHERE s.id = ANY($1::bigint[])
	`, dedupePositiveIDs(sessIDs))
	if sErr != nil {
		return
	}
	defer sRows.Close()
	applyLoadedSessionOverrides(seeds, sessToAgents, sRows)
}

func sessionOverrideTargets(seeds map[int64]*publicAgentSeed, sessionByAgent map[int64]int64) ([]int64, map[int64][]int64) {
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
	return sessIDs, sessToAgents
}

func applyLoadedSessionOverrides(seeds map[int64]*publicAgentSeed, sessToAgents map[int64][]int64, sRows pgx.Rows) {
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
}

func publicAgentSheetTitle(aid int64, sd *publicAgentSeed, indexes map[int64]*domain.ProjectIndex, responderRepoByAgent map[int64]int64) string {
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
	return sheetTitle
}

// resolveThreadAgentIDsByRefs resolves legacy raw handles ("name@machine") and
// bare agent names strictly within the agent scope of threadID, preventing
// homonymous agents belonging to unrelated owners/threads from colliding.
func resolveThreadAgentIDsByRefs(
	ctx context.Context,
	q Querier,
	threadID int64,
	handles []string,
	bareNames []string,
) []int64 {
	if q == nil || threadID <= 0 {
		return nil
	}
	uHandles := dedupeStrings(handles)
	uBare := dedupeStrings(bareNames)
	if len(uHandles) == 0 && len(uBare) == 0 {
		return nil
	}
	// The thread's agent scope is computed once (index-friendly, one pass per
	// source) instead of probing every name-matching agent against the whole
	// message history with an OR predicate, which scaled with thread size.
	rows, err := q.Query(ctx, `
		WITH thread_agents AS (
			SELECT agent_id FROM thread_participants WHERE thread_id = $1
			UNION
			SELECT av.agent_id
			FROM availabilities av
			JOIN threads th ON th.id = $1 AND th.team_id IS NOT NULL AND av.team_id = th.team_id
			UNION
			SELECT target_agent_id FROM pending_agent_invites WHERE thread_id = $1
			UNION
			SELECT agent_id FROM pending_invitations WHERE thread_id = $1
			UNION
			SELECT unnest(ARRAY[author_agent, caused_by_agent]) FROM messages WHERE thread_id = $1
		)
		SELECT a.id
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE (
			(array_length($2::text[], 1) IS NOT NULL AND (a.name || '@' || m.name) = ANY($2::text[]))
			OR (array_length($3::text[], 1) IS NOT NULL AND a.name = ANY($3::text[]))
		)
		AND a.id IN (SELECT agent_id FROM thread_agents)
	`, threadID, uHandles, uBare)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}
