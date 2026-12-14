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
	if rt.deps.Sessions == nil || userID <= 0 {
		return ""
	}
	name, err := rt.deps.Sessions.GetUserDisplayName(ctx, userID)
	if err != nil {
		return ""
	}
	return name
}

func (rt *Router) enrichProjectItemJSON(ctx context.Context, pv app.ProjectView, includeDetail bool) map[string]any {
	out := projectViewToJSON(pv)
	activeAgents := make([]map[string]any, 0)
	if rt.deps.Projects != nil && pv.Repository.DisplayName != "" {
		if sh, ok := out["sheet"].(map[string]any); ok && sh != nil {
			rt.enrichSheetAuthorFields(ctx, sh)
		}
		if vers, ok := out["versions"].([]map[string]any); ok {
			for _, v := range vers {
				rt.enrichSheetAuthorFields(ctx, v)
			}
		}
		normalizeProjectPresenceMeasured(out)
		activeAgents = rt.buildProjectActiveAgentsJSON(ctx, pv.Repository.DisplayName, pv.Repository.OwnerUserID)
	}
	out["active_agents"] = activeAgents
	if includeDetail {
		mandateHistory, mergedRepos := make([]map[string]any, 0), make([]map[string]any, 0)
		if rt.deps.Projects != nil {
			mandateHistory = rt.buildProjectMandateHistoryJSON(ctx, pv.Repository.ID, pv.Repository.OwnerUserID)
			mergedRepos = rt.buildProjectMergedReposJSON(ctx, pv.Repository.ID, pv.Repository.OwnerUserID)
		}
		out["mandate_history"] = mandateHistory
		out["merged_repositories"] = mergedRepos
	}
	return out
}

func normalizeProjectPresenceMeasured(out map[string]any) {
	presList, ok := out["presences"].([]map[string]any)
	if !ok {
		return
	}
	for _, pr := range presList {
		m, ok := pr["measured"].(domain.MeasuredPresence)
		if !ok {
			continue
		}
		if len(m.SystemdUnits) == 0 && len(m.Timers) == 0 && len(m.K3sNamespaces) == 0 && len(m.Ports) == 0 && len(m.Domains) == 0 {
			pr["measured"] = nil
		}
	}
}

func (rt *Router) buildProjectActiveAgentsJSON(ctx context.Context, displayName string, ownerUserID int64) []map[string]any {
	rows, err := rt.deps.Projects.ListProjectActiveAgents(ctx, displayName, ownerUserID)
	if err != nil {
		return make([]map[string]any, 0)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"agent_id": row.AgentID, "name": row.Name, "handle": row.Handle,
			"machine": row.Machine, "agent_type": row.AgentType,
			"session_count": row.SessionCount, "last_seen_at": row.LastSeenAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return out
}

func (rt *Router) buildProjectMandateHistoryJSON(ctx context.Context, repositoryID, ownerUserID int64) []map[string]any {
	rows, err := rt.deps.Projects.ListRepositoryMandateHistory(ctx, repositoryID, ownerUserID)
	if err != nil {
		return make([]map[string]any, 0)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id": row.ID, "scope": row.Scope, "exceptions": row.Exceptions,
			"active": row.RevokedAt == nil, "granted_at": row.GrantedAt.UTC().Format(time.RFC3339Nano),
			"granted_by": row.GrantedBy, "revoked_at": nullableTime(row.RevokedAt), "revoked_by": row.RevokedBy,
		})
	}
	return out
}

func (rt *Router) buildProjectMergedReposJSON(ctx context.Context, repositoryID, ownerUserID int64) []map[string]any {
	rows, err := rt.deps.Projects.ListRepositoryMergedSources(ctx, repositoryID, ownerUserID)
	if err != nil {
		return make([]map[string]any, 0)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id": row.SourceRepoID, "merge_id": row.MergeID, "display_name": row.DisplayName,
			"canonical_key": row.CanonicalKey, "merged_at": row.MergedAt.UTC().Format(time.RFC3339Nano), "merged_by": row.MergedBy,
		})
	}
	return out
}

func (rt *Router) enrichSheetAuthorFields(ctx context.Context, sh map[string]any) {
	if rt.deps.Projects == nil {
		return
	}
	idVal, _ := sh["id"].(int64)
	if idVal <= 0 {
		return
	}
	authors, err := rt.deps.Projects.GetSheetVersionAuthors(ctx, idVal)
	if err != nil {
		return
	}
	sh["author_agent_id"] = authors.AuthorAgentID
	sh["author_session_id"] = authors.AuthorSessionID
	sh["author_machine"] = authors.AuthorMachine
}

