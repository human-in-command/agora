package httpapi

import (
	"fmt"
	"net/http"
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
		WriteJSON(w, http.StatusOK, forgeAliasesPayload{Items: make([]forgeAliasJSON, 0)})
		return
	}
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 && rt.deps.Projects != nil {
		isLiaison, err := rt.deps.Projects.IsSessionLiaison(r.Context(), actor.SessionID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check liaison session: %w", err))
			return
		}
		if isLiaison {
			WriteJSON(w, http.StatusOK, forgeAliasesPayload{Items: make([]forgeAliasJSON, 0)})
			return
		}
	}
	items, err := rt.listForgeAliasesForOwner(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list forge aliases: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, forgeAliasesPayload{Items: items})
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
	items := make([]projectViewJSON, 0, len(res.Items))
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
	payload := projectListPayload{
		Items: items,
		Count: res.Count,
	}
	if strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		payload.Summary = &projectListSummaryJSON{
			Total:        len(items),
			Active:       activeCount,
			Archived:     archivedCount,
			WithoutSheet: withoutSheet,
			ToReview:     toReview,
			Disputed:     disputed,
			Stale:        staleCount,
		}
		forgeAliases := rt.listProjectForgeAliasesJSON(r.Context(), actor)
		payload.ForgeAliases = &forgeAliases
		machines := rt.listProjectMachinesJSON(r.Context(), actor)
		payload.Machines = &machines
	}
	if res.ConfidentialityNotice != "" {
		payload.ConfidentialityNotice = res.ConfidentialityNotice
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
	out := make([]projectSummaryJSON, 0, len(items))
	for _, it := range items {
		pres := make([]presenceJSON, 0, len(it.Presences))
		for _, p := range it.Presences {
			pres = append(pres, presenceToJSON(p))
		}
		out = append(out, projectSummaryJSON{
			ID:              it.ID,
			CanonicalKey:    it.CanonicalKey,
			KeyAliases:      nonNilStrings(it.KeyAliases),
			DisplayName:     it.DisplayName,
			Title:           it.Title,
			Mission:         it.Mission,
			Status:          it.Status,
			ProjectKey:      it.ProjectKey,
			CurrentVersion:  it.CurrentVersion,
			ModifiedAt:      formatOptionalTime(it.ModifiedAt),
			VerifiedAt:      formatOptionalTime(it.VerifiedAt),
			Stale:           it.Stale,
			Mark:            nullableStringJSON(it.Mark),
			OpenDriftsCount: it.OpenDriftsCount,
			Spaces:          nonNilStrings(it.Spaces),
			AllSpaces:       it.AllSpaces,
			Presences:       pres,
		})
	}
	WriteJSON(w, http.StatusOK, projectsSummaryPayload{
		Items: out,
		Count: len(out),
	})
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

type forgeAliasesPayload struct {
	Items []forgeAliasJSON `json:"items"`
}

type projectListSummaryJSON struct {
	Total        int `json:"total"`
	Active       int `json:"active"`
	Archived     int `json:"archived"`
	WithoutSheet int `json:"without_sheet"`
	ToReview     int `json:"to_review"`
	Disputed     int `json:"disputed"`
	Stale        int `json:"stale"`
}

type projectListPayload struct {
	Items                 []projectViewJSON       `json:"items"`
	Count                 int                     `json:"count"`
	Summary               *projectListSummaryJSON `json:"summary,omitempty"`
	ForgeAliases          *[]forgeAliasJSON       `json:"forge_aliases,omitempty"`
	Machines              *[]machineJSON          `json:"machines,omitempty"`
	ConfidentialityNotice string                  `json:"confidentiality_notice,omitempty"`
}

type projectSummaryJSON struct {
	ID              int64          `json:"id"`
	CanonicalKey    string         `json:"canonical_key"`
	KeyAliases      []string       `json:"key_aliases"`
	DisplayName     string         `json:"display_name"`
	Title           string         `json:"title"`
	Mission         string         `json:"mission"`
	Status          string         `json:"status"`
	ProjectKey      *string        `json:"project_key"`
	CurrentVersion  int            `json:"current_version"`
	ModifiedAt      any            `json:"modified_at"`
	VerifiedAt      any            `json:"verified_at"`
	Stale           bool           `json:"stale"`
	Mark            any            `json:"mark"`
	OpenDriftsCount int            `json:"open_drifts_count"`
	Spaces          []string       `json:"spaces"`
	AllSpaces       bool           `json:"all_spaces"`
	Presences       []presenceJSON `json:"presences"`
}

type projectsSummaryPayload struct {
	Items []projectSummaryJSON `json:"items"`
	Count int                  `json:"count"`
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
