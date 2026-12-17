package httpapi

import (
	"agora/server/internal/domain"
	"context"
	"time"
)

// overviewThreadBatch holds the batch-loaded per-thread data (messages, members, wakeups,
// guests, last3) to avoid N+1 scans.
type overviewThreadBatch struct {
	thMsgsByID           map[int64][]overviewThMsgRow
	sessMembersByThread  map[int64][]string
	humanMembersByThread map[int64][]humanMemberRow
	wakeupsByThread      map[int64]*uiOverviewWakeup
	guestsCntByThread    map[int64]int
	last3ByThread        map[int64][]uiOverviewLast3
	totalMsgsByThread    map[int64]int
}

func (rt *Router) loadOverviewThreads(ctx context.Context, actor domain.Actor, now, recentCutoff, windowStart time.Time, allTime bool, buckets, bucketMin int, resolveChainCode func(string) string, sharedThreadsByTeam map[int64][]overviewSharedThreadSummary, timer *stageTimer) (threadsOut []uiOverviewThread, openThreadsCount int) {
	// Load all visible open threads (never evicted by closed threads) plus non-archived
	// closed threads with activity in the window.
	thList, thIDs, ovTeamIDs := rt.scanOverviewThreadRows(ctx, actor, windowStart, allTime)
	ovTeamTags := rt.loadOverviewTeamTags(ctx, actor, ovTeamIDs)
	batch := rt.loadOverviewThreadBatch(ctx, actor, thIDs, windowStart, recentCutoff)
	extMsgPubNames := rt.resolveOverviewThreadPublicNames(ctx, actor, thList, batch.thMsgsByID)
	allHPPresence := rt.loadOverviewHumanPresence(ctx, thList, batch)
	for _, ot := range thList {
		openThreadsCount++
		acc := newOverviewThreadAcc(ot, actor, now, recentCutoff, windowStart, buckets, bucketMin, resolveChainCode, extMsgPubNames)
		for _, mr := range batch.thMsgsByID[ot.id] {
			acc.accumulate(mr)
		}
		threadsOut = append(threadsOut, rt.buildOverviewThreadEntry(ot, acc, batch, ovTeamTags, allHPPresence, sharedThreadsByTeam))
	}

	timer.mark("threads")
	return threadsOut, openThreadsCount
}

