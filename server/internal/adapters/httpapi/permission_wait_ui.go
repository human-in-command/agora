package httpapi

import (
	"context"
	"sort"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

// permissionWaitInstruction tells where a blocked session's permission can be
// answered: the card itself never answers the tool.
const permissionWaitInstruction = "Reply in the session's tool."

// buildPermissionWaitCard renders a permission wait card (or a wait read from
// raw activity) for the UI.
func buildPermissionWaitCard(c ports.PermissionWaitCard, source string) *permissionWaitCard {
	card := &permissionWaitCard{
		AgentType:   nullableStrPtr(c.AgentType),
		Description: nullableStrPtr(c.Description),
		Handle:      c.Handle,
		Instruction: permissionWaitInstruction,
		Machine:     c.Machine,
		Repo:        nullableStrPtr(c.Repo),
		Seen:        c.Seen,
		SessionCode: c.SessionCode,
		SessionID:   c.SessionID,
		SessionRole: nullableStrPtr(c.SessionRole),
		Since:       c.Key,
		Source:      source,
		Tool:        nullableStrPtr(c.Tool),
		Type:        domain.ActionTypePermissionWait,
	}
	if source == "action" {
		card.ID = permissionWaitID{action: c.ID}
		card.RequestedOn = c.RequestedAt.UTC().Format(time.RFC3339Nano)
	} else {
		card.ID = permissionWaitID{activitySession: c.SessionID}
	}
	return card
}

// loadOpenPermissionWaitCards returns the open permission wait cards (seen or
// not) of the sessions owned by the user. Ended sessions are skipped.
func (rt *Router) loadOpenPermissionWaitCards(ctx context.Context, ownerUserID int64) []ports.PermissionWaitCard {
	if rt.deps.DB == nil {
		return nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT x.id, s.id, COALESCE(x.parameters->>'depuis', ''),
		       COALESCE(x.parameters->>'tool', ''), COALESCE(x.parameters->>'description', ''),
		       x.parameters ? 'vue', x.requested_at,
		       a.name || '@' || m.name, COALESCE(a.agent_type, ''), COALESCE(a.repo, ''), m.name,
		       s.code, COALESCE(s.role, '')
		FROM actions x
		JOIN sessions s ON s.id = x.target_session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE x.type = $1 AND x.state = 'requested' AND s.ended_at IS NULL
		  AND m.owner_user_id = $2
		ORDER BY COALESCE(x.parameters->>'depuis', ''), x.id
	`, domain.ActionTypePermissionWait, ownerUserID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ports.PermissionWaitCard
	for rows.Next() {
		var c ports.PermissionWaitCard
		if err := rows.Scan(&c.ID, &c.SessionID, &c.Key, &c.Tool, &c.Description, &c.Seen, &c.RequestedAt,
			&c.Handle, &c.AgentType, &c.Repo, &c.Machine, &c.SessionCode, &c.SessionRole); err != nil {
			return out
		}
		out = append(out, c)
	}
	return out
}

// loadThreadActivityPermissionWaits reads, from live activity alone, the
// sessions of the thread owned by the user that are waiting for a permission
// right now. Without a command: it is not known.
func (rt *Router) loadThreadActivityPermissionWaits(ctx context.Context, ownerUserID, threadID int64, now time.Time) []ports.PermissionWaitCard {
	if rt.deps.DB == nil || rt.deps.Ephemeral == nil {
		return nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT s.id, a.name || '@' || m.name, COALESCE(a.agent_type, ''), COALESCE(a.repo, ''), m.name,
		       s.code, COALESCE(s.role, '')
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL AND m.owner_user_id = $2
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = $1 AND tp.agent_id = s.agent_id
		        AND (tp.session_id IS NULL OR tp.session_id = s.id)
		  )
	`, threadID, ownerUserID)
	if err != nil {
		return nil
	}
	cards := map[int64]ports.PermissionWaitCard{}
	ids := make([]int64, 0)
	for rows.Next() {
		var c ports.PermissionWaitCard
		if err := rows.Scan(&c.SessionID, &c.Handle, &c.AgentType, &c.Repo, &c.Machine, &c.SessionCode, &c.SessionRole); err == nil {
			cards[c.SessionID] = c
			ids = append(ids, c.SessionID)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return nil
	}
	pres, err := rt.deps.Ephemeral.GetPresences(ctx, ids)
	if err != nil {
		return nil
	}
	var out []ports.PermissionWaitCard
	for _, id := range ids {
		p, ok := pres[id]
		if !ok || isPresenceActivityStale(now, &p) {
			continue
		}
		if !domain.IsPermissionWaitActivity(normalizeActivityState(p.ActivityState), p.ActivityDetail) || p.ActivitySince == nil {
			continue
		}
		c := cards[id]
		c.Key = p.ActivitySince.UTC().Format(time.RFC3339Nano)
		out = append(out, c)
	}
	return out
}

// mergeThreadPermissionWaits keeps one entry per session of the thread, most
// precise first: an open permission request, otherwise the wait card (seen or
// not), otherwise the wait read from raw activity. Oldest wait first.
func mergeThreadPermissionWaits(requests, waitCards, activity []permissionCard, inThread map[int64]struct{}) []permissionCard {
	out := make([]permissionCard, 0, len(requests))
	taken := map[int64]struct{}{}
	add := func(list []permissionCard, filter bool) {
		for _, c := range list {
			sid := c.sessionID()
			if filter {
				if _, ok := inThread[sid]; !ok {
					continue
				}
			}
			if _, dup := taken[sid]; dup {
				continue
			}
			taken[sid] = struct{}{}
			out = append(out, c)
		}
	}
	add(requests, false)
	add(waitCards, true)
	add(activity, false)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].since() < out[j].since()
	})
	return out
}

func isPermissionWaitType(t string) bool {
	return strings.EqualFold(strings.TrimSpace(t), domain.ActionTypePermissionWait)
}
