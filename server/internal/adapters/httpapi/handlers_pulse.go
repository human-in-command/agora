package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type pulseSessionContext struct {
	now            time.Time
	isOwned        bool
	agentType      string
	machineID      int64
	thCount        int
	hasOutage      bool
	discoObj       *pulseDisconnectionJSON
	presences      map[int64]ports.SessionPresence
	sessSpaces     map[int64]domain.SpaceSet
	declaredModels map[machineToolKey][]DeclaredModelWindow
	// One grouped read for the whole pulse (#895): the subscription each session
	// draws on.
	deliveryStates map[int64]domain.DeliverySessionState
}

func rankPulseAgentState(states []string) string {
	order := []string{"listening", "busy", domain.SessionStateWillNotAnswer, "hibernated", "unreachable", "inactive"}
	present := make(map[string]struct{}, len(states))
	for _, st := range states {
		present[st] = struct{}{}
	}
	for _, candidate := range order {
		if _, ok := present[candidate]; ok {
			return candidate
		}
	}
	return "no_session"
}

func deliveryBlockedToJSON(reason *string, since *time.Time) *pulseDeliveryBlockedJSON {
	if reason == nil || strings.TrimSpace(*reason) == "" {
		return nil
	}
	return &pulseDeliveryBlockedJSON{
		Reason: strings.TrimSpace(*reason),
		Since:  nullableTime(since),
	}
}
func (rt *Router) handlePulseParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machineFilter := strings.TrimSpace(r.URL.Query().Get("machine"))
	agentFilter := strings.TrimSpace(r.URL.Query().Get("agent"))
	limit := parsePulseLimit(r.URL.Query().Get("limit"))

	items := make([]pulseAgentItemJSON, 0)
	byMachine := make(map[string]*pulseMachineJSON)
	machOrder := make([]string, 0)

	if rt.deps.DB != nil && rt.deps.Sessions != nil {
		if snap, err := rt.deps.Sessions.GetPulseSnapshot(r.Context(), actor.PlatformAdmin, actor.UserID); err == nil {
			items, byMachine, machOrder = rt.assemblePulseItems(r.Context(), actor, contextMode, machineFilter, agentFilter, now, snap)
		}
	}

	total := len(items)
	hasMore := false
	if limit > 0 && len(items) > limit {
		items = items[:limit]
		hasMore = true
	}
	machinesOut := make([]pulseMachineJSON, 0, len(machOrder))
	for _, m := range machOrder {
		machinesOut = append(machinesOut, *byMachine[m])
	}
	WriteJSON(w, http.StatusOK, pulseResponseJSON{
		Items:          items,
		Total:          total,
		HasMore:        hasMore,
		NextCursor:     nil,
		Machines:       machinesOut,
		WindowS:        45,
		ExpireAfterH:   720,
		SessionsByType: pulseSessionsByTypeJSON{ZCode: pulseZCodeSessionLimitsJSON{InactiveAfterMin: 60.0, ExpireAfterH: 720.0}},
	})
}
func parsePulseLimit(raw string) int {
	rawLimit := strings.TrimSpace(raw)
	if rawLimit == "" {
		return 0
	}
	if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
		return n
	}
	return 0
}