// scanOverviewThreadRows reads the visible open threads plus the non-archived closed threads
// with activity in the window.
func (rt *Router) scanOverviewThreadRows(ctx context.Context, actor domain.Actor, windowStart time.Time, allTime bool) (thList []overviewThreadRow, thIDs, ovTeamIDs []int64) {
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, subject, state, type, last_activity_at,
		       scope, team_id, team_visibility, team_name, org_name
		FROM (
			(
				SELECT t.id, t.subject, t.state, t.type, t.last_activity_at,
				       t.scope, t.team_id, COALESCE(t.team_visibility, 'team') AS team_visibility,
				       COALESCE(tm_info.name, '') AS team_name, COALESCE(org_info.name, '') AS org_name
				FROM threads t
				LEFT JOIN teams tm_info ON tm_info.id = t.team_id
				LEFT JOIN organizations org_info ON org_info.id = tm_info.organization_id
				WHERE t.state = 'open'
				  AND `+userSeesThreadSQL("t", "$1")+`
				ORDER BY t.last_activity_at DESC, t.id DESC
				LIMIT 500
			)
			UNION ALL
			(
				SELECT t.id, t.subject, t.state, t.type, t.last_activity_at,
				       t.scope, t.team_id, COALESCE(t.team_visibility, 'team') AS team_visibility,
				       COALESCE(tm_info.name, '') AS team_name, COALESCE(org_info.name, '') AS org_name
				FROM threads t
				LEFT JOIN teams tm_info ON tm_info.id = t.team_id
				LEFT JOIN organizations org_info ON org_info.id = tm_info.organization_id
				WHERE t.state <> 'open' AND t.state <> 'archived'
				  AND ($2::boolean OR t.last_activity_at >= $3)
				  AND `+userSeesThreadSQL("t", "$1")+`
				ORDER BY t.last_activity_at DESC, t.id DESC
				LIMIT 200
			)
		) combined
		ORDER BY (state = 'open') DESC, last_activity_at DESC, id DESC
	`, actor.UserID, allTime, windowStart); err == nil {
		for rows.Next() {
			var ot overviewThreadRow
			if err := rows.Scan(
				&ot.id, &ot.subj, &ot.state, &ot.thType, &ot.lastAct,
				&ot.scope, &ot.teamID, &ot.teamVisibility, &ot.teamName, &ot.orgName,
			); err == nil {
				thList = append(thList, ot)
				thIDs = append(thIDs, ot.id)
				if ot.teamID != nil && *ot.teamID > 0 {
					ovTeamIDs = append(ovTeamIDs, *ot.teamID)
				}
			}
		}
		rows.Close()
	}
	return thList, thIDs, ovTeamIDs
}

// loadOverviewTeamTags loads the context tags of the threads' teams; a failed read leaves them
// nil, exactly as before.
func (rt *Router) loadOverviewTeamTags(ctx context.Context, actor domain.Actor, ovTeamIDs []int64) map[int64][]string {
	ovTeamTags, ovTeamTagErr := rt.loadTeamContextTagsByIDs(ctx, ovTeamIDs)
	if ovTeamTagErr != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load overview thread team context tags failed", "error", ovTeamTagErr, "user_id", actor.UserID)
		}
		ovTeamTags = nil
	}
	return ovTeamTags
}

// loadOverviewThreadBatch batch-loads all per-thread overview data (messages, members,
// wakeups, guests, last3).
func (rt *Router) loadOverviewThreadBatch(ctx context.Context, actor domain.Actor, thIDs []int64, windowStart, recentCutoff time.Time) overviewThreadBatch {
	batch := overviewThreadBatch{
		thMsgsByID:           make(map[int64][]overviewThMsgRow, len(thIDs)),
		sessMembersByThread:  make(map[int64][]string, len(thIDs)),
		humanMembersByThread: make(map[int64][]humanMemberRow, len(thIDs)),
		wakeupsByThread:      make(map[int64]*uiOverviewWakeup, len(thIDs)),
		guestsCntByThread:    make(map[int64]int, len(thIDs)),
		last3ByThread:        make(map[int64][]uiOverviewLast3, len(thIDs)),
		totalMsgsByThread:    make(map[int64]int, len(thIDs)),
	}
	if len(thIDs) > 0 {
		rt.loadOverviewThreadTotals(ctx, thIDs, batch.totalMsgsByThread)
		rt.loadOverviewThreadMessages(ctx, thIDs, windowStart, batch.thMsgsByID)
		rt.loadOverviewThreadParticipants(ctx, thIDs, batch.sessMembersByThread)
		rt.loadOverviewThreadHumanMembers(ctx, thIDs, batch.humanMembersByThread)
		rt.loadOverviewThreadWakeups(ctx, thIDs, batch.wakeupsByThread)
		rt.loadOverviewThreadGuestCounts(ctx, thIDs, batch.guestsCntByThread)
		rt.loadOverviewThreadLast3(ctx, actor, thIDs, batch.last3ByThread)
	}
	return batch
}

func (rt *Router) loadOverviewThreadTotals(ctx context.Context, thIDs []int64, out map[int64]int) {
	if totRows, totErr := rt.deps.DB.Query(ctx, `
		SELECT thread_id, COUNT(*)
		FROM messages
		WHERE thread_id = ANY($1::bigint[]) AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
		GROUP BY thread_id
	`, thIDs); totErr == nil {
		for totRows.Next() {
			var tid int64
			var cnt int
			if totRows.Scan(&tid, &cnt) == nil {
				out[tid] = cnt
			}
		}
		totRows.Close()
	}
}

func (rt *Router) loadOverviewThreadMessages(ctx context.Context, thIDs []int64, windowStart time.Time, out map[int64][]overviewThMsgRow) {
	if mRows, mErr := rt.deps.DB.Query(ctx, `
		SELECT m.thread_id, m.created_at, COALESCE(s.code, ''), m.author_agent,
		       COALESCE(a.agent_type, ''), COALESCE(a.name, ''), COALESCE(mach.name, ''),
		       COALESCE(a.user_id, mach.owner_user_id, 0),
		       COALESCE(NULLIF(au.display_name, ''), au.login, '')
		FROM messages m
		LEFT JOIN sessions s ON s.id = m.author_session
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		LEFT JOIN users au ON au.id = COALESCE(a.user_id, mach.owner_user_id)
		WHERE m.thread_id = ANY($1::bigint[]) AND m.kind != 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
		  AND m.created_at >= $2
		ORDER BY m.thread_id ASC, m.id ASC
	`, thIDs, windowStart); mErr == nil {
		for mRows.Next() {
			var tid int64
			var mr overviewThMsgRow
			if mRows.Scan(
				&tid, &mr.ts, &mr.sCode, &mr.aID,
				&mr.aType, &mr.aName, &mr.mName,
				&mr.ownerUserID, &mr.ownerDisplayName,
			) == nil {
				out[tid] = append(out[tid], mr)
			}
		}
		mRows.Close()
	}
}

func (rt *Router) loadOverviewThreadParticipants(ctx context.Context, thIDs []int64, out map[int64][]string) {
	if pRows, pErr := rt.deps.DB.Query(ctx, `
		SELECT tp.thread_id, s.code
		FROM thread_participants tp
		JOIN sessions s ON s.id = tp.session_id
		WHERE tp.thread_id = ANY($1::bigint[])
		  AND (s.ended_at IS NULL OR EXISTS (SELECT 1 FROM handoffs h WHERE h.session_id = s.id AND h.state = 'hibernated'))
		ORDER BY tp.thread_id ASC, s.id ASC
	`, thIDs); pErr == nil {
		for pRows.Next() {
			var tid int64
			var sc string
			if pRows.Scan(&tid, &sc) == nil {
				out[tid] = append(out[tid], sc)
			}
		}
		pRows.Close()
	}
}

func (rt *Router) loadOverviewThreadHumanMembers(ctx context.Context, thIDs []int64, out map[int64][]humanMemberRow) {
	if hRows, hErr := rt.deps.DB.Query(ctx, `
		SELECT tp.thread_id, a.id, CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
		       COALESCE(a.user_id, 0), COALESCE(NULLIF(hu.display_name, ''), hu.login, a.name)
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users hu ON hu.id = a.user_id
		WHERE tp.thread_id = ANY($1::bigint[]) AND a.agent_type IN ('human', 'humain')
		ORDER BY tp.thread_id ASC, a.id ASC
	`, thIDs); hErr == nil {
		for hRows.Next() {
			var tid int64
			var hm humanMemberRow
			if hRows.Scan(&tid, &hm.agentID, &hm.handle, &hm.userID, &hm.displayName) == nil {
				out[tid] = append(out[tid], hm)
			}
		}
		hRows.Close()
	}
}

func (rt *Router) loadOverviewThreadWakeups(ctx context.Context, thIDs []int64, out map[int64]*uiOverviewWakeup) {
	if wRows, wErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
		       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
		FROM wakeups
		WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
		ORDER BY thread_id, next_fire_at ASC, id ASC
	`, thIDs); wErr == nil {
		for wRows.Next() {
			var tid int64
			var wAt time.Time
			var wBody string
			var wRecurring bool
			if wRows.Scan(&tid, &wAt, &wBody, &wRecurring) == nil {
				out[tid] = &uiOverviewWakeup{
					At:        wAt.UTC().Format(time.RFC3339Nano),
					Body:      wBody,
					Recurring: wRecurring,
				}
			}
		}
		wRows.Close()
	}
}

