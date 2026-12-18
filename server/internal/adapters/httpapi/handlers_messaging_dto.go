package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

func (rt *Router) threadToJSONForViewer(ctx context.Context, d domain.ThreadDetail, viewerUserID int64) threadJSON {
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
	parts := make([]participantJSON, 0, len(d.Participants))
	for _, p := range d.Participants {
		parts = append(parts, participantToJSONWithIdentity(p, viewerUserID, agentsMap, teamAvailRefs))
	}
	createdBy := foreignHandleName(agentsMap, viewerUserID, d.CreatedBy, d.CreatedByHandle)
	closedBy := d.ClosedByHandle
	if closedBy != "" && d.ClosedBy != nil {
		closedBy = foreignHandleName(agentsMap, viewerUserID, *d.ClosedBy, closedBy)
	}
	reviewedAt := domain.GoalReviewedAt(d.Goal, d.GoalReviewedAt, d.CreatedAt)
	goalDate, goalMsgsSince, goalStale := rt.threadGoalReviewFields(ctx, d, reviewedAt)
	return threadJSON{
		ID:                d.ID,
		Type:              d.Type,
		Subject:           d.Subject,
		Goal:              nullableString(d.Goal),
		GoalStale:         goalStale,
		GoalDate:          goalDate,
		GoalReviewedAt:    nullableTime(reviewedAt),
		GoalReviewedBy:    nullableString(d.GoalReviewedBy),
		GoalMessagesSince: goalMsgsSince,
		State:             d.State,
		Scope:             d.Scope,
		Access:            d.Access,
		TeamVisibility:    d.TeamVisibility,
		CreatedBy:         createdBy,
		CreatedAt:         d.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastMessageID:     d.LastMessageID,
		LastActivityAt:    d.LastActivityAt.UTC().Format(time.RFC3339Nano),
		ClosedAt:          nullableTime(d.ClosedAt),
		ClosedBy:          nullableString(closedBy),
		ClosedReason:      nullableString(d.ClosedReason),
		Conclusion:        nullableString(d.Conclusion),
		ReopenedAt:        nullableTime(d.ReopenedAt),
		ArchivedAt:        nullableTime(d.ArchivedAt),
		RefersTo:          d.RefersTo,
		Participants:      parts,
	}
}

func foreignHandleName(agentsMap map[int64]agentIdentityRow, viewerUserID, agentID int64, handle string) string {
	if agentID <= 0 {
		return handle
	}
	if ident, ok := agentsMap[agentID]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
		return ident.publicNameForForeign()
	}
	return handle
}

func (rt *Router) threadGoalReviewFields(ctx context.Context, d domain.ThreadDetail, reviewedAt *time.Time) (any, int, bool) {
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
	return goalDate, goalMsgsSince, goalStale
}

