package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

var defaultSessionCapabilityKeys = []string{
	"agora/session.wake.push",
	"agora/session.context.read",
	"agora/session.model.read",
	"agora/session.busy.read",
	"agora/session.activity.read",
	"agora/session.tokens.read",
	"agora/session.permission.answer",
	"agora/session.compact.trigger",
	"agora/host.session.spawn",
	"agora/session.terminate",
	"agora/session.effort.set",
	"agora/host.sessions.list",
	"agora/host.fs.browse",
	"agora/account.quota.read",
	"agora/account.models.list",
}

func defaultSessionCapabilitiesMap() map[string]any {
	out := make(map[string]any, len(defaultSessionCapabilityKeys))
	for _, k := range defaultSessionCapabilityKeys {
		lvl := "session"
		switch k {
		case "agora/host.session.spawn", "agora/session.terminate", "agora/session.effort.set", "agora/host.sessions.list":
			lvl = "installation"
		case "agora/host.fs.browse":
			lvl = "machine"
		case "agora/account.quota.read", "agora/account.models.list":
			lvl = "tool_account"
		}
		out[k] = map[string]any{
			"state":  "no",
			"reason": "not declared: no active connector",
			"level":  lvl,
		}
	}
	return out
}

func (rt *Router) enrichGuestViewJSON(ctx context.Context, v app.GuestView) map[string]any {
	out := guestViewToJSON(v)
	if rt.deps.DB == nil || len(v.Messages) == 0 {
		return out
	}
	mids := make([]int64, 0, len(v.Messages))
	for _, m := range v.Messages {
		mids = append(mids, m.ID)
	}
	type gMeta struct {
		author  string
		kind    string
		replyTo *int64
		event   *string
		evtData map[string]any
	}
	metaMap := make(map[int64]gMeta, len(mids))
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT m.id, m.kind, m.reply_to, m.event, m.event_data,
		       COALESCE(a.agent_type, ''), COALESCE(a.name, ''),
		       COALESCE(u.display_name, '')
		FROM messages m
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN users u ON u.id = a.user_id
		WHERE m.id = ANY($1::bigint[])
	`, mids)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var mKind, aType, aName, uName string
			var replyTo *int64
			var evt *string
			var evtRaw []byte
			if err := rows.Scan(&id, &mKind, &replyTo, &evt, &evtRaw, &aType, &aName, &uName); err == nil {
				gm := gMeta{replyTo: replyTo, event: evt}
				if len(evtRaw) > 0 {
					_ = json.Unmarshal(evtRaw, &gm.evtData)
				}
				if mKind == "system" {
					gm.kind = "system"
					gm.author = "Agora"
				} else if isHumanAgentType(aType) {
					gm.kind = "human"
					if aName != "" {
						first, size := utf8.DecodeRuneInString(aName)
						gm.author = strings.ToUpper(string(first)) + aName[size:]
					} else {
						gm.author = uName
					}
				} else if aType == "invite" || aType == "guest" {
					gm.kind = "guest"
					if aType == "invite" {
						gm.author = aName
					}
				} else {
					// The view already carries the name the guest may read.
					gm.kind = "agent"
				}
				metaMap[id] = gm
			}
		}
	}
	if msgs, ok := out["messages"].([]map[string]any); ok {
		for _, m := range msgs {
			id, _ := m["id"].(int64)
			if gm, ok := metaMap[id]; ok {
				if gm.author != "" {
					m["author"] = gm.author
				}
				m["kind"] = gm.kind
				m["answer_to"] = gm.replyTo
				if gm.evtData != nil && (gm.evtData["par"] == "passerelle" || gm.evtData["by"] == "gateway") {
					step, _ := gm.evtData["etape"].(string)
					if step == "" {
						step, _ = gm.evtData["stage"].(string)
					}
					if step == "entree" {
						step = "entry"
					}
					by, _ := gm.evtData["par_qui"].(string)
					if by == "" {
						by, _ = gm.evtData["who"].(string)
					}
					expiresOn := gm.evtData["expire_le"]
					if expiresOn == nil {
						expiresOn = gm.evtData["deadline"]
					}
					m["access"] = map[string]any{
						"step":       step,
						"by":         by,
						"in":         nil,
						"up_to":      nil,
						"expires_on": expiresOn,
					}
				}
			}
		}
	}
	return out
}

func engineFromAgentType(agentType string) string {
	t := strings.ToLower(strings.TrimSpace(agentType))
	switch {
	case strings.HasPrefix(t, "claude"):
		return "claude"
	case strings.HasPrefix(t, "gemini"):
		return "gemini"
	case strings.HasPrefix(t, "codex"):
		return "gpt"
	case strings.HasPrefix(t, "zcode"):
		return "glm"
	case strings.HasPrefix(t, "cursor"):
		return "cursor"
	case strings.HasPrefix(t, "opencode"):
		return "openrouter"
	case strings.HasPrefix(t, "vibe"):
		return "mistral"
	case strings.HasPrefix(t, "grok"):
		return "xai"
	default:
		if t == "" {
			return "?"
		}
		return t
	}
}

const (
	activityStaleWindow  = 600 * time.Second
	inTurnBusyWindow     = 180 * time.Second
	connectorPulseWindow = 90 * time.Second
)

// connectorAlive reports whether a host connector has been seen recently enough
// (via either machine_tokens.last_used_at or installation telemetry) to be
// considered online, even when the host has zero active sessions.
func connectorAlive(maxMeasuredAt *time.Time, now time.Time) bool {
	return maxMeasuredAt != nil && now.Sub(*maxMeasuredAt) <= connectorPulseWindow
}

// newestTime returns a copy of the more recent non-nil timestamp between
// current and candidate, used to fold machine_tokens.last_used_at and
// installation measured_at into the connector's latest activity timestamp.
func newestTime(current, candidate *time.Time) *time.Time {
	if candidate == nil {
		return current
	}
	if current == nil || candidate.After(*current) {
		cp := *candidate
		return &cp
	}
	return current
}

type sessionLiveStateInput struct {
	EndedAt          *time.Time
	Deliverer        *string
	HeartbeatAt      *time.Time
	LastSeenAt       *time.Time
	Presence         *ports.SessionPresence
	HasDisconnection bool
	DeliveryBlocked  string
	InactiveAfterMin int
}

type toolOutageKey struct {
	machineID int64
	tool      string
}

func loadActiveToolOutages(ctx context.Context, db *pgxpool.Pool, machineIDs []int64, now time.Time) map[toolOutageKey]domain.ToolOutage {
	out := make(map[toolOutageKey]domain.ToolOutage)
	if db == nil || len(machineIDs) == 0 {
		return out
	}
	rows, err := db.Query(ctx, `
		SELECT tc.machine_id, tc.tool, tc.since, tc.updated_at, m.name
		FROM tool_connections tc
		JOIN machines m ON m.id = tc.machine_id
		WHERE tc.machine_id = ANY($1::bigint[])
		  AND tc.state = 'disconnected'
	`, machineIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var (
			mID       int64
			tool      string
			since     *time.Time
			updatedAt time.Time
			mName     string
		)
		if rows.Scan(&mID, &tool, &since, &updatedAt, &mName) == nil {
			refSince := since
			if refSince == nil {
				u := updatedAt
				refSince = &u
			}
			normTool := strings.ToLower(strings.TrimSpace(tool))
			out[toolOutageKey{machineID: mID, tool: normTool}] = domain.ToolOutage{
				MachineID: mID,
				Machine:   mName,
				Tool:      normTool,
				Since:     refSince,
				Text:      domain.FormatToolOutageText(normTool, mName, refSince, now),
			}
		}
	}
	return out
}

func deriveSessionLiveStateFull(now time.Time, in sessionLiveStateInput) string {
	if in.EndedAt != nil {
		return "ended"
	}
	if in.HasDisconnection {
		return "unreachable"
	}
	if strings.TrimSpace(in.DeliveryBlocked) != "" {
		return "unreachable"
	}
	if in.Presence != nil {
		if (in.Presence.InTurn != nil && *in.Presence.InTurn) ||
			strings.EqualFold(in.Presence.ActivityState, "working") ||
			in.Presence.PulseState == "alive_busy" {
			return "busy"
		}
		if (in.Presence.WaitingUntil != nil && in.Presence.WaitingUntil.After(now)) ||
			(in.Presence.LastPulseAt != nil && now.Sub(*in.Presence.LastPulseAt) <= connectorPulseWindow) {
			return "listening"
		}
	}
	if in.Deliverer != nil && *in.Deliverer == "connector" && in.HeartbeatAt != nil && now.Sub(*in.HeartbeatAt) <= connectorPulseWindow {
		return "listening"
	}
	if in.InactiveAfterMin > 0 {
		threshold := time.Duration(in.InactiveAfterMin) * time.Minute
		if in.LastSeenAt == nil || now.Sub(*in.LastSeenAt) > threshold {
			return "inactive"
		}
	}
	return "unreachable"
}

func deriveSessionLiveState(now time.Time, endedAt *time.Time, deliverer *string, heartbeatAt *time.Time, pres *ports.SessionPresence) string {
	return deriveSessionLiveStateFull(now, sessionLiveStateInput{
		EndedAt:     endedAt,
		Deliverer:   deliverer,
		HeartbeatAt: heartbeatAt,
		Presence:    pres,
	})
}

func rankPulseAgentState(states []string) string {
	order := []string{"listening", "busy", "unreachable", "inactive"}
	present := make(map[string]struct{}, len(states))
	for _, st := range states {
		present[st] = struct{}{}
	}
	for _, candidate := range order {
		if _, ok := present[candidate]; ok {
			return candidate
		}
	}
	return "no_session"
}

func sessionHasActivePushDeliverer(now time.Time, endedAt *time.Time, deliverer *string, delivererAt, heartbeatAt *time.Time, pres *ports.SessionPresence) bool {
	if endedAt != nil {
		return false
	}
	if deliverer == nil || *deliverer != "connector" {
		return false
	}
	if heartbeatAt != nil && now.Sub(*heartbeatAt) <= 5*time.Minute {
		return true
	}
	if pres != nil && !pres.LastSeenAt.IsZero() && now.Sub(pres.LastSeenAt) <= 5*time.Minute {
		return true
	}
	if delivererAt != nil && now.Sub(*delivererAt) <= 10*time.Minute {
		return true
	}
	return false
}

func parseSessionCapabilitiesRaw(raw []byte) (present map[string]any, missing map[string]string) {
	present = make(map[string]any)
	missing = make(map[string]string)
	if len(raw) == 0 {
		return present, missing
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return present, missing
	}
	// Support both canonical {present, missing} and nested host {poste: {presentes, absentes}}.
	if p, ok := root["present"].(map[string]any); ok {
		for k, v := range p {
			present[k] = v
		}
	}
	if m, ok := root["missing"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				missing[k] = s
			}
		}
	}
	if host, ok := root["poste"].(map[string]any); ok {
		if p, ok := host["presentes"].(map[string]any); ok {
			for k, v := range p {
				if _, exists := present[k]; !exists {
					present[k] = v
				}
			}
		}
		if m, ok := host["absentes"].(map[string]any); ok {
			for k, v := range m {
				if s, ok := v.(string); ok {
					if _, exists := missing[k]; !exists {
						missing[k] = s
					}
				}
			}
		}
	}
	return present, missing
}

func parseSessionCapabilitiesSummary(raw []byte, hasActiveDeliverer bool) map[string]any {
	present, missing := parseSessionCapabilitiesRaw(raw)
	yes := make([]string, 0, len(present))
	for k := range present {
		yes = append(yes, k)
	}
	sort.Strings(yes)
	no := make(map[string]string, len(defaultSessionCapabilityKeys))
	for k, v := range missing {
		no[k] = v
	}
	defaultReason := "not declared: no active connector"
	if hasActiveDeliverer {
		defaultReason = "not declared"
	}
	for _, k := range defaultSessionCapabilityKeys {
		if _, ok := present[k]; ok {
			continue
		}
		if _, ok := no[k]; !ok {
			no[k] = defaultReason
		}
	}
	return map[string]any{
		"yes": yes,
		"no":  no,
	}
}

func extractCapabilityReliability(raw []byte, key string) any {
	present, _ := parseSessionCapabilitiesRaw(raw)
	entry, ok := present[key]
	if !ok || entry == nil {
		return nil
	}
	if m, ok := entry.(map[string]any); ok {
		if r, ok := m["reliability"].(string); ok && r != "" {
			return r
		}
		if r, ok := m["fiabilite"].(string); ok && r != "" {
			return r
		}
	}
	return nil
}

func extractCapabilityMissingReason(raw []byte, key string) string {
	_, missing := parseSessionCapabilitiesRaw(raw)
	return missing[key]
}

func buildSessionActivityView(now time.Time, endedAt *time.Time, pres *ports.SessionPresence, rawCaps []byte) (any, bool) {
	var actObj any
	actWorking := false
	if pres != nil && pres.ActivityState != "" {
		state := strings.ToLower(strings.TrimSpace(pres.ActivityState))
		switch state {
		case "travaille":
			state = "working"
		case "attend":
			state = "waiting"
		case "inactif":
			state = "idle"
		case "inconnu":
			state = "unknown"
		}
		var ageSec *int
		stale := false
		refAt := pres.ActivityAt
		if refAt == nil && !pres.LastSeenAt.IsZero() {
			t := pres.LastSeenAt
			refAt = &t
		}
		if refAt != nil {
			d := int(now.Sub(*refAt).Seconds())
			if d < 0 {
				d = 0
			}
			ageSec = &d
			if endedAt == nil && now.Sub(*refAt) > activityStaleWindow {
				stale = true
			}
		}
		outState := state
		var detail any = nullableString(pres.ActivityDetail)
		if stale {
			outState = "unknown"
			detail = nil
		} else if outState == "working" {
			actWorking = true
		}
		actObj = map[string]any{
			"state":       outState,
			"detail":      detail,
			"since":       nullableTime(pres.ActivitySince),
			"age_s":       ageSec,
			"stale":       stale,
			"reliability": extractCapabilityReliability(rawCaps, "agora/session.activity.read"),
		}
	}
	inTurn := actWorking
	if !inTurn && pres != nil && pres.InTurn != nil && *pres.InTurn {
		if !pres.LastSeenAt.IsZero() && now.Sub(pres.LastSeenAt) <= inTurnBusyWindow {
			inTurn = true
		}
	}
	return actObj, inTurn
}

// supportsHotEffort reports whether a live session can change its reasoning
// effort, from what the connector declared for its tool on its machine, or for
// the session itself, which wins.
func supportsHotEffort(installationCaps, sessionCaps []byte) bool {
	const key = "agora/session.effort.set"
	hot := false
	for _, raw := range [][]byte{installationCaps, sessionCaps} {
		_, present, missing := extractDeclarationMaps(raw)
		if _, ok := present[key]; ok {
			hot = true
		}
		if _, ok := missing[key]; ok {
			hot = false
		}
	}
	return hot
}

func (rt *Router) handleUIListSessionsParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	sessionsOut := make([]map[string]any, 0)
	openCount := 0
	endedCount := 0
	anyOpen := false
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT s.id, s.agent_id, m.id, s.code, COALESCE(s.role, ''), a.name,
			       a.name || '@' || m.name, m.name, a.agent_type,
			       COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       COALESCE(s.cwd, ''),
			       s.started_at, s.ended_at, s.end_reason, s.last_seen_at,
			       s.model, s.reasoning, s.delivery_blocked,
			       s.auto_successor_excluded, COALESCE(sd.deliverer, s.deliverer), COALESCE(sd.heartbeat_at, s.deliverer_at),
			       s.capabilities,
			       (SELECT i.capabilities FROM installations i
			        WHERE i.machine_id = m.id AND LOWER(i.tool) = LOWER(a.agent_type) LIMIT 1),
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
			       h.id, h.state, h.has_note, h.trigger_kind, h.reason
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			LEFT JOIN LATERAL (
				SELECT id, state, (handoff_note IS NOT NULL AND handoff_note <> '') AS has_note, trigger_kind, reason
				FROM handoffs
				WHERE session_id = s.id AND state IN ('handoff_note', 'launch', 'hibernated')
				ORDER BY id DESC
				LIMIT 1
			) h ON TRUE
			WHERE m.owner_user_id = $1
			  AND (s.ended_at IS NULL OR s.ended_at >= now() - interval '7 days' OR h.state = 'hibernated')
			ORDER BY (s.ended_at IS NOT NULL) ASC, s.id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list ui sessions: %w", err))
			return
		}
		{
			type sRow struct {
				id             int64
				agentID        int64
				machineID      int64
				code           string
				role           string
				agent          string
				handle         string
				machine        string
				agentType      string
				repo           string
				cwd            string
				startedAt      time.Time
				endedAt        *time.Time
				endReason      *string
				lastSeenAt     time.Time
				model          *string
				reasoning      *string
				delivBlocked   *string
				autoExcl       bool
				deliverer      *string
				heartbeatAt    *time.Time
				caps           []byte
				instCaps       []byte
				ctxUsed        *int
				ctxMax         *int
				mNature        *string
				mState         *string
				mReason        *string
				mMeasuredAt    *time.Time
				mMeasuredFor   *time.Time
				handoffID      *int64
				handoffState   *string
				handoffHasNote *bool
				handoffTrigger *string
				handoffReason  *string
			}
			var list []sRow
			var sids []int64
			machSet := make(map[int64]struct{})
			for rows.Next() {
				var sr sRow
				if err := rows.Scan(
					&sr.id, &sr.agentID, &sr.machineID, &sr.code, &sr.role, &sr.agent, &sr.handle, &sr.machine, &sr.agentType, &sr.repo,
					&sr.cwd,
					&sr.startedAt, &sr.endedAt, &sr.endReason, &sr.lastSeenAt,
					&sr.model, &sr.reasoning, &sr.delivBlocked,
					&sr.autoExcl, &sr.deliverer, &sr.heartbeatAt, &sr.caps, &sr.instCaps,
					&sr.ctxUsed, &sr.ctxMax, &sr.mNature, &sr.mState, &sr.mReason, &sr.mMeasuredAt, &sr.mMeasuredFor,
					&sr.handoffID, &sr.handoffState, &sr.handoffHasNote, &sr.handoffTrigger, &sr.handoffReason,
				); err != nil {
					rows.Close()
					WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan ui session row: %w", err))
					return
				}
				list = append(list, sr)
				sids = append(sids, sr.id)
				machSet[sr.machineID] = struct{}{}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui sessions: %w", err))
				return
			}
			rows.Close()

			machIDs := make([]int64, 0, len(machSet))
			for mid := range machSet {
				machIDs = append(machIDs, mid)
			}
			declaredModels := loadInstallationDeclaredModels(r.Context(), rt.deps.DB, machIDs)
			sessionSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sids)

			var presences map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil {
				presences = rt.deps.Orchestration.GetSessionPresences(r.Context(), sids)
			}

			// Batch-load thread participations and last message timestamps to avoid N+1 queries.
			agentSet := make(map[int64]struct{}, len(list))
			for _, sr := range list {
				agentSet[sr.agentID] = struct{}{}
			}
			agentIDs := make([]int64, 0, len(agentSet))
			for aid := range agentSet {
				agentIDs = append(agentIDs, aid)
			}
			type threadPartRow struct {
				threadID  int64
				subject   string
				state     string
				sessionID *int64
			}
			partsByAgent := make(map[int64][]threadPartRow, len(agentIDs))
			if len(agentIDs) > 0 {
				if tRows, err := rt.deps.DB.Query(r.Context(), `
					SELECT tp.agent_id, t.id, t.subject, t.state, tp.session_id
					FROM thread_participants tp
					JOIN threads t ON t.id = tp.thread_id
					WHERE tp.agent_id = ANY($1::bigint[])
					ORDER BY t.id ASC
				`, agentIDs); err == nil {
					for tRows.Next() {
						var aid int64
						var pr threadPartRow
						if tRows.Scan(&aid, &pr.threadID, &pr.subject, &pr.state, &pr.sessionID) == nil {
							partsByAgent[aid] = append(partsByAgent[aid], pr)
						}
					}
					tRows.Close()
				}
			}

			lastMsgBySession := make(map[int64]time.Time, len(sids))
			compactionBySess := make(map[int64]map[string]any)
			requestedEndBySess := make(map[int64]map[string]any)
			requestedEffortBySess := make(map[int64]map[string]any)
			takeoverOfBySess := make(map[int64]map[string]any)
			spawnedByAgora := make(map[int64]bool)
			requestedLevels := rt.requestedSessionLevels(r.Context(), sids)
			if len(sids) > 0 {
				if mRows, err := rt.deps.DB.Query(r.Context(), `
					SELECT author_session, MAX(created_at)
					FROM messages
					WHERE author_session = ANY($1::bigint[]) AND deleted_at IS NULL
					GROUP BY author_session
				`, sids); err == nil {
					for mRows.Next() {
						var sid int64
						var ts time.Time
						if mRows.Scan(&sid, &ts) == nil {
							lastMsgBySession[sid] = ts
						}
					}
					mRows.Close()
				}
				if aRows, err := rt.deps.DB.Query(r.Context(), `
					SELECT target_session_id, id, type, state, parameters, requested_at
					FROM actions
					WHERE target_session_id = ANY($1::bigint[])
					  AND finished_at IS NULL
					ORDER BY id DESC
				`, sids); err == nil {
					for aRows.Next() {
						var sid, aid int64
						var aType, aState string
						var pRaw []byte
						var reqAt time.Time
						if aRows.Scan(&sid, &aid, &aType, &aState, &pRaw, &reqAt) == nil {
							entry := map[string]any{
								"id":           aid,
								"state":        aState,
								"requested_at": reqAt.UTC().Format(time.RFC3339Nano),
							}
							switch aType {
							case "compact", "compacter":
								if _, exists := compactionBySess[sid]; !exists {
									compactionBySess[sid] = entry
								}
							case "end", "terminer":
								if _, exists := requestedEndBySess[sid]; !exists {
									requestedEndBySess[sid] = entry
								}
							case domain.ActionTypeSessionEffortSet, "effort":
								if _, exists := requestedEffortBySess[sid]; !exists {
									if len(pRaw) > 0 {
										var pMap map[string]any
										if json.Unmarshal(pRaw, &pMap) == nil {
											if lvl, ok := pMap["reasoning"].(string); ok && lvl != "" {
												entry["level"] = lvl
											} else if lvl, ok := pMap["level"].(string); ok && lvl != "" {
												entry["level"] = lvl
											} else if lvl, ok := pMap["effort"].(string); ok && lvl != "" {
												entry["level"] = lvl
											}
										}
									}
									requestedEffortBySess[sid] = entry
								}
							}
						}
					}
					aRows.Close()
				}
				if hRows, err := rt.deps.DB.Query(r.Context(), `
					SELECT h.successor_session_id, ps.id, ps.code, COALESCE(NULLIF(ps.role, ''), ps.code)
					FROM handoffs h
					JOIN sessions ps ON ps.id = h.session_id
					WHERE h.successor_session_id = ANY($1::bigint[])
					ORDER BY h.id DESC
				`, sids); err == nil {
					for hRows.Next() {
						var succID, prevID int64
						var prevCode, prevName string
						if hRows.Scan(&succID, &prevID, &prevCode, &prevName) == nil {
							spawnedByAgora[succID] = true
							if _, exists := takeoverOfBySess[succID]; !exists {
								takeoverOfBySess[succID] = map[string]any{
									"id":   prevID,
									"code": prevCode,
									"name": prevName,
								}
							}
						}
					}
					hRows.Close()
				}
				if spRows, err := rt.deps.DB.Query(r.Context(), `
					SELECT DISTINCT (result->>'session_id')::bigint
					FROM actions
					WHERE type IN ('agora/host.session.spawn', 'launch', 'spawn')
					  AND result IS NOT NULL
					  AND (result->>'session_id') ~ '^[0-9]+$'
					  AND (result->>'session_id')::bigint = ANY($1::bigint[])
				`, sids); err == nil {
					for spRows.Next() {
						var sid int64
						if spRows.Scan(&sid) == nil {
							spawnedByAgora[sid] = true
						}
					}
					spRows.Close()
				}
			}

			levelOverrides := rt.loadUserLevelOverridesByOwners(r.Context(), []int64{actor.UserID})[actor.UserID]
			for _, sr := range list {
				if sr.endedAt == nil {
					anyOpen = true
				}
				// Space filter: sessions outside the selected space are absent.
				if !domain.SpaceSetVisible(sessionSpaces[sr.id], contextMode) {
					continue
				}
				if sr.endedAt == nil {
					openCount++
				} else {
					endedCount++
				}
				openThreads := make([]map[string]any, 0)
				closedThreads := make([]map[string]any, 0)
				seenOpen := make(map[int64]struct{})
				seenClosed := make(map[int64]struct{})
				for _, pr := range partsByAgent[sr.agentID] {
					if pr.sessionID != nil && *pr.sessionID != sr.id {
						continue
					}
					entry := map[string]any{
						"id":            pr.threadID,
						"subject":       pr.subject,
						"participating": true,
						"by_session":    pr.sessionID != nil,
					}
					if pr.state == "open" {
						if _, dup := seenOpen[pr.threadID]; !dup {
							seenOpen[pr.threadID] = struct{}{}
							openThreads = append(openThreads, entry)
						}
					} else {
						if _, dup := seenClosed[pr.threadID]; !dup {
							seenClosed[pr.threadID] = struct{}{}
							entry["state"] = pr.state
							closedThreads = append(closedThreads, entry)
						}
					}
				}

				lastActAt := sr.lastSeenAt
				lastActSrc := "seen"
				if lastMsgAt, ok := lastMsgBySession[sr.id]; ok && lastMsgAt.After(lastActAt) {
					lastActAt = lastMsgAt
					lastActSrc = "message"
				} else if _, ok := lastMsgBySession[sr.id]; !ok && !sr.lastSeenAt.After(sr.startedAt) {
					lastActSrc = "start"
				}
				dName := sr.role
				if dName == "" {
					dName = sr.code
				}

				var presPtr *ports.SessionPresence
				if p, ok := presences[sr.id]; ok {
					cp := p
					presPtr = &cp
				}
				liveState := deriveSessionLiveStateFull(now, sessionLiveStateInput{
					EndedAt:         sr.endedAt,
					Deliverer:       sr.deliverer,
					HeartbeatAt:     sr.heartbeatAt,
					LastSeenAt:      &sr.lastSeenAt,
					Presence:        presPtr,
					DeliveryBlocked: derefStrPtr(sr.delivBlocked),
				})
				if liveState == "working" {
					liveState = "busy"
				}
				var effortObj any
				if sr.reasoning != nil && strings.TrimSpace(*sr.reasoning) != "" {
					effortObj = map[string]any{
						"level":  strings.TrimSpace(*sr.reasoning),
						"source": "requested",
					}
				}
				var inTurn *bool
				var lastPulseAt *time.Time
				var presVal, presNote any
				var presAt *time.Time
				if presPtr != nil {
					inTurn = presPtr.InTurn
					lastPulseAt = presPtr.LastPulseAt
					if presPtr.Presence != "" {
						presVal = presPtr.Presence
					}
					if presPtr.PresenceNote != "" {
						presNote = presPtr.PresenceNote
					}
					presAt = presPtr.PresenceAt
				}
				var handoffObj any
				if sr.handoffID != nil && sr.handoffState != nil {
					hMap := map[string]any{
						"id":       *sr.handoffID,
						"state":    *sr.handoffState,
						"has_note": sr.handoffHasNote != nil && *sr.handoffHasNote,
					}
					if sr.handoffTrigger != nil && *sr.handoffTrigger != "" {
						hMap["trigger"] = *sr.handoffTrigger
					}
					if sr.handoffReason != nil && *sr.handoffReason != "" {
						hMap["reason"] = *sr.handoffReason
					}
					handoffObj = hMap
				}
				isSpawned := spawnedByAgora[sr.id]
				endObj := map[string]any{
					"mode":   "agora_only",
					"reason": "process not wakeable: session closes in Agora only",
				}
				if isSpawned {
					endObj = map[string]any{
						"mode":   "process",
						"via":    "launch",
						"reason": "session spawned by Agora",
					}
				} else if sr.deliverer != nil && strings.TrimSpace(*sr.deliverer) != "" {
					endObj = map[string]any{
						"mode":   "agora_only",
						"reason": "process started outside Agora: session closes in Agora only",
					}
				}
				var reqEffortVal, reqEndVal, compReqVal, takeoverVal any
				if v, ok := requestedEffortBySess[sr.id]; ok {
					reqEffortVal = v
				}
				if v, ok := requestedEndBySess[sr.id]; ok {
					reqEndVal = v
				}
				if v, ok := compactionBySess[sr.id]; ok {
					compReqVal = v
				}
				if v, ok := takeoverOfBySess[sr.id]; ok {
					takeoverVal = v
				}

				sessionsOut = append(sessionsOut, map[string]any{
					"id":               sr.id,
					"code":             sr.code,
					"role":             nullableString(sr.role),
					"display_name":     dName,
					"agent":            sr.agent,
					"handle":           sr.handle,
					"machine":          sr.machine,
					"agent_type":       sr.agentType,
					"repo":             sr.repo,
					"spaces":           nonNilStrings(sessionSpaces[sr.id].Keys),
					"all_spaces":       sessionSpaces[sr.id].AllSpaces,
					"has_folder":       strings.TrimSpace(sr.cwd) != "",
					"tool":             sr.agentType,
					"waiting":          nil,
					"model":            sr.model,
					"effort":           effortObj,
					"level":            resolvedSessionLevelVal(sr.agentType, sr.model, effortStringFromVal(effortObj), levelOverrides),
					"requested_level":  nullableString(requestedLevels[sr.id]),
					"hot_effort":       supportsHotEffort(sr.instCaps, sr.caps),
					"requested_effort": reqEffortVal,
					"origin":           map[string]any{"agora": isSpawned},
					"threads": map[string]any{
						"open":   openThreads,
						"closed": closedThreads,
					},
					"no_open_thread": len(openThreads) == 0,
					"last_activity": map[string]any{
						"at":     lastActAt.UTC().Format(time.RFC3339Nano),
						"source": lastActSrc,
					},
					"last_seen_at":     sr.lastSeenAt.UTC().Format(time.RFC3339Nano),
					"last_pulse_at":    nullableTime(lastPulseAt),
					"waiting_until":    nil,
					"state":            liveState,
					"delivery_blocked": sr.delivBlocked,
					"started_at":       sr.startedAt.UTC().Format(time.RFC3339Nano),
					"ended_at":         nullableTime(sr.endedAt),
					"end_reason":       sr.endReason,
					"end":              endObj,
					"requested_end":    reqEndVal,
					"resume":           nil,
					"metrics": buildSessionMetricsView(now, SessionMetricsInput{
						Model:          sr.model,
						AgentType:      sr.agentType,
						ContextUsed:    sr.ctxUsed,
						ContextMax:     sr.ctxMax,
						Nature:         sr.mNature,
						State:          sr.mState,
						Reason:         sr.mReason,
						MeasuredAt:     sr.mMeasuredAt,
						MeasuredFor:    sr.mMeasuredFor,
						EndedAt:        sr.endedAt,
						InTurn:         inTurn,
						LastSeenAt:     &sr.lastSeenAt,
						DeclaredModels: lookupDeclaredModelsForSession(declaredModels, sr.machineID, sr.agentType),
					}),
					"compaction_requested":  compReqVal,
					"presence":              presVal,
					"presence_note":         presNote,
					"presence_at":           nullableTime(presAt),
					"handoff":               handoffObj,
					"takeover_of":           takeoverVal,
					"auto_handoff_excluded": sr.autoExcl,
				})
			}
		}
	}
	autoHandoff, _ := rt.buildAutoHandoffPayload(r.Context(), actor.UserID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions":         sessionsOut,
		"open":             openCount,
		"ended":            endedCount,
		"ended_since_days": 7,
		"active":           anyOpen, // any open session, whatever the filter
		"auto_handoff":     autoHandoff,
	})
}

func (rt *Router) loadUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) map[int64][]domain.UserLevelOverride {
	if rt.deps.Orchestration == nil || len(ownerUserIDs) == 0 {
		return nil
	}
	out, err := rt.deps.Orchestration.ListUserLevelOverridesByOwners(ctx, ownerUserIDs)
	if err != nil {
		return nil
	}
	return out
}

func effortStringFromVal(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case *string:
		if x != nil {
			return strings.TrimSpace(*x)
		}
	case map[string]any:
		if lvl, ok := x["level"].(string); ok {
			return strings.TrimSpace(lvl)
		}
	}
	return ""
}

func parseActionLaunchLevel(paramsRaw []byte) string {
	if len(paramsRaw) == 0 {
		return ""
	}
	var params struct {
		Level string `json:"level"`
		Rank  int    `json:"rank"`
	}
	if json.Unmarshal(paramsRaw, &params) != nil {
		return ""
	}
	if rank, ref := domain.ParseLevel(params.Level); ref == nil && rank > 0 {
		return domain.LevelRoles[domain.LevelOfRank(rank)]
	}
	if params.Rank > 0 {
		return domain.LevelRoles[domain.LevelOfRank(params.Rank)]
	}
	return ""
}

func (rt *Router) requestedSessionLevels(ctx context.Context, sessionIDs []int64) map[int64]string {
	out := make(map[int64]string)
	if rt.deps.DB == nil || len(sessionIDs) == 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT (a.result->>'session_id')::bigint, a.parameters
		FROM actions a
		WHERE a.type IN ('agora/host.session.spawn', 'spawn')
		  AND a.result IS NOT NULL
		  AND (a.result->>'session_id') ~ '^[0-9]+$'
		  AND (a.result->>'session_id')::bigint = ANY($1::bigint[])
		ORDER BY a.id DESC
	`, sessionIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID int64
		var params []byte
		if rows.Scan(&sessionID, &params) == nil {
			if _, exists := out[sessionID]; !exists {
				out[sessionID] = parseActionLaunchLevel(params)
			}
		}
	}
	return out
}

