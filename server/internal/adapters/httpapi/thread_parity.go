package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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

// masksForSystemMessage computes the exact foreign-agent text masks that apply
// to one system message for viewerUserID. Explicit agent IDs (CausedByAgent and
// event_data *_agent_id fields) take precedence so an homonymous agent owned by
// the viewer stays unmasked on its own lines; unmatched legacy handles or bare
// names (such as historical availability withdrawals) fall back to thread-scoped
// agentsMap entries and mask whenever any foreign candidate matches (safe on
// ambiguity).
func masksForSystemMessage(
	m domain.Message,
	extraEventData []byte,
	viewerUserID int64,
	agentsMap map[int64]agentIdentityRow,
) []domain.AgentTextMask {
	if viewerUserID <= 0 || len(agentsMap) == 0 {
		return nil
	}
	refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
	if len(extraEventData) > 0 {
		extra := domain.ExtractSystemEventAgentRefs(extraEventData, "")
		refs.AgentIDs = append(refs.AgentIDs, extra.AgentIDs...)
		refs.Handles = append(refs.Handles, extra.Handles...)
		refs.BareNames = append(refs.BareNames, extra.BareNames...)
	}

	explicitIDs := make([]int64, 0, len(refs.AgentIDs)+1)
	if m.CausedByAgent != nil && *m.CausedByAgent > 0 {
		explicitIDs = append(explicitIDs, *m.CausedByAgent)
	}
	explicitIDs = append(explicitIDs, refs.AgentIDs...)

	matchedHandles := make(map[string]struct{}, len(explicitIDs))
	matchedBare := make(map[string]struct{}, len(explicitIDs))
	maskSeen := make(map[int64]struct{})
	var masks []domain.AgentTextMask

	addMask := func(id int64, ident agentIdentityRow) {
		if _, dup := maskSeen[id]; dup {
			return
		}
		if !isForeignOwner(viewerUserID, ident.OwnerUserID) || isHumanAgentType(ident.AgentType) || isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			return
		}
		maskSeen[id] = struct{}{}
		masks = append(masks, domain.AgentTextMask{
			Handle:     ident.Handle,
			Name:       ident.Name,
			PublicName: ident.publicNameForForeign(),
		})
	}

	for _, id := range explicitIDs {
		if ident, ok := agentsMap[id]; ok {
			if ident.Handle != "" {
				matchedHandles[ident.Handle] = struct{}{}
			}
			if ident.Name != "" {
				matchedBare[ident.Name] = struct{}{}
			}
			addMask(id, ident)
		}
	}
	for _, h := range refs.Handles {
		if _, ok := matchedHandles[h]; ok {
			continue
		}
		// If the viewer already owns an agent with this exact handle in scope,
		// leaving the handle unmasked leaks nothing and preserves the owner's
		// own historical system lines.
		viewerOwnsHandle := false
		for _, ident := range agentsMap {
			if ident.Handle == h && ident.OwnerUserID == viewerUserID {
				viewerOwnsHandle = true
				break
			}
		}
		if viewerOwnsHandle {
			continue
		}
		for id, ident := range agentsMap {
			if ident.Handle == h {
				addMask(id, ident)
			}
		}
	}
	for _, bn := range refs.BareNames {
		if _, ok := matchedBare[bn]; ok {
			continue
		}
		// Same rule for bare names (e.g. historical withdrawal lines): never
		// replace a bare name the viewer already owns with a colleague's project.
		viewerOwnsBare := false
		for _, ident := range agentsMap {
			if ident.Name == bn && ident.OwnerUserID == viewerUserID {
				viewerOwnsBare = true
				break
			}
		}
		if viewerOwnsBare {
			continue
		}
		for id, ident := range agentsMap {
			if ident.Name == bn {
				addMask(id, ident)
			}
		}
	}
	return masks
}

