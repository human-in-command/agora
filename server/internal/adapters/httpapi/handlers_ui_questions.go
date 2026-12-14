package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUIAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		RequestID int64   `json:"request_id"`
		Options   []int   `json:"options"`
		Body      *string `json:"body"`
		Text      *string `json:"text"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.UI == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("ui service not configured"))
		return
	}
	answerText := ""
	if body.Body != nil {
		answerText = *body.Body
	} else if body.Text != nil {
		answerText = *body.Text
	}

	res, err := rt.deps.UI.AnswerUIQuestion(r.Context(), actor, app.AnswerUIQuestionInput{
		RequestID:  body.RequestID,
		Options:    body.Options,
		AnswerText: answerText,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", res.ThreadID, map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.ReplyMessageID,
	})
	rt.wakeHibernatedThread(r.Context(), res.ThreadID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.RequestID,
		"thread_id":  res.ThreadID,
		"message": map[string]any{
			"id":         res.ReplyMessageID,
			"thread_id":  res.ThreadID,
			"kind":       "message",
			"author":     res.AuthorHandle,
			"content":    res.Content,
			"reply_to":   res.RequestID,
			"created_at": res.AnsweredAt.Format(time.RFC3339Nano),
		},
		"request": map[string]any{
			"id":          res.RequestID,
			"answered_at": res.AnsweredAt.Format(time.RFC3339Nano),
			"options":     res.Options,
			"text":        res.AnswerText,
		},
	})
}

func (rt *Router) handleUICloseQuestion(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if rt.deps.UI == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("ui service not configured"))
		return
	}

	res, err := rt.deps.UI.CloseUIQuestion(r.Context(), actor, reqID, body.Comment)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	rt.publishUIEvent(r.Context(), "message.created", res.ThreadID, map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.SystemMessageID,
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.RequestID,
		"thread_id":  res.ThreadID,
		"withdrawal": map[string]any{
			"reason":       res.Reason,
			"withdrawn_at": res.WithdrawnAt.Format(time.RFC3339Nano),
			"withdrawn_by": res.WithdrawnBy,
		},
		"system_message_id": res.SystemMessageID,
	})
}

func (rt *Router) handleUIRequestAction(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(r.PathValue("action")))
	if action != "take" && action != "release" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Unsupported request action.", "Use 'take' or 'release'."))
		return
	}
	if rt.deps.UI == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("ui service not configured"))
		return
	}
	humanAgentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	res, err := rt.deps.UI.ActOnUIAnnouncement(r.Context(), actor, reqID, humanAgentID, action)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	ann := rt.buildAnnouncementMap(r.Context(), actor, []int64{reqID})[reqID]
	payload := map[string]any{
		"ok":           true,
		"request_id":   res.RequestID,
		"thread_id":    res.ThreadID,
		"taken":        res.Taken,
		"announcement": ann,
	}
	if res.Taken {
		payload["take_id"] = res.TakeID
	}
	WriteJSON(w, http.StatusOK, payload)
}
