package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerMessagingRoutes() {
	if rt.deps.Messaging == nil {
		return
	}

	// Threads and participants (agent API + UI mirrors).
	for _, prefix := range []string{"/api/v3/threads", "/api/v3/ui/threads"} {
		rt.mux.HandleFunc("POST "+prefix, rt.handleCreateThread)
		rt.mux.HandleFunc("GET "+prefix, rt.handleListThreads)
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}", rt.handleGetThread)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/participants", rt.handleInviteParticipant)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/participants/removal", rt.handleRemoveParticipant)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/join", rt.handleJoinThread)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/leave", rt.handleLeaveThread)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/close", rt.handleCloseThread)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/reopen", rt.handleReopenThread)

		// Messages and thread requests.
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages", rt.handlePostMessage)
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/messages", rt.handleListMessages)
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/decisions", rt.handleListThreadDecisions)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/requests", rt.handleCreateRequest)
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/requests", rt.handleListThreadRequests)

		// Reactions (both PUT/DELETE /{reaction} and POST /reactions).
		rt.mux.HandleFunc("PUT "+prefix+"/{thread_id}/messages/{message_id}/reactions/{reaction}", rt.handlePutReaction)
		rt.mux.HandleFunc("DELETE "+prefix+"/{thread_id}/messages/{message_id}/reactions/{reaction}", rt.handleDeleteReaction)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages/{message_id}/reactions", rt.handlePostReaction)

		// Wakeups.
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/wakeups", rt.handleCreateWakeup)
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/wakeups", rt.handleListWakeups)
		rt.mux.HandleFunc("DELETE "+prefix+"/{thread_id}/wakeups/{number}", rt.handleDeleteWakeup)
	}

	// Request status transitions, personal request listing, withdrawal, announcement claims, and breadcrumbs.
	rt.mux.HandleFunc("GET /api/v3/me/requests", rt.handleListMyRequests)
	rt.mux.HandleFunc("POST /api/v3/requests/{request_id}/status", rt.handleUpdateRequestStatus)
	rt.mux.HandleFunc("POST /api/v3/requests/{message_id}/withdraw", rt.handleWithdrawRequest)
	rt.mux.HandleFunc("POST /api/v3/requests/{message_id}/take", rt.handleTakeAnnouncement)
	rt.mux.HandleFunc("POST /api/v3/requests/{message_id}/release", rt.handleReleaseAnnouncement)
	rt.mux.HandleFunc("POST /api/v3/breadcrumbs", rt.handleSendBreadcrumb)
}

func (rt *Router) handleJoinThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.JoinThread(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"thread_id":   threadID,
		"added":       res.Added,
		"participant": participantToJSON(res.Participant),
	})
}

func (rt *Router) handleLeaveThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	res, err := rt.deps.Messaging.LeaveThread(r.Context(), actor, threadID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id":         res.ThreadID,
		"removed":           res.RemovedHandle,
		"reason":            nullableString(res.Reason),
		"system_message_id": res.SystemMessageID,
	})
}