func sanitizeSystemEventDataWithMasks(data map[string]any, masks []domain.AgentTextMask) map[string]any {
	if len(data) == 0 || len(masks) == 0 {
		return data
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = sanitizeSystemEventValueWithMasks(v, masks)
	}
	return out
}

func sanitizeSystemEventValueWithMasks(v any, masks []domain.AgentTextMask) any {
	switch tv := v.(type) {
	case string:
		return domain.SanitizeSystemText(tv, masks)
	case map[string]any:
		return sanitizeSystemEventDataWithMasks(tv, masks)
	case []any:
		cp := make([]any, len(tv))
		for i, elem := range tv {
			cp[i] = sanitizeSystemEventValueWithMasks(elem, masks)
		}
		return cp
	case []string:
		cp := make([]string, len(tv))
		for i, s := range tv {
			cp[i] = domain.SanitizeSystemText(s, masks)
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

func buildGatewayPresence(seenAt, prevCallAt *time.Time, readUpto int64, now time.Time) map[string]any {
	if seenAt == nil {
		return map[string]any{
			"state":      "never",
			"since_s":    nil,
			"pace_s":     nil,
			"read_up_to": readUpto,
		}
	}
	sinceDur := now.Sub(*seenAt)
	if sinceDur < 0 {
		sinceDur = 0
	}
	sinceS := int64((sinceDur + time.Second/2) / time.Second)
	var paceS any
	if prevCallAt != nil {
		paceDur := seenAt.Sub(*prevCallAt)
		if paceDur < 0 {
			paceDur = 0
		}
		paceS = int64((paceDur + time.Second/2) / time.Second)
	}
	state := "silent"
	switch {
	case sinceDur < gatewayActiveWindow:
		state = "active"
	case sinceDur < gatewaySilentWindow:
		state = "seen"
	}
	return map[string]any{
		"state":      state,
		"since_s":    sinceS,
		"pace_s":     paceS,
		"read_up_to": readUpto,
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

type threadTeamMeta struct {
	ID          int64
	Name        string
	OrgID       int64
	OrgName     string
	ContextTags []string
}

func (rt *Router) lookupThreadTeams(ctx context.Context, teamIDs []int64) map[int64]threadTeamMeta {
	teams := make(map[int64]threadTeamMeta)
	if rt.deps.DB == nil || len(teamIDs) == 0 {
		return teams
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.id, t.name, t.organization_id, COALESCE(o.name, '')
		FROM teams t
		LEFT JOIN organizations o ON o.id = t.organization_id
		WHERE t.id = ANY($1::bigint[])
	`, teamIDs)
	if err != nil {
		return teams
	}
	defer rows.Close()
	for rows.Next() {
		var m threadTeamMeta
		if err := rows.Scan(&m.ID, &m.Name, &m.OrgID, &m.OrgName); err == nil {
			m.ContextTags = []string{}
			teams[m.ID] = m
		}
	}
	teamTags, tagErr := rt.loadTeamContextTagsByIDs(ctx, teamIDs)
	if tagErr != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load thread team tags failed", "error", tagErr, "team_count", len(teamIDs))
		}
		return teams
	}
	for id, m := range teams {
		m.ContextTags = nonNilContextTags(teamTags[id])
		teams[id] = m
	}
	return teams
}

func threadTeamJSON(scope string, teamID *int64, teamsMap map[int64]threadTeamMeta) any {
	if scope != "team" || teamID == nil || *teamID <= 0 {
		return nil
	}
	id := *teamID
	meta, ok := teamsMap[id]
	if !ok {
		return map[string]any{
			"id":           id,
			"name":         nil,
			"organization": nil,
			"org_id":       nil,
			"org_name":     nil,
			"context_tags": []string{},
		}
	}
	tags := meta.ContextTags
	if tags == nil {
		tags = []string{}
	}
	return map[string]any{
		"id":           meta.ID,
		"name":         nullableString(meta.Name),
		"organization": nullableString(meta.OrgName),
		"org_id":       meta.OrgID,
		"org_name":     nullableString(meta.OrgName),
		"context_tags": tags,
	}
}

func (rt *Router) buildAnnouncementMap(ctx context.Context, actor domain.Actor, msgIDs []int64) map[int64]map[string]any {
	out := make(map[int64]map[string]any)
	if rt.deps.DB == nil || len(msgIDs) == 0 {
		return out
	}
	type annRow struct {
		msgID          int64
		teamID         int64
		teamName       string
		takenByAgent   *int64
		takenBySession *int64
		takenAt        *time.Time
	}
	var rawRows []annRow
	agentSet := make(map[int64]struct{})
	sessSet := make(map[int64]struct{})
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT a.message_id, a.team_id, COALESCE(t.name, ''),
		       at.agent_id, at.session_id, at.taken_at
		FROM announcements a
		LEFT JOIN teams t ON t.id = a.team_id
		LEFT JOIN announcement_takes at ON at.message_id = a.message_id AND at.released_at IS NULL
		WHERE a.message_id = ANY($1::bigint[])
	`, msgIDs)
	if err != nil {
		return out
	}
	for rows.Next() {
		var r annRow
		if err := rows.Scan(&r.msgID, &r.teamID, &r.teamName, &r.takenByAgent, &r.takenBySession, &r.takenAt); err == nil {
			rawRows = append(rawRows, r)
			if r.takenByAgent != nil && *r.takenByAgent > 0 {
				agentSet[*r.takenByAgent] = struct{}{}
			}
			if r.takenBySession != nil && *r.takenBySession > 0 {
				sessSet[*r.takenBySession] = struct{}{}
			}
		}
	}
	rows.Close()

	agentIDs := make([]int64, 0, len(agentSet))
	for id := range agentSet {
		agentIDs = append(agentIDs, id)
	}
	sessIDs := make([]int64, 0, len(sessSet))
	for id := range sessSet {
		sessIDs = append(sessIDs, id)
	}
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessIDs)

	for _, r := range rawRows {
		state := "open"
		var takenByObj any
		mine := false
		if r.takenByAgent != nil {
			state = "taken"
			ident, ok := agentsMap[*r.takenByAgent]
			if ok {
				if r.takenBySession != nil {
					ident.SessionID = r.takenBySession
					if sr, sOK := sessMap[*r.takenBySession]; sOK {
						if sr.code != "" {
							c := sr.code
							ident.SessionCode = &c
						}
						if sr.role != "" {
							rl := sr.role
							ident.SessionRole = &rl
						}
					}
				}
				takenByObj = ident.toJSONForViewer(actor.UserID)
			} else {
				takenByObj = map[string]any{
					"session_id": r.takenBySession,
				}
			}
			if actor.AgentID > 0 && *r.takenByAgent == actor.AgentID &&
				((actor.SessionID == 0 && r.takenBySession == nil) || (r.takenBySession != nil && *r.takenBySession == actor.SessionID)) {
				mine = true
			} else if actor.UserID > 0 && r.takenBySession == nil && ok && ident.OwnerUserID == actor.UserID && isHumanAgentType(ident.AgentType) {
				mine = true
			}
		}
		out[r.msgID] = map[string]any{
			"state":            state,
			"team_id":          r.teamID,
			"team":             map[string]any{"id": r.teamID, "name": r.teamName},
			"taken_by":         takenByObj,
			"taken_by_agent":   r.takenByAgent,
			"taken_by_session": r.takenBySession,
			"taken_at":         nullableTime(r.takenAt),
			"mine":             mine,
		}
	}
	return out
}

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

// sessionNames gives, by reference handle#code, the current name of the
// sessions the system lines of a thread designate: its own, else that of the
// session that took it over. Only a session of an owner present in the thread,
// whose agent and machine match the reference, gets a name.
func (rt *Router) sessionNames(ctx context.Context, threadID int64, refs map[string]string) map[string]string {
	if len(refs) == 0 || rt.deps.DB == nil {
		return nil
	}
	codes := make([]string, 0, len(refs))
	for _, code := range refs {
		codes = append(codes, code)
	}
	rows, err := rt.deps.DB.Query(ctx, `
		WITH RECURSIVE owners AS (
			SELECT owner_user_id AS user_id FROM threads WHERE id = $1 AND owner_user_id IS NOT NULL
			UNION
			SELECT COALESCE(a.user_id, m.owner_user_id)
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE tp.thread_id = $1
		), chain(ref, owner_id, session_id, depth) AS (
			SELECT a.name || '@' || m.name || '#' || s.code, m.owner_user_id, s.id, 0
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE s.code = ANY($2::text[])
			  AND m.owner_user_id IN (SELECT user_id FROM owners)
			UNION ALL
			SELECT c.ref, c.owner_id, h.successor_session_id, c.depth + 1
			FROM chain c
			JOIN sessions s ON s.id = c.session_id AND COALESCE(btrim(s.role), '') = ''
			JOIN handoffs h ON h.session_id = c.session_id
			 AND h.state = 'done' AND h.successor_session_id IS NOT NULL
			WHERE c.depth < 20
		)
		SELECT c.ref, btrim(s.role)
		FROM chain c
		JOIN sessions s ON s.id = c.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id AND m.owner_user_id = c.owner_id
		WHERE COALESCE(btrim(s.role), '') <> ''
	`, threadID, codes)
	if err != nil {
		rt.deps.Logger.WarnContext(ctx, "session names of system lines", "error", err)
		return nil
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var ref, name string
		if rows.Scan(&ref, &name) == nil && refs[ref] != "" {
			names[ref] = name
		}
	}
	return names
}

func (rt *Router) buildMessagesPageJSON(ctx context.Context, actor domain.Actor, threadID int64, page app.MessagePage) map[string]any {
	timer := stageTimerFromContext(ctx)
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
		for _, rs := range m.RequestStatuses {
			if rs.AgentID > 0 {
				agentIDSet[rs.AgentID] = struct{}{}
			}
		}
		for _, rx := range m.Reactions {
			if rx.AgentID > 0 {
				agentIDSet[rx.AgentID] = struct{}{}
			}
		}
	}
	var sysHandles []string
	var sysBareNames []string
	for _, m := range page.Items {
		if m.Kind == domain.MessageKindSystem {
			refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
			for _, id := range refs.AgentIDs {
				agentIDSet[id] = struct{}{}
			}
			sysHandles = append(sysHandles, refs.Handles...)
			sysBareNames = append(sysBareNames, refs.BareNames...)
		}
	}
	if len(sysHandles) > 0 || len(sysBareNames) > 0 {
		for _, id := range rt.resolveThreadAgentIDsByRefs(ctx, threadID, sysHandles, sysBareNames) {
			agentIDSet[id] = struct{}{}
		}
	}
	timer.mark("system_refs")
	var msgThreadTeamID int64
	if rt.deps.DB != nil && threadID > 0 {
		var tidPtr *int64
		if rt.deps.DB.QueryRow(ctx, `SELECT team_id FROM threads WHERE id = $1`, threadID).Scan(&tidPtr) == nil && tidPtr != nil && *tidPtr > 0 {
			msgThreadTeamID = *tidPtr
		}
		// Include thread participants, pending invite targets, and reactors so
		// participants and reactions always have public names resolved for foreign agents.
		if pRows, pErr := rt.deps.DB.Query(ctx, `
			SELECT agent_id FROM thread_participants WHERE thread_id = $1
			UNION
			SELECT target_agent_id FROM pending_agent_invites WHERE thread_id = $1
			UNION
			SELECT agent_id FROM reactions WHERE thread_id = $1
		`, threadID); pErr == nil {
			for pRows.Next() {
				var aid int64
				if pRows.Scan(&aid) == nil && aid > 0 {
					agentIDSet[aid] = struct{}{}
				}
			}
			pRows.Close()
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
	timer.mark("thread_agents")
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessionIDs)
	timer.mark("agent_identities")
	if msgThreadTeamID > 0 {
		availRefs := rt.lookupAgentAvailabilityRefs(ctx, msgThreadTeamID, agentIDs)
		for id, ref := range availRefs {
			if row, ok := agentsMap[id]; ok {
				row.PublicRef = ref
				agentsMap[id] = row
			}
		}
	}

	timer.mark("availability_refs")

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
		withdrawnAt      *time.Time
		forAgent         *int64
		forSession       *int64
		eventData        any
		eventDataRaw     []byte
		display          *string
	}
	extras := make(map[int64]msgExtra, len(msgIDs))
	attachmentsByMsg := make(map[int64]map[string]any)
	filesByMsg := make(map[int64][]map[string]any)
	secretsByMsg := make(map[int64]map[string]any)
	secretsMap := make(map[string]map[string]any)
	announcementsByMsg := rt.buildAnnouncementMap(ctx, actor, msgIDs)
	timer.mark("announcements")
	delivery := make(map[string]map[string]any)

	if rt.deps.DB != nil && len(msgIDs) > 0 {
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

		timer.mark("attachments")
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

		timer.mark("message_files")
		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT id, reply_to_defaulted, evidence, secret_like, options, recommended,
			       deleted_at, deleted_by, deleted_reason, archived_at, archived_by,
			       withdrawn_at, for_agent, for_session, event_data, display
			FROM messages
			WHERE id = ANY($1::bigint[])
		`, msgIDs); err == nil {
			defer rows.Close()
			extraForAgents := make([]int64, 0)
			extraForSessions := make([]int64, 0)
			var extraSysHandles []string
			var extraSysBareNames []string
			for rows.Next() {
				var id int64
				var ex msgExtra
				var evRaw, secRaw, optRaw, evtRaw []byte
				if err := rows.Scan(
					&id, &ex.replyToDefaulted, &evRaw, &secRaw, &optRaw, &ex.recommended,
					&ex.deletedAt, &ex.deletedBy, &ex.deletedReason, &ex.hiddenAt, &ex.hiddenBy,
					&ex.withdrawnAt, &ex.forAgent, &ex.forSession, &evtRaw, &ex.display,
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
						ex.eventDataRaw = append([]byte(nil), evtRaw...)
						var parsed any
						if json.Unmarshal(evtRaw, &parsed) == nil {
							ex.eventData = parsed
						}
						eRefs := domain.ExtractSystemEventAgentRefs(evtRaw, "")
						for _, aid := range eRefs.AgentIDs {
							if _, ok := agentsMap[aid]; !ok {
								extraForAgents = append(extraForAgents, aid)
							}
						}
						if len(eRefs.Handles) > 0 {
							extraSysHandles = append(extraSysHandles, eRefs.Handles...)
						}
						if len(eRefs.BareNames) > 0 {
							extraSysBareNames = append(extraSysBareNames, eRefs.BareNames...)
						}
					}
					if ex.forAgent != nil && *ex.forAgent > 0 {
						if _, ok := agentsMap[*ex.forAgent]; !ok {
							extraForAgents = append(extraForAgents, *ex.forAgent)
						}
					}
					if ex.forSession != nil && *ex.forSession > 0 {
						if _, ok := sessMap[*ex.forSession]; !ok {
							extraForSessions = append(extraForSessions, *ex.forSession)
						}
					}
					extras[id] = ex
				}
			}
			rows.Close()
			if len(extraSysHandles) > 0 || len(extraSysBareNames) > 0 {
				for _, aid := range rt.resolveThreadAgentIDsByRefs(ctx, threadID, extraSysHandles, extraSysBareNames) {
					if _, ok := agentsMap[aid]; !ok {
						extraForAgents = append(extraForAgents, aid)
					}
				}
			}
			if len(extraForAgents) > 0 || len(extraForSessions) > 0 {
				moreAgents, moreSess := rt.lookupAgentIdentities(ctx, actor.UserID, extraForAgents, extraForSessions)
				for k, v := range moreAgents {
					agentsMap[k] = v
				}
				for k, v := range moreSess {
					sessMap[k] = v
				}
			}
		}

		timer.mark("message_extras")
		// Load entrusted secrets metadata for this thread (never exposes plaintext).
		if sRows, err := rt.deps.DB.Query(ctx, `
			SELECT message_id, recipient_count, received_count, erased_at, erased_reason, expires_at
			FROM secrets
			WHERE thread_id = $1
		`, threadID); err == nil {
			for sRows.Next() {
				var mid int64
				var recCnt, gotCnt int
				var erasedAt *time.Time
				var erasedReason *string
				var expiresAt time.Time
				if sRows.Scan(&mid, &recCnt, &gotCnt, &erasedAt, &erasedReason, &expiresAt) == nil {
					st := "pending"
					if erasedAt != nil {
						st = "erased"
					}
					sObj := map[string]any{
						"state":      st,
						"recipients": recCnt,
						"received":   gotCnt,
						"reason":     erasedReason,
						"erased_at":  nullableTime(erasedAt),
						"expires_at": expiresAt.UTC().Format(time.RFC3339Nano),
					}
					secretsByMsg[mid] = sObj
					secretsMap[strconv.FormatInt(mid, 10)] = sObj
				}
			}
			sRows.Close()
		}

		timer.mark("secrets")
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
						sessionID int64
						boxUpto   int64
						readsFrom int64
						busy      bool
					}
					var boxes []boxRow
					if bRows, err := rt.deps.DB.Query(ctx, `
						SELECT s.id, s.inbox_msg_cursor, MIN(p.reads_from)
						FROM sessions s
						JOIN agents a ON a.id = s.agent_id AND a.agent_type NOT IN ('human', 'humain')
						JOIN thread_participants p ON p.thread_id = $1 AND p.agent_id = s.agent_id
						  AND (p.session_id IS NULL OR p.session_id = s.id)
						WHERE s.ended_at IS NULL AND s.agent_id <> $2
						GROUP BY s.id, s.inbox_msg_cursor
					`, threadID, authorID); err == nil {
						for bRows.Next() {
							var br boxRow
							if bRows.Scan(&br.sessionID, &br.boxUpto, &br.readsFrom) == nil {
								boxes = append(boxes, br)
							}
						}
						bRows.Close()
					}
					// A recipient at work reads the message later: said next to "delivered".
					if rt.deps.Orchestration != nil && len(boxes) > 0 {
						sids := make([]int64, len(boxes))
						for i, br := range boxes {
							sids[i] = br.sessionID
						}
						presences := rt.deps.Orchestration.GetSessionPresences(ctx, sids)
						for i := range boxes {
							if p, ok := presences[boxes[i].sessionID]; ok {
								_, boxes[i].busy = buildSessionActivityView(time.Now().UTC(), nil, &p, nil)
							}
						}
					}
					for _, mid := range mids {
						isRead := false
						for _, rr := range receipts {
							if rr.upto >= mid && mid >= rr.readsFrom {
								isRead = true
								break
							}
						}
						isDelivered, isBusy := isRead, false
						if !isDelivered {
							for _, br := range boxes {
								if mid >= br.readsFrom && mid > br.boxUpto {
									isDelivered = true
									isBusy = isBusy || br.busy
								}
							}
						}
						delivery[strconv.FormatInt(mid, 10)] = map[string]any{
							"remis": isDelivered,
							"lu":    isRead,
							"busy":  isBusy,
						}
					}
				}
			}
		}
	}

	timer.mark("delivery")
	var threadTeamName string
	if rt.deps.DB != nil && threadID > 0 {
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COALESCE(tm.name, '')
			FROM threads t
			LEFT JOIN teams tm ON tm.id = t.team_id
			WHERE t.id = $1 AND t.scope = 'team'
		`, threadID).Scan(&threadTeamName)
	}

	timer.mark("team_name")
	items := make([]map[string]any, 0, len(page.Items))
	reactionsMap := make(map[string]any)
	sessionRefs := map[string]string{}
	for _, m := range page.Items {
		ex := extras[m.ID]
		if ex.evidence == nil {
			ex.evidence = []any{}
		}
		if ex.secretLike == nil {
			ex.secretLike = []any{}
		}
		var (
			authorObj    any
			externalMark any
			deletedByVal = ex.deletedBy
		)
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
			applySessionRuntimeToIdent(&ident, m.AuthorSession, sessMap)
			authorObj = ident.toJSONForViewer(actor.UserID)
			isForeign := isForeignOwner(actor.UserID, ident.OwnerUserID)
			isGuest := isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
			if isForeign && deletedByVal != nil {
				var masked string
				if !isHumanAgentType(ident.AgentType) && !isGuest {
					masked = ident.publicNameForForeign()
				} else {
					masked = maskSignatureForViewer(*deletedByVal, false)
				}
				deletedByVal = &masked
			}
			if isForeign || isGuest {
				var extName string
				if isForeign && !isHumanAgentType(ident.AgentType) && !isGuest {
					extName = ident.publicNameForForeign()
				} else {
					extName = ident.DisplayName
					if extName == "" {
						extName = ident.Name
					}
				}
				var teamVal any
				if threadTeamName != "" {
					teamVal = threadTeamName
				}
				externalMark = map[string]any{
					"name": extName,
					"team": teamVal,
				}
			}
		}

		var forObj any
		if ex.forAgent != nil && *ex.forAgent > 0 {
			if ident, ok := agentsMap[*ex.forAgent]; ok {
				applySessionRuntimeToIdent(&ident, ex.forSession, sessMap)
				forObj = ident.toJSONForViewer(actor.UserID)
			}
		}

		var reqObj any
		if m.Kind == domain.MessageKindRequest {
			statuses := requestStatusesToJSONForViewer(m.RequestStatuses, actor.UserID, agentsMap)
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
			"deleted_by":         deletedByVal,
			"deleted_reason":     ex.deletedReason,
			"hidden":             ex.hiddenAt != nil,
			"hidden_at":          nullableTime(ex.hiddenAt),
			"hidden_by":          ex.hiddenBy,
			"removed_at":         nullableTime(ex.withdrawnAt),
			"withdrawn_at":       nullableTime(ex.withdrawnAt),
			"for":                forObj,
			"carrier":            m.Carrier,
			"request":            reqObj,
		}
		if externalMark != nil {
			item["external"] = externalMark
		}
		if secObj, ok := secretsByMsg[m.ID]; ok {
			item["secret"] = secObj
		}
		var sysMasks []domain.AgentTextMask
		if m.Kind == domain.MessageKindSystem {
			sysMasks = masksForSystemMessage(m, ex.eventDataRaw, actor.UserID, agentsMap)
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
				msgContent := domain.SanitizeSystemText(m.Content, sysMasks)
				item["content"] = msgContent
				causedByHandle := ""
				if m.CausedByAgent != nil {
					if ident, ok := agentsMap[*m.CausedByAgent]; ok && ident.Handle != "" {
						foreignCauser := isForeignOwner(actor.UserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType)
						baseHandle := ident.Handle
						if foreignCauser {
							baseHandle = ident.publicNameForForeign()
						}
						causedByHandle = baseHandle
						if m.CausedBySession != nil {
							if si, ok := sessMap[*m.CausedBySession]; ok {
								if si.role != "" {
									causedByHandle = baseHandle + " « " + si.role + " »"
								} else if si.code != "" && !foreignCauser {
									causedByHandle = baseHandle + "#" + si.code
								}
							}
						}
					}
				}
				if normEvent, normData := normalizeSystemEvent(m.Event, rawEvtData, msgContent, causedByHandle); normEvent != "" {
					item["event"] = normEvent
					if normData != nil {
						data := sanitizeSystemEventDataWithMasks(normData, sysMasks)
						item["event_data"] = data
						maps.Copy(sessionRefs, domain.SessionRefsIn(data))
					}
				}
			} else {
				item["event"] = m.Event
				if rawEvtData != nil {
					item["event_data"] = rawEvtData
				}
			}
		} else if ex.eventData != nil || len(m.EventData) > 0 {
			rawEvtData := ex.eventData
			if rawEvtData == nil && len(m.EventData) > 0 {
				var parsed any
				if json.Unmarshal(m.EventData, &parsed) == nil {
					rawEvtData = parsed
				}
			}
			if rawEvtData != nil {
				item["event_data"] = rawEvtData
			}
		}
		if m.Kind == domain.MessageKindSystem {
			item["content"] = domain.SanitizeSystemText(m.Content, sysMasks)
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
			maskedRx := maskReactionsForViewer(m.Reactions, actor.UserID, agentsMap)
			grouped := reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor))
			item["reactions"] = grouped
			reactionsMap[strconv.FormatInt(m.ID, 10)] = grouped
		} else {
			item["reactions"] = []map[string]any{}
		}
		items = append(items, item)
	}

	rt.shareHandoffLines(ctx, actor.UserID, items)
	if names := rt.sessionNames(ctx, threadID, sessionRefs); len(names) > 0 {
		for _, item := range items {
			if data, ok := item["event_data"].(map[string]any); ok && item["kind"] == domain.MessageKindSystem {
				item["event_data"] = domain.NameSessions(data, names)
			}
		}
	}

	timer.mark("build_items")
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
				maskedRx := maskReactionsForViewer(list, actor.UserID, agentsMap)
				reactionsMap[strconv.FormatInt(mid, 10)] = reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor))
			}
		}
	}

	timer.mark("thread_reactions")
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
		if len(secretsMap) > 0 {
			resp["secrets"] = secretsMap
		}
		refTexts := make([]string, 0, len(items)*2)
		for _, it := range items {
			if c, ok := it["content"].(string); ok && c != "" {
				refTexts = append(refTexts, c)
			}
			if s, ok := it["summary"].(string); ok && s != "" {
				refTexts = append(refTexts, s)
			}
			refTexts = appendOptionRefTexts(refTexts, it["options"])
		}
		if refs := rt.resolveTextRefs(ctx, actor, refTexts...); refs != nil {
			resp["refs"] = refs
		}
		timer.mark("refs")
	}
	return resp
}

