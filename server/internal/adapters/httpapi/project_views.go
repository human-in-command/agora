package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// JSON DTOs for project views. Field presence semantics mirror the previous
// untyped payloads exactly: keys that were always written stay written
// (null when unset), conditional keys use pointers or omitempty only where
// the previous code omitted them in some branches.

type projectViewJSON struct {
	ID                    int64                   `json:"id"`
	CanonicalKey          string                  `json:"canonical_key"`
	KeyAliases            []string                `json:"key_aliases"`
	Spaces                []string                `json:"spaces"`
	AllSpaces             bool                    `json:"all_spaces"`
	ClientZDR             bool                    `json:"client_zdr"`
	NoSupervised          bool                    `json:"no_supervised"`
	DisplayName           string                  `json:"display_name"`
	Status                string                  `json:"status"`
	CurrentVersion        int                     `json:"current_version"`
	ModifiedAt            any                     `json:"modified_at"`
	VerifiedAt            any                     `json:"verified_at"`
	VerifiedBy            any                     `json:"verified_by"`
	Mark                  any                     `json:"mark"`
	MarkReason            any                     `json:"mark_reason"`
	MarkAt                any                     `json:"mark_at"`
	MarkBy                any                     `json:"mark_by"`
	MergedIntoID          *int64                  `json:"merged_into_id"`
	CreatedAt             string                  `json:"created_at"`
	UpdatedAt             string                  `json:"updated_at"`
	Sheet                 *sheetVersionJSON       `json:"sheet"`
	ActiveAgents          []activeAgentJSON       `json:"active_agents"`
	Presences             []presenceJSON          `json:"presences"`
	Drifts                []driftJSON             `json:"drifts"`
	Mandate               *mandateJSON            `json:"mandate"`
	Activity              domain.ProjectActivity  `json:"activity"`
	ActivityScore         int                     `json:"activity_score"`
	Stale                 bool                    `json:"stale"`
	ShowableOutside       bool                    `json:"showable_outside"`
	Versions              []sheetVersionJSON      `json:"versions,omitempty"`
	ConfidentialityNotice string                  `json:"confidentiality_notice,omitempty"`
	MandateHistory        *[]mandateHistoryJSON   `json:"mandate_history,omitempty"`
	MergedRepositories    *[]mergedRepositoryJSON `json:"merged_repositories,omitempty"`
}

type sheetVersionJSON struct {
	ID               int64                   `json:"id"`
	RepositoryID     int64                   `json:"repository_id"`
	Version          int                     `json:"version"`
	Title            string                  `json:"title"`
	Mission          string                  `json:"mission"`
	Purpose          string                  `json:"purpose"`
	WhatToAsk        []string                `json:"what_to_ask"`
	Responsibilities string                  `json:"responsibilities"`
	OutOfScope       []string                `json:"out_of_scope"`
	Status           string                  `json:"status"`
	References       []domain.ReferenceEntry `json:"references"`
	ProjectKey       *string                 `json:"project_key"`
	AuthorKind       string                  `json:"author_kind"`
	AuthorLabel      string                  `json:"author_label"`
	Reason           string                  `json:"reason"`
	PreflightOK      bool                    `json:"preflight_ok"`
	PreflightIssues  []domain.PreflightIssue `json:"preflight_issues"`
	RestoredFrom     *int                    `json:"restored_from"`
	CreatedAt        string                  `json:"created_at"`
	// Author attribution fields are added only by enrichment; raw JSON keeps
	// present-as-null semantics for unset authors.
	AuthorAgentID   json.RawMessage `json:"author_agent_id,omitempty"`
	AuthorSessionID json.RawMessage `json:"author_session_id,omitempty"`
	AuthorMachine   json.RawMessage `json:"author_machine,omitempty"`
}

type activeAgentJSON struct {
	AgentID      int64  `json:"agent_id"`
	Name         string `json:"name"`
	Handle       string `json:"handle"`
	Machine      string `json:"machine"`
	AgentType    string `json:"agent_type"`
	SessionCount int    `json:"session_count"`
	LastSeenAt   string `json:"last_seen_at"`
}

type mandateHistoryJSON struct {
	ID         int64   `json:"id"`
	Scope      string  `json:"scope"`
	Exceptions string  `json:"exceptions"`
	Active     bool    `json:"active"`
	GrantedAt  string  `json:"granted_at"`
	GrantedBy  string  `json:"granted_by"`
	RevokedAt  any     `json:"revoked_at"`
	RevokedBy  *string `json:"revoked_by"`
}

