package httpapi

import (
	"context"
	"fmt"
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
