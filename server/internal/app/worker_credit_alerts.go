package app

// Worker credit alerts and reset wake-up claims.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type creditAlertKey struct {
	SessionID int64
	ThreadID  int64
	Provider  string
	ResetKey  string
}

type creditResetWakeKey struct {
	OwnerID   int64
	MachineID int64
	Provider  string
	ResetKey  string
}

// postCreditAlert tells the threads where a message awaits the session that its
// subscription is exhausted or suspended, once each time in each thread.
func (s *WorkerService) postCreditAlert(
	ctx context.Context,
	c creditBlockedSession,
	heldThreadIDs []int64,
	now time.Time,
) (int, []pendingThreadEvent) {
	sess, provider, suspendedAt := c.sess, c.provider, c.suspendedAt
	content, evData, resetKey, threadIDs := creditAlertContent(c, heldThreadIDs, now)
	var (
		posted int
		events []pendingThreadEvent
	)
	for _, tid := range threadIDs {
		if suspendedAt == nil {
			if already, err := s.repo.CreditPauseNoticeAlreadyPosted(ctx, tid, provider, resetKey); err == nil && already {
				continue
			}
			// Deduplicate once per (thread_id, provider, reset_cycle).
			if !s.claimCreditAlertSlot(ctx, 0, tid, provider, resetKey, now) {
				continue
			}
		} else {
			if !s.claimCreditAlertSlot(ctx, sess.SessionID, tid, provider, resetKey, now) {
				continue
			}
		}
		var (
			msgID    int64
			inserted bool
		)
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, tid, content, "invited", evData, &sess.AgentID, &sess.SessionID, now)
			return txErr
		})
		if err != nil || !inserted {
			continue
		}
		posted++
		events = append(events, pendingThreadEvent{
			ThreadID:  tid,
			EventType: "credit.exhausted",
			Payload: map[string]any{
				"thread_id":  tid,
				"message_id": msgID,
				"session_id": sess.SessionID,
				"provider":   provider,
			},
		})
	}
	return posted, events
}

// creditAlertContent builds the alert line, event data, dedupe reset key and
// target threads for a credit alert.
func creditAlertContent(c creditBlockedSession, heldThreadIDs []int64, now time.Time) (string, []byte, string, []int64) {
	sess, provider, window, suspendedAt, project := c.sess, c.provider, c.window, c.suspendedAt, c.project
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	evMap := map[string]any{
		"by":       "credit_exhausted",
		"session":  label,
		"provider": provider,
	}
	var resetKey, content string
	threadIDs := sess.WaitingThreadIDs
	if len(threadIDs) == 0 {
		threadIDs = creditLineThreads(sess)
	}
	if suspendedAt != nil {
		resetKey = "suspended:" + suspendedAt.UTC().Format(time.RFC3339)
		content = fmt.Sprintf("Subscription suspended: messages for %s wait (%s).", label, provider)
		if sess.WaitingSince == nil {
			content = fmt.Sprintf("Subscription suspended: %s stays on %s, no other subscription takes it.", label, provider)
		}
		evMap["suspended"] = true
		threadIDs = heldThreadIDs
	} else {
		resetKey = now.UTC().Format("2006-01-02")
		if window.ResetsAt != nil {
			// Providers report the same reset a few instants apart from one measure to the next.
			resetKey = window.ResetsAt.UTC().Round(time.Hour).Format(time.RFC3339)
			evMap["resets_at"] = window.ResetsAt.UTC().Format(time.RFC3339)
		}
		evMap["reset_cycle"] = resetKey
		evMap["paused"] = true
		util := domain.WallThreshold
		if window.Utilization != nil {
			util = *window.Utilization
		}
		if c.cause == domain.UnavailableCauseTurnCut {
			content = fmt.Sprintf("Usage limit reached for %s (%s): its last turn was cut, no other subscription takes it for now.", label, provider)
		} else if window.ResetsAt != nil {
			content = fmt.Sprintf(
				"Credit paused for %s (%s %s at %.0f%%): context kept, expected resume at %s.",
				label, provider, window.WindowName, util, window.ResetsAt.UTC().Format("15:04 UTC"),
			)
		} else {
			content = fmt.Sprintf(
				"Credit paused for %s (%s %s at %.0f%%): context kept, will resume automatically when credit returns.",
				label, provider, window.WindowName, util,
			)
		}
		evMap["window"] = window.WindowName
		evMap["utilization"] = util
	}
	if project.ClientZDR {
		content += " " + domain.ClientZDRWaits
		evMap["client_zdr"] = true
	}
	evData, _ := json.Marshal(evMap)
	return content, evData, resetKey, threadIDs
}