func (rt *Router) handleRemoveParticipant(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Agent       string `json:"agent"`
		Participant string `json:"participant"`
		Address     string `json:"address"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ref := strings.TrimSpace(body.Agent)
	if ref == "" {
		ref = strings.TrimSpace(body.Participant)
	}
	if ref == "" {
		ref = strings.TrimSpace(body.Address)
	}
	res, err := rt.deps.Messaging.RemoveParticipant(r.Context(), actor, threadID, ref)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id":         res.ThreadID,
		"removed":           res.RemovedHandle,
		"system_message_id": res.SystemMessageID,
	})
}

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
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         res.Breadcrumb.ID,
		"kind":       res.Breadcrumb.Kind,
		"line":       res.Breadcrumb.Line,
		"thread_id":  res.Breadcrumb.ThreadID,
		"to":         res.ToHandle,
		"created_at": res.Breadcrumb.CreatedAt.UTC().Format(time.RFC3339Nano),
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.RequestID,
		"thread_id":  res.ThreadID,
		"withdrawal": map[string]any{
			"reason":       res.Reason,
			"withdrawn_at": res.WithdrawnAt.UTC().Format(time.RFC3339Nano),
			"withdrawn_by": res.WithdrawnBy,
		},
		"system_message_id": res.SystemMessageID,
	})
}

func (rt *Router) handleTakeAnnouncement(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.TakeAnnouncement(r.Context(), actor, messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.MessageID,
		"thread_id":  res.ThreadID,
		"announcement": map[string]any{
			"state":      "taken",
			"taken_by":   res.AgentHandle,
			"taken_at":   res.TakenAt.UTC().Format(time.RFC3339Nano),
			"team":       map[string]any{"id": res.TeamID, "name": res.TeamName},
			"session_id": res.SessionID,
		},
	})
}

func (rt *Router) handleReleaseAnnouncement(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.ReleaseAnnouncement(r.Context(), actor, messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.MessageID,
		"thread_id":  res.ThreadID,
		"announcement": map[string]any{
			"state":       "open",
			"released_at": nullableTime(res.ReleasedAt),
			"team":        map[string]any{"id": res.TeamID, "name": res.TeamName},
		},
	})
}

func (rt *Router) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Subject      string            `json:"subject"`
		Goal         string            `json:"goal"`
		Participants []string          `json:"participants"`
		Roles        map[string]string `json:"roles"`
		Models       map[string]string `json:"models"`
		Access       string            `json:"access"`
		TeamID       *int64            `json:"team_id"`
		RefersTo     *int64            `json:"refers_to"`
		HumanQuote   string            `json:"human_quote"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	detail, err := rt.deps.Messaging.CreateThread(r.Context(), actor, app.CreateThreadInput{
		Subject:      body.Subject,
		Goal:         body.Goal,
		Participants: body.Participants,
		Access:       body.Access,
		TeamID:       body.TeamID,
		RefersTo:     body.RefersTo,
		HumanQuote:   body.HumanQuote,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, threadToJSON(detail))
}

func (rt *Router) handleListThreads(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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

	stateFilter := q.Get("state")
	if stateFilter == "" {
		stateFilter = q.Get("status")
	}
	if stateFilter == "all" {
		stateFilter = ""
	}
	viewFilter := q.Get("view")
	if viewFilter == "" {
		viewFilter = q.Get("vue")
	}
	page, err := rt.deps.Messaging.ListThreads(r.Context(), actor, app.ListThreadsInput{
		State:    stateFilter,
		View:     viewFilter,
		Limit:    limit,
		AfterID:  afterID,
		BeforeID: beforeID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := rt.buildThreadListItemsJSON(r.Context(), actor, page.Items)
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": nullableString(page.NextCursor),
		"thresholds": map[string]any{
			"thread_active_min": 10,
			"thread_idle_min":   60,
		},
	})
}

func (rt *Router) handleGetThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	detail, err := rt.deps.Messaging.GetThread(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.buildThreadDetailJSON(r.Context(), actor, detail))
}

func (rt *Router) handleInviteParticipant(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Agent       string `json:"agent"`
		Participant string `json:"participant"`
		Address     string `json:"address"`
		History     *bool  `json:"history"`
		Reason      string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ref := strings.TrimSpace(body.Agent)
	if ref == "" {
		ref = strings.TrimSpace(body.Participant)
	}
	if ref == "" {
		ref = strings.TrimSpace(body.Address)
	}
	history := true
	if body.History != nil {
		history = *body.History
	}

	res, err := rt.deps.Messaging.InviteParticipant(r.Context(), actor, app.InviteParticipantInput{
		ThreadID: threadID,
		AgentRef: ref,
		History:  history,
		Reason:   strings.TrimSpace(body.Reason),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Pending && res.PendingInvite != nil {
		WriteJSON(w, http.StatusAccepted, map[string]any{
			"pending":   true,
			"status":    "pending_owner_approval",
			"invite_id": res.PendingInvite.ID,
			"thread_id": threadID,
			"message":   fmt.Sprintf("Pending owner approval from %s for %s.", res.PendingInvite.OwnerName, res.PendingInvite.TargetAgentName),
		})
		return
	}
	status := http.StatusOK
	if res.Added {
		status = http.StatusCreated
	}
	WriteJSON(w, status, map[string]any{
		"added":       res.Added,
		"thread_id":   threadID,
		"participant": participantToJSON(res.Participant),
		"thread":      threadToJSON(res.Thread),
	})
}

func (rt *Router) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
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
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Failed to read plain-text message body.",
				"Send valid UTF-8 text.",
			).WithCause(err))
			return
		}
		in.Content = string(raw)
	} else {
		var body struct {
			Content string  `json:"content"`
			Summary string  `json:"summary"`
			ReplyTo *int64  `json:"reply_to"`
			Files   []int64 `json:"files"`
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
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		in.Content = body.Content
		in.Summary = body.Summary
		in.ReplyTo = body.ReplyTo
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
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	msgJSON := messageToJSON(msg, actor)
	if msg.AuthorAgent != nil && rt.deps.DB != nil {
		var sIDs []int64
		if msg.AuthorSession != nil {
			sIDs = []int64{*msg.AuthorSession}
		}
		aMap, sMap := rt.lookupAgentIdentities(r.Context(), []int64{*msg.AuthorAgent}, sIDs)
		if ident, ok := aMap[*msg.AuthorAgent]; ok {
			if msg.AuthorSession != nil {
				ident.SessionID = msg.AuthorSession
				if si, ok := sMap[*msg.AuthorSession]; ok {
					if si.code != "" {
						c := si.code
						ident.SessionCode = &c
					}
					if si.role != "" {
						role := si.role
						ident.SessionRole = &role
					}
				}
			}
			msgJSON["author"] = ident.toJSON()
		}
	}
	if in.Announcement {
		if reqMap, ok := msgJSON["request"].(map[string]any); ok {
			reqMap["announcement"] = map[string]any{
				"state":   "open",
				"team_id": msg.TeamID,
			}
		}
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"message":           msgJSON,
		"recipients_status": requestStatusesToJSON(msg.RequestStatuses),
	})
}

