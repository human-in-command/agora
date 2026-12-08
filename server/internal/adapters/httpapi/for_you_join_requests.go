package httpapi

import (
	"context"
	"time"
)

func (rt *Router) loadForYouJoinRequests(ctx context.Context, userID int64, now time.Time) []map[string]any {
	joinRequestsOut := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return joinRequestsOut
	}
	if jrRows, err := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT ON (er.thread_id, COALESCE(er.session_id, 0), er.agent_id)
		       er.id, er.thread_id, t.subject, a.name, m.name, m.owner_user_id,
		       s.code, s.role, `+sessionRepoSQLExpr("NULL")+`, COALESCE(er.reason, ''), er.created_at
		FROM entry_requests er
		JOIN threads t ON t.id = er.thread_id
		JOIN agents a ON a.id = er.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = er.session_id
		WHERE (
		    t.owner_user_id = $1
		    OR EXISTS (
		      SELECT 1 FROM thread_participants hp
		      JOIN agents ha ON ha.id = hp.agent_id
		      WHERE hp.thread_id = t.id AND ha.user_id = $1
		    )
		    OR (t.scope = 'team' AND t.team_id IS NOT NULL AND EXISTS (
		      SELECT 1 FROM team_members tm WHERE tm.team_id = t.team_id AND tm.user_id = $1
		    ))
		  )
		  AND t.state NOT IN ('archived', 'archive')
		  AND er.created_at >= $2
		  AND er.resolved_at IS NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM thread_participants tp
		    WHERE tp.thread_id = er.thread_id
		      AND ((er.session_id IS NOT NULL AND tp.session_id = er.session_id)
		           OR (er.session_id IS NULL AND tp.agent_id = er.agent_id))
		  )
		ORDER BY er.thread_id, COALESCE(er.session_id, 0), er.agent_id, er.created_at DESC
		LIMIT 50
	`, userID, now.Add(-48*time.Hour)); err == nil {
		defer jrRows.Close()
		for jrRows.Next() {
			var id, tid int64
			var tSubj, aName, mName, reason string
			var ownerUID *int64
			var sCode, sRole, repo *string
			var createdAt time.Time
			if err := jrRows.Scan(&id, &tid, &tSubj, &aName, &mName, &ownerUID, &sCode, &sRole, &repo, &reason, &createdAt); err == nil {
				own := ownerUID == nil || *ownerUID == userID
				who := aName
				if own {
					who = aName + "@" + mName
				}
				ref := who
				if sCode != nil && *sCode != "" {
					ref = who + "#" + *sCode
				}
				var repoOut any
				if own && repo != nil && *repo != "" {
					repoOut = *repo
				}
				joinRequestsOut = append(joinRequestsOut, map[string]any{
					"id":             id,
					"thread_id":      tid,
					"thread_subject": tSubj,
					"who":            who,
					"agent":          aName,
					"session_code":   sCode,
					"session_role":   sRole,
					"repository":     repoOut,
					"ref":            ref,
					"reason":         reason,
					"requested_on":   createdAt.UTC().Format(time.RFC3339Nano),
				})
			}
		}
	}
	return joinRequestsOut
}
