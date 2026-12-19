package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// threadAccessSetResponse is a thread after an access change. Fields follow
// the sorted JSON names, the order the former map encoder used.
type threadAccessSetResponse struct {
	Access  string `json:"access"`
	Changed bool   `json:"changed"`
	ID      int64  `json:"id"`
}

func (rt *Router) handleSetThreadAccess(w http.ResponseWriter, r *http.Request) {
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
		Access string `json:"access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	acc, err := normalizeAccessMode(body.Access)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
			"Messages in archived threads cannot be hidden or unhidden.",
			"Choose an active thread.",
		))
		return
	}
	current, err := rt.checkAccessChangeAllowed(r.Context(), actor, threadID, acc)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if current == acc {
		WriteJSON(w, http.StatusOK, threadAccessSetResponse{Access: acc, ID: threadID})
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET access = $1 WHERE id = $2`, acc, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread access %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, threadAccessSetResponse{Access: acc, Changed: true, ID: threadID})
}

// normalizeAccessMode maps the accepted spellings to "free" or "invitation".
func normalizeAccessMode(raw string) (string, error) {
	acc := strings.TrimSpace(strings.ToLower(raw))
	if acc == "open" || acc == "libre" {
		acc = "free"
	}
	if acc != "free" && acc != "invitation" {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"access must be 'free' or 'invitation'.",
			"Provide a valid access mode.",
		)
	}
	return acc, nil
}

// checkAccessChangeAllowed returns the thread's current access mode once the
// caller is allowed to set the wanted one.
func (rt *Router) checkAccessChangeAllowed(ctx context.Context, actor domain.Actor, threadID int64, wanted string) (string, error) {
	var (
		scope     string
		current   string
		state     string
		createdBy int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT scope, access, state, created_by FROM threads WHERE id = $1
	`, threadID).Scan(&scope, &current, &state, &createdBy); err != nil {
		return "", domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
	}
	if state == domain.ThreadStateArchived {
		return "", domain.Conflict(
			apiv3.CodeThreadArchived,
			"Archived threads cannot have their access mode modified.",
			"Choose an active thread.",
		)
	}
	canChange := actor.Kind == domain.ActorOperator || actor.CanAdmin() ||
		(actor.AgentID > 0 && actor.AgentID == createdBy)
	if !canChange {
		return "", domain.Forbidden(
			apiv3.CodeNotOwner,
			"Only the thread creator or an operator can change thread access.",
			"Ask the thread creator or an operator to update thread access.",
		)
	}
	if scope == "team" && wanted == "free" {
		return "", domain.Conflict(
			apiv3.CodeTeamAccess,
			"A team thread is never open-access: entry is only via an availability or an invitation.",
			"Leave the thread on 'invitation'.",
		)
	}
	return current, nil
}
