package httpapi

import (
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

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
	items := make([]any, 0, len(list))
	for _, s := range list {
		items = append(items, serviceToJSON(s))
	}
	WriteJSON(w, http.StatusOK, servicesPayload{
		Items: items,
		Count: len(items),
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
	items := make([]any, 0, len(list))
	for _, s := range list {
		items = append(items, serviceToJSON(s))
	}
	WriteJSON(w, http.StatusOK, servicesPayload{
		Items: items,
		Count: len(items),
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

type externalServiceJSON struct {
	ID             int64  `json:"id"`
	PublicName     string `json:"public_name"`
	Description    string `json:"description"`
	AudienceKind   string `json:"audience_kind"`
	AudienceTarget string `json:"audience_target"`
	State          string `json:"state"`
	PublishedAt    any    `json:"published_at"`
	Own            bool   `json:"own"`
}

type ownServiceJSON struct {
	ID                    int64                        `json:"id"`
	RepositoryID          int64                        `json:"repository_id"`
	RepositoryDisplayName string                       `json:"repository_display_name"`
	PublicName            string                       `json:"public_name"`
	Description           string                       `json:"description"`
	AudienceKind          string                       `json:"audience_kind"`
	AudienceTarget        string                       `json:"audience_target"`
	State                 string                       `json:"state"`
	Exposure              *domain.ServiceExposure      `json:"exposure"`
	ExposureMeasuredAt    any                          `json:"exposure_measured_at"`
	ExposureMeasuredBy    any                          `json:"exposure_measured_by"`
	ExposureAudit         *domain.ServiceExposureAudit `json:"exposure_audit"`
	CreatedAt             string                       `json:"created_at"`
	CreatedBy             string                       `json:"created_by"`
	UpdatedAt             string                       `json:"updated_at"`
	PublishedAt           any                          `json:"published_at"`
	PublishedBy           any                          `json:"published_by"`
	WithdrawnAt           any                          `json:"withdrawn_at"`
	WithdrawnBy           any                          `json:"withdrawn_by"`
	Own                   bool                         `json:"own"`
}

type servicesPayload struct {
	Items []any `json:"items"`
	Count int   `json:"count"`
}

// -- JSON serializers --------------------------------------------------------

func serviceToJSON(s domain.PublishedService) any {
	if s.External {
		return externalServiceJSON{
			ID:             s.ID,
			PublicName:     s.PublicName,
			Description:    s.Description,
			AudienceKind:   s.AudienceKind,
			AudienceTarget: s.AudienceTarget,
			State:          s.State,
			PublishedAt:    formatOptionalTime(s.PublishedAt),
			Own:            false,
		}
	}
	return ownServiceJSON{
		ID:                    s.ID,
		RepositoryID:          s.RepositoryID,
		RepositoryDisplayName: s.RepositoryDisplayName,
		PublicName:            s.PublicName,
		Description:           s.Description,
		AudienceKind:          s.AudienceKind,
		AudienceTarget:        s.AudienceTarget,
		State:                 s.State,
		Exposure:              s.Exposure,
		ExposureMeasuredAt:    formatOptionalTime(s.ExposureMeasuredAt),
		ExposureMeasuredBy:    nullableStringJSON(s.ExposureMeasuredBy),
		ExposureAudit:         s.ExposureAudit,
		CreatedAt:             s.CreatedAt.UTC().Format(time.RFC3339Nano),
		CreatedBy:             s.CreatedBy,
		UpdatedAt:             s.UpdatedAt.UTC().Format(time.RFC3339Nano),
		PublishedAt:           formatOptionalTime(s.PublishedAt),
		PublishedBy:           nullableStringJSON(s.PublishedBy),
		WithdrawnAt:           formatOptionalTime(s.WithdrawnAt),
		WithdrawnBy:           nullableStringJSON(s.WithdrawnBy),
		Own:                   true,
	}
}
