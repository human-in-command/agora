package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	rt.mux.HandleFunc("POST /api/v3/ui/requests/{message_id}/take", rt.handleTakeAnnouncement)
	rt.mux.HandleFunc("POST /api/v3/ui/requests/{message_id}/release", rt.handleReleaseAnnouncement)
	rt.mux.HandleFunc("POST /api/v3/breadcrumbs", rt.handleSendBreadcrumb)
}

// threadContextScanPagesMax bounds how many pages of the unfiltered list one filtered request
// reads; past it, the request hands back a cursor and the client reads on.
const threadContextScanPagesMax = 25

// listThreadsInContext lists the threads visible under the work/personal context filter
// `mode` (`domain.ContextVisible` on each thread's derived context), with the same cursor
// pagination as the unfiltered list: it reads pages of the unfiltered list from the
// request's cursor until `limit` visible threads are found or the list ends, and returns
// the cursor of the last thread it consumed. It also returns the derived contexts of the
// threads it keeps, so they are not loaded twice. `known` holds contexts already derived
// for the list (first page); a thread missing from it is derived here.
func (rt *Router) listThreadsInContext(ctx context.Context, actor domain.Actor, in app.ListThreadsInput, mode string, known map[int64]threadContext) (app.ThreadPage, map[int64]threadContext, error) {
	limit := domain.ClampPageLimit(in.Limit)
	in.Limit = limit
	out := app.ThreadPage{Items: make([]domain.ThreadDetail, 0, limit)}
	contexts := make(map[int64]threadContext, limit)
	for pages := 0; pages < threadContextScanPagesMax; pages++ {
		page, err := rt.deps.Messaging.ListThreads(ctx, actor, in)
		if err != nil {
			return app.ThreadPage{}, nil, err
		}
		ids := make([]int64, 0, len(page.Items))
		for _, th := range page.Items {
			if _, ok := known[th.ID]; !ok {
				ids = append(ids, th.ID)
			}
		}
		pageContexts := rt.loadThreadContexts(ctx, actor.UserID, ids)
		for _, th := range page.Items {
			c, ok := known[th.ID]
			if !ok {
				c = pageContexts[th.ID]
			}
			if !domain.SpaceSetVisible(c.spaces, mode) {
				continue
			}
			if len(out.Items) == limit {
				// A visible thread is left on this page: the next request starts after the
				// last one kept.
				out.HasMore = true
				out.NextCursor = fmt.Sprintf("%d", out.Items[limit-1].ID)
				return out, contexts, nil
			}
			out.Items = append(out.Items, th)
			contexts[th.ID] = c
		}
		if !page.HasMore || page.NextCursor == "" {
			out.HasMore = false
			out.NextCursor = ""
			return out, contexts, nil
		}
		next, err := strconv.ParseInt(page.NextCursor, 10, 64)
		if err != nil {
			return app.ThreadPage{}, nil, fmt.Errorf("thread list cursor %q: %w", page.NextCursor, err)
		}
		// Where the next request starts if this one stops here (page full or scan bound).
		out.HasMore = true
		out.NextCursor = page.NextCursor
		if len(out.Items) == limit {
			return out, contexts, nil
		}
		if in.BeforeID > 0 {
			in.BeforeID = next
		} else {
			in.AfterID = next
		}
	}
	return out, contexts, nil
}

func (rt *Router) recordWriteRefusal(ctx context.Context, r *http.Request, actor domain.Actor, threadID int64, err error) {
	if rt.deps.Conduct == nil || err == nil {
		return
	}
	status, env := domain.ToErrorResponse(err)
	if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		return
	}
	var sessionID, agentID, tid *int64
	if actor.SessionID > 0 {
		sid := actor.SessionID
		sessionID = &sid
	}
	if actor.AgentID > 0 {
		aid := actor.AgentID
		agentID = &aid
	}
	if threadID > 0 {
		t := threadID
		tid = &t
	}
	var ua *string
	if rawUA := strings.TrimSpace(r.UserAgent()); rawUA != "" {
		ua = &rawUA
	}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if recErr := rt.deps.Conduct.RecordWriteRefusal(recCtx, domain.WriteRefusalRecord{
		At:        rt.deps.Clock.Now().UTC(),
		SessionID: sessionID,
		AgentID:   agentID,
		ThreadID:  tid,
		Operation: "message",
		Status:    status,
		Code:      string(env.Error),
		UserAgent: ua,
	}); recErr != nil {
		logger := rt.deps.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("write refusal recording failed",
			slog.String("code", string(env.Error)),
			slog.Int("status", status),
			slog.Any("error", recErr),
		)
	}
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

