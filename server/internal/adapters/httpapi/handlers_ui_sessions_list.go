package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type uiSessionBuildContext struct {
	now             time.Time
	snap            app.UISessionsSnapshot
	declaredModels  map[machineToolKey][]DeclaredModelWindow
	sessionSpaces   map[int64]domain.SpaceSet
	presences       map[int64]ports.SessionPresence
	requestedLevels map[int64]string
	levelChoices    []domain.LevelModelChoice
	levelOverrides  []domain.UserLevelOverride
	// One grouped read for the whole list (#895).
	deliveryStates map[int64]domain.DeliverySessionState
}

// supportsHotEffort reports whether a live session can change its reasoning
// effort, from what the connector declared for its tool on its machine, or for
// the session itself, which wins.
func supportsHotEffort(installationCaps, sessionCaps []byte) bool {
	const key = "agora/session.effort.set"
	hot := false
	for _, raw := range [][]byte{installationCaps, sessionCaps} {
		_, present, missing := extractDeclarationMaps(raw)
		if _, ok := present[key]; ok {
			hot = true
		}
		if _, ok := missing[key]; ok {
			hot = false
		}
	}
	return hot
}

func (rt *Router) handleUIListSessionsParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	sessionsOut := make([]uiSessionItem, 0)
	openCount := 0
	endedCount := 0
	anyOpen := false

	if rt.deps.DB != nil && rt.deps.Sessions != nil {
		snap, err := rt.deps.Sessions.GetUISessionsSnapshot(r.Context(), actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list ui sessions: %w", err))
			return
		}
		sessionsOut, openCount, endedCount, anyOpen = rt.assembleUISessions(r.Context(), actor.UserID, contextMode, now, snap)
	}

	autoHandoff, _ := rt.buildAutoHandoffPayload(r.Context(), actor.UserID)
	WriteJSON(w, http.StatusOK, uiSessionsListResponse{
		Sessions:       sessionsOut,
		Open:           openCount,
		Ended:          endedCount,
		EndedSinceDays: 7,
		Active:         anyOpen, // any open session, whatever the filter
		AutoHandoff:    autoHandoff,
	})
}

func (rt *Router) assembleUISessions(ctx context.Context, userID int64, contextMode string, now time.Time, snap app.UISessionsSnapshot) ([]uiSessionItem, int, int, bool) {
	var presences map[int64]ports.SessionPresence
	if rt.deps.Orchestration != nil {
		presences = rt.deps.Orchestration.GetSessionPresences(ctx, snap.SessionIDs)
	}
	deliveryStates := rt.loadAnswerReadings(ctx, snap.SessionIDs)
	bCtx := uiSessionBuildContext{
		now:             now,
		snap:            snap,
		declaredModels:  loadInstallationDeclaredModels(ctx, rt.deps.DB, snap.MachineIDs),
		sessionSpaces:   rt.loadSessionSpaces(ctx, userID, snap.SessionIDs),
		presences:       presences,
		requestedLevels: rt.requestedSessionLevels(ctx, snap.SessionIDs),
		levelChoices:    rt.loadUserLevelModelChoicesByOwners(ctx, []int64{userID})[userID],
		levelOverrides:  rt.loadUserLevelOverridesByOwners(ctx, []int64{userID})[userID],
		deliveryStates:  deliveryStates,
	}
	sessionsOut := make([]uiSessionItem, 0, len(snap.Sessions))
	openCount := 0
	endedCount := 0
	anyOpen := false
	for _, sr := range snap.Sessions {
		if sr.EndedAt == nil {
			anyOpen = true
		}
		// Space filter: sessions outside the selected space are absent.
		if !domain.SpaceSetVisible(bCtx.sessionSpaces[sr.ID], contextMode) {
			continue
		}
		if sr.EndedAt == nil {
			openCount++
		} else {
			endedCount++
		}
		sessionsOut = append(sessionsOut, buildUISessionItem(bCtx, sr))
	}
	return sessionsOut, openCount, endedCount, anyOpen
}

