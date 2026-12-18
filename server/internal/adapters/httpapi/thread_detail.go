package httpapi

import (
	"context"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// threadDetailIDs are the agents and sessions a thread refers to: its creator,
// its mandate holder and its participants.
func threadDetailIDs(th domain.ThreadDetail) (agentIDs, sessionIDs []int64) {
	agentIDSet := map[int64]struct{}{}
	sessionIDSet := map[int64]struct{}{}
	if th.CreatedBy > 0 {
		agentIDSet[th.CreatedBy] = struct{}{}
	}
	if th.CreatedSession != nil && *th.CreatedSession > 0 {
		sessionIDSet[*th.CreatedSession] = struct{}{}
	}
	if th.MandateHolder != nil && *th.MandateHolder > 0 {
		agentIDSet[*th.MandateHolder] = struct{}{}
	}
	if th.MandateSession != nil && *th.MandateSession > 0 {
		sessionIDSet[*th.MandateSession] = struct{}{}
	}
	for _, p := range th.Participants {
		if p.AgentID > 0 {
			agentIDSet[p.AgentID] = struct{}{}
		}
		if p.SessionID != nil && *p.SessionID > 0 {
			sessionIDSet[*p.SessionID] = struct{}{}
		}
	}
	return int64Keys(agentIDSet), int64Keys(sessionIDSet)
}

// identityWithSession renders an agent for the viewer with the code and role
// of the session it acts through.
func identityWithSession(viewerUserID int64, ident agentIdentityRow, sessionID *int64, sessMap map[int64]sessionRuntimeRow) *agentIdentityResponse {
	if sessionID != nil {
		ident.SessionID = sessionID
		if si, ok := sessMap[*sessionID]; ok {
			if si.code != "" {
				c := si.code
				ident.SessionCode = &c
			}
			if si.role != "" {
				r := si.role
				ident.SessionRole = &r
			}
		}
	}
	return ident.toJSONForViewer(viewerUserID)
}

// buildThreadDetailJSON renders a thread for the viewer: its participants, guests,
// wakeups, decisions, invitations, goal, mandate and context.
func (rt *Router) buildThreadDetailJSON(ctx context.Context, actor domain.Actor, th domain.ThreadDetail) threadDetailResponse {
	now := rt.deps.Clock.Now().UTC()
	agentIDs, sessionIDs := threadDetailIDs(th)
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessionIDs)
	// One grouped read for the whole thread (#895).
	deliveryStates := rt.loadAnswerReadings(ctx, sessionIDs)
	var teamsMap map[int64]threadTeamMeta
	var teamAvailRefs map[int64]string
	if th.Scope == "team" && th.TeamID != nil && *th.TeamID > 0 {
		teamsMap = rt.lookupThreadTeams(ctx, []int64{*th.TeamID})
		teamAvailRefs = rt.lookupAgentAvailabilityRefs(ctx, *th.TeamID, agentIDs)
		for id, ref := range teamAvailRefs {
			if row, ok := agentsMap[id]; ok {
				row.PublicRef = ref
				agentsMap[id] = row
			}
		}
	}

	var createdByObj *agentIdentityResponse
	if ident, ok := agentsMap[th.CreatedBy]; ok {
		createdByObj = identityWithSession(actor.UserID, ident, th.CreatedSession, sessMap)
	}

	humanAgentID, humanName := rt.loadDetailHuman(ctx, actor.UserID)
	tintSlots, tintColors := rt.loadRepoTints(ctx, actor.UserID)
	guests := rt.loadThreadGuests(ctx, th.ID, now)
	activeWakeups, endedWakeups := rt.loadThreadWakeups(ctx, actor, th.ID, agentsMap)

	sortedParts := sortedThreadParticipants(th.Participants, agentsMap)
	partOwnerIDs := participantOwnerIDs(sortedParts, agentsMap)
	b := &detailParticipantsBuilder{
		actor:                 actor,
		now:                   now,
		th:                    th,
		agentsMap:             agentsMap,
		sessMap:               sessMap,
		deliveryStates:        deliveryStates,
		levelOverridesByOwner: rt.loadUserLevelOverridesByOwners(ctx, partOwnerIDs),
		levelChoicesByOwner:   rt.loadUserLevelModelChoicesByOwners(ctx, partOwnerIDs),
		requestedLevels:       rt.requestedSessionLevels(ctx, sessionIDs),
		hibernatedBySession:   rt.loadHibernatedHandoffs(ctx, sessionIDs),
		teamAvailRefs:         teamAvailRefs,
		tintSlots:             tintSlots,
		humanAgentID:          humanAgentID,
	}
	parts, meParticipant, callerMe, humanPartIDs := b.participants(sortedParts)
	rt.addHumanPresence(ctx, actor.UserID, th.ID, now, parts, humanPartIDs)

	var teamVis *string
	if th.Scope == "team" && th.TeamVisibility != "" {
		teamVis = ptrOf(th.TeamVisibility)
	}
	goal := rt.threadGoalState(ctx, th, now)
	mandateHolderObj := threadMandateHolder(actor.UserID, th, agentsMap, sessMap)
	decisionsList, decisionsTotal := rt.queryThreadDecisions(ctx, th.ID, 50)
	pendingInvites := rt.loadPendingInvites(ctx, actor, th.ID, agentsMap)

	accessEditable := th.State == "open"
	detail := threadDetailResponse{
		Access:             normalizeAccessV3(th.Access),
		AccessEditable:     accessEditable,
		AccessReason:       threadAccessReason(accessEditable),
		ArchivedAt:         nullableTimeStr(th.ArchivedAt),
		ClosedAt:           nullableTimeStr(th.ClosedAt),
		ClosedBy:           nullableStrPtr(threadClosedByForViewer(actor.UserID, th, agentsMap)),
		ClosedByCreator:    threadClosedByCreator(th, agentsMap),
		ClosedReason:       nullableStrPtr(th.ClosedReason),
		Conclusion:         nullableStrPtr(th.Conclusion),
		CreatedAt:          th.CreatedAt.UTC().Format(time.RFC3339Nano),
		CreatedBy:          createdByObj,
		CreatedByMe:        threadCreatedByViewer(actor.UserID, th, agentsMap),
		Decisions:          decisionsList,
		DecisionsTotal:     decisionsTotal,
		EndedWakeups:       endedWakeups,
		Goal:               nullableStrPtr(th.Goal),
		GoalDate:           goal.date,
		GoalMessagesSince:  goal.messagesSince,
		GoalReviewedAt:     nullableTimeStr(goal.reviewedAt),
		GoalReviewedBy:     nullableStrPtr(th.GoalReviewedBy),
		GoalStale:          goal.stale,
		Guests:             guests,
		HumanName:          nullableStrPtr(humanName),
		ID:                 th.ID,
		LastActivityAt:     th.LastActivityAt.UTC().Format(time.RFC3339Nano),
		LastMessageID:      th.LastMessageID,
		Mandate:            threadDetailMandateResponse{Holder: mandateHolderObj, Mode: threadMandateMode(th), Since: nullableTimeStr(th.MandateSince)},
		Me:                 callerMe,
		MeParticipant:      meParticipant,
		Participants:       parts,
		PendingInvitations: pendingInvites,
		PendingInvites:     pendingInvites,
		RefersTo:           th.RefersTo,
		ReopenedAt:         nullableTimeStr(th.ReopenedAt),
		Scope:              th.Scope,
		State:              th.State,
		Subject:            th.Subject,
		Team:               threadTeamJSON(th.Scope, th.TeamID, teamsMap),
		TeamVisibility:     teamVis,
		Tier:               computeThreadTier(th.LastActivityAt, now),
		Tints:              threadTintsResponse{Colors: tintColors, Slots: tintSlots, Takeovers: map[string]struct{}{}},
		Type:               th.Type,
		VisibleTo:          rt.loadThreadVisibleTo(ctx, th),
		Wakeups:            activeWakeups,
	}
	setThreadDetailContext(&detail, rt.loadThreadContexts(ctx, actor.UserID, []int64{th.ID})[th.ID])
	return detail
}

