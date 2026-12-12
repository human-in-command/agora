package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerProjectRoutes() {
	// Project directory (agent & UI mirrors).
	rt.mux.HandleFunc("GET /api/v3/projects", rt.handleListProjects)
	rt.mux.HandleFunc("POST /api/v3/projects", rt.handleCreateProject)
	rt.mux.HandleFunc("GET /api/v3/projects/who-handles", rt.handleWhoHandles)
	rt.mux.HandleFunc("GET /api/v3/projects/summary", rt.handleProjectsSummary)
	rt.mux.HandleFunc("GET /api/v3/projects/by-name", rt.handleGetProjectByNameQuery)
	rt.mux.HandleFunc("POST /api/v3/projects/same", rt.handleDeclareSame)
	rt.mux.HandleFunc("POST /api/v3/projects/drifts", rt.handlePushDrifts)
	rt.mux.HandleFunc("GET /api/v3/projects/{repo_id}", rt.handleGetProject)
	rt.mux.HandleFunc("GET /api/v3/projects/{repo_id}/{sub}", rt.handleGetProjectSub)
	rt.mux.HandleFunc("PUT /api/v3/projects/{repo_id}/sheet", rt.handleWriteSheet)
	rt.mux.HandleFunc("POST /api/v3/projects/{repo_id}/sheet/check", rt.handleCheckSheet)
	rt.mux.HandleFunc("POST /api/v3/projects/{repo_id}/verify", rt.handleVerifySheet)
	rt.mux.HandleFunc("POST /api/v3/projects/{repo_id}/dispute", rt.handleDisputeSheet)
	rt.mux.HandleFunc("POST /api/v3/projects/{repo_id}/unmerge", rt.handleUnmergeProject)
	rt.mux.HandleFunc("PUT /api/v3/projects/{repo_id}/presences/{machine}", rt.handleWritePresence)
	rt.mux.HandleFunc("PUT /api/v3/projects/{repo_id}/presences/{machine}/measured", rt.handleWriteMeasuredPresence)
	rt.mux.HandleFunc("GET /api/v3/projects/{repo_id}/versions/{version}", rt.handleGetVersion)
	rt.mux.HandleFunc("GET /api/v3/forge-aliases", rt.handleListForgeAliases)

	// UI mirrors and operator-only project directory actions.
	rt.mux.HandleFunc("GET /api/v3/ui/projects", rt.handleListProjects)
	rt.mux.HandleFunc("POST /api/v3/ui/projects", rt.handleCreateProject)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/same", rt.handleDeclareSame)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/alerts/{alert_id}/resolve", rt.handleResolveAlert)
	rt.mux.HandleFunc("GET /api/v3/ui/projects/{repo_id}", rt.handleGetProject)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/sheet", rt.handleWriteSheet)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/sheet/check", rt.handleCheckSheet)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/sheet/{version}/restore", rt.handleRestoreVersion)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/verify", rt.handleVerifySheet)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/dispute", rt.handleDisputeSheet)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/unmerge", rt.handleUnmergeProject)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/presences/{machine}", rt.handleWritePresence)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/keys", rt.handleUpdateKeys)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/spaces", rt.handleSetProjectSpaces)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/client-zdr", rt.handleSetClientZDR)
	rt.mux.HandleFunc("PUT /api/v3/ui/projects/{repo_id}/no-supervised", rt.handleSetNoSupervised)
	rt.mux.HandleFunc("POST /api/v3/ui/projects/{repo_id}/mandate", rt.handleSetMandate)
	rt.mux.HandleFunc("DELETE /api/v3/ui/projects/{repo_id}/mandate", rt.handleRevokeMandate)
	rt.registerSpaceRoutes()

	// Thread sheet isolation & visibility.
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/sheets", rt.handleListThreadSheets)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/sheets", rt.handleUIListThreadSheets)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/sheets/{repo_id}", rt.handleUISetThreadSheetVisibility)

	// Published services & collector exposure audit.
	rt.mux.HandleFunc("GET /api/v3/services", rt.handleListServices)
	rt.mux.HandleFunc("POST /api/v3/services", rt.handleCreateService)
	rt.mux.HandleFunc("GET /api/v3/services/published", rt.handleListPublishedServicesCollector)
	rt.mux.HandleFunc("PUT /api/v3/services/{service_id}/exposure", rt.handleWriteServiceExposure)
	rt.mux.HandleFunc("GET /api/v3/ui/services", rt.handleListServices)
	rt.mux.HandleFunc("POST /api/v3/ui/services", rt.handleCreateService)
	rt.mux.HandleFunc("POST /api/v3/ui/services/{service_id}/publish", rt.handlePublishService)
}

