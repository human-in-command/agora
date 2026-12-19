package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

type threadRenameEventData struct {
	New string `json:"new"`
	Old string `json:"old"`
}

// threadRenameResponse is a thread after a rename call. Fields follow the
// sorted JSON names, the order the former map encoder used.
type threadRenameResponse struct {
	Goal            string `json:"goal"`
	ID              int64  `json:"id"`
	Renamed         bool   `json:"renamed"`
	State           string `json:"state"`
	Subject         string `json:"subject"`
	SystemMessageID *int64 `json:"system_message_id,omitempty"`
}

func (rt *Router) handleRenameThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Subject string `json:"subject"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	subj := strings.TrimSpace(body.Subject)
	if n := utf8.RuneCountInString(subj); n < 3 || n > 200 || strings.ContainsAny(subj, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Thread subject must be a single line between 3 and 200 characters.",
			"Provide a valid subject.",
			apiv3.FieldProblem{Name: "subject", Problem: "must be 3..200 single-line characters"},
		))
		return
	}
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if th.State == domain.ThreadStateArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadArchived,
			"Archived threads cannot be renamed.",
			"Choose an active thread.",
		))
		return
	}
	goal, err := rt.checkRenameAllowed(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := threadRenameResponse{Goal: goal, ID: threadID, State: th.State, Subject: subj}
	if th.Subject != subj {
		if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET subject = $1 WHERE id = $2`, subj, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("rename thread %d: %w", threadID, err))
			return
		}
		eventData, _ := json.Marshal(threadRenameEventData{New: subj, Old: th.Subject})
		sysMsgID := rt.insertThreadParitySystemMessage(r.Context(), th, fmt.Sprintf("Thread renamed to %q.", subj), "renamed", eventData)
		resp.Renamed = true
		resp.SystemMessageID = &sysMsgID
	}
	WriteJSON(w, http.StatusOK, resp)
}

// checkRenameAllowed lets the creator, the mandate holder or an operator
// rename a thread, and returns the thread's current goal.
func (rt *Router) checkRenameAllowed(ctx context.Context, actor domain.Actor, threadID int64) (string, error) {
	var (
		goal          string
		createdBy     int64
		mandateHolder *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT COALESCE(goal, ''), created_by, mandate_holder FROM threads WHERE id = $1
	`, threadID).Scan(&goal, &createdBy, &mandateHolder); err != nil {
		return "", domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
	}
	canRename := actor.Kind == domain.ActorOperator || actor.CanAdmin() ||
		(actor.AgentID > 0 && actor.AgentID == createdBy) ||
		(actor.AgentID > 0 && mandateHolder != nil && actor.AgentID == *mandateHolder)
	if !canRename {
		return "", domain.Forbidden(
			apiv3.CodeNotOwner,
			"Only the thread creator, mandate holder, or an operator can rename this thread.",
			"Ask the thread creator, mandate holder, or an operator to rename it.",
		)
	}
	return goal, nil
}
