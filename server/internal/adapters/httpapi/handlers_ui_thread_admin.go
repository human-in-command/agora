package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/shared/apiv3"
)

type messageCreatedEventJSON struct {
	ThreadID  int64 `json:"thread_id"`
	MessageID int64 `json:"message_id"`
}

type adminThreadPendingItemJSON struct {
	RequestID  int64    `json:"request_id"`
	Recipients []string `json:"recipients"`
}

type adminThreadClosePendingJSON struct {
	Error   string                       `json:"error"`
	Message string                       `json:"message"`
	Hint    string                       `json:"hint"`
	Pending []adminThreadPendingItemJSON `json:"pending"`
}

type adminThreadClosedJSON struct {
	ID              int64   `json:"id"`
	Subject         string  `json:"subject"`
	Goal            *string `json:"goal"`
	State           string  `json:"state"`
	ClosedAt        string  `json:"closed_at"`
	ClosedReason    string  `json:"closed_reason"`
	Conclusion      *string `json:"conclusion"`
	SystemMessageID int64   `json:"system_message_id"`
}

type adminThreadReopenedJSON struct {
	ID              int64   `json:"id"`
	Subject         string  `json:"subject"`
	Goal            *string `json:"goal"`
	State           string  `json:"state"`
	ReopenedAt      string  `json:"reopened_at"`
	SystemMessageID int64   `json:"system_message_id"`
}

type adminThreadRenamedJSON struct {
	ID              int64   `json:"id"`
	Subject         string  `json:"subject"`
	Goal            *string `json:"goal"`
	State           string  `json:"state"`
	Renamed         bool    `json:"renamed"`
	SystemMessageID *int64  `json:"system_message_id,omitempty"`
}

func (rt *Router) handleAdminCloseThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Conclusion string `json:"conclusion"`
		Confirm    bool   `json:"confirm"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.AdminCloseThread(r.Context(), actor, threadID, body.Conclusion, body.Confirm, func(ctx context.Context) (int64, error) {
		id, _, err := rt.ensureHumanAgent(ctx, actor)
		return id, err
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(res.Pending) > 0 {
		pendingList := make([]adminThreadPendingItemJSON, 0, len(res.Pending))
		for _, item := range res.Pending {
			pendingList = append(pendingList, adminThreadPendingItemJSON{
				RequestID:  item.RequestID,
				Recipients: item.Recipients,
			})
		}
		WriteJSON(w, http.StatusConflict, adminThreadClosePendingJSON{
			Error:   string(apiv3.CodePendingRequests),
			Message: fmt.Sprintf("This thread still has %d open request(s).", len(pendingList)),
			Hint:    "Resolve the open requests first or retry with confirm=true.",
			Pending: pendingList,
		})
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", threadID, messageCreatedEventJSON{ThreadID: threadID, MessageID: res.SystemMessageID})
	WriteJSON(w, http.StatusOK, adminThreadClosedJSON{
		ID:              res.ThreadID,
		Subject:         res.Subject,
		Goal:            res.Goal,
		State:           "closed",
		ClosedAt:        res.ClosedAt.Format(time.RFC3339Nano),
		ClosedReason:    "operator",
		Conclusion:      res.Conclusion,
		SystemMessageID: res.SystemMessageID,
	})
}

func (rt *Router) handleAdminReopenThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.AdminReopenThread(r.Context(), actor, threadID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", threadID, messageCreatedEventJSON{ThreadID: threadID, MessageID: res.SystemMessageID})
	WriteJSON(w, http.StatusOK, adminThreadReopenedJSON{
		ID:              res.ThreadID,
		Subject:         res.Subject,
		Goal:            res.Goal,
		State:           "open",
		ReopenedAt:      res.ReopenedAt.Format(time.RFC3339Nano),
		SystemMessageID: res.SystemMessageID,
	})
}

func (rt *Router) handleAdminRenameThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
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
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.AdminRenameThread(r.Context(), actor, threadID, body.Subject)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !res.Renamed {
		WriteJSON(w, http.StatusOK, adminThreadRenamedJSON{
			ID:      res.ThreadID,
			Subject: res.Subject,
			Goal:    res.Goal,
			State:   res.State,
			Renamed: false,
		})
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", threadID, messageCreatedEventJSON{ThreadID: threadID, MessageID: res.SystemMessageID})
	systemMessageID := res.SystemMessageID
	WriteJSON(w, http.StatusOK, adminThreadRenamedJSON{
		ID:              res.ThreadID,
		Subject:         res.Subject,
		Goal:            res.Goal,
		State:           res.State,
		Renamed:         true,
		SystemMessageID: &systemMessageID,
	})
}
