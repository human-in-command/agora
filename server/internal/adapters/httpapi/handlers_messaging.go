package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
		"participant": rt.participantToJSONForViewer(r.Context(), res.Participant, actor.UserID, 0),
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
	removedVal := rt.maskAgentHandleForViewer(r.Context(), actor.UserID, res.RemovedAgentID, res.RemovedHandle)
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id":         res.ThreadID,
		"removed":           removedVal,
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
	toVal := rt.maskAgentHandleForViewer(r.Context(), actor.UserID, res.Breadcrumb.ToAgent, res.ToHandle)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         res.Breadcrumb.ID,
		"kind":       res.Breadcrumb.Kind,
		"line":       res.Breadcrumb.Line,
		"thread_id":  res.Breadcrumb.ThreadID,
		"to":         toVal,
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
	if actor.Kind == domain.ActorOperator && actor.AgentID <= 0 && rt.deps.DB != nil {
		humanAgentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		actor.AgentID = humanAgentID
	}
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
		"request_id":        res.MessageID,
		"thread_id":         res.ThreadID,
		"liaison_thread_id": res.LiaisonThreadID,
		"announcement": map[string]any{
			"state":      "taken",
			"taken_by":   res.AgentHandle,
			"taken_at":   res.TakenAt.UTC().Format(time.RFC3339Nano),
			"team":       map[string]any{"id": res.TeamID, "name": res.TeamName},
			"session_id": res.SessionID,
			"mine":       true,
		},
	})
}

