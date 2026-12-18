package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
)

// threadGoalResultResponse is a thread goal after a set or confirm call. Fields
// follow the sorted JSON names, the order the former map encoder used.
type threadGoalResultResponse struct {
	Confirmed       bool    `json:"confirmed"`
	Goal            string  `json:"goal"`
	GoalDate        string  `json:"goal_date"`
	GoalReviewedAt  string  `json:"goal_reviewed_at"`
	GoalReviewedBy  *string `json:"goal_reviewed_by"`
	GoalStale       bool    `json:"goal_stale"`
	Hint            string  `json:"hint,omitempty"`
	ID              int64   `json:"id"`
	State           string  `json:"state"`
	Subject         string  `json:"subject"`
	SystemMessageID int64   `json:"system_message_id"`
}

func threadGoalResultJSON(res domain.ThreadGoalResult, includeHint bool) threadGoalResultResponse {
	reviewedAt := res.ReviewedAt.UTC()
	resp := threadGoalResultResponse{
		Confirmed:       res.Confirmed,
		Goal:            res.Goal,
		GoalDate:        domain.GoalShortDate(&reviewedAt),
		GoalReviewedAt:  reviewedAt.Format(time.RFC3339Nano),
		GoalReviewedBy:  optionalString(res.ReviewedBy),
		ID:              res.ThreadID,
		State:           res.State,
		Subject:         res.Subject,
		SystemMessageID: res.SystemMessageID,
	}
	if includeHint {
		resp.Hint = DetectVolatileGoalHint(res.Goal)
	}
	return resp
}

func (rt *Router) handleSetThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Goal string `json:"goal"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.SetThreadGoal(r.Context(), actor, threadID, body.Goal, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, true))
}

func (rt *Router) handleConfirmThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.ConfirmThreadGoal(r.Context(), actor, threadID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, false))
}
