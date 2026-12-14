package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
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
	return domain.ParseActionLaunchLevel(paramsRaw)
}

func (rt *Router) requestedSessionLevels(ctx context.Context, sessionIDs []int64) map[int64]string {
	out := make(map[int64]string)
	if rt.deps.DB == nil || len(sessionIDs) == 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, a.parameters
		FROM sessions s
		JOIN actions a ON a.id = s.spawn_action_id
		WHERE s.id = ANY($1::bigint[])
		  AND a.parameters IS NOT NULL
	`, sessionIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID int64
		var params []byte
		if rows.Scan(&sessionID, &params) == nil {
			if level := domain.ParseActionLaunchLevel(params); level != "" {
				out[sessionID] = level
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
	case "repository", "root", "trusted_root":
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
