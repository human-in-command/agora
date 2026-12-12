package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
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
		mandateHistory := make([]map[string]any, 0)
		mergedRepos := make([]map[string]any, 0)
		if rt.deps.DB != nil {
			if mRows, err := rt.deps.DB.Query(ctx, `
				SELECT id, scope, exceptions, granted_at, granted_by, revoked_at, revoked_by
				FROM repository_mandates
				WHERE repository_id = $1 AND owner_user_id = $2
				ORDER BY granted_at DESC, id DESC
			`, pv.Repository.ID, pv.Repository.OwnerUserID); err == nil {
				for mRows.Next() {
					var id int64
					var scope, exceptions, grantedBy string
					var grantedAt time.Time
					var revokedAt *time.Time
					var revokedBy *string
					if mRows.Scan(&id, &scope, &exceptions, &grantedAt, &grantedBy, &revokedAt, &revokedBy) == nil {
						mandateHistory = append(mandateHistory, map[string]any{
							"id":         id,
							"scope":      scope,
							"exceptions": exceptions,
							"active":     revokedAt == nil,
							"granted_at": grantedAt.UTC().Format(time.RFC3339Nano),
							"granted_by": grantedBy,
							"revoked_at": nullableTime(revokedAt),
							"revoked_by": revokedBy,
						})
					}
				}
				mRows.Close()
			}
			if mrRows, err := rt.deps.DB.Query(ctx, `
				SELECT src.id, rm.id, src.display_name, src.canonical_key, rm.merged_at, rm.merged_by
				FROM repository_merges rm
				JOIN repositories src ON src.id = rm.source_repository_id
				WHERE rm.target_repository_id = $1
				  AND rm.owner_user_id = $2
				  AND rm.reverted_at IS NULL
				ORDER BY rm.merged_at DESC, rm.id DESC
			`, pv.Repository.ID, pv.Repository.OwnerUserID); err == nil {
				for mrRows.Next() {
					var srcID, mergeID int64
					var displayName, canonicalKey, mergedBy string
					var mergedAt time.Time
					if mrRows.Scan(&srcID, &mergeID, &displayName, &canonicalKey, &mergedAt, &mergedBy) == nil {
						mergedRepos = append(mergedRepos, map[string]any{
							"id":            srcID,
							"merge_id":      mergeID,
							"display_name":  displayName,
							"canonical_key": canonicalKey,
							"merged_at":     mergedAt.UTC().Format(time.RFC3339Nano),
							"merged_by":     mergedBy,
						})
					}
				}
				mrRows.Close()
			}
		}
		out["mandate_history"] = mandateHistory
		out["merged_repositories"] = mergedRepos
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