func resolvedSessionLevelVal(tool string, model *string, effort string, overrides []domain.UserLevelOverride) any {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil
	}
	if lvl := domain.ResolveSessionLevel(tool, *model, effort, overrides); lvl != "" {
		return lvl
	}
	return nil
}

func (rt *Router) handleUIUsageParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	win := domain.ParseUsageWindow(strings.TrimSpace(r.URL.Query().Get("window")))
	// Whole minutes, the current one included: the window's bars end now.
	since := now.Truncate(time.Minute).Add(time.Minute - win.Span)

	type usageAgg struct {
		sessions int
		tokens   int64
		requests int64
	}
	type usageSessRow struct {
		id          int64
		role        string
		agent       string
		agentType   string
		machine     string
		repo        string
		adapter     string
		model       *string
		reasoning   *string
		startedAt   time.Time
		endedAt     *time.Time
		contextUsed *int
		contextMax  *int
		inTok       int64
		outTok      int64
		crTok       int64
		cwTok       int64
		requests    int64
	}
	type launchInfo struct {
		launcher string
		threadID *int64
		level    string
	}

	sessionsOut := make([]map[string]any, 0)
	engines := make(map[string]int64)
	repoAgg := make(map[string]*usageAgg)
	threadAgg := make(map[int64]*usageAgg)
	launcherAgg := make(map[string]*usageAgg)
	modelInputs := make([]domain.UsageSessionModelInput, 0)
	repoSlots := make(map[string]int)
	threadSubjects := make(map[int64]string)

	var (
		openCount                int
		sumTokens, sumIn, sumOut int64
		sumCR, sumCW, sumReq     int64
	)
	samples := make(map[int64][]domain.UsageMinuteSample)
	var measuredSince *time.Time

	if rt.deps.DB != nil {
		// Load repository color slots for this owner (read-only).
		if rcRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT repo, slot FROM repo_colors WHERE owner_user_id = $1
		`, actor.UserID); err == nil {
			for rcRows.Next() {
				var rName string
				var slot int
				if rcRows.Scan(&rName, &slot) == nil {
					repoSlots[rName] = slot
				}
			}
			rcRows.Close()
		}

		var rawList []usageSessRow
		sessionIDs := make([]int64, 0)
		if rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT s.id, COALESCE(s.role, ''), a.name, a.agent_type, m.name,
			       COALESCE(NULLIF(a.repo, ''), '?'),
			       COALESCE(NULLIF(s.adapter, ''), a.agent_type),
			       s.model, s.reasoning, s.started_at, s.ended_at,
			       sm.context_used, sm.context_max,
			       COALESCE(SUM(am.input_tokens), 0),
			       COALESCE(SUM(am.output_tokens), 0),
			       COALESCE(SUM(am.cache_read_tokens), 0),
			       COALESCE(SUM(am.cache_write_tokens), 0),
			       COALESCE(SUM(am.requests), 0)
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			LEFT JOIN activity_minutes am ON am.session_id = s.id AND am.minute >= $2
			WHERE m.owner_user_id = $1
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND (s.ended_at IS NULL OR am.session_id IS NOT NULL)
			GROUP BY s.id, a.id, m.id, sm.context_used, sm.context_max
		`, actor.UserID, since); err == nil {
			for rows.Next() {
				var r usageSessRow
				if rows.Scan(
					&r.id, &r.role, &r.agent, &r.agentType, &r.machine, &r.repo, &r.adapter,
					&r.model, &r.reasoning, &r.startedAt, &r.endedAt,
					&r.contextUsed, &r.contextMax,
					&r.inTok, &r.outTok, &r.crTok, &r.cwTok, &r.requests,
				) == nil {
					rawList = append(rawList, r)
					sessionIDs = append(sessionIDs, r.id)
				}
			}
			rows.Close()
		}

		// Load spawn actions scoped strictly to the owner's sessions in the
		// requested window so historical actions of other users are never scanned.
		launches := make(map[int64]launchInfo)
		tidSet := make(map[int64]struct{})
		if len(sessionIDs) > 0 {
			if lRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT result, requester_handle, origin_thread_id, parameters
				FROM actions
				WHERE type IN ('agora/host.session.spawn', 'spawn')
				  AND result IS NOT NULL
				  AND (result->>'session_id') ~ '^[0-9]+$'
				  AND (result->>'session_id')::bigint = ANY($1::bigint[])
			`, sessionIDs); err == nil {
				for lRows.Next() {
					var resRaw []byte
					var reqHandle string
					var originTID *int64
					var paramsRaw []byte
					if lRows.Scan(&resRaw, &reqHandle, &originTID, &paramsRaw) == nil {
						var res struct {
							SessionID int64 `json:"session_id"`
						}
						if json.Unmarshal(resRaw, &res) == nil && res.SessionID > 0 {
							launcher := reqHandle
							if idx := strings.IndexByte(launcher, '@'); idx > 0 {
								launcher = launcher[:idx]
							}
							if launcher == "" {
								launcher = "?"
							}
							launches[res.SessionID] = launchInfo{
								launcher: launcher,
								threadID: originTID,
								level:    parseActionLaunchLevel(paramsRaw),
							}
							if originTID != nil && *originTID > 0 {
								tidSet[*originTID] = struct{}{}
							}
						}
					}
				}
				lRows.Close()
			}
		}

		if len(tidSet) > 0 {
			tids := make([]int64, 0, len(tidSet))
			for tid := range tidSet {
				tids = append(tids, tid)
			}
			if tRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT id, subject FROM threads WHERE id = ANY($1::bigint[])
			`, tids); err == nil {
				for tRows.Next() {
					var tid int64
					var subj string
					if tRows.Scan(&tid, &subj) == nil {
						threadSubjects[tid] = subj
					}
				}
				tRows.Close()
			}
		}

		samples, measuredSince = rt.loadUsageSamples(r.Context(), sessionIDs, since, win)
		sessionSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sessionIDs)
		levelOverrides := rt.loadUserLevelOverridesByOwners(r.Context(), []int64{actor.UserID})[actor.UserID]
		// Space filter: sessions outside the selected space are absent from the rows and
		// from every figure computed from them.
		if contextMode != domain.SpaceKeyAll {
			kept := rawList[:0]
			for _, row := range rawList {
				if domain.SpaceSetVisible(sessionSpaces[row.id], contextMode) {
					kept = append(kept, row)
				}
			}
			rawList = kept
		}

		// Sort open sessions first, then by descending token consumption.
		sort.Slice(rawList, func(i, j int) bool {
			openI := rawList[i].endedAt == nil
			openJ := rawList[j].endedAt == nil
			if openI != openJ {
				return openI
			}
			tokI := rawList[i].inTok + rawList[i].outTok + rawList[i].crTok + rawList[i].cwTok
			tokJ := rawList[j].inTok + rawList[j].outTok + rawList[j].crTok + rawList[j].cwTok
			if tokI != tokJ {
				return tokI > tokJ
			}
			return rawList[i].id < rawList[j].id
		})

		addAgg := func(m map[string]*usageAgg, key string, tok, req int64) {
			a, ok := m[key]
			if !ok {
				a = &usageAgg{}
				m[key] = a
			}
			a.sessions++
			a.tokens += tok
			a.requests += req
		}

		for _, r := range rawList {
			isOpen := r.endedAt == nil
			if isOpen {
				openCount++
			}
			tok := r.inTok + r.outTok + r.crTok + r.cwTok
			eng := engineFromAgentType(r.adapter)
			sumTokens += tok
			sumIn += r.inTok
			sumOut += r.outTok
			sumCR += r.crTok
			sumCW += r.cwTok
			sumReq += r.requests
			engines[eng] += tok

			var launcherVal any
			var threadIDVal any
			var threadSubjVal any
			if li, ok := launches[r.id]; ok {
				if li.launcher != "" {
					launcherVal = li.launcher
					addAgg(launcherAgg, li.launcher, tok, r.requests)
				}
				if li.threadID != nil && *li.threadID > 0 {
					tid := *li.threadID
					threadIDVal = tid
					if subj, ok := threadSubjects[tid]; ok && subj != "" {
						threadSubjVal = subj
					}
					ta, ok := threadAgg[tid]
					if !ok {
						ta = &usageAgg{}
						threadAgg[tid] = ta
					}
					ta.sessions++
					ta.tokens += tok
					ta.requests += r.requests
				}
			}

			addAgg(repoAgg, r.repo, tok, r.requests)
			modelStr := ""
			if r.model != nil {
				modelStr = strings.TrimSpace(*r.model)
			}
			rawReasoning := effortStringFromVal(r.reasoning)
			sessReasoning := domain.EffectiveMinuteReasoning("", rawReasoning, modelStr)
			sessSlices := domain.BuildSessionReasoningSlices(samples[r.id], rawReasoning, modelStr)
			sessBars := domain.MergeUsageBars(samples[r.id])
			modelInputs = append(modelInputs, domain.UsageSessionModelInput{
				Model:            modelStr,
				SessionReasoning: rawReasoning,
				Slices:           sessSlices,
				TotalTokens:      tok,
				TotalRequests:    r.requests,
			})

			var levelVal any
			if li, ok := launches[r.id]; ok && li.level != "" {
				levelVal = li.level
			} else {
				levelVal = resolvedSessionLevelVal(r.adapter, r.model, rawReasoning, levelOverrides)
			}

			sessionsOut = append(sessionsOut, map[string]any{
				"id":             r.id,
				"role":           nullableString(r.role),
				"agent":          r.agent,
				"machine":        r.machine,
				"repository":     r.repo,
				"spaces":         nonNilStrings(sessionSpaces[r.id].Keys),
				"all_spaces":     sessionSpaces[r.id].AllSpaces,
				"model":          r.model,
				"reasoning":      nullableString(sessReasoning),
				"by_reasoning":   sessSlices,
				"level":          levelVal,
				"engine":         eng,
				"provider":       usageProvider(r.agentType, r.adapter),
				"launcher":       launcherVal,
				"thread_id":      threadIDVal,
				"thread_subject": threadSubjVal,
				"tokens":         tok,
				"input":          r.inTok,
				"output":         r.outTok,
				"cache_read":     r.crTok,
				"cache_write":    r.cwTok,
				"context_used":   r.contextUsed,
				"context_max":    r.contextMax,
				"requests":       r.requests,
				"open":           isOpen,
				"started_at":     r.startedAt.UTC().Format(time.RFC3339Nano),
				"ended_at":       nullableTime(r.endedAt),
				"bars":           sessBars,
			})
		}
	}

	const maxUsageGroups = 12
	buildNamedGroups := func(src map[string]*usageAgg, withRepoColor bool) []map[string]any {
		type kv struct {
			name string
			agg  *usageAgg
		}
		list := make([]kv, 0, len(src))
		for k, v := range src {
			list = append(list, kv{name: k, agg: v})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].agg.tokens != list[j].agg.tokens {
				return list[i].agg.tokens > list[j].agg.tokens
			}
			return list[i].name < list[j].name
		})
		if len(list) > maxUsageGroups {
			list = list[:maxUsageGroups]
		}
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			var colorVal any
			if withRepoColor {
				if slot, ok := repoSlots[item.name]; ok {
					colorVal = slot
				}
			}
			out = append(out, map[string]any{
				"name":     item.name,
				"sessions": item.agg.sessions,
				"tokens":   item.agg.tokens,
				"requests": item.agg.requests,
				"color":    colorVal,
			})
		}
		return out
	}

	type tidKV struct {
		id  int64
		agg *usageAgg
	}
	tidList := make([]tidKV, 0, len(threadAgg))
	for tid, v := range threadAgg {
		tidList = append(tidList, tidKV{id: tid, agg: v})
	}
	sort.Slice(tidList, func(i, j int) bool {
		if tidList[i].agg.tokens != tidList[j].agg.tokens {
			return tidList[i].agg.tokens > tidList[j].agg.tokens
		}
		return tidList[i].id < tidList[j].id
	})
	if len(tidList) > maxUsageGroups {
		tidList = tidList[:maxUsageGroups]
	}
	threadsOut := make([]map[string]any, 0, len(tidList))
	for _, item := range tidList {
		subj := threadSubjects[item.id]
		if subj == "" {
			subj = fmt.Sprintf("thread %d", item.id)
		}
		threadsOut = append(threadsOut, map[string]any{
			"id":       item.id,
			"subject":  subj,
			"sessions": item.agg.sessions,
			"tokens":   item.agg.tokens,
			"requests": item.agg.requests,
			"color":    nil,
		})
	}

	modelBreakdown := domain.BuildModelReasoningBreakdown(modelInputs, maxUsageGroups)
	modelsOut := make([]map[string]any, 0, len(modelBreakdown))
	for _, mb := range modelBreakdown {
		modelsOut = append(modelsOut, map[string]any{
			"name":      mb.Name,
			"reasoning": nullableString(mb.Reasoning),
			"sessions":  mb.Sessions,
			"tokens":    mb.Tokens,
			"requests":  mb.Requests,
			"color":     nil,
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"totals": map[string]any{
			"sessions":    len(sessionsOut),
			"open":        openCount,
			"tokens":      sumTokens,
			"requests":    sumReq,
			"engines":     engines,
			"input":       sumIn,
			"output":      sumOut,
			"cache_read":  sumCR,
			"cache_write": sumCW,
		},
		"sessions":     sessionsOut,
		"repositories": buildNamedGroups(repoAgg, true),
		"threads":      threadsOut,
		"models":       modelsOut,
		"launchers":    buildNamedGroups(launcherAgg, false),
		"now":          now.Format(time.RFC3339Nano),
		"window":       win.Name,
		"since":        since.Format(time.RFC3339Nano),
		// The grid of every session's `bars`, and the oldest minute still kept: before it
		// nothing is known, which is not the same as nothing used.
		"step_s":         int(win.Step.Seconds()),
		"bar_count":      win.Bars(),
		"measured_since": formatTimePtr(measuredSince),
	})
}