func (rt *Router) assemblePulseItems(ctx context.Context, actor domain.Actor, contextMode, machineFilter, agentFilter string, now time.Time, snap app.PulseSnapshot) ([]pulseAgentItemJSON, map[string]*pulseMachineJSON, []string) {
	items := make([]pulseAgentItemJSON, 0, len(snap.Agents))
	byMachine := make(map[string]*pulseMachineJSON)
	machOrder := make([]string, 0)

	declaredModels := loadInstallationDeclaredModels(ctx, rt.deps.DB, snap.MachineIDs)
	thCountByAgent := rt.countPulseAgentThreads(ctx, actor.UserID, contextMode, snap)
	endedCountByAgent := rt.countPulseEndedSessions(ctx, actor.UserID, contextMode, snap)

	var presences map[int64]ports.SessionPresence
	if rt.deps.Orchestration != nil && len(snap.AllOpenSessionIDs) > 0 {
		presences = rt.deps.Orchestration.GetSessionPresences(ctx, snap.AllOpenSessionIDs)
	}
	toolOutages := rt.loadActiveToolOutages(ctx, snap.MachineIDs, now)
	sessSpaces := rt.loadSessionSpaces(ctx, actor.UserID, snap.AllOpenSessionIDs)
	deliveryStates := rt.loadAnswerReadings(ctx, snap.AllOpenSessionIDs)
	// Space filter. An own session: its project's spaces. Another user's
	// session: like the Network view, it stays while it takes part in no thread or in
	// one thread of the visible space.
	var foreignVisible map[int64]bool
	if contextMode != domain.SpaceKeyAll {
		foreignVisible = rt.pulseForeignSessionsVisible(ctx, actor.UserID, snap.AllOpenSessionIDs, contextMode)
	}

	for _, ar := range snap.Agents {
		isOwned := ar.OwnerUserID == actor.UserID
		if !matchesPulseFilters(ar, isOwned, machineFilter, agentFilter) {
			continue
		}
		psList, keep := filterPulseOpenSessions(snap.OpenSessionsByAgent[ar.ID], contextMode, isOwned, sessSpaces, foreignVisible)
		if !keep {
			continue
		}
		if isOwned {
			machOrder = recordPulseMachineAgent(byMachine, machOrder, ar)
		}

		outage, hasOutage := toolOutages[toolOutageKey{
			machineID: ar.MachineID,
			tool:      strings.ToLower(strings.TrimSpace(ar.AgentType)),
		}]
		var discoObj *pulseDisconnectionJSON
		if hasOutage && isOwned {
			discoObj = &pulseDisconnectionJSON{Text: outage.Text, Since: nullableTime(outage.Since), Tool: outage.Tool, Machine: outage.Machine}
		}
		thCount := thCountByAgent[ar.ID]

		sctx := pulseSessionContext{
			now:            now,
			isOwned:        isOwned,
			agentType:      ar.AgentType,
			machineID:      ar.MachineID,
			thCount:        thCount,
			hasOutage:      hasOutage,
			discoObj:       discoObj,
			presences:      presences,
			sessSpaces:     sessSpaces,
			declaredModels: declaredModels,
			deliveryStates: deliveryStates,
		}
		sessList := make([]pulseSessionJSON, 0, len(psList))
		sessStates := make([]string, 0, len(psList))
		for _, pr := range psList {
			sessJSON, liveState := buildPulseSessionJSON(pr, sctx)
			sessStates = append(sessStates, liveState)
			if isOwned && (liveState == "listening" || liveState == "busy") {
				byMachine[ar.Machine].Listening++
			}
			sessList = append(sessList, sessJSON)
		}

		items = append(items, buildPulseAgentItem(ar, isOwned, thCount, endedCountByAgent[ar.ID], sessList, sessStates))
	}
	return items, byMachine, machOrder
}
func (rt *Router) countPulseAgentThreads(ctx context.Context, userID int64, contextMode string, snap app.PulseSnapshot) map[int64]int {
	counts := make(map[int64]int, len(snap.Agents))
	if len(snap.ThreadPairs) == 0 {
		return counts
	}
	// The Work / Personal filter: only the threads of the visible context count.
	var tctx map[int64]threadContext
	if contextMode != domain.SpaceKeyAll {
		tctx = rt.loadThreadContexts(ctx, userID, snap.ThreadIDs)
	}
	for _, pr := range snap.ThreadPairs {
		if tctx == nil || domain.SpaceSetVisible(tctx[pr.ThreadID].spaces, contextMode) {
			counts[pr.AgentID]++
		}
	}
	return counts
}

func (rt *Router) countPulseEndedSessions(ctx context.Context, userID int64, contextMode string, snap app.PulseSnapshot) map[int64]int {
	counts := make(map[int64]int, len(snap.Agents))
	if len(snap.EndedPairs) == 0 {
		return counts
	}
	// The Work / Personal filter: only the ended sessions of the visible context count.
	var sspaces map[int64]domain.SpaceSet
	if contextMode != domain.SpaceKeyAll {
		sspaces = rt.loadSessionSpaces(ctx, userID, snap.EndedSessionIDs)
	}
	for _, pr := range snap.EndedPairs {
		if sspaces == nil || domain.SpaceSetVisible(sspaces[pr.SessionID], contextMode) {
			counts[pr.AgentID]++
		}
	}
	return counts
}