func parseRawRequestOptions(raw []json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	parsed := make([]string, 0, len(raw))
	for _, rawOpt := range raw {
		var s string
		if err := json.Unmarshal(rawOpt, &s); err == nil {
			parsed = append(parsed, strings.TrimSpace(s))
			continue
		}
		var obj struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal(rawOpt, &obj); err == nil {
			parsed = append(parsed, strings.TrimSpace(obj.Label))
		}
	}
	return parsed
}

func (rt *Router) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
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
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	recipients := body.Recipients
	if len(recipients) == 0 {
		recipients = body.To
	}
	if len(recipients) == 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeRecipientRequired,
			"At least one recipient is required to post a request.",
			"Specify one or more participant references in 'recipients'.",
			apiv3.FieldProblem{Name: "recipients", Problem: "must contain at least one recipient"},
		))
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
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"message":           messageToJSON(msg, actor),
		"recipients_status": requestStatusesToJSON(msg.RequestStatuses),
	})
}

func (rt *Router) handleListMessages(w http.ResponseWriter, r *http.Request) {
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
	rawAfter := strings.TrimSpace(q.Get("after"))
	rawBefore := strings.TrimSpace(q.Get("before"))
	afterID, err := parseOptionalCursor(rawAfter, "after")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	beforeID, err := parseOptionalCursor(rawBefore, "before")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeHidden := q.Get("hidden") == "true" || q.Get("hidden") == "1"

	// Sessions without an explicit cursor (e.g. `agora read --new`, which sends only ?limit=N,
	// or explicit ?new=1 / ?only_new=1) resume after their last received message in this thread.
	// Passing ?after=0 explicitly forces reading from the beginning.
	isNewRequested := q.Get("new") == "1" || q.Get("new") == "true" || q.Get("only_new") == "1" || q.Get("only_new") == "true"
	var resumedFromReceipt int64
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 && rawAfter == "" && (rawBefore == "" || isNewRequested) && rt.deps.DB != nil {
		var receiptID int64
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT COALESCE(received_upto, 0)
			FROM thread_receipts
			WHERE session_id = $1 AND thread_id = $2
		`, actor.SessionID, threadID).Scan(&receiptID); err == nil && receiptID > 0 {
			afterID = receiptID
			resumedFromReceipt = receiptID
		}
	}

	page, err := rt.deps.Messaging.ListMessages(r.Context(), actor, app.ListMessagesInput{
		ThreadID:      threadID,
		IncludeHidden: includeHidden,
		Limit:         limit,
		AfterID:       afterID,
		BeforeID:      beforeID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if page.ReceivedUpto == 0 && resumedFromReceipt > 0 {
		page.ReceivedUpto = resumedFromReceipt
	}

	WriteJSON(w, http.StatusOK, rt.buildMessagesPageJSON(r.Context(), actor, threadID, page))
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
	items := make([]map[string]any, 0, len(page.Items))
	for _, m := range page.Items {
		items = append(items, messageToJSON(m, actor))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": nullableString(page.NextCursor),
	})
}

func (rt *Router) handleListMyRequests(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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

	page, err := rt.deps.Messaging.ListMyRequests(r.Context(), actor, q.Get("state"), limit, afterID, beforeID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	items := make([]map[string]any, 0, len(page.Items))
	for _, entry := range page.Items {
		item := messageToJSON(entry.Message, actor)
		item["thread"] = map[string]any{
			"id":      entry.Message.ThreadID,
			"subject": entry.ThreadSubject,
			"type":    entry.ThreadType,
		}
		statuses := requestStatusesToJSON(entry.Message.RequestStatuses)
		openCount := 0
		anyStarted := false
		var mine *domain.RequestStatus
		for i := range entry.Message.RequestStatuses {
			rs := entry.Message.RequestStatuses[i]
			if rs.DoneAt == nil {
				openCount++
			}
			if rs.StartedAt != nil {
				anyStarted = true
			}
			if rs.AgentID == page.AgentID && (rs.SessionID == nil || (page.SessionID != nil && *rs.SessionID == *page.SessionID)) {
				// Prefer the session-specific row over an agent-wide row if both exist.
				if mine == nil || (mine.SessionID == nil && rs.SessionID != nil) {
					cp := rs
					mine = &cp
				}
			}
		}
		overallState := domain.RequestStateDone
		if openCount > 0 {
			if anyStarted {
				overallState = domain.RequestStateInProgress
			} else {
				overallState = domain.RequestStatePending
			}
		}
		item["request"] = map[string]any{
			"statuses":   statuses,
			"recipients": statuses,
			"open":       openCount,
			"state":      overallState,
			"for_me":     mine != nil,
		}
		if mine != nil {
			item["mine"] = requestStatusToJSON(*mine)
		} else {
			item["mine"] = nil
		}
		items = append(items, item)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": nullableString(page.NextCursor),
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.RequestID,
		"thread_id":  res.ThreadID,
		"status":     requestStatusToJSON(res.Status),
		"request": map[string]any{
			"statuses": requestStatusesToJSON(res.All),
		},
	})
}

var reactionAliases = map[string]string{
	"d-accord":      "👍",
	"accord":        "👍",
	"agree":         "👍",
	"ok":            "👍",
	"j-adore":       "❤️",
	"adore":         "❤️",
	"coeur":         "❤️",
	"love":          "❤️",
	"bien-joue":     "🎉",
	"fete":          "🎉",
	"well-done":     "🎉",
	"bravo":         "👏",
	"merci":         "🙏",
	"thanks":        "🙏",
	"valide":        "✅",
	"approved":      "✅",
	"je-regarde":    "👀",
	"looking":       "👀",
	"vu":            "👀",
	"a-reflechir":   "🤔",
	"thinking":      "🤔",
	"vas-y":         "🚀",
	"go":            "🚀",
	"attention":     "⚠️",
	"warning":       "⚠️",
	"pas-convaincu": "😕",
	"unsure":        "😕",
	"pas-d-accord":  "👎",
	"disagree":      "👎",
	"mort-de-rire":  "😂",
	"mdr":           "😂",
	"plie-de-rire":  "🤣",
	"bisou":         "😘",
	"bisous":        "😘",
	"canon":         "🔥",
	"feu":           "🔥",
	"bluffant":      "🤯",
	"bonne-idee":    "💡",
	"100":           "💯",
}

func resolveReactionAlias(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return trimmed
	}
	key := strings.ToLower(trimmed)
	if mapped, ok := reactionAliases[key]; ok {
		return mapped
	}
	return trimmed
}

func (rt *Router) handlePutReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.AddReaction(r.Context(), actor, app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     resolveReactionAlias(r.PathValue("reaction")),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handleDeleteReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.RemoveReaction(r.Context(), actor, app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     resolveReactionAlias(r.PathValue("reaction")),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handlePostReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Emoji    string `json:"emoji"`
		Reaction string `json:"reaction"`
		Action   string `json:"action"`
		Remove   bool   `json:"remove"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	emoji := strings.TrimSpace(body.Emoji)
	if emoji == "" {
		emoji = strings.TrimSpace(body.Reaction)
	}
	in := app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     emoji,
	}
	var res app.ReactionResult
	if body.Remove || strings.EqualFold(strings.TrimSpace(body.Action), "remove") {
		res, err = rt.deps.Messaging.RemoveReaction(r.Context(), actor, in)
	} else {
		res, err = rt.deps.Messaging.AddReaction(r.Context(), actor, in)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handleCreateWakeup(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		In            string `json:"in"`
		To            string `json:"to"`
		At            string `json:"at"`
		Every         string `json:"every"`
		EveryInterval string `json:"every_interval"`
		Until         string `json:"until"`
		Times         *int   `json:"times"`
		Body          string `json:"body"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.CreateWakeup(r.Context(), actor, app.CreateWakeupInput{
		ThreadID:      threadID,
		Body:          body.Body,
		In:            body.In,
		To:            body.To,
		At:            body.At,
		Every:         body.Every,
		EveryInterval: body.EveryInterval,
		Until:         body.Until,
		Times:         body.Times,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"wakeup":            wakeupToJSON(res.Wakeup),
		"system_message_id": res.SystemMessageID,
		"line":              fmt.Sprintf("Wakeup #%d scheduled for %s", res.Wakeup.Number, res.Wakeup.FirstFireAt.UTC().Format(time.RFC3339)),
	})
}

func (rt *Router) handleListWakeups(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeAll := r.URL.Query().Get("all") == "true" || r.URL.Query().Get("all") == "1"
	list, err := rt.deps.Messaging.ListWakeups(r.Context(), actor, threadID, includeAll)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, wk := range list {
		items = append(items, wakeupToJSON(wk))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"items":     items,
	})
}

func (rt *Router) handleDeleteWakeup(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	number, err := parsePositiveID(r.PathValue("number"), "number")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.DeleteWakeup(r.Context(), actor, threadID, int(number))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id":         res.ThreadID,
		"number":            res.Number,
		"removed":           true,
		"system_message_id": res.SystemMessageID,
	})
}

func (rt *Router) handleCloseThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Conclusion string `json:"conclusion"`
		Confirm    bool   `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	detail, err := rt.deps.Messaging.CloseThread(r.Context(), actor, app.CloseThreadInput{
		ThreadID:   threadID,
		Conclusion: body.Conclusion,
		Confirm:    body.Confirm,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadToJSON(detail))
}

func (rt *Router) handleReopenThread(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	detail, err := rt.deps.Messaging.ReopenThread(r.Context(), actor, app.ReopenThreadInput{
		ThreadID: threadID,
		Reason:   body.Reason,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadToJSON(detail))
}

func parseOptionalInt(raw, field string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Query parameter %q must be a positive integer.", field),
			fmt.Sprintf("Provide a positive integer for %q.", field),
			apiv3.FieldProblem{Name: field, Problem: "must be a positive integer"},
		)
	}
	return v, nil
}

func parseOptionalCursor(raw, field string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Cursor %q must be a non-negative integer.", field),
			fmt.Sprintf("Provide a valid cursor returned by a previous page for %q.", field),
			apiv3.FieldProblem{Name: field, Problem: "must be a non-negative integer"},
		)
	}
	return v, nil
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func threadToJSON(d domain.ThreadDetail) map[string]any {
	parts := make([]map[string]any, 0, len(d.Participants))
	for _, p := range d.Participants {
		parts = append(parts, participantToJSON(p))
	}
	return map[string]any{
		"id":               d.ID,
		"type":             d.Type,
		"subject":          d.Subject,
		"goal":             nullableString(d.Goal),
		"state":            d.State,
		"scope":            d.Scope,
		"access":           d.Access,
		"team_visibility":  d.TeamVisibility,
		"created_by":       d.CreatedByHandle,
		"created_at":       d.CreatedAt.UTC().Format(time.RFC3339Nano),
		"last_message_id":  d.LastMessageID,
		"last_activity_at": d.LastActivityAt.UTC().Format(time.RFC3339Nano),
		"closed_at":        nullableTime(d.ClosedAt),
		"closed_by":        nullableString(d.ClosedByHandle),
		"closed_reason":    nullableString(d.ClosedReason),
		"conclusion":       nullableString(d.Conclusion),
		"reopened_at":      nullableTime(d.ReopenedAt),
		"archived_at":      nullableTime(d.ArchivedAt),
		"refers_to":        d.RefersTo,
		"participants":     parts,
	}
}

func participantToJSON(p domain.ThreadParticipant) map[string]any {
	return map[string]any{
		"id":         p.ID,
		"agent_id":   p.AgentID,
		"session_id": p.SessionID,
		"handle":     p.Handle(),
		"ref":        p.Ref(),
		"name":       p.AgentName,
		"machine":    p.MachineName,
		"agent_type": p.AgentType,
		"role":       p.Role,
		"joined_at":  p.JoinedAt.UTC().Format(time.RFC3339Nano),
		"reads_from": p.ReadsFrom,
	}
}

func messageToJSON(m domain.Message, actor domain.Actor) map[string]any {
	var authorObj any
	if m.AuthorAgent != nil {
		handle := m.AuthorHandle()
		authorObj = map[string]any{
			"handle":       handle,
			"name":         m.AuthorName,
			"machine":      m.AuthorMachine,
			"agent_type":   "",
			"repo":         "aucun",
			"session_id":   m.AuthorSession,
			"session_code": nil,
			"session_role": nil,
		}
	}
	var parsedOpts any
	if len(m.Options) > 0 {
		var tmp any
		if json.Unmarshal(m.Options, &tmp) == nil {
			parsedOpts = tmp
		}
	}
	out := map[string]any{
		"id":             m.ID,
		"thread_id":      m.ThreadID,
		"kind":           m.Kind,
		"author":         authorObj,
		"author_agent":   m.AuthorAgent,
		"author_session": m.AuthorSession,
		"content":        m.Content,
		"summary":        nullableString(m.Summary),
		"reply_to":       m.ReplyTo,
		"options":        parsedOpts,
		"recommended":    m.Recommended,
		"event":          nullableString(m.Event),
		"carrier":        m.Carrier,
		"files":          messageFilesToJSON(m.Files),
		"created_at":     m.CreatedAt.UTC().Format(time.RFC3339Nano),
		"reactions":      reactionGroupsToJSON(domain.GroupReactions(m.Reactions, actor)),
	}
	if m.Kind == domain.MessageKindRequest {
		statuses := requestStatusesToJSON(m.RequestStatuses)
		reqMap := map[string]any{
			"statuses":   statuses,
			"recipients": statuses,
		}
		if parsedOpts != nil {
			reqMap["options"] = parsedOpts
		}
		if m.Recommended != nil {
			reqMap["recommended"] = m.Recommended
		}
		out["request"] = reqMap
	}
	return out
}

func messageFilesToJSON(list []domain.MessageFile) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, f := range list {
		out = append(out, map[string]any{
			"id":           f.ID,
			"name":         f.Name,
			"content_type": f.ContentType,
			"size_bytes":   f.SizeBytes,
			"archived":     f.Archived,
		})
	}
	return out
}

