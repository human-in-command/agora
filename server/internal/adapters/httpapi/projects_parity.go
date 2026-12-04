package httpapi

import (
	"context"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) lookupHumanDisplayName(ctx context.Context, userID int64) string {
	if rt.deps.DB == nil || userID <= 0 {
		return ""
	}
	var name string
	_ = rt.deps.DB.QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, userID).Scan(&name)
	return name
}

func (rt *Router) enrichProjectItemJSON(ctx context.Context, pv app.ProjectView, includeDetail bool) map[string]any {
	out := projectViewToJSON(pv)
	activeAgents := make([]map[string]any, 0)
	if rt.deps.DB != nil && pv.Repository.DisplayName != "" {
		// Recompute activity counters consistently for both list and detail endpoints.
		var liveSess, recentSess, openTh, recentTh int
		var lastAct *time.Time
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COUNT(DISTINCT s.id) FILTER (WHERE s.ended_at IS NULL),
			       COUNT(DISTINCT s.id) FILTER (WHERE s.last_seen_at >= now() - interval '7 days')
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE lower(a.repo) = lower($1) AND m.owner_user_id = $2
		`, pv.Repository.DisplayName, pv.Repository.OwnerUserID).Scan(&liveSess, &recentSess)
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COUNT(DISTINCT t.id) FILTER (WHERE t.state = 'open'),
			       COUNT(DISTINCT t.id) FILTER (WHERE t.last_activity_at >= now() - interval '7 days'),
			       MAX(t.last_activity_at)
			FROM threads t
			JOIN thread_participants tp ON tp.thread_id = t.id
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE lower(a.repo) = lower($1) AND m.owner_user_id = $2
		`, pv.Repository.DisplayName, pv.Repository.OwnerUserID).Scan(&openTh, &recentTh, &lastAct)
		score := liveSess*20 + recentSess*8 + openTh*5 + recentTh*2
		out["activity_score"] = score
		out["activity"] = map[string]any{
			"score":            score,
			"live_sessions":    liveSess,
			"recent_sessions":  recentSess,
			"open_threads":     openTh,
			"recent_threads":   recentTh,
			"last_activity_at": nullableTime(lastAct),
		}

		// Enrich sheet and versions with author_agent_id, author_session_id, author_machine.
		if sh, ok := out["sheet"].(map[string]any); ok && sh != nil {
			rt.enrichSheetAuthorFields(ctx, sh)
		}
		if vers, ok := out["versions"].([]map[string]any); ok {
			for _, v := range vers {
				rt.enrichSheetAuthorFields(ctx, v)
			}
		}

		// Normalize empty measured struct to nil on presences.
		if presList, ok := out["presences"].([]map[string]any); ok {
			for _, pr := range presList {
				if m, ok := pr["measured"].(domain.MeasuredPresence); ok {
					if len(m.SystemdUnits) == 0 && len(m.Timers) == 0 && len(m.K3sNamespaces) == 0 && len(m.Ports) == 0 && len(m.Domains) == 0 {
						pr["measured"] = nil
					}
				}
			}
		}

		if rows, err := rt.deps.DB.Query(ctx, `
			SELECT a.id, a.name,
			       CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END,
			       m.name, a.agent_type,
			       COUNT(s.id) FILTER (WHERE s.ended_at IS NULL),
			       a.last_seen_at
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.agent_id = a.id
			WHERE lower(a.repo) = lower($1) AND m.owner_user_id = $2 AND m.retired_at IS NULL
			GROUP BY a.id, a.name, m.name, a.agent_type, a.last_seen_at
			ORDER BY a.id ASC
		`, pv.Repository.DisplayName, pv.Repository.OwnerUserID); err == nil {
			defer rows.Close()
			for rows.Next() {
				var aid int64
				var name, handle, mach, aType string
				var sessCnt int
				var lastSeen time.Time
				if err := rows.Scan(&aid, &name, &handle, &mach, &aType, &sessCnt, &lastSeen); err == nil {
					activeAgents = append(activeAgents, map[string]any{
						"agent_id":      aid,
						"name":          name,
						"handle":        handle,
						"machine":       mach,
						"agent_type":    aType,
						"session_count": sessCnt,
						"last_seen_at":  lastSeen.UTC().Format(time.RFC3339Nano),
					})
				}
			}
		}
	}
	out["active_agents"] = activeAgents
	if includeDetail {
		out["mandate_history"] = []map[string]any{}
		out["merged_repositories"] = []map[string]any{}
	}
	return out
}

func (rt *Router) enrichSheetAuthorFields(ctx context.Context, sh map[string]any) {
	if rt.deps.DB == nil {
		return
	}
	idVal, _ := sh["id"].(int64)
	if idVal <= 0 {
		return
	}
	var aid, sid *int64
	var mach *string
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT author_agent_id, author_session_id, author_machine
		FROM repository_sheet_versions
		WHERE id = $1
	`, idVal).Scan(&aid, &sid, &mach)
	sh["author_agent_id"] = aid
	sh["author_session_id"] = sid
	sh["author_machine"] = mach
}

func (rt *Router) listProjectForgeAliasesJSON(ctx context.Context, actor domain.Actor) []map[string]any {
	out := make([]map[string]any, 0)
	if rt.deps.DB == nil || actor.UserID <= 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, alias_host, canonical_host, created_at, created_by
		FROM forge_aliases
		WHERE owner_user_id = $1
		ORDER BY id ASC
	`, actor.UserID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var aliasHost, canonHost, createdBy string
		var createdAt time.Time
		if err := rows.Scan(&id, &aliasHost, &canonHost, &createdAt, &createdBy); err == nil {
			out = append(out, map[string]any{
				"id":             id,
				"alias_host":     aliasHost,
				"canonical_host": canonHost,
				"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
				"created_by":     createdBy,
			})
		}
	}
	return out
}

func (rt *Router) listProjectMachinesJSON(ctx context.Context, actor domain.Actor) []map[string]any {
	out := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, name, kind
		FROM machines
		WHERE retired_at IS NULL AND kind = 'machine'
		  AND ($1::boolean OR owner_user_id = $2)
		ORDER BY id ASC
	`, actor.PlatformAdmin, actor.UserID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, kind string
		if err := rows.Scan(&id, &name, &kind); err == nil {
			out = append(out, map[string]any{
				"id":     id,
				"name":   name,
				"kind":   kind,
				"online": true,
			})
		}
	}
	return out
}
