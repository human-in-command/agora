package httpapi

import (
	"context"
	"fmt"

	"agora/server/internal/domain"
)

// resolvePublicAgentNames delegates batch public-name resolution to the single
// PostgreSQL-backed ports.PublicAgentNameResolver implementation.
func (rt *Router) resolvePublicAgentNames(
	ctx context.Context,
	agentIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	uniqueIDs := dedupePositiveIDsHTTP(agentIDs)
	if len(uniqueIDs) == 0 {
		return map[int64]domain.PublicAgentName{}
	}
	if cache := publicNameCacheFromContext(ctx); cache != nil {
		return cache.resolveWithCache(uniqueIDs, sessionByAgent, func(ids []int64, sessions map[int64]int64) map[int64]domain.PublicAgentName {
			return rt.resolvePublicAgentNamesUncached(ctx, ids, sessions)
		})
	}
	return rt.resolvePublicAgentNamesUncached(ctx, uniqueIDs, sessionByAgent)
}

func (rt *Router) resolvePublicAgentNamesUncached(
	ctx context.Context,
	uniqueIDs []int64,
	sessionByAgent map[int64]int64,
) map[int64]domain.PublicAgentName {
	if rt.deps.PublicAgentNames != nil {
		if res := rt.deps.PublicAgentNames.ResolvePublicAgentNames(ctx, uniqueIDs, sessionByAgent); res != nil {
			return res
		}
	}
	if rt.deps.Messaging != nil {
		if res := rt.deps.Messaging.ResolvePublicAgentNames(ctx, uniqueIDs, sessionByAgent); res != nil {
			return res
		}
	}
	return map[int64]domain.PublicAgentName{}
}

// resolveThreadAgentIDsByRefs delegates thread-scoped legacy handle and bare
// agent name resolution to the single PostgreSQL-backed port so homonymous
// agents from unrelated threads/owners can never collide.
func (rt *Router) resolveThreadAgentIDsByRefs(ctx context.Context, threadID int64, handles []string, bareNames []string) []int64 {
	if threadID <= 0 || (len(handles) == 0 && len(bareNames) == 0) {
		return nil
	}
	if rt.deps.PublicAgentNames != nil {
		return rt.deps.PublicAgentNames.ResolveThreadAgentIDsByRefs(ctx, threadID, handles, bareNames)
	}
	if rt.deps.Messaging != nil {
		return rt.deps.Messaging.ResolveThreadAgentIDsByRefs(ctx, threadID, handles, bareNames)
	}
	return nil
}

// maskAgentHandleForViewer returns the public display name for a foreign
// non-human non-guest agent, or fallbackHandle unchanged for the owner,
// humans, and guests.
func (rt *Router) maskAgentHandleForViewer(ctx context.Context, viewerUserID, agentID int64, fallbackHandle string) string {
	if viewerUserID <= 0 || agentID <= 0 || rt.deps.DB == nil {
		return fallbackHandle
	}
	agentsMap, _ := rt.lookupAgentIdentities(ctx, viewerUserID, []int64{agentID}, nil)
	if ident, ok := agentsMap[agentID]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
		return ident.publicNameForForeign()
	}
	return fallbackHandle
}

// lookupAgentAvailabilityRefs returns active "dispo:<id>" references for the
// given agent IDs in teamID (empty map when teamID <= 0).
func (rt *Router) lookupAgentAvailabilityRefs(ctx context.Context, teamID int64, agentIDs []int64) map[int64]string {
	out := make(map[int64]string)
	if rt.deps.DB == nil || teamID <= 0 || len(agentIDs) == 0 {
		return out
	}
	now := rt.deps.Clock.Now().UTC()
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT agent_id, id
		FROM availabilities
		WHERE team_id = $1
		  AND agent_id = ANY($2::bigint[])
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > $3)
		ORDER BY id ASC
	`, teamID, dedupePositiveIDsHTTP(agentIDs), now)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var aid, avID int64
		if rows.Scan(&aid, &avID) == nil {
			if _, ok := out[aid]; !ok {
				out[aid] = fmt.Sprintf("dispo:%d", avID)
			}
		}
	}
	return out
}

// publicAgentRef returns "dispo:<n>" when the agent has an active team
// availability in the context, otherwise the opaque thread-scoped "agent:<id>".
func publicAgentRef(teamAvailRefs map[int64]string, agentID int64) string {
	if teamAvailRefs != nil {
		if ref := teamAvailRefs[agentID]; ref != "" {
			return ref
		}
	}
	return domain.FormatPublicAgentRef(agentID)
}

func dedupePositiveIDsHTTP(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
