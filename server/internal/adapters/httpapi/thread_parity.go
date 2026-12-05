package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func normalizeAccessV3(access string) string {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "", "libre", "free", "open":
		return "free"
	default:
		return access
	}
}

func computeThreadTier(lastActivity time.Time, now time.Time) string {
	age := now.Sub(lastActivity)
	if age <= 10*time.Minute {
		return "fresh"
	}
	if age <= 60*time.Minute {
		return "warm"
	}
	return "cold"
}

type agentIdentityRow struct {
	Handle      string
	Name        string
	DisplayName string
	Machine     string
	AgentType   string
	Repo        string
	OwnerUserID int64
	SessionID   *int64
	SessionCode *string
	SessionRole *string
}

func (a agentIdentityRow) toJSON() map[string]any {
	out := map[string]any{
		"handle":       a.Handle,
		"name":         a.Name,
		"machine":      a.Machine,
		"agent_type":   a.AgentType,
		"repo":         a.Repo,
		"session_id":   a.SessionID,
		"session_code": a.SessionCode,
		"session_role": a.SessionRole,
	}
	if a.DisplayName != "" {
		out["display_name"] = a.DisplayName
	}
	return out
}

func isHumanAgentType(t string) bool {
	return t == "human" || t == "humain"
}

func formatAgentTypeV3(t string) string {
	if t == "human" {
		return "humain"
	}
	return t
}

type sessionRuntimeRow struct {
	code           string
	role           string
	machineID      int64
	agentType      string
	endedAt        *time.Time
	lastSeenAt     time.Time
	model          *string
	reasoning      *string
	pushPausedAt   *time.Time
	deliverer      *string
	delivererAt    *time.Time
	heartbeatAt    *time.Time
	caps           []byte
	ctxUsed        *int
	ctxMax         *int
	mNature        *string
	mState         *string
	mReason        *string
	mMeasuredAt    *time.Time
	mMeasuredFor   *time.Time
	declaredModels []DeclaredModelWindow
	presence       *ports.SessionPresence
}

func (rt *Router) lookupAgentIdentities(ctx context.Context, agentIDs []int64, sessionIDs []int64) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	agents := make(map[int64]agentIdentityRow)
	sessInfo := make(map[int64]sessionRuntimeRow)
	if rt.deps.DB == nil {
		return agents, sessInfo
	}
	if len(agentIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.id,
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name) ELSE a.name END,
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name) ELSE '' END,
			       m.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       COALESCE(a.user_id, m.owner_user_id, 0)
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users u ON u.id = a.user_id
			WHERE a.id = ANY($1::bigint[])
		`, agentIDs)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var row agentIdentityRow
				if err := rows.Scan(&id, &row.Name, &row.DisplayName, &row.Machine, &row.AgentType, &row.Repo, &row.Handle, &row.OwnerUserID); err == nil {
					row.AgentType = formatAgentTypeV3(row.AgentType)
					agents[id] = row
				}
			}
		}
	}
	if len(sessionIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, COALESCE(s.code, ''), COALESCE(s.role, ''),
			       a.machine_id, a.agent_type,
			       s.ended_at, s.last_seen_at, s.model, s.reasoning, s.push_paused_at,
			       COALESCE(sd.deliverer, s.deliverer), s.deliverer_at, COALESCE(sd.heartbeat_at, s.deliverer_at),
			       s.capabilities,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE s.id = ANY($1::bigint[])
		`, sessionIDs)
		machSet := make(map[int64]struct{})
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var sr sessionRuntimeRow
				if err := rows.Scan(
					&id, &sr.code, &sr.role,
					&sr.machineID, &sr.agentType,
					&sr.endedAt, &sr.lastSeenAt, &sr.model, &sr.reasoning, &sr.pushPausedAt,
					&sr.deliverer, &sr.delivererAt, &sr.heartbeatAt,
					&sr.caps,
					&sr.ctxUsed, &sr.ctxMax, &sr.mNature, &sr.mState, &sr.mReason, &sr.mMeasuredAt, &sr.mMeasuredFor,
				); err == nil {
					sessInfo[id] = sr
					machSet[sr.machineID] = struct{}{}
				}
			}
		}
		if len(machSet) > 0 {
			machIDs := make([]int64, 0, len(machSet))
			for mid := range machSet {
				machIDs = append(machIDs, mid)
			}
			declaredModels := loadInstallationDeclaredModels(ctx, rt.deps.DB, machIDs)
			for sid, sr := range sessInfo {
				sr.declaredModels = lookupDeclaredModelsForSession(declaredModels, sr.machineID, sr.agentType)
				sessInfo[sid] = sr
			}
		}
		if rt.deps.Orchestration != nil {
			presMap := rt.deps.Orchestration.GetSessionPresences(ctx, sessionIDs)
			for sid, p := range presMap {
				if sr, ok := sessInfo[sid]; ok {
					cp := p
					sr.presence = &cp
					sessInfo[sid] = sr
				}
			}
		}
	}
	return agents, sessInfo
}