func (rt *Router) queryThreadDecisions(ctx context.Context, threadID int64, limit int) ([]map[string]any, int) {
	items, total, _ := rt.queryThreadDecisionsPage(ctx, threadID, 0, limit)
	return items, total
}

func (rt *Router) queryThreadDecisionsPage(ctx context.Context, threadID int64, afterID int64, limit int) ([]map[string]any, int, bool) {
	items := make([]map[string]any, 0)
	if rt.deps.DB == nil || threadID <= 0 {
		return items, 0, false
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
		return items, 0, false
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
		  AND ($2::bigint = 0 OR d.id > $2::bigint)
		ORDER BY d.id ASC
		LIMIT $3
	`, threadID, afterID, limit+1)
	if err != nil {
		return items, total, false
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, tid       int64
			kind, text    string
			saidByHuman   bool
			messageID     *int64
			createdAt     time.Time
			authorName    *string
			authorMachine *string
			authorType    *string
			sessionCode   string
			saidByName    *string
			saidByMachine *string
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
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, total, hasMore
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
	rawCursor := strings.TrimSpace(r.URL.Query().Get("after"))
	if rawCursor == "" {
		rawCursor = strings.TrimSpace(r.URL.Query().Get("cursor"))
	}
	var afterID int64
	if rawCursor != "" {
		afterID, err = parsePositiveID(rawCursor, "after")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	items, total, hasMore := rt.queryThreadDecisionsPage(r.Context(), threadID, afterID, limit)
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