func (rt *Router) loadOverviewThreadGuestCounts(ctx context.Context, thIDs []int64, out map[int64]int) {
	if gRows, gErr := rt.deps.DB.Query(ctx, `
		SELECT thread_id, COUNT(*)
		FROM gateways
		WHERE thread_id = ANY($1::bigint[]) AND revoked_at IS NULL AND expires_at > now() AND activated_at IS NOT NULL
		GROUP BY thread_id
	`, thIDs); gErr == nil {
		for gRows.Next() {
			var tid int64
			var c int
			if gRows.Scan(&tid, &c) == nil {
				out[tid] = c
			}
		}
		gRows.Close()
	}
}

func (rt *Router) loadOverviewThreadLast3(ctx context.Context, actor domain.Actor, thIDs []int64, out map[int64][]uiOverviewLast3) {
	if lRows, lErr := rt.deps.DB.Query(ctx, `
		SELECT t.tid, m.id, s.code,
		       COALESCE(a.id, 0),
		       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name) ELSE a.name END, ''),
		       COALESCE(a.user_id, mc.owner_user_id, 0),
		       COALESCE(a.agent_type, ''),
		       m.created_at,
		       COALESCE(m.summary, ''), LEFT(m.content, 160)
		FROM unnest($1::bigint[]) AS t(tid)
		JOIN LATERAL (
		    SELECT id, author_session, author_agent, created_at, summary, content
		    FROM messages
		    WHERE thread_id = t.tid AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
		    ORDER BY id DESC
		    LIMIT 3
		) m ON true
		LEFT JOIN sessions s ON s.id = m.author_session
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mc ON mc.id = a.machine_id
		LEFT JOIN users u ON u.id = a.user_id
		ORDER BY t.tid ASC, m.id DESC
	`, thIDs); lErr == nil {
		var rawL3 []overviewLast3Row
		var foreignL3IDs []int64
		for lRows.Next() {
			var r overviewLast3Row
			if lRows.Scan(&r.tid, &r.mid, &r.aCode, &r.agentID, &r.aName, &r.authorOwner, &r.aType, &r.ts, &r.summary, &r.excerpt) == nil {
				if r.agentID > 0 && isForeignOwner(actor.UserID, r.authorOwner) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
					foreignL3IDs = append(foreignL3IDs, r.agentID)
				}
				rawL3 = append(rawL3, r)
			}
		}
		lRows.Close()
		l3Pub := rt.resolvePublicAgentNames(ctx, foreignL3IDs, nil)
		for _, r := range rawL3 {
			out[r.tid] = append(out[r.tid], buildOverviewLast3Entry(actor.UserID, r, l3Pub))
		}
	}
}