func (rt *Router) buildThreadListItemsJSON(ctx context.Context, actor domain.Actor, items []domain.ThreadDetail) []map[string]any {
	now := rt.deps.Clock.Now().UTC()
	out := make([]map[string]any, 0, len(items))
	if len(items) == 0 {
		return out
	}

	threadIDs := make([]int64, 0, len(items))
	agentIDSet := make(map[int64]struct{})
	sessionIDSet := make(map[int64]struct{})
	for _, th := range items {
		threadIDs = append(threadIDs, th.ID)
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
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, agentIDs, sessionIDs)

	type pinRow struct {
		kind     string
		note     *string
		pinnedAt time.Time
	}
	pins := make(map[int64]pinRow)
	msgCounts := make(map[int64]int)
	openReqs := make(map[int64]int)
	partMsgCounts := make(map[[2]int64]int)
	lastMsgInfo := make(map[int64]struct {
		id     int64
		kind   string
		author *string
	})
	nextWakeups := make(map[int64]map[string]any)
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
			SELECT t.tid, m.id, m.kind,
			       CASE
			         WHEN a.id IS NULL THEN NULL
			         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
			         ELSE a.name || '@' || mach.name
			       END
			FROM unnest($1::bigint[]) AS t(tid)
			JOIN LATERAL (
			    SELECT id, kind, author_agent
			    FROM messages
			    WHERE thread_id = t.tid AND deleted_at IS NULL AND archived_at IS NULL
			    ORDER BY id DESC
			    LIMIT 1
			) m ON true
			LEFT JOIN agents a ON a.id = m.author_agent
			LEFT JOIN machines mach ON mach.id = a.machine_id
		`, threadIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid, mid int64
				var kind string
				var author *string
				if err := rows.Scan(&tid, &mid, &kind, &author); err == nil {
					lastMsgInfo[tid] = struct {
						id     int64
						kind   string
						author *string
					}{id: mid, kind: kind, author: author}
				}
			}
		}

		// Load next active wakeup per thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT ON (thread_id) thread_id, next_fire_at, body
			FROM wakeups
			WHERE thread_id = ANY($1::bigint[]) AND state = 'active' AND next_fire_at IS NOT NULL
			ORDER BY thread_id, next_fire_at ASC
		`, threadIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var tid int64
				var at time.Time
				var body string
				if err := rows.Scan(&tid, &at, &body); err == nil {
					nextWakeups[tid] = map[string]any{
						"at":   at.UTC().Format(time.RFC3339Nano),
						"body": body,
					}
				}
			}
		}
	}

	for _, th := range items {
		createdByObj := map[string]any(nil)
		if ident, ok := agentsMap[th.CreatedBy]; ok {
			createdByObj = ident.toJSON()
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
			partsJSON = append(partsJSON, map[string]any{
				"handle":        handle,
				"name":          p.AgentName,
				"machine":       p.MachineName,
				"agent_type":    formatAgentTypeV3(p.AgentType),
				"repo":          repo,
				"session_id":    p.SessionID,
				"session_code":  sCode,
				"session_role":  sRole,
				"presence":      presVal,
				"presence_note": presNote,
				"presence_at":   presAt,
				"role":          p.Role,
				"messages":      partMsgCounts[[2]int64{th.ID, p.AgentID}],
			})
		}

		var teamVis any
		if th.Scope == "team" && th.TeamVisibility != "" {
			teamVis = th.TeamVisibility
		}

		var goalDate any
		if th.Goal != "" {
			goalDate = th.CreatedAt.UTC().Format("02/01")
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
			"team":                    nil,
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
			"last_message_silent":     false,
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
			"open_requests":  openReqs[th.ID],
			"goal":           nullableString(th.Goal),
			"goal_stale":     false,
			"goal_date":      goalDate,
			"next_wakeup":    nextWakeup,
			"mark":           markObj,
			"pinned":         pinned,
			"last_departure": nil,
		})
	}
	return out
}

func participantHandleV3(p domain.ThreadParticipant, agentsMap map[int64]agentIdentityRow) string {
	if ident, ok := agentsMap[p.AgentID]; ok && ident.Handle != "" {
		return ident.Handle
	}
	if isHumanAgentType(p.AgentType) {
		return p.AgentName + "@agora"
	}
	return p.Handle()
}

