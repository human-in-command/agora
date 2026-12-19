package httpapi

import (
	"context"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"sort"
	"strings"
	"time"
)

func (rt *Router) overviewWindowBounds(ctx context.Context, actor domain.Actor, windowH int, now time.Time, allTime bool) (windowStart time.Time, bucketMin, buckets int, sinceVal *string) {
	if allTime {
		var firstMsg *time.Time
		if rt.deps.DB != nil && actor.UserID > 0 {
			_ = rt.deps.DB.QueryRow(ctx, `
			SELECT MIN(m.created_at)
			FROM messages m
			JOIN threads t ON t.id = m.thread_id
			WHERE m.kind <> 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
			  AND `+userSeesThreadSQL("t", "$1")+`
		`, actor.UserID).Scan(&firstMsg)
		}
		today := now.UTC().Truncate(24 * time.Hour)
		startDay := today
		if firstMsg != nil && !firstMsg.IsZero() {
			fmDay := firstMsg.UTC().Truncate(24 * time.Hour)
			if fmDay.Before(startDay) {
				startDay = fmDay
			}
		}
		windowStart = startDay
		bucketMin = 1440
		buckets = int(today.Sub(startDay)/(24*time.Hour)) + 1
		if buckets < 1 {
			buckets = 1
		}
		sinceVal = ptrOf(windowStart.Format(time.RFC3339))
	} else {
		windowStart, bucketMin, buckets, sinceVal = computeOverviewPeriod(now, windowH)
	}
	return windowStart, bucketMin, buckets, sinceVal
}

func (rt *Router) loadOverviewWindowSeries(ctx context.Context, actor domain.Actor, series []int, windowStart time.Time, buckets, bucketMin int) ([]int, int) {
	totalMsgs := 0
	if rows, err := rt.deps.DB.Query(ctx, `
	SELECT LEAST($3::int - 1, GREATEST(0, FLOOR(EXTRACT(EPOCH FROM (m.created_at - $2::timestamptz)) / ($4::double precision * 60.0))::int)) AS bucket,
	       COUNT(*)
	FROM messages m
	JOIN threads t ON t.id = m.thread_id
	WHERE m.kind <> 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
	  AND m.created_at >= $2
	  AND `+userSeesThreadSQL("t", "$1")+`
	GROUP BY 1
`, actor.UserID, windowStart, buckets, bucketMin); err == nil {
		for rows.Next() {
			var idx, cnt int
			if err := rows.Scan(&idx, &cnt); err == nil {
				if idx < 0 {
					idx = 0
				}
				if idx >= buckets {
					idx = buckets - 1
				}
				series[idx] += cnt
				totalMsgs += cnt
			}
		}
		rows.Close()
	}
	return series, totalMsgs
}

func (rt *Router) loadRepoColorSlots(ctx context.Context, userID int64) (map[string]int, map[string]string) {
	repoSlots := make(map[string]int)
	repoColors := make(map[string]string)
	if rows, err := rt.deps.DB.Query(ctx, `SELECT repo, slot, color FROM repo_colors WHERE owner_user_id = $1`, userID); err == nil {
		for rows.Next() {
			var rName string
			var slot int
			var hexColor *string
			if err := rows.Scan(&rName, &slot, &hexColor); err == nil {
				repoSlots[rName] = slot
				if hexColor != nil && *hexColor != "" {
					repoColors[rName] = *hexColor
				}
			}
		}
		rows.Close()
	}
	return repoSlots, repoColors
}

