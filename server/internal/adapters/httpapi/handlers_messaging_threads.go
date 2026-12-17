package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) handleJoinThread(w http.ResponseWriter, r *http.Request) {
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
	res, err := rt.deps.Messaging.JoinThread(r.Context(), actor, threadID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, joinThreadPayload{
		OK:          true,
		ThreadID:    threadID,
		Added:       res.Added,
		Participant: rt.participantToJSONForViewer(r.Context(), res.Participant, actor.UserID, 0),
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
	WriteJSON(w, http.StatusOK, leaveThreadPayload{
		ThreadID:        res.ThreadID,
		Removed:         res.RemovedHandle,
		Reason:          nullableString(res.Reason),
		SystemMessageID: res.SystemMessageID,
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
	WriteJSON(w, http.StatusOK, removeParticipantPayload{
		ThreadID:        res.ThreadID,
		Removed:         removedVal,
		SystemMessageID: res.SystemMessageID,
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
	WriteJSON(w, http.StatusOK, takeAnnouncementPayload{
		RequestID:       res.MessageID,
		ThreadID:        res.ThreadID,
		LiaisonThreadID: res.LiaisonThreadID,
		Announcement: announcementTakenJSON{
			State:     "taken",
			TakenBy:   res.AgentHandle,
			TakenAt:   res.TakenAt.UTC().Format(time.RFC3339Nano),
			Team:      announcementTeamJSON{ID: res.TeamID, Name: res.TeamName},
			SessionID: res.SessionID,
			Mine:      true,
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
	WriteJSON(w, http.StatusOK, releaseAnnouncementPayload{
		RequestID: res.MessageID,
		ThreadID:  res.ThreadID,
		Announcement: announcementReleasedJSON{
			State:      "open",
			ReleasedAt: nullableTime(res.ReleasedAt),
			Team:       announcementTeamJSON{ID: res.TeamID, Name: res.TeamName},
			Mine:       false,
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
		resp.Hint = &hint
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
		page, contexts, total, err = rt.listThreadsForContext(r.Context(), actor, in, contextMode, afterID, beforeID)
	}
	timer.mark("list_threads")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := rt.buildThreadListItemsJSON(r.Context(), actor, page.Items, contexts)
	timer.mark("build_items")
	WriteJSON(w, http.StatusOK, listThreadsPayload{
		Items:      items,
		Total:      total,
		HasMore:    page.HasMore,
		NextCursor: nullableString(page.NextCursor),
		Thresholds: threadThresholdsJSON{
			ThreadActiveMin: 10,
			ThreadIdleMin:   60,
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

func (rt *Router) listThreadsForContext(ctx context.Context, actor domain.Actor, in app.ListThreadsInput, contextMode string, afterID, beforeID int64) (app.ThreadPage, map[int64]threadContext, any, error) {
	var known map[int64]threadContext
	var total any
	if afterID == 0 && beforeID == 0 {
		ids, err := rt.deps.Messaging.ListThreadIDs(ctx, actor, in)
		if err != nil {
			return app.ThreadPage{}, nil, nil, err
		}
		known = rt.loadThreadContexts(ctx, actor.UserID, ids)
		visible := 0
		for _, id := range ids {
			if domain.SpaceSetVisible(known[id].spaces, contextMode) {
				visible++
			}
		}
		total = visible
	}
	page, contexts, err := rt.listThreadsInContext(ctx, actor, in, contextMode, known)
	if err != nil {
		return app.ThreadPage{}, nil, nil, err
	}
	return page, contexts, total, nil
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
		targetDisplay, pubSrc := rt.invitePendingDisplay(r.Context(), actor, res.PendingInvite)
		WriteJSON(w, http.StatusAccepted, invitePendingPayload{
			Pending:           true,
			PendingInvitation: true,
			Status:            "pending_owner_approval",
			InviteID:          res.PendingInvite.ID,
			ThreadID:          threadID,
			Participant: pendingParticipantJSON{
				Name:             targetDisplay,
				PublicNameSource: pubSrc,
			},
			Message: fmt.Sprintf("Pending owner approval from %s for %s.", res.PendingInvite.OwnerName, targetDisplay),
		})
		return
	}
	if res.Offline {
		WriteJSON(w, http.StatusAccepted, inviteOfflinePayload{
			Added:             false,
			PendingInvitation: true,
			Status:            "waiting_for_session",
			InvitationID:      res.OfflineInvitationID,
			ThreadID:          threadID,
			ExpiresAt:         res.OfflineExpiresAt.UTC().Format(time.RFC3339),
			Warning:           rt.inviteOfflineWarning(r.Context(), actor, res),
			Thread:            rt.threadToJSONForViewer(r.Context(), res.Thread, actor.UserID),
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
	out := inviteAddedPayload{
		Added:       res.Added,
		ThreadID:    threadID,
		Participant: rt.participantToJSONForViewer(r.Context(), res.Participant, actor.UserID, teamID),
		Thread:      rt.threadToJSONForViewer(r.Context(), res.Thread, actor.UserID),
	}
	if res.Warning != "" {
		out.Warning = res.Warning
	}
	WriteJSON(w, status, out)
}

func (rt *Router) invitePendingDisplay(ctx context.Context, actor domain.Actor, invite *domain.PendingAgentInvite) (string, *string) {
	targetDisplay := invite.TargetAgentName
	var pubSrc *string
	if isForeignOwner(actor.UserID, invite.OwnerUserID) {
		if pubNames := rt.resolvePublicAgentNames(ctx, []int64{invite.TargetAgentID}, nil); len(pubNames) > 0 {
			if pn, ok := pubNames[invite.TargetAgentID]; ok {
				targetDisplay = pn.Name
				src := pn.Source
				pubSrc = &src
			}
		}
		if pubSrc == nil {
			pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
				OwnerDisplayName: invite.OwnerName,
			})
			targetDisplay = pn.Name
			src := pn.Source
			pubSrc = &src
		}
	}
	return targetDisplay, pubSrc
}

func (rt *Router) inviteOfflineWarning(ctx context.Context, actor domain.Actor, res app.InviteParticipantResult) string {
	warning := res.Warning
	if res.OfflineTargetAgentID > 0 && res.OfflineTargetHandle != "" {
		maskedTarget := rt.maskAgentHandleForViewer(ctx, actor.UserID, res.OfflineTargetAgentID, res.OfflineTargetHandle)
		if maskedTarget != res.OfflineTargetHandle {
			warning = strings.ReplaceAll(warning, res.OfflineTargetHandle, maskedTarget)
		}
	}
	return warning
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