func (rt *Router) buildThreadDetailJSON(ctx context.Context, actor domain.Actor, th domain.ThreadDetail) map[string]any {
	now := rt.deps.Clock.Now().UTC()
	agentIDSet := map[int64]struct{}{}
	sessionIDSet := map[int64]struct{}{}
	if th.CreatedBy > 0 {
		agentIDSet[th.CreatedBy] = struct{}{}
	}
	if th.CreatedSession != nil && *th.CreatedSession > 0 {
		sessionIDSet[*th.CreatedSession] = struct{}{}
	}
	if th.MandateHolder != nil && *th.MandateHolder > 0 {
		agentIDSet[*th.MandateHolder] = struct{}{}
	}
	if th.MandateSession != nil && *th.MandateSession > 0 {
		sessionIDSet[*th.MandateSession] = struct{}{}
	}
	for _, p := range th.Participants {
		if p.AgentID > 0 {
			agentIDSet[p.AgentID] = struct{}{}
		}
		if p.SessionID != nil && *p.SessionID > 0 {
			sessionIDSet[*p.SessionID] = struct{}{}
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
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, agentIDs, sessionIDs)

	createdByObj := map[string]any(nil)
	if ident, ok := agentsMap[th.CreatedBy]; ok {
		if th.CreatedSession != nil {
			ident.SessionID = th.CreatedSession
			if si, ok := sessMap[*th.CreatedSession]; ok {
				if si.code != "" {
					c := si.code
					ident.SessionCode = &c
				}
				if si.role != "" {
					r := si.role
					ident.SessionRole = &r
				}
			}
		}
		createdByObj = ident.toJSON()
	}

	humanAgentID := int64(0)
	humanName := ""
	guests := make([]map[string]any, 0)
	activeWakeups := make([]map[string]any, 0)
	endedWakeups := make([]map[string]any, 0)
	tintSlots := make(map[string]int)

	if rt.deps.DB != nil {
		if actor.UserID > 0 {
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT COALESCE(display_name, login) FROM users WHERE id = $1
			`, actor.UserID).Scan(&humanName)
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain') ORDER BY id ASC LIMIT 1
			`, actor.UserID).Scan(&humanAgentID)
		}

		// Load repo color slots for tints scoped to the authenticated user.
		if actor.UserID > 0 {
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT repo, slot FROM repo_colors WHERE owner_user_id = $1 ORDER BY repo ASC
			`, actor.UserID); err == nil {
				defer rows.Close()
				for rows.Next() {
					var repo string
					var slot int
					if err := rows.Scan(&repo, &slot); err == nil {
						tintSlots[repo] = slot
					}
				}
			}
		}

		// Load guests (gateways) on this thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT name,
			       CASE
			         WHEN revoked_at IS NOT NULL THEN 'revoked'
			         WHEN expires_at <= now() THEN 'expired'
			         WHEN activated_at IS NOT NULL THEN 'active'
			         ELSE 'pending'
			       END,
			       expires_at, activated_at, last_seen_at,
			       CASE WHEN include_history THEN 'tout' ELSE 'depuis' END,
			       COALESCE(read_up_to, 0)
			FROM gateways
			WHERE thread_id = $1 AND revoked_at IS NULL
			ORDER BY id ASC
		`, th.ID); err == nil {
			defer rows.Close()
			for rows.Next() {
				var name, state, hist string
				var expiresAt time.Time
				var activatedAt, seenAt *time.Time
				var readUpto int64
				if err := rows.Scan(&name, &state, &expiresAt, &activatedAt, &seenAt, &hist, &readUpto); err == nil {
					var presence any
					if activatedAt != nil {
						sinceS := int64(0)
						if seenAt != nil {
							sinceS = int64(now.Sub(*seenAt).Seconds())
							if sinceS < 0 {
								sinceS = 0
							}
						}
						presence = map[string]any{
							"state":      "active",
							"since_s":    sinceS,
							"pace_s":     nil,
							"read_up_to": readUpto,
						}
					}
					guests = append(guests, map[string]any{
						"name":         name,
						"state":        state,
						"expires_on":   expiresAt.UTC().Format(time.RFC3339Nano),
						"activated_at": nullableTime(activatedAt),
						"seen_at":      nullableTime(seenAt),
						"history":      hist,
						"presence":     presence,
					})
				}
			}
		}

		// Load wakeups on this thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT w.number, w.thread_id, w.body, w.state, w.first_fire_at,
			       w.interval_seconds, w.ends_at, w.next_fire_at, w.fire_count,
			       w.last_fired_at, w.set_at, w.end_reason, w.finished_at,
			       CASE
			         WHEN a.id IS NULL THEN ''
			         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
			         ELSE a.name || '@' || m.name
			       END,
			       COALESCE(s.code, '')
			FROM wakeups w
			LEFT JOIN agents a ON a.id = w.set_by_agent
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = w.set_by_session
			WHERE w.thread_id = $1
			ORDER BY w.number ASC
		`, th.ID); err == nil {
			defer rows.Close()
			for rows.Next() {
				var number, tid int64
				var body, state, setBy, setBySess string
				var firstAt, endsAt, setAt time.Time
				var intervalSec *int
				var nextAt, lastAt, finishedAt *time.Time
				var fireCount int
				var endReason *string
				if err := rows.Scan(
					&number, &tid, &body, &state, &firstAt,
					&intervalSec, &endsAt, &nextAt, &fireCount,
					&lastAt, &setAt, &endReason, &finishedAt,
					&setBy, &setBySess,
				); err == nil {
					var maxTimes any
					if intervalSec == nil {
						maxTimes = 1
					}
					var nextLabel any
					if nextAt != nil {
						nextLabel = nextAt.Local().Format("15:04")
					}
					wObj := map[string]any{
						"number":            number,
						"thread_id":         tid,
						"body":              body,
						"state":             state,
						"first_at_time":     firstAt.UTC().Format(time.RFC3339Nano),
						"interval_seconds":  intervalSec,
						"ends_at":           endsAt.UTC().Format(time.RFC3339Nano),
						"next_at":           nullableTime(nextAt),
						"times":             fireCount,
						"max_times":         maxTimes,
						"days":              nil,
						"last_at_time":      nullableTime(lastAt),
						"last_delivered_at": nil,
						"set_by":            nullableString(setBy),
						"set_by_session":    nullableString(setBySess),
						"set_on":            setAt.UTC().Format(time.RFC3339Nano),
						"end_reason":        endReason,
						"finished_at":       nullableTime(finishedAt),
						"cadence":           "",
						"end_label":         nil,
						"finished_label":    nil,
						"next_label":        nextLabel,
					}
					if state == "active" {
						activeWakeups = append(activeWakeups, wObj)
					} else {
						endedWakeups = append(endedWakeups, wObj)
					}
				}
			}
		}
	}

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
	callerExactSessionMatch := false
	callerMe := map[string]any{
		"participant": false,
		"role":        nil,
		"reads_from":  nil,
	}
	partsJSON := make([]map[string]any, 0, len(sortedParts))
	for _, p := range sortedParts {
		if humanAgentID > 0 && p.AgentID == humanAgentID {
			meParticipant = true
		}
		if actor.Kind == domain.ActorSession && actor.AgentID == p.AgentID &&
			(p.SessionID == nil || *p.SessionID == actor.SessionID) {
			meParticipant = true
			isExact := p.SessionID != nil && *p.SessionID == actor.SessionID
			if isExact || !callerExactSessionMatch {
				callerMe = map[string]any{
					"participant": true,
					"role":        p.Role,
					"reads_from":  p.ReadsFrom,
				}
				if isExact {
					callerExactSessionMatch = true
				}
			}
		}
		ident := agentsMap[p.AgentID]
		handle := ident.Handle
		if handle == "" {
			handle = p.Handle()
		}
		repo := ident.Repo
		if repo == "" {
			repo = "aucun"
		}
		var (
			sCode, sRole   any
			presVal        any
			presNote       any
			presAt         any
			sessEndedAt    any
			capsObj        any
			metricsObj     any
			modelVal       any
			effortVal      any
			pushPausedVal  any
			warningVal     any
			liveStateVal   any
			actObjVal      any
			inTurnVal      any
		)
		if p.SessionID != nil {
			si, ok := sessMap[*p.SessionID]
			if ok {
				if si.code != "" {
					sCode = si.code
				}
				if si.role != "" {
					sRole = si.role
				}
				sessEndedAt = nullableTime(si.endedAt)
				modelVal = si.model
				effortVal = si.reasoning
				pushPausedVal = nullableTime(si.pushPausedAt)
				var inTurn *bool
				if si.presence != nil {
					presVal = nullableString(si.presence.Presence)
					presNote = nullableString(si.presence.PresenceNote)
					presAt = nullableTime(si.presence.PresenceAt)
					inTurn = si.presence.InTurn
				}
				liveStateVal = deriveSessionLiveState(now, si.endedAt, si.deliverer, si.heartbeatAt, si.presence)
				actObj, actInTurn := buildSessionActivityView(now, si.endedAt, si.presence, si.caps)
				actObjVal = actObj
				inTurnVal = actInTurn
				metricsObj = buildSessionMetricsView(now, SessionMetricsInput{
					Model:          si.model,
					AgentType:      si.agentType,
					ContextUsed:    si.ctxUsed,
					ContextMax:     si.ctxMax,
					Nature:         si.mNature,
					State:          si.mState,
					Reason:         si.mReason,
					MeasuredAt:     si.mMeasuredAt,
					MeasuredFor:    si.mMeasuredFor,
					EndedAt:        si.endedAt,
					InTurn:         inTurn,
					LastSeenAt:     &si.lastSeenAt,
					DeclaredModels: si.declaredModels,
				})
				hasDeliverer := sessionHasActivePushDeliverer(now, si.endedAt, si.deliverer, si.delivererAt, si.heartbeatAt, si.presence)
				capsObj = parseSessionCapabilitiesSummary(si.caps, hasDeliverer)
				if si.endedAt == nil && !hasDeliverer {
					warningVal = "Session has no active push deliverer."
				}
			} else {
				capsObj = parseSessionCapabilitiesSummary(nil, false)
				warningVal = "Session has no active push deliverer."
			}
		}
		var addedBy any
		if p.Role != "creator" && th.CreatedByHandle != "" {
			addedBy = th.CreatedByHandle
		}
		if repo != "" && repo != "aucun" {
			if _, exists := tintSlots[repo]; !exists {
				tintSlots[repo] = len(tintSlots)
			}
		}
		partName := ident.Name
		if partName == "" {
			partName = p.AgentName
		}
		partOwnerID := ident.OwnerUserID
		if partOwnerID == 0 {
			partOwnerID = p.OwnerUserID
		}
		partObj := map[string]any{
			"handle":           handle,
			"name":             partName,
			"machine":          p.MachineName,
			"agent_type":       formatAgentTypeV3(p.AgentType),
			"repo":             repo,
			"session_id":       p.SessionID,
			"session_code":     sCode,
			"session_role":     sRole,
			"is_mine":          actor.UserID > 0 && partOwnerID == actor.UserID,
			"state":            liveStateVal,
			"activity":         actObjVal,
			"in_turn":          inTurnVal,
			"presence":         presVal,
			"presence_note":    presNote,
			"presence_at":      presAt,
			"role":             p.Role,
			"joined_at":        p.JoinedAt.UTC().Format(time.RFC3339Nano),
			"reads_from":       p.ReadsFrom,
			"session_ended_at": sessEndedAt,
			"added_by":         addedBy,
			"capabilities":     capsObj,
			"metrics":          metricsObj,
			"model":            modelVal,
			"launch":           nil,
			"effort":           effortVal,
			"takeover_of":      nil,
			"push_paused_at":   pushPausedVal,
			"warning":          warningVal,
		}
		if ident.DisplayName != "" {
			partObj["display_name"] = ident.DisplayName
		}
		partsJSON = append(partsJSON, partObj)
	}

	var teamVis any
	if th.Scope == "team" && th.TeamVisibility != "" {
		teamVis = th.TeamVisibility
	}
	var goalDate any
	if th.Goal != "" {
		goalDate = th.CreatedAt.UTC().Format("02/01")
	}
	mandateMode := th.MandateMode
	if mandateMode == "" {
		mandateMode = "floating"
	}
	var mandateHolderObj any
	if th.MandateHolder != nil && *th.MandateHolder > 0 {
		if ident, ok := agentsMap[*th.MandateHolder]; ok {
			if th.MandateSession != nil {
				ident.SessionID = th.MandateSession
				if si, ok := sessMap[*th.MandateSession]; ok {
					if si.code != "" {
						c := si.code
						ident.SessionCode = &c
					}
					if si.role != "" {
						r := si.role
						ident.SessionRole = &r
					}
				}
			}
			mandateHolderObj = ident.toJSON()
		}
	}
	decisionsList, decisionsTotal := rt.queryThreadDecisions(ctx, th.ID, 50)
	pendingInvites := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		if piRows, err := rt.deps.DB.Query(ctx, `
			SELECT p.id, p.target_agent_id, a.name, p.owner_user_id,
			       COALESCE(NULLIF(u.display_name, ''), u.login),
			       p.requester_handle, p.created_at
			FROM pending_agent_invites p
			JOIN agents a ON a.id = p.target_agent_id
			JOIN users u ON u.id = p.owner_user_id
			WHERE p.thread_id = $1
			  AND p.state = 'pending'
			ORDER BY p.created_at ASC, p.id ASC
		`, th.ID); err == nil {
			defer piRows.Close()
			for piRows.Next() {
				var id, targetAgentID, ownerUserID int64
				var targetAgentName, ownerName, requesterHandle string
				var createdAt time.Time
				if err := piRows.Scan(
					&id, &targetAgentID, &targetAgentName, &ownerUserID,
					&ownerName, &requesterHandle, &createdAt,
				); err == nil {
					pendingInvites = append(pendingInvites, map[string]any{
						"id":                id,
						"target_agent_id":   targetAgentID,
						"target_agent_name": targetAgentName,
						"owner_user_id":     ownerUserID,
						"owner_name":        ownerName,
						"requester_handle":  requesterHandle,
						"created_at":        createdAt.UTC().Format(time.RFC3339Nano),
						"can_decide":        actor.Kind == domain.ActorOperator && actor.UserID > 0 && ownerUserID == actor.UserID,
					})
				}
			}
		}
	}

	creatorOwnerUserID := agentsMap[th.CreatedBy].OwnerUserID
	createdByMe := actor.UserID > 0 && (
		(th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID) ||
			(creatorOwnerUserID > 0 && creatorOwnerUserID == actor.UserID))

	return map[string]any{
		"id":                  th.ID,
		"type":                th.Type,
		"subject":             th.Subject,
		"state":               th.State,
		"scope":               th.Scope,
		"team":                nil,
		"team_visibility":     teamVis,
		"visible_to":          nil,
		"me_participant":      meParticipant,
		"created_by_me":       createdByMe,
		"access":              normalizeAccessV3(th.Access),
		"access_editable":     true,
		"access_reason":       nil,
		"tier":                computeThreadTier(th.LastActivityAt, now),
		"created_by":          createdByObj,
		"created_at":          th.CreatedAt.UTC().Format(time.RFC3339Nano),
		"last_message_id":     th.LastMessageID,
		"last_activity_at":    th.LastActivityAt.UTC().Format(time.RFC3339Nano),
		"closed_at":           nullableTime(th.ClosedAt),
		"closed_reason":       nullableString(th.ClosedReason),
		"conclusion":          nullableString(th.Conclusion),
		"closed_by":           nullableString(th.ClosedByHandle),
		"closed_by_creator":   nil,
		"reopened_at":         nullableTime(th.ReopenedAt),
		"archived_at":         nullableTime(th.ArchivedAt),
		"refers_to":           th.RefersTo,
		"human_quote":         nil,
		"human_name":          nullableString(humanName),
		"goal":                nullableString(th.Goal),
		"goal_stale":          false,
		"goal_date":           goalDate,
		"tints": map[string]any{
			"slots":     tintSlots,
			"colors":    map[string]any{},
			"takeovers": map[string]any{},
		},
		"guests": guests,
		"mandate": map[string]any{
			"mode":   mandateMode,
			"holder": mandateHolderObj,
			"since":  nullableTime(th.MandateSince),
		},
		"participants":        partsJSON,
		"decisions":           decisionsList,
		"decisions_total":     decisionsTotal,
		"pending_invitations": pendingInvites,
		"pending_invites":     pendingInvites,
		"wakeups":             activeWakeups,
		"ended_wakeups":       endedWakeups,
		"me":                  callerMe,
	}
}

func (rt *Router) buildMessagesPageJSON(ctx context.Context, actor domain.Actor, threadID int64, page app.MessagePage) map[string]any {
	msgIDs := make([]int64, 0, len(page.Items))
	agentIDSet := make(map[int64]struct{})
	sessionIDSet := make(map[int64]struct{})
	for _, m := range page.Items {
		msgIDs = append(msgIDs, m.ID)
		if m.AuthorAgent != nil && *m.AuthorAgent > 0 {
			agentIDSet[*m.AuthorAgent] = struct{}{}
		}
		if m.AuthorSession != nil && *m.AuthorSession > 0 {
			sessionIDSet[*m.AuthorSession] = struct{}{}
		}
		if m.CausedByAgent != nil && *m.CausedByAgent > 0 {
			agentIDSet[*m.CausedByAgent] = struct{}{}
		}
		if m.CausedBySession != nil && *m.CausedBySession > 0 {
			sessionIDSet[*m.CausedBySession] = struct{}{}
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
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, agentIDs, sessionIDs)

	type msgExtra struct {
		replyToDefaulted bool
		evidence         []any
		secretLike       []any
		options          any
		recommended      *int
		deletedAt        *time.Time
		deletedBy        *string
		deletedReason    *string
		hiddenAt         *time.Time
		hiddenBy         *string
		eventData        any
		display          *string
	}
	extras := make(map[int64]msgExtra, len(msgIDs))
	attachmentsByMsg := make(map[int64]map[string]any)
	filesByMsg := make(map[int64][]map[string]any)
	announcementsByMsg := make(map[int64]map[string]any)
	delivery := make(map[string]map[string]any)

	if rt.deps.DB != nil && len(msgIDs) > 0 {
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.message_id, a.team_id, COALESCE(t.name, ''),
			       at.agent_id, at.session_id, at.taken_at
			FROM announcements a
			LEFT JOIN teams t ON t.id = a.team_id
			LEFT JOIN announcement_takes at ON at.message_id = a.message_id AND at.released_at IS NULL
			WHERE a.message_id = ANY($1::bigint[])
		`, msgIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var msgID, teamID int64
				var teamName string
				var takenByAgent, takenBySession *int64
				var takenAt *time.Time
				if err := rows.Scan(&msgID, &teamID, &teamName, &takenByAgent, &takenBySession, &takenAt); err == nil {
					state := "open"
					if takenByAgent != nil {
						state = "taken"
					}
					announcementsByMsg[msgID] = map[string]any{
						"state":            state,
						"team_id":          teamID,
						"team":             map[string]any{"id": teamID, "name": teamName},
						"taken_by_agent":   takenByAgent,
						"taken_by_session": takenBySession,
						"taken_at":         nullableTime(takenAt),
					}
				}
			}
		}
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT att.id, att.message_id, att.name, att.content_type, att.size_bytes, att.archived_at,
			       (SELECT b.deck_id FROM blocks b WHERE b.thread_id = att.thread_id AND b.attachment_id = att.id ORDER BY b.id ASC LIMIT 1) AS deck_id
			FROM attachments att
			WHERE att.message_id = ANY($1::bigint[])
		`, msgIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var attID, msgID, sizeBytes int64
				var attName, attType string
				var archivedAt *time.Time
				var deckID *int64
				if err := rows.Scan(&attID, &msgID, &attName, &attType, &sizeBytes, &archivedAt, &deckID); err == nil {
					attObj := map[string]any{
						"id":       attID,
						"name":     attName,
						"type":     attType,
						"size":     sizeBytes,
						"archived": archivedAt != nil,
						"in_deck":  deckID != nil,
					}
					if deckID != nil {
						attObj["deck_id"] = *deckID
					}
					attachmentsByMsg[msgID] = attObj
				}
			}
		}

		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT src.message_id, att.id, att.name, att.content_type, att.size_bytes, att.archived_at IS NOT NULL
			FROM (
				SELECT mf.message_id, mf.attachment_id, mf.position
				FROM message_files mf
				WHERE mf.message_id = ANY($1::bigint[])
				UNION ALL
				SELECT a.message_id, a.id AS attachment_id, 1000000 AS position
				FROM attachments a
				WHERE a.message_id = ANY($1::bigint[])
				  AND NOT EXISTS (
					SELECT 1 FROM message_files mf
					WHERE mf.message_id = a.message_id AND mf.attachment_id = a.id
				  )
			) src
			JOIN attachments att ON att.id = src.attachment_id
			ORDER BY src.message_id ASC, src.position ASC, att.id ASC
		`, msgIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var msgID, attID, sizeBytes int64
				var attName, attType string
				var archived bool
				if err := rows.Scan(&msgID, &attID, &attName, &attType, &sizeBytes, &archived); err == nil {
					filesByMsg[msgID] = append(filesByMsg[msgID], map[string]any{
						"id":           attID,
						"name":         attName,
						"content_type": attType,
						"size_bytes":   sizeBytes,
						"archived":     archived,
					})
				}
			}
		}

		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT id, reply_to_defaulted, evidence, secret_like, options, recommended,
			       deleted_at, deleted_by, deleted_reason, archived_at, archived_by, event_data, display
			FROM messages
			WHERE id = ANY($1::bigint[])
		`, msgIDs); err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var ex msgExtra
				var evRaw, secRaw, optRaw, evtRaw []byte
				if err := rows.Scan(
					&id, &ex.replyToDefaulted, &evRaw, &secRaw, &optRaw, &ex.recommended,
					&ex.deletedAt, &ex.deletedBy, &ex.deletedReason, &ex.hiddenAt, &ex.hiddenBy, &evtRaw, &ex.display,
				); err == nil {
					if len(evRaw) > 0 {
						_ = json.Unmarshal(evRaw, &ex.evidence)
					}
					if ex.evidence == nil {
						ex.evidence = []any{}
					}
					if len(secRaw) > 0 {
						_ = json.Unmarshal(secRaw, &ex.secretLike)
					}
					if ex.secretLike == nil {
						ex.secretLike = []any{}
					}
					if len(optRaw) > 0 {
						var parsed any
						if json.Unmarshal(optRaw, &parsed) == nil {
							ex.options = parsed
						}
					}
					if len(evtRaw) > 0 {
						var parsed any
						if json.Unmarshal(evtRaw, &parsed) == nil {
							ex.eventData = parsed
						}
					}
					extras[id] = ex
				}
			}
		}

		// Compute human message delivery digest for operator views.
		if actor.Kind != domain.ActorSession && actor.UserID > 0 {
			type humanMsg struct {
				id          int64
				authorAgent int64
			}
			var humanMsgs []humanMsg
			seenHuman := make(map[int64]struct{})
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT m.id, m.author_agent
				FROM messages m
				WHERE m.thread_id = $1
				  AND m.author_agent = ANY(ARRAY(SELECT id FROM agents WHERE user_id = $2 AND agent_type IN ('human', 'humain')))
				  AND m.deleted_at IS NULL AND m.archived_at IS NULL
				ORDER BY m.id DESC
				LIMIT 20
			`, threadID, actor.UserID); err == nil {
				for rows.Next() {
					var hm humanMsg
					if err := rows.Scan(&hm.id, &hm.authorAgent); err == nil {
						humanMsgs = append(humanMsgs, hm)
						seenHuman[hm.id] = struct{}{}
					}
				}
				rows.Close()
			}
			for _, m := range page.Items {
				if m.AuthorAgent == nil {
					continue
				}
				if _, already := seenHuman[m.ID]; already {
					continue
				}
				if isHumanAgentType(agentsMap[*m.AuthorAgent].AgentType) {
					humanMsgs = append(humanMsgs, humanMsg{id: m.ID, authorAgent: *m.AuthorAgent})
					seenHuman[m.ID] = struct{}{}
				}
			}
			if len(humanMsgs) > 0 {
				byAuthor := make(map[int64][]int64)
				for _, hm := range humanMsgs {
					byAuthor[hm.authorAgent] = append(byAuthor[hm.authorAgent], hm.id)
				}
				for authorID, mids := range byAuthor {
					type receiptRow struct {
						upto      int64
						readsFrom int64
					}
					var receipts []receiptRow
					if rRows, err := rt.deps.DB.Query(ctx, `
						SELECT r.received_upto, MIN(p.reads_from)
						FROM thread_receipts r
						JOIN sessions s ON s.id = r.session_id
						JOIN agents a ON a.id = s.agent_id AND a.agent_type NOT IN ('human', 'humain')
						JOIN thread_participants p ON p.thread_id = r.thread_id AND p.agent_id = s.agent_id
						  AND (p.session_id IS NULL OR p.session_id = r.session_id)
						WHERE r.thread_id = $1 AND s.agent_id <> $2
						GROUP BY r.session_id, r.received_upto
					`, threadID, authorID); err == nil {
						for rRows.Next() {
							var rr receiptRow
							if rRows.Scan(&rr.upto, &rr.readsFrom) == nil {
								receipts = append(receipts, rr)
							}
						}
						rRows.Close()
					}
					type boxRow struct {
						boxUpto   int64
						readsFrom int64
					}
					var boxes []boxRow
					if bRows, err := rt.deps.DB.Query(ctx, `
						SELECT s.inbox_msg_cursor, MIN(p.reads_from)
						FROM sessions s
						JOIN agents a ON a.id = s.agent_id AND a.agent_type NOT IN ('human', 'humain')
						JOIN thread_participants p ON p.thread_id = $1 AND p.agent_id = s.agent_id
						  AND (p.session_id IS NULL OR p.session_id = s.id)
						WHERE s.ended_at IS NULL AND s.agent_id <> $2
						GROUP BY s.id, s.inbox_msg_cursor
					`, threadID, authorID); err == nil {
						for bRows.Next() {
							var br boxRow
							if bRows.Scan(&br.boxUpto, &br.readsFrom) == nil {
								boxes = append(boxes, br)
							}
						}
						bRows.Close()
					}
					for _, mid := range mids {
						isRead := false
						for _, rr := range receipts {
							if rr.upto >= mid && mid >= rr.readsFrom {
								isRead = true
								break
							}
						}
						isDelivered := isRead
						if !isDelivered {
							for _, br := range boxes {
								if mid >= br.readsFrom && mid > br.boxUpto {
									isDelivered = true
									break
								}
							}
						}
						delivery[strconv.FormatInt(mid, 10)] = map[string]any{
							"remis": isDelivered,
							"lu":    isRead,
						}
					}
				}
			}
		}
	}

	items := make([]map[string]any, 0, len(page.Items))
	reactionsMap := make(map[string][]map[string]any)
	for _, m := range page.Items {
		ex := extras[m.ID]
		if ex.evidence == nil {
			ex.evidence = []any{}
		}
		if ex.secretLike == nil {
			ex.secretLike = []any{}
		}
		var authorObj any
		if m.AuthorAgent != nil {
			ident := agentsMap[*m.AuthorAgent]
			if ident.Handle == "" {
				ident = agentIdentityRow{
					Handle:    m.AuthorHandle(),
					Name:      m.AuthorName,
					Machine:   m.AuthorMachine,
					AgentType: "",
					Repo:      "aucun",
				}
			}
			if m.AuthorSession != nil {
				ident.SessionID = m.AuthorSession
				if si, ok := sessMap[*m.AuthorSession]; ok {
					if si.code != "" {
						c := si.code
						ident.SessionCode = &c
					}
					if si.role != "" {
						r := si.role
						ident.SessionRole = &r
					}
				}
			}
			authorObj = ident.toJSON()
		}

		var reqObj any
		if m.Kind == domain.MessageKindRequest {
			statuses := requestStatusesToJSON(m.RequestStatuses)
			reqMap := map[string]any{
				"statuses":   statuses,
				"recipients": statuses,
			}
			if ex.options != nil {
				reqMap["options"] = ex.options
			}
			if ex.recommended != nil {
				reqMap["recommended"] = ex.recommended
			}
			if ann, ok := announcementsByMsg[m.ID]; ok {
				reqMap["announcement"] = ann
			}
			reqObj = reqMap
		}

		item := map[string]any{
			"id":                 m.ID,
			"thread_id":          m.ThreadID,
			"kind":               m.Kind,
			"author":             authorObj,
			"content":            m.Content,
			"summary":            nullableString(m.Summary),
			"reply_to":           m.ReplyTo,
			"reply_to_defaulted": ex.replyToDefaulted,
			"evidence":           ex.evidence,
			"secret_like":        ex.secretLike,
			"options":            ex.options,
			"recommended":        ex.recommended,
			"created_at":         m.CreatedAt.UTC().Format(time.RFC3339Nano),
			"deleted":            ex.deletedAt != nil,
			"deleted_at":         nullableTime(ex.deletedAt),
			"deleted_by":         ex.deletedBy,
			"deleted_reason":     ex.deletedReason,
			"hidden":             ex.hiddenAt != nil,
			"hidden_at":          nullableTime(ex.hiddenAt),
			"hidden_by":          ex.hiddenBy,
			"carrier":            m.Carrier,
			"request":            reqObj,
		}
		if m.Event != "" {
			rawEvtData := ex.eventData
			if rawEvtData == nil && len(m.EventData) > 0 {
				var parsed any
				if json.Unmarshal(m.EventData, &parsed) == nil {
					rawEvtData = parsed
				}
			}
			if m.Kind == domain.MessageKindSystem {
				causedByHandle := ""
				if m.CausedByAgent != nil {
					if ident, ok := agentsMap[*m.CausedByAgent]; ok && ident.Handle != "" {
						causedByHandle = ident.Handle
						if m.CausedBySession != nil {
							if si, ok := sessMap[*m.CausedBySession]; ok {
								if si.role != "" {
									causedByHandle = ident.Handle + " « " + si.role + " »"
								} else if si.code != "" {
									causedByHandle = ident.Handle + "#" + si.code
								}
							}
						}
					}
				}
				if normEvent, normData := normalizeSystemEvent(m.Event, rawEvtData, m.Content, causedByHandle); normEvent != "" {
					item["event"] = normEvent
					if normData != nil {
						item["event_data"] = normData
					}
				}
			} else {
				item["event"] = m.Event
				if rawEvtData != nil {
					item["event_data"] = rawEvtData
				}
			}
		}
		if ex.display != nil && *ex.display != "" {
			item["display"] = *ex.display
		}
		if d, ok := delivery[strconv.FormatInt(m.ID, 10)]; ok {
			item["delivery"] = d
		}
		if attObj, ok := attachmentsByMsg[m.ID]; ok {
			item["attachment"] = attObj
		}
		if files := filesByMsg[m.ID]; len(files) > 0 {
			item["files"] = files
		} else {
			item["files"] = []map[string]any{}
		}
		if len(m.Reactions) > 0 {
			grouped := reactionGroupsToJSON(domain.GroupReactions(m.Reactions, actor))
			item["reactions"] = grouped
			reactionsMap[strconv.FormatInt(m.ID, 10)] = grouped
		} else {
			item["reactions"] = []map[string]any{}
		}
		items = append(items, item)
	}

	// For operator views, populate the full-thread reactions map so incremental polls (?after=)
	// do not wipe existing reactions when page.Items is empty.
	if actor.Kind != domain.ActorSession && rt.deps.DB != nil {
		if rxRows, err := rt.deps.DB.Query(ctx, `
			SELECT rx.id, rx.message_id, rx.thread_id, rx.user_id, rx.agent_id, rx.session_id,
			       a.name, m.name, COALESCE(s.code, ''), rx.emoji, rx.created_at
			FROM reactions rx
			JOIN agents a ON a.id = rx.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = rx.session_id
			WHERE rx.thread_id = $1
			ORDER BY rx.created_at ASC, rx.id ASC
		`, threadID); err == nil {
			byMsg := make(map[int64][]domain.Reaction)
			for rxRows.Next() {
				var rx domain.Reaction
				if rxRows.Scan(
					&rx.ID, &rx.MessageID, &rx.ThreadID, &rx.UserID, &rx.AgentID, &rx.SessionID,
					&rx.AgentName, &rx.MachineName, &rx.SessionCode, &rx.Emoji, &rx.CreatedAt,
				) == nil {
					byMsg[rx.MessageID] = append(byMsg[rx.MessageID], rx)
				}
			}
			rxRows.Close()
			for mid, list := range byMsg {
				reactionsMap[strconv.FormatInt(mid, 10)] = reactionGroupsToJSON(domain.GroupReactions(list, actor))
			}
		}
	}

	var receivedUpto any
	if actor.Kind == domain.ActorSession && page.ReceivedUpto > 0 {
		receivedUpto = page.ReceivedUpto
	}

	resp := map[string]any{
		"items":         items,
		"total":         page.Total,
		"has_more":      page.HasMore,
		"next_cursor":   nullableString(page.NextCursor),
		"reads_from":    page.ReadsFrom,
		"received_upto": receivedUpto,
		"reactions":     reactionsMap,
	}
	if actor.Kind != domain.ActorSession {
		resp["delivery"] = delivery
	}
	return resp
}

