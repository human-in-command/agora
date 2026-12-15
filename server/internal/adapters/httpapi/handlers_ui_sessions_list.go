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
	levelOverrides  []domain.UserLevelOverride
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
	sessionsOut := make([]map[string]any, 0)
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions":         sessionsOut,
		"open":             openCount,
		"ended":            endedCount,
		"ended_since_days": 7,
		"active":           anyOpen, // any open session, whatever the filter
		"auto_handoff":     autoHandoff,
	})
}

func (rt *Router) assembleUISessions(ctx context.Context, userID int64, contextMode string, now time.Time, snap app.UISessionsSnapshot) ([]map[string]any, int, int, bool) {
	var presences map[int64]ports.SessionPresence
	if rt.deps.Orchestration != nil {
		presences = rt.deps.Orchestration.GetSessionPresences(ctx, snap.SessionIDs)
	}
	bCtx := uiSessionBuildContext{
		now:             now,
		snap:            snap,
		declaredModels:  loadInstallationDeclaredModels(ctx, rt.deps.DB, snap.MachineIDs),
		sessionSpaces:   rt.loadSessionSpaces(ctx, userID, snap.SessionIDs),
		presences:       presences,
		requestedLevels: rt.requestedSessionLevels(ctx, snap.SessionIDs),
		levelOverrides:  rt.loadUserLevelOverridesByOwners(ctx, []int64{userID})[userID],
	}
	sessionsOut := make([]map[string]any, 0, len(snap.Sessions))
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

// nullableBillingTier exposes a typed billing tier as a string, or nil when unset.
func nullableBillingTier(t domain.BillingTier) any {
	if t == "" {
		return nil
	}
	return string(t)
}

func buildUISessionItem(bCtx uiSessionBuildContext, sr ports.UISessionListRow) map[string]any {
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
	liveState := deriveSessionLiveStateFull(bCtx.now, sessionLiveStateInput{
		EndedAt:         sr.EndedAt,
		Deliverer:       sr.Deliverer,
		HeartbeatAt:     sr.HeartbeatAt,
		LastSeenAt:      &sr.LastSeenAt,
		Presence:        presPtr,
		DeliveryBlocked: derefStrPtr(sr.DelivBlocked),
	})
	if liveState == "working" {
		liveState = "busy"
	}
	var effortObj any
	if sr.Reasoning != nil && strings.TrimSpace(*sr.Reasoning) != "" {
		effortObj = map[string]any{
			"level":  strings.TrimSpace(*sr.Reasoning),
			"source": "requested",
		}
	}
	inTurn, lastPulseAt, presVal, presNote, presAt := buildUISessionPresenceFields(presPtr)
	isSpawned := bCtx.snap.SpawnedByAgora[sr.ID]
	reqEffortVal, reqEndVal, compReqVal, takeoverVal := buildUISessionOptionalRefs(bCtx.snap, sr.ID)

	// A typed nil pointer stored as `any` is not `nil` in Go: keep a true nil when nothing
	// is measured, so the JSON view and the tests see an absent "usage".
	var usageVal any
	if u := buildUISessionUsage(sr); u != nil {
		usageVal = u
	}

	return map[string]any{
		"usage":            usageVal,
		"id":               sr.ID,
		"code":             sr.Code,
		"role":             nullableString(sr.Role),
		"display_name":     dName,
		"agent":            sr.Agent,
		"handle":           sr.Handle,
		"machine":          sr.Machine,
		"agent_type":       sr.AgentType,
		"repo":             sr.Repo,
		"spaces":           nonNilStrings(bCtx.sessionSpaces[sr.ID].Keys),
		"all_spaces":       bCtx.sessionSpaces[sr.ID].AllSpaces,
		"has_folder":       strings.TrimSpace(sr.CWD) != "",
		"tool":             sr.AgentType,
		"tool_account_id":  sr.ToolAccountID,
		"provider":         nullableString(sr.AccountProvider),
		"account_label":    nullableString(sr.AccountLabel),
		"billing_tier":     nullableBillingTier(sr.BillingTier),
		"waiting":          nil,
		"model":            sr.Model,
		"effort":           effortObj,
		"level":            resolvedSessionLevelVal(sr.AgentType, sr.Model, effortStringFromVal(effortObj), bCtx.levelOverrides),
		"requested_level":  nullableString(bCtx.requestedLevels[sr.ID]),
		"hot_effort":       supportsHotEffort(sr.InstCaps, sr.Caps),
		"requested_effort": reqEffortVal,
		"origin":           map[string]any{"agora": isSpawned},
		"threads": map[string]any{
			"open":   openThreads,
			"closed": closedThreads,
		},
		"no_open_thread": len(openThreads) == 0,
		"last_activity": map[string]any{
			"at":     lastActAt.UTC().Format(time.RFC3339Nano),
			"source": lastActSrc,
		},
		"last_seen_at":     sr.LastSeenAt.UTC().Format(time.RFC3339Nano),
		"last_pulse_at":    nullableTime(lastPulseAt),
		"waiting_until":    nil,
		"state":            liveState,
		"delivery_blocked": sr.DelivBlocked,
		"started_at":       sr.StartedAt.UTC().Format(time.RFC3339Nano),
		"ended_at":         nullableTime(sr.EndedAt),
		"end_reason":       sr.EndReason,
		"end":              buildUISessionEndPolicy(isSpawned, sr.Deliverer),
		"requested_end":    reqEndVal,
		"resume":           nil,
		"metrics": buildSessionMetricsView(bCtx.now, SessionMetricsInput{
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
		"compaction_requested":  compReqVal,
		"presence":              presVal,
		"presence_note":         presNote,
		"presence_at":           nullableTime(presAt),
		"handoff":               buildUISessionHandoff(sr),
		"takeover_of":           takeoverVal,
		"auto_handoff_excluded": sr.AutoExcl,
	}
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

func buildUISessionThreads(parts []ports.AgentThreadParticipationRow, sessionID int64) ([]map[string]any, []map[string]any) {
	openThreads := make([]map[string]any, 0)
	closedThreads := make([]map[string]any, 0)
	seenOpen := make(map[int64]struct{})
	seenClosed := make(map[int64]struct{})
	for _, pr := range parts {
		if pr.SessionID != nil && *pr.SessionID != sessionID {
			continue
		}
		entry := map[string]any{
			"id":            pr.ThreadID,
			"subject":       pr.Subject,
			"participating": true,
			"by_session":    pr.SessionID != nil,
		}
		if pr.State == "open" {
			if _, dup := seenOpen[pr.ThreadID]; !dup {
				seenOpen[pr.ThreadID] = struct{}{}
				openThreads = append(openThreads, entry)
			}
			continue
		}
		if _, dup := seenClosed[pr.ThreadID]; !dup {
			seenClosed[pr.ThreadID] = struct{}{}
			entry["state"] = pr.State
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

func buildUISessionPresenceFields(presPtr *ports.SessionPresence) (*bool, *time.Time, any, any, *time.Time) {
	if presPtr == nil {
		return nil, nil, nil, nil, nil
	}
	var presVal, presNote any
	if presPtr.Presence != "" {
		presVal = presPtr.Presence
	}
	if presPtr.PresenceNote != "" {
		presNote = presPtr.PresenceNote
	}
	return presPtr.InTurn, presPtr.LastPulseAt, presVal, presNote, presPtr.PresenceAt
}

func buildUISessionHandoff(sr ports.UISessionListRow) any {
	if sr.HandoffID == nil || sr.HandoffState == nil {
		return nil
	}
	hMap := map[string]any{
		"id":       *sr.HandoffID,
		"state":    *sr.HandoffState,
		"has_note": sr.HandoffHasNote != nil && *sr.HandoffHasNote,
	}
	if sr.HandoffTrigger != nil && *sr.HandoffTrigger != "" {
		hMap["trigger"] = *sr.HandoffTrigger
	}
	if sr.HandoffReason != nil && *sr.HandoffReason != "" {
		hMap["reason"] = *sr.HandoffReason
	}
	return hMap
}

func buildUISessionEndPolicy(isSpawned bool, deliverer *string) map[string]any {
	if isSpawned {
		return map[string]any{
			"mode":   "process",
			"via":    "launch",
			"reason": "session spawned by Odea",
		}
	}
	if deliverer != nil && strings.TrimSpace(*deliverer) != "" {
		return map[string]any{
			"mode":   "agora_only",
			"reason": "process started outside Odea: session closes in Odea only",
		}
	}
	return map[string]any{
		"mode":   "agora_only",
		"reason": "process not wakeable: session closes in Odea only",
	}
}

func buildUISessionActionRef(ref app.UISessionsActionRef, includeLevel bool) map[string]any {
	out := map[string]any{
		"id":           ref.ID,
		"state":        ref.State,
		"requested_at": ref.RequestedAt.UTC().Format(time.RFC3339Nano),
	}
	if includeLevel && ref.Level != "" {
		out["level"] = ref.Level
	}
	return out
}

func buildUISessionOptionalRefs(snap app.UISessionsSnapshot, sessionID int64) (any, any, any, any) {
	var reqEffortVal, reqEndVal, compReqVal, takeoverVal any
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
		takeoverVal = map[string]any{
			"id":   v.ID,
			"code": v.Code,
			"name": v.Name,
		}
	}
	return reqEffortVal, reqEndVal, compReqVal, takeoverVal
}