func (rt *Router) handleListMessages(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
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

	// Sessions without an explicit cursor (e.g. `odea read --new`, which sends only ?limit=N,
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

	timer.mark("receipt_resume")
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

	timer.mark("list_messages")

	payload := rt.buildMessagesPageJSON(r.Context(), actor, threadID, page)
	WriteJSON(w, http.StatusOK, payload)
	timer.mark("write_json")
	timer.logIfSlow(rt.deps.Logger, "GET /threads/{id}/messages", threadID, len(page.Items))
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

	msgs := make([]domain.Message, 0, len(page.Items))
	tids := make([]int64, 0, len(page.Items))
	for _, entry := range page.Items {
		msgs = append(msgs, entry.Message)
		tids = append(tids, entry.Message.ThreadID)
	}
	agentsMap, sessMap := rt.lookupMessageIdentities(r.Context(), actor.UserID, msgs)
	teamNames := rt.lookupThreadTeamNames(r.Context(), tids)

	items := make([]myRequestItemJSON, 0, len(page.Items))
	for _, entry := range page.Items {
		item := myRequestItemJSON{
			messageJSON: messageToJSONForViewer(entry.Message, actor, agentsMap, sessMap, teamNames[entry.Message.ThreadID]),
			Thread: myRequestThreadJSON{
				ID:      entry.Message.ThreadID,
				Subject: entry.ThreadSubject,
				Type:    entry.ThreadType,
			},
		}
		statuses := requestStatusesToJSONForViewer(entry.Message.RequestStatuses, actor.UserID, agentsMap)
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
		item.Request = myRequestSummaryJSON{
			Statuses:   statuses,
			Recipients: statuses,
			Open:       openCount,
			State:      overallState,
			ForMe:      mine != nil,
		}
		if mine != nil {
			item.Mine = requestStatusToJSONForViewer(*mine, actor.UserID, agentsMap)
		}
		items = append(items, item)
	}

	WriteJSON(w, http.StatusOK, myRequestsPayload{
		Items:      items,
		Total:      page.Total,
		HasMore:    page.HasMore,
		NextCursor: nullableString(page.NextCursor),
	})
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

func (rt *Router) lookupThreadTeamNames(ctx context.Context, threadIDs []int64) map[int64]string {
	out := make(map[int64]string)
	if rt.deps.DB == nil || len(threadIDs) == 0 {
		return out
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.id, COALESCE(tm.name, '')
		FROM threads t
		LEFT JOIN teams tm ON tm.id = t.team_id
		WHERE t.id = ANY($1::bigint[]) AND t.scope = 'team'
	`, threadIDs)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		var name string
		if rows.Scan(&tid, &name) == nil && name != "" {
			out[tid] = name
		}
	}
	return out
}

type myRequestThreadJSON struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
	Type    string `json:"type"`
}

type myRequestSummaryJSON struct {
	Statuses   []requestStatusJSON `json:"statuses"`
	Recipients []requestStatusJSON `json:"recipients"`
	Open       int                 `json:"open"`
	State      string              `json:"state"`
	ForMe      bool                `json:"for_me"`
}

type myRequestItemJSON struct {
	messageJSON
	Thread  myRequestThreadJSON  `json:"thread"`
	Request myRequestSummaryJSON `json:"request"`
	Mine    any                  `json:"mine"`
}

type myRequestsPayload struct {
	Items      []myRequestItemJSON `json:"items"`
	Total      int                 `json:"total"`
	HasMore    bool                `json:"has_more"`
	NextCursor any                 `json:"next_cursor"`
}