func (rt *Router) participantToJSONForViewer(ctx context.Context, p domain.ThreadParticipant, viewerUserID, teamID int64) participantJSON {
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

func participantToJSON(p domain.ThreadParticipant) participantJSON {
	return participantToJSONForViewer(p, 0)
}

func participantToJSONForViewer(p domain.ThreadParticipant, viewerUserID int64) participantJSON {
	return participantToJSONWithIdentity(p, viewerUserID, nil, nil)
}

func participantToJSONWithIdentity(p domain.ThreadParticipant, viewerUserID int64, agentsMap map[int64]agentIdentityRow, teamAvailRefs map[int64]string) participantJSON {
	isForeign := isForeignOwner(viewerUserID, p.OwnerUserID)
	isHuman := isHumanAgentType(p.AgentType)
	isGuest := domain.IsGuestAgentType(p.AgentType)
	foreignMask := isForeign && !isHuman
	foreignAgent := foreignMask && !isGuest
	var handleVal any = p.Handle()
	var refVal any = p.Ref()
	var machineVal any = p.MachineName
	sessCodeVal := nullableString(p.SessionCode)
	nameVal := p.AgentName
	var pubSrc string
	var ownerDisp *string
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
					v := ident.OwnerDisplayName
					ownerDisp = &v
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
	out := participantJSON{
		ID:          p.ID,
		AgentID:     p.AgentID,
		SessionID:   p.SessionID,
		Handle:      handleVal,
		Ref:         refVal,
		SessionCode: sessCodeVal,
		SessionRole: nullableString(p.SessionRole),
		Name:        nameVal,
		Machine:     machineVal,
		AgentType:   p.AgentType,
		Role:        p.Role,
		JoinedAt:    p.JoinedAt.UTC().Format(time.RFC3339Nano),
		ReadsFrom:   p.ReadsFrom,
	}
	if foreignMask {
		if foreignAgent {
			dn := nameVal
			out.DisplayName = &dn
			src := pubSrc
			out.PublicNameSource = &src
			out.OwnerDisplayName = ownerDisp
		}
		ext := true
		out.External = &ext
		out.Externe = &ext
	}
	return out
}

func wakeupToJSON(w domain.Wakeup, now time.Time, loc *time.Location) wakeupJSON {
	pres := buildWakeupPresentation(now, w.FirstFireAt, w.EndsAt, w.IntervalSeconds, w.Days, w.NextFireAt, w.FinishedAt, loc)
	return wakeupJSON{
		ID:              w.ID,
		ThreadID:        w.ThreadID,
		Number:          w.Number,
		Body:            w.Body,
		FirstFireAt:     w.FirstFireAt.UTC().Format(time.RFC3339Nano),
		FirstAtTime:     w.FirstFireAt.UTC().Format(time.RFC3339Nano),
		IntervalSeconds: w.IntervalSeconds,
		Days:            nullableString(w.Days),
		EndsAt:          w.EndsAt.UTC().Format(time.RFC3339Nano),
		NextFireAt:      nullableTime(w.NextFireAt),
		NextAt:          nullableTime(w.NextFireAt),
		NextLabel:       pres.NextLabel,
		FireCount:       w.FireCount,
		Times:           w.FireCount,
		MaxTimes:        pres.MaxTimes,
		MaxFires:        pres.MaxTimes,
		Cadence:         pres.Cadence,
		EndLabel:        pres.EndLabel,
		FinishedLabel:   pres.FinishedLabel,
		LastFiredAt:     nullableTime(w.LastFiredAt),
		LastAtTime:      nullableTime(w.LastFiredAt),
		SetBy:           nullableString(w.SetByHandle()),
		SetAt:           w.SetAt.UTC().Format(time.RFC3339Nano),
		SetOn:           w.SetAt.UTC().Format(time.RFC3339Nano),
		State:           w.State,
		EndReason:       nullableString(w.EndReason),
		FinishedAt:      nullableTime(w.FinishedAt),
	}
}

// JSON DTOs for messaging payloads. Presence semantics mirror the previous
// untyped payloads exactly: always-written keys stay written (null when
// unset); conditional keys use pointers or omitempty only where the previous
// code omitted them in some branches.

type threadJSON struct {
	ID                int64             `json:"id"`
	Type              string            `json:"type"`
	Subject           string            `json:"subject"`
	Goal              any               `json:"goal"`
	GoalStale         bool              `json:"goal_stale"`
	GoalDate          any               `json:"goal_date"`
	GoalReviewedAt    any               `json:"goal_reviewed_at"`
	GoalReviewedBy    any               `json:"goal_reviewed_by"`
	GoalMessagesSince int               `json:"goal_messages_since"`
	State             string            `json:"state"`
	Scope             string            `json:"scope"`
	Access            string            `json:"access"`
	TeamVisibility    string            `json:"team_visibility"`
	CreatedBy         string            `json:"created_by"`
	CreatedAt         string            `json:"created_at"`
	LastMessageID     *int64            `json:"last_message_id"`
	LastActivityAt    string            `json:"last_activity_at"`
	ClosedAt          any               `json:"closed_at"`
	ClosedBy          any               `json:"closed_by"`
	ClosedReason      any               `json:"closed_reason"`
	Conclusion        any               `json:"conclusion"`
	ReopenedAt        any               `json:"reopened_at"`
	ArchivedAt        any               `json:"archived_at"`
	RefersTo          *int64            `json:"refers_to"`
	Participants      []participantJSON `json:"participants"`
	Hint              *string           `json:"hint,omitempty"`
}

type participantJSON struct {
	ID               int64   `json:"id"`
	AgentID          int64   `json:"agent_id"`
	SessionID        *int64  `json:"session_id"`
	Handle           any     `json:"handle"`
	Ref              any     `json:"ref"`
	SessionCode      any     `json:"session_code"`
	SessionRole      any     `json:"session_role"`
	Name             string  `json:"name"`
	Machine          any     `json:"machine"`
	AgentType        string  `json:"agent_type"`
	Role             string  `json:"role"`
	JoinedAt         string  `json:"joined_at"`
	ReadsFrom        int64   `json:"reads_from"`
	DisplayName      *string `json:"display_name,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	OwnerDisplayName *string `json:"owner_display_name,omitempty"`
	External         *bool   `json:"external,omitempty"`
	Externe          *bool   `json:"externe,omitempty"`
}

type messageJSON struct {
	ID               int64               `json:"id"`
	ThreadID         int64               `json:"thread_id"`
	Kind             string              `json:"kind"`
	Author           any                 `json:"author"`
	AuthorAgent      *int64              `json:"author_agent"`
	AuthorSession    *int64              `json:"author_session"`
	Content          string              `json:"content"`
	Summary          any                 `json:"summary"`
	ReplyTo          *int64              `json:"reply_to"`
	ReplyToDefaulted bool                `json:"reply_to_defaulted"`
	Options          any                 `json:"options"`
	Recommended      *int                `json:"recommended"`
	Event            any                 `json:"event"`
	Carrier          bool                `json:"carrier"`
	Files            []messageFileJSON   `json:"files"`
	CreatedAt        string              `json:"created_at"`
	Deleted          bool                `json:"deleted"`
	DeletedAt        any                 `json:"deleted_at"`
	DeletedBy        any                 `json:"deleted_by"`
	DeletedReason    any                 `json:"deleted_reason"`
	Hidden           bool                `json:"hidden"`
	HiddenAt         any                 `json:"hidden_at"`
	HiddenBy         any                 `json:"hidden_by"`
	Reactions        []reactionGroupJSON `json:"reactions"`
	External         *externalMarkJSON   `json:"external,omitempty"`
	EventData        any                 `json:"event_data,omitempty"`
	Request          *messageRequestJSON `json:"request,omitempty"`
}

type messageAuthorFallbackJSON struct {
	Handle      string  `json:"handle"`
	Name        string  `json:"name"`
	Machine     string  `json:"machine"`
	AgentType   string  `json:"agent_type"`
	Repo        string  `json:"repo"`
	SessionID   *int64  `json:"session_id"`
	SessionCode any     `json:"session_code"`
	SessionRole any     `json:"session_role"`
	DisplayName *string `json:"display_name,omitempty"`
}

type externalMarkJSON struct {
	Name string `json:"name"`
	Team any    `json:"team"`
}

type announcementOpenJSON struct {
	State  string `json:"state"`
	TeamID *int64 `json:"team_id"`
}

type messageRequestJSON struct {
	Statuses     []requestStatusJSON   `json:"statuses"`
	Recipients   []requestStatusJSON   `json:"recipients"`
	Open         int                   `json:"open"`
	Text         string                `json:"text"`
	Options      any                   `json:"options,omitempty"`
	Recommended  *int                  `json:"recommended,omitempty"`
	Announcement *announcementOpenJSON `json:"announcement,omitempty"`
}

type messageFileJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Archived    bool   `json:"archived"`
}

type requestStatusJSON struct {
	ID               int64   `json:"id"`
	MessageID        int64   `json:"message_id"`
	AgentID          int64   `json:"agent_id"`
	SessionID        *int64  `json:"session_id"`
	SessionCode      any     `json:"session_code"`
	Recipient        string  `json:"recipient"`
	Line             string  `json:"line"`
	State            string  `json:"state"`
	StartedAt        any     `json:"started_at"`
	ETAMinutes       *int    `json:"eta_minutes"`
	DoneAt           any     `json:"done_at"`
	Result           any     `json:"result"`
	Ref              *string `json:"ref,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	OwnerDisplayName *string `json:"owner_display_name,omitempty"`
	External         *bool   `json:"external,omitempty"`
}

type recipientStatusJSON struct {
	Handle            string  `json:"handle"`
	SessionCode       *string `json:"session_code"`
	State             string  `json:"state"`
	Live              bool    `json:"live"`
	Line              string  `json:"line"`
	SessionsOpen      int     `json:"sessions_open"`
	SessionsListening int     `json:"sessions_listening"`
	LastSeenAt        any     `json:"last_seen_at"`
}

type conductReminderJSON struct {
	Rule string `json:"rule"`
	Line string `json:"line"`
}

type reactionWhoJSON struct {
	Name string `json:"name"`
	Me   bool   `json:"me"`
}

type reactionGroupJSON struct {
	Emoji  string            `json:"emoji"`
	Label  string            `json:"label"`
	Count  int               `json:"count"`
	Actors []string          `json:"actors"`
	Who    []reactionWhoJSON `json:"who"`
	Mine   bool              `json:"mine"`
}

type reactionResultJSON struct {
	ThreadID  int64               `json:"thread_id"`
	MessageID int64               `json:"message_id"`
	Emoji     string              `json:"emoji"`
	Label     string              `json:"label"`
	Set       bool                `json:"set"`
	Change    bool                `json:"change"`
	Changed   bool                `json:"changed"`
	Action    string              `json:"action"`
	Notified  bool                `json:"notified"`
	Reactions []reactionGroupJSON `json:"reactions"`
}

type joinThreadPayload struct {
	OK          bool            `json:"ok"`
	ThreadID    int64           `json:"thread_id"`
	Added       bool            `json:"added"`
	Participant participantJSON `json:"participant"`
}

type leaveThreadPayload struct {
	ThreadID        int64  `json:"thread_id"`
	Removed         string `json:"removed"`
	Reason          any    `json:"reason"`
	SystemMessageID int64  `json:"system_message_id"`
}

type removeParticipantPayload struct {
	ThreadID        int64  `json:"thread_id"`
	Removed         string `json:"removed"`
	SystemMessageID int64  `json:"system_message_id"`
}

type sendBreadcrumbPayload struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Line      string `json:"line"`
	ThreadID  *int64 `json:"thread_id"`
	To        string `json:"to"`
	CreatedAt string `json:"created_at"`
}

