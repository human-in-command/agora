package httpapi

import (
	"context"
	"sort"
	"time"

	"agora/server/internal/domain"
)

// buildThreadListItemsJSON renders a page of the thread list. `contexts` holds the threads'
// derived work/personal contexts when the caller already loaded them (context filter); nil
// loads them here.
func (rt *Router) buildThreadListItemsJSON(ctx context.Context, actor domain.Actor, items []domain.ThreadDetail, contexts map[int64]threadContext) []map[string]any {
	timer := stageTimerFromContext(ctx)
	now := rt.deps.Clock.Now().UTC()
	out := make([]map[string]any, 0, len(items))
	if len(items) == 0 {
		return out
	}

	threadIDs := make([]int64, 0, len(items))
	agentIDSet := make(map[int64]struct{})
	sessionIDSet := make(map[int64]struct{})
	teamIDSet := make(map[int64]struct{})
	for _, th := range items {
		threadIDs = append(threadIDs, th.ID)
		if th.Scope == "team" && th.TeamID != nil && *th.TeamID > 0 {
			teamIDSet[*th.TeamID] = struct{}{}
		}
		if th.CreatedBy > 0 {
			agentIDSet[th.CreatedBy] = struct{}{}
		}
		for _, p := range th.Participants {
			if p.AgentID > 0 {
				agentIDSet[p.AgentID] = struct{}{}
			}
			if p.SessionID != nil && *p.SessionID > 0 {
				sessionIDSet[*p.SessionID] = struct{}{}
			}
		}
	}

	agentIDs := make([]int64, 0, len(agentIDSet))
	for id := range agentIDSet {
		agentIDs = append(agentIDs, id)
	}
	sessionIDs := make([]int64, 0, len(sessionIDSet))
	for id := range sessionIDSet {
		sessionIDs = append(sessionIDs, id)
	}
	teamIDs := make([]int64, 0, len(teamIDSet))
	for id := range teamIDSet {
		teamIDs = append(teamIDs, id)
	}
	agentsMap, sessMap := rt.lookupThreadListIdentities(ctx, actor.UserID, agentIDs, sessionIDs)
	teamsMap := rt.lookupThreadTeams(ctx, teamIDs)
	timer.mark("identities")

	type pinRow struct {
		kind     string
		note     *string
		pinnedAt time.Time
	}
	pins := make(map[int64]pinRow)
	msgCounts := make(map[int64]int)
	openReqs := make(map[int64]int)
	goalMsgsSince := make(map[int64]int)
	partMsgCounts := make(map[[2]int64]int)
	lastMsgInfo := make(map[int64]struct {
		id     int64
		kind   string
		author *string
	})
	nextWakeups := make(map[int64]map[string]any)
	workingMap := rt.computeThreadsWorkingState(ctx, actor.UserID, threadIDs, false)
	timer.mark("working_state")
	humanAgentID := int64(0)

	if rt.deps.DB != nil {
		// Resolve operator's human agent ID for me_participant.
		if actor.UserID > 0 {
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT id FROM agents
				WHERE user_id = $1 AND agent_type IN ('human', 'humain')
				ORDER BY id ASC LIMIT 1
			`, actor.UserID).Scan(&humanAgentID)
		}

		// Load pins/marks for this user.
		if actor.UserID > 0 {
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT thread_id, kind, note, pinned_at
				FROM thread_pins
				WHERE user_id = $1 AND thread_id = ANY($2::bigint[])
			`, actor.UserID, threadIDs); err == nil {
				defer rows.Close()
				for rows.Next() {
					var tid int64
					var pr pinRow
					if err := rows.Scan(&tid, &pr.kind, &pr.note, &pr.pinnedAt); err == nil {
						pins[tid] = pr
					}
				}
			}
		}

		// Load total and per-participant message counts in a single pass.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT thread_id,
			       CASE WHEN author_agent IS NOT NULL AND kind != 'system' THEN author_agent ELSE 0 END,
			       COUNT(*)
			FROM messages
			WHERE thread_id = ANY($1::bigint[]) AND deleted_at IS NULL AND archived_at IS NULL
			GROUP BY 1, 2
		`, threadIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid, aid int64
				var c int
				if err := rows.Scan(&tid, &aid, &c); err == nil {
					msgCounts[tid] += c
					if aid > 0 {
						partMsgCounts[[2]int64{tid, aid}] = c
					}
				}
			}
		}

		// Load open requests count per thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT m.thread_id, COUNT(DISTINCT m.id)
			FROM messages m
			JOIN request_statuses rs ON rs.message_id = m.id
			WHERE m.thread_id = ANY($1::bigint[])
			  AND m.kind = 'request'
			  AND m.deleted_at IS NULL
			  AND m.withdrawn_at IS NULL
			  AND m.answered_at IS NULL
			  AND rs.done_at IS NULL
			GROUP BY m.thread_id
		`, threadIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid int64
				var c int
				if err := rows.Scan(&tid, &c); err == nil {
					openReqs[tid] = c
				}
			}
		}

		// Load last visible message per thread using a backward index scan per thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.tid, m.id, m.kind, m.author_agent,
			       COALESCE(a.agent_type, ''), COALESCE(a.user_id, mach.owner_user_id, 0),
			       CASE
			         WHEN a.id IS NULL THEN NULL
			         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
			         WHEN $2::bigint > 0 AND COALESCE(a.user_id, mach.owner_user_id) IS NOT NULL AND COALESCE(a.user_id, mach.owner_user_id) <> $2 THEN a.name
			         ELSE a.name || '@' || mach.name
			       END
			FROM unnest($1::bigint[]) AS t(tid)
			JOIN LATERAL (
			    SELECT id, kind, author_agent
			    FROM messages
			    WHERE thread_id = t.tid
			      AND deleted_at IS NULL
			      AND archived_at IS NULL
			      AND NOT (
			          kind = 'system'
			          AND event = 'goal'
			          AND (event_data->>'confirmed' = 'true' OR event_data->>'reconfirme' = 'true')
			      )
			    ORDER BY id DESC
			    LIMIT 1
			) m ON true
			LEFT JOIN agents a ON a.id = m.author_agent
			LEFT JOIN machines mach ON mach.id = a.machine_id
		`, threadIDs, actor.UserID); err == nil {
			defer rows.Close()
			type rawLastMsg struct {
				tid     int64
				mid     int64
				kind    string
				agentID *int64
				aType   string
				ownerID int64
				author  *string
			}
			var rawLast []rawLastMsg
			var foreignLastIDs []int64
			for rows.Next() {
				var r rawLastMsg
				if err := rows.Scan(&r.tid, &r.mid, &r.kind, &r.agentID, &r.aType, &r.ownerID, &r.author); err == nil {
					if r.agentID != nil && *r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
						if _, ok := agentsMap[*r.agentID]; !ok {
							foreignLastIDs = append(foreignLastIDs, *r.agentID)
						}
					}
					rawLast = append(rawLast, r)
				}
			}
			extraPub := rt.resolvePublicAgentNames(ctx, foreignLastIDs, nil)
			for _, r := range rawLast {
				author := r.author
				if r.agentID != nil && *r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
					var pub string
					if ident, ok := agentsMap[*r.agentID]; ok {
						pub = ident.publicNameForForeign()
					} else if pn, ok := extraPub[*r.agentID]; ok {
						pub = pn.Name
					} else {
						pub = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType}).Name
					}
					author = &pub
				}
				lastMsgInfo[r.tid] = struct {
					id     int64
					kind   string
					author *string
				}{id: r.mid, kind: r.kind, author: author}
			}
		}

		// Load non-system message counts since each thread's goal review timestamp in one bulk pass.
		goalThreadIDs := make([]int64, 0, len(items))
		goalReviewedAts := make([]time.Time, 0, len(items))
		for _, th := range items {
			if rev := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt); rev != nil {
				goalThreadIDs = append(goalThreadIDs, th.ID)
				goalReviewedAts = append(goalReviewedAts, *rev)
			}
		}
		if len(goalThreadIDs) > 0 {
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT g.tid, COUNT(m.id)::int
				FROM unnest($1::bigint[], $2::timestamptz[]) AS g(tid, since_at)
				LEFT JOIN messages m
				  ON m.thread_id = g.tid
				 AND m.created_at > g.since_at
				 AND m.kind <> 'system'
				 AND m.deleted_at IS NULL
				 AND m.archived_at IS NULL
				GROUP BY g.tid
			`, goalThreadIDs, goalReviewedAts); err == nil {
				defer rows.Close()
				for rows.Next() {
					var tid int64
					var c int
					if err := rows.Scan(&tid, &c); err == nil {
						goalMsgsSince[tid] = c
					}
				}
			}
		}

		// Load next active wakeup per thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
			       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
			FROM wakeups
			WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
			ORDER BY thread_id, next_fire_at ASC
		`, threadIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid int64
				var at time.Time
				var body string
				var recurring bool
				if err := rows.Scan(&tid, &at, &body, &recurring); err == nil {
					nextWakeups[tid] = map[string]any{
						"at":        at.UTC().Format(time.RFC3339Nano),
						"body":      body,
						"recurring": recurring,
					}
				}
			}
		}
	}

	for _, th := range items {
		createdByObj := map[string]any(nil)
		if ident, ok := agentsMap[th.CreatedBy]; ok {
			createdByObj = ident.toJSONForViewer(actor.UserID)
		} else if th.CreatedByHandle != "" {
			createdByObj = map[string]any{
				"handle":       th.CreatedByHandle,
				"name":         th.CreatedByHandle,
				"machine":      "",
				"agent_type":   "",
				"repo":         "aucun",
				"session_id":   nil,
				"session_code": nil,
				"session_role": nil,
			}
		}

		// Sort participants by handle ASC to match Python.
		sortedParts := make([]domain.ThreadParticipant, len(th.Participants))
		copy(sortedParts, th.Participants)
		sort.Slice(sortedParts, func(i, j int) bool {
			hi := participantHandleV3(sortedParts[i], agentsMap)
			hj := participantHandleV3(sortedParts[j], agentsMap)
			if hi != hj {
				return hi < hj
			}
			return sortedParts[i].ID < sortedParts[j].ID
		})

		meParticipant := false
		callerParticipant := false
		partsJSON := make([]map[string]any, 0, len(sortedParts))
		for _, p := range sortedParts {
			if humanAgentID > 0 && p.AgentID == humanAgentID {
				meParticipant = true
			}
			if actor.Kind == domain.ActorSession && actor.AgentID == p.AgentID &&
				(p.SessionID == nil || *p.SessionID == actor.SessionID) {
				callerParticipant = true
				meParticipant = true
			}
			ident := agentsMap[p.AgentID]
			handle := ident.Handle
			if handle == "" {
				handle = p.Handle()
			}
			if isGatewayParticipant(p.AgentType, p.MachineName, handle) || isGatewayParticipant(ident.AgentType, ident.Machine, handle) {
				continue
			}
			repo := ident.Repo
			if repo == "" {
				repo = "aucun"
			}
			var sCode, sRole, presVal, presNote, presAt any
			if p.SessionID != nil {
				if si, ok := sessMap[*p.SessionID]; ok {
					if si.code != "" {
						sCode = si.code
					}
					if si.role != "" {
						sRole = si.role
					}
					if si.presence != nil {
						presVal = nullableString(si.presence.Presence)
						presNote = nullableString(si.presence.PresenceNote)
						presAt = nullableTime(si.presence.PresenceAt)
					}
				}
			}
			partOwnerID := ident.OwnerUserID
			if partOwnerID == 0 {
				partOwnerID = p.OwnerUserID
			}
			isForeign := isForeignOwner(actor.UserID, partOwnerID)
			foreignAgent := isForeign && !isHumanAgentType(p.AgentType) && !isHumanAgentType(ident.AgentType)
			partName := p.AgentName
			if ident.Name != "" {
				partName = ident.Name
			}
			var handleVal any = handle
			var machineVal any = p.MachineName
			var repoVal any = repo
			if isForeign {
				machineVal = nil
				repoVal = nil
			}
			if foreignAgent {
				handleVal = nil
				sCode = nil
				presNote = nil
				partName = ident.publicNameForForeign()
			}
			partItem := map[string]any{
				"handle":        handleVal,
				"name":          partName,
				"machine":       machineVal,
				"agent_type":    formatAgentTypeV3(p.AgentType),
				"repo":          repoVal,
				"session_id":    p.SessionID,
				"session_code":  sCode,
				"session_role":  sRole,
				"presence":      presVal,
				"presence_note": presNote,
				"presence_at":   presAt,
				"role":          p.Role,
				"messages":      partMsgCounts[[2]int64{th.ID, p.AgentID}],
			}
			if foreignAgent {
				partItem["display_name"] = partName
				partItem["public_name_source"] = ident.publicNameSourceForForeign()
				if ident.OwnerDisplayName != "" {
					partItem["owner_display_name"] = ident.OwnerDisplayName
				}
				if ref := ident.publicRefForForeign(); ref != "" {
					partItem["ref"] = ref
				}
				partItem["external"] = true
				partItem["externe"] = true
			}
			if !foreignAgent && p.SessionID != nil {
				if si, ok := sessMap[*p.SessionID]; ok {
					applyOwnedSessionQuadruplet(partItem, true, "", si.toolAccountID, si.provider, si.accountLabel, si.model)
				}
			}
			partsJSON = append(partsJSON, partItem)
		}

		var teamVis any
		if th.Scope == "team" && th.TeamVisibility != "" {
			teamVis = th.TeamVisibility
		}

		reviewedAt := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt)
		var goalDate any
		goalStale := false
		goalMessagesSince := 0
		if reviewedAt != nil {
			goalDate = domain.GoalShortDate(reviewedAt)
			goalMessagesSince = goalMsgsSince[th.ID]
			goalStale = domain.GoalIsStale(th.Goal, reviewedAt, goalMessagesSince, now)
		}

		var markObj any
		pinned := false
		if pr, ok := pins[th.ID]; ok {
			markObj = map[string]any{
				"kind":  pr.kind,
				"note":  pr.note,
				"since": pr.pinnedAt.UTC().Format(time.RFC3339Nano),
			}
			pinned = pr.kind == "pin"
		}

		lm := lastMsgInfo[th.ID]
		var lastMsgAuthor any
		if lm.author != nil {
			lastMsgAuthor = *lm.author
		}
		var lastMsgKind any
		if lm.kind != "" {
			lastMsgKind = lm.kind
		}
		var lastVisibleID any = th.LastMessageID
		if lm.id > 0 {
			lastVisibleID = lm.id
		}
		lastMessageSilent := th.LastMessageID != nil && *th.LastMessageID > 0 && lm.id > 0 && *th.LastMessageID > lm.id

		var nextWakeup any
		if nw, ok := nextWakeups[th.ID]; ok {
			nextWakeup = nw
		}

		mandateMode := th.MandateMode
		if mandateMode == "" {
			mandateMode = "floating"
		}

		entryMode := "request"
		if callerParticipant {
			entryMode = "participant"
		} else if th.Scope == "team" {
			entryMode = "team"
		} else if normalizeAccessV3(th.Access) == "free" {
			entryMode = "free"
		}

		out = append(out, map[string]any{
			"id":                      th.ID,
			"type":                    th.Type,
			"subject":                 th.Subject,
			"state":                   th.State,
			"scope":                   th.Scope,
			"team":                    threadTeamJSON(th.Scope, th.TeamID, teamsMap),
			"team_visibility":         teamVis,
			"refers_to":               th.RefersTo,
			"me_participant":          meParticipant,
			"dimmed":                  false,
			"tier":                    computeThreadTier(th.LastActivityAt, now),
			"access":                  normalizeAccessV3(th.Access),
			"entry":                   entryMode,
			"created_by":              createdByObj,
			"created_at":              th.CreatedAt.UTC().Format(time.RFC3339Nano),
			"last_message_id":         th.LastMessageID,
			"last_message_author":     lastMsgAuthor,
			"last_message_kind":       lastMsgKind,
			"last_message_silent":     lastMessageSilent,
			"last_visible_message_id": lastVisibleID,
			"last_activity_at":        th.LastActivityAt.UTC().Format(time.RFC3339Nano),
			"participants_count":      len(partsJSON),
			"messages_count":          msgCounts[th.ID],
			"participants":            partsJSON,
			"participant":             callerParticipant,
			"mandate": map[string]any{
				"mode":   mandateMode,
				"holder": nil,
			},
			"open_requests":         openReqs[th.ID],
			"goal":                  nullableString(th.Goal),
			"goal_stale":            goalStale,
			"goal_date":             goalDate,
			"goal_reviewed_at":      nullableTime(reviewedAt),
			"goal_reviewed_by":      nullableString(th.GoalReviewedBy),
			"goal_messages_since":   goalMessagesSince,
			"next_wakeup":           nextWakeup,
			"mark":                  markObj,
			"pinned":                pinned,
			"last_departure":        nil,
			"has_working_agent":     workingMap[th.ID].HasWorkingAgent,
			"working_via":           nullableString(workingMap[th.ID].Via),
			"working_agents":        nonNilStrings(workingMap[th.ID].WorkingAgents),
			"has_background_job":    workingMap[th.ID].HasBackgroundJob,
			"background_job_agents": nonNilStrings(workingMap[th.ID].BackgroundJobAgents),
		})
	}
	timer.mark("per_thread_data")
	if contexts == nil {
		contexts = rt.loadThreadContexts(ctx, actor.UserID, threadIDs)
	}
	timer.mark("contexts")
	for i, th := range items {
		for k, v := range threadContextJSON(contexts[th.ID]) {
			out[i][k] = v
		}
	}
	return out
}