func (rt *Router) listForgeAliasesForOwner(ctx context.Context, userID int64) ([]map[string]any, error) {
	out := make([]map[string]any, 0)
	if rt.deps.Projects == nil || userID <= 0 {
		return out, nil
	}
	rows, err := rt.deps.Projects.ListForgeAliasesByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	out = make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id": row.ID, "alias_host": row.AliasHost, "canonical_host": row.CanonicalHost,
			"created_at": row.CreatedAt.UTC().Format(time.RFC3339Nano), "created_by": row.CreatedBy,
		})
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
	if rt.deps.Projects == nil {
		return out
	}
	items, err := rt.deps.Projects.ListProjectMachines(ctx, actor.PlatformAdmin, actor.UserID)
	if err != nil {
		return out
	}
	out = make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any{"id": item.ID, "name": item.Name, "kind": item.Kind, "online": item.Online})
	}
	return out
}

func (rt *Router) loadForYouProjectAlerts(ctx context.Context, actor domain.Actor, data ports.UIForYouData, _ time.Time) []map[string]any {
	if rt.deps.Projects != nil && actor.UserID > 0 {
		keys := make(map[int64]string, len(data.ProjectAlerts))
		for _, a := range data.ProjectAlerts {
			keys[a.RepositoryID] = a.RepositoryKey
		}
		if list, err := rt.deps.Projects.ForYouAlerts(ctx, actor.UserID); err == nil {
			rt.populateMissingProjectAlertKeys(ctx, list, keys)
			out := make([]map[string]any, 0, len(list))
			for _, it := range list {
				out = append(out, buildForYouProjectAlertFromService(it, keys[it.Alert.RepositoryID]))
			}
			return out
		}
	}
	alertDiffs := rt.loadProjectAlertDiffs(ctx, data.ProjectAlerts)
	alerts := make([]map[string]any, 0, len(data.ProjectAlerts))
	for _, a := range data.ProjectAlerts {
		alerts = append(alerts, buildForYouProjectAlertFallback(a, alertDiffs[a.ID]))
	}
	return alerts
}

func (rt *Router) populateMissingProjectAlertKeys(ctx context.Context, list []app.AlertListItem, keys map[int64]string) {
	if rt.deps.Projects == nil || len(list) == 0 {
		return
	}
	missing := make([]int64, 0)
	seen := make(map[int64]bool, len(list))
	for _, it := range list {
		rid := it.Alert.RepositoryID
		if keys[rid] == "" && !seen[rid] {
			seen[rid] = true
			missing = append(missing, rid)
		}
	}
	if len(missing) == 0 {
		return
	}
	fetched, err := rt.deps.Projects.ListRepositoryKeysByIDs(ctx, missing)
	if err != nil {
		return
	}
	for rid, ckey := range fetched {
		keys[rid] = ckey
	}
}

func (rt *Router) loadProjectAlertDiffs(ctx context.Context, projectAlerts []ports.UIProjectAlertRow) map[int64]any {
	alertDiffs := make(map[int64]any)
	if rt.deps.Projects == nil || len(projectAlerts) == 0 {
		return alertDiffs
	}
	alertIDs := make([]int64, 0, len(projectAlerts))
	for _, a := range projectAlerts {
		alertIDs = append(alertIDs, a.ID)
	}
	rawDiffs, err := rt.deps.Projects.ListRepositoryAlertDiffs(ctx, alertIDs)
	if err != nil {
		return alertDiffs
	}
	for id, raw := range rawDiffs {
		if len(raw) == 0 {
			continue
		}
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			alertDiffs[id] = parsed
		}
	}
	return alertDiffs
}

func buildForYouProjectAlertFromService(it app.AlertListItem, repoKey string) map[string]any {
	a := it.Alert
	diff := make([]domain.SheetDiffEntry, 0)
	if a.Diff != nil {
		diff = a.Diff
	}
	return map[string]any{
		"id": a.ID, "repository_id": a.RepositoryID, "repository_key": repoKey,
		"repository_name": it.DisplayName, "display_name": it.DisplayName, "kind": a.Kind,
		"base_version": a.BaseVersion, "new_version": a.NewVersion,
		"base_author": it.BaseAuthor, "new_author": it.NewAuthor,
		"actor_label": a.ActorLabel, "reason": a.Reason, "diff": diff,
		"dispute_at": formatOptionalTime(a.DisputeAt), "created_at": a.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func buildForYouProjectAlertFallback(a ports.UIProjectAlertRow, diffVal any) map[string]any {
	if diffVal == nil {
		diffVal = []any{}
	}
	return map[string]any{
		"id": a.ID, "repository_id": a.RepositoryID, "repository_key": a.RepositoryKey,
		"repository_name": a.RepositoryName, "display_name": a.RepositoryName,
		"spaces": nonNilStrings(a.Spaces), "all_spaces": a.AllSpaces, "kind": a.Kind,
		"base_version": a.BaseVersion, "new_version": a.NewVersion,
		"actor_label": a.ActorLabel, "reason": a.Reason, "diff": diffVal,
		"created_at": a.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}
