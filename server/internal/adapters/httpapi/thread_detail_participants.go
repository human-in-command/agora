package httpapi

import (
	"context"
	"sort"
	"strings"
	"time"

	"odea/server/internal/domain"
)

// detailParticipantsBuilder renders the participants of a thread from what was
// loaded around it.
type detailParticipantsBuilder struct {
	actor                 domain.Actor
	now                   time.Time
	th                    domain.ThreadDetail
	agentsMap             map[int64]agentIdentityRow
	sessMap               map[int64]sessionRuntimeRow
	deliveryStates        map[int64]domain.DeliverySessionState
	levelOverridesByOwner map[int64][]domain.UserLevelOverride
	levelChoicesByOwner   map[int64][]domain.LevelModelChoice
	requestedLevels       map[int64]string
	hibernatedBySession   map[int64]threadHandoffResponse
	teamAvailRefs         map[int64]string
	tintSlots             map[string]int
	humanAgentID          int64
}

// detailSessionFields are the fields of a participant that come from its session.
type detailSessionFields struct {
	code, role     *string
	endedAt        *string
	capabilities   *sessionCapabilitiesSummaryJSON
	metrics        sessionMetricsView
	model, effort  *string
	level          any
	requestedLevel *string
	warning        *string
	state          any
	answer         *sessionAnswerView
	activity       any
	inTurn         *bool
	presence       any
	presenceNote   *string
	presenceAt     *string
}

// sortedThreadParticipants orders the participants by handle, then by id.
func sortedThreadParticipants(parts []domain.ThreadParticipant, agentsMap map[int64]agentIdentityRow) []domain.ThreadParticipant {
	sorted := make([]domain.ThreadParticipant, len(parts))
	copy(sorted, parts)
	sort.Slice(sorted, func(i, j int) bool {
		hi := participantHandleV3(sorted[i], agentsMap)
		hj := participantHandleV3(sorted[j], agentsMap)
		if hi != hj {
			return hi < hj
		}
		return sorted[i].ID < sorted[j].ID
	})
	return sorted
}

// participantOwnerIDs lists the owners of the participants.
func participantOwnerIDs(parts []domain.ThreadParticipant, agentsMap map[int64]agentIdentityRow) []int64 {
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		oid := agentsMap[p.AgentID].OwnerUserID
		if oid == 0 {
			oid = p.OwnerUserID
		}
		if oid > 0 {
			ids = append(ids, oid)
		}
	}
	return ids
}

// participants renders the participants (the gateways left out) and tells
// whether the viewer is one of them and, for a session, how it takes part.
func (b *detailParticipantsBuilder) participants(sorted []domain.ThreadParticipant) (parts []threadDetailParticipantResponse, meParticipant bool, callerMe threadCallerResponse, humanPartIDs []int64) {
	parts = make([]threadDetailParticipantResponse, 0, len(sorted))
	callerExactSessionMatch := false
	for _, p := range sorted {
		if b.humanAgentID > 0 && p.AgentID == b.humanAgentID {
			meParticipant = true
		}
		if b.actor.Kind == domain.ActorSession && b.actor.AgentID == p.AgentID &&
			(p.SessionID == nil || *p.SessionID == b.actor.SessionID) {
			meParticipant = true
			isExact := p.SessionID != nil && *p.SessionID == b.actor.SessionID
			if isExact || !callerExactSessionMatch {
				callerMe = threadCallerResponse{Participant: true, ReadsFrom: ptrOf(p.ReadsFrom), Role: ptrOf(p.Role)}
				if isExact {
					callerExactSessionMatch = true
				}
			}
		}
		resp, ok := b.participant(p)
		if !ok {
			continue
		}
		if resp.UserID != nil {
			humanPartIDs = append(humanPartIDs, *resp.UserID)
		}
		parts = append(parts, resp)
	}
	return parts, meParticipant, callerMe, humanPartIDs
}

