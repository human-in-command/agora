package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/reqcache"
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

// resolvePublicAgentNames computes the public display name (sheet title · tool,
// or neutral fallback) for a batch of agent IDs using each owner's ProjectIndex.
// Human and guest agents are skipped; raw agents.name and repositories.display_name
// are never emitted as public names.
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
		return out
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
	if len(seeds) == 0 {
		return out
	}

	// If callers pinned a specific session for some agents, prefer its project context.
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
			sRows, sErr := q.Query(ctx, `
				SELECT s.id, s.repository_id, COALESCE(s.repo_remote, ''), COALESCE(s.repo_root, ''), COALESCE(s.cwd, '')
				FROM sessions s
				WHERE s.id = ANY($1::bigint[])
			`, dedupePositiveIDs(sessIDs))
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
	indexes, responderRepoByAgent := loadProjectIndexesByOwners(ctx, q, ownerIDs)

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

// loadProjectIndexesByOwners returns each owner's project index and, for responder agents,
// the repository they answer for (the lowest repository id wins). Under a context made by
// reqcache.WithProjectIndexes an owner already loaded in the request is not read again.
func loadProjectIndexesByOwners(
	ctx context.Context,
	q Querier,
	ownerIDs []int64,
) (map[int64]*domain.ProjectIndex, map[int64]int64) {
	cache := reqcache.ProjectIndexesFrom(ctx)
	if cache == nil {
		indexes, respByOwner := loadProjectIndexesByOwnersUncached(ctx, q, ownerIDs)
		return indexes, mergeResponderRepos(ownerIDs, respByOwner)
	}
	var missing []int64
	for _, oid := range ownerIDs {
		if _, ok := cache.Get(oid); !ok {
			missing = append(missing, oid)
		}
	}
	if len(missing) > 0 {
		indexes, respByOwner := loadProjectIndexesByOwnersUncached(ctx, q, missing)
		for _, oid := range missing {
			cache.Put(oid, reqcache.OwnerIndex{Index: indexes[oid], Responders: respByOwner[oid]})
		}
	}
	indexes := make(map[int64]*domain.ProjectIndex, len(ownerIDs))
	respByOwner := make(map[int64]map[int64]int64, len(ownerIDs))
	for _, oid := range ownerIDs {
		c, _ := cache.Get(oid)
		indexes[oid] = c.Index
		respByOwner[oid] = c.Responders
	}
	return indexes, mergeResponderRepos(ownerIDs, respByOwner)
}

func mergeResponderRepos(ownerIDs []int64, respByOwner map[int64]map[int64]int64) map[int64]int64 {
	out := make(map[int64]int64)
	for _, oid := range ownerIDs {
		for agentID, repoID := range respByOwner[oid] {
			if prev, ok := out[agentID]; !ok || repoID < prev {
				out[agentID] = repoID
			}
		}
	}
	return out
}

