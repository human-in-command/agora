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

type questionAnswerJSON struct {
	RequestID int64                     `json:"request_id"`
	ThreadID  int64                     `json:"thread_id"`
	Message   questionAnswerMessageJSON `json:"message"`
	Request   questionAnswerRequestJSON `json:"request"`
}

type questionAnswerMessageJSON struct {
	ID        int64  `json:"id"`
	ThreadID  int64  `json:"thread_id"`
	Kind      string `json:"kind"`
	Author    string `json:"author"`
	Content   string `json:"content"`
	ReplyTo   int64  `json:"reply_to"`
	CreatedAt string `json:"created_at"`
}

type questionAnswerRequestJSON struct {
	ID         int64  `json:"id"`
	AnsweredAt string `json:"answered_at"`
	Options    []int  `json:"options"`
	Text       string `json:"text"`
}

type questionCloseJSON struct {
	RequestID       int64                  `json:"request_id"`
	ThreadID        int64                  `json:"thread_id"`
	Withdrawal      questionWithdrawalJSON `json:"withdrawal"`
	SystemMessageID int64                  `json:"system_message_id"`
}

type questionWithdrawalJSON struct {
	Reason      string `json:"reason"`
	WithdrawnAt string `json:"withdrawn_at"`
	WithdrawnBy string `json:"withdrawn_by"`
}

type questionRemindJSON struct {
	OK        bool   `json:"ok"`
	RequestID int64  `json:"request_id"`
	ThreadID  int64  `json:"thread_id"`
	RemindAt  string `json:"remind_at"`
}

type requestActionJSON struct {
	OK           bool   `json:"ok"`
	RequestID    int64  `json:"request_id"`
	ThreadID     int64  `json:"thread_id"`
	Taken        bool   `json:"taken"`
	Announcement any    `json:"announcement"`
	TakeID       *int64 `json:"take_id,omitempty"`
}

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

	rt.publishUIEvent(r.Context(), "message.created", res.ThreadID, messageCreatedEventJSON{
		ThreadID:  res.ThreadID,
		MessageID: res.ReplyMessageID,
	})
	rt.wakeHibernatedThread(r.Context(), res.ThreadID)
	WriteJSON(w, http.StatusOK, questionAnswerJSON{
		RequestID: res.RequestID,
		ThreadID:  res.ThreadID,
		Message: questionAnswerMessageJSON{
			ID:        res.ReplyMessageID,
			ThreadID:  res.ThreadID,
			Kind:      "message",
			Author:    res.AuthorHandle,
			Content:   res.Content,
			ReplyTo:   res.RequestID,
			CreatedAt: res.AnsweredAt.Format(time.RFC3339Nano),
		},
		Request: questionAnswerRequestJSON{
			ID:         res.RequestID,
			AnsweredAt: res.AnsweredAt.Format(time.RFC3339Nano),
			Options:    res.Options,
			Text:       res.AnswerText,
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

	rt.publishUIEvent(r.Context(), "message.created", res.ThreadID, messageCreatedEventJSON{
		ThreadID:  res.ThreadID,
		MessageID: res.SystemMessageID,
	})
	WriteJSON(w, http.StatusOK, questionCloseJSON{
		RequestID: res.RequestID,
		ThreadID:  res.ThreadID,
		Withdrawal: questionWithdrawalJSON{
			Reason:      res.Reason,
			WithdrawnAt: res.WithdrawnAt.Format(time.RFC3339Nano),
			WithdrawnBy: res.WithdrawnBy,
		},
		SystemMessageID: res.SystemMessageID,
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

	var ann *announcementResponse
	if a, ok := rt.buildAnnouncementMap(r.Context(), actor, []int64{reqID})[reqID]; ok {
		ann = &a
	}
	payload := requestActionJSON{
		OK:           true,
		RequestID:    res.RequestID,
		ThreadID:     res.ThreadID,
		Taken:        res.Taken,
		Announcement: ann,
	}
	if res.Taken {
		takeID := res.TakeID
		payload.TakeID = &takeID
	}
	WriteJSON(w, http.StatusOK, payload)
}

// handleUIRemindQuestion sets a "Remind me" time on a question card for the signed-in person.
func (rt *Router) handleUIRemindQuestion(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		RequestID int64  `json:"request_id"`
		Delay     string `json:"delay"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.UI == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("ui service not configured"))
		return
	}
	res, err := rt.deps.UI.RemindUIQuestion(r.Context(), actor, body.RequestID, body.Delay)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", res.ThreadID, messageCreatedEventJSON{
		ThreadID:  res.ThreadID,
		MessageID: res.SystemMessageID,
	})
	WriteJSON(w, http.StatusOK, questionRemindJSON{
		OK:        true,
		RequestID: res.RequestID,
		ThreadID:  res.ThreadID,
		RemindAt:  res.RemindAt.UTC().Format(time.RFC3339),
	})
}
