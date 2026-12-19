package httpapi

import (
	"context"
	"time"
)

// forYouPermissions lists the permission cards of the viewer's active sessions:
// the open permission requests, then the blockages not yet seen of sessions
// that have no open request card.
func (rt *Router) forYouPermissions(ctx context.Context, userID int64, now time.Time) []permissionCard {
	out := make([]permissionCard, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
		       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
		       pr.options, pr.state, pr.since, pr.expires_on, pr.created_at,
		       s.code, s.role, a.name || '@' || m.name, COALESCE(a.agent_type, ''),
		       COALESCE(a.repo, ''), m.name
		FROM permission_requests pr
		JOIN sessions s ON s.id = pr.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = pr.machine_id
		WHERE pr.state = 'open'
		  AND pr.decided_at IS NULL
		  AND s.ended_at IS NULL
		  AND (pr.expires_on IS NULL OR pr.expires_on > $2)
		  AND m.owner_user_id = $1
		ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
		LIMIT 50
	`, userID, now)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var row uiPermissionRow
			if err := rows.Scan(
				&row.ID, &row.RequestID, &row.SessionID, &row.Kind, &row.Tool,
				&row.InputRaw, &row.InputTruncated, &row.InputSHA256,
				&row.OptionsRaw, &row.State, &row.Since, &row.ExpiresOn, &row.CreatedAt,
				&row.SessionCode, &row.SessionRole, &row.Handle, &row.AgentType,
				&row.Repo, &row.Machine,
			); err == nil {
				out = append(out, permissionCard{request: buildUIPermissionCard(row)})
			}
		}
	}
	return rt.appendPermissionWaitCards(ctx, userID, out)
}

// appendPermissionWaitCards adds the permission wait cards not yet seen, for
// sessions that do not already have an open permission request card.
func (rt *Router) appendPermissionWaitCards(ctx context.Context, userID int64, cards []permissionCard) []permissionCard {
	withRequest := make(map[int64]struct{}, len(cards))
	for _, pc := range cards {
		withRequest[pc.sessionID()] = struct{}{}
	}
	for _, wc := range rt.loadOpenPermissionWaitCards(ctx, userID) {
		if wc.Seen {
			continue
		}
		if _, dup := withRequest[wc.SessionID]; dup {
			continue
		}
		cards = append(cards, permissionCard{wait: buildPermissionWaitCard(wc, "action")})
	}
	return cards
}