func matchesPulseFilters(ar ports.PulseAgentRow, isOwned bool, machineFilter, agentFilter string) bool {
	if machineFilter != "" {
		if !isOwned || !strings.EqualFold(ar.Machine, machineFilter) {
			return false
		}
	}
	if agentFilter != "" {
		matched := strings.EqualFold(ar.Name, agentFilter) ||
			(isOwned && strings.EqualFold(ar.Handle, agentFilter))
		if !matched {
			return false
		}
	}
	return true
}

func filterPulseOpenSessions(
	psList []ports.PulseOpenSessionRow,
	contextMode string,
	isOwned bool,
	sessSpaces map[int64]domain.SpaceSet,
	foreignVisible map[int64]bool,
) ([]ports.PulseOpenSessionRow, bool) {
	if contextMode == domain.SpaceKeyAll || len(psList) == 0 {
		return psList, true
	}
	kept := psList[:0:0]
	for _, pr := range psList {
		if isOwned && domain.SpaceSetVisible(sessSpaces[pr.SessionID], contextMode) ||
			!isOwned && foreignVisible[pr.SessionID] {
			kept = append(kept, pr)
		}
	}
	// An agent left with none of its sessions goes, and counts nowhere.
	if len(kept) == 0 {
		return nil, false
	}
	return kept, true
}

func recordPulseMachineAgent(byMachine map[string]*pulseMachineJSON, machOrder []string, ar ports.PulseAgentRow) []string {
	if _, ok := byMachine[ar.Machine]; !ok {
		machOrder = append(machOrder, ar.Machine)
		byMachine[ar.Machine] = &pulseMachineJSON{
			Machine:   ar.Machine,
			Kind:      ar.MachineKind,
			Agents:    []string{},
			Listening: 0,
		}
	}
	byMachine[ar.Machine].Agents = append(byMachine[ar.Machine].Agents, ar.Handle)
	return machOrder
}

type pulsePresenceFields struct {
	lastPulseAt *time.Time
	pulseState  any
	presVal     any
	presNote    any
	presAt      *time.Time
	inTurn      *bool
}

func extractPulsePresence(presPtr *ports.SessionPresence, isOwned bool) pulsePresenceFields {
	if presPtr == nil {
		return pulsePresenceFields{}
	}
	f := pulsePresenceFields{lastPulseAt: presPtr.LastPulseAt, presAt: presPtr.PresenceAt, inTurn: presPtr.InTurn}
	if presPtr.PulseState != "" {
		f.pulseState = presPtr.PulseState
	}
	if presPtr.Presence != "" {
		f.presVal = presPtr.Presence
	}
	if isOwned && presPtr.PresenceNote != "" {
		f.presNote = presPtr.PresenceNote
	}
	return f
}