// overviewSessionBuild carries the side data of the sessions section, shared by the
// entry builder steps.
type overviewSessionBuild struct {
	actor                 domain.Actor
	now                   time.Time
	availData             overviewSharingData
	repoSlots             map[string]int
	repoColors            map[string]string
	nextSlot              int
	fold                  domain.FoldResult
	codeByID              map[int64]string
	headMsgCount          map[int64]int
	headRecentCount       map[int64]int
	headThreadCounts      map[int64]map[int64]int
	headStartedAt         map[int64]time.Time
	declaredModels        map[machineToolKey][]DeclaredModelWindow
	toolOutages           map[toolOutageKey]domain.ToolOutage
	presences             map[int64]ports.SessionPresence
	deliveryStates        map[int64]domain.DeliverySessionState
	foreignSessPubNames   map[int64]domain.PublicAgentName
	levelOverridesByOwner map[int64][]domain.UserLevelOverride
	levelChoicesByOwner   map[int64][]domain.LevelModelChoice
	requestedLevels       map[int64]string
	listening             *int
	busy                  *int
	silent                *int
}

func (rt *Router) loadOverviewSessions(ctx context.Context, actor domain.Actor, availData overviewSharingData, now, presenceCut, windowStart, recentCutoff time.Time, allTime bool, repoSlots map[string]int, repoColors map[string]string, timer *stageTimer) (sessionsOut []uiOverviewSession, listeningCount, busyCount, silentCount int, resolveChainCode func(string) string) {
	// Load open sessions (alive within silent_dead_min or active in window)
	// plus ended sessions that had non-system messages in the window.
	codeToHeadCode := make(map[string]string)
	resolveChainCode = func(code string) string {
		if hc, ok := codeToHeadCode[code]; ok && hc != "" {
			return hc
		}
		return code
	}
	sList, sids, machSet := rt.scanOverviewSessionRows(ctx, actor, now, presenceCut, windowStart, allTime)
	b := &overviewSessionBuild{
		actor: actor, now: now, availData: availData,
		repoSlots: repoSlots, repoColors: repoColors, nextSlot: len(repoSlots),
		listening: &listeningCount, busy: &busyCount, silent: &silentCount,
	}
	rt.loadOverviewSessionSideData(ctx, b, sList, sids, machSet)
	b.fold, b.codeByID = rt.loadOverviewSessionFolds(ctx, sList, sids, codeToHeadCode)
	sessCountsByID := rt.loadOverviewSessionCounts(ctx, actor, sids, windowStart, recentCutoff, allTime)
	b.headMsgCount, b.headRecentCount, b.headThreadCounts, b.headStartedAt = accumulateOverviewChainCounts(sList, sessCountsByID, b.fold)
	b.foreignSessPubNames = rt.resolveOverviewForeignSessionNames(ctx, actor, sList)
	rt.loadOverviewSessionLevelData(ctx, b, sList)
	for _, sr := range sList {
		// Emit one node per handoff chain (the head session).
		if b.fold.Head[sr.id] != sr.id {
			continue
		}
		sessionsOut = append(sessionsOut, b.buildOverviewSessionEntry(sr))
	}

	timer.mark("sessions")
	return sessionsOut, listeningCount, busyCount, silentCount, resolveChainCode
}

// scanOverviewSessionRows reads the open sessions (alive within silent_dead_min or active in
// the window) plus the ended sessions that had non-system messages in the window.
func (rt *Router) scanOverviewSessionRows(ctx context.Context, actor domain.Actor, now, presenceCut, windowStart time.Time, allTime bool) (sList []overviewSessRow, sids []int64, machSet map[int64]struct{}) {
	machSet = make(map[int64]struct{})
	if rows, err := rt.deps.DB.Query(ctx, uiOverviewSessionsSQL(),
		actor.UserID, now, presenceCut, windowStart, allTime); err == nil {
		for rows.Next() {
			var sr overviewSessRow
			if err := rows.Scan(
				&sr.id, &sr.agentID, &sr.machineID, &sr.ownerUserID, &sr.ownerDisplayName,
				&sr.code, &sr.role, &sr.handle, &sr.agentName, &sr.repo, &sr.agentType,
				&sr.startedAt, &sr.endedAt, &sr.lastSeenAt,
				&sr.wakeMode, &sr.model, &sr.reasoning, &sr.delivBlocked,
				&sr.deliverer, &sr.delivererAt, &sr.heartbeatAt,
				&sr.ctxUsed, &sr.ctxMax, &sr.mNature, &sr.mState, &sr.mReason, &sr.mMeasuredAt, &sr.mMeasuredFor,
				&sr.relaunchOf, &sr.machine, &sr.toolAccountID, &sr.accountProvider, &sr.accountLabel,
				&sr.hibernated, &sr.hibernatedAt,
			); err == nil {
				sList = append(sList, sr)
				sids = append(sids, sr.id)
				machSet[sr.machineID] = struct{}{}
			}
		}
		rows.Close()
	}
	return sList, sids, machSet
}

