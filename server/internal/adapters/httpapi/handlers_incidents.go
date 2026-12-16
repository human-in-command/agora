package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerIncidentRoutes() {
	if rt.deps.Incidents == nil {
		return
	}
	rt.mux.HandleFunc("POST /api/v3/connector/incidents", rt.handlePostConnectorIncidents)
	rt.mux.HandleFunc("GET /api/v3/connector/incidents", rt.handleListConnectorIncidents)
	rt.mux.HandleFunc("GET /api/v3/ui/incidents", rt.handleListUIIncidents)
}

type incidentPayload struct {
	Kind        string          `json:"kind"`
	Severity    string          `json:"severity"`
	SessionCode string          `json:"session_code"`
	Agent       string          `json:"agent"`
	Machine     string          `json:"machine"`
	Tool        string          `json:"tool"`
	Message     string          `json:"message"`
	Details     json.RawMessage `json:"details"`
	OccurredAt  string          `json:"occurred_at"`
}

func (p incidentPayload) toDomain() (domain.ConnectorIncident, error) {
	var occurredAt time.Time
	if raw := strings.TrimSpace(p.OccurredAt); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			t, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				return domain.ConnectorIncident{}, domain.NewRefusal(
					http.StatusBadRequest,
					apiv3.CodeInvalidField,
					"Invalid occurred_at timestamp format.",
					"Use an RFC3339 timestamp such as 2026-12-07T12:00:00Z.",
				)
			}
		}
		occurredAt = t.UTC()
	}
	return domain.ConnectorIncident{
		Kind:        p.Kind,
		Severity:    p.Severity,
		SessionCode: p.SessionCode,
		Agent:       p.Agent,
		Machine:     p.Machine,
		Tool:        p.Tool,
		Message:     p.Message,
		Details:     p.Details,
		OccurredAt:  occurredAt,
	}, nil
}

type incidentsAcceptedJSON struct {
	Accepted  int                        `json:"accepted"`
	Incidents []domain.ConnectorIncident `json:"incidents"`
}

type incidentsListJSON struct {
	Incidents []domain.ConnectorIncident `json:"incidents"`
}

func (rt *Router) handlePostConnectorIncidents(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, defaultMaxJSONBytes+1))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusBadRequest,
			apiv3.CodeInvalidField,
			"Failed to read request body.",
			"Send a valid UTF-8 JSON payload.",
		))
		return
	}
	if int64(len(body)) > defaultMaxJSONBytes {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusRequestEntityTooLarge,
			apiv3.CodeInvalidField,
			"Incident payload exceeds the maximum allowed size.",
			"Split large incident batches into smaller requests.",
		))
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusBadRequest,
			apiv3.CodeInvalidField,
			"Expected a JSON object or {\"incidents\": [...]} envelope.",
			"Provide either a single incident object or an incidents array.",
		))
		return
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusBadRequest,
			apiv3.CodeInvalidField,
			"Malformed JSON payload.",
			"Fix JSON syntax and retry.",
		))
		return
	}

	var rawItems []incidentPayload
	if batchRaw, hasBatch := envelope["incidents"]; hasBatch {
		if err := json.Unmarshal(batchRaw, &rawItems); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusBadRequest,
				apiv3.CodeInvalidField,
				"Field 'incidents' must be a JSON array of incident objects.",
				"Pass an array of incident objects under 'incidents'.",
			))
			return
		}
	} else {
		var single incidentPayload
		if err := json.Unmarshal(trimmed, &single); err != nil {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusBadRequest,
				apiv3.CodeInvalidField,
				"Malformed incident object.",
				"Provide valid fields for the incident object.",
			))
			return
		}
		if strings.TrimSpace(single.Kind) == "" && strings.TrimSpace(single.Message) == "" {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusBadRequest,
				apiv3.CodeInvalidField,
				"Incident must include at least 'kind' or 'message'.",
				"Include a non-empty 'kind' and 'message' field.",
			))
			return
		}
		rawItems = []incidentPayload{single}
	}

	inputs := make([]domain.ConnectorIncident, 0, len(rawItems))
	for _, item := range rawItems {
		inc, err := item.toDomain()
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		inputs = append(inputs, inc)
	}

	saved, err := rt.deps.Incidents.Ingest(r.Context(), actor, inputs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, incidentsAcceptedJSON{
		Accepted:  len(saved),
		Incidents: saved,
	})
}

func (rt *Router) handleListConnectorIncidents(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || (actor.MachineName == "" && actor.Kind != domain.ActorOperator) {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Machine or operator authentication is required to read connector incidents.",
			"Authenticate with X-Agora-Token or an interface session.",
		))
		return
	}
	rt.serveListIncidents(w, r, actor)
}

func (rt *Router) handleListUIIncidents(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind != domain.ActorOperator {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Operator UI authentication is required for this endpoint.",
			"Sign in through the web interface and include X-Agora-Interface: 1.",
		))
		return
	}
	rt.serveListIncidents(w, r, actor)
}

func (rt *Router) serveListIncidents(w http.ResponseWriter, r *http.Request, actor domain.Actor) {
	q := r.URL.Query()
	filter := domain.IncidentFilter{
		Kind:        strings.TrimSpace(q.Get("kind")),
		Severity:    strings.TrimSpace(q.Get("severity")),
		SessionCode: strings.TrimSpace(q.Get("session_code")),
	}
	if !actor.CanAdmin() {
		ownerID := actor.UserID
		filter.OwnerUserID = &ownerID
	}

	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		parsedSince, err := parseSinceParam(rawSince, rt.deps.Clock.Now().UTC())
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		filter.Since = &parsedSince
	}

	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 1 {
			WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
				http.StatusBadRequest,
				apiv3.CodeInvalidField,
				"Query parameter 'limit' must be a positive integer.",
				"Pass a positive integer between 1 and 200.",
			))
			return
		}
		filter.Limit = n
	}

	list, err := rt.deps.Incidents.List(r.Context(), filter)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if list == nil {
		list = []domain.ConnectorIncident{}
	}
	WriteJSON(w, http.StatusOK, incidentsListJSON{
		Incidents: list,
	})
}

func parseSinceParam(raw string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if mins, err := strconv.Atoi(raw); err == nil && mins >= 0 {
		return now.Add(-time.Duration(mins) * time.Minute), nil
	}
	if dur, err := time.ParseDuration(raw); err == nil && dur >= 0 {
		return now.Add(-dur), nil
	}
	return time.Time{}, domain.NewRefusal(
		http.StatusBadRequest,
		apiv3.CodeInvalidField,
		"Invalid 'since' query parameter.",
		"Use an RFC3339 timestamp, a Go duration (e.g. 15m), or relative minutes (e.g. 30).",
	)
}
