package httpapi

import (
	"context"
	"strings"
	"time"

	"agora/server/internal/ports"
)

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

// lookupAgentIdentities reads the agents and sessions a view refers to, with
// everything their runtime state needs: deliverers, metrics, models, outages
// and presence.
func (rt *Router) lookupAgentIdentities(ctx context.Context, viewerUserID int64, agentIDs []int64, sessionIDs []int64) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	agents := make(map[int64]agentIdentityRow)
	sessInfo := make(map[int64]sessionRuntimeRow)
	if rt.deps.DB == nil {
		return agents, sessInfo
	}
	rt.loadAgentIdentityRows(ctx, viewerUserID, agentIDs, agents)
	if len(sessionIDs) == 0 {
		return agents, sessInfo
	}
	machIDs := rt.loadSessionRuntimeRows(ctx, sessionIDs, sessInfo)
	rt.addSessionMachineState(ctx, machIDs, sessInfo)
	rt.addSessionPresences(ctx, sessionIDs, sessInfo)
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
	rt.loadAgentIdentityRows(ctx, viewerUserID, agentIDs, agents)
	if len(sessionIDs) == 0 {
		return agents, sessInfo
	}
	rt.loadSessionListRows(ctx, sessionIDs, sessInfo)
	rt.addSessionPresences(ctx, sessionIDs, sessInfo)
	return agents, sessInfo
}

// loadAgentIdentityRows reads the agents into agents; the public name of the
// ones that belong to someone else is resolved apart.
func (rt *Router) loadAgentIdentityRows(ctx context.Context, viewerUserID int64, agentIDs []int64, agents map[int64]agentIdentityRow) {
	if len(agentIDs) == 0 {
		return
	}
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
	if len(foreignIDs) == 0 {
		return
	}
	for id, pn := range rt.resolvePublicAgentNames(ctx, foreignIDs, nil) {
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

// loadSessionRuntimeRows reads the sessions with their runtime state into
// sessInfo and returns the machines they run on.
func (rt *Router) loadSessionRuntimeRows(ctx context.Context, sessionIDs []int64, sessInfo map[int64]sessionRuntimeRow) []int64 {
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
	if err != nil {
		return nil
	}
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
	machIDs := make([]int64, 0, len(machSet))
	for mid := range machSet {
		machIDs = append(machIDs, mid)
	}
	return machIDs
}

// addSessionMachineState marks the sessions whose tool is in an outage on
// their machine and gives them the models their installation declares.
func (rt *Router) addSessionMachineState(ctx context.Context, machIDs []int64, sessInfo map[int64]sessionRuntimeRow) {
	if len(machIDs) == 0 {
		return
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

// loadSessionListRows reads only what thread lists need of a session.
func (rt *Router) loadSessionListRows(ctx context.Context, sessionIDs []int64, sessInfo map[int64]sessionRuntimeRow) {
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, COALESCE(s.code, ''), COALESCE(s.role, ''), s.model, s.tool_account_id, COALESCE(ta.provider, ''), COALESCE(ta.label, '')
			FROM sessions s
			LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
			WHERE s.id = ANY($1::bigint[])
		`, sessionIDs)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var sr sessionRuntimeRow
		if err := rows.Scan(&id, &sr.code, &sr.role, &sr.model, &sr.toolAccountID, &sr.provider, &sr.accountLabel); err == nil {
			sessInfo[id] = sr
		}
	}
}

// addSessionPresences gives the sessions their presence.
func (rt *Router) addSessionPresences(ctx context.Context, sessionIDs []int64, sessInfo map[int64]sessionRuntimeRow) {
	if rt.deps.Orchestration == nil {
		return
	}
	for sid, p := range rt.deps.Orchestration.GetSessionPresences(ctx, sessionIDs) {
		if sr, ok := sessInfo[sid]; ok {
			cp := p
			sr.presence = &cp
			sessInfo[sid] = sr
		}
	}
}