type withdrawalJSON struct {
	Reason      string `json:"reason"`
	WithdrawnAt string `json:"withdrawn_at"`
	WithdrawnBy string `json:"withdrawn_by"`
}

type withdrawPayload struct {
	RequestID       int64          `json:"request_id"`
	ThreadID        int64          `json:"thread_id"`
	Withdrawal      withdrawalJSON `json:"withdrawal"`
	SystemMessageID int64          `json:"system_message_id"`
}

type announcementTeamJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type announcementTakenJSON struct {
	State     string               `json:"state"`
	TakenBy   string               `json:"taken_by"`
	TakenAt   string               `json:"taken_at"`
	Team      announcementTeamJSON `json:"team"`
	SessionID *int64               `json:"session_id"`
	Mine      bool                 `json:"mine"`
}

type takeAnnouncementPayload struct {
	RequestID       int64                 `json:"request_id"`
	ThreadID        int64                 `json:"thread_id"`
	LiaisonThreadID *int64                `json:"liaison_thread_id"`
	Announcement    announcementTakenJSON `json:"announcement"`
}

type announcementReleasedJSON struct {
	State      string               `json:"state"`
	ReleasedAt any                  `json:"released_at"`
	Team       announcementTeamJSON `json:"team"`
	Mine       bool                 `json:"mine"`
}

