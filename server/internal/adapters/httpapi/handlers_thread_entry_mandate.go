package httpapi

import (
	"net/http"
	"time"

	"agora/server/internal/domain"
)

func (rt *Router) registerThreadEntryMandateRoutes() {
	// Public condensed Markdown capability reference.
	rt.mux.HandleFunc("GET /api/v3/capabilities.md", rt.handleCapabilitiesMarkdown)

	// Thread join-requests, reject-join, and mandate routes (agent API + UI mirrors).
	for _, prefix := range []string{"/api/v3/threads", "/api/v3/ui/threads"} {
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/join-requests", rt.handleCreateJoinRequest)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/reject-join", rt.handleRejectJoinRequest)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/mandate", rt.handleTakeThreadMandate)
	}

	// Served welcome sheet read-back for sessions.
	rt.mux.HandleFunc("GET /api/v3/sessions/{session_id}/served-welcome", rt.handleGetServedWelcome)
}

func (rt *Router) requireMessagingService(w http.ResponseWriter, r *http.Request) bool {
	if rt.deps.Messaging != nil {
		return true
	}
	WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
		http.StatusServiceUnavailable,
		codeServiceUnavailable,
		"Messaging service is not configured.",
		"Retry later or contact the operator.",
	))
	return false
}

func (rt *Router) requireSessionService(w http.ResponseWriter, r *http.Request) bool {
	if rt.deps.Sessions != nil {
		return true
	}
	WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
		http.StatusServiceUnavailable,
		codeServiceUnavailable,
		"Session service is not configured.",
		"Retry later or contact the operator.",
	))
	return false
}

func (rt *Router) handleCreateJoinRequest(w http.ResponseWriter, r *http.Request) {
	if !rt.requireMessagingService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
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

	res, err := rt.deps.Messaging.CreateJoinRequest(r.Context(), actor, threadID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Free {
		WriteJSON(w, http.StatusCreated, map[string]any{
			"thread_id": res.ThreadID,
			"free":      true,
			"warned":    res.Warned,
		})
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         res.ID,
		"thread_id":  res.ThreadID,
		"free":       false,
		"channel":    res.Channel,
		"warned":     res.Warned,
		"reason":     res.Reason,
		"created_at": res.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleRejectJoinRequest(w http.ResponseWriter, r *http.Request) {
	if !rt.requireMessagingService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Target string `json:"target"`
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}

	res, err := rt.deps.Messaging.RejectJoinRequest(r.Context(), actor, threadID, body.Target, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"thread_id":   res.ThreadID,
		"rejected_id": res.RejectedID,
		"warned":      res.Warned,
		"reason":      nullableString(res.Reason),
	})
}

func (rt *Router) handleTakeThreadMandate(w http.ResponseWriter, r *http.Request) {
	if !rt.requireMessagingService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		HumanSpokeAt string `json:"human_spoke_at"`
		Line         string `json:"line"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	res, err := rt.deps.Messaging.TakeThreadMandate(r.Context(), actor, threadID, body.HumanSpokeAt, body.Line)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view := rt.buildThreadDetailJSON(r.Context(), actor, res.Thread)
	view["system_message_id"] = res.SystemMessageID
	WriteJSON(w, http.StatusOK, view)
}

func (rt *Router) handleGetServedWelcome(w http.ResponseWriter, r *http.Request) {
	if !rt.requireSessionService(w, r) {
		return
	}
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := rt.resolveSessionPathID(r.Context(), actor, r.PathValue("session_id"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	row, err := rt.deps.Sessions.GetServedWelcome(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":     row.SessionID,
		"tool":           row.Tool,
		"source":         row.Source,
		"body":           row.Body,
		"characters":     row.Characters,
		"bytes":          row.Bytes,
		"max_characters": row.MaxCharacters,
		"max_bytes":      row.MaxBytes,
		"short":          row.IsShort,
		"served_at":      row.ServedAt.UTC().Format(time.RFC3339Nano),
	})
}
