package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUITerminateSessionsBatch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Sessions []int64 `json:"sessions"`
		Comment  string  `json:"comment"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(body.Sessions) == 0 || len(body.Sessions) > 50 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Provide between 1 and 50 session IDs.", "Adjust the selection."))
		return
	}
	results := make([]uiTerminateBatchResult, 0, len(body.Sessions))
	doneCount := 0
	refusedCount := 0
	for _, sid := range body.Sessions {
		if rt.deps.Orchestration == nil {
			refusedCount++
			results = append(results, uiTerminateBatchResult{SessionID: sid, Status: 500, Code: "internal_error", Reason: "orchestration not configured"})
			continue
		}
		res, err := rt.deps.Orchestration.TerminateSession(r.Context(), actor, sid, body.Comment)
		if err != nil {
			refusedCount++
			results = append(results, uiTerminateBatchResult{SessionID: sid, Status: httpStatusFromErr(err), Reason: err.Error()})
			continue
		}
		doneCount++
		results = append(results, uiTerminateBatchResult{SessionID: sid, OK: true, State: res.State, ActionID: &res.ID})
	}
	WriteJSON(w, http.StatusOK, uiTerminateBatchResponse{Results: results, Done: doneCount, Refused: refusedCount})
}

func (rt *Router) handleUIHandoffsBatch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Sessions []int64 `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(body.Sessions) == 0 || len(body.Sessions) > 10 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Provide between 1 and 10 session IDs.", "Adjust the selection."))
		return
	}
	results := make([]uiHandoffBatchResult, 0, len(body.Sessions))
	doneCount := 0
	refusedCount := 0
	seen := make(map[int64]struct{})
	for _, sid := range body.Sessions {
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		if rt.deps.Orchestration == nil {
			refusedCount++
			results = append(results, uiHandoffBatchResult{SessionID: sid, Status: 500, Reason: "orchestration not configured"})
			continue
		}
		h, err := rt.deps.Orchestration.RequestHandoff(r.Context(), actor, sid, app.RequestHandoffInput{})
		if err != nil {
			refusedCount++
			results = append(results, uiHandoffBatchResult{SessionID: sid, Status: httpStatusFromErr(err), Reason: err.Error()})
			continue
		}
		doneCount++
		results = append(results, uiHandoffBatchResult{SessionID: sid, OK: true, HandoffID: &h.ID, State: h.State})
	}
	WriteJSON(w, http.StatusOK, uiHandoffBatchResponse{Results: results, Done: doneCount, Refused: refusedCount})
}

func (rt *Router) handleUIGetHandoffNote(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	handoffID, err := parsePositiveID(r.PathValue("handoff_id"), "handoff_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		sessionID   int64
		state       string
		note        *string
		depositedAt *time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT h.session_id, h.state, h.handoff_note, h.deposited_at
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE h.id = $1 AND (h.owner_user_id = $2 OR m.owner_user_id = $2)
	`, handoffID, actor.UserID).Scan(&sessionID, &state, &note, &depositedAt)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Handoff not found.", "Verify handoff_id."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("read handoff note %d: %w", handoffID, err))
		return
	}
	noteText := derefStrPtr(note)
	WriteJSON(w, http.StatusOK, uiHandoffNoteResponse{
		ID:          handoffID,
		SessionID:   sessionID,
		State:       state,
		Body:        noteText,
		HandoffNote: noteText,
		DepositedAt: nilableTimeStr(depositedAt),
	})
}