func buildUISessionItem(bCtx uiSessionBuildContext, sr ports.UISessionListRow) uiSessionItem {
	openThreads, closedThreads := buildUISessionThreads(bCtx.snap.PartsByAgent[sr.AgentID], sr.ID)
	lastActAt, lastActSrc := buildUISessionLastActivity(sr, bCtx.snap.LastMsgBySession)
	dName := sr.Role
	if dName == "" {
		dName = sr.Code
	}
	var presPtr *ports.SessionPresence
	if p, ok := bCtx.presences[sr.ID]; ok {
		cp := p
		presPtr = &cp
	}
	subscription := bCtx.deliveryStates[sr.ID]
	answer := sessionAnswer(bCtx.now, sessionLiveStateInput{
		EndedAt:         sr.EndedAt,
		Deliverer:       sr.Deliverer,
		HeartbeatAt:     sr.HeartbeatAt,
		LastSeenAt:      &sr.LastSeenAt,
		Presence:        presPtr,
		DeliveryBlocked: derefStrPtr(sr.DelivBlocked),
		Hibernated:      sr.HandoffState != nil && *sr.HandoffState == "hibernated",
		Suspended:       subscription.Suspended,
		CreditPaused:    subscription.CreditPaused, CreditPausedUntil: subscription.CreditPausedUntil,
	})
	liveState := answer.State
	if liveState == "working" {
		liveState = "busy"
	}
	var effort *uiSessionEffort
	var effortLevel string
	if sr.Reasoning != nil && strings.TrimSpace(*sr.Reasoning) != "" {
		effortLevel = strings.TrimSpace(*sr.Reasoning)
		effort = &uiSessionEffort{
			Level:  effortLevel,
			Source: "requested",
		}
	}
	inTurn, lastPulseAt, presVal, presNote, presAt := buildUISessionPresenceFields(presPtr)
	isSpawned := bCtx.snap.SpawnedByAgora[sr.ID]
	reqEffortVal, reqEndVal, compReqVal, takeoverVal := buildUISessionOptionalRefs(bCtx.snap, sr.ID)

	return uiSessionItem{
		Usage:           buildUISessionUsage(sr),
		ID:              sr.ID,
		Code:            sr.Code,
		Role:            usageStrPtr(sr.Role),
		DisplayName:     dName,
		Agent:           sr.Agent,
		Handle:          sr.Handle,
		Machine:         sr.Machine,
		AgentType:       sr.AgentType,
		Repo:            sr.Repo,
		Spaces:          nonNilStrings(bCtx.sessionSpaces[sr.ID].Keys),
		AllSpaces:       bCtx.sessionSpaces[sr.ID].AllSpaces,
		HasFolder:       strings.TrimSpace(sr.CWD) != "",
		Tool:            sr.AgentType,
		ToolAccountID:   sr.ToolAccountID,
		Provider:        usageStrPtr(sr.AccountProvider),
		AccountLabel:    usageStrPtr(sr.AccountLabel),
		BillingTier:     sessionBillingTierPtr(sr.BillingTier),
		Model:           sr.Model,
		Effort:          effort,
		Level:           resolvedSessionLevelVal(sr.AgentType, sr.Model, effortLevel, bCtx.levelChoices, bCtx.levelOverrides),
		RequestedLevel:  usageStrPtr(bCtx.requestedLevels[sr.ID]),
		HotEffort:       supportsHotEffort(sr.InstCaps, sr.Caps),
		RequestedEffort: reqEffortVal,
		Origin:          uiSessionOrigin{Agora: isSpawned},
		Threads: uiSessionThreads{
			Open:   openThreads,
			Closed: closedThreads,
		},
		NoOpenThread: len(openThreads) == 0,
		LastActivity: uiSessionLastActivity{
			At:     lastActAt.UTC().Format(time.RFC3339Nano),
			Source: lastActSrc,
		},
		LastSeenAt:      sr.LastSeenAt.UTC().Format(time.RFC3339Nano),
		LastPulseAt:     usageTimeStrPtr(lastPulseAt),
		State:           liveState,
		Answer:          uiSessionAnswerFrom(answer),
		DeliveryBlocked: sr.DelivBlocked,
		StartedAt:       sr.StartedAt.UTC().Format(time.RFC3339Nano),
		EndedAt:         usageTimeStrPtr(sr.EndedAt),
		EndReason:       sr.EndReason,
		End:             buildUISessionEndPolicy(sr, isSpawned, sr.Deliverer),
		RequestedEnd:    reqEndVal,
		Metrics: buildSessionMetricsView(bCtx.now, SessionMetricsInput{
			Model:          sr.Model,
			AgentType:      sr.AgentType,
			ContextUsed:    sr.CtxUsed,
			ContextMax:     sr.CtxMax,
			Nature:         sr.MNature,
			State:          sr.MState,
			Reason:         sr.MReason,
			MeasuredAt:     sr.MMeasuredAt,
			MeasuredFor:    sr.MMeasuredFor,
			EndedAt:        sr.EndedAt,
			InTurn:         inTurn,
			LastSeenAt:     &sr.LastSeenAt,
			DeclaredModels: lookupDeclaredModelsForSession(bCtx.declaredModels, sr.MachineID, sr.AgentType),
		}),
		CompactionRequested: compReqVal,
		Presence:            presVal,
		PresenceNote:        presNote,
		PresenceAt:          usageTimeStrPtr(presAt),
		Handoff:             buildUISessionHandoff(sr),
		TakeoverOf:          takeoverVal,
		AutoHandoffExcluded: sr.AutoExcl,
	}
}