// usageProvider names whose plan a session draws on ("" when unknown).
func usageProvider(agentType, adapter string) string {
	if p := domain.ProviderOfTool(agentType); p != "" {
		return p
	}
	return domain.ProviderOfTool(adapter)
}

// loadUsageSamples sums each session's tokens and requests per (bar, reasoning)
// bucket of the window's chart. It also returns the oldest minute still kept,
// for any session.
func (rt *Router) loadUsageSamples(ctx context.Context, sessionIDs []int64, since time.Time, win domain.UsageWindow) (map[int64][]domain.UsageMinuteSample, *time.Time) {
	samples := make(map[int64][]domain.UsageMinuteSample)
	var oldest *time.Time
	if err := rt.deps.DB.QueryRow(ctx, `SELECT min(minute) FROM activity_minutes`).Scan(&oldest); err != nil {
		oldest = nil
	}
	if len(sessionIDs) == 0 {
		return samples, oldest
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT session_id, LEAST(FLOOR(EXTRACT(EPOCH FROM minute - $2) / $3)::bigint, $4) AS bar,
		       COALESCE(reasoning, ''),
		       SUM(input_tokens)::bigint, SUM(output_tokens)::bigint,
		       SUM(cache_read_tokens)::bigint, SUM(cache_write_tokens)::bigint,
		       SUM(requests)::bigint
		FROM activity_minutes
		WHERE minute >= $2 AND session_id = ANY($1::bigint[])
		GROUP BY session_id, bar, COALESCE(reasoning, '')
		HAVING SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) > 0
		    OR SUM(requests) > 0
		ORDER BY session_id, bar, COALESCE(reasoning, '')
	`, sessionIDs, since, win.Step.Seconds(), int64(win.Bars()-1))
	if err != nil {
		return samples, oldest
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s domain.UsageMinuteSample
		if rows.Scan(&id, &s.Bar, &s.Reasoning, &s.Input, &s.Output, &s.CacheRead, &s.CacheWrite, &s.Requests) == nil {
			samples[id] = append(samples[id], s)
		}
	}
	return samples, oldest
}

func (rt *Router) handleUICandidatesParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var threadID int64
	if raw := r.PathValue("thread_id"); raw != "" {
		threadID, err = parsePositiveID(raw, "thread_id")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	sessionsOut := make([]map[string]any, 0)
	agentsOut := make([]map[string]any, 0)
	sessionIDs := make([]int64, 0)
	now := rt.deps.Clock.Now().UTC()
	if rt.deps.DB != nil {
		// Open sessions not already participating in threadID (when specified).
		sRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT s.id, s.code, COALESCE(s.role, ''), a.name, m.name, a.agent_type,
			       COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       s.model,
			       COALESCE(sd.deliverer, s.deliverer),
			       COALESCE(sd.heartbeat_at, s.deliverer_at)
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_deliverers sd ON sd.session_id = s.id
			WHERE s.ended_at IS NULL AND m.owner_user_id = $1
			  AND ($2::bigint = 0 OR NOT EXISTS (
			    SELECT 1 FROM thread_participants tp WHERE tp.thread_id = $2 AND tp.session_id = s.id
			  ))
			ORDER BY s.id ASC
		`, actor.UserID, threadID)
		if err == nil {
			defer sRows.Close()
			for sRows.Next() {
				var sid int64
				var code, role, name, mach, aType, repo string
				var model, deliverer *string
				var heartbeatAt *time.Time
				if err := sRows.Scan(&sid, &code, &role, &name, &mach, &aType, &repo, &model, &deliverer, &heartbeatAt); err == nil {
					handle := name + "@" + mach
					dName := role
					if dName == "" {
						dName = code
					}
					addr := handle
					if role != "" {
						addr = handle + " « " + role + " »"
					}
					var warningVal any
					if deliverer == nil || strings.TrimSpace(*deliverer) == "" || heartbeatAt == nil || now.Sub(*heartbeatAt) > 90*time.Second {
						warningVal = "Session has no active push deliverer."
					}
					sessionIDs = append(sessionIDs, sid)
					sessionsOut = append(sessionsOut, map[string]any{
						"ref":          handle + "#" + code,
						"handle":       handle,
						"name":         name,
						"machine":      mach,
						"agent_type":   aType,
						"repo":         repo,
						"session_id":   sid,
						"session_code": code,
						"session_role": nullableString(role),
						"display_name": dName,
						"address":      addr,
						"model":        model,
						"warning":      warningVal,
					})
				}
			}
		}
		if len(sessionIDs) > 0 {
			sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sessionIDs)
			for _, item := range sessionsOut {
				sid, _ := item["session_id"].(int64)
				setItemSpaces(item, sessSpaces[sid])
			}
		}

		// Non-human agents without open sessions.
		var spawnableByMachine map[int64][]domain.Installation
		if rt.deps.Orchestration != nil {
			var sErr error
			spawnableByMachine, sErr = rt.deps.Orchestration.SpawnableInstallationsByOwner(r.Context(), actor.UserID)
			if sErr != nil && rt.deps.Logger != nil {
				rt.deps.Logger.ErrorContext(r.Context(), "load spawnable installations for candidates failed", "error", sErr, "user_id", actor.UserID)
			}
		}
		aRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT a.name, m.id, m.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'), a.last_seen_at
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE m.owner_user_id = $1
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.agent_id = a.id AND s.ended_at IS NULL)
			  AND ($2::bigint = 0 OR NOT EXISTS (
			    SELECT 1 FROM thread_participants tp WHERE tp.thread_id = $2 AND tp.agent_id = a.id
			  ))
			ORDER BY a.id ASC
		`, actor.UserID, threadID)
		if err != nil {
			if rt.deps.Logger != nil {
				rt.deps.Logger.ErrorContext(r.Context(), "load candidate agents failed", "error", err, "user_id", actor.UserID, "thread_id", threadID)
			}
		} else {
			defer aRows.Close()
			for aRows.Next() {
				var name, mach, aType, repo string
				var machID int64
				var lastSeen time.Time
				if err := aRows.Scan(&name, &machID, &mach, &aType, &repo, &lastSeen); err == nil {
					handle := name + "@" + mach
					canSpawn := app.CanSpawnToolOnMachine(aType, spawnableByMachine[machID])
					var unavailableVal any
					if !canSpawn {
						unavailableVal = "No open session and cannot be spawned on this host."
					}
					agentsOut = append(agentsOut, map[string]any{
						"ref":          handle,
						"handle":       handle,
						"name":         name,
						"machine":      mach,
						"agent_type":   aType,
						"repo":         repo,
						"session_id":   nil,
						"address":      handle,
						"last_seen_at": lastSeen.UTC().Format(time.RFC3339Nano),
						"warning":      nil,
						"unavailable":  unavailableVal,
					})
				}
			}
		}
		if len(agentsOut) > 0 {
			idx := rt.loadProjectIndex(r.Context(), actor.UserID)
			for _, item := range agentsOut {
				var set domain.SpaceSet
				if repo, _ := item["repo"].(string); repo != "" && repo != "aucun" {
					if p, ok := idx.Resolve(domain.SessionProjectInput{AgentRepo: repo}); ok {
						set = domain.SpaceSet{
							Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
							AllSpaces: p.AllSpaces,
						}
					}
				}
				setItemSpaces(item, set)
			}
		}
	}
	payload := map[string]any{
		"sessions": keepContextItems(sessionsOut, contextMode),
		"agents":   keepContextItems(agentsOut, contextMode),
	}
	if threadID > 0 {
		payload["thread_id"] = threadID
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleActivityParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	byMachine := make(map[string][]map[string]any)
	machOrder := make([]string, 0)

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT m.name, COALESCE(m.owner_user_id, 0), s.id, s.code, COALESCE(s.role, ''), a.name, a.agent_type,
			       COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       s.capabilities,
			       sm.tokens_input, sm.tokens_output, sm.tokens_cache_read, sm.tokens_cache_write,
			       sm.tokens_request_count, sm.tokens_at
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN session_metrics sm ON sm.session_id = s.id
			WHERE s.ended_at IS NULL
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND (
			    $1::boolean
			    OR m.owner_user_id = $2
			    OR EXISTS (
			      SELECT 1
			      FROM thread_participants tp
			      JOIN threads t ON t.id = tp.thread_id
			      WHERE tp.session_id = s.id
			        AND t.state = 'open'
			        AND (
			          t.owner_user_id = $2
			          OR EXISTS (
			            SELECT 1
			            FROM team_members tm
			            JOIN teams team ON team.id = tm.team_id
			            LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			            WHERE tm.team_id = t.team_id
			              AND tm.user_id = $2
			              AND COALESCE(mb.role, 'member') <> 'guest'
			          )
			        )
			    )
			  )
			  AND ($3 = '' OR m.name = $3)
			ORDER BY m.name ASC, s.id ASC
		`, actor.PlatformAdmin, actor.UserID, machineFilter)
		if err == nil {
			type actRow struct {
				mach        string
				ownerUserID int64
				sid         int64
				code        string
				role        string
				agent       string
				tool        string
				repo        string
				caps        []byte
				tokIn       *int64
				tokOut      *int64
				tokCR       *int64
				tokCW       *int64
				tokReq      *int
				tokAt       *time.Time
			}
			var list []actRow
			var sids []int64
			for rows.Next() {
				var ar actRow
				if err := rows.Scan(
					&ar.mach, &ar.ownerUserID, &ar.sid, &ar.code, &ar.role, &ar.agent, &ar.tool, &ar.repo,
					&ar.caps,
					&ar.tokIn, &ar.tokOut, &ar.tokCR, &ar.tokCW, &ar.tokReq, &ar.tokAt,
				); err == nil {
					list = append(list, ar)
					sids = append(sids, ar.sid)
				}
			}
			rows.Close()

			lastMsgBySession := make(map[int64]time.Time, len(sids))
			if len(sids) > 0 {
				if mRows, mErr := rt.deps.DB.Query(r.Context(), `
					SELECT m.author_session, MAX(m.created_at)
					FROM messages m
					JOIN threads t ON t.id = m.thread_id
					WHERE m.author_session = ANY($1::bigint[])
					  AND m.deleted_at IS NULL
					  AND (
					    $2::boolean
					    OR t.owner_user_id = $3
					    OR EXISTS (
					      SELECT 1
					      FROM team_members tm
					      JOIN teams team ON team.id = tm.team_id
					      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					      WHERE tm.team_id = t.team_id
					        AND tm.user_id = $3
					        AND COALESCE(mb.role, 'member') <> 'guest'
					    )
					  )
					GROUP BY m.author_session
				`, sids, actor.PlatformAdmin, actor.UserID); mErr == nil {
					for mRows.Next() {
						var sid int64
						var ts time.Time
						if mRows.Scan(&sid, &ts) == nil {
							lastMsgBySession[sid] = ts
						}
					}
					mRows.Close()
				}
			}

			var presences map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil && len(sids) > 0 {
				presences = rt.deps.Orchestration.GetSessionPresences(r.Context(), sids)
			}

			type hourSum struct {
				workSec int
				inTok   int64
				outTok  int64
				crTok   int64
				cwTok   int64
				reqs    int
			}
			hourMap := make(map[int64]hourSum)
			if len(sids) > 0 {
				since := now.Add(-time.Hour).Truncate(time.Minute)
				if hRows, hErr := rt.deps.DB.Query(r.Context(), `
					SELECT session_id,
					       COALESCE(SUM(working_seconds), 0),
					       COALESCE(SUM(input_tokens), 0),
					       COALESCE(SUM(output_tokens), 0),
					       COALESCE(SUM(cache_read_tokens), 0),
					       COALESCE(SUM(cache_write_tokens), 0),
					       COALESCE(SUM(requests), 0)
					FROM activity_minutes
					WHERE session_id = ANY($1::bigint[]) AND minute >= $2
					GROUP BY session_id
				`, sids, since); hErr == nil {
					for hRows.Next() {
						var sid int64
						var hs hourSum
						if hRows.Scan(&sid, &hs.workSec, &hs.inTok, &hs.outTok, &hs.crTok, &hs.cwTok, &hs.reqs) == nil {
							hourMap[sid] = hs
						}
					}
					hRows.Close()
				}
			}

			sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sids)

			for _, ar := range list {
				// Space filter: sessions outside the selected space are absent.
				if !domain.SpaceSetVisible(sessSpaces[ar.sid], contextMode) {
					continue
				}
				isOwned := ar.ownerUserID == actor.UserID
				machKey := ar.mach
				repoVal := ar.repo
				if !isOwned {
					machKey = ""
					repoVal = ""
				}
				if _, ok := byMachine[machKey]; !ok {
					machOrder = append(machOrder, machKey)
				}
				var presPtr *ports.SessionPresence
				if p, ok := presences[ar.sid]; ok {
					cp := p
					presPtr = &cp
				}
				actObj, inTurn := buildSessionActivityView(now, nil, presPtr, ar.caps)

				var tokensObj any
				if isOwned && ar.tokAt != nil {
					tm := map[string]any{
						"input":       ar.tokIn,
						"output":      ar.tokOut,
						"cache_read":  ar.tokCR,
						"cache_write": ar.tokCW,
						"at":          ar.tokAt.UTC().Format(time.RFC3339Nano),
					}
					if ar.tokReq != nil {
						tm["requests"] = *ar.tokReq
					}
					tokensObj = tm
				}

				var lastHourObj any
				if isOwned {
					if hs, ok := hourMap[ar.sid]; ok {
						lastHourObj = map[string]any{
							"working_seconds": hs.workSec,
							"working_s":       hs.workSec,
							"input":           hs.inTok,
							"output":          hs.outTok,
							"cache_read":      hs.crTok,
							"cache_write":     hs.cwTok,
							"requests":        hs.reqs,
						}
					}
				}

				var lastMsgPtr *time.Time
				if ts, ok := lastMsgBySession[ar.sid]; ok {
					t := ts
					lastMsgPtr = &t
				}

				entry := map[string]any{
					"id":              ar.sid,
					"code":            ar.code,
					"role":            nullableString(ar.role),
					"agent":           ar.agent,
					"tool":            ar.tool,
					"repo":            repoVal,
					"spaces":          nonNilStrings(sessSpaces[ar.sid].Keys),
					"all_spaces":      sessSpaces[ar.sid].AllSpaces,
					"activity":        actObj,
					"tokens":          tokensObj,
					"in_turn":         inTurn,
					"last_message_at": nullableTime(lastMsgPtr),
					"last_hour":       lastHourObj,
				}
				if isOwned {
					whyNot := make(map[string]string)
					if r := extractCapabilityMissingReason(ar.caps, "agora/session.activity.read"); r != "" {
						whyNot["activity"] = r
					}
					if r := extractCapabilityMissingReason(ar.caps, "agora/session.tokens.read"); r != "" {
						whyNot["tokens"] = r
					}
					if len(whyNot) > 0 {
						entry["why_not"] = whyNot
					}
				}
				byMachine[machKey] = append(byMachine[machKey], entry)
			}
		}
	}
	machinesOut := make([]map[string]any, 0, len(machOrder))
	for _, mach := range machOrder {
		machinesOut = append(machinesOut, map[string]any{
			"machine":  mach,
			"sessions": byMachine[mach],
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"now":             now.Format(time.RFC3339Nano),
		"machines":        machinesOut,
		"working_threads": rt.visibleWorkingThreadsJSON(r.Context(), actor),
	})
}