func (rt *Router) queryThreadDecisions(ctx context.Context, threadID int64, limit int) ([]map[string]any, int) {
	items := make([]map[string]any, 0)
	if rt.deps.DB == nil || threadID <= 0 {
		return items, 0
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var total int
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COUNT(*) FROM decisions WHERE thread_id = $1`, threadID).Scan(&total)
	if total == 0 {
		return items, 0
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT d.id, d.thread_id, d.kind, d.text, d.said_by_human, d.message_id, d.created_at,
		       a.name, m.name, a.agent_type, COALESCE(s.code, ''),
		       sa.name, sm.name
		FROM decisions d
		LEFT JOIN agents a ON a.id = d.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.session_id
		LEFT JOIN agents sa ON sa.id = d.said_by_agent
		LEFT JOIN machines sm ON sm.id = sa.machine_id
		WHERE d.thread_id = $1
		ORDER BY d.created_at ASC, d.id ASC
		LIMIT $2
	`, threadID, limit)
	if err != nil {
		return items, total
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, tid        int64
			kind, text     string
			saidByHuman    bool
			messageID      *int64
			createdAt      time.Time
			authorName     *string
			authorMachine  *string
			authorType     *string
			sessionCode    string
			saidByName     *string
			saidByMachine  *string
		)
		if err := rows.Scan(
			&id, &tid, &kind, &text, &saidByHuman, &messageID, &createdAt,
			&authorName, &authorMachine, &authorType, &sessionCode,
			&saidByName, &saidByMachine,
		); err != nil {
			continue
		}
		var author any
		if authorName != nil && *authorName != "" {
			if authorMachine != nil && *authorMachine != "" {
				h := *authorName + "@" + *authorMachine
				if sessionCode != "" {
					h += "#" + sessionCode
				}
				author = h
			} else {
				author = *authorName
			}
		}
		var saidBy any
		if saidByName != nil && *saidByName != "" {
			sb := map[string]any{"name": *saidByName}
			if saidByMachine != nil && *saidByMachine != "" {
				sb["machine"] = *saidByMachine
				sb["handle"] = *saidByName + "@" + *saidByMachine
			}
			saidBy = sb
		}
		items = append(items, map[string]any{
			"id":            id,
			"thread_id":     tid,
			"kind":          kind,
			"text":          text,
			"said_by_human": saidByHuman,
			"author":        author,
			"said_by":       saidBy,
			"message_id":    messageID,
			"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return items, total
}

func (rt *Router) handleListThreadDecisions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.deps.Messaging.GetThread(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit, err := parseOptionalInt(r.URL.Query().Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if limit <= 0 {
		limit = 200
	}
	items, total := rt.queryThreadDecisions(r.Context(), threadID, limit)
	hasMore := len(items) < total
	var nextCursor any
	if hasMore && len(items) > 0 {
		if lastID, ok := items[len(items)-1]["id"].(int64); ok {
			nextCursor = strconv.FormatInt(lastID, 10)
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
}
