package httpapi

import (
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
)

type rotationResponseJSON struct {
	Renewed bool    `json:"renewed"`
	NextAt  string  `json:"next_at"`
	Token   *string `json:"token,omitempty"`
}

func (rt *Router) handleConnectorRotation(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	callerTokenHash := ""
	if rawTok := strings.TrimSpace(r.Header.Get("X-Agora-Token")); rawTok != "" {
		callerTokenHash = app.SHA256Hex(rawTok)
	}
	res, err := rt.deps.Orchestration.RotateMachineToken(r.Context(), actor, callerTokenHash, body.Force)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	payload := rotationResponseJSON{
		Renewed: res.Renewed,
		NextAt:  res.NextAt.UTC().Format(time.RFC3339Nano),
	}
	if res.Renewed {
		token := res.Token
		payload.Token = &token
	}
	WriteJSON(w, http.StatusOK, payload)
}

type putPermissionResponseJSON struct {
	OK        bool   `json:"ok"`
	ID        int64  `json:"id"`
	RequestID string `json:"request_id"`
	State     string `json:"state"`
}

func (rt *Router) handleConnectorPutPermissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		SessionID      int64    `json:"session_id"`
		RequestID      string   `json:"request_id"`
		Type           string   `json:"type"`
		Tool           string   `json:"tool"`
		Input          any      `json:"input"`
		InputTruncated bool     `json:"input_truncated"`
		InputSHA256    string   `json:"input_sha256"`
		Options        []string `json:"options"`
		Since          string   `json:"since"`
		ExpiresOn      string   `json:"expires_on"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	since, err := parseOptionalTimestamp(body.Since, "since")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	expiresOn, err := parseOptionalTimestamp(body.ExpiresOn, "expires_on")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	saved, err := rt.deps.Orchestration.PutConnectorPermission(r.Context(), actor, app.ConnectorPermissionInput{
		SessionID:      body.SessionID,
		RequestID:      body.RequestID,
		Type:           body.Type,
		Tool:           body.Tool,
		Input:          body.Input,
		InputTruncated: body.InputTruncated,
		InputSHA256:    body.InputSHA256,
		Options:        body.Options,
		Since:          since,
		ExpiresOn:      expiresOn,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, putPermissionResponseJSON{
		OK:        true,
		ID:        saved.ID,
		RequestID: saved.RequestID,
		State:     saved.State,
	})
}

type permissionAnswerResponseJSON struct {
	RequestID   string `json:"request_id"`
	State       string `json:"state"`
	Decision    any    `json:"decision"`
	Reason      any    `json:"reason"`
	InputSHA256 any    `json:"input_sha256"`
	DecidedAt   any    `json:"decided_at"`
}

func (rt *Router) handleConnectorPermissionAnswer(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	requestID := strings.TrimSpace(r.PathValue("id"))
	waitDur, err := parseWaitSeconds(r.URL.Query().Get("wait"), 25*time.Second)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_ = DisableWriteDeadline(w)

	pr, err := rt.deps.Orchestration.WaitPermissionAnswer(r.Context(), actor, requestID, waitDur)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, permissionAnswerResponseJSON{
		RequestID:   pr.RequestID,
		State:       pr.State,
		Decision:    nullableString(pr.Decision),
		Reason:      nullableString(pr.Reason),
		InputSHA256: nullableString(pr.InputSHA256),
		DecidedAt:   nullableTime(pr.DecidedAt),
	})
}

type decidePermissionResponseJSON struct {
	ID        int64  `json:"id"`
	RequestID string `json:"request_id"`
	State     string `json:"state"`
	Decision  any    `json:"decision"`
	Reason    any    `json:"reason"`
	DecidedAt any    `json:"decided_at"`
}

func (rt *Router) handleDecidePermission(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	requestRef := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Decision    string `json:"decision"`
		Reason      string `json:"reason"`
		InputSHA256 string `json:"input_sha256"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	updated, err := rt.deps.Orchestration.DecidePermission(r.Context(), actor, requestRef, body.Decision, body.Reason, body.InputSHA256)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, decidePermissionResponseJSON{
		ID:        updated.ID,
		RequestID: updated.RequestID,
		State:     updated.State,
		Decision:  nullableString(updated.Decision),
		Reason:    nullableString(updated.Reason),
		DecidedAt: nullableTime(updated.DecidedAt),
	})
}

func (rt *Router) handleConnectorDeletePermission(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	requestID := strings.TrimSpace(r.PathValue("id"))
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if err := rt.deps.Orchestration.DeleteConnectorPermission(r.Context(), actor, requestID, reason); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