type mergedRepositoryJSON struct {
	ID           int64  `json:"id"`
	MergeID      int64  `json:"merge_id"`
	DisplayName  string `json:"display_name"`
	CanonicalKey string `json:"canonical_key"`
	MergedAt     string `json:"merged_at"`
	MergedBy     string `json:"merged_by"`
}

type forgeAliasJSON struct {
	ID            int64  `json:"id"`
	AliasHost     string `json:"alias_host"`
	CanonicalHost string `json:"canonical_host"`
	CreatedAt     string `json:"created_at"`
	CreatedBy     string `json:"created_by"`
}

type machineJSON struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Online bool   `json:"online"`
}

type forYouProjectAlertJSON struct {
	ID             int64           `json:"id"`
	RepositoryID   int64           `json:"repository_id"`
	RepositoryKey  string          `json:"repository_key"`
	RepositoryName string          `json:"repository_name"`
	DisplayName    string          `json:"display_name"`
	Spaces         *[]string       `json:"spaces,omitempty"`
	AllSpaces      *bool           `json:"all_spaces,omitempty"`
	Kind           string          `json:"kind"`
	BaseVersion    *int            `json:"base_version"`
	NewVersion     *int            `json:"new_version"`
	BaseAuthor     json.RawMessage `json:"base_author,omitempty"`
	NewAuthor      json.RawMessage `json:"new_author,omitempty"`
	ActorLabel     string          `json:"actor_label"`
	Reason         string          `json:"reason"`
	Diff           any             `json:"diff"`
	DisputeAt      json.RawMessage `json:"dispute_at,omitempty"`
	CreatedAt      string          `json:"created_at"`
}

// rawJSONOrNull marshals a pointer or optional value preserving the
// present-as-null encoding of the previous untyped payloads.
func rawJSONOrNull(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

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

func (rt *Router) enrichProjectItemJSON(ctx context.Context, pv app.ProjectView, includeDetail bool) projectViewJSON {
	out := projectViewToJSON(pv)
	if rt.deps.Projects != nil && pv.Repository.DisplayName != "" {
		if out.Sheet != nil {
			rt.enrichSheetAuthorFields(ctx, out.Sheet)
		}
		for i := range out.Versions {
			rt.enrichSheetAuthorFields(ctx, &out.Versions[i])
		}
		normalizeProjectPresenceMeasured(&out)
		out.ActiveAgents = rt.buildProjectActiveAgentsJSON(ctx, pv.Repository.DisplayName, pv.Repository.OwnerUserID)
	}
	if includeDetail {
		mandateHistory := make([]mandateHistoryJSON, 0)
		mergedRepos := make([]mergedRepositoryJSON, 0)
		if rt.deps.Projects != nil {
			mandateHistory = rt.buildProjectMandateHistoryJSON(ctx, pv.Repository.ID, pv.Repository.OwnerUserID)
			mergedRepos = rt.buildProjectMergedReposJSON(ctx, pv.Repository.ID, pv.Repository.OwnerUserID)
		}
		out.MandateHistory = &mandateHistory
		out.MergedRepositories = &mergedRepos
	}
	return out
}

func normalizeProjectPresenceMeasured(out *projectViewJSON) {
	for i := range out.Presences {
		m := out.Presences[i].Measured
		if m == nil {
			continue
		}
		if len(m.SystemdUnits) == 0 && len(m.Timers) == 0 && len(m.K3sNamespaces) == 0 && len(m.Ports) == 0 && len(m.Domains) == 0 {
			out.Presences[i].Measured = nil
		}
	}
}

func (rt *Router) buildProjectActiveAgentsJSON(ctx context.Context, displayName string, ownerUserID int64) []activeAgentJSON {
	rows, err := rt.deps.Projects.ListProjectActiveAgents(ctx, displayName, ownerUserID)
	if err != nil {
		return make([]activeAgentJSON, 0)
	}
	out := make([]activeAgentJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, activeAgentJSON{
			AgentID: row.AgentID, Name: row.Name, Handle: row.Handle,
			Machine: row.Machine, AgentType: row.AgentType,
			SessionCount: row.SessionCount, LastSeenAt: row.LastSeenAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return out
}

func (rt *Router) buildProjectMandateHistoryJSON(ctx context.Context, repositoryID, ownerUserID int64) []mandateHistoryJSON {
	rows, err := rt.deps.Projects.ListRepositoryMandateHistory(ctx, repositoryID, ownerUserID)
	if err != nil {
		return make([]mandateHistoryJSON, 0)
	}
	out := make([]mandateHistoryJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, mandateHistoryJSON{
			ID: row.ID, Scope: row.Scope, Exceptions: row.Exceptions,
			Active: row.RevokedAt == nil, GrantedAt: row.GrantedAt.UTC().Format(time.RFC3339Nano),
			GrantedBy: row.GrantedBy, RevokedAt: nullableTime(row.RevokedAt), RevokedBy: row.RevokedBy,
		})
	}
	return out
}

func (rt *Router) buildProjectMergedReposJSON(ctx context.Context, repositoryID, ownerUserID int64) []mergedRepositoryJSON {
	rows, err := rt.deps.Projects.ListRepositoryMergedSources(ctx, repositoryID, ownerUserID)
	if err != nil {
		return make([]mergedRepositoryJSON, 0)
	}
	out := make([]mergedRepositoryJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, mergedRepositoryJSON{
			ID: row.SourceRepoID, MergeID: row.MergeID, DisplayName: row.DisplayName,
			CanonicalKey: row.CanonicalKey, MergedAt: row.MergedAt.UTC().Format(time.RFC3339Nano), MergedBy: row.MergedBy,
		})
	}
	return out
}

func (rt *Router) enrichSheetAuthorFields(ctx context.Context, sh *sheetVersionJSON) {
	if rt.deps.Projects == nil {
		return
	}
	if sh.ID <= 0 {
		return
	}
	authors, err := rt.deps.Projects.GetSheetVersionAuthors(ctx, sh.ID)
	if err != nil {
		return
	}
	sh.AuthorAgentID = rawJSONOrNull(authors.AuthorAgentID)
	sh.AuthorSessionID = rawJSONOrNull(authors.AuthorSessionID)
	sh.AuthorMachine = rawJSONOrNull(authors.AuthorMachine)
}

func (rt *Router) listForgeAliasesForOwner(ctx context.Context, userID int64) ([]forgeAliasJSON, error) {
	out := make([]forgeAliasJSON, 0)
	if rt.deps.Projects == nil || userID <= 0 {
		return out, nil
	}
	rows, err := rt.deps.Projects.ListForgeAliasesByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	out = make([]forgeAliasJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, forgeAliasJSON{
			ID: row.ID, AliasHost: row.AliasHost, CanonicalHost: row.CanonicalHost,
			CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339Nano), CreatedBy: row.CreatedBy,
		})
	}
	return out, nil
}