// setThreadDetailContext fills the context fields of a thread: the same five
// keys, with the same non-nil defaults, as threadContextJSON.
func setThreadDetailContext(d *threadDetailResponse, c threadContext) {
	d.Spaces = nonNilStrings(c.spaces.Keys)
	d.AllSpaces = c.spaces.AllSpaces
	d.ContextProjects = nonNilStrings(c.projects)
	d.AwaitsMe = c.awaitsMe
	d.MyWakeup = c.myWakeup
}

// threadCreatedByViewer tells whether the viewer created the thread: they own
// it, or own the agent that created it.
func threadCreatedByViewer(viewerUserID int64, th domain.ThreadDetail, agentsMap map[int64]agentIdentityRow) bool {
	creatorOwnerUserID := agentsMap[th.CreatedBy].OwnerUserID
	return viewerUserID > 0 && ((th.OwnerUserID != nil && *th.OwnerUserID == viewerUserID) ||
		(creatorOwnerUserID > 0 && creatorOwnerUserID == viewerUserID))
}

// threadClosedByCreator tells whether the thread was closed by its creator;
// null while it is open or when either handle is unknown.
func threadClosedByCreator(th domain.ThreadDetail, agentsMap map[int64]agentIdentityRow) *bool {
	if th.State == "open" || th.ClosedByHandle == "" {
		return nil
	}
	creatorHandle := agentsMap[th.CreatedBy].Handle
	if creatorHandle == "" {
		return nil
	}
	return ptrOf(strings.EqualFold(th.ClosedByHandle, creatorHandle))
}