// loadOverviewSessionSideData loads the per-session readings: declared models, tool outages,
// orchestration presences and answer states.
func (rt *Router) loadOverviewSessionSideData(ctx context.Context, b *overviewSessionBuild, sList []overviewSessRow, sids []int64, machSet map[int64]struct{}) {
	machIDs := make([]int64, 0, len(machSet))
	for mid := range machSet {
		machIDs = append(machIDs, mid)
	}
	b.declaredModels = loadInstallationDeclaredModels(ctx, rt.deps.DB, machIDs)
	b.toolOutages = rt.loadActiveToolOutages(ctx, machIDs, b.now)
	if rt.deps.Orchestration != nil && len(sids) > 0 {
		b.presences = rt.deps.Orchestration.GetSessionPresences(ctx, sids)
	}
	b.deliveryStates = rt.loadAnswerReadings(ctx, sids)
}

// loadOverviewSessionFolds loads the full relaunch_of lineage and folds the handoff chains,
// filling codeToHeadCode.
func (rt *Router) loadOverviewSessionFolds(ctx context.Context, sList []overviewSessRow, sids []int64, codeToHeadCode map[string]string) (domain.FoldResult, map[int64]string) {
	precedent := make(map[int64]int64, len(sids))
	codeByID := make(map[int64]string, len(sids))
	for _, sr := range sList {
		codeByID[sr.id] = sr.code
		if sr.relaunchOf != nil && *sr.relaunchOf > 0 {
			precedent[sr.id] = *sr.relaunchOf
		}
	}
	if len(sids) > 0 {
		if aRows, aErr := rt.deps.DB.Query(ctx, `
			WITH RECURSIVE anc AS (
				SELECT id, code, relaunch_of FROM sessions WHERE id = ANY($1::bigint[])
				UNION
				SELECT p.id, p.code, p.relaunch_of FROM sessions p JOIN anc a ON p.id = a.relaunch_of
			)
			SELECT id, code, relaunch_of FROM anc
		`, sids); aErr == nil {
			for aRows.Next() {
				var aid int64
				var acode string
				var aprev *int64
				if aRows.Scan(&aid, &acode, &aprev) == nil {
					codeByID[aid] = acode
					if aprev != nil && *aprev > 0 {
						precedent[aid] = *aprev
					}
				}
			}
			aRows.Close()
		}
	}
	fold := domain.FoldChains(precedent, sids)
	for _, sr := range sList {
		headID := fold.Head[sr.id]
		if headCode := codeByID[headID]; headCode != "" {
			codeToHeadCode[sr.code] = headCode
		}
	}
	return fold, codeByID
}