func (rt *Router) listForgeAliasesForOwner(ctx context.Context, userID int64) ([]map[string]any, error) {
	out := make([]map[string]any, 0)
	if rt.deps.DB == nil || userID <= 0 {
		return out, nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, alias_host, canonical_host, created_at, created_by
		FROM forge_aliases
		WHERE owner_user_id = $1
		ORDER BY canonical_host ASC, alias_host ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var aliasHost, canonHost, createdBy string
		var createdAt time.Time
		if err := rows.Scan(&id, &aliasHost, &canonHost, &createdAt, &createdBy); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":             id,
			"alias_host":     aliasHost,
			"canonical_host": canonHost,
			"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
			"created_by":     createdBy,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (rt *Router) listProjectForgeAliasesJSON(ctx context.Context, actor domain.Actor) []map[string]any {
	out, err := rt.listForgeAliasesForOwner(ctx, actor.UserID)
	if err != nil {
		return make([]map[string]any, 0)
	}
	return out
}

func (rt *Router) listProjectMachinesJSON(ctx context.Context, actor domain.Actor) []map[string]any {
	out := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, name, kind,
		       (SELECT MAX(i.measured_at) FROM installations i WHERE i.machine_id = machines.id),
		       (SELECT MAX(s.last_seen_at) FROM sessions s JOIN agents a ON a.id = s.agent_id
		        WHERE a.machine_id = machines.id AND s.ended_at IS NULL)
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
		var live domain.MachineLiveness
		if err := rows.Scan(&id, &name, &kind, &live.ConnectorSeenAt, &live.SessionSeenAt); err == nil {
			out = append(out, map[string]any{
				"id":     id,
				"name":   name,
				"kind":   kind,
				"online": domain.IsMachineOnline(live, time.Now().UTC(), domain.MachineConnectorWindow, domain.MachineSessionWindow),
			})
		}
	}
	return out
}

func (rt *Router) loadForYouProjectAlerts(ctx context.Context, actor domain.Actor, data ports.UIForYouData, now time.Time) []map[string]any {
	if rt.deps.Projects != nil && actor.UserID > 0 {
		keys := make(map[int64]string, len(data.ProjectAlerts))
		for _, a := range data.ProjectAlerts {
			keys[a.RepositoryID] = a.RepositoryKey
		}
		if list, err := rt.deps.Projects.ForYouAlerts(ctx, actor.UserID); err == nil {
			// Populate repository_key for alerts created lazily by ForYouAlerts
			// (e.g. overdue dispute escalations not yet present in data.ProjectAlerts).
			if rt.deps.DB != nil && len(list) > 0 {
				missing := make([]int64, 0)
				seen := make(map[int64]bool, len(list))
				for _, it := range list {
					rid := it.Alert.RepositoryID
					if keys[rid] == "" && !seen[rid] {
						seen[rid] = true
						missing = append(missing, rid)
					}
				}
				if len(missing) > 0 {
					if rRows, qErr := rt.deps.DB.Query(ctx, `
						SELECT id, canonical_key FROM repositories WHERE id = ANY($1::bigint[])
					`, missing); qErr == nil {
						for rRows.Next() {
							var rid int64
							var ckey string
							if rRows.Scan(&rid, &ckey) == nil {
								keys[rid] = ckey
							}
						}
						rRows.Close()
					}
				}
			}
			out := make([]map[string]any, 0, len(list))
			for _, it := range list {
				a := it.Alert
				diff := make([]domain.SheetDiffEntry, 0)
				if a.Diff != nil {
					diff = a.Diff
				}
				out = append(out, map[string]any{
					"id":              a.ID,
					"repository_id":   a.RepositoryID,
					"repository_key":  keys[a.RepositoryID],
					"repository_name": it.DisplayName,
					"display_name":    it.DisplayName,
					"kind":            a.Kind,
					"base_version":    a.BaseVersion,
					"new_version":     a.NewVersion,
					"base_author":     it.BaseAuthor,
					"new_author":      it.NewAuthor,
					"actor_label":     a.ActorLabel,
					"reason":          a.Reason,
					"diff":            diff,
					"dispute_at":      formatOptionalTime(a.DisputeAt),
					"created_at":      a.CreatedAt.UTC().Format(time.RFC3339Nano),
				})
			}
			return out
		}
	}
	alerts := make([]map[string]any, 0, len(data.ProjectAlerts))
	alertDiffs := make(map[int64]any)
	if rt.deps.DB != nil && len(data.ProjectAlerts) > 0 {
		alertIDs := make([]int64, 0, len(data.ProjectAlerts))
		for _, a := range data.ProjectAlerts {
			alertIDs = append(alertIDs, a.ID)
		}
		if aRows, err := rt.deps.DB.Query(ctx, `
			SELECT id, diff FROM repository_alerts WHERE id = ANY($1::bigint[])
		`, alertIDs); err == nil {
			for aRows.Next() {
				var id int64
				var raw []byte
				if aRows.Scan(&id, &raw) == nil && len(raw) > 0 {
					var parsed any
					if json.Unmarshal(raw, &parsed) == nil {
						alertDiffs[id] = parsed
					}
				}
			}
			aRows.Close()
		}
	}
	for _, a := range data.ProjectAlerts {
		diffVal := alertDiffs[a.ID]
		if diffVal == nil {
			diffVal = []any{}
		}
		alerts = append(alerts, map[string]any{
			"id":              a.ID,
			"repository_id":   a.RepositoryID,
			"repository_key":  a.RepositoryKey,
			"repository_name": a.RepositoryName,
			"display_name":    a.RepositoryName,
			"spaces":          nonNilStrings(a.Spaces),
			"all_spaces":      a.AllSpaces,
			"kind":            a.Kind,
			"base_version":    a.BaseVersion,
			"new_version":     a.NewVersion,
			"actor_label":     a.ActorLabel,
			"reason":          a.Reason,
			"diff":            diffVal,
			"created_at":      a.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	_ = actor
	_ = now
	return alerts
}