// threadClosedByForViewer is who closed the thread; a foreign agent shows its public name.
func threadClosedByForViewer(viewerUserID int64, th domain.ThreadDetail, agentsMap map[int64]agentIdentityRow) string {
	closedBy := th.ClosedByHandle
	if closedBy != "" && th.ClosedBy != nil {
		if cIdent, ok := agentsMap[*th.ClosedBy]; ok && isForeignOwner(viewerUserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
			closedBy = cIdent.publicNameForForeign()
		}
	}
	return closedBy
}

// threadGoal is the review state of a thread's goal.
type threadGoal struct {
	reviewedAt    *time.Time
	date          *string
	messagesSince int
	stale         bool
}

// threadGoalState reads whether the thread's goal is stale: when it was last
// reviewed and how many messages came since.
func (rt *Router) threadGoalState(ctx context.Context, th domain.ThreadDetail, now time.Time) threadGoal {
	g := threadGoal{reviewedAt: domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt)}
	if g.reviewedAt == nil {
		return g
	}
	g.date = ptrOf(domain.GoalShortDate(g.reviewedAt))
	if rt.deps.Messaging != nil {
		if n, err := rt.deps.Messaging.CountGoalMessagesSince(ctx, th.ID, *g.reviewedAt); err == nil {
			g.messagesSince = n
		}
	}
	g.stale = domain.GoalIsStale(th.Goal, g.reviewedAt, g.messagesSince, now)
	return g
}

// threadMandateMode is the mandate mode of a thread, floating by default.
func threadMandateMode(th domain.ThreadDetail) string {
	if th.MandateMode == "" {
		return "floating"
	}
	return th.MandateMode
}

// threadMandateHolder renders the agent that holds the thread's mandate.
func threadMandateHolder(viewerUserID int64, th domain.ThreadDetail, agentsMap map[int64]agentIdentityRow, sessMap map[int64]sessionRuntimeRow) *agentIdentityResponse {
	if th.MandateHolder == nil || *th.MandateHolder <= 0 {
		return nil
	}
	ident, ok := agentsMap[*th.MandateHolder]
	if !ok {
		return nil
	}
	return identityWithSession(viewerUserID, ident, th.MandateSession, sessMap)
}

// threadAccessReason says why the access of a thread cannot be edited.
func threadAccessReason(editable bool) *string {
	if editable {
		return nil
	}
	return ptrOf("Thread is not open.")
}