func (rt *Router) handleReleaseAnnouncement(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.Kind == domain.ActorOperator && actor.AgentID <= 0 && rt.deps.DB != nil {
		humanAgentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		actor.AgentID = humanAgentID
	}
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
			"mine":        false,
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
		DocIDs       []int64           `json:"doc_ids"`
		DocReadOnly  bool              `json:"doc_readonly"`
		ReadOnly     bool              `json:"readonly"`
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
		DocIDs:       body.DocIDs,
		DocReadOnly:  body.DocReadOnly || body.ReadOnly,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := rt.threadToJSONForViewer(r.Context(), detail, actor.UserID)
	if hint := DetectVolatileGoalHint(detail.Goal); hint != "" {
		resp["hint"] = hint
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) handleListThreads(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
	defer func() { timer.logRouteIfSlow(rt.deps.Logger, "GET /api/v3/threads", threadsSlowThreshold) }()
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
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	in := app.ListThreadsInput{
		State:    stateFilter,
		View:     viewFilter,
		Limit:    limit,
		AfterID:  afterID,
		BeforeID: beforeID,
	}
	var page app.ThreadPage
	var contexts map[int64]threadContext
	var total any
	if contextMode == domain.SpaceKeyAll {
		page, err = rt.deps.Messaging.ListThreads(r.Context(), actor, in)
		total = page.Total
	} else {
		// Filtered: the exact total needs the context of every thread the list covers, so it
		// is computed once per read of the list, on its first page (no cursor); later pages
		// leave it null and the client keeps the first page's.
		var known map[int64]threadContext
		if afterID == 0 && beforeID == 0 {
			var ids []int64
			ids, err = rt.deps.Messaging.ListThreadIDs(r.Context(), actor, in)
			if err == nil {
				known = rt.loadThreadContexts(r.Context(), actor.UserID, ids)
				visible := 0
				for _, id := range ids {
					if domain.SpaceSetVisible(known[id].spaces, contextMode) {
						visible++
					}
				}
				total = visible
			}
		}
		if err == nil {
			page, contexts, err = rt.listThreadsInContext(r.Context(), actor, in, contextMode, known)
		}
	}
	timer.mark("list_threads")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := rt.buildThreadListItemsJSON(r.Context(), actor, page.Items, contexts)
	timer.mark("build_items")
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       total,
		"has_more":    page.HasMore,
		"next_cursor": nullableString(page.NextCursor),
		"thresholds": map[string]any{
			"thread_active_min": 10,
			"thread_idle_min":   60,
		},
	})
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
		targetDisplay := res.PendingInvite.TargetAgentName
		var pubSrc any
		if isForeignOwner(actor.UserID, res.PendingInvite.OwnerUserID) {
			if pubNames := rt.resolvePublicAgentNames(r.Context(), []int64{res.PendingInvite.TargetAgentID}, nil); len(pubNames) > 0 {
				if pn, ok := pubNames[res.PendingInvite.TargetAgentID]; ok {
					targetDisplay = pn.Name
					pubSrc = pn.Source
				}
			}
			if pubSrc == nil {
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: res.PendingInvite.OwnerName,
				})
				targetDisplay = pn.Name
				pubSrc = pn.Source
			}
		}
		partObj := map[string]any{"name": targetDisplay}
		if pubSrc != nil {
			partObj["public_name_source"] = pubSrc
		}
		WriteJSON(w, http.StatusAccepted, map[string]any{
			"pending":            true,
			"pending_invitation": true,
			"status":             "pending_owner_approval",
			"invite_id":          res.PendingInvite.ID,
			"thread_id":          threadID,
			"participant":        partObj,
			"message":            fmt.Sprintf("Pending owner approval from %s for %s.", res.PendingInvite.OwnerName, targetDisplay),
		})
		return
	}
	if res.Offline {
		warning := res.Warning
		if res.OfflineTargetAgentID > 0 && res.OfflineTargetHandle != "" {
			maskedTarget := rt.maskAgentHandleForViewer(r.Context(), actor.UserID, res.OfflineTargetAgentID, res.OfflineTargetHandle)
			if maskedTarget != res.OfflineTargetHandle {
				warning = strings.ReplaceAll(warning, res.OfflineTargetHandle, maskedTarget)
			}
		}
		WriteJSON(w, http.StatusAccepted, map[string]any{
			"added":              false,
			"pending_invitation": true,
			"status":             "waiting_for_session",
			"invitation_id":      res.OfflineInvitationID,
			"thread_id":          threadID,
			"expires_at":         res.OfflineExpiresAt.UTC().Format(time.RFC3339),
			"warning":            warning,
			"thread":             rt.threadToJSONForViewer(r.Context(), res.Thread, actor.UserID),
		})
		return
	}
	status := http.StatusOK
	if res.Added {
		status = http.StatusCreated
	}
	var teamID int64
	if res.Thread.TeamID != nil {
		teamID = *res.Thread.TeamID
	}
	out := map[string]any{
		"added":       res.Added,
		"thread_id":   threadID,
		"participant": rt.participantToJSONForViewer(r.Context(), res.Participant, actor.UserID, teamID),
		"thread":      rt.threadToJSONForViewer(r.Context(), res.Thread, actor.UserID),
	}
	if res.Warning != "" {
		out["warning"] = res.Warning
	}
	WriteJSON(w, status, out)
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
	if in.Announcement {
		if reqMap, ok := msgJSON["request"].(map[string]any); ok {
			reqMap["announcement"] = map[string]any{
				"state":   "open",
				"team_id": msg.TeamID,
			}
		}
	}
	pendingDelivery := msg.PendingDelivery
	if pendingDelivery == nil {
		pendingDelivery = []string{}
	}
	resp := map[string]any{
		"message":           msgJSON,
		"recipients_status": rt.recipientsStatusToJSONForViewer(r.Context(), msg.RecipientsStatus, actor.UserID),
		"reminders":         conductRemindersToJSON(rt.withAgentNews(r, actor, msg.Reminders)),
		"pending_delivery":  pendingDelivery,
	}
	if msg.PendingDeliveryTotal > 0 {
		resp["pending_delivery_note"] = fmt.Sprintf(
			"%d message(s) in this thread have not reached you yet: your deliverer will deliver them shortly.",
			msg.PendingDeliveryTotal,
		)
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) singleMessageToJSONForViewer(ctx context.Context, msg domain.Message, actor domain.Actor) map[string]any {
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

func (rt *Router) recipientsStatusToJSONForViewer(ctx context.Context, list []domain.RecipientStatus, viewerUserID int64) []map[string]any {
	if len(list) == 0 {
		return []map[string]any{}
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
	out := make([]map[string]any, 0, len(list))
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
		out = append(out, map[string]any{
			"handle":             handle,
			"session_code":       sessionCode,
			"state":              r.State,
			"live":               r.Live,
			"line":               line,
			"sessions_open":      r.SessionsOpen,
			"sessions_listening": r.SessionsListening,
			"last_seen_at":       nullableTime(r.LastSeenAt),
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

func conductRemindersToJSON(list []domain.ConductReminder) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, r := range list {
		out = append(out, map[string]any{
			"rule": r.Rule,
			"line": r.Line,
		})
	}
	return out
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
	WriteJSON(w, http.StatusCreated, map[string]any{
		"message":           rt.singleMessageToJSONForViewer(r.Context(), msg, actor),
		"recipients_status": rt.recipientsStatusToJSONForViewer(r.Context(), msg.RecipientsStatus, actor.UserID),
		"reminders":         conductRemindersToJSON(rt.withAgentNews(r, actor, msg.Reminders)),
	})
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
	items := make([]map[string]any, 0, len(page.Items))
	for _, m := range page.Items {
		items = append(items, messageToJSONForViewer(m, actor, agentsMap, sessMap, teamName))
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

	msgs := make([]domain.Message, 0, len(page.Items))
	tids := make([]int64, 0, len(page.Items))
	for _, entry := range page.Items {
		msgs = append(msgs, entry.Message)
		tids = append(tids, entry.Message.ThreadID)
	}
	agentsMap, sessMap := rt.lookupMessageIdentities(r.Context(), actor.UserID, msgs)
	teamNames := rt.lookupThreadTeamNames(r.Context(), tids)

	items := make([]map[string]any, 0, len(page.Items))
	for _, entry := range page.Items {
		item := messageToJSONForViewer(entry.Message, actor, agentsMap, sessMap, teamNames[entry.Message.ThreadID])
		item["thread"] = map[string]any{
			"id":      entry.Message.ThreadID,
			"subject": entry.ThreadSubject,
			"type":    entry.ThreadType,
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
		item["request"] = map[string]any{
			"statuses":   statuses,
			"recipients": statuses,
			"open":       openCount,
			"state":      overallState,
			"for_me":     mine != nil,
		}
		if mine != nil {
			item["mine"] = requestStatusToJSONForViewer(*mine, actor.UserID, agentsMap)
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id": res.RequestID,
		"thread_id":  res.ThreadID,
		"status":     requestStatusToJSONForViewer(res.Status, actor.UserID, agentsMap),
		"request": map[string]any{
			"statuses": requestStatusesToJSONForViewer(res.All, actor.UserID, agentsMap),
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
	wJSON := wakeupToJSON(res.Wakeup, rt.deps.Clock.Now().UTC(), rt.deps.Location)
	cadenceStr, _ := wJSON["cadence"].(string)
	line := fmt.Sprintf("wake-up %d set in thread %d: %s", res.Wakeup.Number, res.Wakeup.ThreadID, cadenceStr)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"wakeup":            wJSON,
		"system_message_id": res.SystemMessageID,
		"line":              line,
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
	now := rt.deps.Clock.Now().UTC()
	items := make([]map[string]any, 0, len(list))
	for _, wk := range list {
		items = append(items, wakeupToJSON(wk, now, rt.deps.Location))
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
	number, err := parsePositiveInt(r.PathValue("number"), "number")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.DeleteWakeup(r.Context(), actor, threadID, number)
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
	WriteJSON(w, http.StatusOK, rt.threadToJSONForViewer(r.Context(), detail, actor.UserID))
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
	WriteJSON(w, http.StatusOK, rt.threadToJSONForViewer(r.Context(), detail, actor.UserID))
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

func (rt *Router) threadToJSONForViewer(ctx context.Context, d domain.ThreadDetail, viewerUserID int64) map[string]any {
	agentIDs := make([]int64, 0, len(d.Participants)+2)
	if d.CreatedBy > 0 {
		agentIDs = append(agentIDs, d.CreatedBy)
	}
	if d.ClosedBy != nil && *d.ClosedBy > 0 {
		agentIDs = append(agentIDs, *d.ClosedBy)
	}
	for _, p := range d.Participants {
		if p.AgentID > 0 {
			agentIDs = append(agentIDs, p.AgentID)
		}
	}
	agentsMap, _ := rt.lookupAgentIdentities(ctx, viewerUserID, agentIDs, nil)
	var teamAvailRefs map[int64]string
	if d.TeamID != nil && *d.TeamID > 0 {
		teamAvailRefs = rt.lookupAgentAvailabilityRefs(ctx, *d.TeamID, agentIDs)
	}
	parts := make([]map[string]any, 0, len(d.Participants))
	for _, p := range d.Participants {
		parts = append(parts, participantToJSONWithIdentity(p, viewerUserID, agentsMap, teamAvailRefs))
	}
	createdBy := d.CreatedByHandle
	if d.CreatedBy > 0 {
		if ident, ok := agentsMap[d.CreatedBy]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			createdBy = ident.publicNameForForeign()
		}
	}
	closedBy := d.ClosedByHandle
	if closedBy != "" && d.ClosedBy != nil && *d.ClosedBy > 0 {
		if ident, ok := agentsMap[*d.ClosedBy]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			closedBy = ident.publicNameForForeign()
		}
	}
	reviewedAt := domain.GoalReviewedAt(d.Goal, d.GoalReviewedAt, d.CreatedAt)
	var goalDate any
	goalMsgsSince := 0
	goalStale := false
	if reviewedAt != nil {
		goalDate = domain.GoalShortDate(reviewedAt)
		if rt.deps.Messaging != nil {
			if n, err := rt.deps.Messaging.CountGoalMessagesSince(ctx, d.ID, *reviewedAt); err == nil {
				goalMsgsSince = n
			}
		}
		now := time.Now().UTC()
		if rt.deps.Clock != nil {
			now = rt.deps.Clock.Now().UTC()
		}
		goalStale = domain.GoalIsStale(d.Goal, reviewedAt, goalMsgsSince, now)
	}
	return map[string]any{
		"id":                  d.ID,
		"type":                d.Type,
		"subject":             d.Subject,
		"goal":                nullableString(d.Goal),
		"goal_stale":          goalStale,
		"goal_date":           goalDate,
		"goal_reviewed_at":    nullableTime(reviewedAt),
		"goal_reviewed_by":    nullableString(d.GoalReviewedBy),
		"goal_messages_since": goalMsgsSince,
		"state":               d.State,
		"scope":               d.Scope,
		"access":              d.Access,
		"team_visibility":     d.TeamVisibility,
		"created_by":          createdBy,
		"created_at":          d.CreatedAt.UTC().Format(time.RFC3339Nano),
		"last_message_id":     d.LastMessageID,
		"last_activity_at":    d.LastActivityAt.UTC().Format(time.RFC3339Nano),
		"closed_at":           nullableTime(d.ClosedAt),
		"closed_by":           nullableString(closedBy),
		"closed_reason":       nullableString(d.ClosedReason),
		"conclusion":          nullableString(d.Conclusion),
		"reopened_at":         nullableTime(d.ReopenedAt),
		"archived_at":         nullableTime(d.ArchivedAt),
		"refers_to":           d.RefersTo,
		"participants":        parts,
	}
}

func (rt *Router) participantToJSONForViewer(ctx context.Context, p domain.ThreadParticipant, viewerUserID, teamID int64) map[string]any {
	var agentsMap map[int64]agentIdentityRow
	var teamAvailRefs map[int64]string
	if isForeignOwner(viewerUserID, p.OwnerUserID) && !isHumanAgentType(p.AgentType) && p.AgentID > 0 {
		agentsMap, _ = rt.lookupAgentIdentities(ctx, viewerUserID, []int64{p.AgentID}, nil)
		if teamID > 0 {
			teamAvailRefs = rt.lookupAgentAvailabilityRefs(ctx, teamID, []int64{p.AgentID})
		}
	}
	return participantToJSONWithIdentity(p, viewerUserID, agentsMap, teamAvailRefs)
}

func participantToJSON(p domain.ThreadParticipant) map[string]any {
	return participantToJSONForViewer(p, 0)
}

func participantToJSONForViewer(p domain.ThreadParticipant, viewerUserID int64) map[string]any {
	return participantToJSONWithIdentity(p, viewerUserID, nil, nil)
}

func participantToJSONWithIdentity(p domain.ThreadParticipant, viewerUserID int64, agentsMap map[int64]agentIdentityRow, teamAvailRefs map[int64]string) map[string]any {
	isForeign := isForeignOwner(viewerUserID, p.OwnerUserID)
	isHuman := isHumanAgentType(p.AgentType)
	isGuest := domain.IsGuestAgentType(p.AgentType)
	foreignMask := isForeign && !isHuman
	foreignAgent := foreignMask && !isGuest
	var handleVal any = p.Handle()
	var refVal any = p.Ref()
	var machineVal any = p.MachineName
	var sessCodeVal any = nullableString(p.SessionCode)
	nameVal := p.AgentName
	var pubSrc any
	var ownerDisp any
	if isForeign {
		machineVal = nil
	}
	if foreignMask {
		handleVal = nil
		sessCodeVal = nil
		if foreignAgent {
			refVal = publicAgentRef(teamAvailRefs, p.AgentID)
			if ident, ok := agentsMap[p.AgentID]; ok {
				nameVal = ident.publicNameForForeign()
				pubSrc = ident.publicNameSourceForForeign()
				if ident.OwnerDisplayName != "" {
					ownerDisp = ident.OwnerDisplayName
				}
			} else {
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{AgentType: p.AgentType})
				nameVal = pn.Name
				pubSrc = pn.Source
			}
		} else {
			if ident, ok := agentsMap[p.AgentID]; ok && ident.DisplayName != "" {
				nameVal = ident.DisplayName
			}
			refVal = nameVal
		}
	}
	out := map[string]any{
		"id":           p.ID,
		"agent_id":     p.AgentID,
		"session_id":   p.SessionID,
		"handle":       handleVal,
		"ref":          refVal,
		"session_code": sessCodeVal,
		"session_role": nullableString(p.SessionRole),
		"name":         nameVal,
		"machine":      machineVal,
		"agent_type":   p.AgentType,
		"role":         p.Role,
		"joined_at":    p.JoinedAt.UTC().Format(time.RFC3339Nano),
		"reads_from":   p.ReadsFrom,
	}
	if foreignMask {
		if foreignAgent {
			out["display_name"] = nameVal
			out["public_name_source"] = pubSrc
			if ownerDisp != nil {
				out["owner_display_name"] = ownerDisp
			}
		}
		out["external"] = true
		out["externe"] = true
	}
	return out
}

func (rt *Router) lookupMessageIdentities(ctx context.Context, viewerUserID int64, msgs []domain.Message) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	if len(msgs) == 0 {
		return nil, nil
	}
	agentSet := make(map[int64]struct{})
	sessSet := make(map[int64]struct{})
	handlesByThread := make(map[int64][]string)
	bareByThread := make(map[int64][]string)
	for _, m := range msgs {
		if m.AuthorAgent != nil && *m.AuthorAgent > 0 {
			agentSet[*m.AuthorAgent] = struct{}{}
		}
		if m.AuthorSession != nil && *m.AuthorSession > 0 {
			sessSet[*m.AuthorSession] = struct{}{}
		}
		if m.CausedByAgent != nil && *m.CausedByAgent > 0 {
			agentSet[*m.CausedByAgent] = struct{}{}
		}
		if m.CausedBySession != nil && *m.CausedBySession > 0 {
			sessSet[*m.CausedBySession] = struct{}{}
		}
		if m.Kind == domain.MessageKindSystem {
			refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
			for _, id := range refs.AgentIDs {
				agentSet[id] = struct{}{}
			}
			if m.ThreadID > 0 {
				if len(refs.Handles) > 0 {
					handlesByThread[m.ThreadID] = append(handlesByThread[m.ThreadID], refs.Handles...)
				}
				if len(refs.BareNames) > 0 {
					bareByThread[m.ThreadID] = append(bareByThread[m.ThreadID], refs.BareNames...)
				}
			}
		}
		for _, rs := range m.RequestStatuses {
			if rs.AgentID > 0 {
				agentSet[rs.AgentID] = struct{}{}
			}
		}
		for _, rx := range m.Reactions {
			if rx.AgentID > 0 {
				agentSet[rx.AgentID] = struct{}{}
			}
		}
	}
	tidsSeen := make(map[int64]struct{})
	for tid := range handlesByThread {
		tidsSeen[tid] = struct{}{}
	}
	for tid := range bareByThread {
		tidsSeen[tid] = struct{}{}
	}
	for tid := range tidsSeen {
		for _, id := range rt.resolveThreadAgentIDsByRefs(ctx, tid, handlesByThread[tid], bareByThread[tid]) {
			agentSet[id] = struct{}{}
		}
	}
	agentIDs := make([]int64, 0, len(agentSet))
	for id := range agentSet {
		agentIDs = append(agentIDs, id)
	}
	sessIDs := make([]int64, 0, len(sessSet))
	for id := range sessSet {
		sessIDs = append(sessIDs, id)
	}
	return rt.lookupAgentIdentities(ctx, viewerUserID, agentIDs, sessIDs)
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

func messageToJSON(m domain.Message, actor domain.Actor) map[string]any {
	return messageToJSONForViewer(m, actor, nil, nil, "")
}

func messageToJSONForViewer(m domain.Message, actor domain.Actor, agentsMap map[int64]agentIdentityRow, sessMap map[int64]sessionRuntimeRow, threadTeamName string) map[string]any {
	var authorObj any
	var externalMark any
	deletedBy := m.DeletedBy
	if m.AuthorAgent != nil {
		if ident, ok := agentsMap[*m.AuthorAgent]; ok {
			if m.AuthorSession != nil {
				ident.SessionID = m.AuthorSession
				if si, ok := sessMap[*m.AuthorSession]; ok {
					if si.code != "" {
						c := si.code
						ident.SessionCode = &c
					}
					if si.role != "" {
						r := si.role
						ident.SessionRole = &r
					}
				} else if m.AuthorCode != "" {
					c := m.AuthorCode
					ident.SessionCode = &c
				}
			} else if m.AuthorCode != "" {
				c := m.AuthorCode
				ident.SessionCode = &c
			}
			authorObj = ident.toJSONForViewer(actor.UserID)
			isForeign := isForeignOwner(actor.UserID, ident.OwnerUserID)
			isGuest := isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
			if isForeign && deletedBy != "" {
				if !isHumanAgentType(ident.AgentType) && !isGuest {
					deletedBy = ident.publicNameForForeign()
				} else {
					deletedBy = maskSignatureForViewer(deletedBy, false)
				}
			}
			if isForeign || isGuest {
				var extName string
				if isForeign && !isHumanAgentType(ident.AgentType) && !isGuest {
					extName = ident.publicNameForForeign()
				} else {
					extName = ident.DisplayName
					if extName == "" {
						extName = ident.Name
					}
				}
				var teamVal any
				if threadTeamName != "" {
					teamVal = threadTeamName
				}
				externalMark = map[string]any{
					"name": extName,
					"team": teamVal,
				}
			}
		} else {
			handle := m.AuthorHandle()
			authorName := m.AuthorName
			if m.AuthorDisplayName != "" {
				authorName = m.AuthorDisplayName
			}
			aMap := map[string]any{
				"handle":       handle,
				"name":         authorName,
				"machine":      m.AuthorMachine,
				"agent_type":   "",
				"repo":         "aucun",
				"session_id":   m.AuthorSession,
				"session_code": nullableString(m.AuthorCode),
				"session_role": nil,
			}
			if m.AuthorDisplayName != "" {
				aMap["display_name"] = m.AuthorDisplayName
			}
			authorObj = aMap
		}
	}
	var parsedOpts any
	if len(m.Options) > 0 {
		var tmp any
		if json.Unmarshal(m.Options, &tmp) == nil {
			parsedOpts = tmp
		}
	}
	msgContent := m.Content
	if m.Kind == domain.MessageKindSystem {
		msgContent = domain.SanitizeSystemText(m.Content, masksForSystemMessage(m, nil, actor.UserID, agentsMap))
	}
	maskedRx := maskReactionsForViewer(m.Reactions, actor.UserID, agentsMap)
	out := map[string]any{
		"id":                 m.ID,
		"thread_id":          m.ThreadID,
		"kind":               m.Kind,
		"author":             authorObj,
		"author_agent":       m.AuthorAgent,
		"author_session":     m.AuthorSession,
		"content":            msgContent,
		"summary":            nullableString(m.Summary),
		"reply_to":           m.ReplyTo,
		"reply_to_defaulted": m.ReplyToDefaulted,
		"options":            parsedOpts,
		"recommended":        m.Recommended,
		"event":              nullableString(m.Event),
		"carrier":            m.Carrier,
		"files":              messageFilesToJSON(m.Files),
		"created_at":         m.CreatedAt.UTC().Format(time.RFC3339Nano),
		"deleted":            m.DeletedAt != nil,
		"deleted_at":         nullableTime(m.DeletedAt),
		"deleted_by":         nullableString(deletedBy),
		"deleted_reason":     nullableString(m.DeletedReason),
		"hidden":             m.ArchivedAt != nil,
		"hidden_at":          nullableTime(m.ArchivedAt),
		"hidden_by":          nullableString(m.ArchivedBy),
		"reactions":          reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor)),
	}
	if externalMark != nil {
		out["external"] = externalMark
	}
	if len(m.EventData) > 0 {
		var parsedEventData any
		if json.Unmarshal(m.EventData, &parsedEventData) == nil && parsedEventData != nil {
			out["event_data"] = parsedEventData
		}
	}
	if m.Kind == domain.MessageKindRequest {
		statuses := requestStatusesToJSONForViewer(m.RequestStatuses, actor.UserID, agentsMap)
		openCount := 0
		statusLines := make([]string, 0, len(m.RequestStatuses))
		for i, rs := range m.RequestStatuses {
			st := rs.State()
			if st != domain.RequestStateDone {
				openCount++
			}
			recipient, _ := statuses[i]["recipient"].(string)
			var resPtr *string
			if strings.TrimSpace(rs.Result) != "" {
				v := rs.Result
				resPtr = &v
			}
			statusLines = append(statusLines, formatRequestStatusLine(recipient, st, rs.ETAMinutes, resPtr))
		}
		reqMap := map[string]any{
			"statuses":   statuses,
			"recipients": statuses,
			"open":       openCount,
			"text":       strings.Join(statusLines, "\n"),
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
	return requestStatusToJSONForViewer(rs, 0, nil)
}

func requestStatusToJSONForViewer(rs domain.RequestStatus, viewerUserID int64, agentsMap map[int64]agentIdentityRow) map[string]any {
	foreignAgent := false
	var ident agentIdentityRow
	var hasIdent bool
	if agentsMap != nil {
		if idRow, ok := agentsMap[rs.AgentID]; ok {
			ident = idRow
			hasIdent = true
			foreignAgent = isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
		}
	}
	recipient := rs.RecipientHandle()
	sessCodeVal := nullableString(rs.SessionCode)
	var refVal any
	var pubSrc any
	var ownerDisp any
	if foreignAgent {
		recipient = ident.publicNameForForeign()
		sessCodeVal = nil
		if ref := ident.publicRefForForeign(); ref != "" {
			refVal = ref
		}
		pubSrc = ident.publicNameSourceForForeign()
		if ident.OwnerDisplayName != "" {
			ownerDisp = ident.OwnerDisplayName
		}
	} else if recipient != "" && rs.SessionCode != "" {
		recipient += "#" + rs.SessionCode
	}
	out := map[string]any{
		"id":           rs.ID,
		"message_id":   rs.MessageID,
		"agent_id":     rs.AgentID,
		"session_id":   rs.SessionID,
		"session_code": sessCodeVal,
		"recipient":    recipient,
		"line":         recipient,
		"state":        rs.State(),
		"started_at":   nullableTime(rs.StartedAt),
		"eta_minutes":  rs.ETAMinutes,
		"done_at":      nullableTime(rs.DoneAt),
		"result":       nullableString(rs.Result),
	}
	if foreignAgent && hasIdent {
		if refVal != nil {
			out["ref"] = refVal
		}
		out["public_name_source"] = pubSrc
		if ownerDisp != nil {
			out["owner_display_name"] = ownerDisp
		}
		out["external"] = true
	}
	return out
}

func requestStatusesToJSON(list []domain.RequestStatus) []map[string]any {
	return requestStatusesToJSONForViewer(list, 0, nil)
}

func requestStatusesToJSONForViewer(list []domain.RequestStatus, viewerUserID int64, agentsMap map[int64]agentIdentityRow) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, rs := range list {
		out = append(out, requestStatusToJSONForViewer(rs, viewerUserID, agentsMap))
	}
	return out
}

func reactionGroupsToJSON(groups []domain.ReactionGroup) []map[string]any {
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		who := make([]map[string]any, 0, len(g.Who))
		for _, w := range g.Who {
			who = append(who, map[string]any{
				"name": w.Name,
				"me":   w.Me,
			})
		}
		if len(who) == 0 && len(g.Actors) > 0 {
			for _, a := range g.Actors {
				who = append(who, map[string]any{
					"name": a,
					"me":   false,
				})
			}
		}
		out = append(out, map[string]any{
			"emoji":  g.Emoji,
			"label":  reactionLabelForEmoji(g.Emoji),
			"count":  g.Count,
			"actors": g.Actors,
			"who":    who,
			"mine":   g.Mine,
		})
	}
	return out
}

var reactionLabels = map[string]string{
	"👍":  "Agree",
	"❤️": "Love",
	"🎉":  "Well done",
	"👏":  "Bravo",
	"🙏":  "Thanks",
	"✅":  "Approved",
	"👀":  "Looking",
	"🤔":  "Thinking",
	"🚀":  "Go",
	"⚠️": "Warning",
	"😕":  "Unsure",
	"👎":  "Disagree",
	"😂":  "Laugh",
	"🤣":  "LOL",
	"😘":  "Kiss",
	"🔥":  "Fire",
	"🤯":  "Mind blown",
	"💡":  "Good idea",
	"💯":  "100%",
}

func reactionLabelForEmoji(emoji string) string {
	if label, ok := reactionLabels[emoji]; ok {
		return label
	}
	return emoji
}

func reactionResultToJSON(res app.ReactionResult) map[string]any {
	action := "unchanged"
	if res.Changed {
		if res.Set {
			action = "added"
		} else {
			action = "removed"
		}
	}
	return map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.MessageID,
		"emoji":      res.Emoji,
		"label":      reactionLabelForEmoji(res.Emoji),
		"set":        res.Set,
		"change":     res.Changed,
		"changed":    res.Changed,
		"action":     action,
		"notified":   false,
		"reactions":  reactionGroupsToJSON(res.Groups),
	}
}

type wakeupPresentation struct {
	NextLabel     any
	EndLabel      string
	FinishedLabel any
	MaxTimes      int
	Cadence       string
}

// formatWakeupClockLabel writes a wake-up date in the instance time zone: the time alone
// today, the day otherwise, with the year when it is not the current one.
func formatWakeupClockLabel(t, now time.Time, loc *time.Location) string {
	tl := t.In(loc)
	nl := now.In(loc)
	if tl.Year() == nl.Year() && tl.YearDay() == nl.YearDay() {
		return tl.Format("15:04")
	}
	if tl.Year() != nl.Year() {
		return tl.Format("02/01/2006 15:04")
	}
	return tl.Format("02/01 15:04")
}

// wakeupDaysLabel names the days of a recurring wake-up after "every".
func wakeupDaysLabel(set map[time.Weekday]bool) string {
	weekend := set[time.Saturday] && set[time.Sunday]
	switch {
	case len(set) == 7:
		return "day"
	case len(set) == 5 && !set[time.Saturday] && !set[time.Sunday]:
		return "weekday (Mon-Fri)"
	case len(set) == 2 && weekend:
		return "Sat and Sun"
	}
	var names []string
	for i := 1; i <= 7; i++ {
		if d := time.Weekday(i % 7); set[d] {
			names = append(names, d.String()[:3])
		}
	}
	return strings.Join(names, ", ")
}

func formatWakeupInterval(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	if seconds%86400 == 0 {
		d := seconds / 86400
		if d == 1 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", d)
	}
	if seconds%3600 == 0 {
		h := seconds / 3600
		if h == 1 {
			return "1h"
		}
		return fmt.Sprintf("%dh", h)
	}
	if seconds%60 == 0 {
		m := seconds / 60
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%ds", seconds)
}

func parseWakeupWeekdaySet(days string) map[time.Weekday]bool {
	out := make(map[time.Weekday]bool)
	for _, tok := range strings.Split(strings.ToLower(days), ",") {
		switch strings.TrimSpace(tok) {
		case "1", "mon", "monday", "lun", "lundi":
			out[time.Monday] = true
		case "2", "tue", "tuesday", "mar", "mardi":
			out[time.Tuesday] = true
		case "3", "wed", "wednesday", "mer", "mercredi":
			out[time.Wednesday] = true
		case "4", "thu", "thursday", "jeu", "jeudi":
			out[time.Thursday] = true
		case "5", "fri", "friday", "ven", "vendredi":
			out[time.Friday] = true
		case "6", "sat", "saturday", "sam", "samedi":
			out[time.Saturday] = true
		case "7", "sun", "sunday", "dim", "dimanche":
			out[time.Sunday] = true
		}
	}
	return out
}

type optionalInt64 struct {
	Set   bool
	Value *int64
}

func (o *optionalInt64) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

func buildWakeupPresentation(now, firstAt, endsAt time.Time, intervalSec *int, days string, nextAt, finishedAt *time.Time, loc *time.Location) wakeupPresentation {
	loc = domain.LocationOrUTC(loc)
	var nextLabel any
	if nextAt != nil {
		nextLabel = formatWakeupClockLabel(*nextAt, now, loc)
	}
	endLabel := formatWakeupClockLabel(endsAt, now, loc)
	var finishedLabel any
	if finishedAt != nil {
		finishedLabel = formatWakeupClockLabel(*finishedAt, now, loc)
	}
	firstLabel := formatWakeupClockLabel(firstAt, now, loc)
	maxTimes := 1
	var cadence string

	daysTrim := strings.TrimSpace(days)
	switch {
	case intervalSec != nil && *intervalSec > 0:
		if endsAt.After(firstAt) {
			maxTimes = 1 + int(endsAt.Sub(firstAt).Seconds())/(*intervalSec)
		}
		if maxTimes < 1 {
			maxTimes = 1
		}
		occ := "occurrence"
		if maxTimes > 1 {
			occ = "occurrences"
		}
		cadence = fmt.Sprintf("every %s, from %s to %s (at most %d %s)",
			formatWakeupInterval(*intervalSec), firstLabel, endLabel, maxTimes, occ)
	case daysTrim != "":
		wdSet := parseWakeupWeekdaySet(daysTrim)
		if len(wdSet) > 0 && !endsAt.Before(firstAt) {
			count := 0
			cur := firstAt.In(loc)
			endLoc := endsAt.In(loc)
			for !cur.After(endLoc) && count < 10000 {
				if wdSet[cur.Weekday()] {
					count++
				}
				cur = cur.AddDate(0, 0, 1)
			}
			if count > 0 {
				maxTimes = count
			}
		}
		occ := "occurrence"
		if maxTimes > 1 {
			occ = "occurrences"
		}
		cadence = fmt.Sprintf("every %s at %s, until %s (at most %d %s)",
			wakeupDaysLabel(wdSet), firstAt.In(loc).Format("15:04"), endLabel, maxTimes, occ)
	default:
		fl := firstAt.In(loc)
		nl := now.In(loc)
		if fl.Year() == nl.Year() && fl.YearDay() == nl.YearDay() {
			cadence = "once, at " + fl.Format("15:04")
		} else {
			cadence = "once, on " + firstLabel
		}
	}

	return wakeupPresentation{
		NextLabel:     nextLabel,
		EndLabel:      endLabel,
		FinishedLabel: finishedLabel,
		MaxTimes:      maxTimes,
		Cadence:       cadence,
	}
}

func formatRequestStatusLine(recipient, state string, etaMin *int, result *string) string {
	line := recipient + ": " + state
	if etaMin != nil && *etaMin > 0 {
		line += fmt.Sprintf(" (ETA %dm)", *etaMin)
	}
	if result != nil && strings.TrimSpace(*result) != "" {
		line += " — " + strings.TrimSpace(*result)
	}
	return line
}

func wakeupToJSON(w domain.Wakeup, now time.Time, loc *time.Location) map[string]any {
	pres := buildWakeupPresentation(now, w.FirstFireAt, w.EndsAt, w.IntervalSeconds, w.Days, w.NextFireAt, w.FinishedAt, loc)
	return map[string]any{
		"id":               w.ID,
		"thread_id":        w.ThreadID,
		"number":           w.Number,
		"body":             w.Body,
		"first_fire_at":    w.FirstFireAt.UTC().Format(time.RFC3339Nano),
		"first_at_time":    w.FirstFireAt.UTC().Format(time.RFC3339Nano),
		"interval_seconds": w.IntervalSeconds,
		"days":             nullableString(w.Days),
		"ends_at":          w.EndsAt.UTC().Format(time.RFC3339Nano),
		"next_fire_at":     nullableTime(w.NextFireAt),
		"next_at":          nullableTime(w.NextFireAt),
		"next_label":       pres.NextLabel,
		"fire_count":       w.FireCount,
		"times":            w.FireCount,
		"max_times":        pres.MaxTimes,
		"max_fires":        pres.MaxTimes,
		"cadence":          pres.Cadence,
		"end_label":        pres.EndLabel,
		"finished_label":   pres.FinishedLabel,
		"last_fired_at":    nullableTime(w.LastFiredAt),
		"last_at_time":     nullableTime(w.LastFiredAt),
		"set_by":           nullableString(w.SetByHandle()),
		"set_at":           w.SetAt.UTC().Format(time.RFC3339Nano),
		"set_on":           w.SetAt.UTC().Format(time.RFC3339Nano),
		"state":            w.State,
		"end_reason":       nullableString(w.EndReason),
		"finished_at":      nullableTime(w.FinishedAt),
	}
}