// nullableBillingTier exposes a typed billing tier as a string, or nil when unset.
func nullableBillingTier(t domain.BillingTier) any {
	if t == "" {
		return nil
	}
	return string(t)
}

// uiSessionUsage is the typed view of a session's cumulative token counters. "tokens"
// sums the four counters; absent counters stay null. A nil value means nothing is measured,
// so the context gauge ("metrics") keeps its own, separate meaning.
type uiSessionUsage struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheRead  *int64 `json:"cache_read"`
	CacheWrite *int64 `json:"cache_write"`
	Tokens     int64  `json:"tokens"`
	Requests   *int   `json:"requests"`
}

// buildUISessionUsage exposes the cumulative token counters of a session when at least
// one is measured; nil otherwise.
func buildUISessionUsage(sr ports.UISessionListRow) *uiSessionUsage {
	if sr.TokensInput == nil && sr.TokensOutput == nil && sr.TokensCacheRead == nil &&
		sr.TokensCacheWrite == nil && sr.TokensRequests == nil {
		return nil
	}
	var tokens int64
	for _, v := range []*int64{sr.TokensInput, sr.TokensOutput, sr.TokensCacheRead, sr.TokensCacheWrite} {
		if v != nil {
			tokens += *v
		}
	}
	return &uiSessionUsage{
		Input:      sr.TokensInput,
		Output:     sr.TokensOutput,
		CacheRead:  sr.TokensCacheRead,
		CacheWrite: sr.TokensCacheWrite,
		Tokens:     tokens,
		Requests:   sr.TokensRequests,
	}
}

func buildUISessionThreads(parts []ports.AgentThreadParticipationRow, sessionID int64) ([]uiSessionThreadRef, []uiSessionThreadRef) {
	openThreads := make([]uiSessionThreadRef, 0)
	closedThreads := make([]uiSessionThreadRef, 0)
	seenOpen := make(map[int64]struct{})
	seenClosed := make(map[int64]struct{})
	for _, pr := range parts {
		if pr.SessionID != nil && *pr.SessionID != sessionID {
			continue
		}
		entry := uiSessionThreadRef{
			ID:            pr.ThreadID,
			Subject:       pr.Subject,
			Participating: true,
			BySession:     pr.SessionID != nil,
			State:         pr.State,
		}
		if pr.State == "open" {
			if _, dup := seenOpen[pr.ThreadID]; !dup {
				seenOpen[pr.ThreadID] = struct{}{}
				entry.State = ""
				openThreads = append(openThreads, entry)
			}
			continue
		}
		if _, dup := seenClosed[pr.ThreadID]; !dup {
			seenClosed[pr.ThreadID] = struct{}{}
			closedThreads = append(closedThreads, entry)
		}
	}
	return openThreads, closedThreads
}