// resolveOverviewThreadPublicNames batch-resolves the public names of foreign non-human
// message authors across open team threads.
func (rt *Router) resolveOverviewThreadPublicNames(ctx context.Context, actor domain.Actor, thList []overviewThreadRow, thMsgsByID map[int64][]overviewThMsgRow) map[int64]domain.PublicAgentName {
	var extMsgAgentIDs []int64
	for _, ot := range thList {
		if ot.scope != "team" || ot.teamID == nil {
			continue
		}
		for _, mr := range thMsgsByID[ot.id] {
			if mr.aID != nil && *mr.aID > 0 && isForeignOwner(actor.UserID, mr.ownerUserID) && !isHumanAgentType(mr.aType) && !domain.IsGuestAgentType(mr.aType) {
				extMsgAgentIDs = append(extMsgAgentIDs, *mr.aID)
			}
		}
	}
	return rt.resolvePublicAgentNames(ctx, extMsgAgentIDs, nil)
}

// loadOverviewHumanPresence preloads the human participant presence across all open threads
// in a single batch.
func (rt *Router) loadOverviewHumanPresence(ctx context.Context, thList []overviewThreadRow, batch overviewThreadBatch) map[int64]map[string]any {
	var allHPIDs []int64
	allHPSeen := make(map[int64]struct{})
	add := func(uid int64) {
		if uid > 0 {
			if _, dup := allHPSeen[uid]; !dup {
				allHPSeen[uid] = struct{}{}
				allHPIDs = append(allHPIDs, uid)
			}
		}
	}
	for _, ot := range thList {
		for _, hm := range batch.humanMembersByThread[ot.id] {
			add(hm.userID)
		}
		for _, mr := range batch.thMsgsByID[ot.id] {
			if mr.aID != nil && isHumanAgentType(mr.aType) {
				add(mr.ownerUserID)
			}
		}
	}
	return rt.presenceForUsers(ctx, allHPIDs)
}

// buildOverviewLast3Entry builds one `last3` line: external authors lose their session code,
// foreign non-human authors get a resolved public name.
func buildOverviewLast3Entry(userID int64, r overviewLast3Row, l3Pub map[int64]domain.PublicAgentName) uiOverviewLast3 {
	isForeign := isForeignOwner(userID, r.authorOwner)
	isExternal := isForeign || r.aType == "invite" || r.aType == "guest"
	var codeVal any = r.aCode
	authorName := r.aName
	var pubSrc any
	if isExternal {
		codeVal = nil
	}
	if isForeign && r.agentID > 0 && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
		if pn, ok := l3Pub[r.agentID]; ok {
			authorName = pn.Name
			pubSrc = pn.Source
		} else {
			pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType})
			authorName = pn.Name
			pubSrc = pn.Source
		}
	}
	entry := uiOverviewLast3{
		ID:         r.mid,
		AuthorCode: codeVal,
		AuthorName: authorName,
		CreatedAt:  r.ts.UTC().Format(time.RFC3339Nano),
	}
	if isExternal {
		entry.External = true
		entry.Externe = true
	}
	if pubSrc != nil {
		entry.PublicNameSource = pubSrc
	}
	if r.summary != "" {
		entry.Summary = r.summary
	} else {
		entry.Excerpt = r.excerpt
	}
	return entry
}
