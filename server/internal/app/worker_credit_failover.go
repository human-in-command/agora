package app

// Worker credit failover tick and owner credit evaluation.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// RunCreditFailoverTick evaluates unavailable subscriptions per owner (exhausted
// credit, human suspension, or repeated launch failures), posts alerts when a
// session waits, and triggers at most one automatic cross-tool switch per owner
// per tick. Dormant sessions are never woken or alerted.
func (s *WorkerService) RunCreditFailoverTick(ctx context.Context) (int, error) {
	var (
		totalEffects  int
		threadEvents  []pendingThreadEvent
		machineEvents []pendingMachineEvent
	)
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "credit_failover", lockKeyCreditFailover, func(lockCtx context.Context) error {
		owners, err := s.repo.ListToolAccountOwners(lockCtx)
		if err != nil {
			return err
		}
		for _, ownerID := range owners {
			n, te, me, err := s.evaluateOwnerCreditFailover(lockCtx, ownerID, now)
			if err != nil {
				s.logger.Warn("credit failover evaluation failed for owner",
					slog.Int64("owner_user_id", ownerID),
					slog.String("error", err.Error()),
				)
				continue
			}
			totalEffects += n
			threadEvents = append(threadEvents, te...)
			machineEvents = append(machineEvents, me...)
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, threadEvents, now)
	s.publishMachineEvents(ctx, machineEvents, now)
	return totalEffects, nil
}

func (s *WorkerService) evaluateOwnerCreditFailover(
	ctx context.Context,
	ownerID int64,
	now time.Time,
) (int, []pendingThreadEvent, []pendingMachineEvent, error) {
	inputs, err := s.loadCreditFailoverInputs(ctx, ownerID, now)
	if err != nil {
		return 0, nil, nil, err
	}
	if inputs == nil {
		return 0, nil, nil, nil
	}
	effects, machineEvents := s.wakeCreditResetMachines(ctx, ownerID, inputs, now)
	var threadEvents []pendingThreadEvent
	blocked := s.collectCreditBlockedSessions(ctx, ownerID, inputs, now)
	if len(blocked) == 0 {
		return effects, threadEvents, machineEvents, nil
	}
	arbiterCtx := s.buildCreditFailoverArbiter(ctx, ownerID, inputs, now)
	switches := 0
	for _, c := range blocked {
		idle, idleKnown := creditSessionIdle(inputs.presences[c.sess.SessionID])
		switchHistory := domain.CreditSwitchHistory{
			// Once per lineage prevents back and forth on quota or launch failures.
			// A suspension is a human act and never targets a suspended subscription.
			LineageSwitched:    c.sess.CreditSwitchedLineage && c.cause != domain.UnavailableCauseSuspended,
			LaunchedByAgora:    c.sess.LaunchedByAgora,
			AlreadyRelayed:     c.sess.AlreadyRelayed,
			AbandonedAutoCount: c.sess.AbandonedAutoCount,
			LastAbandonedAt:    c.sess.LastAbandonedAt,
		}
		// #1007: the requester launched the same work again in the same thread
		// under the same role — the failed session is ended, not relayed.
		if domain.DuplicateRelaunch(s.countLaterThreadLaunches(ctx, ownerID, c.sess), c.sess.NeverWorked) {
			me, endErr := s.endDuplicateRelaunchSession(ctx, c, now)
			if endErr != nil {
				s.logger.Warn("credit failover: could not end a duplicate relaunch",
					slog.Int64("session_id", c.sess.SessionID),
					slog.String("error", endErr.Error()),
				)
				continue
			}
			if me != nil {
				machineEvents = append(machineEvents, *me)
			}
			effects++
			continue
		}
		targetInst, target := s.selectCreditFailoverTarget(ctx, c, inputs, arbiterCtx, switchHistory, now)
		var chosenTarget *domain.ArbitrationChoice
		if targetInst != nil {
			chosenTarget = &domain.ArbitrationChoice{Model: target}
		}
		// Two sessions never work in the same files at once: without proof that this
		// one is between two turns, it is not switched. When the circuit breaker
		// decides to pause (no healthy target or lineage already relayed), post the
		// deduplicated pause line and leave the session paused cleanly.
		if domain.DecideCreditSwitchAction(switchHistory, chosenTarget, now) == domain.CreditSwitchActionPause || !idleKnown {
			if c.cause == domain.UnavailableCauseLaunchFailures {
				continue
			}
			n, events := s.postCreditAlert(ctx, c.sess, c.provider, c.window, c.suspendedAt, inputs.heldMessages[c.sess.SessionID].ThreadIDs, c.project, now)
			effects += n
			threadEvents = append(threadEvents, events...)
			continue
		}
		if !idle || switches >= 1 ||
			(c.sess.LastGlobalAutoAt != nil && now.Before(c.sess.LastGlobalAutoAt.Add(time.Minute))) {
			continue // next tick
		}
		act, err := s.executeCreditSwitch(ctx, ownerID, c, targetInst, target, now, inputs, arbiterCtx)
		if err != nil {
			s.logger.Warn("credit switch failed",
				slog.Int64("session_id", c.sess.SessionID),
				slog.String("error", err.Error()),
			)
			continue
		}
		switches++
		effects++
		machineEvents = append(machineEvents, pendingMachineEvent{
			MachineID: c.sess.MachineID,
			EventType: "action.created",
			Payload: map[string]any{
				"action_id":  act.ID,
				"machine_id": c.sess.MachineID,
				"type":       act.Type,
			},
		})
	}
	return effects, threadEvents, machineEvents, nil
}

// creditBlockedSession is a session stopped by an unavailable subscription.
type creditBlockedSession struct {
	sess           ports.WorkerCreditSession
	tool           string
	provider       string
	cause          domain.UnavailableCause
	window         domain.QuotaWindow // exhausted, when cause == UnavailableCauseExhausted
	suspendedAt    *time.Time
	handoffWaiting bool
	// project holds the data marks of the session's project; unread, the session
	// is not switched.
	project    domain.ProjectMarks
	projectErr error
}

// collectCreditBlockedSessions collects the sessions stopped by an unavailable
// subscription (exhausted credit, human suspension, or repeated launch
// failures) while something awaits them, waiting handoffs first.
func (s *WorkerService) collectCreditBlockedSessions(ctx context.Context, ownerID int64, inputs *creditFailoverInputs, now time.Time) []creditBlockedSession {
	var blocked []creditBlockedSession
	for _, sess := range inputs.sessions {
		if c, ok := s.classifyCreditBlockedSession(ctx, sess, ownerID, inputs, now); ok {
			blocked = append(blocked, c)
		}
	}
	sortCreditBlockedSessions(blocked)
	return blocked
}

// classifyCreditBlockedSession reports whether one open session is blocked by
// an unavailable subscription while something awaits it.
func (s *WorkerService) classifyCreditBlockedSession(ctx context.Context, sess ports.WorkerCreditSession, ownerID int64, inputs *creditFailoverInputs, now time.Time) (creditBlockedSession, bool) {
	tool := inferSessionTool(sess.Adapter, sess.AgentType)
	prov := resolveSessionCreditProvider(sess, tool, inputs.installations, inputs.accounts, inputs.accountByID)
	if prov == "" {
		return creditBlockedSession{}, false
	}
	provKey := prov
	c := creditBlockedSession{sess: sess, tool: tool, provider: prov}
	if at, ok := inputs.suspensions[provKey]; ok {
		c.cause = domain.UnavailableCauseSuspended
		c.suspendedAt = &at
	} else if window := domain.CreditExhausted(inputs.quotasByProv[prov], domain.ScopesForModel(tool, sess.Model, prov), now); window != nil {
		c.cause = domain.UnavailableCauseExhausted
		c.window = *window
	} else if _, ok := inputs.failingProviders[provKey]; ok {
		c.cause = domain.UnavailableCauseLaunchFailures
	} else {
		return creditBlockedSession{}, false
	}
	c.handoffWaiting = sess.HasActiveHandoff && sess.ActiveHandoffID != nil && sess.ActiveHandoffState == domain.HandoffStateNote
	if sess.HasPendingTerminate || (sess.HasActiveHandoff && !c.handoffWaiting) {
		return creditBlockedSession{}, false // already leaving
	}
	// #1007 C: the emergency relay leaves the sessions of a running launch chain
	// alone — the chain already answers the failure with its next launch.
	if sess.ChainRunning {
		return creditBlockedSession{}, false
	}
	awaited := domain.MessageAwaitsSession(sess.WaitingSince, now)
	if c.cause == domain.UnavailableCauseSuspended {
		awaited = domain.MessageHeldBySuspension(inputs.heldMessages[sess.SessionID].Since, *c.suspendedAt)
	}
	if !c.handoffWaiting && !awaited {
		return creditBlockedSession{}, false
	}
	c.project, c.projectErr = s.sessionProjectMarks(ctx, ownerID, sess.SessionID)
	if c.projectErr != nil {
		s.logger.Warn("credit switch: project marks unreadable, the session is not switched",
			slog.Int64("session_id", sess.SessionID),
			slog.String("error", c.projectErr.Error()),
		)
	}
	// A subscription kept for manual use says nothing when it runs out or fails
	// launches, unless a client project has no other one.
	if c.cause != domain.UnavailableCauseSuspended && !c.project.ClientZDR && inputs.manualOnly[prov] {
		return creditBlockedSession{}, false
	}
	return c, true
}

// sortCreditBlockedSessions puts waiting handoffs first, then the sessions a
// human works with.
func sortCreditBlockedSessions(blocked []creditBlockedSession) {
	sort.SliceStable(blocked, func(i, j int) bool {
		prio := func(c creditBlockedSession) int {
			switch {
			case c.handoffWaiting:
				return 0
			case c.sess.HasHumanThread:
				return 1
			default:
				return 2
			}
		}
		pi, pj := prio(blocked[i]), prio(blocked[j])
		if pi != pj {
			return pi < pj
		}
		return blocked[i].sess.SessionID > blocked[j].sess.SessionID
	})
}

// creditFailoverArbiterContext holds the arbiter setup for one evaluation.
type creditFailoverArbiterContext struct {
	arbiter             domain.Arbiter
	quotaAccounts       map[string]domain.QuotaAccount
	lastSwitchByProv    map[string]time.Time
	targetInstallations []domain.Installation
	activeByAccount     map[int64]int
}

// buildCreditFailoverArbiter builds the arbiter and target context for an owner.
func (s *WorkerService) buildCreditFailoverArbiter(ctx context.Context, ownerID int64, inputs *creditFailoverInputs, now time.Time) creditFailoverArbiterContext {
	quotaAccounts := make(map[string]domain.QuotaAccount, len(inputs.quotasByProv))
	for prov, windows := range inputs.quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, windows, now)
	}
	arbiter := domain.NewDefaultArbiter()
	arbiter.ManualOnly = inputs.manualOnly
	arbiter.Suspended = domain.SuspendedProviders(inputs.accounts)
	arbiter.Unknown = domain.UnknownFillings(inputs.accounts, inputs.quotas, now)
	arbiter.Weights = domain.LaunchWeights(inputs.accounts)
	arbiter.PreferredTools = domain.PreferredToolsOf(inputs.accounts)
	// free subscriptions without a reading take turns (#970)
	if lastLaunchReader, ok := s.repo.(interface {
		ListProviderLastLaunches(ctx context.Context, ownerUserID int64) ([]domain.ProviderLastLaunch, error)
	}); ok {
		if launches, lErr := lastLaunchReader.ListProviderLastLaunches(ctx, ownerID); lErr == nil {
			arbiter.LastLaunch = domain.LastLaunchByProvider(launches)
		}
	}
	arbiter.AccountTiers = domain.BillingTiersOf(inputs.accounts)
	arbiter.QuotaPaused = domain.QuotaPausedProviders(inputs.accounts, now)
	var activeByAccount map[int64]int
	hasLocal := false
	for _, acc := range inputs.accounts {
		if domain.EffectiveAccountBillingTier(acc) == domain.BillingTierLocal {
			hasLocal = true
			break
		}
	}
	if hasLocal {
		if sessReader, ok := s.repo.(interface {
			ListOpenSessionsForArbitration(ctx context.Context, ownerUserID int64) ([]domain.ArbitrationSession, error)
		}); ok {
			if openSessions, sessErr := sessReader.ListOpenSessionsForArbitration(ctx, ownerID); sessErr == nil {
				activeByAccount = domain.CountActiveSessionsByAccount(openSessions)
			}
		}
	}
	arbiter.LocalUnavailable = domain.LocalUnavailableOf(inputs.installations, inputs.accounts, activeByAccount)
	// A suspended account is never a failover target.
	targetInstallations := domain.WithoutSuspendedInstallations(inputs.installations, inputs.accounts)
	var lastSwitchByProv map[string]time.Time
	if recentSwitches, swErr := s.repo.ListRecentCreditSwitches(ctx, ownerID, now.Add(-domain.CreditTargetCooldown)); swErr == nil {
		lastSwitchByProv = domain.LatestCreditSwitchByProvider(recentSwitches, now)
	}
	return creditFailoverArbiterContext{
		arbiter:             arbiter,
		quotaAccounts:       quotaAccounts,
		lastSwitchByProv:    lastSwitchByProv,
		targetInstallations: targetInstallations,
		activeByAccount:     activeByAccount,
	}
}