type releaseAnnouncementPayload struct {
	RequestID    int64                    `json:"request_id"`
	ThreadID     int64                    `json:"thread_id"`
	Announcement announcementReleasedJSON `json:"announcement"`
}

type listThreadsPayload struct {
	Items      []threadListItemResponse `json:"items"`
	Total      any                      `json:"total"`
	HasMore    bool                     `json:"has_more"`
	NextCursor any                      `json:"next_cursor"`
	Thresholds threadThresholdsJSON     `json:"thresholds"`
}

type threadThresholdsJSON struct {
	ThreadActiveMin int `json:"thread_active_min"`
	ThreadIdleMin   int `json:"thread_idle_min"`
}

type pendingParticipantJSON struct {
	Name             string  `json:"name"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
}

type invitePendingPayload struct {
	Pending           bool                   `json:"pending"`
	PendingInvitation bool                   `json:"pending_invitation"`
	Status            string                 `json:"status"`
	InviteID          int64                  `json:"invite_id"`
	ThreadID          int64                  `json:"thread_id"`
	Participant       pendingParticipantJSON `json:"participant"`
	Message           string                 `json:"message"`
}

type inviteOfflinePayload struct {
	Added             bool       `json:"added"`
	PendingInvitation bool       `json:"pending_invitation"`
	Status            string     `json:"status"`
	InvitationID      int64      `json:"invitation_id"`
	ThreadID          int64      `json:"thread_id"`
	ExpiresAt         string     `json:"expires_at"`
	Warning           string     `json:"warning"`
	Thread            threadJSON `json:"thread"`
}

type inviteAddedPayload struct {
	Added       bool            `json:"added"`
	ThreadID    int64           `json:"thread_id"`
	Participant participantJSON `json:"participant"`
	Thread      threadJSON      `json:"thread"`
	Warning     string          `json:"warning,omitempty"`
}
