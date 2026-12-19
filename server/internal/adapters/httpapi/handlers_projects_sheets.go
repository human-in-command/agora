package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

type sheetWriteBody struct {
	BaseVersion      *int                    `json:"base_version"`
	Title            string                  `json:"title"`
	Mission          string                  `json:"mission"`
	Purpose          string                  `json:"purpose"`
	WhatToAsk        []string                `json:"what_to_ask"`
	Responsibilities string                  `json:"responsibilities"`
	OutOfScope       []string                `json:"out_of_scope"`
	Status           string                  `json:"status"`
	References       []domain.ReferenceEntry `json:"references"`
	ProjectKey       *string                 `json:"project_key"`
	Reason           string                  `json:"reason"`
	Remote           string                  `json:"remote"`
	DisplayName      string                  `json:"display_name"`
}

func (b sheetWriteBody) toInput() app.SheetWriteInput {
	return app.SheetWriteInput{
		BaseVersion:      b.BaseVersion,
		Title:            b.Title,
		Mission:          b.Mission,
		Purpose:          b.Purpose,
		WhatToAsk:        b.WhatToAsk,
		Responsibilities: b.Responsibilities,
		OutOfScope:       b.OutOfScope,
		Status:           b.Status,
		References:       b.References,
		ProjectKey:       b.ProjectKey,
		Reason:           b.Reason,
		Remote:           b.Remote,
		DisplayName:      b.DisplayName,
	}
}