// countLaterThreadLaunches counts the launches the requester made again in the
// blocked session's origin thread under its role, after the session started
// (#1007). Without an origin thread or a role there is nothing to compare.
func (s *WorkerService) countLaterThreadLaunches(ctx context.Context, ownerID int64, sess ports.WorkerCreditSession) int {
	if sess.LaunchOriginThreadID == nil || *sess.LaunchOriginThreadID <= 0 || strings.TrimSpace(sess.Role) == "" {
		return 0
	}
	exclude := int64(0)
	if spawnAct, err := s.repo.FindSpawnActionForSession(ctx, sess.SessionID, sess.MachineID, sess.SessionKey); err == nil {
		exclude = spawnAct.ID
	}
	n, err := s.repo.CountLaterThreadLaunches(ctx, ownerID, *sess.LaunchOriginThreadID, sess.Role, sess.StartedAt, exclude)
	if err != nil {
		s.logger.Warn("credit failover: later thread launches unreadable, no duplicate assumed",
			slog.Int64("session_id", sess.SessionID),
			slog.String("error", err.Error()),
		)
		return 0
	}
	return n
}

// endDuplicateRelaunchSession ends a failed session whose work was launched again in
// the same thread (#1007): a terminate action on its machine, and a line in the
// origin thread saying why.
func (s *WorkerService) endDuplicateRelaunchSession(ctx context.Context, c creditBlockedSession, now time.Time) (*pendingMachineEvent, error) {
	sess := c.sess
	var parentActionID *int64
	var spawnActPtr *domain.Action
	if spawnAct, err := s.repo.FindSpawnActionForSession(ctx, sess.SessionID, sess.MachineID, sess.SessionKey); err == nil {
		id := spawnAct.ID
		parentActionID = &id
		cp := spawnAct
		spawnActPtr = &cp
	}
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	params, _ := json.Marshal(buildTerminateActionParams(terminatePayloadInput{
		MachineID:  sess.MachineID,
		SessionID:  sess.SessionID,
		Tool:       c.tool,
		SessionKey: sess.SessionKey,
		Code:       sess.Code,
		CWD:        sess.CWD,
		Reason:     "the same work was launched again in the same thread",
		SpawnAct:   spawnActPtr,
	}))
	var act domain.Action
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
			Type:            domain.ActionTypeSessionTerminate,
			TargetSessionID: &sess.SessionID,
			RequesterKind:   "operator",
			RequesterHandle: "Odea",
			OriginThreadID:  sess.LaunchOriginThreadID,
			ParentActionID:  parentActionID,
			Depth:           1,
			State:           domain.ActionStateRequested,
			Parameters:      params,
			RequestedAt:     now,
		})
		if txErr != nil {
			return txErr
		}
		if sess.LaunchOriginThreadID != nil {
			evData, _ := json.Marshal(map[string]any{
				"session": label,
				"action":  act.ID,
				"reason":  "relaunched_in_thread",
			})
			content := fmt.Sprintf("End requested for %s: the same work was launched again in thread #%d (action #%d).",
				label, *sess.LaunchOriginThreadID, act.ID)
			if _, _, txErr = s.repo.InsertSystemMessage(txCtx, *sess.LaunchOriginThreadID, content, "end_requested", evData, nil, nil, now); txErr != nil {
				return txErr
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &pendingMachineEvent{
		MachineID: sess.MachineID,
		EventType: "action.created",
		Payload: map[string]any{
			"action_id":  act.ID,
			"machine_id": sess.MachineID,
			"type":       act.Type,
		},
	}, nil
}

// selectCreditFailoverTarget finds the best failover target for a blocked
// session when its switch history allows a switch.
func (s *WorkerService) selectCreditFailoverTarget(ctx context.Context, c creditBlockedSession, inputs *creditFailoverInputs, arbiterCtx creditFailoverArbiterContext, switchHistory domain.CreditSwitchHistory, now time.Time) (*domain.Installation, domain.AvailableModel) {
	// Suspending is the human's own act: it always switches, regardless of
	// auto_switch_on_unavailable. Exhausted credit and repeated launch
	// failures require the setting.
	if c.projectErr != nil || (!inputs.autoSwitch && c.cause != domain.UnavailableCauseSuspended) || !domain.CreditSwitchAllowed(switchHistory, now) {
		return nil, domain.AvailableModel{}
	}
	// Find the best target of the same level on the same machine, respecting project marks.
	var (
		machInsts   []domain.Installation
		machChoices []domain.InventoryChoice
		choicesRead bool
	)
	if choiceReader, ok := s.repo.(interface {
		ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error)
	}); ok {
		if choices, cErr := choiceReader.ListInventoryChoicesByMachine(ctx, c.sess.MachineID); cErr == nil {
			machChoices, choicesRead = choices, true
			for _, inst := range inputs.installations {
				if inst.MachineID == c.sess.MachineID {
					machInsts = append(machInsts, inst)
				}
			}
		}
	}
	rank := domain.ContinuationRank(c.tool, c.sess.Model, c.sess.Reasoning, inputs.choices, inputs.overrides)
	sessInstallations := domain.InstallationsForProject(arbiterCtx.targetInstallations, inputs.accounts, c.project)
	var onMachine []domain.Installation
	for _, inst := range sessInstallations {
		if inst.MachineID == c.sess.MachineID {
			onMachine = append(onMachine, inst)
		}
	}
	// The machine's known installations, before suspension filtering: when
	// every one of them is suspended there is no candidate, and resolving
	// from the filtered ones alone would offer the whole grid (#732).
	var knownOnMachine []domain.Installation
	for _, inst := range inputs.installations {
		if inst.MachineID == c.sess.MachineID {
			knownOnMachine = append(knownOnMachine, inst)
		}
	}
	// As for a launch, a model of the grid takes the exact ID its tool declares:
	// the host connector refuses any other.
	sessCatalog := resolveArbitrableModelsForAccounts(onMachine, inputs.accounts, inputs.choices, inputs.overrides)
	if domain.AllKnownInstallationsSuspended(knownOnMachine, inputs.accounts) {
		sessCatalog = nil
	}
	if c.project.ClientZDR || c.project.NoSupervised {
		sessCatalog = domain.ModelsOffered(sessCatalog, onMachine, inputs.accounts, c.project, c.project.ClientZDR)
	}
	targetInst, target := pickFailoverTarget(
		arbiterCtx.arbiter.ForProject(c.project, inputs.accounts), sessCatalog, arbiterCtx.quotaAccounts, inputs.quotasByProv, arbiterCtx.lastSwitchByProv, sessInstallations, inputs.accounts,
		c.sess.MachineID, c.provider, c.tool, rank, c.cause, inputs.failingProviders, now,
	)
	// No successor in a project the owner has not approved.
	if targetInst != nil && choicesRead &&
		domain.RepositoryToApprove(targetInst.Tool, machInsts, c.sess.Repo, c.sess.CWD, machChoices) != nil {
		targetInst = nil
	}
	return targetInst, target
}