// loadOverviewSessionCounts batch-loads the per-session message counts (full window plus the
// 10-minute recent window) to avoid N+1 scans.
func (rt *Router) loadOverviewSessionCounts(ctx context.Context, actor domain.Actor, sids []int64, windowStart, recentCutoff time.Time, allTime bool) map[int64][]overviewSessThCount {
	sessCountsByID := make(map[int64][]overviewSessThCount, len(sids))
	if len(sids) > 0 {
		if mRows, mErr := rt.deps.DB.Query(ctx, `
			WITH counts AS (
				SELECT m.author_session, m.thread_id,
				       COUNT(*) AS cnt,
				       COUNT(*) FILTER (WHERE m.created_at >= $4) AS recent_cnt
				FROM messages m
				WHERE m.author_session = ANY($1::bigint[]) AND m.kind != 'system' AND m.deleted_at IS NULL AND m.archived_at IS NULL
				  AND ($5::boolean OR m.created_at >= $2)
				GROUP BY m.author_session, m.thread_id
			)
			SELECT c.author_session, c.thread_id, c.cnt, c.recent_cnt
			FROM counts c
			JOIN threads t ON t.id = c.thread_id
			WHERE `+userSeesThreadSQL("t", "$3")+`
			ORDER BY c.author_session ASC, c.thread_id ASC
		`, sids, windowStart, actor.UserID, recentCutoff, allTime); mErr == nil {
			for mRows.Next() {
				var sid, tid int64
				var c, rc int
				if mRows.Scan(&sid, &tid, &c, &rc) == nil {
					sessCountsByID[sid] = append(sessCountsByID[sid], overviewSessThCount{threadID: tid, count: c, recent: rc})
				}
			}
			mRows.Close()
		}
	}
	return sessCountsByID
}

// accumulateOverviewChainCounts accumulates message counts, recent counts, per-thread counts
// and the earliest started_at per chain head.
func accumulateOverviewChainCounts(sList []overviewSessRow, sessCountsByID map[int64][]overviewSessThCount, fold domain.FoldResult) (headMsgCount, headRecentCount map[int64]int, headThreadCounts map[int64]map[int64]int, headStartedAt map[int64]time.Time) {
	headMsgCount = make(map[int64]int, len(sList))
	headRecentCount = make(map[int64]int, len(sList))
	headThreadCounts = make(map[int64]map[int64]int, len(sList))
	headStartedAt = make(map[int64]time.Time, len(sList))
	for _, sr := range sList {
		headID := fold.Head[sr.id]
		if prevStart, ok := headStartedAt[headID]; !ok || sr.startedAt.Before(prevStart) {
			headStartedAt[headID] = sr.startedAt
		}
		for _, sc := range sessCountsByID[sr.id] {
			headMsgCount[headID] += sc.count
			headRecentCount[headID] += sc.recent
			if headThreadCounts[headID] == nil {
				headThreadCounts[headID] = make(map[int64]int)
			}
			headThreadCounts[headID][sc.threadID] += sc.count
		}
	}
	return headMsgCount, headRecentCount, headThreadCounts, headStartedAt
}

// resolveOverviewForeignSessionNames resolves the public names of the sessions of other
// users (non-human, non-guest agents).
func (rt *Router) resolveOverviewForeignSessionNames(ctx context.Context, actor domain.Actor, sList []overviewSessRow) map[int64]domain.PublicAgentName {
	var foreignSessAgentIDs []int64
	foreignSessByAgent := make(map[int64]int64)
	for _, sr := range sList {
		if sr.ownerUserID != actor.UserID && sr.agentID > 0 && !domain.IsHumanAgentType(sr.agentType) && !domain.IsGuestAgentType(sr.agentType) {
			foreignSessAgentIDs = append(foreignSessAgentIDs, sr.agentID)
			foreignSessByAgent[sr.agentID] = sr.id
		}
	}
	return rt.resolvePublicAgentNames(ctx, foreignSessAgentIDs, foreignSessByAgent)
}

// loadOverviewSessionLevelData loads the level overrides, model choices and requested levels
// of the session owners.
func (rt *Router) loadOverviewSessionLevelData(ctx context.Context, b *overviewSessionBuild, sList []overviewSessRow) {
	sessOwnerIDs := make([]int64, 0, len(sList))
	sessionIDs := make([]int64, 0, len(sList))
	for _, sr := range sList {
		sessionIDs = append(sessionIDs, sr.id)
		if sr.ownerUserID > 0 {
			sessOwnerIDs = append(sessOwnerIDs, sr.ownerUserID)
		}
	}
	b.levelOverridesByOwner = rt.loadUserLevelOverridesByOwners(ctx, sessOwnerIDs)
	b.levelChoicesByOwner = rt.loadUserLevelModelChoicesByOwners(ctx, sessOwnerIDs)
	b.requestedLevels = rt.requestedSessionLevels(ctx, sessionIDs)
}