func buildPulseSessionJSON(pr ports.PulseOpenSessionRow, sctx pulseSessionContext) (pulseSessionJSON, string) {
	var (
		liveState    string
		hasDeliverer bool
		effMode      string
		wakeupMode   string
		wakeupSource string
		wakeupReason string
		pf           pulsePresenceFields
	)
	var presPtr *ports.SessionPresence
	if p, ok := sctx.presences[pr.SessionID]; ok {
		cp := p
		presPtr = &cp
	}
	subscription := sctx.deliveryStates[pr.SessionID]
	answer := sessionAnswer(sctx.now, sessionLiveStateInput{
		Deliverer: pr.Deliverer, HeartbeatAt: pr.HeartbeatAt, LastSeenAt: &pr.LastSeenAt,
		Presence: presPtr, HasDisconnection: sctx.hasOutage, DeliveryBlocked: derefStrPtr(pr.DeliveryBlocked),
		Hibernated: pr.Hibernated, Suspended: subscription.Suspended,
		CreditPaused: subscription.CreditPaused, CreditPausedUntil: subscription.CreditPausedUntil,
	})
	liveState = answer.State
	if pr.Hibernated {
		hasDeliverer = true
		effMode = "on_message"
		wakeupMode = "on_message"
		wakeupSource = "handoff"
		wakeupReason = "hibernated — wakes on a human message, a request, a reply or a mention, or an invite"
	} else {
		hasDeliverer = pr.Deliverer != nil && *pr.Deliverer == "connector"
		effMode, wakeupReason = "poll", "no active push deliverer"
		if hasDeliverer && pr.WakeMode == "push" {
			effMode, wakeupReason = "push", "delivered by connector"
		}
		wakeupMode = pr.WakeMode
		wakeupSource = "declaration"
		pf = extractPulsePresence(presPtr, sctx.isOwned)
	}
	sessKeyVal, pidVal, cwdVal := "", (*int)(nil), (*string)(nil)
	var metricsVal, delivererVal any
	var delivBlockedVal *pulseDeliveryBlockedJSON
	if sctx.isOwned {
		sessKeyVal, pidVal, cwdVal = pr.SessionKey, pr.PID, pr.CWD
		if !pr.Hibernated {
			delivBlockedVal = deliveryBlockedToJSON(pr.DeliveryBlocked, pr.DeliveryBlockedAt)
			delivererVal = pr.Deliverer
		}
		metricsVal = buildSessionMetricsView(sctx.now, SessionMetricsInput{
			Model: pr.Model, AgentType: sctx.agentType, ContextUsed: pr.ContextUsed, ContextMax: pr.ContextMax,
			Nature: pr.MetricNature, State: pr.MetricState, Reason: pr.MetricReason,
			MeasuredAt: pr.MetricMeasuredAt, MeasuredFor: pr.MetricMeasuredFor, InTurn: pf.inTurn,
			LastSeenAt: &pr.LastSeenAt, DeclaredModels: lookupDeclaredModelsForSession(sctx.declaredModels, sctx.machineID, sctx.agentType),
		})
	}
	out := pulseSessionJSON{
		SessionID:       pr.SessionID,
		Code:            pr.Code,
		Role:            nullableString(pr.Role),
		State:           liveState,
		InTurn:          pf.inTurn,
		WakeMode:        pr.WakeMode,
		EffectiveMode:   effMode,
		Wakeup:          pulseWakeupJSON{Mode: wakeupMode, Source: wakeupSource, Yes: hasDeliverer, Reason: wakeupReason},
		Adapter:         pr.Adapter,
		SessionKey:      sessKeyVal,
		StartedAt:       pr.StartedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:      pr.LastSeenAt.UTC().Format(time.RFC3339Nano),
		LastPulseAt:     nullableTime(pf.lastPulseAt),
		PulseState:      pf.pulseState,
		WaitingUntil:    nil,
		Deliverer:       delivererVal,
		LastReadAt:      nil,
		ThreadsListened: sctx.thCount,
		RelaunchOf:      nil,
		RelaunchState:   "none",
		RelaunchOfCode:  nil,
		PID:             pidVal,
		CWD:             cwdVal,
		Presence:        pf.presVal,
		PresenceNote:    pf.presNote,
		PresenceAt:      nullableTime(pf.presAt),
		Metrics:         metricsVal,
		End:             nil,
		Disconnection:   sctx.discoObj,
		DeliveryBlocked: delivBlockedVal,
		Answer:          pulseAnswerFrom(answer),
		Spaces:          nonNilStrings(sctx.sessSpaces[pr.SessionID].Keys),
		AllSpaces:       sctx.sessSpaces[pr.SessionID].AllSpaces,
	}
	if pr.Hibernated {
		handoffState := pr.HandoffState
		if handoffState == "" {
			handoffState = "hibernated"
		}
		hibernated := true
		out.Hibernated = &hibernated
		out.Handoff = &pulseHandoffStateJSON{State: handoffState}
	}
	applyPulseOwnedQuadruplet(&out, sctx.isOwned, "", pr.ToolAccountID, pr.AccountProvider, pr.AccountLabel, pr.Model)
	return out, liveState
}
func buildPulseAgentItem(ar ports.PulseAgentRow, isOwned bool, thCount, endedCount int, sessList []pulseSessionJSON, sessStates []string) pulseAgentItemJSON {
	handleVal := ar.Handle
	machVal := ar.Machine
	repoVal := ar.Repo
	if !isOwned {
		handleVal = ar.Name
		machVal = ""
		repoVal = ""
	}
	return pulseAgentItemJSON{
		Handle:          handleVal,
		Name:            ar.Name,
		Machine:         machVal,
		AgentType:       ar.AgentType,
		Repo:            repoVal,
		CreatedAt:       ar.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:      ar.LastSeenAt.UTC().Format(time.RFC3339Nano),
		State:           rankPulseAgentState(sessStates),
		ThreadsListened: thCount,
		Sessions:        sessList,
		SessionsEnded:   endedCount,
	}
}