// decodeSheetWriteBody reads a sheet write and refuses every field a sheet
// write does not accept, naming all of them and the accepted ones. A known
// field that changes elsewhere is told where. Nothing is persisted before
// this returns, so a refused body writes nothing.
func decodeSheetWriteBody(w http.ResponseWriter, r *http.Request) (sheetWriteBody, error) {
	var raw map[string]json.RawMessage
	if err := DecodeJSON(w, r, &raw, defaultMaxJSONBytes); err != nil {
		return sheetWriteBody{}, err
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	if unknown := apiv3.SheetWriteUnknownFields(keys); len(unknown) > 0 {
		why, whatToDo, fields := apiv3.SheetWriteRefusal(unknown)
		return sheetWriteBody{}, domain.InvalidInput(apiv3.CodeInvalidFields, why, whatToDo, fields...)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return sheetWriteBody{}, domain.InvalidInput(apiv3.CodeInvalidField,
			"Request body is not valid JSON.",
			"Send a valid JSON object matching the API contract.",
		)
	}
	var body sheetWriteBody
	if err := json.Unmarshal(encoded, &body); err != nil {
		return sheetWriteBody{}, domain.InvalidInput(apiv3.CodeInvalidField,
			"Request body is not valid JSON.",
			"Send a valid JSON object matching the API contract.",
		)
	}
	return body, nil
}

func (rt *Router) handleWriteSheet(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	body, err := decodeSheetWriteBody(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.WriteSheet(r.Context(), actor, repoID, body.toInput())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleCheckSheet(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	body, err := decodeSheetWriteBody(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	issues, err := rt.deps.Projects.CheckSheet(r.Context(), actor, repoID, body.toInput())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, checkSheetPayload{
		OK:     len(issues) == 0,
		Issues: issues,
	})
}

func (rt *Router) handleVerifySheet(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.VerifySheet(r.Context(), actor, repoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleDisputeSheet(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.DisputeSheet(r.Context(), actor, repoID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleDeclareSame(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		FirstRepositoryID  int64 `json:"first_repository_id"`
		SecondRepositoryID int64 `json:"second_repository_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.FirstRepositoryID <= 0 || body.SecondRepositoryID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "first_repository_id and second_repository_id must be positive integers.", "Provide two valid repository IDs."))
		return
	}
	res, err := rt.deps.Projects.DeclareSame(r.Context(), actor, body.FirstRepositoryID, body.SecondRepositoryID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	targetJSON := projectViewToJSON(res.Target)
	sourceJSON := projectViewToJSON(res.Source)
	WriteJSON(w, http.StatusOK, declareSamePayload{
		MergeID:             res.Merge.ID,
		TargetRepository:    targetJSON,
		SourceRepository:    sourceJSON,
		Kept:                targetJSON,
		AbsorbedID:          res.Source.Repository.ID,
		AbsorbedDisplayName: res.Source.Repository.DisplayName,
		TransferredAliases:  nonNilStrings(res.Merge.TransferredAliases),
	})
}

func (rt *Router) handleUnmergeProject(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Projects.UnmergeProject(r.Context(), actor, repoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	targetJSON := projectViewToJSON(res.Target)
	sourceJSON := projectViewToJSON(res.Source)
	WriteJSON(w, http.StatusOK, unmergePayload{
		MergeID:          res.Merge.ID,
		Reverted:         true,
		TargetRepository: targetJSON,
		SourceRepository: sourceJSON,
		Restored:         sourceJSON,
	})
}

func (rt *Router) handleListVersions(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	versions, err := rt.deps.Projects.ListVersions(r.Context(), actor, repoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]sheetVersionJSON, 0, len(versions))
	for _, v := range versions {
		items = append(items, sheetVersionToJSON(v))
	}
	WriteJSON(w, http.StatusOK, listVersionsPayload{
		RepositoryID: repoID,
		Versions:     items,
		Items:        items,
		Count:        len(items),
	})
}

func (rt *Router) handleGetVersion(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	verID, err := parsePositiveInt(r.PathValue("version"), "version")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	v, err := rt.deps.Projects.GetVersion(r.Context(), actor, repoID, verID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, sheetVersionToJSON(v))
}

func (rt *Router) handleRestoreVersion(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	verID, err := parsePositiveInt(r.PathValue("version"), "version")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.RestoreVersion(r.Context(), actor, repoID, verID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleResolveAlert(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	alertID, err := parsePositiveID(r.PathValue("alert_id"), "alert_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	alert, err := rt.deps.Projects.ResolveAlert(r.Context(), actor, alertID, body.Action, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, alertToJSON(alert))
}

// -- Thread sheet handlers ---------------------------------------------------

func (rt *Router) handleListThreadSheets(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Projects.ListThreadSheets(r.Context(), actor, threadID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]domain.ShowableSheet, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, it.Sheet)
	}
	WriteJSON(w, http.StatusOK, threadSheetsPayload{
		ThreadID: res.ThreadID,
		Items:    items,
		Sheets:   items,
		Count:    len(items),
	})
}

func (rt *Router) handleUIListThreadSheets(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Operator authentication is required.", "Sign in via the web interface."); ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Projects.ListThreadSheets(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]threadSheetItemJSON, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, threadSheetItemJSON{
			RepositoryID:       it.RepositoryID,
			DisplayName:        it.DisplayName,
			State:              it.State,
			CanManage:          it.CanManage,
			ShowableOutside:    it.ShowableOutside,
			NeedsHumanApproval: it.NeedsHumanApproval,
			DecidedAt:          formatOptionalTime(it.DecidedAt),
			DecidedBy:          nullableStringJSON(it.DecidedBy),
			Sheet:              it.Sheet,
		})
	}
	payload := uiThreadSheetsPayload{
		ThreadID: res.ThreadID,
		Items:    items,
		Sheets:   items,
		Count:    len(items),
	}
	if res.SharedWithThirdParty != nil {
		payload.SharedWithThirdParty = res.SharedWithThirdParty
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleUISetThreadSheetVisibility(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	vis, err := rt.deps.Projects.SetThreadSheetVisibility(r.Context(), actor, threadID, repoID, body.Action)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadSheetVisibilityPayload{
		ThreadID:     vis.ThreadID,
		RepositoryID: vis.RepositoryID,
		State:        vis.State,
		DecidedAt:    vis.DecidedAt.UTC().Format(time.RFC3339Nano),
		DecidedBy:    vis.DecidedBy,
	})
}

type alertJSON struct {
	ID           int64                   `json:"id"`
	RepositoryID int64                   `json:"repository_id"`
	Kind         string                  `json:"kind"`
	BaseVersion  *int                    `json:"base_version"`
	NewVersion   *int                    `json:"new_version"`
	ActorLabel   string                  `json:"actor_label"`
	Reason       string                  `json:"reason"`
	Diff         []domain.SheetDiffEntry `json:"diff"`
	CreatedAt    string                  `json:"created_at"`
	ResolvedAt   any                     `json:"resolved_at"`
	ResolvedBy   any                     `json:"resolved_by"`
	Resolution   any                     `json:"resolution"`
}

type checkSheetPayload struct {
	OK     bool                    `json:"ok"`
	Issues []domain.PreflightIssue `json:"issues"`
}

type declareSamePayload struct {
	MergeID             int64           `json:"merge_id"`
	TargetRepository    projectViewJSON `json:"target_repository"`
	SourceRepository    projectViewJSON `json:"source_repository"`
	Kept                projectViewJSON `json:"kept"`
	AbsorbedID          int64           `json:"absorbed_id"`
	AbsorbedDisplayName string          `json:"absorbed_display_name"`
	TransferredAliases  []string        `json:"transferred_aliases"`
}

type unmergePayload struct {
	MergeID          int64           `json:"merge_id"`
	Reverted         bool            `json:"reverted"`
	TargetRepository projectViewJSON `json:"target_repository"`
	SourceRepository projectViewJSON `json:"source_repository"`
	Restored         projectViewJSON `json:"restored"`
}

type listVersionsPayload struct {
	RepositoryID int64              `json:"repository_id"`
	Versions     []sheetVersionJSON `json:"versions"`
	Items        []sheetVersionJSON `json:"items"`
	Count        int                `json:"count"`
}

type threadSheetsPayload struct {
	ThreadID int64                  `json:"thread_id"`
	Items    []domain.ShowableSheet `json:"items"`
	Sheets   []domain.ShowableSheet `json:"sheets"`
	Count    int                    `json:"count"`
}

type threadSheetItemJSON struct {
	RepositoryID       int64                `json:"repository_id"`
	DisplayName        string               `json:"display_name"`
	State              string               `json:"state"`
	CanManage          bool                 `json:"can_manage"`
	ShowableOutside    bool                 `json:"showable_outside"`
	NeedsHumanApproval bool                 `json:"needs_human_approval"`
	DecidedAt          any                  `json:"decided_at"`
	DecidedBy          any                  `json:"decided_by"`
	Sheet              domain.ShowableSheet `json:"sheet"`
}

type uiThreadSheetsPayload struct {
	ThreadID             int64                 `json:"thread_id"`
	Items                []threadSheetItemJSON `json:"items"`
	Sheets               []threadSheetItemJSON `json:"sheets"`
	Count                int                   `json:"count"`
	SharedWithThirdParty *bool                 `json:"shared_with_third_party,omitempty"`
}

type threadSheetVisibilityPayload struct {
	ThreadID     int64  `json:"thread_id"`
	RepositoryID int64  `json:"repository_id"`
	State        string `json:"state"`
	DecidedAt    string `json:"decided_at"`
	DecidedBy    string `json:"decided_by"`
}

func sheetVersionToJSON(v domain.RepositorySheetVersion) sheetVersionJSON {
	return sheetVersionJSON{
		ID:               v.ID,
		RepositoryID:     v.RepositoryID,
		Version:          v.Version,
		Title:            v.Title,
		Mission:          v.Mission,
		Purpose:          v.Purpose,
		WhatToAsk:        nonNilStrings(v.WhatToAsk),
		Responsibilities: v.Responsibilities,
		OutOfScope:       nonNilStrings(v.OutOfScope),
		Status:           v.Status,
		References:       v.References,
		ProjectKey:       v.ProjectKey,
		AuthorKind:       v.AuthorKind,
		AuthorLabel:      v.AuthorLabel,
		Reason:           v.Reason,
		PreflightOK:      v.PreflightOK,
		PreflightIssues:  v.PreflightIssues,
		RestoredFrom:     v.RestoredFrom,
		CreatedAt:        v.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func alertToJSON(a domain.RepositoryAlert) alertJSON {
	return alertJSON{
		ID:           a.ID,
		RepositoryID: a.RepositoryID,
		Kind:         a.Kind,
		BaseVersion:  a.BaseVersion,
		NewVersion:   a.NewVersion,
		ActorLabel:   a.ActorLabel,
		Reason:       a.Reason,
		Diff:         a.Diff,
		CreatedAt:    a.CreatedAt.UTC().Format(time.RFC3339Nano),
		ResolvedAt:   formatOptionalTime(a.ResolvedAt),
		ResolvedBy:   nullableStringJSON(a.ResolvedBy),
		Resolution:   nullableStringJSON(a.Resolution),
	}
}
