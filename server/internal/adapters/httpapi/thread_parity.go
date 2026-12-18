package httpapi

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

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
	AgentID                         int64
	Handle                          string
	Name                            string
	DisplayName                     string
	PublicName                      string
	PublicNameSource                string
	OwnerDisplayName                string
	PublicRef                       string
	Machine                         string
	AgentType                       string
	Repo                            string
	OwnerUserID                     int64
	SessionID, ToolAccountID        *int64
	SessionCode, SessionRole, Model *string
	AccountProvider, AccountLabel   string
}

func (a agentIdentityRow) publicNameForForeign() string {
	if s := strings.TrimSpace(a.PublicName); s != "" {
		return s
	}
	return domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
		OwnerDisplayName: a.OwnerDisplayName,
		AgentType:        a.AgentType,
	}).Name
}

func (a agentIdentityRow) publicNameSourceForForeign() string {
	if s := strings.TrimSpace(a.PublicNameSource); s != "" {
		return s
	}
	return domain.PublicNameSourceFallback
}

func (a agentIdentityRow) publicRefForForeign() string {
	if s := strings.TrimSpace(a.PublicRef); s != "" {
		return s
	}
	return domain.FormatPublicAgentRef(a.AgentID)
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

func isForeignOwner(viewerUserID, ownerUserID int64) bool {
	return viewerUserID > 0 && ownerUserID > 0 && ownerUserID != viewerUserID
}

func (a agentIdentityRow) toJSONForViewer(viewerUserID int64) map[string]any {
	out := a.toJSON()
	isGuest := isGatewayParticipant(a.AgentType, a.Machine, a.Handle)
	if isForeignOwner(viewerUserID, a.OwnerUserID) {
		if !isHumanAgentType(a.AgentType) && !isGuest {
			pub := a.publicNameForForeign()
			out["handle"] = nil
			out["name"] = pub
			out["display_name"] = pub
			out["public_name_source"] = a.publicNameSourceForForeign()
			if a.OwnerDisplayName != "" {
				out["owner_display_name"] = a.OwnerDisplayName
			}
			if ref := a.publicRefForForeign(); ref != "" {
				out["ref"] = ref
			}
			out["session_code"] = nil
		}
		out["machine"] = nil
		out["repo"] = nil
		out["external"] = true
		out["externe"] = true
	} else if isGuest {
		out["external"] = true
		out["externe"] = true
	} else {
		applyOwnedSessionQuadruplet(out, true, "", a.ToolAccountID, a.AccountProvider, a.AccountLabel, a.Model)
	}
	return out
}

func maskReactionsForViewer(list []domain.Reaction, viewerUserID int64, agentsMap map[int64]agentIdentityRow) []domain.Reaction {
	if len(list) == 0 || viewerUserID <= 0 {
		return list
	}
	out := make([]domain.Reaction, len(list))
	for i, r := range list {
		if ident, ok := agentsMap[r.AgentID]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			r.AgentName = ident.publicNameForForeign()
			r.MachineName = ""
			r.SessionCode = ""
		}
		out[i] = r
	}
	return out
}

// sanitizeSystemEventDataWithMasks names the agents of a line's event data field
// by field: the same handle can stand twice through two sessions of one agent,
// and each field reads the role of its own session (#943).
func sanitizeSystemEventDataWithMasks(data map[string]any, masks []domain.AgentTextMask) map[string]any {
	if len(data) == 0 || len(masks) == 0 {
		return data
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = sanitizeSystemEventValueWithMasks(v, masks, k)
	}
	return out
}

func sanitizeSystemEventValueWithMasks(v any, masks []domain.AgentTextMask, field string) any {
	switch tv := v.(type) {
	case string:
		return domain.SanitizeLineField(tv, masks, field)
	case map[string]any:
		return sanitizeSystemEventDataWithMasks(tv, masks)
	case []any:
		cp := make([]any, len(tv))
		for i, elem := range tv {
			cp[i] = sanitizeSystemEventValueWithMasks(elem, masks, field)
		}
		return cp
	case []string:
		cp := make([]string, len(tv))
		for i, s := range tv {
			cp[i] = domain.SanitizeLineField(s, masks, field)
		}
		return cp
	default:
		return v
	}
}

func maskSignatureForViewer(sig string, own bool) string {
	if own || sig == "" {
		return sig
	}
	if strings.HasPrefix(sig, "operateur:") || strings.HasPrefix(sig, "operator:") {
		return "operator"
	}
	if idx := strings.LastIndexByte(sig, '@'); idx >= 0 {
		return sig[:idx]
	}
	return sig
}