// participant renders one participant for the viewer; false for a gateway.
func (b *detailParticipantsBuilder) participant(p domain.ThreadParticipant) (threadDetailParticipantResponse, bool) {
	ident := b.agentsMap[p.AgentID]
	handle := ident.Handle
	if handle == "" {
		handle = p.Handle()
	}
	if isGatewayParticipant(p.AgentType, p.MachineName, handle) || isGatewayParticipant(ident.AgentType, ident.Machine, handle) {
		return threadDetailParticipantResponse{}, false
	}
	repo := ident.Repo
	if repo == "" {
		repo = "aucun"
	}
	sess := b.sessionFields(p, ident)
	addedBy := b.addedBy(p)
	partName := ident.Name
	if partName == "" {
		partName = p.AgentName
	}
	partOwnerID := ident.OwnerUserID
	if partOwnerID == 0 {
		partOwnerID = p.OwnerUserID
	}
	isHumanPart := isHumanAgentType(ident.AgentType) || isHumanAgentType(p.AgentType)
	isForeign := isForeignOwner(b.actor.UserID, partOwnerID)
	foreignAgent := isForeign && !isHumanPart
	resp := threadDetailParticipantResponse{
		Activity:       sess.activity,
		AddedBy:        addedBy,
		AgentType:      formatAgentTypeV3(p.AgentType),
		Answer:         sess.answer,
		Capabilities:   sess.capabilities,
		Effort:         sess.effort,
		Handle:         &handle,
		InTurn:         sess.inTurn,
		IsMine:         b.actor.UserID > 0 && partOwnerID == b.actor.UserID,
		JoinedAt:       p.JoinedAt.UTC().Format(time.RFC3339Nano),
		Level:          sess.level,
		Machine:        &p.MachineName,
		Metrics:        sess.metrics,
		Model:          sess.model,
		Name:           partName,
		Presence:       sess.presence,
		PresenceAt:     sess.presenceAt,
		PresenceNote:   sess.presenceNote,
		ReadsFrom:      p.ReadsFrom,
		Repo:           &repo,
		RequestedLevel: sess.requestedLevel,
		Role:           p.Role,
		SessionCode:    sess.code,
		SessionEndedAt: sess.endedAt,
		SessionID:      p.SessionID,
		SessionRole:    sess.role,
		State:          sess.state,
		Warning:        sess.warning,
	}
	if isForeign {
		resp.Machine, resp.Repo = nil, nil
	}
	if foreignAgent {
		b.maskForeign(&resp, ident)
	} else if repo != "aucun" {
		if _, exists := b.tintSlots[repo]; !exists {
			b.tintSlots[repo] = len(b.tintSlots)
		}
	}
	b.applyHandoff(&resp, p, foreignAgent)
	if !foreignAgent {
		b.applyOwnedSession(&resp, p)
	}
	if foreignAgent {
		resp.DisplayName = ptrOf(resp.Name)
		resp.PublicNameSource = ptrOf(ident.publicNameSourceForForeign())
		resp.OwnerDisplayName = ident.OwnerDisplayName
		resp.Ref = publicAgentRef(b.teamAvailRefs, p.AgentID)
		resp.External = true
		resp.Externe = true
	} else if ident.DisplayName != "" {
		resp.DisplayName = ptrOf(ident.DisplayName)
	}
	if isHumanPart && partOwnerID > 0 {
		resp.UserID = ptrOf(partOwnerID)
	}
	return resp, true
}

// applyOwnedSession adds the account of an own participant's session: its tool
// account, provider and account label, each only when set.
func (b *detailParticipantsBuilder) applyOwnedSession(resp *threadDetailParticipantResponse, p domain.ThreadParticipant) {
	if p.SessionID == nil {
		return
	}
	si, ok := b.sessMap[*p.SessionID]
	if !ok {
		return
	}
	if si.toolAccountID != nil && *si.toolAccountID > 0 {
		resp.ToolAccountID = ptrOf(*si.toolAccountID)
	}
	resp.Provider = strings.TrimSpace(si.provider)
	resp.AccountLabel = strings.TrimSpace(si.accountLabel)
}

// maskForeign hides from the viewer what a foreign agent's participant must not
// show: its handle, session code, capabilities, metrics, model, effort,
// level and warning, and its name, replaced by its public one.
func (b *detailParticipantsBuilder) maskForeign(resp *threadDetailParticipantResponse, ident agentIdentityRow) {
	resp.Handle = nil
	resp.SessionCode = nil
	resp.PresenceNote = nil
	resp.Capabilities = nil
	resp.Metrics = nil
	resp.Model = nil
	resp.Effort = nil
	resp.Level = nil
	resp.Warning = nil
	resp.Name = ident.publicNameForForeign()
	if resp.AddedBy != nil {
		if cIdent, ok := b.agentsMap[b.th.CreatedBy]; ok && isForeignOwner(b.actor.UserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
			resp.AddedBy = ptrOf(cIdent.publicNameForForeign())
		} else {
			resp.AddedBy = ptrOf(maskSignatureForViewer(*resp.AddedBy, false))
		}
	}
}

// applyHandoff says whether a participant's session is hibernated; a foreign
// agent only shows the state.
func (b *detailParticipantsBuilder) applyHandoff(resp *threadDetailParticipantResponse, p domain.ThreadParticipant, foreignAgent bool) {
	if p.SessionID == nil {
		return
	}
	h, ok := b.hibernatedBySession[*p.SessionID]
	if !ok {
		return
	}
	resp.Hibernated = true
	if foreignAgent {
		resp.Handoff = &threadHandoffResponse{State: "hibernated"}
		return
	}
	resp.Handoff = &h
}

// addedBy is who added a participant: the creator of the thread, unless the
// participant is the creator.
func (b *detailParticipantsBuilder) addedBy(p domain.ThreadParticipant) *string {
	if p.Role == "creator" || b.th.CreatedByHandle == "" {
		return nil
	}
	ab := b.th.CreatedByHandle
	if cIdent, ok := b.agentsMap[b.th.CreatedBy]; ok && isForeignOwner(b.actor.UserID, cIdent.OwnerUserID) && !isHumanAgentType(cIdent.AgentType) {
		ab = cIdent.publicNameForForeign()
	}
	return &ab
}