func (rt *Router) handleActivityHistoryParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	sinceMin := 480
	rawSince := strings.TrimSpace(r.URL.Query().Get("since"))
	if rawSince == "" {
		rawSince = strings.TrimSpace(r.URL.Query().Get("depuis"))
	}
	if rawSince != "" {
		v, err := strconv.Atoi(rawSince)
		if err != nil || v < 1 || v > 7*24*60 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'since' query parameter.",
				"Provide an integer between 1 and 10080 minutes.",
				apiv3.FieldProblem{Name: "since", Problem: "must be between 1 and 10080"},
			))
			return
		}
		sinceMin = v
	}

	stepMin := 5
	rawStep := strings.TrimSpace(r.URL.Query().Get("step"))
	if rawStep == "" {
		rawStep = strings.TrimSpace(r.URL.Query().Get("pas"))
	}
	if rawStep != "" {
		v, err := strconv.Atoi(rawStep)
		if err != nil || v < 1 || v > 60 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'step' query parameter.",
				"Provide an integer between 1 and 60 minutes.",
				apiv3.FieldProblem{Name: "step", Problem: "must be between 1 and 60"},
			))
			return
		}
		stepMin = v
	}

	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	start := now.Add(-time.Duration(sinceMin) * time.Minute)
	baseStart := start.Truncate(time.Minute)
	startStr := baseStart.Format("2006-01-02T15:04Z")

	sessionsOut := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		type sliceAcc struct {
			workingSec int
			inTok      int64
			outTok     int64
			crTok      int64
			cwTok      int64
			requests   int
		}
		type sessAcc struct {
			id      int64
			code    string
			role    string
			agent   string
			tool    string
			machine string
			ended   bool
			slices  map[int]*sliceAcc
		}

		bySess := make(map[int64]*sessAcc)
		sessOrder := make([]int64, 0)

		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT am.session_id, am.minute,
			       am.working_seconds, am.input_tokens, am.output_tokens,
			       am.cache_read_tokens, am.cache_write_tokens, am.requests,
			       s.code, COALESCE(s.role, ''), s.ended_at IS NOT NULL,
			       a.name, a.agent_type, m.name
			FROM activity_minutes am
			JOIN sessions s ON s.id = am.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE am.minute >= $1
			  AND am.minute < $2
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND ($3::bigint = 0 OR m.owner_user_id = $3)
			  AND ($4::text = '' OR m.name = $4)
			ORDER BY m.name ASC, a.name ASC, am.session_id ASC, am.minute ASC
		`, baseStart, now, actor.UserID, machineFilter)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query activity history: %w", err))
			return
		}
		defer rows.Close()

		for rows.Next() {
			var (
				sid                              int64
				minTS                            time.Time
				workSec, reqs                    int
				inTok, outTok, crTok, cwTok      int64
				code, role, agent, tool, machine string
				ended                            bool
			)
			if err := rows.Scan(
				&sid, &minTS,
				&workSec, &inTok, &outTok, &crTok, &cwTok, &reqs,
				&code, &role, &ended,
				&agent, &tool, &machine,
			); err != nil {
				continue
			}
			t := minTS.UTC()
			if t.Before(baseStart) || !t.Before(now) {
				continue
			}
			idx := int(t.Sub(baseStart).Minutes()) / stepMin
			if idx < 0 {
				continue
			}
			sa, ok := bySess[sid]
			if !ok {
				sa = &sessAcc{
					id:      sid,
					code:    code,
					role:    role,
					agent:   agent,
					tool:    tool,
					machine: machine,
					ended:   ended,
					slices:  make(map[int]*sliceAcc),
				}
				bySess[sid] = sa
				sessOrder = append(sessOrder, sid)
			}
			sl, ok := sa.slices[idx]
			if !ok {
				sl = &sliceAcc{}
				sa.slices[idx] = sl
			}
			sl.workingSec += workSec
			sl.inTok += inTok
			sl.outTok += outTok
			sl.crTok += crTok
			sl.cwTok += cwTok
			sl.requests += reqs
		}

		// The Work / Personal filter: the other context's sessions are absent, so what is
		// summed from this read counts the chosen context only.
		if contextMode != domain.SpaceKeyAll {
			sessionSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sessOrder)
			kept := make([]int64, 0, len(sessOrder))
			for _, sid := range sessOrder {
				if domain.SpaceSetVisible(sessionSpaces[sid], contextMode) {
					kept = append(kept, sid)
				}
			}
			sessOrder = kept
		}

		for _, sid := range sessOrder {
			sa := bySess[sid]
			idxs := make([]int, 0, len(sa.slices))
			for idx := range sa.slices {
				idxs = append(idxs, idx)
			}
			sort.Ints(idxs)
			slicesOut := make([]map[string]any, 0, len(idxs))
			for _, idx := range idxs {
				sl := sa.slices[idx]
				sliceStart := baseStart.Add(time.Duration(idx*stepMin) * time.Minute).Format("2006-01-02T15:04Z")
				slicesOut = append(slicesOut, map[string]any{
					"start":           sliceStart,
					"working_seconds": sl.workingSec,
					"input":           sl.inTok,
					"output":          sl.outTok,
					"cache_read":      sl.crTok,
					"cache_write":     sl.cwTok,
					"requests":        sl.requests,
				})
			}
			sessionsOut = append(sessionsOut, map[string]any{
				"id":      sa.id,
				"code":    sa.code,
				"role":    nullableString(sa.role),
				"agent":   sa.agent,
				"tool":    sa.tool,
				"machine": sa.machine,
				"ended":   sa.ended,
				"slices":  slicesOut,
			})
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"now":      now.Format(time.RFC3339Nano),
		"start":    startStr,
		"step_min": stepMin,
		"sessions": sessionsOut,
	})
}

func normalizeInventoryKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "outil", "tool":
		return "tool"
	case "racine", "root":
		return "root"
	case "compte", "tool_account":
		return "tool_account"
	case "depot", "repository":
		return "repository"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	case "repository_zdr":
		return "repository_zdr"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func normalizeInventoryState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "absent":
		return "absent"
	default:
		return "detected"
	}
}

func normalizeQuotaReliability(rel string) string {
	switch strings.ToLower(strings.TrimSpace(rel)) {
	case "officiel", "official":
		return "official"
	case "observe", "observed":
		return "observed"
	case "suppose", "assumed":
		return "assumed"
	default:
		if strings.TrimSpace(rel) == "" {
			return "assumed"
		}
		return strings.ToLower(strings.TrimSpace(rel))
	}
}

func toolFamilyName(tool string) string {
	t := strings.ToLower(strings.TrimSpace(tool))
	switch {
	case strings.HasPrefix(t, "claude"):
		return "claude"
	case strings.HasPrefix(t, "codex"):
		return "codex"
	case strings.HasPrefix(t, "cursor"):
		return "cursor"
	case strings.HasPrefix(t, "gemini"):
		return "gemini"
	case strings.HasPrefix(t, "zcode"):
		return "zcode"
	default:
		return t
	}
}

// choiceIndexKey: the lookup key of an inventory choice; path kinds go through
// domain.RepoPathKey so the Machines view never shows one folder twice.
func choiceIndexKey(kind, key string) string {
	switch kind {
	case "repository", "repository_zdr", "root", "trusted_root":
		return domain.RepoPathKey(key)
	}
	return key
}

func repoBaseName(key string) string {
	key = strings.ReplaceAll(key, "\\", "/")
	key = strings.TrimRight(key, "/")
	if idx := strings.LastIndexByte(key, '/'); idx >= 0 && idx+1 < len(key) {
		return key[idx+1:]
	}
	return key
}

func localMachineFromAccountKey(key string) *string {
	idx := strings.Index(key, ":machine:")
	if idx < 0 {
		return nil
	}
	rest := strings.TrimSpace(key[idx+len(":machine:"):])
	if rest == "" {
		return nil
	}
	return &rest
}

func stringFromAnyMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func (rt *Router) handleMachinesParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machinesOut := make([]map[string]any, 0)
	allToolAccounts := make([]map[string]any, 0)

	if rt.deps.DB != nil {
		// Load machines first so we have machine name -> ID mapping for inventory choices.
		type mRow struct {
			id    int64
			name  string
			kind  string
			sys   []byte
			caps  []byte
			owner int64
			login string
			// launchesElsewhere is told to the machine's owner in the interface, to no one else.
			launchesElsewhere bool
		}
		var mList []mRow
		machineIDByName := make(map[string]int64)
		if rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT m.id, m.name, m.kind, m.system, m.capabilities, m.owner_user_id, u.login, m.launches_elsewhere
			FROM machines m
			JOIN users u ON u.id = m.owner_user_id
			WHERE m.retired_at IS NULL AND m.kind = 'machine' AND NOT m.is_operator
			  AND ($1::boolean OR m.owner_user_id = $2)
			ORDER BY m.name ASC
		`, actor.PlatformAdmin, actor.UserID); err == nil {
			for rows.Next() {
				var mr mRow
				if rows.Scan(&mr.id, &mr.name, &mr.kind, &mr.sys, &mr.caps, &mr.owner, &mr.login, &mr.launchesElsewhere) == nil {
					mList = append(mList, mr)
					machineIDByName[mr.name] = mr.id
				}
			}
			rows.Close()
		}

		// Load all inventory_choices for these machines: machineID -> kind -> key -> state.
		choicesByMachine := make(map[int64]map[string]map[string]string)
		ignoredByMachine := make(map[int64]map[string]bool)
		if len(mList) > 0 {
			mIDs := make([]int64, 0, len(mList))
			for _, mr := range mList {
				mIDs = append(mIDs, mr.id)
			}
			if cRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT machine_id, kind, key, state
				FROM inventory_choices
				WHERE machine_id = ANY($1::bigint[])
				ORDER BY decided_at, id
			`, mIDs); err == nil {
				for cRows.Next() {
					var mid int64
					var kind, key, state string
					if cRows.Scan(&mid, &kind, &key, &state) == nil {
						nk := normalizeInventoryKind(kind)
						ns := normalizeInventoryState(state)
						if choicesByMachine[mid] == nil {
							choicesByMachine[mid] = make(map[string]map[string]string)
						}
						if choicesByMachine[mid][nk] == nil {
							choicesByMachine[mid][nk] = make(map[string]string)
						}
						// Path kinds are indexed by their RepoPathKey: two spellings of one
						// Windows folder are one row, the latest decision wins (ORDER BY).
						choicesByMachine[mid][nk][choiceIndexKey(nk, key)] = ns
					}
				}
				cRows.Close()
			}
			if igRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT machine_id, key
				FROM ignored_repositories
				WHERE machine_id = ANY($1::bigint[])
			`, mIDs); err == nil {
				for igRows.Next() {
					var mid int64
					var key string
					if igRows.Scan(&mid, &key) == nil {
						if ignoredByMachine[mid] == nil {
							ignoredByMachine[mid] = make(map[string]bool)
						}
						ignoredByMachine[mid][domain.RepoPathKey(key)] = true
					}
				}
				igRows.Close()
			}
		}

		chosenState := func(machineID int64, kind, key string) string {
			if mc := choicesByMachine[machineID]; mc != nil {
				if km := mc[kind]; km != nil {
					if st, ok := km[choiceIndexKey(kind, key)]; ok {
						return st
					}
				}
			}
			return "detected"
		}

		// Load tool_accounts, quotas, manual_only, suspended, and auto_pick choices, and aliases.
		manualOnlyIDs := make(map[int64]bool)
		suspendedIDs := make(map[int64]bool)
		autoPickStates := make(map[int64]string)
		if moRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT tac.tool_account_id, tac.kind, tac.state
			FROM tool_account_choices tac
			JOIN tool_accounts ta ON ta.id = tac.tool_account_id
			WHERE tac.kind IN ('manual_only', 'suspended', 'auto_pick')
			  AND ($1::boolean OR ta.owner_user_id = $2)
		`, actor.PlatformAdmin, actor.UserID); err == nil {
			for moRows.Next() {
				var id int64
				var kind, state string
				if moRows.Scan(&id, &kind, &state) == nil {
					switch kind {
					case "suspended":
						if state == "confirmed" {
							suspendedIDs[id] = true
						}
					case "auto_pick":
						autoPickStates[id] = state
					default:
						if state == "confirmed" {
							manualOnlyIDs[id] = true
						}
					}
				}
			}
			moRows.Close()
		}

		// A mark that cannot be read is said so, never shown as absent.
		marksByAccount, err := rt.loadAccountMarks(r.Context(), actor.UserID, actor.PlatformAdmin)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}

		quotasByAccount := make(map[int64][]map[string]any)
		var quotaWindows []domain.QuotaWindow
		if qRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT q.tool_account_id, q.scope, q.window_name, q.utilization,
			       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
			FROM quotas q
			JOIN tool_accounts ta ON ta.id = q.tool_account_id
			WHERE ($1::boolean OR ta.owner_user_id = $2)
			ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
		`, actor.PlatformAdmin, actor.UserID); err == nil {
			for qRows.Next() {
				var accID int64
				var scope, winName, source, rel string
				var util *float64
				var resetsAt *time.Time
				var measuredAt time.Time
				var mach *string
				if qRows.Scan(&accID, &scope, &winName, &util, &resetsAt, &measuredAt, &source, &rel, &mach) == nil {
					quotaWindows = append(quotaWindows, domain.QuotaWindow{ToolAccountID: accID, Utilization: util, ResetsAt: resetsAt})
					normRel := normalizeQuotaReliability(rel)
					unit := "percent"
					if strings.HasPrefix(strings.ToLower(winName), "solde") || strings.HasPrefix(strings.ToLower(winName), "balance") {
						unit = "amount"
					}
					quotasByAccount[accID] = append(quotasByAccount[accID], map[string]any{
						"scope":       scope,
						"window":      normalizeQuotaWindow(winName),
						"utilization": util,
						"unit":        unit,
						"resets_at":   formatTimePtr(resetsAt),
						"measured_at": measuredAt.UTC().Format(time.RFC3339Nano),
						"source":      source,
						"reliability": normRel,
						"official":    normRel == "official",
						"machine":     derefStrPtr(mach),
					})
				}
			}
			qRows.Close()
		}

		aliasesByAccount := make(map[int64][]map[string]any)
		aliasMachinesByAccount := make(map[int64]map[string]bool)
		if alRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT taa.tool_account_id, taa.machine, taa.set_at, taa.set_by_user
			FROM tool_account_aliases taa
			JOIN tool_accounts ta ON ta.id = taa.tool_account_id
			WHERE ($1::boolean OR ta.owner_user_id = $2)
			ORDER BY taa.machine ASC
		`, actor.PlatformAdmin, actor.UserID); err == nil {
			for alRows.Next() {
				var accID int64
				var mach, setBy string
				var setAt time.Time
				if alRows.Scan(&accID, &mach, &setAt, &setBy) == nil {
					aliasesByAccount[accID] = append(aliasesByAccount[accID], map[string]any{
						"machine": mach,
						"set_at":  setAt.UTC().Format(time.RFC3339Nano),
						"set_by":  setBy,
					})
					if aliasMachinesByAccount[accID] == nil {
						aliasMachinesByAccount[accID] = make(map[string]bool)
					}
					aliasMachinesByAccount[accID][mach] = true
				}
			}
			alRows.Close()
		}

		// Map machine name -> account IDs shown under that machine, and detected account counts.
		accountIDsByMachine := make(map[string][]int64)
		detectedAccountsByMachine := make(map[string]int)
		accountCaps := make(map[int64][]byte)

		if taRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, provider, label, type, billing_tier, COALESCE(billing_tier_override, ''), billing_tier_override_at,
			       COALESCE(preferred_tool, ''), key, capabilities, created_at
			FROM tool_accounts
			WHERE ($1::boolean OR owner_user_id = $2)
			ORDER BY id ASC
		`, actor.PlatformAdmin, actor.UserID); err == nil {
			for taRows.Next() {
				var id int64
				var prov, label, typ, billingTier, billingTierOverride, preferredTool, key string
				var billingTierOverrideAt *time.Time
				var capsRaw []byte
				var createdAt time.Time
				if taRows.Scan(&id, &prov, &label, &typ, &billingTier, &billingTierOverride, &billingTierOverrideAt, &preferredTool, &key, &capsRaw, &createdAt) == nil {
					accountCaps[id] = capsRaw
					decl := make(map[string]any)
					if len(capsRaw) > 0 {
						_ = json.Unmarshal(capsRaw, &decl)
					}
					provLabel := stringFromAnyMap(decl, "provider_libelle", "provider_label")
					if provLabel == "" {
						provLabel = providerDisplayLabel(prov)
					}
					var planVal any
					if p := stringFromAnyMap(decl, "plan"); p != "" {
						planVal = p
					}
					presentes, _ := decl["presentes"].(map[string]any)
					if presentes == nil {
						presentes, _ = decl["present"].(map[string]any)
					}
					absentes, _ := decl["absentes"].(map[string]any)
					if absentes == nil {
						absentes, _ = decl["missing"].(map[string]any)
					}
					_, hasQuotaCap := presentes["agora/account.quota.read"]
					absentReason, _ := absentes["agora/account.quota.read"].(string)
					quotaState := "no"
					var quotaReason any = absentReason
					if hasQuotaCap && absentReason == "" {
						quotaState = "yes"
						quotaReason = nil
					} else if absentReason == "" {
						quotaReason = "no machine reads this quota"
					}

					postesMap, _ := decl["postes"].(map[string]any)
					if postesMap == nil {
						postesMap, _ = decl["machines"].(map[string]any)
					}
					mainName := stringFromAnyMap(decl, "principale", "main")
					if mainName != "" {
						if _, ok := postesMap[mainName].(map[string]any); !ok {
							mainName = ""
						}
					}
					var mainVal any
					if mainName != "" {
						mainVal = mainName
					}

					mNames := make([]string, 0, len(postesMap))
					for mn := range postesMap {
						mNames = append(mNames, mn)
					}
					sort.Strings(mNames)
					accMachines := make([]map[string]any, 0, len(mNames))
					for _, mn := range mNames {
						pm, ok := postesMap[mn].(map[string]any)
						if !ok {
							continue
						}
						toolsList := make([]string, 0)
						rawTools, _ := pm["outils"].([]any)
						if rawTools == nil {
							rawTools, _ = pm["tools"].([]any)
						}
						for _, rtItem := range rawTools {
							if s, ok := rtItem.(string); ok && s != "" {
								toolsList = append(toolsList, s)
							}
						}
						entryKey := stringFromAnyMap(pm, "cle", "key")
						if entryKey == "" {
							entryKey = key
						}
						st := normalizeInventoryState(stringFromAnyMap(pm, "etat", "state"))
						if mid, ok := machineIDByName[mn]; ok {
							if mc := choicesByMachine[mid]; mc != nil && mc["tool_account"] != nil {
								if cs, found := mc["tool_account"][entryKey]; found {
									st = cs
								} else if cs, found := mc["tool_account"][strconv.FormatInt(id, 10)]; found {
									st = cs
								}
							}
						}
						var seenVal any
						if v := stringFromAnyMap(pm, "vu_le", "seen_at"); v != "" {
							seenVal = v
						}
						var errVal any
						if v := stringFromAnyMap(pm, "erreur", "error"); v != "" {
							errVal = v
						}
						accMachines = append(accMachines, map[string]any{
							"machine":  mn,
							"tools":    toolsList,
							"seen_at":  seenVal,
							"error":    errVal,
							"state":    st,
							"attached": aliasMachinesByAccount[id][mn],
						})
						if mainName == "" || mn == mainName {
							accountIDsByMachine[mn] = append(accountIDsByMachine[mn], id)
							if st == "detected" {
								detectedAccountsByMachine[mn]++
							}
						}
					}

					localTo := localMachineFromAccountKey(key)
					stableID := key != "" && localTo == nil && !strings.Contains(key, ":ancien:")
					attachedList := aliasesByAccount[id]
					if attachedList == nil {
						attachedList = make([]map[string]any, 0)
					}
					quotasList := quotasByAccount[id]
					if quotasList == nil {
						quotasList = make([]map[string]any, 0)
					}
					cleanDecl := make(map[string]any)
					for k, v := range decl {
						if k == "identifiant" || k == "identifier" || k == "postes" || k == "machines" || k == "recul" || k == "backoff" {
							continue
						}
						cleanDecl[k] = v
					}

					detectedTier := domain.NormalizeBillingTier(domain.BillingTier(billingTier), typ)
					effectiveTier := domain.EffectiveBillingTier(detectedTier, domain.BillingTier(billingTierOverride))
					allToolAccounts = append(allToolAccounts, map[string]any{
						"id":                       id,
						"provider":                 prov,
						"provider_label":           provLabel,
						"label":                    label,
						"type":                     typ,
						"billing_tier":             string(effectiveTier),
						"detected_billing_tier":    string(detectedTier),
						"billing_tier_override":    nullableString(billingTierOverride),
						"effective_billing_tier":   string(effectiveTier),
						"billing_tier_override_at": nullableTime(billingTierOverrideAt),
						"preferred_tool":           nullableString(preferredTool),
						"created_at":               createdAt.UTC().Format(time.RFC3339Nano),
						"plan":                     planVal,
						"manual_only":              manualOnlyIDs[id],
						"suspended":                suspendedIDs[id],
						"auto_pick":                domain.EffectiveAutoPick(autoPickStates[id], effectiveTier),
						"filling_known": domain.FillingKnown(domain.ToolAccount{ID: id, Provider: prov, Type: typ, Capabilities: capsRaw},
							quotaWindows, rt.deps.Clock.Now().UTC()),
						"zdr":               marksByAccount[id].ZDR.Wire(),
						"supervised":        marksByAccount[id].Supervised,
						"stable_identifier": stableID,
						"local_to":          localTo,
						"main":              mainVal,
						"quota_readable": map[string]any{
							"state":  quotaState,
							"reason": quotaReason,
						},
						"machines":    accMachines,
						"attached":    attachedList,
						"quotas":      quotasList,
						"declaration": cleanDecl,
					})
				}
			}
			taRows.Close()
		}

		var machIdx *domain.ProjectIndex // loaded on first need, under a context filter
		for _, mr := range mList {
			var machDecl map[string]any
			if len(mr.caps) > 0 {
				_ = json.Unmarshal(mr.caps, &machDecl)
			}

			roots := make([]string, 0)
			if rRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT key FROM inventory_choices
				WHERE machine_id = $1 AND kind = 'root' AND state = 'confirmed'
				ORDER BY key ASC
			`, mr.id); err == nil {
				for rRows.Next() {
					var k string
					if rRows.Scan(&k) == nil {
						roots = append(roots, k)
					}
				}
				rRows.Close()
			}

			instsOut := make([]map[string]any, 0)
			instModels := make(map[machineToolKey][]DeclaredModelWindow)
			instLevelByTool := make(map[string]int)
			instCapsByTool := make(map[string][]byte)
			instAccountByTool := make(map[string]int64)
			absentTools := make(map[string]bool)
			var maxMeasuredAt *time.Time
			var tokenLastUsed *time.Time
			// Access cut: the machine had a token and has none left, so it cannot call
			// Agora until someone reconnects it.
			var accessCut bool
			if err := rt.deps.DB.QueryRow(r.Context(), `
				SELECT MAX(last_used_at) FILTER (WHERE revoked_at IS NULL),
				       COUNT(*) > 0 AND COUNT(*) FILTER (WHERE revoked_at IS NULL) = 0
				FROM machine_tokens
				WHERE machine_id = $1
			`, mr.id).Scan(&tokenLastUsed, &accessCut); err == nil {
				maxMeasuredAt = newestTime(maxMeasuredAt, tokenLastUsed)
			}

			type repoAccum struct {
				key   string
				path  string
				name  string
				tools map[string]bool
			}
			reposByKey := make(map[string]*repoAccum)

			if iRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT id, tool, version, tool_account_id, capabilities, measured_at,
				       tested_min_version, tested_max_version, compat_status
				FROM installations
				WHERE machine_id = $1
				ORDER BY tool ASC
			`, mr.id); err == nil {
				for iRows.Next() {
					var iid int64
					var tool, compat string
					var ver, tMin, tMax *string
					var taID *int64
					var capsRaw []byte
					var measAt *time.Time
					if iRows.Scan(&iid, &tool, &ver, &taID, &capsRaw, &measAt, &tMin, &tMax, &compat) == nil {
						maxMeasuredAt = newestTime(maxMeasuredAt, measAt)
						instCapsByTool[strings.ToLower(tool)] = capsRaw
						if taID != nil {
							instAccountByTool[strings.ToLower(tool)] = *taID
						}
						var declMap map[string]any
						if len(capsRaw) > 0 {
							_ = json.Unmarshal(capsRaw, &declMap)
							if dm := parseInstallationModelsFromCaps(capsRaw); len(dm) > 0 {
								instModels[machineToolKey{machineID: mr.id, tool: strings.ToLower(tool)}] = dm
							}
						}
						instState := chosenState(mr.id, "tool", tool)
						if declMap != nil {
							if rawSt := stringFromAnyMap(declMap, "etat", "state"); rawSt == "absent" {
								instState = "absent"
								absentTools[tool] = true
							}
						}
						// Compute level (spawn=4, terminate=2) and collect declared repositories.
						lvl := 0
						instCapsOut := make(map[string]any)
						if declMap != nil {
							pres, _ := declMap["presentes"].(map[string]any)
							if pres == nil {
								pres, _ = declMap["present"].(map[string]any)
							}
							abs, _ := declMap["absentes"].(map[string]any)
							if abs == nil {
								abs, _ = declMap["missing"].(map[string]any)
							}
							for cid := range pres {
								instCapsOut[cid] = map[string]any{"state": "yes", "reason": nil, "level": "installation"}
								if cid == "agora/host.session.spawn" {
									lvl += 4
								} else if cid == "agora/session.terminate" {
									lvl += 2
								}
							}
							for cid, why := range abs {
								if _, exists := instCapsOut[cid]; !exists {
									instCapsOut[cid] = map[string]any{"state": "no", "reason": why, "level": "installation"}
								}
							}
							if instState != "excluded" && instState != "absent" {
								rawDeps, _ := declMap["depots_detail"].([]any)
								if rawDeps == nil {
									rawDeps, _ = declMap["repositories_detail"].([]any)
								}
								if rawDeps == nil {
									rawDeps, _ = declMap["repositories"].([]any)
								}
								if rawDeps == nil {
									rawDeps, _ = declMap["depots"].([]any)
								}
								for _, item := range rawDeps {
									dm, ok := item.(map[string]any)
									if !ok {
										continue
									}
									rawPath := stringFromAnyMap(dm, "chemin", "path")
									key := domain.RepoPathKey(rawPath)
									if key == "" {
										continue
									}
									acc := reposByKey[key]
									if acc == nil {
										rName := stringFromAnyMap(dm, "nom", "name")
										if rName == "" {
											rName = repoBaseName(key)
										}
										acc = &repoAccum{
											key:   key,
											path:  rawPath,
											name:  rName,
											tools: make(map[string]bool),
										}
										reposByKey[key] = acc
									}
									acc.tools[tool] = true
								}
							}
						}
						instLevelByTool[tool] = lvl
						modelDescs := normalizeInstallationDeclarationModels(declMap, tool)
						instsOut = append(instsOut, map[string]any{
							"id":                 iid,
							"tool":               tool,
							"version":            ver,
							"state":              instState,
							"tool_account_id":    taID,
							"capabilities":       instCapsOut,
							"declaration":        declMap,
							"agora_model":        nil,
							"model_descriptions": modelDescs,
							"measured_at":        nullableTime(measAt),
							"tested_min_version": tMin,
							"tested_max_version": tMax,
							"compat_status":      compat,
							"family":             toolFamilyName(tool),
							"level":              lvl,
							"deprecated":         false,
						})
					}
				}
				iRows.Close()
			}

			// Include repositories present in inventory_choices even if not currently declared.
			if mc := choicesByMachine[mr.id]; mc != nil {
				for key := range mc["repository"] {
					if _, exists := reposByKey[key]; !exists {
						reposByKey[key] = &repoAccum{
							key:   key,
							path:  key,
							name:  repoBaseName(key),
							tools: make(map[string]bool),
						}
					}
				}
			}

			// Build sorted machine repositories with approval state from inventory_choices and trusted roots.
			repoKeys := make([]string, 0, len(reposByKey))
			for k := range reposByKey {
				repoKeys = append(repoKeys, k)
			}
			sort.Strings(repoKeys)
			trustedRootsMap := map[string]string{}
			if mc := choicesByMachine[mr.id]; mc != nil && mc["trusted_root"] != nil {
				trustedRootsMap = mc["trusted_root"]
			}
			reposOut := make([]map[string]any, 0, len(repoKeys))
			reposToCheck := 0
			missingRepos := 0
			for _, key := range repoKeys {
				acc := reposByKey[key]
				// The Work / Personal filter: a repository of the other context's project is
				// absent, and counts nowhere (to check, missing).
				if contextMode != domain.SpaceKeyAll {
					if machIdx == nil {
						machIdx = rt.loadProjectIndex(r.Context(), actor.UserID)
					}
					var set domain.SpaceSet
					if p, ok := machIdx.Resolve(domain.SessionProjectInput{
						CWD: acc.path, AgentRepo: acc.name, MachineID: mr.id,
					}); ok {
						set = domain.SpaceSet{
							Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
							AllSpaces: p.AllSpaces,
						}
					}
					if !domain.SpaceSetVisible(set, contextMode) {
						continue
					}
				}
				tList := make([]string, 0, len(acc.tools))
				for tName := range acc.tools {
					tList = append(tList, tName)
				}
				sort.Strings(tList)
				st := chosenState(mr.id, "repository", key)
				var underRoot any
				for rk, rv := range trustedRootsMap {
					if rv != "confirmed" {
						continue
					}
					if domain.UnderRootPath(key, rk) {
						underRoot = rk
						break
					}
				}
				checked := st == "confirmed" || (st != "excluded" && underRoot != nil)
				declared := len(tList) > 0
				ignored := ignoredByMachine[mr.id][key]
				missing := st == "confirmed" && !declared
				zdrRequired := chosenState(mr.id, "repository_zdr", key) != "excluded"
				if declared && !checked && !ignored {
					reposToCheck++
				}
				if missing {
					missingRepos++
				}
				reposOut = append(reposOut, map[string]any{
					"key":          key,
					"path":         acc.path,
					"name":         acc.name,
					"tools":        tList,
					"state":        st,
					"checked":      checked,
					"under_root":   underRoot,
					"declared":     declared,
					"ignored":      ignored,
					"missing":      missing,
					"zdr_required": zdrRequired,
				})
			}

			// Build connector view and inventory view from machine capabilities JSON.
			var connectorObj any
			var inventoryObj any
			toConfirmCount := detectedAccountsByMachine[mr.name]
			if machDecl != nil {
				co, _ := machDecl["connecteur"].(map[string]any)
				if co == nil {
					co, _ = machDecl["connector"].(map[string]any)
				}
				alive := !accessCut && connectorAlive(maxMeasuredAt, now)
				contractVal := machDecl["contract"]
				if contractVal == nil {
					contractVal = machDecl["contrat"]
				}
				declaredAtVal := machDecl["declared_at"]
				if declaredAtVal == nil {
					declaredAtVal = machDecl["declare_le"]
				}
				connectorObj = map[string]any{
					"version":     stringFromAnyMap(co, "version"),
					"fingerprint": stringFromAnyMap(co, "fingerprint", "empreinte"),
					"contract":    contractVal,
					"declared_at": declaredAtVal,
					"seen_at":     nullableTime(maxMeasuredAt),
					"alive":       alive,
				}
				invRaw, hasInv := machDecl["inventory"].(map[string]any)
				if !hasInv {
					invRaw, hasInv = machDecl["inventaire"].(map[string]any)
				}
				if hasInv {
					invTools := make([]map[string]any, 0)
					rawTools, okTools := invRaw["tools"].([]any)
					if !okTools {
						rawTools, okTools = invRaw["outils"].([]any)
					}
					if okTools {
						for _, item := range rawTools {
							tm, ok := item.(map[string]any)
							if !ok {
								continue
							}
							tName := stringFromAnyMap(tm, "tool", "outil")
							st := chosenState(mr.id, "tool", tName)
							installed, okInst := tm["installed"].(bool)
							if !okInst {
								installed, _ = tm["installe"].(bool)
							}
							if st == "detected" && installed && !absentTools[tName] {
								toConfirmCount++
							}
							invTools = append(invTools, map[string]any{
								"tool":           tName,
								"state":          st,
								"installed":      installed,
								"version":        tm["version"],
								"source_version": tm["source_version"],
								"family":         toolFamilyName(tName),
								"level":          instLevelByTool[tName],
								"deprecated":     false,
							})
						}
					}
					invRoots := make([]map[string]any, 0)
					rawRoots, okRoots := invRaw["roots"].([]any)
					if !okRoots {
						rawRoots, okRoots = invRaw["racines"].([]any)
					}
					if okRoots {
						for _, item := range rawRoots {
							rm, ok := item.(map[string]any)
							if !ok {
								continue
							}
							rPath := stringFromAnyMap(rm, "path", "chemin")
							st := chosenState(mr.id, "root", rPath)
							if st == "detected" {
								toConfirmCount++
							}
							invRoots = append(invRoots, map[string]any{
								"path":      rPath,
								"state":     st,
								"trust_new": chosenState(mr.id, "trusted_root", rPath) == "confirmed",
							})
						}
					}
					invAccounts := make([]map[string]any, 0)
					rawAccs, okAccs := invRaw["accounts"].([]any)
					if !okAccs {
						rawAccs, okAccs = invRaw["comptes"].([]any)
					}
					if okAccs {
						for _, item := range rawAccs {
							am, ok := item.(map[string]any)
							if !ok {
								continue
							}
							lbl := am["label"]
							if lbl == nil {
								lbl = am["libelle"]
							}
							stabID := am["stable_identifier"]
							if stabID == nil {
								stabID = am["identifiant_stable"]
							}
							invAccounts = append(invAccounts, map[string]any{
								"provider":          stringFromAnyMap(am, "provider", "fournisseur"),
								"label":             lbl,
								"state":             normalizeInventoryState(stringFromAnyMap(am, "state", "etat")),
								"stable_identifier": stabID,
							})
						}
					}
					inventoryObj = map[string]any{
						"tools":         invTools,
						"roots":         invRoots,
						"tool_accounts": invAccounts,
					}
				}
			}

			sOut := make([]map[string]any, 0)
			if sRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT s.id, s.code, COALESCE(s.role, ''), a.name, a.name || '@' || $2, a.agent_type,
				       COALESCE(s.adapter, a.agent_type), COALESCE(NULLIF(a.repo, ''), 'aucun'),
				       s.started_at, s.last_seen_at, s.wake_mode, s.tool_account_id, s.shell, s.model,
				       s.capabilities, COALESCE(sd.deliverer, s.deliverer), sd.heartbeat_at,
				       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
				FROM sessions s
				JOIN agents a ON a.id = s.agent_id
				LEFT JOIN session_deliverers sd ON sd.session_id = s.id
				LEFT JOIN session_metrics sm ON sm.session_id = s.id
				WHERE a.machine_id = $1 AND s.ended_at IS NULL
				ORDER BY s.id ASC
			`, mr.id, mr.name); err == nil {
				type msRow struct {
					sid          int64
					code         string
					role         string
					name         string
					handle       string
					aType        string
					adapter      string
					repo         string
					startedAt    time.Time
					lastSeenAt   time.Time
					wakeMode     string
					toolAccID    *int64
					shell        *string
					model        *string
					caps         []byte
					deliverer    *string
					heartbeatAt  *time.Time
					ctxUsed      *int
					ctxMax       *int
					mNature      *string
					mState       *string
					mReason      *string
					mMeasuredAt  *time.Time
					mMeasuredFor *time.Time
				}
				var msList []msRow
				var sids []int64
				for sRows.Next() {
					var r msRow
					if err := sRows.Scan(
						&r.sid, &r.code, &r.role, &r.name, &r.handle, &r.aType, &r.adapter, &r.repo,
						&r.startedAt, &r.lastSeenAt, &r.wakeMode, &r.toolAccID, &r.shell, &r.model,
						&r.caps, &r.deliverer, &r.heartbeatAt,
						&r.ctxUsed, &r.ctxMax, &r.mNature, &r.mState, &r.mReason, &r.mMeasuredAt, &r.mMeasuredFor,
					); err == nil {
						msList = append(msList, r)
						sids = append(sids, r.sid)
					}
				}
				sRows.Close()

				var presences map[int64]ports.SessionPresence
				if rt.deps.Orchestration != nil {
					presences = rt.deps.Orchestration.GetSessionPresences(r.Context(), sids)
				}
				for slotIdx, sr := range msList {
					var presPtr *ports.SessionPresence
					if p, ok := presences[sr.sid]; ok {
						cp := p
						presPtr = &cp
					}
					liveState := deriveSessionLiveState(now, nil, sr.deliverer, sr.heartbeatAt, presPtr)
					var inTurn *bool
					var presVal, presNote any
					var presAt *time.Time
					if presPtr != nil {
						inTurn = presPtr.InTurn
						if presPtr.Presence != "" {
							presVal = presPtr.Presence
						}
						if presPtr.PresenceNote != "" {
							presNote = presPtr.PresenceNote
						}
						presAt = presPtr.PresenceAt
					}
					hasDeliverer := sr.deliverer != nil && *sr.deliverer == "connector"
					wakeupReason := "no active push deliverer"
					if hasDeliverer {
						wakeupReason = "delivered by connector"
					}
					// What the session can do, from the declarations of its connector: its own,
					// its tool's on this machine, the machine's and its account's.
					toolKey := strings.ToLower(sr.aType)
					accID := derefInt64Ptr(sr.toolAccID)
					if accID == 0 {
						accID = instAccountByTool[toolKey]
					}
					accCaps, hasAccount := accountCaps[accID]
					caps, declObj, sourceVal := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
						SessionCaps:      sr.caps,
						InstallationCaps: instCapsByTool[toolKey],
						MachineCaps:      mr.caps,
						AccountCaps:      accCaps,
						HasAccount:       hasAccount,
						Deliverer:        sr.deliverer,
					})
					if declObj != nil {
						// Its connector did speak: what is left unsaid is not its absence.
						for _, v := range caps {
							if c, ok := v.(map[string]any); ok && c["reason"] == "not declared: no active connector" {
								c["reason"] = "not declared"
							}
						}
					}
					sOut = append(sOut, map[string]any{
						"session_id":         sr.sid,
						"code":               sr.code,
						"handle":             sr.handle,
						"agent_type":         sr.aType,
						"wake_mode":          sr.wakeMode,
						"wakeup":             map[string]any{"mode": sr.wakeMode, "source": "declaration", "yes": hasDeliverer, "reason": wakeupReason},
						"waiting":            nil,
						"vocabulary_version": 2,
						"declaration":        declObj,
						"source":             sourceVal,
						"capabilities":       caps,
						"metrics": buildSessionMetricsView(now, SessionMetricsInput{
							Model:          sr.model,
							AgentType:      sr.aType,
							ContextUsed:    sr.ctxUsed,
							ContextMax:     sr.ctxMax,
							Nature:         sr.mNature,
							State:          sr.mState,
							Reason:         sr.mReason,
							MeasuredAt:     sr.mMeasuredAt,
							MeasuredFor:    sr.mMeasuredFor,
							InTurn:         inTurn,
							LastSeenAt:     &sr.lastSeenAt,
							DeclaredModels: lookupDeclaredModelsForSession(instModels, mr.id, sr.aType),
						}),
						"role":            nullableString(sr.role),
						"repo":            sr.repo,
						"adapter":         sr.adapter,
						"color_slot":      slotIdx,
						"color_hex":       nil,
						"name":            sr.name,
						"machine":         mr.name,
						"state":           liveState,
						"presence":        presVal,
						"presence_note":   presNote,
						"presence_at":     nullableTime(presAt),
						"started_at":      sr.startedAt.UTC().Format(time.RFC3339Nano),
						"last_seen_at":    sr.lastSeenAt.UTC().Format(time.RFC3339Nano),
						"tool_account_id": sr.toolAccID,
						"shell":           sr.shell,
					})
				}
			}

			var sysObj any
			if len(mr.sys) > 0 {
				_ = json.Unmarshal(mr.sys, &sysObj)
			}
			var capsObj any = map[string]any{"agora/host.fs.browse": map[string]any{"state": "no", "reason": "no connector on this host", "level": "machine"}}
			if machDecl != nil {
				mCaps := make(map[string]any)
				pres, _ := machDecl["presentes"].(map[string]any)
				if pres == nil {
					pres, _ = machDecl["present"].(map[string]any)
				}
				abs, _ := machDecl["absentes"].(map[string]any)
				if abs == nil {
					abs, _ = machDecl["missing"].(map[string]any)
				}
				for cid := range pres {
					mCaps[cid] = map[string]any{"state": "yes", "reason": nil, "level": "machine"}
				}
				for cid, why := range abs {
					if _, exists := mCaps[cid]; !exists {
						mCaps[cid] = map[string]any{"state": "no", "reason": why, "level": "machine"}
					}
				}
				if len(mCaps) > 0 {
					capsObj = mCaps
				}
			}

			machAccountIDs := accountIDsByMachine[mr.name]
			if machAccountIDs == nil {
				machAccountIDs = make([]int64, 0)
			}

			// `mine`: the caller owns the machine, so its inventory choices are theirs to
			// make (POST /api/v3/ui/machines/choices only accepts the owner). The platform
			// administrator also sees other people's machines: `owner` names their owner.
			mine := mr.owner == actor.UserID
			machineOut := map[string]any{
				"id":                    mr.id,
				"machine":               mr.name,
				"mine":                  mine,
				"kind":                  mr.kind,
				"system":                sysObj,
				"connector":             connectorObj,
				"access_cut":            accessCut,
				"capabilities":          capsObj,
				"roots":                 roots,
				"inventory":             inventoryObj,
				"installations":         instsOut,
				"sessions":              sOut,
				"repositories":          reposOut,
				"missing_repositories":  missingRepos,
				"repositories_to_check": reposToCheck,
				"to_confirm":            toConfirmCount,
				"tool_accounts":         machAccountIDs,
			}
			if !mine {
				machineOut["owner"] = mr.login
			} else if actor.Kind == domain.ActorOperator {
				machineOut["launches_elsewhere"] = mr.launchesElsewhere
			}
			machinesOut = append(machinesOut, machineOut)
		}

		allSessIDs := make([]int64, 0)
		for _, m := range machinesOut {
			if sList, ok := m["sessions"].([]map[string]any); ok {
				for _, s := range sList {
					if sid, ok := s["session_id"].(int64); ok && sid > 0 {
						allSessIDs = append(allSessIDs, sid)
					}
				}
			}
		}
		sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, allSessIDs)
		for _, m := range machinesOut {
			if sList, ok := m["sessions"].([]map[string]any); ok {
				for _, s := range sList {
					sid, _ := s["session_id"].(int64)
					setItemSpaces(s, sessSpaces[sid])
				}
				// Space filter: sessions outside the selected space are absent.
				m["sessions"] = keepContextItems(sList, contextMode)
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"vocabulary_version": 2,
		"now":                now.Format(time.RFC3339Nano),
		"machines":           machinesOut,
		"tool_accounts":      allToolAccounts,
	})
}

func normalizeInstallationDeclarationModels(declMap map[string]any, tool string) map[string]any {
	descs := make(map[string]any)
	if declMap == nil {
		return descs
	}
	rawList, _ := declMap["models"].([]any)
	if rawList == nil {
		rawList, _ = declMap["modeles"].([]any)
	}
	if len(rawList) == 0 {
		return descs
	}
	normalized := make([]any, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(stringFromAnyMap(m, "id"))
		if id == "" {
			continue
		}
		entry := map[string]any{
			"id": id,
		}
		if def, ok := m["default"].(bool); ok {
			entry["default"] = def
		} else if def, ok := m["defaut"].(bool); ok {
			entry["default"] = def
		}
		if w, ok := m["window"]; ok && w != nil {
			entry["window"] = w
		} else if w, ok := m["fenetre"]; ok && w != nil {
			entry["window"] = w
		}
		normalized = append(normalized, entry)
		rank := domain.ModelRank(tool, id)
		descs[id] = map[string]any{
			"rank": rank,
		}
	}
	if len(normalized) > 0 {
		declMap["models"] = normalized
	}
	return descs
}

func deliveryBlockedToJSON(reason *string, since *time.Time) any {
	if reason == nil || strings.TrimSpace(*reason) == "" {
		return nil
	}
	return map[string]any{
		"reason": strings.TrimSpace(*reason),
		"since":  nullableTime(since),
	}
}

func (rt *Router) handlePulseParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	agentFilter := strings.TrimSpace(r.URL.Query().Get("agent"))
	limit := 0
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	items := make([]map[string]any, 0)
	byMachine := make(map[string]map[string]any)
	machOrder := make([]string, 0)

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT a.id, m.id, COALESCE(m.owner_user_id, 0), a.name, m.name, m.kind, a.agent_type,
			       COALESCE(NULLIF(a.repo, ''), 'aucun'), a.created_at, a.last_seen_at,
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END AS handle
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE m.retired_at IS NULL
			  AND (
			    $1::boolean
			    OR m.owner_user_id = $2
			    OR EXISTS (
			      SELECT 1
			      FROM sessions s
			      JOIN thread_participants tp ON tp.session_id = s.id
			      JOIN threads t ON t.id = tp.thread_id
			      WHERE s.agent_id = a.id
			        AND s.ended_at IS NULL
			        AND t.state = 'open'
			        AND (
			          t.owner_user_id = $2
			          OR EXISTS (
			            SELECT 1
			            FROM team_members tm
			            JOIN teams team ON team.id = tm.team_id
			            LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			            WHERE tm.team_id = t.team_id
			              AND tm.user_id = $2
			              AND COALESCE(mb.role, 'member') <> 'guest'
			          )
			        )
			    )
			  )
			ORDER BY handle ASC
		`, actor.PlatformAdmin, actor.UserID)
		if err == nil {
			type aRow struct {
				id          int64
				machineID   int64
				ownerUserID int64
				name        string
				mach        string
				machKind    string
				agentType   string
				repo        string
				createdAt   time.Time
				lastSeen    time.Time
				handle      string
			}
			var aList []aRow
			var agentIDs []int64
			machSet := make(map[int64]struct{})
			for rows.Next() {
				var ar aRow
				if err := rows.Scan(&ar.id, &ar.machineID, &ar.ownerUserID, &ar.name, &ar.mach, &ar.machKind, &ar.agentType, &ar.repo, &ar.createdAt, &ar.lastSeen, &ar.handle); err == nil {
					aList = append(aList, ar)
					agentIDs = append(agentIDs, ar.id)
					machSet[ar.machineID] = struct{}{}
				}
			}
			rows.Close()
			machIDs := make([]int64, 0, len(machSet))
			for mid := range machSet {
				machIDs = append(machIDs, mid)
			}
			declaredModels := loadInstallationDeclaredModels(r.Context(), rt.deps.DB, machIDs)

			// Batch-load thread counts, ended session counts, and open sessions across all agents.
			thCountByAgent := make(map[int64]int, len(agentIDs))
			endedCountByAgent := make(map[int64]int, len(agentIDs))
			type psRow struct {
				agentID        int64
				sid            int64
				code           string
				role           string
				adapter        string
				sKey           string
				startedAt      time.Time
				lastSeen       time.Time
				wakeMode       string
				deliverer      *string
				heartbeatAt    *time.Time
				pid            *int
				cwd            *string
				delivBlocked   *string
				delivBlockedAt *time.Time
				model          *string
				ctxUsed        *int
				ctxMax         *int
				mNature        *string
				mState         *string
				mReason        *string
				mMeasuredAt    *time.Time
				mMeasuredFor   *time.Time
			}
			openSessionsByAgent := make(map[int64][]psRow)
			var allOpenIDs []int64
			if len(agentIDs) > 0 {
				if tcRows, tcErr := rt.deps.DB.Query(r.Context(), `
					SELECT DISTINCT tp.agent_id, tp.thread_id
					FROM thread_participants tp
					JOIN threads t ON t.id = tp.thread_id
					WHERE tp.agent_id = ANY($1::bigint[])
					  AND (
					    $2::boolean
					    OR t.owner_user_id = $3
					    OR EXISTS (
					      SELECT 1
					      FROM team_members tm
					      JOIN teams team ON team.id = tm.team_id
					      LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					      WHERE tm.team_id = t.team_id
					        AND tm.user_id = $3
					        AND COALESCE(mb.role, 'member') <> 'guest'
					    )
					  )
				`, agentIDs, actor.PlatformAdmin, actor.UserID); tcErr == nil {
					pairs := make([][2]int64, 0)
					tids := make([]int64, 0)
					for tcRows.Next() {
						var aid, tid int64
						if tcRows.Scan(&aid, &tid) == nil {
							pairs = append(pairs, [2]int64{aid, tid})
							tids = append(tids, tid)
						}
					}
					tcRows.Close()
					// The Work / Personal filter: only the threads of the visible context count.
					var tctx map[int64]threadContext
					if contextMode != domain.SpaceKeyAll {
						tctx = rt.loadThreadContexts(r.Context(), actor.UserID, tids)
					}
					for _, pr := range pairs {
						if tctx == nil || domain.SpaceSetVisible(tctx[pr[1]].spaces, contextMode) {
							thCountByAgent[pr[0]]++
						}
					}
				}
				if ecRows, ecErr := rt.deps.DB.Query(r.Context(), `
					SELECT s.agent_id, s.id
					FROM sessions s
					JOIN agents a ON a.id = s.agent_id
					JOIN machines m ON m.id = a.machine_id
					WHERE s.agent_id = ANY($1::bigint[])
					  AND s.ended_at IS NOT NULL
					  AND ($2::boolean OR m.owner_user_id = $3)
				`, agentIDs, actor.PlatformAdmin, actor.UserID); ecErr == nil {
					pairs := make([][2]int64, 0)
					sids := make([]int64, 0)
					for ecRows.Next() {
						var aid, sid int64
						if ecRows.Scan(&aid, &sid) == nil {
							pairs = append(pairs, [2]int64{aid, sid})
							sids = append(sids, sid)
						}
					}
					ecRows.Close()
					// The Work / Personal filter: only the ended sessions of the visible context count.
					var sspaces map[int64]domain.SpaceSet
					if contextMode != domain.SpaceKeyAll {
						sspaces = rt.loadSessionSpaces(r.Context(), actor.UserID, sids)
					}
					for _, pr := range pairs {
						if sspaces == nil || domain.SpaceSetVisible(sspaces[pr[1]], contextMode) {
							endedCountByAgent[pr[0]]++
						}
					}
				}
				if sRows, sErr := rt.deps.DB.Query(r.Context(), `
					SELECT s.agent_id, s.id, s.code, COALESCE(s.role, ''), COALESCE(s.adapter, ''), COALESCE(s.session_key, ''),
					       s.started_at, s.last_seen_at,
					       s.wake_mode, COALESCE(sd.deliverer, s.deliverer), COALESCE(sd.heartbeat_at, s.deliverer_at),
					       s.pid, s.cwd, s.delivery_blocked, s.delivery_blocked_at, s.model,
					       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for
					FROM sessions s
					JOIN agents a ON a.id = s.agent_id
					JOIN machines m ON m.id = a.machine_id
					LEFT JOIN session_deliverers sd ON sd.session_id = s.id
					LEFT JOIN session_metrics sm ON sm.session_id = s.id
					WHERE s.agent_id = ANY($1::bigint[])
					  AND s.ended_at IS NULL
					  AND (
					    $2::boolean
					    OR m.owner_user_id = $3
					    OR EXISTS (
					      SELECT 1
					      FROM thread_participants tp
					      JOIN threads t ON t.id = tp.thread_id
					      WHERE tp.session_id = s.id
					        AND t.state = 'open'
					        AND (
					          t.owner_user_id = $3
					          OR EXISTS (
					            SELECT 1
					            FROM team_members tm
					            JOIN teams team ON team.id = tm.team_id
					            LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					            WHERE tm.team_id = t.team_id
					              AND tm.user_id = $3
					              AND COALESCE(mb.role, 'member') <> 'guest'
					          )
					        )
					    )
					  )
					ORDER BY s.agent_id ASC, s.id ASC
				`, agentIDs, actor.PlatformAdmin, actor.UserID); sErr == nil {
					for sRows.Next() {
						var pr psRow
						if err := sRows.Scan(
							&pr.agentID, &pr.sid, &pr.code, &pr.role, &pr.adapter, &pr.sKey, &pr.startedAt, &pr.lastSeen,
							&pr.wakeMode, &pr.deliverer, &pr.heartbeatAt,
							&pr.pid, &pr.cwd, &pr.delivBlocked, &pr.delivBlockedAt, &pr.model,
							&pr.ctxUsed, &pr.ctxMax, &pr.mNature, &pr.mState, &pr.mReason, &pr.mMeasuredAt, &pr.mMeasuredFor,
						); err == nil {
							openSessionsByAgent[pr.agentID] = append(openSessionsByAgent[pr.agentID], pr)
							allOpenIDs = append(allOpenIDs, pr.sid)
						}
					}
					sRows.Close()
				}
			}

			var presences map[int64]ports.SessionPresence
			if rt.deps.Orchestration != nil && len(allOpenIDs) > 0 {
				presences = rt.deps.Orchestration.GetSessionPresences(r.Context(), allOpenIDs)
			}
			pulseMachineIDs := make([]int64, 0, len(aList))
			seenPulseMach := make(map[int64]struct{}, len(aList))
			for _, ar := range aList {
				if ar.machineID > 0 {
					if _, ok := seenPulseMach[ar.machineID]; !ok {
						seenPulseMach[ar.machineID] = struct{}{}
						pulseMachineIDs = append(pulseMachineIDs, ar.machineID)
					}
				}
			}
			toolOutages := loadActiveToolOutages(r.Context(), rt.deps.DB, pulseMachineIDs, now)
			sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, allOpenIDs)
			// Space filter. An own session: its project's spaces. Another user's
			// session: like the Network view, it stays while it takes part in no thread or in
			// one thread of the visible space.
			var foreignVisible map[int64]bool
			if contextMode != domain.SpaceKeyAll {
				foreignVisible = rt.pulseForeignSessionsVisible(r.Context(), actor.UserID, allOpenIDs, contextMode)
			}

			for _, ar := range aList {
				isOwned := ar.ownerUserID == actor.UserID
				if machineFilter != "" {
					if !isOwned || !strings.EqualFold(ar.mach, machineFilter) {
						continue
					}
				}
				if agentFilter != "" {
					matched := strings.EqualFold(ar.name, agentFilter) ||
						(isOwned && strings.EqualFold(ar.handle, agentFilter))
					if !matched {
						continue
					}
				}
				psList := openSessionsByAgent[ar.id]
				if contextMode != domain.SpaceKeyAll && len(psList) > 0 {
					kept := psList[:0:0]
					for _, pr := range psList {
						if isOwned && domain.SpaceSetVisible(sessSpaces[pr.sid], contextMode) ||
							!isOwned && foreignVisible[pr.sid] {
							kept = append(kept, pr)
						}
					}
					// An agent left with none of its sessions goes, and counts nowhere.
					if len(kept) == 0 {
						continue
					}
					psList = kept
				}
				if isOwned {
					if _, ok := byMachine[ar.mach]; !ok {
						machOrder = append(machOrder, ar.mach)
						byMachine[ar.mach] = map[string]any{
							"machine":   ar.mach,
							"kind":      ar.machKind,
							"agents":    []string{},
							"listening": 0,
						}
					}
					byMachine[ar.mach]["agents"] = append(byMachine[ar.mach]["agents"].([]string), ar.handle)
				}

				thCount := thCountByAgent[ar.id]
				endedCnt := endedCountByAgent[ar.id]
				sessList := make([]map[string]any, 0, len(psList))
				sessStates := make([]string, 0, len(psList))
				outage, hasOutage := toolOutages[toolOutageKey{
					machineID: ar.machineID,
					tool:      strings.ToLower(strings.TrimSpace(ar.agentType)),
				}]
				var discoObj any
				if hasOutage && isOwned {
					discoObj = map[string]any{
						"text":    outage.Text,
						"since":   nullableTime(outage.Since),
						"tool":    outage.Tool,
						"machine": outage.Machine,
					}
				}
				for _, pr := range psList {
					var presPtr *ports.SessionPresence
					if p, ok := presences[pr.sid]; ok {
						cp := p
						presPtr = &cp
					}
					liveState := deriveSessionLiveStateFull(now, sessionLiveStateInput{
						EndedAt:          nil,
						Deliverer:        pr.deliverer,
						HeartbeatAt:      pr.heartbeatAt,
						LastSeenAt:       &pr.lastSeen,
						Presence:         presPtr,
						HasDisconnection: hasOutage,
						DeliveryBlocked:  derefStrPtr(pr.delivBlocked),
					})
					sessStates = append(sessStates, liveState)
					if liveState == "listening" || liveState == "busy" {
						if isOwned {
							byMachine[ar.mach]["listening"] = byMachine[ar.mach]["listening"].(int) + 1
						}
					}
					hasDeliverer := pr.deliverer != nil && *pr.deliverer == "connector"
					effMode := "poll"
					wakeupReason := "no active push deliverer"
					if hasDeliverer && pr.wakeMode == "push" {
						effMode = "push"
						wakeupReason = "delivered by connector"
					}
					var lastPulseAt *time.Time
					var pulseState, presVal, presNote any
					var presAt *time.Time
					var inTurn *bool
					if presPtr != nil {
						lastPulseAt = presPtr.LastPulseAt
						if presPtr.PulseState != "" {
							pulseState = presPtr.PulseState
						}
						if presPtr.Presence != "" {
							presVal = presPtr.Presence
						}
						if isOwned && presPtr.PresenceNote != "" {
							presNote = presPtr.PresenceNote
						}
						presAt = presPtr.PresenceAt
						inTurn = presPtr.InTurn
					}
					sessKeyVal := pr.sKey
					pidVal := pr.pid
					cwdVal := pr.cwd
					var metricsVal any
					var delivBlockedVal any = deliveryBlockedToJSON(pr.delivBlocked, pr.delivBlockedAt)
					var delivererVal any = pr.deliverer
					if isOwned {
						metricsVal = buildSessionMetricsView(now, SessionMetricsInput{
							Model:          pr.model,
							AgentType:      ar.agentType,
							ContextUsed:    pr.ctxUsed,
							ContextMax:     pr.ctxMax,
							Nature:         pr.mNature,
							State:          pr.mState,
							Reason:         pr.mReason,
							MeasuredAt:     pr.mMeasuredAt,
							MeasuredFor:    pr.mMeasuredFor,
							InTurn:         inTurn,
							LastSeenAt:     &pr.lastSeen,
							DeclaredModels: lookupDeclaredModelsForSession(declaredModels, ar.machineID, ar.agentType),
						})
					} else {
						sessKeyVal = ""
						pidVal = nil
						cwdVal = nil
						delivBlockedVal = nil
						delivererVal = nil
					}
					sessList = append(sessList, map[string]any{
						"session_id":       pr.sid,
						"code":             pr.code,
						"role":             nullableString(pr.role),
						"state":            liveState,
						"in_turn":          inTurn,
						"wake_mode":        pr.wakeMode,
						"effective_mode":   effMode,
						"wakeup":           map[string]any{"mode": pr.wakeMode, "source": "declaration", "yes": hasDeliverer, "reason": wakeupReason},
						"adapter":          pr.adapter,
						"session_key":      sessKeyVal,
						"started_at":       pr.startedAt.UTC().Format(time.RFC3339Nano),
						"last_seen_at":     pr.lastSeen.UTC().Format(time.RFC3339Nano),
						"last_pulse_at":    nullableTime(lastPulseAt),
						"pulse_state":      pulseState,
						"waiting_until":    nil,
						"deliverer":        delivererVal,
						"last_read_at":     nil,
						"threads_listened": thCount,
						"relaunch_of":      nil,
						"relaunch_state":   "none",
						"relaunch_of_code": nil,
						"pid":              pidVal,
						"cwd":              cwdVal,
						"presence":         presVal,
						"presence_note":    presNote,
						"presence_at":      nullableTime(presAt),
						"metrics":          metricsVal,
						"end":              nil,
						"disconnection":    discoObj,
						"delivery_blocked": delivBlockedVal,
						"spaces":           nonNilStrings(sessSpaces[pr.sid].Keys),
						"all_spaces":       sessSpaces[pr.sid].AllSpaces,
					})
				}

				aState := rankPulseAgentState(sessStates)
				handleVal := ar.handle
				machVal := ar.mach
				repoVal := ar.repo
				if !isOwned {
					handleVal = ar.name
					machVal = ""
					repoVal = ""
				}
				items = append(items, map[string]any{
					"handle":           handleVal,
					"name":             ar.name,
					"machine":          machVal,
					"agent_type":       ar.agentType,
					"repo":             repoVal,
					"created_at":       ar.createdAt.UTC().Format(time.RFC3339Nano),
					"last_seen_at":     ar.lastSeen.UTC().Format(time.RFC3339Nano),
					"state":            aState,
					"threads_listened": thCount,
					"sessions":         sessList,
					"sessions_ended":   endedCnt,
				})
			}
		}
	}

	total := len(items)
	hasMore := false
	if limit > 0 && len(items) > limit {
		items = items[:limit]
		hasMore = true
	}
	machinesOut := make([]map[string]any, 0, len(machOrder))
	for _, m := range machOrder {
		machinesOut = append(machinesOut, byMachine[m])
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":            items,
		"total":            total,
		"has_more":         hasMore,
		"next_cursor":      nil,
		"machines":         machinesOut,
		"window_s":         45,
		"expire_after_h":   720,
		"sessions_by_type": map[string]any{"zcode": map[string]any{"inactive_after_min": 60.0, "expire_after_h": 720.0}},
	})
}

