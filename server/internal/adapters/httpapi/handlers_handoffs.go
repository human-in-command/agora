package httpapi

import (
	"net/http"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) handleDepositHandoffNote(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	h, act, err := rt.deps.Orchestration.DepositHandoffNote(r.Context(), actor, sessionID, body.Note)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	line := "Handoff note deposited; successor launch queued."
	if h.State == domain.HandoffStateHibernated {
		line = "Handoff note deposited; session hibernated until the next message or wake-up."
	}
	reminder := domain.HandoffReminderConsignes(body.Note)
	resp := map[string]any{
		"handoff": handoffToJSON(h),
	}
	if act.ID > 0 {
		resp["action"] = actionToJSON(act)
	}
	if reminder != "" {
		line = line + " " + reminder
		resp["reminder"] = reminder
	}
	resp["line"] = line
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleRequestHandoff(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := rt.resolveSessionPathID(r.Context(), actor, r.PathValue("session_id"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason       string `json:"reason"`
		DelayMinutes int    `json:"delay_minutes"`
		Tool         string `json:"tool"`
		Model        string `json:"model"`
		Reasoning    string `json:"reasoning"`
		Effort       string `json:"effort"`
		Level        string `json:"level"`
		Confirm      bool   `json:"confirm"`
		HandoffNote  string `json:"handoff_note"`
		TriggerKind  string `json:"trigger_kind"`
		ApprovedBy   int64  `json:"approved_by"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reasoning := strings.TrimSpace(body.Reasoning)
	if reasoning == "" {
		reasoning = strings.TrimSpace(body.Effort)
	}
	h, err := rt.deps.Orchestration.RequestHandoff(r.Context(), actor, sessionID, app.RequestHandoffInput{
		Reason:       body.Reason,
		DelayMinutes: body.DelayMinutes,
		Tool:         body.Tool,
		Model:        body.Model,
		Reasoning:    reasoning,
		Level:        body.Level,
		Confirm:      body.Confirm,
		HandoffNote:  body.HandoffNote,
		TriggerKind:  body.TriggerKind,
		ApprovedBy:   body.ApprovedBy,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	line := "handoff requested"
	if h.DueAt != nil {
		line = "writing its handoff note (before " + h.DueAt.UTC().Format("15:04 UTC") + ")"
	} else if h.State == domain.HandoffStateLaunch {
		line = "successor launch queued"
	}
	fallback := app.HandoffLevelFallback(h)
	if fallback != nil {
		line += "\n" + fallback.Line()
	}
	out := map[string]any{
		"handoff": handoffToJSON(h),
		"id":      h.ID,
		"line":    line,
	}
	if fallback != nil {
		out["level_fallback"] = levelFallbackToJSON(fallback)
	}
	WriteJSON(w, http.StatusCreated, out)
}
