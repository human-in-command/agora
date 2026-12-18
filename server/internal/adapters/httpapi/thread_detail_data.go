package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// loadDetailHuman loads the name and the human agent of the viewer.
func (rt *Router) loadDetailHuman(ctx context.Context, userID int64) (humanAgentID int64, humanName string) {
	if rt.deps.DB == nil || userID <= 0 {
		return 0, ""
	}
	_ = rt.deps.DB.QueryRow(ctx, `
				SELECT COALESCE(display_name, login) FROM users WHERE id = $1
			`, userID).Scan(&humanName)
	_ = rt.deps.DB.QueryRow(ctx, `
				SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain') ORDER BY id ASC LIMIT 1
			`, userID).Scan(&humanAgentID)
	return humanAgentID, humanName
}

// loadRepoTints loads the repo colour slots and custom hex colours of a user.
func (rt *Router) loadRepoTints(ctx context.Context, userID int64) (slots map[string]int, colors map[string]string) {
	slots = make(map[string]int)
	colors = make(map[string]string)
	if rt.deps.DB == nil || userID <= 0 {
		return slots, colors
	}
	rows, err := rt.deps.DB.Query(ctx, `
				SELECT repo, slot, color FROM repo_colors WHERE owner_user_id = $1 ORDER BY repo ASC
			`, userID)
	if err != nil {
		return slots, colors
	}
	defer rows.Close()
	for rows.Next() {
		var repo string
		var slot int
		var hexColor *string
		if err := rows.Scan(&repo, &slot, &hexColor); err == nil {
			slots[repo] = slot
			if hexColor != nil && *hexColor != "" {
				colors[repo] = *hexColor
			}
		}
	}
	return slots, colors
}

// loadThreadGuests loads the guests (gateways) of a thread.
func (rt *Router) loadThreadGuests(ctx context.Context, threadID int64, now time.Time) []threadGuestResponse {
	guests := make([]threadGuestResponse, 0)
	if rt.deps.DB == nil {
		return guests
	}
	rows, err := rt.deps.DB.Query(ctx, `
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
		`, threadID)
	if err != nil {
		return guests
	}
	defer rows.Close()
	for rows.Next() {
		var name, state, hist, perms string
		var expiresAt time.Time
		var activatedAt, seenAt, prevCallAt *time.Time
		var readUpto int64
		if err := rows.Scan(&name, &state, &expiresAt, &activatedAt, &seenAt, &prevCallAt, &hist, &readUpto, &perms); err != nil {
			continue
		}
		g := threadGuestResponse{
			ActivatedAt: nullableTimeStr(activatedAt),
			ExpiresOn:   expiresAt.UTC().Format(time.RFC3339Nano),
			History:     hist,
			Name:        name,
			Permissions: perms,
			SeenAt:      nullableTimeStr(seenAt),
			State:       state,
		}
		if activatedAt != nil {
			g.Presence = buildGatewayPresence(seenAt, prevCallAt, readUpto, now)
		}
		guests = append(guests, g)
	}
	return guests
}

// loadHibernatedHandoffs loads, per session, its latest hibernation handoff.
func (rt *Router) loadHibernatedHandoffs(ctx context.Context, sessionIDs []int64) map[int64]threadHandoffResponse {
	out := make(map[int64]threadHandoffResponse)
	if rt.deps.DB == nil || len(sessionIDs) == 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
			SELECT DISTINCT ON (session_id) session_id, id, state,
			       (handoff_note IS NOT NULL AND handoff_note <> '') AS has_note,
			       trigger_kind
			FROM handoffs
			WHERE session_id = ANY($1::bigint[]) AND state = 'hibernated'
			ORDER BY session_id, id DESC
		`, sessionIDs)
	if err != nil {
		return out
	}
	for rows.Next() {
		var sid, hid int64
		var st, trig string
		var hasNote bool
		if rows.Scan(&sid, &hid, &st, &hasNote, &trig) == nil {
			out[sid] = threadHandoffResponse{HasNote: &hasNote, ID: &hid, State: st, Trigger: &trig}
		}
	}
	rows.Close()
	return out
}

// loadThreadVisibleTo lists who can see a team thread restricted to its
// participants: the humans in it and the owners of the sessions that stand in
// for their team. Nil when it is not restricted or the read fails.
func (rt *Router) loadThreadVisibleTo(ctx context.Context, th domain.ThreadDetail) []string {
	if th.Scope != "team" || th.TeamVisibility != "participants" || rt.deps.DB == nil {
		return nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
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
		`, th.ID)
	if err != nil {
		return nil
	}
	names := make([]string, 0)
	for rows.Next() {
		var nm string
		if rows.Scan(&nm) == nil && nm != "" {
			names = append(names, nm)
		}
	}
	rows.Close()
	return names
}