func (rt *Router) handleGetSessionCapabilities(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Provide a valid session, machine, or operator credential.",
		))
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()

	// Fallback when no direct DB pool is wired (service-only unit tests).
	if rt.deps.DB == nil {
		detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, sessionID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		caps := defaultSessionCapabilitiesMap()
		wakeYes := detail.EndedAt == nil && strings.EqualFold(detail.WakeMode, "push")
		wakeReason := "no active push deliverer"
		if wakeYes {
			wakeReason = "delivered by connector"
			caps["agora/session.wake.push"] = map[string]any{
				"state":  "yes",
				"reason": nil,
				"level":  "session",
			}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"session_id":         detail.ID,
			"code":               detail.Code,
			"handle":             detail.Handle(),
			"agent_type":         detail.AgentType,
			"wake_mode":          detail.WakeMode,
			"wakeup":             map[string]any{"mode": detail.WakeMode, "source": "declaration", "yes": wakeYes, "reason": wakeReason},
			"waiting":            nil,
			"vocabulary_version": 2,
			"declaration":        nil,
			"source":             nil,
			"capabilities":       caps,
			"metrics":            nil,
			"launched":           []map[string]any{},
			"usage":              nil,
			"quota":              nil,
			"effort":             nil,
		})
		return
	}

	var (
		sid          int64
		code         string
		agentName    string
		agentType    string
		machineID    int64
		machineName  string
		ownerUserID  int64
		wakeMode     string
		startedAt    time.Time
		lastSeenAt   time.Time
		endedAt      *time.Time
		toolAccID    *int64
		model        *string
		reasoning    *string
		capsRaw      []byte
		deliverer    *string
		ctxUsed      *int
		ctxMax       *int
		tokIn        *int64
		tokOut       *int64
		tokCacheR    *int64
		tokCacheW    *int64
		tokReqs      *int
		tokAt        *time.Time
		mNature      *string
		mState       *string
		mReason      *string
		mMeasuredAt  *time.Time
		mMeasuredFor *time.Time
		machineCaps  []byte
		instCaps     []byte
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT s.id, s.code, a.name, a.agent_type,
		       m.id, m.name, m.owner_user_id,
		       s.wake_mode, s.started_at, s.last_seen_at, s.ended_at,
		       s.tool_account_id, s.model, s.reasoning, s.capabilities,
		       COALESCE(sd.deliverer, s.deliverer),
		       sm.context_used, sm.context_max,
		       sm.tokens_input, sm.tokens_output, sm.tokens_cache_read, sm.tokens_cache_write,
		       sm.tokens_request_count, sm.tokens_at,
		       sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
		       m.capabilities, inst.capabilities
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN installations inst ON inst.machine_id = m.id AND LOWER(inst.tool) = LOWER(a.agent_type)
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = $1
	`, sessionID).Scan(
		&sid, &code, &agentName, &agentType,
		&machineID, &machineName, &ownerUserID,
		&wakeMode, &startedAt, &lastSeenAt, &endedAt,
		&toolAccID, &model, &reasoning, &capsRaw,
		&deliverer,
		&ctxUsed, &ctxMax,
		&tokIn, &tokOut, &tokCacheR, &tokCacheW,
		&tokReqs, &tokAt,
		&mNature, &mState, &mReason, &mMeasuredAt, &mMeasuredFor,
		&machineCaps, &instCaps,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Unknown session %d.", sessionID),
				"List live sessions with GET /api/v3/machines.",
			).WithResource("session", sessionID))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("query session capabilities %d: %w", sessionID, err))
		return
	}

	// Hide sessions belonging to another user (404, no enumeration), even for platform admins.
	if ownerUserID > 0 && actor.UserID > 0 && ownerUserID != actor.UserID {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(
			apiv3.CodeUnknownSession,
			fmt.Sprintf("Unknown session %d.", sessionID),
			"List live sessions with GET /api/v3/machines.",
		).WithResource("session", sessionID))
		return
	}

	var resolvedAccID int64
	var accProvider, accLabel string
	var accCaps []byte
	if toolAccID != nil && *toolAccID > 0 {
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT id, provider, label, capabilities FROM tool_accounts WHERE id = $1
		`, *toolAccID).Scan(&resolvedAccID, &accProvider, &accLabel, &accCaps)
	} else if prov := domain.ProviderOfTool(agentType); prov != "" && ownerUserID > 0 {
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT id, provider, label, capabilities
			FROM tool_accounts
			WHERE owner_user_id = $1 AND lower(provider) = lower($2)
			ORDER BY id ASC
			LIMIT 1
		`, ownerUserID, prov).Scan(&resolvedAccID, &accProvider, &accLabel, &accCaps)
	}

	handle := agentName + "@" + machineName
	caps, declObj, sourceVal := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps:      capsRaw,
		InstallationCaps: instCaps,
		MachineCaps:      machineCaps,
		AccountCaps:      accCaps,
		HasAccount:       resolvedAccID > 0,
		EndedAt:          endedAt,
		Deliverer:        deliverer,
	})

	hasDeliverer := endedAt == nil && deliverer != nil && *deliverer == "connector"
	wakeSource := "declaration"
	wakeReason := "no active push deliverer"
	wakeYes := hasDeliverer
	if endedAt != nil {
		wakeSource = "ended"
		wakeReason = "session has ended"
		wakeYes = false
	} else if wc, ok := caps["agora/session.wake.push"].(map[string]any); ok {
		if st, _ := wc["state"].(string); st == "yes" {
			wakeYes = true
			wakeSource = "connector"
			wakeReason = "delivered by connector"
		} else if st == "no" {
			if r, _ := wc["reason"].(string); r != "" && r != "not declared: no active connector" {
				wakeYes = false
				wakeSource = "connector"
				wakeReason = r
			}
		}
	}
	wakeupObj := map[string]any{
		"mode":   wakeMode,
		"source": wakeSource,
		"yes":    wakeYes,
		"reason": wakeReason,
	}

	var inTurn *bool
	if rt.deps.Orchestration != nil {
		if presences := rt.deps.Orchestration.GetSessionPresences(r.Context(), []int64{sid}); presences != nil {
			if p, ok := presences[sid]; ok {
				inTurn = p.InTurn
			}
		}
	}

	instModels := loadInstallationDeclaredModels(r.Context(), rt.deps.DB, []int64{machineID})

	metricsView := buildSessionMetricsView(now, SessionMetricsInput{
		Model:          model,
		AgentType:      agentType,
		ContextUsed:    ctxUsed,
		ContextMax:     ctxMax,
		Nature:         mNature,
		State:          mState,
		Reason:         mReason,
		MeasuredAt:     mMeasuredAt,
		MeasuredFor:    mMeasuredFor,
		InTurn:         inTurn,
		LastSeenAt:     &lastSeenAt,
		DeclaredModels: lookupDeclaredModelsForSession(instModels, machineID, agentType),
	})

	var usageObj any
	if tokIn != nil || tokOut != nil || tokCacheR != nil || tokCacheW != nil || tokReqs != nil {
		usageObj = map[string]any{
			"input":       derefInt64Ptr(tokIn),
			"output":      derefInt64Ptr(tokOut),
			"cache_read":  derefInt64Ptr(tokCacheR),
			"cache_write": derefInt64Ptr(tokCacheW),
			"requests":    derefIntPtr(tokReqs),
			"at":          nullableTime(tokAt),
		}
	}

	var effortObj any
	if reasoning != nil && strings.TrimSpace(*reasoning) != "" {
		effortObj = map[string]any{
			"level":  strings.TrimSpace(*reasoning),
			"source": "measured",
		}
	}

	var quotaObj any
	if resolvedAccID > 0 {
		if qRows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT scope, window_name, utilization, resets_at, measured_at
			FROM quotas
			WHERE tool_account_id = $1
			ORDER BY scope ASC, window_name ASC
		`, resolvedAccID); qErr == nil {
			type qEntry struct {
				measuredAt time.Time
				payload    map[string]any
			}
			byKey := make(map[string]qEntry)
			keys := make([]string, 0)
			for qRows.Next() {
				var sc, wn string
				var util *float64
				var resetsAt *time.Time
				var measuredAt time.Time
				if qRows.Scan(&sc, &wn, &util, &resetsAt, &measuredAt) == nil {
					normSc := strings.ToLower(strings.TrimSpace(sc))
					normW := normalizeQuotaWindow(wn)
					k := normSc + "\x00" + normW
					item := qEntry{
						measuredAt: measuredAt.UTC(),
						payload: map[string]any{
							"scope":       normSc,
							"window":      normW,
							"utilization": util,
							"unit":        quotaUnit(normW),
							"resets_at":   formatTimePtr(resetsAt),
							"measured_at": measuredAt.UTC().Format(time.RFC3339Nano),
						},
					}
					if prev, ok := byKey[k]; !ok {
						byKey[k] = item
						keys = append(keys, k)
					} else if item.measuredAt.After(prev.measuredAt) {
						byKey[k] = item
					}
				}
			}
			qRows.Close()
			wins := make([]map[string]any, 0, len(keys))
			for _, k := range keys {
				wins = append(wins, byKey[k].payload)
			}
			quotaObj = map[string]any{
				"provider":     accProvider,
				"tool_account": accLabel,
				"windows":      wins,
			}
		}
	}

	launched := make([]map[string]any, 0)
	if lRows, lErr := rt.deps.DB.Query(r.Context(), `
		SELECT act.id, act.target_session_id, ls.code, ls.role,
		       act.origin_thread_id, t.subject, act.requested_at, ls.last_seen_at
		FROM actions act
		LEFT JOIN sessions ls ON ls.id = act.target_session_id
		LEFT JOIN threads t ON t.id = act.origin_thread_id
		WHERE act.requester_session_id = $1
		  AND act.type IN ('agora/host.session.spawn', 'launch', 'spawn')
		  AND act.state IN ('requested', 'pending', 'in_progress', 'done')
		  AND (ls.id IS NULL OR ls.ended_at IS NULL)
		ORDER BY act.requested_at ASC
	`, sid); lErr == nil {
		for lRows.Next() {
			var (
				actID       int64
				targetSID   *int64
				targetCode  *string
				targetRole  *string
				threadID    *int64
				threadSubj  *string
				requestedAt time.Time
				lastAct     *time.Time
			)
			if lRows.Scan(&actID, &targetSID, &targetCode, &targetRole, &threadID, &threadSubj, &requestedAt, &lastAct) == nil {
				var threadObj any
				if threadID != nil && *threadID > 0 {
					threadObj = map[string]any{
						"id":      *threadID,
						"subject": derefStrPtr(threadSubj),
					}
				}
				lastActivity := requestedAt.UTC()
				if lastAct != nil && lastAct.After(lastActivity) {
					lastActivity = lastAct.UTC()
				}
				launched = append(launched, map[string]any{
					"action_id":     actID,
					"session_id":    targetSID,
					"code":          targetCode,
					"role":          targetRole,
					"thread":        threadObj,
					"since":         requestedAt.UTC().Format(time.RFC3339Nano),
					"declared":      targetSID != nil && *targetSID > 0,
					"last_activity": lastActivity.Format(time.RFC3339Nano),
				})
			}
		}
		lRows.Close()
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":         sid,
		"code":               code,
		"handle":             handle,
		"agent_type":         agentType,
		"wake_mode":          wakeMode,
		"wakeup":             wakeupObj,
		"waiting":            nil,
		"vocabulary_version": 2,
		"declaration":        declObj,
		"source":             sourceVal,
		"capabilities":       caps,
		"metrics":            metricsView,
		"launched":           launched,
		"usage":              usageObj,
		"quota":              quotaObj,
		"effort":             effortObj,
	})
}