func (rt *Router) handleListForgeAliases(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		WriteJSON(w, http.StatusOK, map[string]any{"items": []map[string]any{}})
		return
	}
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 && rt.deps.DB != nil {
		var isLiaison bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM availabilities WHERE liaison_session_id = $1)
		`, actor.SessionID).Scan(&isLiaison); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check liaison session: %w", err))
			return
		}
		if isLiaison {
			WriteJSON(w, http.StatusOK, map[string]any{"items": []map[string]any{}})
			return
		}
	}
	items, err := rt.listForgeAliasesForOwner(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list forge aliases: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (rt *Router) requireProjectsService(w http.ResponseWriter, r *http.Request) bool {
	if rt.deps.Projects == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("projects service not configured"))
		return false
	}
	return true
}

func (rt *Router) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	q := r.URL.Query().Get("q")
	status := r.URL.Query().Get("status")
	res, err := rt.deps.Projects.ListProjects(r.Context(), actor, q, status)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(res.Items))
	activeCount := 0
	archivedCount := 0
	withoutSheet := 0
	toReview := 0
	disputed := 0
	staleCount := 0
	for _, pv := range res.Items {
		// Space filter: projects outside the selected space are absent and count nowhere.
		if !domain.SpaceVisible(pv.Repository.Spaces, pv.Repository.AllSpaces, contextMode) {
			continue
		}
		item := rt.enrichProjectItemJSON(r.Context(), pv, false)
		items = append(items, item)
		if pv.Repository.Status == "archived" {
			archivedCount++
		} else {
			activeCount++
		}
		if pv.Sheet == nil {
			withoutSheet++
		} else if pv.Stale {
			staleCount++
		}
		if pv.Repository.Mark == "to_review" {
			toReview++
		}
		if pv.Repository.Mark == "disputed" {
			disputed++
		}
	}
	payload := map[string]any{
		"items": items,
		"count": res.Count,
	}
	if strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		payload["summary"] = map[string]any{
			"total":         len(items),
			"active":        activeCount,
			"archived":      archivedCount,
			"without_sheet": withoutSheet,
			"to_review":     toReview,
			"disputed":      disputed,
			"stale":         staleCount,
		}
		payload["forge_aliases"] = rt.listProjectForgeAliasesJSON(r.Context(), actor)
		payload["machines"] = rt.listProjectMachinesJSON(r.Context(), actor)
	}
	if res.ConfidentialityNotice != "" {
		payload["confidentiality_notice"] = res.ConfidentialityNotice
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		DisplayName string   `json:"display_name"`
		Remote      string   `json:"remote"`
		Path        string   `json:"path"`
		Role        string   `json:"role"`
		Machine     string   `json:"machine"`
		Status      string   `json:"status"`
		Spaces      []string `json:"spaces"`
		AllSpaces   bool     `json:"all_spaces"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.CreateProject(r.Context(), actor, app.CreateProjectInput{
		DisplayName: body.DisplayName,
		Remote:      body.Remote,
		Path:        body.Path,
		Role:        body.Role,
		Machine:     body.Machine,
		Status:      body.Status,
		Spaces:      body.Spaces,
		AllSpaces:   body.AllSpaces,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, projectViewToJSON(view))
}