// executeCreditSwitch creates the emergency handoff and successor spawn action.
func (s *WorkerService) executeCreditSwitch(ctx context.Context, ownerID int64, c creditBlockedSession, targetInst *domain.Installation, target domain.AvailableModel, now time.Time, inputs *creditFailoverInputs, arbiterCtx creditFailoverArbiterContext) (domain.Action, error) {
	paramsMap, note := s.buildCreditSwitchParams(ctx, c, targetInst, target, now)
	var act domain.Action
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var handoffID int64
		if c.handoffWaiting {
			handoffID = *c.sess.ActiveHandoffID
		} else {
			dueAt := now.Add(15 * time.Minute)
			params, _ := json.Marshal(paramsMap)
			created, txErr := s.repo.CreateAutoHandoff(txCtx, domain.Handoff{
				SessionID:       c.sess.SessionID,
				AgentID:         c.sess.AgentID,
				State:           domain.HandoffStateNote,
				RequesterKind:   "operator",
				RequesterHandle: "Odea",
				OwnerUserID:     &ownerID,
				Parameters:      params,
				HandoffNote:     note,
				Reason:          fmt.Sprintf("Automatic emergency handoff from %s (%s) to %s/%s.", c.provider, c.cause, targetInst.Tool, target.ID),
				RequestedAt:     now,
				DueAt:           &dueAt,
				DepositedAt:     &now,
				TriggerKind:     "auto",
			})
			if txErr != nil {
				return txErr
			}
			handoffID = created.ID
		}
		paramsMap["handoff_id"] = handoffID
		resolvedAcc := resolveFailoverTargetAccount(*targetInst, target, inputs.accounts, inputs.quotas, arbiterCtx.activeByAccount, now)
		if resolvedAcc.Suspended != nil || resolvedAcc.OutOfCatalog != nil {
			return domain.ErrConflict
		}
		targetAccountID := resolvedAcc.AccountID
		populateActionAccountParams(paramsMap, targetAccountID, resolvedAcc.Provider, inputs.accounts)
		params, _ := json.Marshal(paramsMap)
		var txErr error
		act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetInstallationID: &targetInst.ID,
			TargetToolAccountID:  targetAccountID,
			RequesterKind:        "operator",
			RequesterHandle:      "Odea",
			OriginThreadID:       c.sess.LaunchOriginThreadID,
			Depth:                1,
			State:                domain.ActionStateRequested,
			Parameters:           params,
			RequestedAt:          now,
		})
		if txErr != nil {
			return txErr
		}
		updated, txErr := s.repo.UpdateHandoffRescueLaunch(txCtx, handoffID, note, act.ID, now)
		if txErr != nil {
			return txErr
		}
		if !updated {
			return domain.ErrConflict
		}
		return nil
	})
	if err != nil {
		return domain.Action{}, err
	}
	return act, nil
}

func (s *WorkerService) sessionProjectMarks(ctx context.Context, ownerID, sessionID int64) (domain.ProjectMarks, error) {
	return sessionProjectMarks(ctx, s.repo, ownerID, sessionID)
}

// creditSessionIdle reports whether a session is between two turns; known is
// false when its machine says nothing about its turns.
func creditSessionIdle(p ports.SessionPresence) (idle, known bool) {
	if p.InTurn == nil {
		return false, false
	}
	state := strings.ToLower(strings.TrimSpace(p.ActivityState))
	return !*p.InTurn && state != "working" && p.PulseState != "alive_busy", true
}