// sessionFields reads what a participant's session says: its code, role, model,
// presence, answer, capabilities, metrics and level.
func (b *detailParticipantsBuilder) sessionFields(p domain.ThreadParticipant, ident agentIdentityRow) detailSessionFields {
	var f detailSessionFields
	if p.SessionID == nil {
		return f
	}
	si, ok := b.sessMap[*p.SessionID]
	if !ok {
		summary := parseSessionCapabilitiesSummary(nil, false)
		f.capabilities = &summary
		f.warning = ptrOf(noPushDelivererWarning)
		return f
	}
	f.code = nullableStrPtr(si.code)
	f.role = nullableStrPtr(si.role)
	f.endedAt = nullableTimeStr(si.endedAt)
	f.model = si.model
	f.effort = si.reasoning
	partOID := ident.OwnerUserID
	if partOID == 0 {
		partOID = p.OwnerUserID
	}
	f.level = resolvedSessionLevelVal(p.AgentType, si.model, effortStringFromVal(si.reasoning), b.levelChoicesByOwner[partOID], b.levelOverridesByOwner[partOID])
	f.requestedLevel = nullableStrPtr(b.requestedLevels[*p.SessionID])
	var inTurn *bool
	if si.presence != nil {
		f.presence = nullableString(si.presence.Presence)
		f.presenceNote = nullableStrPtr(si.presence.PresenceNote)
		f.presenceAt = nullableTimeStr(si.presence.PresenceAt)
		inTurn = si.presence.InTurn
	}
	answer := sessionAnswer(b.now, answerInputFor(sessionLiveStateInput{
		EndedAt: si.endedAt, Deliverer: si.deliverer, HeartbeatAt: si.heartbeatAt,
		LastSeenAt: &si.lastSeenAt, Presence: si.presence,
		HasDisconnection: si.hasDisconnection, DeliveryBlocked: si.deliveryBlocked,
	}, b.deliveryStates[*p.SessionID]))
	f.state = answer.State
	f.answer = sessionAnswerJSON(answer)
	activity, actInTurn := buildSessionActivityView(b.now, si.endedAt, si.presence, si.caps)
	f.activity = activity
	f.inTurn = ptrOf(actInTurn)
	f.metrics = buildSessionMetricsView(b.now, SessionMetricsInput{
		Model:          si.model,
		AgentType:      si.agentType,
		ContextUsed:    si.ctxUsed,
		ContextMax:     si.ctxMax,
		Nature:         si.mNature,
		State:          si.mState,
		Reason:         si.mReason,
		MeasuredAt:     si.mMeasuredAt,
		MeasuredFor:    si.mMeasuredFor,
		EndedAt:        si.endedAt,
		InTurn:         inTurn,
		LastSeenAt:     &si.lastSeenAt,
		DeclaredModels: si.declaredModels,
	})
	hasDeliverer := sessionHasActivePushDeliverer(b.now, si.endedAt, si.deliverer, si.delivererAt, si.heartbeatAt, si.presence)
	if si.endedAt != nil {
		noMap := make(map[string]string, len(defaultSessionCapabilityKeys))
		for _, k := range defaultSessionCapabilityKeys {
			noMap[k] = "session has ended"
		}
		f.capabilities = &sessionCapabilitiesSummaryJSON{No: noMap, Yes: []string{}}
	} else {
		summary := parseSessionCapabilitiesSummary(si.caps, hasDeliverer)
		f.capabilities = &summary
	}
	if si.endedAt == nil && !hasDeliverer {
		f.warning = ptrOf(noPushDelivererWarning)
	}
	return f
}

// noPushDelivererWarning is what a live session with no push deliverer shows.
const noPushDelivererWarning = "Session has no active push deliverer."

// addHumanPresence gives the human participants their presence and the time of
// their last message in the thread.
func (rt *Router) addHumanPresence(ctx context.Context, viewerUserID, threadID int64, now time.Time, parts []threadDetailParticipantResponse, humanPartIDs []int64) {
	if len(humanPartIDs) == 0 {
		return
	}
	pres := rt.presenceForUsers(ctx, humanPartIDs)
	lastMsgs := rt.lastMessageForUsers(ctx, viewerUserID, humanPartIDs, threadID)
	for i := range parts {
		if parts[i].UserID == nil {
			continue
		}
		uid := *parts[i].UserID
		parts[i].Presence = pres[uid]
		var lmPtr *time.Time
		if at, hasMsg := lastMsgs[uid]; hasMsg {
			lmPtr = &at
		}
		lmAt, lmSince := formatLastMessageFields(lmPtr, now)
		parts[i].LastMessageAt = lmAt
		parts[i].LastMessageSinceS = lmSince
	}
}