type effectiveCapabilitiesInput struct {
	SessionCaps      []byte
	InstallationCaps []byte
	MachineCaps      []byte
	AccountCaps      []byte
	HasAccount       bool
	EndedAt          *time.Time
	Deliverer        *string
}

func extractDeclarationMaps(raw []byte) (hostMap, presentMap, missingMap map[string]any) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil || len(root) == 0 {
		return nil, nil, nil
	}
	hostMap = root
	if nested, ok := root["poste"].(map[string]any); ok {
		hostMap = nested
	} else if nested, ok := root["host"].(map[string]any); ok {
		hostMap = nested
	}
	presentMap, _ = hostMap["present"].(map[string]any)
	if presentMap == nil {
		presentMap, _ = hostMap["presentes"].(map[string]any)
	}
	missingMap, _ = hostMap["missing"].(map[string]any)
	if missingMap == nil {
		missingMap, _ = hostMap["absentes"].(map[string]any)
	}
	return hostMap, presentMap, missingMap
}

func applyCapabilityScopeDeclaration(caps map[string]any, scope string, raw []byte, allowAnyScope bool) (declaredKeys map[string]bool) {
	declaredKeys = make(map[string]bool)
	_, presentMap, missingMap := extractDeclarationMaps(raw)
	for k, rawVal := range presentMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		entry := map[string]any{
			"state":  "yes",
			"reason": nil,
			"level":  capabilityLevel(k),
		}
		if vm, ok := rawVal.(map[string]any); ok {
			if via := stringFromAnyMap(vm, "via"); via != "" {
				entry["via"] = via
			}
			if rel := normalizeReliability(stringFromAnyMap(vm, "reliability", "fiabilite")); rel != "" {
				entry["reliability"] = rel
			}
			if prec := stringFromAnyMap(vm, "precision"); prec != "" {
				entry["precision"] = prec
			}
			if modes, ok := vm["modes"]; ok && modes != nil {
				entry["modes"] = modes
			}
		}
		caps[k] = entry
	}
	for k, rawVal := range missingMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		reason, _ := rawVal.(string)
		caps[k] = map[string]any{
			"state":  "no",
			"reason": reason,
			"level":  capabilityLevel(k),
		}
	}
	return declaredKeys
}

