package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// loadPendingInvites loads the invitations of a thread that await an answer:
// the agent invites the owner decides on, then the pending invitations.
func (rt *Router) loadPendingInvites(ctx context.Context, actor domain.Actor, threadID int64, agentsMap map[int64]agentIdentityRow) []pendingInviteResponse {
	invites := make([]pendingInviteResponse, 0)
	if rt.deps.DB == nil {
		return invites
	}
	invites = append(invites, rt.loadPendingAgentInvites(ctx, actor, threadID, agentsMap)...)
	invites = append(invites, rt.loadPendingInvitations(ctx, actor, threadID)...)
	return invites
}

// rawAgentInvite is an agent invite as read from the database.
type rawAgentInvite struct {
	id, targetAgentID, ownerUserID, reqAgentID  int64
	targetAgentName, agentType, ownerName, reqH string
	createdAt                                   time.Time
}

// loadPendingAgentInvites loads the agent invites awaiting the owner's decision.
func (rt *Router) loadPendingAgentInvites(ctx context.Context, actor domain.Actor, threadID int64, agentsMap map[int64]agentIdentityRow) []pendingInviteResponse {
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT p.id, p.target_agent_id, a.name, a.agent_type, p.owner_user_id,
			       COALESCE(NULLIF(u.display_name, ''), u.login),
			       COALESCE(p.requester_agent_id, 0), p.requester_handle, p.created_at
			FROM pending_agent_invites p
			JOIN agents a ON a.id = p.target_agent_id
			JOIN users u ON u.id = p.owner_user_id
			WHERE p.thread_id = $1
			  AND p.state = 'pending'
			ORDER BY p.created_at ASC, p.id ASC
		`, threadID)
	if err != nil {
		return nil
	}
	var raws []rawAgentInvite
	var foreignAgentIDs []int64
	for rows.Next() {
		var r rawAgentInvite
		if err := rows.Scan(
			&r.id, &r.targetAgentID, &r.targetAgentName, &r.agentType, &r.ownerUserID,
			&r.ownerName, &r.reqAgentID, &r.reqH, &r.createdAt,
		); err == nil {
			if isForeignOwner(actor.UserID, r.ownerUserID) && !isHumanAgentType(r.agentType) {
				foreignAgentIDs = append(foreignAgentIDs, r.targetAgentID)
			}
			raws = append(raws, r)
		}
	}
	rows.Close()
	pubNames := rt.resolvePublicAgentNames(ctx, foreignAgentIDs, nil)
	out := make([]pendingInviteResponse, 0, len(raws))
	for _, r := range raws {
		displayName := r.targetAgentName
		var pubSrc *string
		if isForeignOwner(actor.UserID, r.ownerUserID) && !isHumanAgentType(r.agentType) {
			pn, ok := pubNames[r.targetAgentID]
			if !ok {
				pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: r.ownerName,
					AgentType:        r.agentType,
				})
			}
			displayName = pn.Name
			pubSrc = ptrOf(pn.Source)
		}
		reqHandle := rt.inviteRequesterHandle(ctx, actor.UserID, r, agentsMap)
		out = append(out, pendingInviteResponse{
			Agent:            displayName,
			CanDecide:        ptrOf(actor.Kind == domain.ActorOperator && actor.UserID > 0 && r.ownerUserID == actor.UserID),
			CreatedAt:        r.createdAt.UTC().Format(time.RFC3339Nano),
			ID:               r.id,
			OwnerName:        ptrOf(r.ownerName),
			OwnerUserID:      ptrOf(r.ownerUserID),
			PublicNameSource: pubSrc,
			RequesterHandle:  ptrOf(reqHandle),
			TargetAgentID:    r.targetAgentID,
			TargetAgentName:  displayName,
		})
	}
	return out
}

// inviteRequesterHandle is who asked for the invite: a foreign agent shows its
// public name, and a requester the page does not know is masked by lookup.
func (rt *Router) inviteRequesterHandle(ctx context.Context, viewerUserID int64, r rawAgentInvite, agentsMap map[int64]agentIdentityRow) string {
	if r.reqAgentID <= 0 {
		return r.reqH
	}
	ident, ok := agentsMap[r.reqAgentID]
	if !ok {
		return rt.maskAgentHandleForViewer(ctx, viewerUserID, r.reqAgentID, r.reqH)
	}
	if isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
		return ident.publicNameForForeign()
	}
	return r.reqH
}

// rawInvitation is a pending invitation as read from the database.
type rawInvitation struct {
	id, agID, ownerUID                  int64
	agName, agType, machName, ownerName string
	createdAt, expiresAt                time.Time
}

// loadPendingInvitations loads the invitations of agents that have not
// answered yet.
func (rt *Router) loadPendingInvitations(ctx context.Context, actor domain.Actor, threadID int64) []pendingInviteResponse {
	rows, err := rt.deps.DB.Query(ctx, `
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
		`, threadID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var raws []rawInvitation
	var foreignAgentIDs []int64
	for rows.Next() {
		var r rawInvitation
		if err := rows.Scan(&r.id, &r.agID, &r.agName, &r.agType, &r.machName, &r.ownerUID, &r.ownerName, &r.createdAt, &r.expiresAt); err == nil {
			if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.agType) {
				foreignAgentIDs = append(foreignAgentIDs, r.agID)
			}
			raws = append(raws, r)
		}
	}
	pubNames := rt.resolvePublicAgentNames(ctx, foreignAgentIDs, nil)
	out := make([]pendingInviteResponse, 0, len(raws))
	for _, r := range raws {
		agentLabel := r.agName
		targetName := r.agName
		var pubSrc *string
		if actor.UserID > 0 && r.ownerUID == actor.UserID {
			agentLabel = r.agName + "@" + r.machName
		} else if isForeignOwner(actor.UserID, r.ownerUID) && !isHumanAgentType(r.agType) {
			pn, ok := pubNames[r.agID]
			if !ok {
				pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: r.ownerName,
					AgentType:        r.agType,
				})
			}
			agentLabel = pn.Name
			targetName = pn.Name
			pubSrc = ptrOf(pn.Source)
		}
		out = append(out, pendingInviteResponse{
			Agent:            agentLabel,
			CreatedAt:        r.createdAt.UTC().Format(time.RFC3339Nano),
			ExpiresAt:        ptrOf(r.expiresAt.UTC().Format(time.RFC3339Nano)),
			ID:               r.id,
			PublicNameSource: pubSrc,
			State:            "pending",
			TargetAgentID:    r.agID,
			TargetAgentName:  targetName,
		})
	}
	return out
}