func (rt *Router) handleGetProject(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.GetProject(r.Context(), actor, repoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleGetProjectByNameQuery(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "name query parameter is required.", "Pass ?name=<display_name>."))
		return
	}
	view, err := rt.deps.Projects.GetProjectByName(r.Context(), actor, name)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleGetProjectSub(w http.ResponseWriter, r *http.Request) {
	repoSeg := r.PathValue("repo_id")
	sub := r.PathValue("sub")
	if repoSeg == "by-name" {
		if !rt.requireProjectsService(w, r) {
			return
		}
		actor, _ := ActorFromContext(r.Context())
		view, err := rt.deps.Projects.GetProjectByName(r.Context(), actor, strings.TrimSpace(sub))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
		return
	}
	if sub == "versions" {
		rt.handleListVersions(w, r)
		return
	}
	rt.handleAPINotFound(w, r)
}

func (rt *Router) handleWhoHandles(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	topic := r.URL.Query().Get("topic")
	res, err := rt.deps.Projects.WhoHandles(r.Context(), actor, topic)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (rt *Router) handleProjectsSummary(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	status := r.URL.Query().Get("status")
	machine := r.URL.Query().Get("machine")
	items, err := rt.deps.Projects.ProjectsSummary(r.Context(), actor, status, machine)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		pres := make([]map[string]any, 0, len(it.Presences))
		for _, p := range it.Presences {
			pres = append(pres, presenceToJSON(p))
		}
		out = append(out, map[string]any{
			"id":                it.ID,
			"canonical_key":     it.CanonicalKey,
			"key_aliases":       nonNilStrings(it.KeyAliases),
			"display_name":      it.DisplayName,
			"title":             it.Title,
			"mission":           it.Mission,
			"status":            it.Status,
			"project_key":       it.ProjectKey,
			"current_version":   it.CurrentVersion,
			"modified_at":       formatOptionalTime(it.ModifiedAt),
			"verified_at":       formatOptionalTime(it.VerifiedAt),
			"stale":             it.Stale,
			"mark":              nullableStringJSON(it.Mark),
			"open_drifts_count": it.OpenDriftsCount,
			"spaces":            nonNilStrings(it.Spaces),
			"all_spaces":        it.AllSpaces,
			"presences":         pres,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": out,
		"count": len(out),
	})
}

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
	var body sheetWriteBody
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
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
	var body sheetWriteBody
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	issues, err := rt.deps.Projects.CheckSheet(r.Context(), actor, repoID, body.toInput())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":     len(issues) == 0,
		"issues": issues,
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"merge_id":              res.Merge.ID,
		"target_repository":     targetJSON,
		"source_repository":     sourceJSON,
		"kept":                  targetJSON,
		"absorbed_id":           res.Source.Repository.ID,
		"absorbed_display_name": res.Source.Repository.DisplayName,
		"transferred_aliases":   nonNilStrings(res.Merge.TransferredAliases),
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"merge_id":          res.Merge.ID,
		"reverted":          true,
		"target_repository": targetJSON,
		"source_repository": sourceJSON,
		"restored":          sourceJSON,
	})
}