// buildOverviewSessionEntry emits one node per handoff chain head.
func (b *overviewSessionBuild) buildOverviewSessionEntry(sr overviewSessRow) uiOverviewSession {
	isOwned := sr.ownerUserID == b.actor.UserID
	slot := b.sessionSlot(sr, isOwned)
	msgCnt, recentCnt, thCounts := b.sessionThreadCounts(sr)
	name := sr.role
	if name == "" {
		name = sr.code
	}
	presPtr := b.sessionPresence(sr)
	liveState, answer := b.sessionLiveState(sr, presPtr)
	hasDeliverer := sessionHasActivePushDeliverer(b.now, sr.endedAt, sr.deliverer, sr.delivererAt, sr.heartbeatAt, presPtr)
	warningVal := b.sessionWarningCode(sr, isOwned, hasDeliverer)
	presVal, presNote, lastPulseAt, inTurn := b.sessionPresenceFields(sr, presPtr, isOwned)
	wakeMode := sr.wakeMode
	if wakeMode == "" {
		wakeMode = "push"
	}
	vf := b.sessionViewerFields(sr, isOwned, inTurn)
	sessLiaisons := b.availData.liaisonsBySession[sr.id]
	if sessLiaisons == nil {
		sessLiaisons = make([]uiOverviewSessionLiaison, 0)
	}
	colorHexVal := b.sessionColorHex(sr, isOwned)
	chainCode, handoffCodes, chainStarted := b.sessionChainFields(sr, isOwned)
	sessEntry := uiOverviewSession{
		SessionID:        sr.id,
		Code:             sr.code,
		Role:             nullableStrPtr(sr.role),
		Name:             name,
		Presence:         presVal,
		PresenceNote:     presNote,
		Metrics:          vf.metricsVal,
		Model:            vf.modelVal,
		Effort:           vf.effortVal,
		Level:            vf.levelVal,
		RequestedLevel:   nullableStrPtr(b.requestedLevels[sr.id]),
		InTurn:           inTurn,
		WarningCode:      warningVal,
		AgentHandle:      vf.agentHandleVal,
		AgentName:        vf.agentNameVal,
		OwnerDisplayName: sr.ownerDisplayName,
		IsMine:           isOwned,
		Repo:             vf.repoVal,
		AgentType:        sr.agentType,
		ColorSlot:        slot,
		ColorHex:         colorHexVal,
		Liaisons:         sessLiaisons,
		State:            liveState,
		Answer:           sessionAnswerJSON(answer),
		Hibernated:       sr.hibernated,
		HibernatedAt:     nullableTimeStr(sr.hibernatedAt),
		DeliveryBlocked:  vf.delivBlockedVal,
		Waiting:          nil,
		StartedAt:        chainStarted.UTC().Format(time.RFC3339Nano),
		EndedAt:          nullableTimeStr(sr.endedAt),
		WakeMode:         wakeMode,
		LastPulseAt:      nullableTimeStr(lastPulseAt),
		WaitingUntil:     nil,
		LastSeenAt:       sr.lastSeenAt.UTC().Format(time.RFC3339Nano),
		Messages:         msgCnt,
		Recent:           recentCnt,
		Threads:          thCounts,
		HandedOff:        b.fold.HandedOff[sr.id],
		Chain:            chainCode,
		HandoffCodes:     handoffCodes,
		PublicNameSource: vf.pubSrcVal,
	}
	sessEntry.applyQuadruplet(isOwned, sr.machine, sr.toolAccountID, sr.accountProvider, sr.accountLabel, nil)
	return sessEntry
}