func requestStatusToJSON(rs domain.RequestStatus) map[string]any {
	return map[string]any{
		"id":          rs.ID,
		"message_id":  rs.MessageID,
		"agent_id":    rs.AgentID,
		"session_id":  rs.SessionID,
		"recipient":   rs.RecipientHandle(),
		"state":       rs.State(),
		"started_at":  nullableTime(rs.StartedAt),
		"eta_minutes": rs.ETAMinutes,
		"done_at":     nullableTime(rs.DoneAt),
		"result":      nullableString(rs.Result),
	}
}

func requestStatusesToJSON(list []domain.RequestStatus) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, rs := range list {
		out = append(out, requestStatusToJSON(rs))
	}
	return out
}

func reactionGroupsToJSON(groups []domain.ReactionGroup) []map[string]any {
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		out = append(out, map[string]any{
			"emoji":  g.Emoji,
			"count":  g.Count,
			"actors": g.Actors,
			"mine":   g.Mine,
		})
	}
	return out
}

func reactionResultToJSON(res app.ReactionResult) map[string]any {
	change := "unchanged"
	if res.Changed {
		if res.Set {
			change = "added"
		} else {
			change = "removed"
		}
	}
	return map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.MessageID,
		"emoji":      res.Emoji,
		"set":        res.Set,
		"change":     change,
		"reactions":  reactionGroupsToJSON(res.Groups),
	}
}

func wakeupToJSON(w domain.Wakeup) map[string]any {
	return map[string]any{
		"id":               w.ID,
		"thread_id":        w.ThreadID,
		"number":           w.Number,
		"body":             w.Body,
		"first_fire_at":    w.FirstFireAt.UTC().Format(time.RFC3339Nano),
		"interval_seconds": w.IntervalSeconds,
		"days":             nullableString(w.Days),
		"ends_at":          w.EndsAt.UTC().Format(time.RFC3339Nano),
		"next_fire_at":     nullableTime(w.NextFireAt),
		"fire_count":       w.FireCount,
		"last_fired_at":    nullableTime(w.LastFiredAt),
		"set_by":           w.SetByHandle(),
		"set_at":           w.SetAt.UTC().Format(time.RFC3339Nano),
		"state":            w.State,
		"end_reason":       nullableString(w.EndReason),
		"finished_at":      nullableTime(w.FinishedAt),
	}
}