func (rt *Router) handleWritePresence(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machine := strings.TrimSpace(r.PathValue("machine"))
	var body struct {
		Path string `json:"path"`
		Role string `json:"role"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.WritePresence(r.Context(), actor, repoID, machine, body.Path, body.Role)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleWriteMeasuredPresence(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machine := strings.TrimSpace(r.PathValue("machine"))
	var body struct {
		SystemdUnits  []string `json:"systemd_units"`
		Timers        []string `json:"timers"`
		K3sNamespaces []string `json:"k3s_namespaces"`
		Ports         []any    `json:"ports"`
		Domains       []string `json:"domains"`
		Path          string   `json:"path"`
		MeasuredAt    string   `json:"measured_at"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ports := make([]string, 0, len(body.Ports))
	for i, raw := range body.Ports {
		switch v := raw.(type) {
		case string:
			ports = append(ports, v)
		case float64:
			ports = append(ports, strconv.FormatInt(int64(v), 10))
		default:
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("ports[%d] must be a string or integer.", i),
				"Provide port numbers as integers or strings.",
			))
			return
		}
	}
	view, err := rt.deps.Projects.WriteMeasuredPresence(r.Context(), actor, repoID, machine, app.MeasuredPresenceInput{
		SystemdUnits:  body.SystemdUnits,
		Timers:        body.Timers,
		K3sNamespaces: body.K3sNamespaces,
		Ports:         ports,
		Domains:       body.Domains,
		Path:          body.Path,
		MeasuredAt:    body.MeasuredAt,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handlePushDrifts(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Machine string `json:"machine"`
		Drifts  []struct {
			RepositoryID *int64         `json:"repository_id"`
			CanonicalKey string         `json:"canonical_key"`
			DisplayName  string         `json:"display_name"`
			Path         string         `json:"path"`
			Kind         string         `json:"kind"`
			Subject      string         `json:"subject"`
			Fingerprint  string         `json:"fingerprint"`
			Summary      string         `json:"summary"`
			Details      map[string]any `json:"details"`
			DetectedAt   string         `json:"detected_at"`
		} `json:"drifts"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	inputs := make([]domain.DriftInput, 0, len(body.Drifts))
	for _, d := range body.Drifts {
		inputs = append(inputs, domain.DriftInput{
			RepositoryID: d.RepositoryID,
			CanonicalKey: d.CanonicalKey,
			DisplayName:  d.DisplayName,
			Path:         d.Path,
			Kind:         d.Kind,
			Subject:      d.Subject,
			Fingerprint:  d.Fingerprint,
			Summary:      d.Summary,
			Details:      d.Details,
			DetectedAt:   d.DetectedAt,
		})
	}
	res, err := rt.deps.Projects.PushDrifts(r.Context(), actor, app.PushDriftsInput{
		Machine: body.Machine,
		Drifts:  inputs,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		var entry map[string]any
		if it.Drift != nil {
			entry = driftToJSON(*it.Drift)
			entry["display_name"] = it.DisplayName
			entry["drift_id"] = it.Drift.ID
		} else {
			entry = map[string]any{"repository_id": nil, "drift_id": nil, "fingerprint": it.Fingerprint}
		}
		entry["status"] = it.Status
		items = append(items, entry)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":      res.Machine,
		"created":      res.Created,
		"deduplicated": res.Deduplicated,
		"ignored":      res.Ignored,
		"recorded":     res.Created + res.Deduplicated,
		"items":        items,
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
	items := make([]map[string]any, 0, len(versions))
	for _, v := range versions {
		items = append(items, sheetVersionToJSON(v))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"repository_id": repoID,
		"versions":      items,
		"items":         items,
		"count":         len(items),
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

func (rt *Router) handleUpdateKeys(w http.ResponseWriter, r *http.Request) {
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
		CanonicalKey string   `json:"canonical_key"`
		KeyAliases   []string `json:"key_aliases"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.UpdateKeys(r.Context(), actor, repoID, body.CanonicalKey, body.KeyAliases)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleSetProjectSpaces(w http.ResponseWriter, r *http.Request) {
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
		Spaces    []string `json:"spaces"`
		AllSpaces bool     `json:"all_spaces"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.SetRepositorySpaces(r.Context(), actor, repoID, body.Spaces, body.AllSpaces)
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": res.ThreadID,
		"items":     items,
		"sheets":    items,
		"count":     len(items),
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
	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, map[string]any{
			"repository_id":        it.RepositoryID,
			"display_name":         it.DisplayName,
			"state":                it.State,
			"can_manage":           it.CanManage,
			"showable_outside":     it.ShowableOutside,
			"needs_human_approval": it.NeedsHumanApproval,
			"decided_at":           formatOptionalTime(it.DecidedAt),
			"decided_by":           nullableStringJSON(it.DecidedBy),
			"sheet":                it.Sheet,
		})
	}
	payload := map[string]any{
		"thread_id": res.ThreadID,
		"items":     items,
		"sheets":    items,
		"count":     len(items),
	}
	if res.SharedWithThirdParty != nil {
		payload["shared_with_third_party"] = *res.SharedWithThirdParty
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id":     vis.ThreadID,
		"repository_id": vis.RepositoryID,
		"state":         vis.State,
		"decided_at":    vis.DecidedAt.UTC().Format(time.RFC3339Nano),
		"decided_by":    vis.DecidedBy,
	})
}

// -- Published services & mandates handlers ----------------------------------

func (rt *Router) handleListServices(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var repoID *int64
	if raw := strings.TrimSpace(r.URL.Query().Get("repository_id")); raw != "" {
		id, err := parsePositiveID(raw, "repository_id")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		repoID = &id
	}
	state := r.URL.Query().Get("state")
	list, err := rt.deps.Projects.ListServices(r.Context(), actor, repoID, state)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, s := range list {
		items = append(items, serviceToJSON(s))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (rt *Router) handleCreateService(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		RepositoryID   int64  `json:"repository_id"`
		PublicName     string `json:"public_name"`
		Description    string `json:"description"`
		AudienceKind   string `json:"audience_kind"`
		AudienceTarget string `json:"audience_target"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	svc, err := rt.deps.Projects.CreateServiceDraft(r.Context(), actor, app.CreateServiceInput{
		RepositoryID:   body.RepositoryID,
		PublicName:     body.PublicName,
		Description:    body.Description,
		AudienceKind:   body.AudienceKind,
		AudienceTarget: body.AudienceTarget,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, serviceToJSON(svc))
}

func (rt *Router) handlePublishService(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	svcID, err := parsePositiveID(r.PathValue("service_id"), "service_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Action         string  `json:"action"`
		AudienceKind   *string `json:"audience_kind"`
		AudienceTarget *string `json:"audience_target"`
		PublicName     *string `json:"public_name"`
		Description    *string `json:"description"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	svc, err := rt.deps.Projects.PublishService(r.Context(), actor, svcID, app.PublishServiceInput{
		Action:         body.Action,
		AudienceKind:   body.AudienceKind,
		AudienceTarget: body.AudienceTarget,
		PublicName:     body.PublicName,
		Description:    body.Description,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, serviceToJSON(svc))
}

func (rt *Router) handleListPublishedServicesCollector(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Projects.ListPublishedServicesForCollector(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, s := range list {
		items = append(items, serviceToJSON(s))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (rt *Router) handleWriteServiceExposure(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	svcID, err := parsePositiveID(r.PathValue("service_id"), "service_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Public       bool     `json:"public"`
		AuthRequired bool     `json:"auth_required"`
		BindScope    string   `json:"bind_scope"`
		Endpoints    []string `json:"endpoints"`
		Notes        string   `json:"notes"`
		MeasuredAt   string   `json:"measured_at"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	svc, err := rt.deps.Projects.WriteServiceExposure(r.Context(), actor, svcID, app.ServiceExposureInput{
		Public:       body.Public,
		AuthRequired: body.AuthRequired,
		BindScope:    body.BindScope,
		Endpoints:    body.Endpoints,
		Notes:        body.Notes,
		MeasuredAt:   body.MeasuredAt,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, serviceToJSON(svc))
}

func (rt *Router) handleSetMandate(w http.ResponseWriter, r *http.Request) {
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
		Scope      string `json:"scope"`
		Exceptions string `json:"exceptions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.SetMandate(r.Context(), actor, repoID, body.Scope, body.Exceptions)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

func (rt *Router) handleRevokeMandate(w http.ResponseWriter, r *http.Request) {
	if !rt.requireProjectsService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	repoID, err := parsePositiveID(r.PathValue("repo_id"), "repo_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Projects.RevokeMandate(r.Context(), actor, repoID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichProjectItemJSON(r.Context(), view, true))
}

// -- JSON serializers --------------------------------------------------------

func projectViewToJSON(pv app.ProjectView) map[string]any {
	r := pv.Repository
	pres := make([]map[string]any, 0, len(pv.Presences))
	for _, p := range pv.Presences {
		pres = append(pres, presenceToJSON(p))
	}
	drifts := make([]map[string]any, 0, len(pv.OpenDrifts))
	for _, d := range pv.OpenDrifts {
		drifts = append(drifts, driftToJSON(d))
	}
	var sheetJSON any
	if pv.Sheet != nil {
		sheetJSON = sheetVersionToJSON(*pv.Sheet)
	}
	var mandateJSON any
	if pv.Mandate != nil {
		mandateJSON = mandateToJSON(*pv.Mandate)
	}

	var modifiedAt any
	if pv.Sheet != nil {
		modifiedAt = pv.Sheet.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	out := map[string]any{
		"id":               r.ID,
		"canonical_key":    r.CanonicalKey,
		"key_aliases":      nonNilStrings(pv.KeyAliases),
		"spaces":           nonNilStrings(r.Spaces),
		"all_spaces":       r.AllSpaces,
		"client_zdr":       r.ClientZDR,
		"no_supervised":    r.NoSupervised,
		"display_name":     r.DisplayName,
		"status":           r.Status,
		"current_version":  r.CurrentVersion,
		"modified_at":      modifiedAt,
		"verified_at":      formatOptionalTime(r.VerifiedAt),
		"verified_by":      nullableStringJSON(r.VerifiedBy),
		"mark":             nullableStringJSON(r.Mark),
		"mark_reason":      nullableStringJSON(r.MarkReason),
		"mark_at":          formatOptionalTime(r.MarkAt),
		"mark_by":          nullableStringJSON(r.MarkBy),
		"merged_into_id":   r.MergedIntoID,
		"created_at":       r.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at":       r.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"sheet":            sheetJSON,
		"active_agents":    []map[string]any{},
		"presences":        pres,
		"drifts":           drifts,
		"mandate":          mandateJSON,
		"activity":         pv.Activity,
		"activity_score":   pv.Activity.Score,
		"stale":            pv.Stale,
		"showable_outside": pv.ShowableOutside,
		"zdr_required":     pv.ZDRRequired,
	}
	if len(pv.Versions) > 0 {
		vers := make([]map[string]any, 0, len(pv.Versions))
		for _, v := range pv.Versions {
			vers = append(vers, sheetVersionToJSON(v))
		}
		out["versions"] = vers
	}
	if pv.ConfidentialityNotice != "" {
		out["confidentiality_notice"] = pv.ConfidentialityNotice
	}
	return out
}

func sheetVersionToJSON(v domain.RepositorySheetVersion) map[string]any {
	return map[string]any{
		"id":               v.ID,
		"repository_id":    v.RepositoryID,
		"version":          v.Version,
		"title":            v.Title,
		"mission":          v.Mission,
		"purpose":          v.Purpose,
		"what_to_ask":      nonNilStrings(v.WhatToAsk),
		"responsibilities": v.Responsibilities,
		"out_of_scope":     nonNilStrings(v.OutOfScope),
		"status":           v.Status,
		"references":       v.References,
		"project_key":      v.ProjectKey,
		"author_kind":      v.AuthorKind,
		"author_label":     v.AuthorLabel,
		"reason":           v.Reason,
		"preflight_ok":     v.PreflightOK,
		"preflight_issues": v.PreflightIssues,
		"restored_from":    v.RestoredFrom,
		"created_at":       v.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func presenceToJSON(p domain.RepositoryPresence) map[string]any {
	return map[string]any{
		"id":             p.ID,
		"repository_id":  p.RepositoryID,
		"machine_id":     p.MachineID,
		"machine":        p.MachineName,
		"path":           p.Path,
		"role":           p.Role,
		"archived_at":    formatOptionalTime(p.ArchivedAt),
		"updated_at":     p.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"updated_by":     p.UpdatedBy,
		"measured":       p.Measured,
		"machine_online": p.MachineOnline,
	}
}

func alertToJSON(a domain.RepositoryAlert) map[string]any {
	return map[string]any{
		"id":            a.ID,
		"repository_id": a.RepositoryID,
		"kind":          a.Kind,
		"base_version":  a.BaseVersion,
		"new_version":   a.NewVersion,
		"actor_label":   a.ActorLabel,
		"reason":        a.Reason,
		"diff":          a.Diff,
		"created_at":    a.CreatedAt.UTC().Format(time.RFC3339Nano),
		"resolved_at":   formatOptionalTime(a.ResolvedAt),
		"resolved_by":   nullableStringJSON(a.ResolvedBy),
		"resolution":    nullableStringJSON(a.Resolution),
	}
}

func driftToJSON(d domain.RepositoryDrift) map[string]any {
	return map[string]any{
		"id":            d.ID,
		"repository_id": d.RepositoryID,
		"machine_id":    d.MachineID,
		"machine":       d.MachineName,
		"fingerprint":   d.Fingerprint,
		"kind":          d.Kind,
		"subject":       d.Subject,
		"summary":       d.Summary,
		"details":       d.Details,
		"detected_at":   d.DetectedAt.UTC().Format(time.RFC3339Nano),
		"resolved_at":   formatOptionalTime(d.ResolvedAt),
		"resolved_by":   nullableStringJSON(d.ResolvedBy),
		"resolution":    nullableStringJSON(d.Resolution),
	}
}

func serviceToJSON(s domain.PublishedService) map[string]any {
	if s.External {
		return map[string]any{
			"id":              s.ID,
			"public_name":     s.PublicName,
			"description":     s.Description,
			"audience_kind":   s.AudienceKind,
			"audience_target": s.AudienceTarget,
			"state":           s.State,
			"published_at":    formatOptionalTime(s.PublishedAt),
			"own":             false,
		}
	}
	return map[string]any{
		"id":                      s.ID,
		"repository_id":           s.RepositoryID,
		"repository_display_name": s.RepositoryDisplayName,
		"public_name":             s.PublicName,
		"description":             s.Description,
		"audience_kind":           s.AudienceKind,
		"audience_target":         s.AudienceTarget,
		"state":                   s.State,
		"exposure":                s.Exposure,
		"exposure_measured_at":    formatOptionalTime(s.ExposureMeasuredAt),
		"exposure_measured_by":    nullableStringJSON(s.ExposureMeasuredBy),
		"exposure_audit":          s.ExposureAudit,
		"created_at":              s.CreatedAt.UTC().Format(time.RFC3339Nano),
		"created_by":              s.CreatedBy,
		"updated_at":              s.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"published_at":            formatOptionalTime(s.PublishedAt),
		"published_by":            nullableStringJSON(s.PublishedBy),
		"withdrawn_at":            formatOptionalTime(s.WithdrawnAt),
		"withdrawn_by":            nullableStringJSON(s.WithdrawnBy),
		"own":                     true,
	}
}

func mandateToJSON(m domain.RepositoryMandate) map[string]any {
	return map[string]any{
		"id":         m.ID,
		"scope":      m.Scope,
		"exceptions": m.Exceptions,
		"granted_at": m.GrantedAt.UTC().Format(time.RFC3339Nano),
		"granted_by": m.GrantedBy,
		"revoked_at": formatOptionalTime(m.RevokedAt),
		"revoked_by": nullableStringJSON(m.RevokedBy),
		"active":     m.RevokedAt == nil,
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func formatOptionalTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func nullableStringJSON(s string) any {
	if s == "" {
		return nil
	}
	return s
}