// userSeesThreadSQL returns a SQL predicate enforcing personal ownership,
// team_visibility='participants', human participant membership, and Rule 12
// (machine owner visibility only for admitted liaison participations).
func userSeesThreadSQL(alias, userParam string) string {
	return fmt.Sprintf(`(
		(%[1]s.scope = 'personal' AND %[1]s.owner_user_id = %[2]s)
		OR (
			%[1]s.scope = 'team'
			AND %[1]s.team_id IS NOT NULL
			AND (
				(COALESCE(%[1]s.team_visibility, 'team') = 'team' AND EXISTS (
					SELECT 1
					FROM team_members tm
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tm.team_id = %[1]s.team_id
					  AND tm.user_id = %[2]s
					  AND COALESCE(mb.role, 'member') <> 'guest'
				))
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN team_members tm ON tm.team_id = %[1]s.team_id AND tm.user_id = %[2]s
					WHERE tp.thread_id = %[1]s.id
					  AND pa.agent_type IN ('human', 'humain')
					  AND pa.user_id = %[2]s
				)
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN machines pm ON pm.id = pa.machine_id
					JOIN availabilities av ON av.agent_id = pa.id
					                       AND av.team_id = %[1]s.team_id
					                       AND av.liaison_session_id = tp.session_id
					                       AND av.revoked_at IS NULL
					                       AND (av.expires_at IS NULL OR av.expires_at > now())
					JOIN team_members tm ON tm.team_id = %[1]s.team_id AND tm.user_id = pm.owner_user_id
					JOIN teams team ON team.id = tm.team_id
					LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
					WHERE tp.thread_id = %[1]s.id
					  AND pa.agent_type NOT IN ('human', 'humain')
					  AND pm.owner_user_id = %[2]s
					  AND tp.session_id IS NOT NULL
					  AND COALESCE(mb.role, 'member') <> 'guest'
				)
			)
		)
	)`, alias, userParam)
}

func isHumanAgentType(t string) bool {
	return t == "human"
}

const (
	gatewayActiveWindow = 120 * time.Second
	gatewaySilentWindow = 15 * time.Minute
)

// uiGatewayPresence is the public presence object of a code gateway (guest):
// all four keys are always on the wire, the nullable ones as null.
type uiGatewayPresence struct {
	State    string `json:"state"`
	SinceS   *int64 `json:"since_s"`
	PaceS    *int64 `json:"pace_s"`
	ReadUpto int64  `json:"read_up_to"`
}

func buildGatewayPresence(seenAt, prevCallAt *time.Time, readUpto int64, now time.Time) *uiGatewayPresence {
	if seenAt == nil {
		return &uiGatewayPresence{State: "never", ReadUpto: readUpto}
	}
	sinceDur := now.Sub(*seenAt)
	if sinceDur < 0 {
		sinceDur = 0
	}
	sinceS := int64((sinceDur + time.Second/2) / time.Second)
	var paceS *int64
	if prevCallAt != nil {
		paceDur := seenAt.Sub(*prevCallAt)
		if paceDur < 0 {
			paceDur = 0
		}
		p := int64((paceDur + time.Second/2) / time.Second)
		paceS = &p
	}
	state := "silent"
	switch {
	case sinceDur < gatewayActiveWindow:
		state = "active"
	case sinceDur < gatewaySilentWindow:
		state = "seen"
	}
	return &uiGatewayPresence{
		State:    state,
		SinceS:   &sinceS,
		PaceS:    paceS,
		ReadUpto: readUpto,
	}
}

func isGatewayParticipant(agentType, machine, handle string) bool {
	switch strings.ToLower(strings.TrimSpace(agentType)) {
	case "guest", "invite", "gateway":
		return true
	}
	if strings.EqualFold(strings.TrimSpace(machine), "gateway") {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(handle)), "@gateway")
}

func formatAgentTypeV3(t string) string {
	return t
}

type sessionRuntimeRow struct {
	code                      string
	role                      string
	machineID                 int64
	agentType                 string
	endedAt                   *time.Time
	lastSeenAt                time.Time
	model                     *string
	reasoning                 *string
	deliverer                 *string
	delivererAt               *time.Time
	heartbeatAt               *time.Time
	caps                      []byte
	ctxUsed                   *int
	ctxMax                    *int
	mNature                   *string
	mState                    *string
	mReason                   *string
	mMeasuredAt, mMeasuredFor *time.Time
	toolAccountID             *int64
	provider, accountLabel    string
	declaredModels            []DeclaredModelWindow
	presence                  *ports.SessionPresence
	deliveryBlocked           string
	hasDisconnection          bool
}