// sessionSlot assigns the repo color slot of an owned session, allocating a fresh one when
// the repo has none yet.
func (b *overviewSessionBuild) sessionSlot(sr overviewSessRow, isOwned bool) int {
	if !isOwned {
		return 0
	}
	if slot, ok := b.repoSlots[sr.repo]; ok {
		return slot
	}
	if sr.repo != "" && sr.repo != "aucun" {
		slot := b.nextSlot
		b.repoSlots[sr.repo] = slot
		b.nextSlot++
		return slot
	}
	return 0
}

// sessionThreadCounts reads the chain head's message counts as a sorted thread list.
func (b *overviewSessionBuild) sessionThreadCounts(sr overviewSessRow) (msgCnt, recentCnt int, thCounts []uiOverviewSessionThread) {
	msgCnt = b.headMsgCount[sr.id]
	recentCnt = b.headRecentCount[sr.id]
	thMap := b.headThreadCounts[sr.id]
	thKeys := make([]int64, 0, len(thMap))
	for tid := range thMap {
		thKeys = append(thKeys, tid)
	}
	sort.Slice(thKeys, func(i, j int) bool { return thKeys[i] < thKeys[j] })
	thCounts = make([]uiOverviewSessionThread, 0, len(thKeys))
	for _, tid := range thKeys {
		thCounts = append(thCounts, uiOverviewSessionThread{ThreadID: tid, Messages: thMap[tid]})
	}
	return msgCnt, recentCnt, thCounts
}

// sessionPresence returns the session's presence, if any.
func (b *overviewSessionBuild) sessionPresence(sr overviewSessRow) *ports.SessionPresence {
	if p, ok := b.presences[sr.id]; ok {
		cp := p
		return &cp
	}
	return nil
}

// sessionLiveState computes the answer rule's verdict and updates the live-state counts. A
// hibernated session sleeps awaiting wake-up: it is neither busy, listening nor unreachable —
// unless its subscription cannot serve it, which the answer rule decides (#895).
func (b *overviewSessionBuild) sessionLiveState(sr overviewSessRow, presPtr *ports.SessionPresence) (string, domain.SessionAnswer) {
	_, hasOutage := b.toolOutages[toolOutageKey{
		machineID: sr.machineID,
		tool:      strings.ToLower(strings.TrimSpace(sr.agentType)),
	}]
	answer := sessionAnswer(b.now, answerInputFor(sessionLiveStateInput{
		EndedAt: sr.endedAt, Deliverer: sr.deliverer, HeartbeatAt: sr.heartbeatAt,
		LastSeenAt: &sr.lastSeenAt, Presence: presPtr,
		HasDisconnection: hasOutage, DeliveryBlocked: derefStrPtr(sr.delivBlocked),
		Hibernated: sr.hibernated,
	}, b.deliveryStates[sr.id]))
	liveState := answer.State
	if sr.endedAt == nil && !sr.hibernated {
		switch liveState {
		case "busy", "working":
			*b.busy++
		case "listening":
			*b.listening++
		case "unreachable", domain.SessionStateWillNotAnswer:
			*b.silent++
		}
	}
	return liveState, answer
}

// sessionWarningCode: the no-active-deliverer warning of an owned live session.
func (b *overviewSessionBuild) sessionWarningCode(sr overviewSessRow, isOwned, hasDeliverer bool) *string {
	if isOwned && sr.endedAt == nil && !sr.hibernated && !hasDeliverer {
		return ptrOf(string(domain.NoticeNoPushDeliverer))
	}
	return nil
}

// sessionPresenceFields extracts the presence fields of the entry.
func (b *overviewSessionBuild) sessionPresenceFields(sr overviewSessRow, presPtr *ports.SessionPresence, isOwned bool) (presVal, presNote *string, lastPulseAt *time.Time, inTurn *bool) {
	if presPtr != nil {
		presVal = nullableStrPtr(presPtr.Presence)
		if isOwned {
			presNote = nullableStrPtr(presPtr.PresenceNote)
		}
		lastPulseAt = presPtr.LastPulseAt
		inTurn = presPtr.InTurn
	}
	return presVal, presNote, lastPulseAt, inTurn
}