func (rt *Router) listProjectForgeAliasesJSON(ctx context.Context, actor domain.Actor) []forgeAliasJSON {
	out, err := rt.listForgeAliasesForOwner(ctx, actor.UserID)
	if err != nil {
		return make([]forgeAliasJSON, 0)
	}
	return out
}

func (rt *Router) listProjectMachinesJSON(ctx context.Context, actor domain.Actor) []machineJSON {
	out := make([]machineJSON, 0)
	if rt.deps.Projects == nil {
		return out
	}
	items, err := rt.deps.Projects.ListProjectMachines(ctx, actor.PlatformAdmin, actor.UserID)
	if err != nil {
		return out
	}
	out = make([]machineJSON, 0, len(items))
	for _, item := range items {
		out = append(out, machineJSON{ID: item.ID, Name: item.Name, Kind: item.Kind, Online: item.Online})
	}
	return out
}

func (rt *Router) loadForYouProjectAlerts(ctx context.Context, actor domain.Actor, data ports.UIForYouData, _ time.Time) []forYouProjectAlertJSON {
	if rt.deps.Projects != nil && actor.UserID > 0 {
		keys := make(map[int64]string, len(data.ProjectAlerts))
		for _, a := range data.ProjectAlerts {
			keys[a.RepositoryID] = a.RepositoryKey
		}
		if list, err := rt.deps.Projects.ForYouAlerts(ctx, actor.UserID); err == nil {
			rt.populateMissingProjectAlertKeys(ctx, list, keys)
			out := make([]forYouProjectAlertJSON, 0, len(list))
			for _, it := range list {
				out = append(out, buildForYouProjectAlertFromService(it, keys[it.Alert.RepositoryID]))
			}
			return out
		}
	}
	alertDiffs := rt.loadProjectAlertDiffs(ctx, data.ProjectAlerts)
	alerts := make([]forYouProjectAlertJSON, 0, len(data.ProjectAlerts))
	for _, a := range data.ProjectAlerts {
		alerts = append(alerts, buildForYouProjectAlertFallback(a, alertDiffs[a.ID]))
	}
	return alerts
}