func (rt *Router) lookupAgentIdentities(ctx context.Context, viewerUserID int64, agentIDs []int64, sessionIDs []int64) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	agents := make(map[int64]agentIdentityRow)
	sessInfo := make(map[int64]sessionRuntimeRow)
	if rt.deps.DB == nil {
		return agents, sessInfo
	}
	if len(agentIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.id,
			       CASE
			         WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name)
			         WHEN a.agent_type IN ('guest', 'invite') THEN COALESCE(NULLIF(gw.name, ''), a.name)
			         ELSE a.name
			       END,
			       CASE
			         WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name)
			         WHEN a.agent_type IN ('guest', 'invite') THEN COALESCE(NULLIF(gw.name, ''), '')
			         ELSE ''
			       END,
			       m.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       COALESCE(a.user_id, m.owner_user_id, 0),
			       COALESCE(NULLIF(ou.display_name, ''), ou.login, '')
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users u ON u.id = a.user_id
			LEFT JOIN users ou ON ou.id = m.owner_user_id
			LEFT JOIN LATERAL (
				SELECT g.name
				FROM gateways g
				WHERE g.agent_id = a.id
				ORDER BY g.id DESC
				LIMIT 1
			) gw ON TRUE
			WHERE a.id = ANY($1::bigint[])
		`, agentIDs)
		var foreignIDs []int64
		if err == nil {
			for rows.Next() {
				var id int64
				var row agentIdentityRow
				if err := rows.Scan(&id, &row.Name, &row.DisplayName, &row.Machine, &row.AgentType, &row.Repo, &row.Handle, &row.OwnerUserID, &row.OwnerDisplayName); err == nil {
					row.AgentID = id
					row.AgentType = formatAgentTypeV3(row.AgentType)
					agents[id] = row
					if isForeignOwner(viewerUserID, row.OwnerUserID) && !isHumanAgentType(row.AgentType) && !isGatewayParticipant(row.AgentType, row.Machine, row.Handle) {
						foreignIDs = append(foreignIDs, id)
					}
				}
			}
			rows.Close()
		}
		if len(foreignIDs) > 0 {
			pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
			for id, pn := range pubNames {
				if row, ok := agents[id]; ok {
					row.PublicName = pn.Name
					row.PublicNameSource = pn.Source
					if row.OwnerDisplayName == "" {
						row.OwnerDisplayName = pn.Owner
					}
					agents[id] = row
				}
			}
		}
	}
	if len(sessionIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, COALESCE(s.code, ''), COALESCE(s.role, ''),
			       a.machine_id, a.agent_type,
			       s.ended_at, s.last_seen_at, s.model, s.reasoning,
			       COALESCE(sd.deliverer, s.deliverer), s.deliverer_at, COALESCE(sd.heartbeat_at, s.deliverer_at),
			       s.capabilities,
			       sm.context_used, sm.context_max, sm.nature, sm.metric_state, sm.metric_reason, sm.measured_at, sm.measured_for,
			       COALESCE(s.delivery_blocked, ''), s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, '')
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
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
					&sr.endedAt, &sr.lastSeenAt, &sr.model, &sr.reasoning,
					&sr.deliverer, &sr.delivererAt, &sr.heartbeatAt,
					&sr.caps,
					&sr.ctxUsed, &sr.ctxMax, &sr.mNature, &sr.mState, &sr.mReason, &sr.mMeasuredAt, &sr.mMeasuredFor,
					&sr.deliveryBlocked, &sr.toolAccountID, &sr.provider, &sr.accountLabel,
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
			outages := rt.loadActiveToolOutages(ctx, machIDs, rt.deps.Clock.Now().UTC())
			for sid, sr := range sessInfo {
				if _, has := outages[toolOutageKey{machineID: sr.machineID, tool: strings.ToLower(strings.TrimSpace(sr.agentType))}]; has {
					sr.hasDisconnection = true
					sessInfo[sid] = sr
				}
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

// lookupThreadListIdentities fetches only the agent and session fields needed
// by thread list views (skipping session_deliverers, session_metrics, and
// installation model windows).
func (rt *Router) lookupThreadListIdentities(ctx context.Context, viewerUserID int64, agentIDs []int64, sessionIDs []int64) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	agents := make(map[int64]agentIdentityRow, len(agentIDs))
	sessInfo := make(map[int64]sessionRuntimeRow, len(sessionIDs))
	if rt.deps.DB == nil {
		return agents, sessInfo
	}
	if len(agentIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.id,
			       CASE
			         WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name)
			         WHEN a.agent_type IN ('guest', 'invite') THEN COALESCE(NULLIF(gw.name, ''), a.name)
			         ELSE a.name
			       END,
			       CASE
			         WHEN a.agent_type IN ('human', 'humain') THEN COALESCE(NULLIF(u.display_name, ''), a.name)
			         WHEN a.agent_type IN ('guest', 'invite') THEN COALESCE(NULLIF(gw.name, ''), '')
			         ELSE ''
			       END,
			       m.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'),
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       COALESCE(a.user_id, m.owner_user_id, 0),
			       COALESCE(NULLIF(ou.display_name, ''), ou.login, '')
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users u ON u.id = a.user_id
			LEFT JOIN users ou ON ou.id = m.owner_user_id
			LEFT JOIN LATERAL (
				SELECT g.name
				FROM gateways g
				WHERE g.agent_id = a.id
				ORDER BY g.id DESC
				LIMIT 1
			) gw ON TRUE
			WHERE a.id = ANY($1::bigint[])
		`, agentIDs)
		var foreignIDs []int64
		if err == nil {
			for rows.Next() {
				var id int64
				var row agentIdentityRow
				if err := rows.Scan(&id, &row.Name, &row.DisplayName, &row.Machine, &row.AgentType, &row.Repo, &row.Handle, &row.OwnerUserID, &row.OwnerDisplayName); err == nil {
					row.AgentID = id
					row.AgentType = formatAgentTypeV3(row.AgentType)
					agents[id] = row
					if isForeignOwner(viewerUserID, row.OwnerUserID) && !isHumanAgentType(row.AgentType) && !isGatewayParticipant(row.AgentType, row.Machine, row.Handle) {
						foreignIDs = append(foreignIDs, id)
					}
				}
			}
			rows.Close()
		}
		if len(foreignIDs) > 0 {
			pubNames := rt.resolvePublicAgentNames(ctx, foreignIDs, nil)
			for id, pn := range pubNames {
				if row, ok := agents[id]; ok {
					row.PublicName = pn.Name
					row.PublicNameSource = pn.Source
					if row.OwnerDisplayName == "" {
						row.OwnerDisplayName = pn.Owner
					}
					agents[id] = row
				}
			}
		}
	}
	if len(sessionIDs) > 0 {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, COALESCE(s.code, ''), COALESCE(s.role, ''), s.model, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, '')
			FROM sessions s
			LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
			WHERE s.id = ANY($1::bigint[])
		`, sessionIDs)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int64
				var sr sessionRuntimeRow
				if err := rows.Scan(&id, &sr.code, &sr.role, &sr.model, &sr.toolAccountID, &sr.provider, &sr.accountLabel); err == nil {
					sessInfo[id] = sr
				}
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
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessionIDs)
	// One grouped read for the whole thread (#895).
	deliveryStates := rt.loadAnswerReadings(ctx, sessionIDs)
	var teamsMap map[int64]threadTeamMeta
	var teamAvailRefs map[int64]string
	if th.Scope == "team" && th.TeamID != nil && *th.TeamID > 0 {
		teamsMap = rt.lookupThreadTeams(ctx, []int64{*th.TeamID})
		teamAvailRefs = rt.lookupAgentAvailabilityRefs(ctx, *th.TeamID, agentIDs)
		for id, ref := range teamAvailRefs {
			if row, ok := agentsMap[id]; ok {
				row.PublicRef = ref
				agentsMap[id] = row
			}
		}
	}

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
		createdByObj = ident.toJSONForViewer(actor.UserID)
	}

	humanAgentID := int64(0)
	humanName := ""
	guests := make([]map[string]any, 0)
	activeWakeups := make([]map[string]any, 0)
	endedWakeups := make([]map[string]any, 0)
	tintSlots := make(map[string]int)
	tintColors := make(map[string]string)

	if rt.deps.DB != nil {
		if actor.UserID > 0 {
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT COALESCE(display_name, login) FROM users WHERE id = $1
			`, actor.UserID).Scan(&humanName)
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain') ORDER BY id ASC LIMIT 1
			`, actor.UserID).Scan(&humanAgentID)
		}

		// Load repo color slots and custom hex colors scoped to the authenticated user.
		if actor.UserID > 0 {
			if rows, err := rt.deps.DB.Query(ctx, `
				SELECT repo, slot, color FROM repo_colors WHERE owner_user_id = $1 ORDER BY repo ASC
			`, actor.UserID); err == nil {
				defer rows.Close()
				for rows.Next() {
					var repo string
					var slot int
					var hexColor *string
					if err := rows.Scan(&repo, &slot, &hexColor); err == nil {
						tintSlots[repo] = slot
						if hexColor != nil && *hexColor != "" {
							tintColors[repo] = *hexColor
						}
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
			         ELSE 'to_activate'
			       END,
			       expires_at, activated_at, last_seen_at, previous_call_at,
			       CASE WHEN include_history THEN 'tout' ELSE 'depuis' END,
			       COALESCE(read_up_to, 0),
			       COALESCE(permissions, 'read_write')
			FROM gateways
			WHERE thread_id = $1 AND revoked_at IS NULL
			ORDER BY id ASC
		`, th.ID); err == nil {
			defer rows.Close()
			for rows.Next() {
				var name, state, hist, perms string
				var expiresAt time.Time
				var activatedAt, seenAt, prevCallAt *time.Time
				var readUpto int64
				if err := rows.Scan(&name, &state, &expiresAt, &activatedAt, &seenAt, &prevCallAt, &hist, &readUpto, &perms); err == nil {
					var presence any
					if activatedAt != nil {
						presence = buildGatewayPresence(seenAt, prevCallAt, readUpto, now)
					}
					guests = append(guests, map[string]any{
						"name":         name,
						"state":        state,
						"expires_on":   expiresAt.UTC().Format(time.RFC3339Nano),
						"activated_at": nullableTime(activatedAt),
						"seen_at":      nullableTime(seenAt),
						"history":      hist,
						"permissions":  perms,
						"presence":     presence,
					})
				}
			}
		}

		// Load wakeups on this thread.
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT w.number, w.thread_id, w.body, w.state, w.first_fire_at,
			       w.interval_seconds, COALESCE(w.days, ''), w.ends_at, w.next_fire_at, w.fire_count,
			       w.last_fired_at, w.last_delivered_count, w.set_at, w.end_reason, w.finished_at,
			       COALESCE(a.id, 0),
			       CASE
			         WHEN a.id IS NULL THEN ''
			         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
			         ELSE a.name || '@' || m.name
			       END,
			       COALESCE(a.name, ''),
			       COALESCE(a.agent_type, ''),
			       COALESCE(a.user_id, m.owner_user_id, 0),
			       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
			       COALESCE(s.code, '')
			FROM wakeups w
			LEFT JOIN agents a ON a.id = w.set_by_agent
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users ou ON ou.id = COALESCE(a.user_id, m.owner_user_id)
			LEFT JOIN sessions s ON s.id = w.set_by_session
			WHERE w.thread_id = $1
			ORDER BY w.number ASC
		`, th.ID); err == nil {
			defer rows.Close()
			nowWake := rt.deps.Clock.Now().UTC()
			type rawWake struct {
				number, tid, setByAgentID, setByOwnerID int64
				body, state, days, setBy, setByName     string
				setByType, setByOwnerName, setBySess    string
				firstAt, endsAt, setAt                  time.Time
				intervalSec, lastDeliveredCount         *int
				nextAt, lastAt, finishedAt              *time.Time
				fireCount                               int
				endReason                               *string
			}
			var rawWakes []rawWake
			var foreignWakeAgentIDs []int64
			for rows.Next() {
				var rw rawWake
				if err := rows.Scan(
					&rw.number, &rw.tid, &rw.body, &rw.state, &rw.firstAt,
					&rw.intervalSec, &rw.days, &rw.endsAt, &rw.nextAt, &rw.fireCount,
					&rw.lastAt, &rw.lastDeliveredCount, &rw.setAt, &rw.endReason, &rw.finishedAt,
					&rw.setByAgentID, &rw.setBy, &rw.setByName, &rw.setByType, &rw.setByOwnerID, &rw.setByOwnerName, &rw.setBySess,
				); err == nil {
					if rw.setByAgentID > 0 && isForeignOwner(actor.UserID, rw.setByOwnerID) && !isHumanAgentType(rw.setByType) && !domain.IsGuestAgentType(rw.setByType) {
						if _, ok := agentsMap[rw.setByAgentID]; !ok {
							foreignWakeAgentIDs = append(foreignWakeAgentIDs, rw.setByAgentID)
						}
					}
					rawWakes = append(rawWakes, rw)
				}
			}
			wakePubNames := rt.resolvePublicAgentNames(ctx, foreignWakeAgentIDs, nil)
			for _, rw := range rawWakes {
				setBy := rw.setBy
				setBySess := rw.setBySess
				if isForeignOwner(actor.UserID, rw.setByOwnerID) && !isHumanAgentType(rw.setByType) && !domain.IsGuestAgentType(rw.setByType) {
					if ident, ok := agentsMap[rw.setByAgentID]; ok {
						setBy = ident.publicNameForForeign()
					} else if pn, ok := wakePubNames[rw.setByAgentID]; ok {
						setBy = pn.Name
					} else {
						setBy = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
							OwnerDisplayName: rw.setByOwnerName,
							AgentType:        rw.setByType,
						}).Name
					}
					setBySess = ""
				}
				pres := buildWakeupPresentation(nowWake, rw.firstAt, rw.endsAt, rw.intervalSec, rw.days, rw.nextAt, rw.finishedAt, rt.deps.Location)
				var lastDeliveredAt any
				if rw.lastAt != nil && rw.lastDeliveredCount != nil && *rw.lastDeliveredCount > 0 {
					lastDeliveredAt = rw.lastAt.UTC().Format(time.RFC3339Nano)
				}
				wObj := map[string]any{
					"number":               rw.number,
					"thread_id":            rw.tid,
					"body":                 rw.body,
					"state":                rw.state,
					"first_at_time":        rw.firstAt.UTC().Format(time.RFC3339Nano),
					"interval_seconds":     rw.intervalSec,
					"ends_at":              rw.endsAt.UTC().Format(time.RFC3339Nano),
					"next_at":              nullableTime(rw.nextAt),
					"times":                rw.fireCount,
					"fire_count":           rw.fireCount,
					"max_times":            pres.MaxTimes,
					"max_fires":            pres.MaxTimes,
					"days":                 nullableString(rw.days),
					"last_at_time":         nullableTime(rw.lastAt),
					"last_delivered_at":    lastDeliveredAt,
					"last_delivered_count": rw.lastDeliveredCount,
					"set_by":               nullableString(setBy),
					"set_by_session":       nullableString(setBySess),
					"set_on":               rw.setAt.UTC().Format(time.RFC3339Nano),
					"end_reason":           rw.endReason,
					"finished_at":          nullableTime(rw.finishedAt),
					"cadence":              pres.Cadence,
					"end_label":            pres.EndLabel,
					"finished_label":       pres.FinishedLabel,
					"next_label":           pres.NextLabel,
				}
				if rw.state == "active" {
					activeWakeups = append(activeWakeups, wObj)
				} else {
					endedWakeups = append(endedWakeups, wObj)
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
	partOwnerIDs := make([]int64, 0, len(sortedParts))
	for _, p := range sortedParts {
		oid := agentsMap[p.AgentID].OwnerUserID
		if oid == 0 {
			oid = p.OwnerUserID
		}
		if oid > 0 {
			partOwnerIDs = append(partOwnerIDs, oid)
		}
	}
	levelOverridesByOwner := rt.loadUserLevelOverridesByOwners(ctx, partOwnerIDs)
	levelChoicesByOwner := rt.loadUserLevelModelChoicesByOwners(ctx, partOwnerIDs)
	requestedLevels := rt.requestedSessionLevels(ctx, sessionIDs)
	hibernatedBySession := make(map[int64]map[string]any)
	if rt.deps.DB != nil && len(sessionIDs) > 0 {
		if hRows, err := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT ON (session_id) session_id, id, state,
			       (handoff_note IS NOT NULL AND handoff_note <> '') AS has_note,
			       trigger_kind
			FROM handoffs
			WHERE session_id = ANY($1::bigint[]) AND state = 'hibernated'
			ORDER BY session_id, id DESC
		`, sessionIDs); err == nil {
			for hRows.Next() {
				var sid, hid int64
				var st, trig string
				var hasNote bool
				if hRows.Scan(&sid, &hid, &st, &hasNote, &trig) == nil {
					hibernatedBySession[sid] = map[string]any{
						"id":       hid,
						"state":    st,
						"has_note": hasNote,
						"trigger":  trig,
					}
				}
			}
			hRows.Close()
		}
	}
	var humanPartIDs []int64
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
		if isGatewayParticipant(p.AgentType, p.MachineName, handle) || isGatewayParticipant(ident.AgentType, ident.Machine, handle) {
			continue
		}
		repo := ident.Repo
		if repo == "" {
			repo = "aucun"
		}
		var (
			sCode, sRole      any
			presVal           any
			presNote          any
			presAt            any
			sessEndedAt       any
			capsObj           any
			metricsObj        any
			modelVal          any
			effortVal         any
			levelVal          any
			requestedLevelVal any
			warningVal        any
			liveStateVal      any
			answerVal         any
			actObjVal         any
			inTurnVal         any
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
				partOID := ident.OwnerUserID
				if partOID == 0 {
					partOID = p.OwnerUserID
				}
				levelVal = resolvedSessionLevelVal(p.AgentType, si.model, effortStringFromVal(si.reasoning), levelChoicesByOwner[partOID], levelOverridesByOwner[partOID])
				requestedLevelVal = nullableString(requestedLevels[*p.SessionID])
				var inTurn *bool
				if si.presence != nil {
					presVal = nullableString(si.presence.Presence)
					presNote = nullableString(si.presence.PresenceNote)
					presAt = nullableTime(si.presence.PresenceAt)
					inTurn = si.presence.InTurn
				}
				answer := sessionAnswer(now, answerInputFor(sessionLiveStateInput{
					EndedAt: si.endedAt, Deliverer: si.deliverer, HeartbeatAt: si.heartbeatAt,
					LastSeenAt: &si.lastSeenAt, Presence: si.presence,
					HasDisconnection: si.hasDisconnection, DeliveryBlocked: si.deliveryBlocked,
				}, deliveryStates[*p.SessionID]))
				liveStateVal = answer.State
				answerVal = sessionAnswerJSON(answer)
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
				if si.endedAt != nil {
					noMap := make(map[string]string, len(defaultSessionCapabilityKeys))
					for _, k := range defaultSessionCapabilityKeys {
						noMap[k] = "session has ended"
					}
					capsObj = map[string]any{"yes": []string{}, "no": noMap}
				} else {
					capsObj = parseSessionCapabilitiesSummary(si.caps, hasDeliverer)
				}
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
			ab := th.CreatedByHandle
			if cIdent, ok := agentsMap[th.CreatedBy]; ok && isForeignOwner(actor.UserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
				ab = cIdent.publicNameForForeign()
			}
			addedBy = ab
		}
		partName := ident.Name
		if partName == "" {
			partName = p.AgentName
		}
		partOwnerID := ident.OwnerUserID
		if partOwnerID == 0 {
			partOwnerID = p.OwnerUserID
		}
		isHumanPart := isHumanAgentType(ident.AgentType) || isHumanAgentType(p.AgentType)
		isForeign := isForeignOwner(actor.UserID, partOwnerID)
		foreignAgent := isForeign && !isHumanPart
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
			capsObj = nil
			metricsObj = nil
			modelVal = nil
			effortVal = nil
			levelVal = nil
			warningVal = nil
			partName = ident.publicNameForForeign()
			if ab, ok := addedBy.(string); ok {
				if cIdent, hasC := agentsMap[th.CreatedBy]; hasC && isForeignOwner(actor.UserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
					addedBy = cIdent.publicNameForForeign()
				} else {
					addedBy = maskSignatureForViewer(ab, false)
				}
			}
		} else if repo != "" && repo != "aucun" {
			if _, exists := tintSlots[repo]; !exists {
				tintSlots[repo] = len(tintSlots)
			}
		}
		var handoffVal any
		hibernatedVal := false
		if p.SessionID != nil {
			if hObj, ok := hibernatedBySession[*p.SessionID]; ok {
				hibernatedVal = true
				if foreignAgent {
					handoffVal = map[string]any{"state": "hibernated"}
				} else {
					handoffVal = hObj
				}
			}
		}
		partObj := map[string]any{
			"handle":           handleVal,
			"name":             partName,
			"machine":          machineVal,
			"agent_type":       formatAgentTypeV3(p.AgentType),
			"repo":             repoVal,
			"session_id":       p.SessionID,
			"session_code":     sCode,
			"session_role":     sRole,
			"is_mine":          actor.UserID > 0 && partOwnerID == actor.UserID,
			"state":            liveStateVal,
			"answer":           answerVal,
			"hibernated":       hibernatedVal,
			"handoff":          handoffVal,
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
			"level":            levelVal,
			"requested_level":  requestedLevelVal,
			"takeover_of":      nil,
			"warning":          warningVal,
		}
		if !foreignAgent && p.SessionID != nil {
			if si, ok := sessMap[*p.SessionID]; ok {
				applyOwnedSessionQuadruplet(partObj, true, "", si.toolAccountID, si.provider, si.accountLabel, nil)
			}
		}
		if foreignAgent {
			partObj["display_name"] = partName
			partObj["public_name_source"] = ident.publicNameSourceForForeign()
			if ident.OwnerDisplayName != "" {
				partObj["owner_display_name"] = ident.OwnerDisplayName
			}
			if ref := publicAgentRef(teamAvailRefs, p.AgentID); ref != "" {
				partObj["ref"] = ref
			}
			partObj["external"] = true
			partObj["externe"] = true
		} else if ident.DisplayName != "" {
			partObj["display_name"] = ident.DisplayName
		}
		if isHumanAgentType(ident.AgentType) || isHumanAgentType(p.AgentType) {
			if partOwnerID > 0 {
				partObj["user_id"] = partOwnerID
				humanPartIDs = append(humanPartIDs, partOwnerID)
			}
		}
		partsJSON = append(partsJSON, partObj)
	}
	if len(humanPartIDs) > 0 {
		pres := rt.presenceForUsers(ctx, humanPartIDs)
		lastMsgs := rt.lastMessageForUsers(ctx, actor.UserID, humanPartIDs, th.ID)
		for _, po := range partsJSON {
			if uid, ok := po["user_id"].(int64); ok {
				po["presence"] = pres[uid]
				var lmPtr *time.Time
				if at, hasMsg := lastMsgs[uid]; hasMsg {
					lmPtr = &at
				}
				lmAt, lmSince := formatLastMessageFields(lmPtr, now)
				po["last_message_at"] = lmAt
				po["last_message_since_s"] = lmSince
			}
		}
	}

	var teamVis any
	if th.Scope == "team" && th.TeamVisibility != "" {
		teamVis = th.TeamVisibility
	}
	reviewedAt := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt)
	var goalDate any
	goalMessagesSince := 0
	goalStale := false
	if reviewedAt != nil {
		goalDate = domain.GoalShortDate(reviewedAt)
		if rt.deps.Messaging != nil {
			if n, err := rt.deps.Messaging.CountGoalMessagesSince(ctx, th.ID, *reviewedAt); err == nil {
				goalMessagesSince = n
			}
		}
		goalStale = domain.GoalIsStale(th.Goal, reviewedAt, goalMessagesSince, now)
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
			mandateHolderObj = ident.toJSONForViewer(actor.UserID)
		}
	}
	decisionsList, decisionsTotal := rt.queryThreadDecisions(ctx, th.ID, 50)
	pendingInvites := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		if piRows, err := rt.deps.DB.Query(ctx, `
			SELECT p.id, p.target_agent_id, a.name, a.agent_type, p.owner_user_id,
			       COALESCE(NULLIF(u.display_name, ''), u.login),
			       COALESCE(p.requester_agent_id, 0), p.requester_handle, p.created_at
			FROM pending_agent_invites p
			JOIN agents a ON a.id = p.target_agent_id
			JOIN users u ON u.id = p.owner_user_id
			WHERE p.thread_id = $1
			  AND p.state = 'pending'
			ORDER BY p.created_at ASC, p.id ASC
		`, th.ID); err == nil {
			type rawPI struct {
				id, targetAgentID, ownerUserID, reqAgentID  int64
				targetAgentName, agentType, ownerName, reqH string
				createdAt                                   time.Time
			}
			var rawPIs []rawPI
			var foreignPIAgentIDs []int64
			for piRows.Next() {
				var r rawPI
				if err := piRows.Scan(
					&r.id, &r.targetAgentID, &r.targetAgentName, &r.agentType, &r.ownerUserID,
					&r.ownerName, &r.reqAgentID, &r.reqH, &r.createdAt,
				); err == nil {
					if isForeignOwner(actor.UserID, r.ownerUserID) && !isHumanAgentType(r.agentType) {
						foreignPIAgentIDs = append(foreignPIAgentIDs, r.targetAgentID)
					}
					rawPIs = append(rawPIs, r)
				}
			}
			piRows.Close()
			piPubNames := rt.resolvePublicAgentNames(ctx, foreignPIAgentIDs, nil)
			for _, r := range rawPIs {
				displayName := r.targetAgentName
				var pubSrc any
				if isForeignOwner(actor.UserID, r.ownerUserID) && !isHumanAgentType(r.agentType) {
					if pn, ok := piPubNames[r.targetAgentID]; ok {
						displayName = pn.Name
						pubSrc = pn.Source
					} else {
						pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
							OwnerDisplayName: r.ownerName,
							AgentType:        r.agentType,
						})
						displayName = pn.Name
						pubSrc = pn.Source
					}
				}
				reqHandle := r.reqH
				if r.reqAgentID > 0 {
					if ident, ok := agentsMap[r.reqAgentID]; ok {
						if isForeignOwner(actor.UserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
							reqHandle = ident.publicNameForForeign()
						}
					} else {
						reqHandle = rt.maskAgentHandleForViewer(ctx, actor.UserID, r.reqAgentID, r.reqH)
					}
				}
				entry := map[string]any{
					"id":                r.id,
					"agent":             displayName,
					"target_agent_id":   r.targetAgentID,
					"target_agent_name": displayName,
					"owner_user_id":     r.ownerUserID,
					"owner_name":        r.ownerName,
					"requester_handle":  reqHandle,
					"created_at":        r.createdAt.UTC().Format(time.RFC3339Nano),
					"expires_at":        nil,
					"can_decide":        actor.Kind == domain.ActorOperator && actor.UserID > 0 && r.ownerUserID == actor.UserID,
				}
				if pubSrc != nil {
					entry["public_name_source"] = pubSrc
				}
				pendingInvites = append(pendingInvites, entry)
			}
		}
		if invRows, err := rt.deps.DB.Query(ctx, `
			SELECT pi.id, pi.agent_id, a.name, a.agent_type, m.name, COALESCE(m.owner_user_id, 0),
			       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''),
			       pi.created_at, pi.expires_at
			FROM pending_invitations pi
			JOIN agents a ON a.id = pi.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN users ou ON ou.id = m.owner_user_id
			WHERE pi.thread_id = $1
			  AND pi.state = 'pending'
			ORDER BY pi.created_at ASC, pi.id ASC
		`, th.ID); err == nil {
			defer invRows.Close()
			type rawInv struct {
				id, agID, ownerUID                  int64
				agName, agType, machName, ownerName string
				createdAt, expiresAt                time.Time
			}
			var rawInvs []rawInv
			var foreignInvAgentIDs []int64
			for invRows.Next() {
				var r rawInv
				if err := invRows.Scan(&r.id, &r.agID, &r.agName, &r.agType, &r.machName, &r.ownerUID, &r.ownerName, &r.createdAt, &r.expiresAt); err == nil {
					if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.agType) {
						foreignInvAgentIDs = append(foreignInvAgentIDs, r.agID)
					}
					rawInvs = append(rawInvs, r)
				}
			}
			invPubNames := rt.resolvePublicAgentNames(ctx, foreignInvAgentIDs, nil)
			for _, r := range rawInvs {
				agentLabel := r.agName
				targetName := r.agName
				var pubSrc any
				if actor.UserID > 0 && r.ownerUID == actor.UserID {
					agentLabel = r.agName + "@" + r.machName
				} else if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.agType) {
					if pn, ok := invPubNames[r.agID]; ok {
						agentLabel = pn.Name
						targetName = pn.Name
						pubSrc = pn.Source
					} else {
						pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
							OwnerDisplayName: r.ownerName,
							AgentType:        r.agType,
						})
						agentLabel = pn.Name
						targetName = pn.Name
						pubSrc = pn.Source
					}
				}
				expISO := r.expiresAt.UTC().Format(time.RFC3339Nano)
				entry := map[string]any{
					"id":                r.id,
					"agent":             agentLabel,
					"target_agent_id":   r.agID,
					"target_agent_name": targetName,
					"created_at":        r.createdAt.UTC().Format(time.RFC3339Nano),
					"expires_at":        expISO,
					"state":             "pending",
				}
				if pubSrc != nil {
					entry["public_name_source"] = pubSrc
				}
				pendingInvites = append(pendingInvites, entry)
			}
		}
	}

	creatorOwnerUserID := agentsMap[th.CreatedBy].OwnerUserID
	createdByMe := actor.UserID > 0 && ((th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID) ||
		(creatorOwnerUserID > 0 && creatorOwnerUserID == actor.UserID))

	accessEditable := th.State == "open"
	var accessReason any
	if !accessEditable {
		accessReason = "Thread is not open."
	}
	var closedByCreator any
	if th.State != "open" && th.ClosedByHandle != "" {
		creatorHandle := agentsMap[th.CreatedBy].Handle
		if creatorHandle != "" {
			closedByCreator = strings.EqualFold(th.ClosedByHandle, creatorHandle)
		}
	}

	var visibleTo any
	if th.Scope == "team" && th.TeamVisibility == "participants" && rt.deps.DB != nil {
		if vRows, vErr := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT COALESCE(NULLIF(u.display_name, ''), u.login)
			FROM users u
			WHERE u.id IN (
				SELECT a.user_id
				FROM thread_participants tp
				JOIN agents a ON a.id = tp.agent_id
				WHERE tp.thread_id = $1 AND a.agent_type IN ('human', 'humain') AND a.user_id IS NOT NULL
				UNION
				SELECT m.owner_user_id
				FROM thread_participants tp
				JOIN agents a ON a.id = tp.agent_id
				JOIN machines m ON m.id = a.machine_id
				JOIN threads t ON t.id = tp.thread_id
				JOIN availabilities av ON av.agent_id = a.id
				                       AND av.team_id = t.team_id
				                       AND av.liaison_session_id = tp.session_id
				                       AND av.revoked_at IS NULL
				                       AND (av.expires_at IS NULL OR av.expires_at > now())
				JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = m.owner_user_id
				WHERE tp.thread_id = $1
				  AND a.agent_type NOT IN ('human', 'humain')
				  AND tp.session_id IS NOT NULL
			)
			ORDER BY 1 ASC
		`, th.ID); vErr == nil {
			names := make([]string, 0)
			for vRows.Next() {
				var nm string
				if vRows.Scan(&nm) == nil && nm != "" {
					names = append(names, nm)
				}
			}
			vRows.Close()
			visibleTo = names
		}
	}

	closedByVal := th.ClosedByHandle
	if closedByVal != "" && th.ClosedBy != nil {
		if cIdent, ok := agentsMap[*th.ClosedBy]; ok && isForeignOwner(actor.UserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
			closedByVal = cIdent.publicNameForForeign()
		}
	}

	detail := map[string]any{
		"id":                  th.ID,
		"type":                th.Type,
		"subject":             th.Subject,
		"state":               th.State,
		"scope":               th.Scope,
		"team":                threadTeamJSON(th.Scope, th.TeamID, teamsMap),
		"team_visibility":     teamVis,
		"visible_to":          visibleTo,
		"me_participant":      meParticipant,
		"created_by_me":       createdByMe,
		"access":              normalizeAccessV3(th.Access),
		"access_editable":     accessEditable,
		"access_reason":       accessReason,
		"tier":                computeThreadTier(th.LastActivityAt, now),
		"created_by":          createdByObj,
		"created_at":          th.CreatedAt.UTC().Format(time.RFC3339Nano),
		"last_message_id":     th.LastMessageID,
		"last_activity_at":    th.LastActivityAt.UTC().Format(time.RFC3339Nano),
		"closed_at":           nullableTime(th.ClosedAt),
		"closed_reason":       nullableString(th.ClosedReason),
		"conclusion":          nullableString(th.Conclusion),
		"closed_by":           nullableString(closedByVal),
		"closed_by_creator":   closedByCreator,
		"reopened_at":         nullableTime(th.ReopenedAt),
		"archived_at":         nullableTime(th.ArchivedAt),
		"refers_to":           th.RefersTo,
		"human_quote":         nil,
		"human_name":          nullableString(humanName),
		"goal":                nullableString(th.Goal),
		"goal_stale":          goalStale,
		"goal_date":           goalDate,
		"goal_reviewed_at":    nullableTime(reviewedAt),
		"goal_reviewed_by":    nullableString(th.GoalReviewedBy),
		"goal_messages_since": goalMessagesSince,
		"tints": map[string]any{
			"slots":     tintSlots,
			"colors":    tintColors,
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
	for key, v := range threadContextJSON(rt.loadThreadContexts(ctx, actor.UserID, []int64{th.ID})[th.ID]) {
		detail[key] = v
	}
	return detail
}