func buildSessionEffectiveCapabilitiesFull(in effectiveCapabilitiesInput) (map[string]any, any, any) {
	caps := defaultSessionCapabilitiesMap()
	var declObj any
	var sourceVal any

	if hostMap, presentMap, _ := extractDeclarationMaps(in.SessionCaps); hostMap != nil {
		toolVal := stringFromAnyMap(hostMap, "tool", "outil")
		verVal := stringFromAnyMap(hostMap, "version")
		declAt := stringFromAnyMap(hostMap, "declared_at", "declare_le")
		contractVal := hostMap["contract"]
		if contractVal == nil {
			contractVal = hostMap["contrat"]
		}
		if toolVal != "" || verVal != "" || declAt != "" || presentMap != nil || hostMap["missing"] != nil || hostMap["absentes"] != nil {
			declObj = map[string]any{
				"tool":        nullableString(toolVal),
				"version":     nullableString(verVal),
				"contract":    contractVal,
				"declared_at": nullableString(declAt),
			}
			sourceVal = "connector"
		}
	}

	// Ended sessions have zero effective capabilities.
	if in.EndedAt != nil {
		for k := range caps {
			caps[k] = map[string]any{
				"state":  "no",
				"reason": "session has ended",
				"level":  "session",
			}
		}
		return caps, declObj, sourceVal
	}

	// Apply the 3 parent scopes first: installation, machine, tool_account.
	applyCapabilityScopeDeclaration(caps, "installation", in.InstallationCaps, false)
	applyCapabilityScopeDeclaration(caps, "machine", in.MachineCaps, false)
	if !in.HasAccount {
		for k := range caps {
			if capabilityLevel(k) == "tool_account" {
				caps[k] = map[string]any{
					"state":  "no",
					"reason": "no account attached to this session",
					"level":  "tool_account",
				}
			}
		}
	} else {
		applyCapabilityScopeDeclaration(caps, "tool_account", in.AccountCaps, false)
	}

	// Apply session-level declaration (also honors any keys explicitly declared on the session row).
	sessionDeclared := applyCapabilityScopeDeclaration(caps, "session", in.SessionCaps, true)

	// Only fall back to connector-inferred push wake when the connector's session
	// declaration did not already settle agora/session.wake.push (preserving
	// explicit wake refusals such as IDE_TURN "receives on the next IDE turn").
	if !sessionDeclared["agora/session.wake.push"] && in.Deliverer != nil && *in.Deliverer == "connector" {
		caps["agora/session.wake.push"] = map[string]any{
			"state":  "yes",
			"reason": nil,
			"level":  "session",
		}
	}
	return caps, declObj, sourceVal
}

func buildSessionEffectiveCapabilities(capsRaw []byte, endedAt *time.Time, deliverer *string) (map[string]any, any, any) {
	return buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps: capsRaw,
		EndedAt:     endedAt,
		Deliverer:   deliverer,
	})
}

func capabilityLevel(key string) string {
	switch key {
	case "agora/host.session.spawn", "agora/session.terminate", "agora/session.effort.set", "agora/host.sessions.list":
		return "installation"
	case "agora/host.fs.browse":
		return "machine"
	case "agora/account.quota.read", "agora/account.models.list":
		return "tool_account"
	default:
		return "session"
	}
}

func derefInt64Ptr(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefIntPtr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
