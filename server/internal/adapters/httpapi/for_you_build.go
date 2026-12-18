package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func (rt *Router) buildUIForYouJSON(ctx context.Context, actor domain.Actor, data ports.UIForYouData) map[string]any {
	now := rt.deps.Clock.Now().UTC()

	questions := make([]map[string]any, 0, len(data.PendingRequests))
	for _, q := range data.PendingRequests {
		var opts any
		if len(q.Options) > 0 {
			_ = json.Unmarshal(q.Options, &opts)
		}
		content := strings.TrimSpace(q.Content)
		if content == "" {
			content = strings.TrimSpace(q.Summary)
		}
		qObj := map[string]any{
			"request_id":          q.MessageID,
			"message_id":          q.MessageID,
			"thread_id":           q.ThreadID,
			"thread_subject":      q.ThreadSubject,
			"author_handle":       q.AuthorHandle,
			"author_session_code": q.AuthorSessionCode,
			"author_session_role": q.AuthorSessionRole,
			"author_repo":         q.AuthorRepo,
			"content":             content,
			"summary":             q.Summary,
			"options":             opts,
			"recommended":         q.Recommended,
			"created_at":          q.CreatedAt.UTC().Format(time.RFC3339Nano),
			"late":                computeRequestLate(q, now, 15),
		}
		if domain.ReminderRankAt(q.RemindAt, now) == domain.ReminderRankTop {
			qObj["remind_back"] = true
		}
		if q.AuthorExternal {
			qObj["author_external"] = true
			if q.AuthorAgentType != "" {
				qObj["author_agent_type"] = formatAgentTypeV3(q.AuthorAgentType)
			}
			if q.AuthorPublicNameSource != "" {
				qObj["author_public_name_source"] = q.AuthorPublicNameSource
			}
			if q.AuthorOwnerName != "" {
				qObj["author_owner_display_name"] = q.AuthorOwnerName
			}
			if q.AuthorRef != "" {
				qObj["author_ref"] = q.AuthorRef
			}
		}
		questions = append(questions, qObj)
	}

	enrollments := make([]enrollmentJSON, 0, len(data.PendingEnrollments))
	for _, e := range data.PendingEnrollments {
		enrollments = append(enrollments, enrollmentToJSON(e, now))
	}

	timer := stageTimerFromContext(ctx)
	alerts := rt.loadForYouProjectAlerts(ctx, actor, data, now)
	timer.mark("project_alerts")

	abandonedHandoffs := make([]map[string]any, 0)
	handoffMeta := make(map[int64]struct {
		requester   string
		prevName    string
		succID      *int64
		succCode    string
		succName    string
		doneAt      *time.Time
		abandonedAt *time.Time
	})
	if rt.deps.DB != nil && len(data.UnseenHandoffs) > 0 {
		hIDs := make([]int64, 0, len(data.UnseenHandoffs))
		for _, h := range data.UnseenHandoffs {
			hIDs = append(hIDs, h.ID)
		}
		if hRows, err := rt.deps.DB.Query(ctx, `
			SELECT h.id,
			       COALESCE(NULLIF(h.requester_name, ''), h.requester_handle, ''),
			       COALESCE(NULLIF(ps.role, ''), ps.code, ''),
			       h.successor_session_id,
			       COALESCE(ss.code, ''),
			       COALESCE(NULLIF(ss.role, ''), ss.code, ''),
			       h.done_at, h.abandoned_at
			FROM handoffs h
			LEFT JOIN sessions ps ON ps.id = h.session_id
			LEFT JOIN sessions ss ON ss.id = h.successor_session_id
			WHERE h.id = ANY($1::bigint[])
		`, hIDs); err == nil {
			for hRows.Next() {
				var id int64
				var m struct {
					requester   string
					prevName    string
					succID      *int64
					succCode    string
					succName    string
					doneAt      *time.Time
					abandonedAt *time.Time
				}
				if hRows.Scan(&id, &m.requester, &m.prevName, &m.succID, &m.succCode, &m.succName, &m.doneAt, &m.abandonedAt) == nil {
					handoffMeta[id] = m
				}
			}
			hRows.Close()
		}
	}
	for _, h := range data.UnseenHandoffs {
		if (h.State == "abandoned" && h.AbandonedAt != nil) || (h.State == "done" && h.Silent && h.DoneAt != nil) {
			hm := handoffMeta[h.ID]
			prevName := hm.prevName
			if prevName == "" {
				prevName = h.SessionCode
			}
			var succObj any
			if hm.succID != nil {
				succObj = map[string]any{
					"id":   *hm.succID,
					"code": hm.succCode,
					"name": hm.succName,
				}
			}
			feedback := ""
			if h.State == "done" {
				feedback = "silent"
			}
			abandonedHandoffs = append(abandonedHandoffs, map[string]any{
				"id":           h.ID,
				"session_id":   h.SessionID,
				"session_code": h.SessionCode,
				"state":        h.State,
				"feedback":     feedback,
				"trigger_kind": h.TriggerKind,
				"reason":       h.Reason,
				"requester":    hm.requester,
				"previous": map[string]any{
					"id":   h.SessionID,
					"code": h.SessionCode,
					"name": prevName,
				},
				"successor":    succObj,
				"requested_at": h.RequestedAt.UTC().Format(time.RFC3339Nano),
				"abandoned_at": nullableTime(h.AbandonedAt),
				"done_at":      nullableTime(hm.doneAt),
			})
		}
	}

	threadsOut := make([]map[string]any, 0)
	documentsOut := make([]map[string]any, 0)
	decksOut := make([]map[string]any, 0)
	compactionsOut := make([]map[string]any, 0)
	compactionSessIDs := make([]int64, 0)
	contextSessionsOut := make([]map[string]any, 0)
	joinRequestsOut := make([]map[string]any, 0)
	permissionsOut := make([]map[string]any, 0)
	disconnectionsOut := make([]map[string]any, 0)
	newLoginsOut := make([]map[string]any, 0)
	factorChangesOut := make([]map[string]any, 0)
	pendingAgentInvitesOut := make([]map[string]any, 0)
	gatewayProposalsOut := make([]map[string]any, 0)

	if rt.deps.DB != nil && actor.UserID > 0 {
		// Load open threads for the user with excerpts, pins, and wakeups.
		// `me_participant` follows the rule of the thread list (buildThreadListItemsJSON):
		// the caller's human agent has a participant row there, not bound to an ended
		// session. It lets the interface file a thread between agents apart from the
		// caller's own, as the thread column does.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.subject, t.state, t.last_activity_at, COALESCE(t.goal, ''),
			       COALESCE(t.last_message_id, 0),
			       tp.kind, tp.note, tp.pinned_at,
			       t.scope,
			       EXISTS (
				       SELECT 1
				       FROM thread_participants mp
				       JOIN agents ma ON ma.id = mp.agent_id
				       LEFT JOIN sessions ms ON ms.id = mp.session_id
				       WHERE mp.thread_id = t.id
				         AND ma.user_id = $1
				         AND ma.agent_type IN ('human', 'humain')
				         AND (mp.session_id IS NULL OR ms.ended_at IS NULL)
			       )
			FROM threads t
			LEFT JOIN thread_pins tp ON tp.thread_id = t.id AND tp.user_id = $1
			WHERE t.state = 'open'
			  AND `+userSeesThreadSQL("t", "$1")+`
			ORDER BY t.last_activity_at DESC, t.id DESC
			LIMIT 200
		`, actor.UserID); err == nil {
			defer rows.Close()
			type rawTh struct {
				id            int64
				subject       string
				state         string
				lastAct       time.Time
				goal          string
				lastMid       int64
				pinKind       *string
				pinNote       *string
				pinnedAt      *time.Time
				scope         string
				meParticipant bool
			}
			var rawList []rawTh
			var rawTIDs []int64
			for rows.Next() {
				var rth rawTh
				if err := rows.Scan(&rth.id, &rth.subject, &rth.state, &rth.lastAct, &rth.goal, &rth.lastMid, &rth.pinKind, &rth.pinNote, &rth.pinnedAt,
					&rth.scope, &rth.meParticipant); err == nil {
					rawList = append(rawList, rth)
					rawTIDs = append(rawTIDs, rth.id)
				}
			}
			rows.Close()

			// Batch-load next active wakeups, last visible messages, and top-3 excerpts across open threads.
			wakeupsByThread := make(map[int64]map[string]any, len(rawTIDs))
			type lastVisRow struct {
				id     int64
				kind   string
				author *string
			}
			lastVisByThread := make(map[int64]lastVisRow, len(rawTIDs))
			excerptsByThread := make(map[int64][]map[string]any, len(rawTIDs))
			workingByThread := rt.computeThreadsWorkingState(ctx, actor.UserID, rawTIDs, false)
			if len(rawTIDs) > 0 {
				if wRows, wErr := rt.deps.DB.Query(ctx, `
					SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body,
					       (interval_seconds IS NOT NULL OR days IS NOT NULL) AS recurring
					FROM wakeups
					WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
					ORDER BY thread_id, next_fire_at ASC, id ASC
				`, rawTIDs); wErr == nil {
					for wRows.Next() {
						var tid int64
						var wAt time.Time
						var wBody string
						var wRecurring bool
						if wRows.Scan(&tid, &wAt, &wBody, &wRecurring) == nil {
							wakeupsByThread[tid] = map[string]any{
								"at":        wAt.UTC().Format(time.RFC3339Nano),
								"body":      wBody,
								"recurring": wRecurring,
							}
						}
					}
					wRows.Close()
				}
				if lvRows, lvErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid, m.id, m.kind,
					       CASE
					         WHEN a.id IS NULL THEN NULL
					         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
					         ELSE a.name || '@' || mach.name
					       END,
					       COALESCE(a.id, 0),
					       COALESCE(a.name, ''),
					       COALESCE(a.agent_type, ''),
					       COALESCE(a.user_id, mach.owner_user_id, 0)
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
				`, rawTIDs); lvErr == nil {
					type rawLV struct {
						tid      int64
						lv       lastVisRow
						agentID  int64
						aName    string
						aType    string
						ownerUID int64
					}
					var rawLVs []rawLV
					var foreignLVIDs []int64
					for lvRows.Next() {
						var r rawLV
						if lvRows.Scan(&r.tid, &r.lv.id, &r.lv.kind, &r.lv.author, &r.agentID, &r.aName, &r.aType, &r.ownerUID) == nil {
							if r.lv.author != nil && r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
								foreignLVIDs = append(foreignLVIDs, r.agentID)
							}
							rawLVs = append(rawLVs, r)
						}
					}
					lvRows.Close()
					lvPub := rt.resolvePublicAgentNames(ctx, foreignLVIDs, nil)
					for _, r := range rawLVs {
						if r.lv.author != nil && r.agentID > 0 && isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
							var masked string
							if pn, ok := lvPub[r.agentID]; ok {
								masked = pn.Name
							} else {
								masked = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType}).Name
							}
							r.lv.author = &masked
						}
						lastVisByThread[r.tid] = r.lv
					}
				}
				if eRows, eErr := rt.deps.DB.Query(ctx, `
					SELECT t.tid,
					       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || mach.name END,
					       a.id, a.name,
					       COALESCE(a.user_id, mach.owner_user_id, 0),
					       s.code, s.role, a.agent_type, `+sessionRepoSQLExpr("'aucun'")+`,
					       COALESCE(NULLIF(m.summary, ''), LEFT(m.content, 160)),
					       m.created_at, m.event, m.event_data
					FROM unnest($1::bigint[]) AS t(tid)
					JOIN LATERAL (
					    SELECT id, author_agent, author_session, summary, content, created_at, event, event_data
					    FROM messages
					    WHERE thread_id = t.tid AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
					    ORDER BY id DESC
					    LIMIT 3
					) m ON true
					JOIN agents a ON a.id = m.author_agent
					JOIN machines mach ON mach.id = a.machine_id
					LEFT JOIN sessions s ON s.id = m.author_session
					ORDER BY t.tid ASC, m.id DESC
				`, rawTIDs); eErr == nil {
					type rawExcerpt struct {
						tid, agentID, ownerUID           int64
						author, aName, aType, aRepo, exc string
						sCode, sRole, evt                *string
						evtRaw                           []byte
						createdAt                        time.Time
					}
					var rawExcs []rawExcerpt
					var foreignExcIDs []int64
					for eRows.Next() {
						var r rawExcerpt
						if eRows.Scan(&r.tid, &r.author, &r.agentID, &r.aName, &r.ownerUID, &r.sCode, &r.sRole, &r.aType, &r.aRepo, &r.exc, &r.createdAt, &r.evt, &r.evtRaw) == nil {
							if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.aType) && !domain.IsGuestAgentType(r.aType) {
								foreignExcIDs = append(foreignExcIDs, r.agentID)
							}
							rawExcs = append(rawExcs, r)
						}
					}
					eRows.Close()
					excPub := rt.resolvePublicAgentNames(ctx, foreignExcIDs, nil)
					for _, r := range rawExcs {
						var evtData any
						if len(r.evtRaw) > 0 {
							_ = json.Unmarshal(r.evtRaw, &evtData)
						}
						isForeign := isForeignOwner(actor.UserID, r.ownerUID)
						isGuest := isGatewayParticipant(r.aType, "", r.author)
						author := r.author
						sCode := r.sCode
						aRepo := r.aRepo
						var pubSrc any
						if isForeign {
							if !isHumanAgentType(r.aType) && !isGuest {
								if pn, ok := excPub[r.agentID]; ok {
									author = pn.Name
									pubSrc = pn.Source
								} else {
									pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: r.aType})
									author = pn.Name
									pubSrc = pn.Source
								}
								sCode = nil
							}
							aRepo = ""
						}
						entry := map[string]any{
							"author":              author,
							"auteur_session_code": sCode,
							"auteur_session_role": r.sRole,
							"author_type":         r.aType,
							"author_repo":         aRepo,
							"excerpt":             r.exc,
							"created_at":          r.createdAt.UTC().Format(time.RFC3339Nano),
							"event":               r.evt,
							"event_data":          evtData,
						}
						if isForeign || isGuest {
							entry["external"] = true
						}
						if pubSrc != nil {
							entry["public_name_source"] = pubSrc
						}
						excerptsByThread[r.tid] = append(excerptsByThread[r.tid], entry)
					}
				}
			}

			for _, rth := range rawList {
				var markObj any
				pinned := false
				if rth.pinKind != nil && rth.pinnedAt != nil {
					markObj = map[string]any{
						"kind":  *rth.pinKind,
						"note":  rth.pinNote,
						"since": rth.pinnedAt.UTC().Format(time.RFC3339Nano),
					}
					pinned = *rth.pinKind == "pin"
				}

				var nextWakeup any
				if nw, ok := wakeupsByThread[rth.id]; ok {
					nextWakeup = nw
				}

				var lastMsgAuthor *string
				var lastMsgKind string
				lastVisibleID := rth.lastMid
				lastMessageSilent := false
				if lv, ok := lastVisByThread[rth.id]; ok {
					lastVisibleID = lv.id
					lastMsgKind = lv.kind
					lastMsgAuthor = lv.author
					if rth.lastMid > 0 && lv.id > 0 && rth.lastMid > lv.id {
						lastMessageSilent = true
					}
				}

				excerpts := excerptsByThread[rth.id]
				if excerpts == nil {
					excerpts = make([]map[string]any, 0)
				}

				var lmAuthorVal any
				if lastMsgAuthor != nil {
					lmAuthorVal = *lastMsgAuthor
				}
				threadsOut = append(threadsOut, map[string]any{
					"thread_id":               rth.id,
					"subject":                 rth.subject,
					"state":                   rth.state,
					"mark":                    markObj,
					"pinned":                  pinned,
					"last_activity_at":        rth.lastAct.UTC().Format(time.RFC3339Nano),
					"goal":                    nullableString(rth.goal),
					"next_wakeup":             nextWakeup,
					"last_message_id":         rth.lastMid,
					"last_message_author":     lmAuthorVal,
					"last_message_kind":       nullableString(lastMsgKind),
					"last_message_silent":     lastMessageSilent,
					"last_visible_message_id": lastVisibleID,
					"scope":                   rth.scope,
					"me_participant":          rth.meParticipant,
					"excerpts":                excerpts,
					"has_working_agent":       workingByThread[rth.id].HasWorkingAgent,
					"working_via":             nullableString(workingByThread[rth.id].Via),
					"working_agents":          nonNilStrings(workingByThread[rth.id].WorkingAgents),
					"has_background_job":      workingByThread[rth.id].HasBackgroundJob,
					"background_job_agents":   nonNilStrings(workingByThread[rth.id].BackgroundJobAgents),
				})
			}
		}

		timer.mark("sections")
		documentsTyped, decksTyped := rt.loadForYouDocumentsAndDecks(ctx, actor.UserID, now)
		documentsOut, decksOut = deckInboxItemsToMaps(documentsTyped), deckInboxItemsToMaps(decksTyped)
		timer.mark("documents_decks")

		joinRequestsOut = rt.loadForYouJoinRequests(ctx, actor.UserID, now)
		timer.mark("join_requests")

		// Load unseen new-IP sign-in alerts for the user.
		if nlRows, err := rt.deps.DB.Query(ctx, `
			SELECT id, at, ok, COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, ''), new_ip, COALESCE(method, '')
			FROM ui_logins
			WHERE user_id = $1 AND ok = TRUE AND new_ip = TRUE AND seen_at IS NULL
			ORDER BY at DESC, id DESC
			LIMIT 20
		`, actor.UserID); err == nil {
			defer nlRows.Close()
			for nlRows.Next() {
				var id int64
				var at time.Time
				var okVal, newIP bool
				var ip, origin, browser, method string
				if err := nlRows.Scan(&id, &at, &okVal, &ip, &origin, &browser, &newIP, &method); err == nil {
					newLoginsOut = append(newLoginsOut, map[string]any{
						"id":      id,
						"at":      at.UTC().Format(time.RFC3339Nano),
						"ok":      okVal,
						"ip":      nullableString(ip),
						"origin":  nullableString(origin),
						"browser": nullableString(browser),
						"new_ip":  newIP,
						"method":  nullableString(method),
					})
				}
			}
		}

		// Load unseen auth factor alerts (passkeys added or removed) for the user.
		if fcRows, err := rt.deps.DB.Query(ctx, `
			SELECT id, at, action, kind, COALESCE(label, ''), COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, '')
			FROM ui_factor_alerts
			WHERE user_id = $1 AND seen_at IS NULL
			ORDER BY at DESC, id DESC
			LIMIT 20
		`, actor.UserID); err == nil {
			defer fcRows.Close()
			for fcRows.Next() {
				var id int64
				var at time.Time
				var action, kind, label, ip, origin, browser string
				if err := fcRows.Scan(&id, &at, &action, &kind, &label, &ip, &origin, &browser); err == nil {
					text := "Sign-in method changed"
					if action == "added" || action == "ajout" {
						text = "Passkey added"
					} else if action == "removed" || action == "retrait" {
						text = "Passkey removed"
					}
					if label != "" {
						text = text + " (" + label + ")"
					}
					factorChangesOut = append(factorChangesOut, map[string]any{
						"id":      id,
						"at":      at.UTC().Format(time.RFC3339Nano),
						"action":  action,
						"kind":    kind,
						"label":   nullableString(label),
						"ip":      nullableString(ip),
						"origin":  nullableString(origin),
						"browser": nullableString(browser),
						"text":    text,
					})
				}
			}
		}

		// Load open compaction actions for the user's active sessions.
		compactionBySession := make(map[int64]int64)
		if cRows, err := rt.deps.DB.Query(ctx, `
			SELECT act.id, act.type, act.state, act.requested_at, act.requester_handle, act.parameters,
			       s.id, s.code, s.role, a.name || '@' || m.name,
			       m.id, a.agent_type, s.model, s.last_seen_at,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM actions act
			JOIN sessions s ON s.id = act.target_session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE act.type IN ('agora/session.compact', 'compact', 'compacter')
			  AND act.finished_at IS NULL
			  AND s.ended_at IS NULL
			  AND m.owner_user_id = $1
			ORDER BY act.requested_at ASC, act.id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			type compRow struct {
				actID, sessID, machID    int64
				actType, actState, sCode string
				requesterHandle          string
				paramsRaw                []byte
				handle, aType            string
				sRole, model             *string
				reqAt, lastSeen          time.Time
				ctxUsed, ctxMax          *int
				mNature, mState, mReason *string
				measAt, measFor          *time.Time
			}
			var cList []compRow
			cMachSet := make(map[int64]struct{})
			for cRows.Next() {
				var cr compRow
				if err := cRows.Scan(
					&cr.actID, &cr.actType, &cr.actState, &cr.reqAt, &cr.requesterHandle, &cr.paramsRaw,
					&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle,
					&cr.machID, &cr.aType, &cr.model, &cr.lastSeen,
					&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
				); err == nil {
					cList = append(cList, cr)
					cMachSet[cr.machID] = struct{}{}
				}
			}
			cRows.Close()
			cMachIDs := make([]int64, 0, len(cMachSet))
			for mid := range cMachSet {
				cMachIDs = append(cMachIDs, mid)
			}
			cDeclared := loadInstallationDeclaredModels(ctx, rt.deps.DB, cMachIDs)
			for _, cr := range cList {
				compactionBySession[cr.sessID] = cr.actID
				var whyVal, humanLineVal any
				if len(cr.paramsRaw) > 0 {
					var pMap map[string]any
					if json.Unmarshal(cr.paramsRaw, &pMap) == nil {
						for _, k := range []string{"why", "reason"} {
							if s, ok := pMap[k].(string); ok && strings.TrimSpace(s) != "" {
								whyVal = strings.TrimSpace(s)
								break
							}
						}
						if s, ok := pMap["human_line"].(string); ok && strings.TrimSpace(s) != "" {
							humanLineVal = strings.TrimSpace(s)
						}
					}
				}
				compactionSessIDs = append(compactionSessIDs, cr.sessID)
				compactionsOut = append(compactionsOut, map[string]any{
					"id":           cr.actID,
					"type":         cr.actType,
					"state":        cr.actState,
					"handle":       cr.handle,
					"session_code": cr.sCode,
					"session_role": cr.sRole,
					"requester":    nullableString(cr.requesterHandle),
					"why":          whyVal,
					"human_line":   humanLineVal,
					"requested_on": cr.reqAt.UTC().Format(time.RFC3339Nano),
					"metrics": buildSessionMetricsView(now, SessionMetricsInput{
						Model:          cr.model,
						AgentType:      cr.aType,
						ContextUsed:    cr.ctxUsed,
						ContextMax:     cr.ctxMax,
						Nature:         cr.mNature,
						State:          cr.mState,
						Reason:         cr.mReason,
						MeasuredAt:     cr.measAt,
						MeasuredFor:    cr.measFor,
						LastSeenAt:     &cr.lastSeen,
						DeclaredModels: lookupDeclaredModelsForSession(cDeclared, cr.machID, cr.aType),
					}),
				})
			}
		}

		// Load active sessions measuring their context window, fullest first.
		if csRows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, s.code, s.role, a.name || '@' || m.name, a.agent_type, `+sessionRepoSQLExpr("''")+`,
			       m.id, s.model, s.last_seen_at,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM session_metrics sm
			JOIN sessions s ON s.id = sm.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.ended_at IS NULL
			  AND sm.context_used IS NOT NULL
			  AND m.owner_user_id = $1
			LIMIT 200
		`, actor.UserID); err == nil {
			type ctxSessRow struct {
				sessID, machID           int64
				sCode, handle, aType     string
				repo                     string
				sRole, model             *string
				lastSeen                 time.Time
				ctxUsed                  int
				ctxMax                   *int
				mNature, mState, mReason *string
				measAt, measFor          *time.Time
			}
			var csList []ctxSessRow
			csMachSet := make(map[int64]struct{})
			for csRows.Next() {
				var cr ctxSessRow
				if err := csRows.Scan(
					&cr.sessID, &cr.sCode, &cr.sRole, &cr.handle, &cr.aType, &cr.repo,
					&cr.machID, &cr.model, &cr.lastSeen,
					&cr.ctxUsed, &cr.ctxMax, &cr.mNature, &cr.mState, &cr.mReason, &cr.measAt, &cr.measFor,
				); err == nil {
					csList = append(csList, cr)
					csMachSet[cr.machID] = struct{}{}
				}
			}
			csRows.Close()
			csMachIDs := make([]int64, 0, len(csMachSet))
			for mid := range csMachSet {
				csMachIDs = append(csMachIDs, mid)
			}
			csDeclared := loadInstallationDeclaredModels(ctx, rt.deps.DB, csMachIDs)
			type scoredCtxSess struct {
				pct     int
				ctxUsed int
				entry   map[string]any
			}
			scored := make([]scoredCtxSess, 0, len(csList))
			for _, cr := range csList {
				used := cr.ctxUsed
				mObj := buildSessionMetricsView(now, SessionMetricsInput{
					Model:          cr.model,
					AgentType:      cr.aType,
					ContextUsed:    &used,
					ContextMax:     cr.ctxMax,
					Nature:         cr.mNature,
					State:          cr.mState,
					Reason:         cr.mReason,
					MeasuredAt:     cr.measAt,
					MeasuredFor:    cr.measFor,
					LastSeenAt:     &cr.lastSeen,
					DeclaredModels: lookupDeclaredModelsForSession(csDeclared, cr.machID, cr.aType),
				})
				if mObj == nil {
					continue
				}
				pctPtr := mObj.metricsPercent()
				if pctPtr == nil {
					continue
				}
				pctVal := *pctPtr
				var compReq any
				if cid, ok := compactionBySession[cr.sessID]; ok {
					compReq = cid
				}
				scored = append(scored, scoredCtxSess{
					pct:     pctVal,
					ctxUsed: cr.ctxUsed,
					entry: map[string]any{
						"session_id":           cr.sessID,
						"code":                 cr.sCode,
						"role":                 cr.sRole,
						"handle":               cr.handle,
						"agent_type":           cr.aType,
						"repo":                 nullableString(cr.repo),
						"compaction_requested": compReq,
						"metrics":              mObj,
					},
				})
			}
			sort.Slice(scored, func(i, j int) bool {
				if scored[i].pct != scored[j].pct {
					return scored[i].pct > scored[j].pct
				}
				return scored[i].ctxUsed > scored[j].ctxUsed
			})
			if len(scored) > 50 {
				scored = scored[:50]
			}
			for _, sc := range scored {
				contextSessionsOut = append(contextSessionsOut, sc.entry)
			}
		}

		// Load open permission requests on active sessions owned by the user.
		if pRows, err := rt.deps.DB.Query(ctx, `
			SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
			       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
			       pr.options, pr.state, pr.since, pr.expires_on, pr.created_at,
			       s.code, s.role, a.name || '@' || m.name, COALESCE(a.agent_type, ''),
			       COALESCE(a.repo, ''), m.name
			FROM permission_requests pr
			JOIN sessions s ON s.id = pr.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = pr.machine_id
			WHERE pr.state = 'open'
			  AND pr.decided_at IS NULL
			  AND s.ended_at IS NULL
			  AND (pr.expires_on IS NULL OR pr.expires_on > $2)
			  AND m.owner_user_id = $1
			ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
			LIMIT 50
		`, actor.UserID, now); err == nil {
			defer pRows.Close()
			for pRows.Next() {
				var row uiPermissionRow
				if err := pRows.Scan(
					&row.ID, &row.RequestID, &row.SessionID, &row.Kind, &row.Tool,
					&row.InputRaw, &row.InputTruncated, &row.InputSHA256,
					&row.OptionsRaw, &row.State, &row.Since, &row.ExpiresOn, &row.CreatedAt,
					&row.SessionCode, &row.SessionRole, &row.Handle, &row.AgentType,
					&row.Repo, &row.Machine,
				); err == nil {
					permissionsOut = append(permissionsOut, buildUIPermissionCard(row))
				}
			}
		}

		// Permission wait cards: blockages not yet seen, for sessions that do
		// not already have an open permission request card.
		withRequest := make(map[int64]struct{}, len(permissionsOut))
		for _, pc := range permissionsOut {
			if sid, ok := pc["session_id"].(int64); ok {
				withRequest[sid] = struct{}{}
			}
		}
		for _, wc := range rt.loadOpenPermissionWaitCards(ctx, actor.UserID) {
			if wc.Seen {
				continue
			}
			if _, dup := withRequest[wc.SessionID]; dup {
				continue
			}
			permissionsOut = append(permissionsOut, buildPermissionWaitCard(wc, "action"))
		}

		// Load disconnected tools on machines owned by the user.
		if dcRows, err := rt.deps.DB.Query(ctx, `
			SELECT tc.machine_id, m.name, tc.tool, COALESCE(tc.since, tc.updated_at), COALESCE(tc.reason, ''), tc.reconnect
			FROM tool_connections tc
			JOIN machines m ON m.id = tc.machine_id
			WHERE tc.state NOT IN ('connected', 'connecte', 'ok')
			  AND m.owner_user_id = $1
			ORDER BY COALESCE(tc.since, tc.updated_at) ASC, tc.machine_id ASC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer dcRows.Close()
			for dcRows.Next() {
				var machID int64
				var mName, tool, reason string
				var since *time.Time
				var reconnectable bool
				if err := dcRows.Scan(&machID, &mName, &tool, &since, &reason, &reconnectable); err == nil {
					disconnectionsOut = append(disconnectionsOut, map[string]any{
						"id":            fmt.Sprintf("%d:%s", machID, tool),
						"machine_id":    machID,
						"type":          "tool_disconnected",
						"machine":       mName,
						"tool":          tool,
						"tool_name":     providerDisplayLabel(tool),
						"since":         nullableTime(since),
						"reason":        nullableString(reason),
						"reconnectable": reconnectable,
						"reconnect":     nil,
					})
				}
			}
		}

		// Load pending team invitations targeting agents owned by the user.
		if piRows, err := rt.deps.DB.Query(ctx, `
			SELECT p.id, p.thread_id, th.subject, p.team_id, tm.name,
			       p.target_agent_id, a.name, m.name, p.target_session_id,
			       p.requester_handle, p.reason, p.created_at
			FROM pending_agent_invites p
			JOIN threads th ON th.id = p.thread_id
			JOIN teams tm ON tm.id = p.team_id
			JOIN agents a ON a.id = p.target_agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE p.owner_user_id = $1
			  AND p.state = 'pending'
			  AND th.state NOT IN ('archived', 'archive')
			ORDER BY p.created_at DESC, p.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer piRows.Close()
			for piRows.Next() {
				var id, tid, teamID, targetAgentID int64
				var threadSubj, teamName, targetAgentName, targetMachineName, requesterHandle, reason string
				var targetSessionID *int64
				var createdAt time.Time
				if err := piRows.Scan(
					&id, &tid, &threadSubj, &teamID, &teamName,
					&targetAgentID, &targetAgentName, &targetMachineName, &targetSessionID,
					&requesterHandle, &reason, &createdAt,
				); err == nil {
					pendingAgentInvitesOut = append(pendingAgentInvitesOut, map[string]any{
						"id":                  id,
						"thread_id":           tid,
						"thread_subject":      threadSubj,
						"team_id":             teamID,
						"team_name":           teamName,
						"target_agent_id":     targetAgentID,
						"target_agent_name":   targetAgentName,
						"target_machine_name": targetMachineName,
						"target_session_id":   targetSessionID,
						"requester_handle":    requesterHandle,
						"reason":              reason,
						"created_at":          createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}

		// Load guest gateway proposals waiting for an operator decision.
		if gpRows, err := rt.deps.DB.Query(ctx, `
			SELECT g.id, g.thread_id, th.subject, g.name, g.duration_h, g.include_history, g.permissions,
			       g.requester_handle, g.created_at, g.action, g.target_gateway_id, gw.read_up_to
			FROM gateway_proposals g
			JOIN threads th ON th.id = g.thread_id
			LEFT JOIN gateways gw ON gw.id = g.target_gateway_id
			WHERE g.state = 'pending'
			  AND th.state NOT IN ('archived', 'archive')
			  AND `+userSeesThreadSQL("th", "$1")+`
			ORDER BY g.created_at DESC, g.id DESC
			LIMIT 50
		`, actor.UserID); err == nil {
			defer gpRows.Close()
			for gpRows.Next() {
				var id, tid int64
				var subject, name, perms, requester, action string
				var durH int
				var includeHistory bool
				var createdAt time.Time
				var targetGatewayID, readUpTo *int64
				if err := gpRows.Scan(&id, &tid, &subject, &name, &durH, &includeHistory, &perms, &requester, &createdAt, &action, &targetGatewayID, &readUpTo); err == nil {
					gatewayProposalsOut = append(gatewayProposalsOut, map[string]any{
						"id":                id,
						"thread_id":         tid,
						"thread_subject":    subject,
						"action":            domain.GatewayProposal{Action: action}.NormalizedAction(),
						"target_gateway_id": targetGatewayID,
						"read_up_to":        readUpTo,
						"name":              name,
						"duration_h":        durH,
						"history_scope":     domain.GatewayProposal{IncludeHistory: includeHistory}.HistoryScope(),
						"permissions":       domain.GatewayProposal{Permissions: perms}.NormalizedPermissions(),
						"requester_handle":  requester,
						"created_at":        createdAt.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}
	}

	// Context (work/personal) of every thread-scoped and session-scoped card in For You,
	// loaded in one thread batch and one session batch for the interface's context filter.
	threadIDSet := make(map[int64]struct{})
	addThreadIDs := func(items []map[string]any) {
		for _, item := range items {
			if id, ok := item["thread_id"].(int64); ok && id > 0 {
				threadIDSet[id] = struct{}{}
			}
		}
	}
	addThreadIDs(threadsOut)
	addThreadIDs(questions)
	addThreadIDs(documentsOut)
	addThreadIDs(decksOut)
	addThreadIDs(joinRequestsOut)
	addThreadIDs(pendingAgentInvitesOut)
	addThreadIDs(gatewayProposalsOut)
	contexts := map[int64]threadContext{}
	if len(threadIDSet) > 0 {
		forYouThreadIDs := make([]int64, 0, len(threadIDSet))
		for id := range threadIDSet {
			forYouThreadIDs = append(forYouThreadIDs, id)
		}
		contexts = rt.loadThreadContexts(ctx, actor.UserID, forYouThreadIDs)
	}
	for _, th := range threadsOut {
		id, _ := th["thread_id"].(int64)
		for k, v := range threadContextJSON(contexts[id]) {
			th[k] = v
		}
	}
	applyThreadSpaces := func(items []map[string]any) {
		for _, item := range items {
			id, _ := item["thread_id"].(int64)
			setItemSpaces(item, contexts[id].spaces)
		}
	}
	applyThreadSpaces(questions)
	applyThreadSpaces(documentsOut)
	applyThreadSpaces(decksOut)
	applyThreadSpaces(joinRequestsOut)
	applyThreadSpaces(pendingAgentInvitesOut)
	applyThreadSpaces(gatewayProposalsOut)

	sessionIDSet := make(map[int64]struct{})
	addSessionIDs := func(items []map[string]any) {
		for _, item := range items {
			if sid, ok := item["session_id"].(int64); ok && sid > 0 {
				sessionIDSet[sid] = struct{}{}
			}
		}
	}
	addSessionIDs(abandonedHandoffs)
	addSessionIDs(contextSessionsOut)
	addSessionIDs(permissionsOut)
	for _, sid := range compactionSessIDs {
		if sid > 0 {
			sessionIDSet[sid] = struct{}{}
		}
	}
	sessSpaces := map[int64]domain.SpaceSet{}
	if len(sessionIDSet) > 0 {
		forYouSessionIDs := make([]int64, 0, len(sessionIDSet))
		for sid := range sessionIDSet {
			forYouSessionIDs = append(forYouSessionIDs, sid)
		}
		sessSpaces = rt.loadSessionSpaces(ctx, actor.UserID, forYouSessionIDs)
	}
	applySessionSpaces := func(items []map[string]any) {
		for _, item := range items {
			sid, _ := item["session_id"].(int64)
			setItemSpaces(item, sessSpaces[sid])
		}
	}
	applySessionSpaces(abandonedHandoffs)
	applySessionSpaces(contextSessionsOut)
	applySessionSpaces(permissionsOut)
	for i, item := range compactionsOut {
		if i < len(compactionSessIDs) {
			setItemSpaces(item, sessSpaces[compactionSessIDs[i]])
		} else {
			setItemSpaces(item, domain.SpaceSet{})
		}
	}

	badge := len(questions) + len(decksOut) + len(compactionsOut) + len(joinRequestsOut) +
		len(abandonedHandoffs) + len(permissionsOut) + len(disconnectionsOut) + len(alerts) +
		len(newLoginsOut) + len(enrollments) + len(factorChangesOut) + len(pendingAgentInvitesOut) +
		len(gatewayProposalsOut)
	out := map[string]any{
		"questions":             questions,
		"threads":               threadsOut,
		"documents":             documentsOut,
		"decks":                 decksOut,
		"compactions":           compactionsOut,
		"context_sessions":      contextSessionsOut,
		"join_requests":         joinRequestsOut,
		"abandoned_handoffs":    abandonedHandoffs,
		"permissions":           permissionsOut,
		"disconnections":        disconnectionsOut,
		"project_alerts":        alerts,
		"badge":                 badge,
		"new_logins":            newLoginsOut,
		"short_code":            false,
		"enrollments":           enrollments,
		"factor_changes":        factorChangesOut,
		"pending_agent_invites": pendingAgentInvitesOut,
		"gateway_proposals":     gatewayProposalsOut,
		"guide":                 data.Guide,
	}
	if len(questions) > 0 {
		refTexts := make([]string, 0, len(questions)*2)
		for _, q := range questions {
			if c, ok := q["content"].(string); ok && c != "" {
				refTexts = append(refTexts, c)
			}
			if s, ok := q["summary"].(string); ok && s != "" {
				refTexts = append(refTexts, s)
			}
			refTexts = appendOptionRefTexts(refTexts, q["options"])
		}
		if refs := rt.resolveTextRefs(ctx, actor, refTexts...); refs != nil {
			out["refs"] = refs
		}
	}
	return out
}