func (rt *Router) populateMissingProjectAlertKeys(ctx context.Context, list []app.ForYouAlert, keys map[int64]string) {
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

func (rt *Router) loadProjectAlertDiffs(ctx context.Context, projectAlerts []ports.UIProjectAlert) map[int64]any {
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

func buildForYouProjectAlertFromService(it app.ForYouAlert, repoKey string) forYouProjectAlertJSON {
	a := it.Alert
	diff := make([]domain.SheetDiffEntry, 0)
	if a.Diff != nil {
		diff = a.Diff
	}
	return forYouProjectAlertJSON{
		ID: a.ID, RepositoryID: a.RepositoryID, RepositoryKey: repoKey,
		RepositoryName: it.DisplayName, DisplayName: it.DisplayName, Kind: a.Kind,
		BaseVersion: a.BaseVersion, NewVersion: a.NewVersion,
		BaseAuthor: rawJSONOrNull(it.BaseAuthor), NewAuthor: rawJSONOrNull(it.NewAuthor),
		ActorLabel: a.ActorLabel, Reason: a.Reason, Diff: diff,
		DisputeAt: rawJSONOrNull(formatOptionalTime(a.DisputeAt)), CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func buildForYouProjectAlertFallback(a ports.UIProjectAlert, diffVal any) forYouProjectAlertJSON {
	if diffVal == nil {
		diffVal = []any{}
	}
	spaces := nonNilStrings(a.Spaces)
	allSpaces := a.AllSpaces
	return forYouProjectAlertJSON{
		ID: a.ID, RepositoryID: a.RepositoryID, RepositoryKey: a.RepositoryKey,
		RepositoryName: a.RepositoryName, DisplayName: a.RepositoryName,
		Spaces: &spaces, AllSpaces: &allSpaces, Kind: a.Kind,
		BaseVersion: a.BaseVersion, NewVersion: a.NewVersion,
		ActorLabel: a.ActorLabel, Reason: a.Reason, Diff: diffVal,
		CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func projectViewToJSON(pv app.ProjectView) projectViewJSON {
	r := pv.Repository
	pres := make([]presenceJSON, 0, len(pv.Presences))
	for _, p := range pv.Presences {
		pres = append(pres, presenceToJSON(p))
	}
	drifts := make([]driftJSON, 0, len(pv.OpenDrifts))
	for _, d := range pv.OpenDrifts {
		drifts = append(drifts, driftToJSON(d))
	}
	var sheetJSON *sheetVersionJSON
	if pv.Sheet != nil {
		s := sheetVersionToJSON(*pv.Sheet)
		sheetJSON = &s
	}
	var mandateView *mandateJSON
	if pv.Mandate != nil {
		m := mandateToJSON(*pv.Mandate)
		mandateView = &m
	}
	var modifiedAt any
	if pv.Sheet != nil {
		modifiedAt = pv.Sheet.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	out := projectViewJSON{
		ID:              r.ID,
		CanonicalKey:    r.CanonicalKey,
		KeyAliases:      nonNilStrings(pv.KeyAliases),
		Spaces:          nonNilStrings(r.Spaces),
		AllSpaces:       r.AllSpaces,
		ClientZDR:       r.ClientZDR,
		NoSupervised:    r.NoSupervised,
		DisplayName:     r.DisplayName,
		Status:          r.Status,
		CurrentVersion:  r.CurrentVersion,
		ModifiedAt:      modifiedAt,
		VerifiedAt:      formatOptionalTime(r.VerifiedAt),
		VerifiedBy:      nullableStringJSON(r.VerifiedBy),
		Mark:            nullableStringJSON(r.Mark),
		MarkReason:      nullableStringJSON(r.MarkReason),
		MarkAt:          formatOptionalTime(r.MarkAt),
		MarkBy:          nullableStringJSON(r.MarkBy),
		MergedIntoID:    r.MergedIntoID,
		CreatedAt:       r.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:       r.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Sheet:           sheetJSON,
		ActiveAgents:    make([]activeAgentJSON, 0),
		Presences:       pres,
		Drifts:          drifts,
		Mandate:         mandateView,
		Activity:        pv.Activity,
		ActivityScore:   pv.Activity.Score,
		Stale:           pv.Stale,
		ShowableOutside: pv.ShowableOutside,
	}
	if len(pv.Versions) > 0 {
		vers := make([]sheetVersionJSON, 0, len(pv.Versions))
		for _, v := range pv.Versions {
			vers = append(vers, sheetVersionToJSON(v))
		}
		out.Versions = vers
	}
	if pv.ConfidentialityNotice != "" {
		out.ConfidentialityNotice = pv.ConfidentialityNotice
	}
	return out
}
