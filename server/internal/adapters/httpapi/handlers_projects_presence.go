package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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
			RepositoryID *int64          `json:"repository_id"`
			CanonicalKey string          `json:"canonical_key"`
			DisplayName  string          `json:"display_name"`
			Path         string          `json:"path"`
			Kind         string          `json:"kind"`
			Subject      string          `json:"subject"`
			Fingerprint  string          `json:"fingerprint"`
			Summary      string          `json:"summary"`
			Details      json.RawMessage `json:"details"`
			DetectedAt   string          `json:"detected_at"`
		} `json:"drifts"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	inputs := make([]domain.DriftInput, 0, len(body.Drifts))
	for _, d := range body.Drifts {
		input := domain.DriftInput{
			RepositoryID: d.RepositoryID,
			CanonicalKey: d.CanonicalKey,
			DisplayName:  d.DisplayName,
			Path:         d.Path,
			Kind:         d.Kind,
			Subject:      d.Subject,
			Fingerprint:  d.Fingerprint,
			Summary:      d.Summary,
			DetectedAt:   d.DetectedAt,
		}
		if len(d.Details) > 0 {
			if err := json.Unmarshal(d.Details, &input.Details); err != nil {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Request body is not valid JSON.",
					"Send a valid JSON object matching the API contract.",
				).WithCause(err))
				return
			}
		}
		inputs = append(inputs, input)
	}
	res, err := rt.deps.Projects.PushDrifts(r.Context(), actor, app.PushDriftsInput{
		Machine: body.Machine,
		Drifts:  inputs,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]any, 0, len(res.Items))
	for _, it := range res.Items {
		if it.Drift != nil {
			items = append(items, driftPushItemJSON{
				driftJSON:   driftToJSON(*it.Drift),
				DisplayName: it.DisplayName,
				DriftID:     it.Drift.ID,
				Status:      it.Status,
			})
		} else {
			items = append(items, driftPushNoDriftJSON{
				Fingerprint: it.Fingerprint,
				Status:      it.Status,
			})
		}
	}
	WriteJSON(w, http.StatusOK, pushDriftsPayload{
		Machine:      res.Machine,
		Created:      res.Created,
		Deduplicated: res.Deduplicated,
		Ignored:      res.Ignored,
		Recorded:     res.Created + res.Deduplicated,
		Items:        items,
	})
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

type presenceJSON struct {
	ID            int64                    `json:"id"`
	RepositoryID  int64                    `json:"repository_id"`
	MachineID     int64                    `json:"machine_id"`
	Machine       string                   `json:"machine"`
	Path          string                   `json:"path"`
	Role          string                   `json:"role"`
	ArchivedAt    any                      `json:"archived_at"`
	UpdatedAt     string                   `json:"updated_at"`
	UpdatedBy     string                   `json:"updated_by"`
	Measured      *domain.MeasuredPresence `json:"measured"`
	MachineOnline bool                     `json:"machine_online"`
}

type driftJSON struct {
	ID           int64  `json:"id"`
	RepositoryID int64  `json:"repository_id"`
	MachineID    int64  `json:"machine_id"`
	Machine      string `json:"machine"`
	Fingerprint  string `json:"fingerprint"`
	Kind         string `json:"kind"`
	Subject      string `json:"subject"`
	Summary      string `json:"summary"`
	Details      any    `json:"details"`
	DetectedAt   string `json:"detected_at"`
	ResolvedAt   any    `json:"resolved_at"`
	ResolvedBy   any    `json:"resolved_by"`
	Resolution   any    `json:"resolution"`
}

type mandateJSON struct {
	ID         int64  `json:"id"`
	Scope      string `json:"scope"`
	Exceptions string `json:"exceptions"`
	GrantedAt  string `json:"granted_at"`
	GrantedBy  string `json:"granted_by"`
	RevokedAt  any    `json:"revoked_at"`
	RevokedBy  any    `json:"revoked_by"`
	Active     bool   `json:"active"`
}

type driftPushItemJSON struct {
	driftJSON
	DisplayName string `json:"display_name"`
	DriftID     int64  `json:"drift_id"`
	Status      string `json:"status"`
}

type driftPushNoDriftJSON struct {
	RepositoryID *int64 `json:"repository_id"`
	DriftID      *int64 `json:"drift_id"`
	Fingerprint  string `json:"fingerprint"`
	Status       string `json:"status"`
}

type pushDriftsPayload struct {
	Machine      string `json:"machine"`
	Created      int    `json:"created"`
	Deduplicated int    `json:"deduplicated"`
	Ignored      int    `json:"ignored"`
	Recorded     int    `json:"recorded"`
	Items        []any  `json:"items"`
}

func presenceToJSON(p domain.RepositoryPresence) presenceJSON {
	measured := p.Measured
	return presenceJSON{
		ID:            p.ID,
		RepositoryID:  p.RepositoryID,
		MachineID:     p.MachineID,
		Machine:       p.MachineName,
		Path:          p.Path,
		Role:          p.Role,
		ArchivedAt:    formatOptionalTime(p.ArchivedAt),
		UpdatedAt:     p.UpdatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedBy:     p.UpdatedBy,
		Measured:      &measured,
		MachineOnline: p.MachineOnline,
	}
}

func driftToJSON(d domain.RepositoryDrift) driftJSON {
	return driftJSON{
		ID:           d.ID,
		RepositoryID: d.RepositoryID,
		MachineID:    d.MachineID,
		Machine:      d.MachineName,
		Fingerprint:  d.Fingerprint,
		Kind:         d.Kind,
		Subject:      d.Subject,
		Summary:      d.Summary,
		Details:      d.Details,
		DetectedAt:   d.DetectedAt.UTC().Format(time.RFC3339Nano),
		ResolvedAt:   formatOptionalTime(d.ResolvedAt),
		ResolvedBy:   nullableStringJSON(d.ResolvedBy),
		Resolution:   nullableStringJSON(d.Resolution),
	}
}

func mandateToJSON(m domain.RepositoryMandate) mandateJSON {
	return mandateJSON{
		ID:         m.ID,
		Scope:      m.Scope,
		Exceptions: m.Exceptions,
		GrantedAt:  m.GrantedAt.UTC().Format(time.RFC3339Nano),
		GrantedBy:  m.GrantedBy,
		RevokedAt:  formatOptionalTime(m.RevokedAt),
		RevokedBy:  nullableStringJSON(m.RevokedBy),
		Active:     m.RevokedAt == nil,
	}
}
