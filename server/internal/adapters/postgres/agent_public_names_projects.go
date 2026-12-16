package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/reqcache"
)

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
	reposByOwner, respByOwner := loadProjectReposByOwner(ctx, q, ownerIDs)
	keyAliasesByOwner := loadProjectKeyAliasesByOwner(ctx, q, ownerIDs)
	forgeByOwner := loadProjectForgeAliasesByOwner(ctx, q, ownerIDs)
	presencesByOwner := loadProjectPresencesByOwner(ctx, q, ownerIDs)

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

func loadProjectReposByOwner(ctx context.Context, q Querier, ownerIDs []int64) (map[int64][]domain.ProjectIndexRepo, map[int64]map[int64]int64) {
	respByOwner := make(map[int64]map[int64]int64, len(ownerIDs))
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
	return reposByOwner, respByOwner
}

func loadProjectKeyAliasesByOwner(ctx context.Context, q Querier, ownerIDs []int64) map[int64]map[string]int64 {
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
	return keyAliasesByOwner
}

func loadProjectForgeAliasesByOwner(ctx context.Context, q Querier, ownerIDs []int64) map[int64]map[string]string {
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
	return forgeByOwner
}

func loadProjectPresencesByOwner(ctx context.Context, q Querier, ownerIDs []int64) map[int64][]domain.ProjectIndexPresence {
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
	return presencesByOwner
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

type systemMessageToSanitize struct {
	ThreadID      int64
	CausedByAgent int64
	EventData     []byte
	Content       string
}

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
	parsed, allAgentIDs, handlesByThread, bareByThread := parseSanitizeSystemMessages(msgs)
	threadRefIDs, threadIDs := resolveSanitizeThreadRefIDs(ctx, q, handlesByThread, bareByThread)
	allAgentIDs = append(allAgentIDs, threadIDs...)
	uniqueIDs := dedupePositiveIDs(allAgentIDs)
	if len(uniqueIDs) == 0 {
		return out
	}
	metaByID, err := loadSanitizeAgentMeta(ctx, q, uniqueIDs)
	if err != nil {
		return out
	}

	perMsgForeign := make([][]int64, len(msgs))
	var allForeignIDs []int64
	for i, pm := range parsed {
		msgForeign, matchedHandles, matchedBare := explicitSanitizeForeignIDs(pm, metaByID, viewerUserID, foreignAll)
		candIDs := threadRefIDs[pm.threadID]
		msgForeign = append(msgForeign, handleSanitizeForeignIDs(pm, candIDs, matchedHandles, metaByID, viewerUserID, foreignAll)...)
		msgForeign = append(msgForeign, bareNameSanitizeForeignIDs(pm, candIDs, matchedBare, metaByID, viewerUserID, foreignAll)...)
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
		masks := buildSanitizeMasks(perMsgForeign[i], metaByID, pubNames)
		out[i] = domain.SanitizeSystemText(m.Content, masks)
	}
	return out
}

type systemMsgParsed struct {
	threadID    int64
	explicitIDs []int64
	handles     []string
	bareNames   []string
}

type systemMsgAgentMeta struct {
	id        int64
	name      string
	machine   string
	handle    string
	agentType string
	ownerID   int64
	ownerName string
}

func parseSanitizeSystemMessages(msgs []systemMessageToSanitize) ([]systemMsgParsed, []int64, map[int64][]string, map[int64][]string) {
	parsed := make([]systemMsgParsed, len(msgs))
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
		parsed[i] = systemMsgParsed{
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
	return parsed, allAgentIDs, handlesByThread, bareByThread
}

func resolveSanitizeThreadRefIDs(ctx context.Context, q Querier, handlesByThread, bareByThread map[int64][]string) (map[int64][]int64, []int64) {
	var extraIDs []int64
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
			extraIDs = append(extraIDs, ids...)
		}
	}
	return threadRefIDs, extraIDs
}

func loadSanitizeAgentMeta(ctx context.Context, q Querier, uniqueIDs []int64) (map[int64]systemMsgAgentMeta, error) {
	metaByID := make(map[int64]systemMsgAgentMeta, len(uniqueIDs))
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
		return nil, err
	}
	for rows.Next() {
		var am systemMsgAgentMeta
		if rows.Scan(&am.id, &am.name, &am.machine, &am.agentType, &am.ownerID, &am.ownerName) == nil {
			am.handle = am.name + "@" + am.machine
			metaByID[am.id] = am
		}
	}
	rows.Close()
	return metaByID, nil
}

func isForeignNonHumanAgent(am systemMsgAgentMeta, viewerUserID int64, foreignAll bool) bool {
	if domain.IsHumanAgentType(am.agentType) || domain.IsGuestAgentType(am.agentType) || strings.EqualFold(am.machine, "gateway") {
		return false
	}
	if foreignAll {
		return true
	}
	return viewerUserID > 0 && am.ownerID > 0 && am.ownerID != viewerUserID
}

func explicitSanitizeForeignIDs(pm systemMsgParsed, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) ([]int64, map[string]struct{}, map[string]struct{}) {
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
		if isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
			msgForeign = append(msgForeign, id)
		}
	}
	return msgForeign, matchedHandles, matchedBare
}

func handleSanitizeForeignIDs(pm systemMsgParsed, candIDs []int64, matchedHandles map[string]struct{}, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) []int64 {
	var msgForeign []int64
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
			if am, ok := metaByID[cid]; ok && am.handle == h && isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
				msgForeign = append(msgForeign, cid)
			}
		}
	}
	return msgForeign
}

func bareNameSanitizeForeignIDs(pm systemMsgParsed, candIDs []int64, matchedBare map[string]struct{}, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) []int64 {
	var msgForeign []int64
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
			if am, ok := metaByID[cid]; ok && am.name == bn && isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
				msgForeign = append(msgForeign, cid)
			}
		}
	}
	return msgForeign
}

func buildSanitizeMasks(foreignIDs []int64, metaByID map[int64]systemMsgAgentMeta, pubNames map[int64]domain.PublicAgentName) []domain.AgentTextMask {
	masks := make([]domain.AgentTextMask, 0, len(foreignIDs))
	for _, id := range foreignIDs {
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
	return masks
}