func creditAlertEphemeralKey(sessionID, threadID int64, provider, resetKey string) string {
	return fmt.Sprintf("credit_alert:%d:%d:%s:%s", sessionID, threadID, provider, resetKey)
}

func (s *WorkerService) claimCreditAlertSlot(ctx context.Context, sessionID, threadID int64, provider, resetKey string, now time.Time) bool {
	if s.ephemeral != nil {
		ekey := creditAlertEphemeralKey(sessionID, threadID, provider, resetKey)
		if _, found, err := s.ephemeral.GetKV(ctx, ekey); err == nil {
			if found {
				return false
			}
			if err := s.ephemeral.SetKV(ctx, ekey, []byte("1"), creditAlertTTL); err == nil {
				return true
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cutoff := now.Add(-creditAlertTTL)
	for k, ts := range s.creditAlertsSent {
		if !ts.After(cutoff) {
			delete(s.creditAlertsSent, k)
		}
	}
	key := creditAlertKey{SessionID: sessionID, ThreadID: threadID, Provider: provider, ResetKey: resetKey}
	if _, exists := s.creditAlertsSent[key]; exists {
		return false
	}
	if len(s.creditAlertsSent) >= creditAlertCap {
		for k := range s.creditAlertsSent {
			delete(s.creditAlertsSent, k)
			if len(s.creditAlertsSent) < creditAlertCap {
				break
			}
		}
	}
	s.creditAlertsSent[key] = now
	return true
}

func (s *WorkerService) claimCreditResetWakeSlot(ctx context.Context, ownerID, machineID int64, provider, resetKey string, now time.Time) bool {
	ttl := 2 * domain.CreditMeasureMaxAge
	if s.ephemeral != nil {
		ekey := fmt.Sprintf("credit_reset_wake:%d:%d:%s:%s", ownerID, machineID, provider, resetKey)
		if _, found, err := s.ephemeral.GetKV(ctx, ekey); err == nil {
			if found {
				return false
			}
			if err := s.ephemeral.SetKV(ctx, ekey, []byte("1"), ttl); err == nil {
				return true
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.creditResetWakesSent == nil {
		s.creditResetWakesSent = make(map[creditResetWakeKey]time.Time)
	}
	cutoff := now.Add(-ttl)
	for k, ts := range s.creditResetWakesSent {
		if !ts.After(cutoff) {
			delete(s.creditResetWakesSent, k)
		}
	}
	key := creditResetWakeKey{OwnerID: ownerID, MachineID: machineID, Provider: provider, ResetKey: resetKey}
	if _, exists := s.creditResetWakesSent[key]; exists {
		return false
	}
	if len(s.creditResetWakesSent) >= creditAlertCap {
		for k := range s.creditResetWakesSent {
			delete(s.creditResetWakesSent, k)
			if len(s.creditResetWakesSent) < creditAlertCap {
				break
			}
		}
	}
	s.creditResetWakesSent[key] = now
	return true
}

func inferSessionTool(adapter, agentType string) string {
	return domain.SessionTool(adapter, agentType)
}

func installationHasHealthyProvider(inst domain.Installation, accounts []domain.ToolAccount, failingProviders map[string]time.Time) bool {
	if len(failingProviders) == 0 {
		return true
	}
	accByID := make(map[int64]string, len(accounts))
	for _, acc := range accounts {
		accByID[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	checked := false
	for _, ia := range inst.Accounts {
		prov := accByID[ia.ToolAccountID]
		if prov == "" {
			continue
		}
		checked = true
		if _, failing := failingProviders[prov]; !failing {
			return true
		}
	}
	if inst.ToolAccountID != nil {
		if prov := accByID[*inst.ToolAccountID]; prov != "" {
			checked = true
			if _, failing := failingProviders[prov]; !failing {
				return true
			}
		}
	}
	if checked {
		return false
	}
	_, failing := failingProviders[domain.InstallationProvider(inst, accounts)]
	return !failing
}

func pickFailoverTarget(
	arbiter domain.Arbiter,
	catalog []domain.AvailableModel,
	quotaAccounts map[string]domain.QuotaAccount,
	quotasByProv map[string][]domain.QuotaWindow,
	lastSwitchByProv map[string]time.Time,
	installations []domain.Installation,
	accounts []domain.ToolAccount,
	machineID int64,
	excludedProvider, currentTool string,
	rank int,
	cause domain.UnavailableCause,
	failingProviders map[string]time.Time,
	now time.Time,
) (*domain.Installation, domain.AvailableModel) {
	instByTool := make(map[string]*domain.Installation)
	for i := range installations {
		inst := installations[i]
		if inst.MachineID != machineID {
			continue
		}
		if isSyntheticInstallation(inst) || isInstallationNotSpawnable(inst, nil) {
			continue
		}
		if !installationHasHealthyProvider(inst, accounts, failingProviders) {
			continue
		}
		instByTool[inst.Tool] = &installations[i]
	}

	exclProv := strings.ToLower(strings.TrimSpace(excludedProvider))
	var available []domain.AvailableModel
	for _, m := range catalog {
		modelProv := strings.ToLower(strings.TrimSpace(m.Account))
		if modelProv == exclProv {
			continue
		}
		if strings.EqualFold(m.Tool, currentTool) && (!domain.SupportsParallelAccounts(m.Tool) || modelProv == "") {
			continue
		}
		if _, failing := failingProviders[modelProv]; failing {
			continue
		}
		if instByTool[m.Tool] == nil {
			continue
		}
		available = append(available, m)
	}

	choice := arbiter.ChooseCreditSwitchTarget(available, quotaAccounts, quotasByProv, lastSwitchByProv, rank, cause, now)
	if choice == nil {
		return nil, domain.AvailableModel{}
	}
	return instByTool[choice.Model.Tool], choice.Model
}

// creditFailoverInputs holds the inputs loaded for one owner's credit
// failover evaluation. A nil result with a nil error means there is nothing
// to evaluate for this owner.
type creditFailoverInputs struct {
	accounts         []domain.ToolAccount
	quotas           []domain.QuotaWindow
	suspensions      map[string]time.Time
	failingProviders map[string]time.Time
	sessions         []ports.WorkerCreditSession
	heldMessages     map[int64]ports.WorkerHeldMessages
	autoSwitch       bool
	installations    []domain.Installation
	choices          []domain.LevelModelChoice
	overrides        []domain.UserLevelOverride
	presences        map[int64]ports.SessionPresence
	accountByID      map[int64]domain.ToolAccount
	quotasByProv     map[string][]domain.QuotaWindow
	manualOnly       map[string]bool
}

// loadCreditFailoverInputs loads accounts, quotas, sessions and related
// credit state for one owner, in evaluation order.
func (s *WorkerService) loadCreditFailoverInputs(ctx context.Context, ownerID int64, now time.Time) (*creditFailoverInputs, error) {
	accounts, err := s.repo.ListOwnerToolAccounts(ctx, ownerID)
	if err != nil || len(accounts) == 0 {
		return nil, err
	}
	quotas, err := s.repo.ListOwnerQuotas(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	quotas = append(quotas, domain.BackoffQuotaWindows(accounts, now)...)
	suspensions := domain.SwitchingSuspensions(accounts)
	launchOutcomes, err := s.repo.ListRecentProviderLaunchOutcomes(ctx, ownerID, now.Add(-domain.LaunchFailureWindow))
	if err != nil {
		return nil, err
	}
	failingProviders := domain.ProviderRepeatedLaunchFailures(launchOutcomes, now)
	if len(quotas) == 0 && len(suspensions) == 0 && len(failingProviders) == 0 {
		return nil, nil
	}
	sessions, err := s.repo.ListOpenCreditSessions(ctx, ownerID, now.Add(-domain.ChainAliveMaxAge))
	if err != nil || len(sessions) == 0 {
		return nil, err
	}
	heldMessages, err := s.loadCreditHeldMessages(ctx, ownerID, suspensions, now)
	if err != nil {
		return nil, err
	}
	autoSwitch, err := s.repo.GetOwnerAutoSwitchOnUnavailable(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	installations, err := s.repo.ListOwnerInstallations(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	overrides, err := s.repo.ListUserLevelOverrides(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	choices, err := s.repo.ListUserLevelModelChoices(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	accountByID, manualOnly, quotasByProv := creditAccountIndexes(accounts, quotas)
	return &creditFailoverInputs{
		accounts:         accounts,
		quotas:           quotas,
		suspensions:      suspensions,
		failingProviders: failingProviders,
		sessions:         sessions,
		heldMessages:     heldMessages,
		autoSwitch:       autoSwitch,
		installations:    installations,
		choices:          choices,
		overrides:        overrides,
		presences:        s.creditSessionPresences(ctx, sessions),
		accountByID:      accountByID,
		quotasByProv:     quotasByProv,
		manualOnly:       manualOnly,
	}, nil
}

// loadCreditHeldMessages loads held messages since the earliest suspension.
func (s *WorkerService) loadCreditHeldMessages(ctx context.Context, ownerID int64, suspensions map[string]time.Time, now time.Time) (map[int64]ports.WorkerHeldMessages, error) {
	if len(suspensions) == 0 {
		return nil, nil
	}
	since := now
	for _, at := range suspensions {
		if at.Before(since) {
			since = at
		}
	}
	return s.repo.ListHeldMessages(ctx, ownerID, since)
}

// creditSessionPresences fetches ephemeral presence for all open sessions.
func (s *WorkerService) creditSessionPresences(ctx context.Context, sessions []ports.WorkerCreditSession) map[int64]ports.SessionPresence {
	presences := make(map[int64]ports.SessionPresence)
	if s.ephemeral == nil {
		return presences
	}
	ids := make([]int64, 0, len(sessions))
	for _, sess := range sessions {
		ids = append(ids, sess.SessionID)
	}
	if pm, err := s.ephemeral.GetPresences(ctx, ids); err == nil {
		presences = pm
	}
	return presences
}

// creditAccountIndexes maps accounts by ID, manual-only providers, and quotas
// by provider.
func creditAccountIndexes(accounts []domain.ToolAccount, quotas []domain.QuotaWindow) (map[int64]domain.ToolAccount, map[string]bool, map[string][]domain.QuotaWindow) {
	accountByID := make(map[int64]domain.ToolAccount, len(accounts))
	manualOnly := make(map[string]bool)
	for _, acc := range accounts {
		accountByID[acc.ID] = acc
		if acc.ManualOnly {
			manualOnly[acc.Provider] = true
		}
	}
	quotasByProv := make(map[string][]domain.QuotaWindow)
	for _, qw := range quotas {
		acc, ok := accountByID[qw.ToolAccountID]
		if !ok {
			continue
		}
		quotasByProv[acc.Provider] = append(quotasByProv[acc.Provider], qw)
	}
	return accountByID, manualOnly, quotasByProv
}

// wakeCreditResetMachines wakes machines whose credit-paused sessions had an
// exhausted window pass resets_at + CreditResetWakeDelay and are unblocked.
func (s *WorkerService) wakeCreditResetMachines(ctx context.Context, ownerID int64, inputs *creditFailoverInputs, now time.Time) (int, []pendingMachineEvent) {
	effects := 0
	var machineEvents []pendingMachineEvent
	wokenMachines := make(map[int64]bool)
	for _, sess := range inputs.sessions {
		if wokenMachines[sess.MachineID] {
			continue
		}
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		prov := resolveSessionCreditProvider(sess, tool, inputs.installations, inputs.accounts, inputs.accountByID)
		if prov == "" {
			continue
		}
		scopes := domain.ScopesForModel(tool, sess.Model, prov)
		windows := inputs.quotasByProv[prov]
		if domain.CreditExhausted(windows, scopes, now) != nil {
			continue
		}
		due := domain.CreditResetDueForWakeWindow(windows, scopes, now)
		if due == nil {
			continue
		}
		resetKey := due.ResetsAt.UTC().Format(time.RFC3339)
		if !s.claimCreditResetWakeSlot(ctx, ownerID, sess.MachineID, prov, resetKey, now) {
			continue
		}
		wokenMachines[sess.MachineID] = true
		effects++
		machineEvents = append(machineEvents, pendingMachineEvent{
			MachineID:    sess.MachineID,
			EventType:    "credit.resumed",
			DeliveryOnly: true,
			Payload: map[string]any{
				"machine_id": sess.MachineID,
				"provider":   prov,
				"reason":     "credit_reset_due",
				"resets_at":  resetKey,
			},
		})
	}
	return effects, machineEvents
}

// buildCreditSwitchParams builds the spawn action parameters and rescue note
// for a credit switch to the target installation/model.
func (s *WorkerService) buildCreditSwitchParams(ctx context.Context, c creditBlockedSession, targetInst *domain.Installation, target domain.AvailableModel, now time.Time) (map[string]any, string) {
	successorName := strings.TrimSpace(c.sess.Role)
	if successorName == "" {
		successorName = strings.TrimSpace(c.sess.AgentName)
	}
	if successorName == "" {
		successorName = targetInst.Tool
	}
	acceptedReasoning := ""
	if r := strings.TrimSpace(c.sess.Reasoning); r != "" && domain.ToolAcceptsReasoning(targetInst.Tool, r) {
		acceptedReasoning = r
	}
	// The effort the target model serves its level with wins over the old one.
	if target.Effort != "" {
		acceptedReasoning = target.Effort
	}
	note := s.buildRescueHandoffInstruction(ctx, c.sess, c.cause, targetInst.Tool, target.ID, acceptedReasoning, now)
	paramsMap := map[string]any{
		"machine_id":                    c.sess.MachineID,
		"predecessor_id":                c.sess.SessionID,
		"predecessor_session_id":        c.sess.SessionID,
		"tool":                          targetInst.Tool,
		"model":                         target.ID,
		"instruction":                   note,
		"role":                          c.sess.Role,
		"name":                          successorName,
		"from_provider":                 c.provider,
		"unavailable_cause":             string(c.cause),
		"rescue":                        true,
		domain.HandoffParamCreditSwitch: true,
	}
	if strings.TrimSpace(c.sess.CWD) != "" {
		paramsMap["folder"] = strings.TrimSpace(c.sess.CWD)
	} else if repoName := domain.SessionRepoName("", c.sess.Repo); repoName != "" {
		paramsMap["repository"] = repoName
	}
	if acceptedReasoning != "" {
		paramsMap["reasoning"] = acceptedReasoning
	}
	if level := creditSwitchLevel(c); level != "" {
		paramsMap["level"] = level
	}
	if c.sess.LaunchOriginThreadID != nil {
		paramsMap["thread_id"] = *c.sess.LaunchOriginThreadID
	}
	return paramsMap, note
}