func buildUISessionLastActivity(sr ports.UISessionListRow, lastMsgs map[int64]time.Time) (time.Time, string) {
	lastActAt := sr.LastSeenAt
	lastActSrc := "seen"
	if lastMsgAt, ok := lastMsgs[sr.ID]; ok && lastMsgAt.After(lastActAt) {
		return lastMsgAt, "message"
	}
	if _, ok := lastMsgs[sr.ID]; !ok && !sr.LastSeenAt.After(sr.StartedAt) {
		lastActSrc = "start"
	}
	return lastActAt, lastActSrc
}

func buildUISessionHandoff(sr ports.UISessionListRow) *uiSessionHandoff {
	if sr.HandoffID == nil || sr.HandoffState == nil {
		return nil
	}
	return &uiSessionHandoff{
		ID:      *sr.HandoffID,
		State:   *sr.HandoffState,
		HasNote: sr.HandoffHasNote != nil && *sr.HandoffHasNote,
		Trigger: derefStrPtr(sr.HandoffTrigger),
		Reason:  derefStrPtr(sr.HandoffReason),
	}
}

// buildUISessionEndPolicy says what ending would do, and whether it can be done at
// all: a session that is only asleep can be ended (the sleep is cancelled and
// nothing runs on a host), a session that has really finished cannot.
func buildUISessionEndPolicy(sr ports.UISessionListRow, isSpawned bool, deliverer *string) uiSessionEndPolicy {
	hibernated := sr.HandoffState != nil && *sr.HandoffState == "hibernated"
	if !domain.SessionEndable(sr.EndedAt, hibernated) {
		return uiSessionEndPolicy{
			Mode:   "none",
			Reason: "session ended",
		}
	}
	if hibernated {
		return uiSessionEndPolicy{
			Mode:   "agora_only",
			Reason: "session asleep: ending it cancels the sleep, nothing runs on a host",
		}
	}
	if isSpawned {
		return uiSessionEndPolicy{
			Mode:   "process",
			Via:    "launch",
			Reason: "session spawned by Odea",
		}
	}
	if deliverer != nil && strings.TrimSpace(*deliverer) != "" {
		return uiSessionEndPolicy{
			Mode:   "agora_only",
			Reason: "process started outside Odea: session closes in Odea only",
		}
	}
	return uiSessionEndPolicy{
		Mode:   "agora_only",
		Reason: "process not wakeable: session closes in Odea only",
	}
}

func buildUISessionActionRef(ref app.UISessionsActionRef, includeLevel bool) *uiSessionActionRef {
	out := &uiSessionActionRef{
		ID:          ref.ID,
		State:       ref.State,
		RequestedAt: ref.RequestedAt.UTC().Format(time.RFC3339Nano),
	}
	if includeLevel && ref.Level != "" {
		out.Level = ref.Level
	}
	return out
}

func buildUISessionOptionalRefs(snap app.UISessionsSnapshot, sessionID int64) (*uiSessionActionRef, *uiSessionActionRef, *uiSessionActionRef, *uiSessionTakeoverOf) {
	var reqEffortVal, reqEndVal, compReqVal *uiSessionActionRef
	var takeoverVal *uiSessionTakeoverOf
	if v, ok := snap.RequestedEffortBySess[sessionID]; ok {
		reqEffortVal = buildUISessionActionRef(v, true)
	}
	if v, ok := snap.RequestedEndBySess[sessionID]; ok {
		reqEndVal = buildUISessionActionRef(v, false)
	}
	if v, ok := snap.CompactionBySess[sessionID]; ok {
		compReqVal = buildUISessionActionRef(v, false)
	}
	if v, ok := snap.TakeoverOfBySess[sessionID]; ok {
		takeoverVal = &uiSessionTakeoverOf{
			ID:   v.ID,
			Code: v.Code,
			Name: v.Name,
		}
	}
	return reqEffortVal, reqEndVal, compReqVal, takeoverVal
}