func loadProjectIndexesByOwnersUncached(
	ctx context.Context,
	q Querier,
	ownerIDs []int64,
) (map[int64]*domain.ProjectIndex, map[int64]map[int64]int64) {
	indexes := make(map[int64]*domain.ProjectIndex, len(ownerIDs))
	respByOwner := make(map[int64]map[int64]int64, len(ownerIDs))
	if len(ownerIDs) == 0 {
		return indexes, respByOwner
	}

	reposByOwner := make(map[int64][]domain.ProjectIndexRepo, len(ownerIDs))
	if rows, err := q.Query(ctx, `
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
					if respByOwner[oid] == nil {
						respByOwner[oid] = make(map[int64]int64)
					}
					if _, exists := respByOwner[oid][*respID]; !exists {
						respByOwner[oid][*respID] = r.ID
					}
				}
			}
		}
		rows.Close()
	}

	keyAliasesByOwner := make(map[int64]map[string]int64, len(ownerIDs))
	if rows, err := q.Query(ctx, `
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
	if rows, err := q.Query(ctx, `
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
	if rows, err := q.Query(ctx, `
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
	return indexes, respByOwner
}

// lookupAgentAvailabilityRefs returns active "dispo:<id>" refs for agentIDs
// within teamID (if teamID > 0).
func lookupAgentAvailabilityRefs(ctx context.Context, q Querier, teamID int64, agentIDs []int64, now time.Time) map[int64]string {
	out := make(map[int64]string)
	if q == nil || teamID <= 0 || len(agentIDs) == 0 {
		return out
	}
	rows, err := q.Query(ctx, `
		SELECT agent_id, id
		FROM availabilities
		WHERE team_id = $1
		  AND agent_id = ANY($2::bigint[])
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > $3)
		ORDER BY id ASC
	`, teamID, dedupePositiveIDs(agentIDs), now)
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

func dedupePositiveIDs(ids []int64) []int64 {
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

func dedupeStrings(vals []string) []string {
	seen := make(map[string]struct{}, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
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

type systemMessageToSanitize struct {
	ThreadID      int64
	CausedByAgent int64
	EventData     []byte
	Content       string
}

// sanitizeSystemMessagesBatch sanitizes a batch of system message contents for
// viewerUserID (or all non-human non-guest agents when foreignAll is true),
// scoping handle and bare-name resolution per thread and per message so
// homonymous agents owned by the viewer stay unmasked on their own lines while
// ambiguous historical references are safely masked.
func sanitizeSystemMessagesBatch(
	ctx context.Context,
	q Querier,
	viewerUserID int64,
	foreignAll bool,
	msgs []systemMessageToSanitize,
) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.Content
	}
	if q == nil || len(msgs) == 0 || (!foreignAll && viewerUserID <= 0) {
		return out
	}

	type parsedMsg struct {
		threadID    int64
		explicitIDs []int64
		handles     []string
		bareNames   []string
	}
	parsed := make([]parsedMsg, len(msgs))
	var allAgentIDs []int64
	handlesByThread := make(map[int64][]string)
	bareByThread := make(map[int64][]string)

	for i, m := range msgs {
		refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
		var exp []int64
		if m.CausedByAgent > 0 {
			exp = append(exp, m.CausedByAgent)
		}
		exp = append(exp, refs.AgentIDs...)
		exp = dedupePositiveIDs(exp)
		parsed[i] = parsedMsg{
			threadID:    m.ThreadID,
			explicitIDs: exp,
			handles:     refs.Handles,
			bareNames:   refs.BareNames,
		}
		allAgentIDs = append(allAgentIDs, exp...)
		if m.ThreadID > 0 {
			if len(refs.Handles) > 0 {
				handlesByThread[m.ThreadID] = append(handlesByThread[m.ThreadID], refs.Handles...)
			}
			if len(refs.BareNames) > 0 {
				bareByThread[m.ThreadID] = append(bareByThread[m.ThreadID], refs.BareNames...)
			}
		}
	}

	threadRefIDs := make(map[int64][]int64)
	threadIDsSeen := make(map[int64]struct{})
	for tid := range handlesByThread {
		threadIDsSeen[tid] = struct{}{}
	}
	for tid := range bareByThread {
		threadIDsSeen[tid] = struct{}{}
	}
	for tid := range threadIDsSeen {
		ids := resolveThreadAgentIDsByRefs(ctx, q, tid, handlesByThread[tid], bareByThread[tid])
		if len(ids) > 0 {
			threadRefIDs[tid] = ids
			allAgentIDs = append(allAgentIDs, ids...)
		}
	}

	uniqueIDs := dedupePositiveIDs(allAgentIDs)
	if len(uniqueIDs) == 0 {
		return out
	}

	type agentMeta struct {
		id        int64
		name      string
		machine   string
		handle    string
		agentType string
		ownerID   int64
		ownerName string
	}
	metaByID := make(map[int64]agentMeta, len(uniqueIDs))
	rows, err := q.Query(ctx, `
		SELECT a.id, a.name, m.name, COALESCE(a.agent_type, ''),
		       COALESCE(a.user_id, m.owner_user_id, 0),
		       COALESCE(NULLIF(ou.display_name, ''), ou.login, '')
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users ou ON ou.id = COALESCE(a.user_id, m.owner_user_id)
		WHERE a.id = ANY($1::bigint[])
	`, uniqueIDs)
	if err != nil {
		return out
	}
	for rows.Next() {
		var am agentMeta
		if rows.Scan(&am.id, &am.name, &am.machine, &am.agentType, &am.ownerID, &am.ownerName) == nil {
			am.handle = am.name + "@" + am.machine
			metaByID[am.id] = am
		}
	}
	rows.Close()

	isForeignNonHuman := func(am agentMeta) bool {
		if domain.IsHumanAgentType(am.agentType) || domain.IsGuestAgentType(am.agentType) || strings.EqualFold(am.machine, "gateway") {
			return false
		}
		if foreignAll {
			return true
		}
		return viewerUserID > 0 && am.ownerID > 0 && am.ownerID != viewerUserID
	}

	perMsgForeign := make([][]int64, len(msgs))
	var allForeignIDs []int64
	for i, pm := range parsed {
		matchedHandles := make(map[string]struct{}, len(pm.explicitIDs))
		matchedBare := make(map[string]struct{}, len(pm.explicitIDs))
		var msgForeign []int64
		for _, id := range pm.explicitIDs {
			am, ok := metaByID[id]
			if !ok {
				continue
			}
			matchedHandles[am.handle] = struct{}{}
			matchedBare[am.name] = struct{}{}
			if isForeignNonHuman(am) {
				msgForeign = append(msgForeign, id)
			}
		}
		candIDs := threadRefIDs[pm.threadID]
		for _, h := range pm.handles {
			if _, ok := matchedHandles[h]; ok {
				continue
			}
			if !foreignAll && viewerUserID > 0 {
				viewerOwnsHandle := false
				for _, cid := range candIDs {
					if am, ok := metaByID[cid]; ok && am.handle == h && am.ownerID == viewerUserID {
						viewerOwnsHandle = true
						break
					}
				}
				if viewerOwnsHandle {
					continue
				}
			}
			for _, cid := range candIDs {
				if am, ok := metaByID[cid]; ok && am.handle == h && isForeignNonHuman(am) {
					msgForeign = append(msgForeign, cid)
				}
			}
		}
		for _, bn := range pm.bareNames {
			if _, ok := matchedBare[bn]; ok {
				continue
			}
			if !foreignAll && viewerUserID > 0 {
				viewerOwnsBare := false
				for _, cid := range candIDs {
					if am, ok := metaByID[cid]; ok && am.name == bn && am.ownerID == viewerUserID {
						viewerOwnsBare = true
						break
					}
				}
				if viewerOwnsBare {
					continue
				}
			}
			for _, cid := range candIDs {
				if am, ok := metaByID[cid]; ok && am.name == bn && isForeignNonHuman(am) {
					msgForeign = append(msgForeign, cid)
				}
			}
		}
		msgForeign = dedupePositiveIDs(msgForeign)
		perMsgForeign[i] = msgForeign
		allForeignIDs = append(allForeignIDs, msgForeign...)
	}

	allForeignIDs = dedupePositiveIDs(allForeignIDs)
	if len(allForeignIDs) == 0 {
		return out
	}

	pubNames := resolvePublicAgentNames(ctx, q, allForeignIDs, nil)
	for i, m := range msgs {
		if len(perMsgForeign[i]) == 0 {
			continue
		}
		masks := make([]domain.AgentTextMask, 0, len(perMsgForeign[i]))
		for _, id := range perMsgForeign[i] {
			am, ok := metaByID[id]
			if !ok {
				continue
			}
			pub := ""
			if pn, ok := pubNames[id]; ok && strings.TrimSpace(pn.Name) != "" {
				pub = pn.Name
			} else {
				pub = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: am.ownerName,
					AgentType:        am.agentType,
				}).Name
			}
			masks = append(masks, domain.AgentTextMask{
				Handle:     am.handle,
				Name:       am.name,
				PublicName: pub,
			})
		}
		out[i] = domain.SanitizeSystemText(m.Content, masks)
	}
	return out
}
