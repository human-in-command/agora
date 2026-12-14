package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/shared/apiv3"
)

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
		pendingList := make([]map[string]any, 0, len(res.Pending))
		for _, item := range res.Pending {
			pendingList = append(pendingList, map[string]any{
				"request_id": item.RequestID,
				"recipients": item.Recipients,
			})
		}
		WriteJSON(w, http.StatusConflict, map[string]any{
			"error":   string(apiv3.CodePendingRequests),
			"message": fmt.Sprintf("This thread still has %d open request(s).", len(pendingList)),
			"hint":    "Resolve the open requests first or retry with confirm=true.",
			"pending": pendingList,
		})
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": res.SystemMessageID})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                res.ThreadID,
		"subject":           res.Subject,
		"goal":              res.Goal,
		"state":             "closed",
		"closed_at":         res.ClosedAt.Format(time.RFC3339Nano),
		"closed_reason":     "operator",
		"conclusion":        res.Conclusion,
		"system_message_id": res.SystemMessageID,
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

	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": res.SystemMessageID})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                res.ThreadID,
		"subject":           res.Subject,
		"goal":              res.Goal,
		"state":             "open",
		"reopened_at":       res.ReopenedAt.Format(time.RFC3339Nano),
		"system_message_id": res.SystemMessageID,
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
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":      res.ThreadID,
			"subject": res.Subject,
			"goal":    res.Goal,
			"state":   res.State,
			"renamed": false,
		})
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": res.SystemMessageID})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                res.ThreadID,
		"subject":           res.Subject,
		"goal":              res.Goal,
		"state":             res.State,
		"renamed":           true,
		"system_message_id": res.SystemMessageID,
	})
}
