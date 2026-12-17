package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleSendBreadcrumb(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		To       string `json:"to"`
		ThreadID int64  `json:"thread_id"`
		Line     string `json:"line"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.SendBreadcrumb(r.Context(), actor, app.SendBreadcrumbInput{
		To:       body.To,
		ThreadID: body.ThreadID,
		Line:     body.Line,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	toVal := rt.maskAgentHandleForViewer(r.Context(), actor.UserID, res.Breadcrumb.ToAgent, res.ToHandle)
	WriteJSON(w, http.StatusCreated, sendBreadcrumbPayload{
		ID:        res.Breadcrumb.ID,
		Kind:      res.Breadcrumb.Kind,
		Line:      res.Breadcrumb.Line,
		ThreadID:  res.Breadcrumb.ThreadID,
		To:        toVal,
		CreatedAt: res.Breadcrumb.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleWithdrawRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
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
	res, err := rt.deps.Messaging.WithdrawRequest(r.Context(), actor, messageID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, withdrawPayload{
		RequestID: res.RequestID,
		ThreadID:  res.ThreadID,
		Withdrawal: withdrawalJSON{
			Reason:      res.Reason,
			WithdrawnAt: res.WithdrawnAt.UTC().Format(time.RFC3339Nano),
			WithdrawnBy: res.WithdrawnBy,
		},
		SystemMessageID: res.SystemMessageID,
	})
}

func (rt *Router) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		rt.recordWriteRefusal(r.Context(), r, actor, 0, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var in app.PostMessageInput
	in.ThreadID = threadID

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "text/plain") {
		limited := http.MaxBytesReader(w, r.Body, defaultMaxJSONBytes)
		raw, err := io.ReadAll(limited)
		if err != nil {
			readErr := domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Failed to read plain-text message body.",
				"Send valid UTF-8 text.",
			).WithCause(err)
			rt.recordWriteRefusal(r.Context(), r, actor, threadID, readErr)
			WriteError(w, r, rt.deps.Logger, readErr)
			return
		}
		in.Content = string(raw)
	} else {
		var body struct {
			Content string        `json:"content"`
			Summary string        `json:"summary"`
			ReplyTo optionalInt64 `json:"reply_to"`
			Files   []int64       `json:"files"`
			Request *struct {
				Recipients   []string          `json:"recipients"`
				Question     bool              `json:"question"`
				Announcement bool              `json:"announcement"`
				Options      []json.RawMessage `json:"options"`
				Recommended  *int              `json:"recommended"`
				Replaces     []int64           `json:"replaces"`
				Additional   bool              `json:"additional"`
				Confirm      bool              `json:"confirm"`
			} `json:"request"`
			Recipients []string `json:"recipients"`
		}
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			rt.recordWriteRefusal(r.Context(), r, actor, threadID, err)
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		in.Content = body.Content
		in.Summary = body.Summary
		in.ReplyTo = body.ReplyTo.Value
		in.ReplyToSet = body.ReplyTo.Set
		in.Files = body.Files
		if body.Request != nil {
			in.IsRequest = true
			in.RequestRecipients = body.Request.Recipients
			in.Question = body.Request.Question
			in.Announcement = body.Request.Announcement
			in.Options = parseRawRequestOptions(body.Request.Options)
			in.Recommended = body.Request.Recommended
			in.Replaces = body.Request.Replaces
			in.Additional = body.Request.Additional
			in.Confirm = body.Request.Confirm
		} else if len(body.Recipients) > 0 {
			in.IsRequest = true
			in.RequestRecipients = body.Recipients
		}
	}

	msg, err := rt.deps.Messaging.PostMessage(r.Context(), actor, in)
	if err != nil {
		rt.recordWriteRefusal(r.Context(), r, actor, threadID, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	msgJSON := rt.singleMessageToJSONForViewer(r.Context(), msg, actor)
	if in.Announcement && msgJSON.Request != nil {
		msgJSON.Request.Announcement = &announcementOpenJSON{
			State:  "open",
			TeamID: msg.TeamID,
		}
	}
	pendingDelivery := msg.PendingDelivery
	if pendingDelivery == nil {
		pendingDelivery = []string{}
	}
	resp := postMessagePayload{
		Message:          msgJSON,
		RecipientsStatus: rt.recipientsStatusToJSONForViewer(r.Context(), msg.RecipientsStatus, actor.UserID),
		Reminders:        conductRemindersToJSON(rt.withAgentNews(r, actor, msg.Reminders)),
		PendingDelivery:  pendingDelivery,
		UnwokenNote:      msg.UnwokenNote,
	}
	if msg.PendingDeliveryTotal > 0 {
		resp.PendingDeliveryNote = fmt.Sprintf(
			"%d message(s) in this thread have not reached you yet: your deliverer will deliver them shortly.",
			msg.PendingDeliveryTotal,
		)
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) singleMessageToJSONForViewer(ctx context.Context, msg domain.Message, actor domain.Actor) messageJSON {
	var aIDs []int64
	var sIDs []int64
	if msg.AuthorAgent != nil && *msg.AuthorAgent > 0 {
		aIDs = append(aIDs, *msg.AuthorAgent)
	}
	if msg.AuthorSession != nil && *msg.AuthorSession > 0 {
		sIDs = append(sIDs, *msg.AuthorSession)
	}
	for _, st := range msg.RequestStatuses {
		if st.AgentID > 0 {
			aIDs = append(aIDs, st.AgentID)
		}
	}
	var aMap map[int64]agentIdentityRow
	var sMap map[int64]sessionRuntimeRow
	if rt.deps.DB != nil && len(aIDs) > 0 {
		aMap, sMap = rt.lookupAgentIdentities(ctx, actor.UserID, aIDs, sIDs)
	}
	return messageToJSONForViewer(msg, actor, aMap, sMap, "")
}

func (rt *Router) recipientsStatusToJSONForViewer(ctx context.Context, list []domain.RecipientStatus, viewerUserID int64) []recipientStatusJSON {
	if len(list) == 0 {
		return []recipientStatusJSON{}
	}
	var ids []int64
	for _, r := range list {
		if r.AgentID > 0 {
			ids = append(ids, r.AgentID)
		}
	}
	var idents map[int64]agentIdentityRow
	if rt.deps.DB != nil && len(ids) > 0 {
		idents, _ = rt.lookupAgentIdentities(ctx, viewerUserID, ids, nil)
	}
	out := make([]recipientStatusJSON, 0, len(list))
	for _, r := range list {
		handle := r.Handle
		sessionCode := r.SessionCode
		line := r.Line
		if r.AgentID > 0 {
			if ident, ok := idents[r.AgentID]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
				handle = ident.publicNameForForeign()
				sessionCode = nil
				if ident.Machine != "" {
					line = strings.ReplaceAll(line, ident.Machine, "remote host")
				}
			}
		}
		out = append(out, recipientStatusJSON{
			Handle:            handle,
			SessionCode:       sessionCode,
			State:             r.State,
			Live:              r.Live,
			Line:              line,
			SessionsOpen:      r.SessionsOpen,
			SessionsListening: r.SessionsListening,
			LastSeenAt:        nullableTime(r.LastSeenAt),
		})
	}
	return out
}

// withAgentNews adds the announcements the writing session has not received yet to
// its reminders. The message is already posted: a failure here is only logged.
func (rt *Router) withAgentNews(r *http.Request, actor domain.Actor, reminders []domain.ConductReminder) []domain.ConductReminder {
	if rt.deps.Sessions == nil {
		return reminders
	}
	news, err := rt.deps.Sessions.ClaimAgentNews(r.Context(), actor)
	if err != nil && rt.deps.Logger != nil {
		rt.deps.Logger.Warn("agent news not delivered", slog.Any("error", err))
	}
	return domain.WithAgentNews(reminders, news)
}

func conductRemindersToJSON(list []domain.ConductReminder) []conductReminderJSON {
	out := make([]conductReminderJSON, 0, len(list))
	for _, r := range list {
		out = append(out, conductReminderJSON{
			Rule: r.Rule,
			Line: r.Line,
		})
	}
	return out
}

func (rt *Router) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		rt.recordWriteRefusal(r.Context(), r, actor, 0, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Content     string            `json:"content"`
		Summary     string            `json:"summary"`
		ReplyTo     *int64            `json:"reply_to"`
		Recipients  []string          `json:"recipients"`
		To          []string          `json:"to"`
		Options     []json.RawMessage `json:"options"`
		Recommended *int              `json:"recommended"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		rt.recordWriteRefusal(r.Context(), r, actor, threadID, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	recipients := body.Recipients
	if len(recipients) == 0 {
		recipients = body.To
	}
	if len(recipients) == 0 {
		recErr := domain.InvalidInput(
			apiv3.CodeRecipientRequired,
			"At least one recipient is required to post a request.",
			"Specify one or more participant references in 'recipients'.",
			apiv3.FieldProblem{Name: "recipients", Problem: "must contain at least one recipient"},
		)
		rt.recordWriteRefusal(r.Context(), r, actor, threadID, recErr)
		WriteError(w, r, rt.deps.Logger, recErr)
		return
	}

	var parsedOptions []string
	for _, rawOpt := range body.Options {
		var s string
		if err := json.Unmarshal(rawOpt, &s); err == nil {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				parsedOptions = append(parsedOptions, trimmed)
			}
			continue
		}
		var obj struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal(rawOpt, &obj); err == nil {
			if trimmed := strings.TrimSpace(obj.Label); trimmed != "" {
				parsedOptions = append(parsedOptions, trimmed)
			}
		}
	}

	msg, err := rt.deps.Messaging.PostMessage(r.Context(), actor, app.PostMessageInput{
		ThreadID:          threadID,
		Content:           body.Content,
		Summary:           body.Summary,
		ReplyTo:           body.ReplyTo,
		RequestRecipients: recipients,
		Options:           parsedOptions,
		Recommended:       body.Recommended,
	})
	if err != nil {
		rt.recordWriteRefusal(r.Context(), r, actor, threadID, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, createRequestPayload{
		Message:          rt.singleMessageToJSONForViewer(r.Context(), msg, actor),
		RecipientsStatus: rt.recipientsStatusToJSONForViewer(r.Context(), msg.RecipientsStatus, actor.UserID),
		Reminders:        conductRemindersToJSON(rt.withAgentNews(r, actor, msg.Reminders)),
		UnwokenNote:      msg.UnwokenNote,
	})
}

func (rt *Router) handleListThreadRequests(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	q := r.URL.Query()
	limit, err := parseOptionalInt(q.Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	afterID, err := parseOptionalCursor(q.Get("after"), "after")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	beforeID, err := parseOptionalCursor(q.Get("before"), "before")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	page, err := rt.deps.Messaging.ListThreadRequests(r.Context(), actor, threadID, q.Get("state"), limit, afterID, beforeID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	agentsMap, sessMap := rt.lookupMessageIdentities(r.Context(), actor.UserID, page.Items)
	teamName := rt.lookupThreadTeamNames(r.Context(), []int64{threadID})[threadID]
	items := make([]messageJSON, 0, len(page.Items))
	for _, m := range page.Items {
		items = append(items, messageToJSONForViewer(m, actor, agentsMap, sessMap, teamName))
	}
	WriteJSON(w, http.StatusOK, threadRequestsPayload{
		Items:      items,
		Total:      page.Total,
		HasMore:    page.HasMore,
		NextCursor: nullableString(page.NextCursor),
	})
}

func (rt *Router) handleUpdateRequestStatus(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	requestID, err := parsePositiveID(r.PathValue("request_id"), "request_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		State      string `json:"state"`
		ETAMinutes *int   `json:"eta_minutes"`
		Result     string `json:"result"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.UpdateRequestStatus(r.Context(), actor, app.UpdateRequestStatusInput{
		MessageID:  requestID,
		State:      body.State,
		ETAMinutes: body.ETAMinutes,
		Result:     body.Result,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rsAgentIDs := make([]int64, 0, len(res.All)+1)
	if res.Status.AgentID > 0 {
		rsAgentIDs = append(rsAgentIDs, res.Status.AgentID)
	}
	for _, rs := range res.All {
		if rs.AgentID > 0 {
			rsAgentIDs = append(rsAgentIDs, rs.AgentID)
		}
	}
	agentsMap, _ := rt.lookupAgentIdentities(r.Context(), actor.UserID, rsAgentIDs, nil)
	WriteJSON(w, http.StatusOK, updateRequestStatusPayload{
		RequestID: res.RequestID,
		ThreadID:  res.ThreadID,
		Status:    requestStatusToJSONForViewer(res.Status, actor.UserID, agentsMap),
		Request: updateRequestStatusRequestJSON{
			Statuses: requestStatusesToJSONForViewer(res.All, actor.UserID, agentsMap),
		},
	})
}

type postMessagePayload struct {
	Message             messageJSON           `json:"message"`
	RecipientsStatus    []recipientStatusJSON `json:"recipients_status"`
	Reminders           []conductReminderJSON `json:"reminders"`
	PendingDelivery     []string              `json:"pending_delivery"`
	PendingDeliveryNote string                `json:"pending_delivery_note,omitempty"`
	UnwokenNote         string                `json:"unwoken_note,omitempty"`
}

type createRequestPayload struct {
	Message          messageJSON           `json:"message"`
	RecipientsStatus []recipientStatusJSON `json:"recipients_status"`
	Reminders        []conductReminderJSON `json:"reminders"`
	UnwokenNote      string                `json:"unwoken_note,omitempty"`
}

type threadRequestsPayload struct {
	Items      []messageJSON `json:"items"`
	Total      int           `json:"total"`
	HasMore    bool          `json:"has_more"`
	NextCursor any           `json:"next_cursor"`
}

type updateRequestStatusRequestJSON struct {
	Statuses []requestStatusJSON `json:"statuses"`
}

type updateRequestStatusPayload struct {
	RequestID int64                          `json:"request_id"`
	ThreadID  int64                          `json:"thread_id"`
	Status    requestStatusJSON              `json:"status"`
	Request   updateRequestStatusRequestJSON `json:"request"`
}