// overviewSessionViewer holds the owned/foreign-dependent fields of a session entry.
type overviewSessionViewer struct {
	metricsVal      sessionMetricsView
	modelVal        *string
	effortVal       *string
	levelVal        *string
	agentHandleVal  string
	agentNameVal    string
	pubSrcVal       *string
	repoVal         string
	delivBlockedVal *string
}

// sessionViewerFields fills the fields that depend on whether the viewer owns the session:
// owner-private machine/subscription details never reach a foreign session.
func (b *overviewSessionBuild) sessionViewerFields(sr overviewSessRow, isOwned bool, inTurn *bool) overviewSessionViewer {
	var vf overviewSessionViewer
	if isOwned {
		vf.metricsVal = buildSessionMetricsView(b.now, SessionMetricsInput{
			Model:          sr.model,
			AgentType:      sr.agentType,
			ContextUsed:    sr.ctxUsed,
			ContextMax:     sr.ctxMax,
			Nature:         sr.mNature,
			State:          sr.mState,
			Reason:         sr.mReason,
			MeasuredAt:     sr.mMeasuredAt,
			MeasuredFor:    sr.mMeasuredFor,
			EndedAt:        sr.endedAt,
			InTurn:         inTurn,
			LastSeenAt:     &sr.lastSeenAt,
			DeclaredModels: lookupDeclaredModelsForSession(b.declaredModels, sr.machineID, sr.agentType),
		})
		vf.modelVal = sr.model
		vf.effortVal = sr.reasoning
		vf.levelVal = resolvedSessionLevelPtr(sr.agentType, sr.model, effortStringFromVal(sr.reasoning), b.levelChoicesByOwner[sr.ownerUserID], b.levelOverridesByOwner[sr.ownerUserID])
		vf.agentHandleVal = sr.handle
		vf.agentNameVal = sr.agentName
		vf.repoVal = sr.repo
		vf.delivBlockedVal = sr.delivBlocked
		return vf
	}
	if pn, ok := b.foreignSessPubNames[sr.agentID]; ok {
		vf.agentHandleVal = pn.Name
		vf.agentNameVal = pn.Name
		vf.pubSrcVal = &pn.Source
	} else {
		pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
			OwnerDisplayName: sr.ownerDisplayName,
			AgentType:        sr.agentType,
		})
		vf.agentHandleVal = pn.Name
		vf.agentNameVal = pn.Name
		vf.pubSrcVal = &pn.Source
	}
	vf.repoVal = ""
	return vf
}

// sessionColorHex returns the custom repo color of an owned session, when set.
func (b *overviewSessionBuild) sessionColorHex(sr overviewSessRow, isOwned bool) *string {
	if isOwned {
		if c, ok := b.repoColors[sr.repo]; ok {
			return &c
		}
	}
	return nil
}

// sessionChainFields resolves the chain code, the folded handoff codes and the chain start.
func (b *overviewSessionBuild) sessionChainFields(sr overviewSessRow, isOwned bool) (chainCode string, handoffCodes []string, chainStarted time.Time) {
	handoffCodes = make([]string, 0)
	if isOwned {
		chainCode = b.codeByID[b.fold.Root[sr.id]]
		if chainCode == "" {
			chainCode = sr.code
		}
		foldedIDs := b.fold.Folded[sr.id]
		handoffCodes = make([]string, 0, len(foldedIDs))
		for _, fid := range foldedIDs {
			if fc := b.codeByID[fid]; fc != "" {
				handoffCodes = append(handoffCodes, fc)
			}
		}
	}
	chainStarted = b.headStartedAt[sr.id]
	if chainStarted.IsZero() {
		chainStarted = sr.startedAt
	}
	return chainCode, handoffCodes, chainStarted
}
