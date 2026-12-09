package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const (
	// Stable PostgreSQL advisory lock keys for multi-instance worker mutual exclusion.
	lockKeyWakeups          int64 = 0x61676f7261000001
	lockKeyGateways         int64 = 0x61676f7261000002
	lockKeySecrets          int64 = 0x61676f7261000003
	lockKeyCreditFailover   int64 = 0x61676f7261000004
	lockKeyEndWithoutThread int64 = 0x61676f7261000005
	lockKeySilentLaunch     int64 = 0x61676f7261000006
	lockKeyDeckReading      int64 = 0x61676f7261000007
	lockKeySweeper          int64 = 0x61676f7261000008
	lockKeyStuckSessions    int64 = 0x61676f7261000009

	creditAlertTTL = 8 * 24 * time.Hour
	creditAlertCap = 4096
)

// WorkerConfig configures cadences, timeouts, and retention thresholds for WorkerService.
type WorkerConfig struct {
	FastInterval            time.Duration
	SweeperInterval         time.Duration
	DisableSweeper          bool
	StaggerLoops            bool
	WakeupBatchLimit        int
	EndWithoutThreadGrace   time.Duration
	SilentLaunchDelay       time.Duration
	SilentLaunchWindow      time.Duration
	FilingBreadcrumbDelay   time.Duration
	ColdCloseAfter          time.Duration
	ArchiveAfter            time.Duration
	SessionExpireAfter      time.Duration
	SessionExpireByAdapter  map[string]time.Duration
	OrphanRequestedTimeout  time.Duration
	OrphanInProgressTimeout time.Duration
	HandoffGentleEndMaxWait time.Duration
	ActivityRetentionDays   int
	AuthRetentionDays       int
	PurgeMaxRows            int
	StuckSessionThreshold   time.Duration
}

// DefaultWorkerConfig returns production defaults aligned with the background sweeper specification.
func DefaultWorkerConfig() WorkerConfig {
	return WorkerConfig{
		FastInterval:            60 * time.Second,
		SweeperInterval:         10 * time.Minute,
		StaggerLoops:            true,
		WakeupBatchLimit:        100,
		EndWithoutThreadGrace:   30 * time.Minute,
		SilentLaunchDelay:       90 * time.Second,
		SilentLaunchWindow:      30 * time.Minute,
		FilingBreadcrumbDelay:   2 * time.Minute,
		ColdCloseAfter:          72 * time.Hour,
		ArchiveAfter:            240 * time.Hour,
		SessionExpireAfter:      720 * time.Hour,
		OrphanRequestedTimeout:  10 * time.Minute,
		OrphanInProgressTimeout: 15 * time.Minute,
		HandoffGentleEndMaxWait: 5 * time.Minute,
		ActivityRetentionDays:   7,
		AuthRetentionDays:       90,
		PurgeMaxRows:            10000,
		StuckSessionThreshold:   DefaultStuckSessionThreshold,
	}
}

func (c WorkerConfig) withDefaults() WorkerConfig {
	d := DefaultWorkerConfig()
	if c.FastInterval <= 0 {
		c.FastInterval = d.FastInterval
	}
	if c.SweeperInterval <= 0 && !c.DisableSweeper {
		c.SweeperInterval = d.SweeperInterval
	}
	if c.WakeupBatchLimit <= 0 {
		c.WakeupBatchLimit = d.WakeupBatchLimit
	}
	if c.EndWithoutThreadGrace <= 0 {
		c.EndWithoutThreadGrace = d.EndWithoutThreadGrace
	}
	if c.SilentLaunchDelay <= 0 {
		c.SilentLaunchDelay = d.SilentLaunchDelay
	}
	if c.SilentLaunchWindow <= 0 {
		c.SilentLaunchWindow = d.SilentLaunchWindow
	}
	if c.FilingBreadcrumbDelay <= 0 {
		c.FilingBreadcrumbDelay = d.FilingBreadcrumbDelay
	}
	if c.ColdCloseAfter <= 0 {
		c.ColdCloseAfter = d.ColdCloseAfter
	}
	if c.ArchiveAfter <= 0 {
		c.ArchiveAfter = d.ArchiveAfter
	}
	if c.SessionExpireAfter <= 0 {
		c.SessionExpireAfter = d.SessionExpireAfter
	}
	if c.OrphanRequestedTimeout <= 0 {
		c.OrphanRequestedTimeout = d.OrphanRequestedTimeout
	}
	if c.OrphanInProgressTimeout <= 0 {
		c.OrphanInProgressTimeout = d.OrphanInProgressTimeout
	}
	if c.HandoffGentleEndMaxWait <= 0 {
		c.HandoffGentleEndMaxWait = d.HandoffGentleEndMaxWait
	}
	if c.ActivityRetentionDays <= 0 {
		c.ActivityRetentionDays = d.ActivityRetentionDays
	}
	if c.AuthRetentionDays <= 0 {
		c.AuthRetentionDays = d.AuthRetentionDays
	}
	if c.PurgeMaxRows <= 0 {
		c.PurgeMaxRows = d.PurgeMaxRows
	}
	if c.StuckSessionThreshold <= 0 {
		c.StuckSessionThreshold = d.StuckSessionThreshold
	}
	return c
}

type creditAlertKey struct {
	SessionID int64
	Provider  string
	ResetKey  string
}

type pendingThreadEvent struct {
	ThreadID  int64
	EventType string
	Payload   map[string]any
}

type pendingMachineEvent struct {
	MachineID int64
	EventType string
	Payload   map[string]any
}

// WorkerService executes all periodic background tasks in agora-server:
// fast 60-second loops (wakeups, gateways, secrets, credit failover,
// end-without-thread, silent launches, deck filing breadcrumbs) and the
// 10-minute periodic sweeper (thread freshness, idle sessions, orphan actions,
// handoffs, invitations, availabilities, and retention purges).
type WorkerService struct {
	tx        ports.TxManager
	repo      ports.WorkerRepository
	bus       ports.EventBus
	ephemeral ports.EphemeralStore
	clock     ports.Clock
	logger    *slog.Logger
	cfg       WorkerConfig
	stuck     *StuckSessionDetector

	mu               sync.Mutex
	creditAlertsSent map[creditAlertKey]time.Time
}

// SetStuckDetector attaches a StuckSessionDetector to be evaluated on each fast worker tick.
func (s *WorkerService) SetStuckDetector(d *StuckSessionDetector) {
	if s == nil {
		return
	}
	s.stuck = d
}

// NewWorkerService creates a WorkerService with its required dependencies.
func NewWorkerService(
	tx ports.TxManager,
	repo ports.WorkerRepository,
	bus ports.EventBus,
	ephemeral ports.EphemeralStore,
	clk ports.Clock,
	logger *slog.Logger,
	cfg WorkerConfig,
) *WorkerService {
	if clk == nil {
		clk = ports.RealClock{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &WorkerService{
		tx:                tx,
		repo:              repo,
		bus:               bus,
		ephemeral:         ephemeral,
		clock:            clk,
		logger:           logger,
		cfg:              cfg.withDefaults(),
		creditAlertsSent: make(map[creditAlertKey]time.Time),
	}
}

// Run starts all fast loops and the periodic sweeper and blocks until ctx is
// cancelled and every worker goroutine has exited cleanly.
func (s *WorkerService) Run(ctx context.Context) {
	type loopSpec struct {
		name     string
		interval time.Duration
		offset   time.Duration
		fn       func(context.Context) (int, error)
	}

	fastLoops := []loopSpec{
		{name: "wakeups", interval: s.cfg.FastInterval, fn: s.RunWakeupsTick},
		{name: "secrets", interval: s.cfg.FastInterval, fn: s.RunSecretsTick},
		{name: "deck_reading", interval: s.cfg.FastInterval, fn: s.RunDeckReadingTick},
		{name: "end_without_thread", interval: s.cfg.FastInterval, fn: s.RunEndWithoutThreadTick},
		{name: "silent_launch", interval: s.cfg.FastInterval, fn: s.RunSilentLaunchTick},
		{name: "gateways", interval: s.cfg.FastInterval, fn: s.RunGatewaysTick},
		{name: "credit_failover", interval: s.cfg.FastInterval, fn: s.RunCreditFailoverTick},
		{name: "stuck_sessions", interval: s.cfg.FastInterval, fn: s.RunStuckSessionsTick},
	}

	if s.cfg.StaggerLoops && len(fastLoops) > 1 {
		step := s.cfg.FastInterval / time.Duration(len(fastLoops))
		for i := range fastLoops {
			fastLoops[i].offset = time.Duration(i) * step
		}
	}

	loops := fastLoops
	if !s.cfg.DisableSweeper && s.cfg.SweeperInterval > 0 {
		loops = append(loops, loopSpec{
			name:     "sweeper",
			interval: s.cfg.SweeperInterval,
			offset:   0,
			fn:       s.RunSweeperTick,
		})
	}

	var wg sync.WaitGroup
	for _, lp := range loops {
		lp := lp
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.runPeriodicLoop(ctx, lp.name, lp.interval, lp.offset, lp.fn)
		}()
	}

	<-ctx.Done()
	wg.Wait()
}

func (s *WorkerService) runPeriodicLoop(
	ctx context.Context,
	name string,
	interval, initialDelay time.Duration,
	fn func(context.Context) (int, error),
) {
	if initialDelay > 0 {
		timer := time.NewTimer(initialDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	runOnce := func() {
		n, err := fn(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.Error("worker loop tick failed",
				slog.String("loop", name),
				slog.String("error", err.Error()),
			)
			return
		}
		if n > 0 {
			s.logger.Info("worker loop tick completed",
				slog.String("loop", name),
				slog.Int("effects", n),
			)
		}
	}

	runOnce()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

// --- 1. Wakeups Loop ---

// RunWakeupsTick stops wakeups on closed/archived threads and atomically claims
// and fires all active wakeups whose next_fire_at <= now.
func (s *WorkerService) RunWakeupsTick(ctx context.Context) (int, error) {
	var (
		total  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyWakeups, func(lockCtx context.Context) error {
		// Stop any active wakeups left on closed or archived threads.
		closedRows, err := s.repo.ListWakeupsOnClosedThreads(lockCtx)
		if err != nil {
			return err
		}
		for _, w := range closedRows {
			reason := "thread_closed"
			if w.ThreadState == domain.ThreadStateArchived {
				reason = "thread_archived"
			}
			var stopped bool
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now)
				if err != nil || !ok {
					return err
				}
				stopped = true
				if w.ThreadState != domain.ThreadStateArchived {
					evData, _ := json.Marshal(map[string]any{
						"what":   "stopped",
						"n":      w.Number,
						"reason": reason,
					})
					content := fmt.Sprintf("Wake-up #%d stopped (%s).", w.Number, reason)
					_, _, err = s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evData, nil, nil, now)
				}
				return err
			})
			if err != nil {
				return err
			}
			if stopped {
				total++
				events = append(events, pendingThreadEvent{
					ThreadID:  w.ThreadID,
					EventType: "wakeup.stopped",
					Payload: map[string]any{
						"thread_id": w.ThreadID,
						"wakeup_id": w.ID,
						"number":    w.Number,
						"reason":    reason,
					},
				})
			}
		}

		// Atomically claim and process due wakeups using FOR UPDATE SKIP LOCKED.
		err = s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
			due, err := s.repo.ClaimDueWakeups(txCtx, now, s.cfg.WakeupBatchLimit)
			if err != nil {
				return err
			}
			for _, w := range due {
				if w.ThreadState != domain.ThreadStateOpen {
					reason := "thread_closed"
					if w.ThreadState == domain.ThreadStateArchived {
						reason = "thread_archived"
					}
					if ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now); err != nil {
						return err
					} else if ok {
						total++
					}
					continue
				}

				eligible, listening, err := s.repo.CountWakeupRecipients(txCtx, w.ThreadID)
				if err != nil {
					return err
				}
				if eligible == 0 {
					const reason = "missing_recipient"
					ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now)
					if err != nil {
						return err
					}
					if ok {
						evData, _ := json.Marshal(map[string]any{
							"what":   "stopped",
							"n":      w.Number,
							"reason": reason,
						})
						content := fmt.Sprintf("Wake-up #%d stopped (no recipients left to deliver to).", w.Number)
						if _, _, err := s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evData, nil, nil, now); err != nil {
							return err
						}
						total++
						events = append(events, pendingThreadEvent{
							ThreadID:  w.ThreadID,
							EventType: "wakeup.stopped",
							Payload: map[string]any{
								"thread_id": w.ThreadID,
								"wakeup_id": w.ID,
								"number":    w.Number,
								"reason":    reason,
							},
						})
					}
					continue
				}

				nextFire := computeNextWakeupFire(w, now)
				newState := domain.WakeupStateActive
				endReason := ""
				if nextFire == nil {
					newState = domain.WakeupStateDone
					endReason = "completed"
				}

				evPayload := map[string]any{
					"what":         "occurrence",
					"n":            w.Number,
					"text":         w.Body,
					"who":          w.SetByHandle,
					"delivered_to": listening,
				}
				if nextFire != nil {
					evPayload["next_fire_at"] = nextFire.UTC().Format(time.RFC3339)
				}
				evBytes, _ := json.Marshal(evPayload)
				content := fmt.Sprintf("Wake-up #%d (set by %s): %s", w.Number, w.SetByHandle, w.Body)

				msgID, inserted, err := s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evBytes, nil, nil, now)
				if err != nil {
					return err
				}
				if !inserted {
					continue
				}
				if err := s.repo.MarkWakeupFired(txCtx, w.ID, msgID, listening, nextFire, newState, endReason, now); err != nil {
					return err
				}
				total++
				events = append(events, pendingThreadEvent{
					ThreadID:  w.ThreadID,
					EventType: "message.created",
					Payload: map[string]any{
						"thread_id":  w.ThreadID,
						"message_id": msgID,
						"wakeup_id":  w.ID,
						"number":     w.Number,
						"state":      newState,
						"event":      "wake",
					},
				})
			}
			return nil
		})
		return err
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	return total, nil
}

func computeNextWakeupFire(w ports.WorkerWakeupRow, now time.Time) *time.Time {
	if w.IntervalSeconds != nil && *w.IntervalSeconds > 0 {
		step := time.Duration(*w.IntervalSeconds) * time.Second
		next := w.FirstFireAt.UTC()
		if !next.After(now) {
			elapsed := now.Sub(next)
			jumps := elapsed/step + 1
			next = next.Add(jumps * step)
		}
		if next.After(w.EndsAt.UTC()) {
			return nil
		}
		return &next
	}
	if strings.TrimSpace(w.Days) != "" {
		allowed := parseWakeupDays(w.Days)
		if len(allowed) == 0 {
			return nil
		}
		loc, err := time.LoadLocation("Europe/Paris")
		if err != nil {
			loc = time.UTC
		}
		nowUTC := now.UTC()
		nowLocal := nowUTC.In(loc)
		refLocal := w.FirstFireAt.UTC().In(loc)
		endsUTC := w.EndsAt.UTC()
		for offset := 0; offset <= 14; offset++ {
			candLocal := time.Date(
				nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+offset,
				refLocal.Hour(), refLocal.Minute(), refLocal.Second(), 0, loc,
			)
			candUTC := candLocal.UTC()
			if !candUTC.After(nowUTC) {
				continue
			}
			if candUTC.After(endsUTC) {
				return nil
			}
			iso := int(candLocal.Weekday())
			if iso == 0 {
				iso = 7
			}
			if allowed[iso] {
				return &candUTC
			}
		}
		return nil
	}
	return nil
}

func parseWakeupDays(csv string) map[int]bool {
	out := make(map[int]bool)
	for _, part := range strings.Split(csv, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if v, err := strconv.Atoi(part); err == nil && v >= 1 && v <= 7 {
			out[v] = true
		}
	}
	return out
}

// --- 2. Gateways Loop ---

// RunGatewaysTick posts pre-expiry warnings and expiry closing lines for
// external guest gateways and publishes EventBus notifications.
func (s *WorkerService) RunGatewaysTick(ctx context.Context) (int, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()
	horizon := now.Add(61 * time.Minute)
	since := now.Add(-24 * time.Hour)

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyGateways, func(lockCtx context.Context) error {
		rows, err := s.repo.ListGatewaysToWatch(lockCtx, horizon, since)
		if err != nil {
			return err
		}
		for _, gw := range rows {
			remaining := gw.ExpiresAt.Sub(now)
			deadlineStr := gw.ExpiresAt.UTC().Format(time.RFC3339)

			if remaining <= 0 {
				posted, err := s.repo.GatewayNoticeAlreadyPosted(lockCtx, gw.ThreadID, gw.ID, "expired", gw.ExpiresAt)
				if err != nil || posted {
					if err != nil {
						return err
					}
					continue
				}
				evData, _ := json.Marshal(map[string]any{
					"by":           "gateway",
					"gateway":      gw.ID,
					"who":          gw.Name,
					"stage":        "expired",
					"deadline":     deadlineStr,
					"never_joined": gw.ActivatedAt == nil,
				})
				content := fmt.Sprintf("Guest gateway %q expired.", gw.Name)
				if gw.ActivatedAt == nil {
					content = fmt.Sprintf("Guest gateway %q expired before the guest joined.", gw.Name)
				}
				var msgID int64
				var inserted bool
				err = s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
					var txErr error
					msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, gw.ThreadID, content, "removed", evData, &gw.AgentID, nil, now)
					return txErr
				})
				if err != nil {
					return err
				}
				if inserted {
					count++
					events = append(events, pendingThreadEvent{
						ThreadID:  gw.ThreadID,
						EventType: "gateway.expired",
						Payload: map[string]any{
							"thread_id":  gw.ThreadID,
							"gateway_id": gw.ID,
							"message_id": msgID,
							"state":      "expired",
						},
					})
				}
			} else if gw.ActivatedAt != nil && remaining <= gatewayNoticeWindow(gw.CreatedAt, gw.ExpiresAt) {
				posted, err := s.repo.GatewayNoticeAlreadyPosted(lockCtx, gw.ThreadID, gw.ID, "soon", gw.ExpiresAt)
				if err != nil || posted {
					if err != nil {
						return err
					}
					continue
				}
				evData, _ := json.Marshal(map[string]any{
					"by":       "gateway",
					"gateway":  gw.ID,
					"who":      gw.Name,
					"stage":    "soon",
					"deadline": deadlineStr,
				})
				mins := max(1, int(math.Round(remaining.Minutes())))
				content := fmt.Sprintf("Guest gateway %q expires in %d min.", gw.Name, mins)
				var msgID int64
				var inserted bool
				err = s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
					var txErr error
					msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, gw.ThreadID, content, "invited", evData, &gw.AgentID, nil, now)
					return txErr
				})
				if err != nil {
					return err
				}
				if inserted {
					count++
					events = append(events, pendingThreadEvent{
						ThreadID:  gw.ThreadID,
						EventType: "gateway.expiring_soon",
						Payload: map[string]any{
							"thread_id":  gw.ThreadID,
							"gateway_id": gw.ID,
							"message_id": msgID,
						},
					})
				}
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	return count, nil
}

func gatewayNoticeWindow(createdAt, expiresAt time.Time) time.Duration {
	if expiresAt.Sub(createdAt) >= 4*time.Hour {
		return time.Hour
	}
	return 15 * time.Minute
}

// --- 3. Secrets Loop ---

// RunSecretsTick erases secret_plaintexts whose 24 h deadline has passed, whose
// parent message was deleted, or whose recipients have all received or ended.
func (s *WorkerService) RunSecretsTick(ctx context.Context) (int, error) {
	var count int
	now := s.clock.Now().UTC()

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeySecrets, func(lockCtx context.Context) error {
		candidates, err := s.repo.ListPendingSecrets(lockCtx)
		if err != nil {
			return err
		}
		for _, c := range candidates {
			reason := secretEraseReason(c, now)
			if reason == "" {
				continue
			}
			var erased bool
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				var txErr error
				erased, txErr = s.repo.EraseSecret(txCtx, c.ID, reason, now)
				return txErr
			})
			if err != nil {
				return err
			}
			if erased {
				count++
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}
	return count, nil
}

func secretEraseReason(c ports.WorkerSecretCandidate, now time.Time) string {
	if c.MessageDeleted {
		return "message_deleted"
	}
	if !c.ExpiresAt.After(now) {
		return "timeout"
	}
	if c.TotalCount > 0 && c.ReceivedCount >= c.TotalCount {
		return "delivered"
	}
	if c.TotalCount > 0 && c.OpenPending == 0 {
		return "sessions_closed"
	}
	return ""
}

// --- 4. Credit Failover Loop ---

// RunCreditFailoverTick evaluates saturated provider quotas per owner, posts
// wall alerts for active/warm sessions, and triggers at most one automatic
// cross-tool switch per owner per tick when auto_switch_on_quota is enabled.
// Dormant sessions are never woken or alerted.
func (s *WorkerService) RunCreditFailoverTick(ctx context.Context) (int, error) {
	var (
		totalEffects  int
		threadEvents  []pendingThreadEvent
		machineEvents []pendingMachineEvent
	)
	now := s.clock.Now().UTC()

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyCreditFailover, func(lockCtx context.Context) error {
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
	accounts, err := s.repo.ListOwnerToolAccounts(ctx, ownerID)
	if err != nil || len(accounts) == 0 {
		return 0, nil, nil, err
	}
	quotas, err := s.repo.ListOwnerQuotas(ctx, ownerID)
	if err != nil || len(quotas) == 0 {
		return 0, nil, nil, err
	}
	sessions, err := s.repo.ListOpenCreditSessions(ctx, ownerID)
	if err != nil || len(sessions) == 0 {
		return 0, nil, nil, err
	}
	autoSwitch, err := s.repo.GetOwnerAutoSwitchOnQuota(ctx, ownerID)
	if err != nil {
		return 0, nil, nil, err
	}
	installations, err := s.repo.ListOwnerInstallations(ctx, ownerID)
	if err != nil {
		return 0, nil, nil, err
	}

	// Fetch ephemeral presence for all open sessions when available.
	presences := make(map[int64]ports.SessionPresence)
	if s.ephemeral != nil {
		ids := make([]int64, 0, len(sessions))
		for _, sess := range sessions {
			ids = append(ids, sess.SessionID)
		}
		if pm, err := s.ephemeral.GetPresences(ctx, ids); err == nil {
			presences = pm
		}
	}

	// Map quotas by provider.
	accountByID := make(map[int64]domain.ToolAccount, len(accounts))
	accountByProv := make(map[string]domain.ToolAccount, len(accounts))
	manualOnly := make(map[string]bool)
	for _, acc := range accounts {
		accountByID[acc.ID] = acc
		accountByProv[acc.Provider] = acc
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

	// Count active and warm-idle sessions per provider for dynamic 5h preventive threshold.
	// Dormant sessions contribute 0.
	activeByProv := make(map[string]int)
	idleByProv := make(map[string]int)
	for _, sess := range sessions {
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		prov := domain.ProviderOfTool(tool)
		if prov == "" {
			continue
		}
		p := presences[sess.SessionID]
		inTurn := p.InTurn != nil && *p.InTurn
		switch domain.ClassifyInFlightSession(inTurn, p.ActivityState, &sess.StartedAt, sess.LastOwnMessageAt, now) {
		case "active":
			activeByProv[prov]++
		case "idle":
			idleByProv[prov]++
		}
	}

	// Build candidate list of sessions on critical providers.
	type creditCandidate struct {
		sess       ports.WorkerCreditSession
		tool       string
		provider   string
		state      domain.AccountCreditState
		win        *domain.QuotaWindow
		inTurn     bool
		actState   string
		isManual   bool
		isBackup   bool
	}
	var candidates []creditCandidate
	for _, sess := range sessions {
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		prov := domain.ProviderOfTool(tool)
		if prov == "" || manualOnly[prov] || domain.DefaultBackupProviders[prov] {
			continue
		}
		pws := quotasByProv[prov]
		if len(pws) == 0 {
			continue
		}
		scopes := domain.ScopesForModel(tool, sess.Model, prov)
		thresh5h := domain.PreventiveThreshold5h(prov, activeByProv[prov], idleByProv[prov], domain.PreventiveThreshold5hBase, domain.PreventiveThreshold5hFloor)
		state, critWin := domain.EvaluateAccountState(pws, now, domain.PreventiveThreshold, thresh5h, domain.WallThreshold, scopes)
		if state != domain.CreditStatePreventive && state != domain.CreditStateWall {
			continue
		}
		p := presences[sess.SessionID]
		inTurn := p.InTurn != nil && *p.InTurn
		candidates = append(candidates, creditCandidate{
			sess:     sess,
			tool:     tool,
			provider: prov,
			state:    state,
			win:      critWin,
			inTurn:   inTurn,
			actState: p.ActivityState,
		})
	}
	if len(candidates) == 0 {
		return 0, nil, nil, nil
	}

	// Differentiated priority order:
	// Wall: waiting handoffs -> coordinators -> sub-agents;
	// Preventive: sub-agents first -> coordinators last.
	sort.SliceStable(candidates, func(i, j int) bool {
		prio := func(c creditCandidate) int {
			if c.state == domain.CreditStateWall {
				if c.sess.ActiveHandoffState == domain.HandoffStateNote {
					return 0
				}
				if c.sess.HasHumanThread {
					return 1
				}
				return 2
			}
			if c.sess.HasHumanThread {
				return 4
			}
			return 3
		}
		pi, pj := prio(candidates[i]), prio(candidates[j])
		if pi != pj {
			return pi < pj
		}
		return candidates[i].sess.SessionID > candidates[j].sess.SessionID
	})

	// Build QuotaAccount map for arbitration target selection.
	quotaAccounts := buildQuotaAccountsMap(accountByProv, quotasByProv, activeByProv, idleByProv, now)
	arbiter := domain.NewDefaultArbiter()
	arbiter.ManualOnly = manualOnly
	arbiter.Suspended = domain.SuspendedProviders(accounts)
	// A suspended account is never a failover target; sessions already running on it
	// are not touched by the suspension itself.
	targetInstallations := domain.WithoutSuspendedInstallations(installations, accounts)

	var (
		effects       int
		switches      int
		threadEvents  []pendingThreadEvent
		machineEvents []pendingMachineEvent
	)

	for _, c := range candidates {
		handoffWaiting := c.sess.HasActiveHandoff && c.sess.ActiveHandoffState == domain.HandoffStateNote
		if !domain.SessionEligibleForFailover(
			c.state,
			c.inTurn,
			c.actState,
			&c.sess.StartedAt,
			c.sess.LastOwnMessageAt,
			c.sess.LastIncomingAt,
			now,
			false,
			handoffWaiting,
			domain.WarmHandoffWindow,
			domain.WallPendingWindow,
		) {
			continue
		}

		// Find best cross-provider target on the same machine, respecting ZDR and live quotas.
		zdrRequired := true
		if choiceReader, ok := s.repo.(interface {
			ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error)
		}); ok {
			if choices, cErr := choiceReader.ListInventoryChoicesByMachine(ctx, c.sess.MachineID); cErr == nil {
				var machInsts []domain.Installation
				for _, inst := range installations {
					if inst.MachineID == c.sess.MachineID {
						machInsts = append(machInsts, inst)
					}
				}
				zdrRequired = domain.SessionRequiresZDR(c.sess.CWD, c.sess.Repo, machInsts, choices)
			}
		}
		targetInst, target := pickFailoverTargetCore(arbiter, quotaAccounts, quotasByProv, activeByProv, idleByProv, targetInstallations, domain.BuiltinModelCatalog, c.sess.MachineID, c.provider, c.tool, c.sess.Model, c.sess.Reasoning, now, zdrRequired)
		targetModel := target.ID

		// 1. Always post wall alert once per episode in open session-level threads.
		if c.state == domain.CreditStateWall {
			resetKey := now.Format("2006-01-02")
			if c.win != nil && c.win.ResetsAt != nil {
				resetKey = c.win.ResetsAt.UTC().Format(time.RFC3339)
			}
			if s.claimCreditAlertSlot(ctx, c.sess.SessionID, c.provider, resetKey, now) {
				util := 100.0
				winName := "quota"
				if c.win != nil {
					winName = c.win.WindowName
					if c.win.Utilization != nil {
						util = *c.win.Utilization
					}
				}
				label := fmt.Sprintf("%s@%s#%s", c.sess.AgentName, c.sess.MachineName, c.sess.Code)
				content := fmt.Sprintf("Credit exhausted for %s (%s %s at %.0f%%).", label, c.provider, winName, util)
				evData, _ := json.Marshal(map[string]any{
					"by":          "credit_exhausted",
					"session":     label,
					"provider":    c.provider,
					"window":      winName,
					"utilization": util,
				})
				for _, tid := range c.sess.OpenSessionThreadIDs {
					var msgID int64
					var inserted bool
					err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
						var txErr error
						msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, tid, content, "invited", evData, &c.sess.AgentID, &c.sess.SessionID, now)
						return txErr
					})
					if err != nil {
						continue
					}
					if inserted {
						effects++
						threadEvents = append(threadEvents, pendingThreadEvent{
							ThreadID:  tid,
							EventType: "credit.exhausted",
							Payload: map[string]any{
								"thread_id":  tid,
								"message_id": msgID,
								"session_id": c.sess.SessionID,
								"provider":   c.provider,
							},
						})
					}
				}
			}
		}

		// 2. Automatic cross-tool switch only when explicitly enabled (false by default).
		if !autoSwitch || switches >= 1 || targetInst == nil || targetModel == "" {
			continue
		}
		if c.sess.AutoSuccessorExcluded {
			continue
		}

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

		// At the wall with an existing handoff waiting for a note: inject rescue note and launch.
		if c.state == domain.CreditStateWall && handoffWaiting && c.sess.ActiveHandoffID != nil {
			note := s.buildRescueHandoffInstruction(ctx, c.sess, c.provider, targetInst.Tool, targetModel, acceptedReasoning, now)
			paramsMap := map[string]any{
				"machine_id":  c.sess.MachineID,
				"tool":        targetInst.Tool,
				"model":       targetModel,
				"instruction": note,
				"role":        c.sess.Role,
				"name":        successorName,
				"handoff_id":  *c.sess.ActiveHandoffID,
				"rescue":      true,
			}
			if strings.TrimSpace(c.sess.CWD) != "" {
				paramsMap["folder"] = strings.TrimSpace(c.sess.CWD)
			} else if repoName := domain.SessionRepoName("", c.sess.Repo); repoName != "" {
				paramsMap["repository"] = repoName
			}
			if acceptedReasoning != "" {
				paramsMap["reasoning"] = acceptedReasoning
			}
			if c.sess.LaunchOriginThreadID != nil {
				paramsMap["thread_id"] = *c.sess.LaunchOriginThreadID
			}
			params, _ := json.Marshal(paramsMap)
			var act domain.Action
			err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				var txErr error
				act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
					Type:                 "agora/host.session.spawn",
					TargetInstallationID: &targetInst.ID,
					RequesterKind:        "operator",
					RequesterHandle:      "Agora",
					OriginThreadID:       c.sess.LaunchOriginThreadID,
					Depth:                1,
					State:                domain.ActionStateRequested,
					Parameters:           params,
					RequestedAt:          now,
				})
				if txErr != nil {
					return txErr
				}
				updated, txErr := s.repo.UpdateHandoffRescueLaunch(txCtx, *c.sess.ActiveHandoffID, note, act.ID, now)
				if txErr != nil {
					return txErr
				}
				if !updated {
					return domain.ErrConflict
				}
				return nil
			})
			if err == nil {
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
			continue
		}

		// Anti-loop guards: never re-relay an already relayed session, a session
		// with a pending termination, repeated auto-handoff abandonments, recent
		// abandonment cooldown (1h), or global auto-handoff burst (<1m).
		if c.sess.HasActiveHandoff || !c.sess.LaunchedByAgora ||
			c.sess.AlreadyRelayed || c.sess.HasPendingTerminate ||
			c.sess.AbandonedAutoCount >= 2 {
			continue
		}
		if c.sess.LastAbandonedAt != nil && now.Before(c.sess.LastAbandonedAt.Add(time.Hour)) {
			continue
		}
		if c.sess.LastGlobalAutoAt != nil && now.Before(c.sess.LastGlobalAutoAt.Add(time.Minute)) {
			continue
		}
		if c.state == domain.CreditStatePreventive && c.inTurn {
			continue
		}

		dueAt := now.Add(15 * time.Minute)
		baseParamsMap := map[string]any{
			"machine_id":             c.sess.MachineID,
			"predecessor_id":         c.sess.SessionID,
			"predecessor_session_id": c.sess.SessionID,
			"tool":                   targetInst.Tool,
			"model":                  targetModel,
			"role":                   c.sess.Role,
			"name":                   successorName,
			"credit_switch":          true,
			"from_provider":          c.provider,
		}
		if strings.TrimSpace(c.sess.CWD) != "" {
			baseParamsMap["folder"] = strings.TrimSpace(c.sess.CWD)
		} else if repoName := domain.SessionRepoName("", c.sess.Repo); repoName != "" {
			baseParamsMap["repository"] = repoName
		}
		if acceptedReasoning != "" {
			baseParamsMap["reasoning"] = acceptedReasoning
		}
		if c.sess.LaunchOriginThreadID != nil {
			baseParamsMap["thread_id"] = *c.sess.LaunchOriginThreadID
		}
		params, _ := json.Marshal(baseParamsMap)
		if c.state == domain.CreditStateWall {
			note := s.buildRescueHandoffInstruction(ctx, c.sess, c.provider, targetInst.Tool, targetModel, acceptedReasoning, now)
			baseParamsMap["instruction"] = note
			var act domain.Action
			err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				createdHandoff, txErr := s.repo.CreateAutoHandoff(txCtx, domain.Handoff{
					SessionID:       c.sess.SessionID,
					AgentID:         c.sess.AgentID,
					State:           domain.HandoffStateNote,
					RequesterKind:   "operator",
					RequesterHandle: "Agora",
					OwnerUserID:     &ownerID,
					Parameters:      params,
					HandoffNote:     note,
					Reason:          fmt.Sprintf("Automatic credit rescue switch from %s to %s/%s.", c.provider, targetInst.Tool, targetModel),
					RequestedAt:     now,
					DueAt:           &dueAt,
					DepositedAt:     &now,
					TriggerKind:     "auto",
				})
				if txErr != nil {
					return txErr
				}
				baseParamsMap["handoff_id"] = createdHandoff.ID
				wallParams, _ := json.Marshal(baseParamsMap)
				act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
					Type:                 domain.ActionTypeSessionSpawn,
					TargetInstallationID: &targetInst.ID,
					RequesterKind:        "operator",
					RequesterHandle:      "Agora",
					OriginThreadID:       c.sess.LaunchOriginThreadID,
					Depth:                1,
					State:                domain.ActionStateRequested,
					Parameters:           wallParams,
					RequestedAt:          now,
				})
				if txErr != nil {
					return txErr
				}
				updated, txErr := s.repo.UpdateHandoffRescueLaunch(txCtx, createdHandoff.ID, note, act.ID, now)
				if txErr != nil {
					return txErr
				}
				if !updated {
					return domain.ErrConflict
				}
				return nil
			})
			if err == nil {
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
		} else {
			// Preventive switch: request clean handoff note from the session.
			err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				_, txErr := s.repo.CreateAutoHandoff(txCtx, domain.Handoff{
					SessionID:       c.sess.SessionID,
					AgentID:         c.sess.AgentID,
					State:           domain.HandoffStateNote,
					RequesterKind:   "operator",
					RequesterHandle: "Agora",
					OwnerUserID:     &ownerID,
					Parameters:      params,
					Reason:          fmt.Sprintf("Preventive credit switch from %s to %s/%s.", c.provider, targetInst.Tool, targetModel),
					RequestedAt:     now,
					DueAt:           &dueAt,
					TriggerKind:     "auto",
				})
				if txErr != nil {
					return txErr
				}
				line := fmt.Sprintf("Preventive credit handoff requested (%s quota high); please deposit your handoff note.", c.provider)
				_, txErr = s.repo.InsertBreadcrumb(txCtx, c.sess.AgentID, &c.sess.SessionID, c.sess.LaunchOriginThreadID, domain.BreadcrumbKindSignal, line, nil, now)
				return txErr
			})
			if err == nil {
				switches++
				effects++
			}
		}
	}

	return effects, threadEvents, machineEvents, nil
}

func creditAlertEphemeralKey(sessionID int64, provider, resetKey string) string {
	return fmt.Sprintf("credit_alert:%d:%s:%s", sessionID, provider, resetKey)
}

func (s *WorkerService) claimCreditAlertSlot(ctx context.Context, sessionID int64, provider, resetKey string, now time.Time) bool {
	if s.ephemeral != nil {
		ekey := creditAlertEphemeralKey(sessionID, provider, resetKey)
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
	key := creditAlertKey{SessionID: sessionID, Provider: provider, ResetKey: resetKey}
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

func inferSessionTool(adapter, agentType string) string {
	for _, raw := range []string{adapter, agentType} {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		if domain.ProviderOfTool(v) != "" {
			return v
		}
		if strings.Contains(v, "claude") {
			return "claude-code"
		}
		if strings.Contains(v, "gemini") {
			return "gemini"
		}
		if strings.Contains(v, "zcode") || strings.Contains(v, "glm") {
			return "zcode"
		}
		if strings.Contains(v, "codex") {
			return "codex"
		}
		if strings.Contains(v, "cursor") {
			return "cursor-agent"
		}
	}
	return ""
}

func buildQuotaAccountsMap(
	accountsByProv map[string]domain.ToolAccount,
	quotasByProv map[string][]domain.QuotaWindow,
	activeByProv, idleByProv map[string]int,
	now time.Time,
) map[string]domain.QuotaAccount {
	out := make(map[string]domain.QuotaAccount, len(accountsByProv))
	for prov := range accountsByProv {
		windows := quotasByProv[prov]
		byScope := make(map[string][]domain.QuotaWindow)
		for _, qw := range windows {
			sc := strings.ToLower(strings.TrimSpace(qw.Scope))
			byScope[sc] = append(byScope[sc], qw)
		}
		if len(byScope) <= 1 {
			qa := domain.QuotaAccount{
				Provider:       prov,
				Quotas:         make(map[string]float64, len(windows)),
				Resets:         make(map[string]*time.Time, len(windows)),
				ActiveSessions: activeByProv[prov],
				IdleSessions:   idleByProv[prov],
				Now:            now,
			}
			for _, qw := range windows {
				if qw.Utilization == nil {
					continue
				}
				qa.Quotas[qw.WindowName] = *qw.Utilization
				if qw.ResetsAt != nil {
					t := *qw.ResetsAt
					qa.Resets[qw.WindowName] = &t
				}
			}
			out[prov] = qa
			continue
		}

		scopes := make(map[string]domain.QuotaAccount, len(byScope))
		for sc, list := range byScope {
			sub := domain.QuotaAccount{
				Provider:       prov,
				Quotas:         make(map[string]float64, len(list)),
				Resets:         make(map[string]*time.Time, len(list)),
				ActiveSessions: activeByProv[prov],
				IdleSessions:   idleByProv[prov],
				Now:            now,
			}
			for _, qw := range list {
				if qw.Utilization == nil {
					continue
				}
				sub.Quotas[qw.WindowName] = *qw.Utilization
				if qw.ResetsAt != nil {
					t := *qw.ResetsAt
					sub.Resets[qw.WindowName] = &t
				}
			}
			scopes[sc] = sub
		}
		out[prov] = domain.QuotaAccount{
			Provider:       prov,
			ActiveSessions: activeByProv[prov],
			IdleSessions:   idleByProv[prov],
			Now:            now,
			Scopes:         scopes,
		}
	}
	return out
}

func pickFailoverTarget(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	installations []domain.Installation,
	machineID int64,
	excludedProvider, currentTool, currentModel string,
) (*domain.Installation, string) {
	return pickFailoverTargetWithQuotasAndZDR(arbiter, quotaAccounts, nil, nil, nil, installations, machineID, excludedProvider, currentTool, currentModel, time.Time{}, true)
}

func pickFailoverTargetWithZDR(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	installations []domain.Installation,
	machineID int64,
	excludedProvider, currentTool, currentModel string,
	zdrRequired bool,
) (*domain.Installation, string) {
	return pickFailoverTargetFromCatalog(
		arbiter, quotaAccounts, installations, domain.BuiltinModelCatalog,
		machineID, excludedProvider, currentTool, currentModel, zdrRequired,
	)
}

func pickFailoverTargetFromCatalog(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	installations []domain.Installation,
	catalog []domain.AvailableModel,
	machineID int64,
	excludedProvider, currentTool, currentModel string,
	zdrRequired bool,
) (*domain.Installation, string) {
	inst, m := pickFailoverTargetCore(
		arbiter, quotaAccounts, nil, nil, nil, installations, catalog,
		machineID, excludedProvider, currentTool, currentModel, "", time.Time{}, zdrRequired,
	)
	return inst, m.ID
}

func pickFailoverTargetWithQuotas(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	quotasByProv map[string][]domain.QuotaWindow,
	activeByProv, idleByProv map[string]int,
	installations []domain.Installation,
	machineID int64,
	excludedProvider, currentTool, currentModel string,
	now time.Time,
) (*domain.Installation, string) {
	return pickFailoverTargetWithQuotasAndZDR(
		arbiter, quotaAccounts, quotasByProv, activeByProv, idleByProv,
		installations, machineID, excludedProvider, currentTool, currentModel, now, true,
	)
}

func pickFailoverTargetWithQuotasAndZDR(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	quotasByProv map[string][]domain.QuotaWindow,
	activeByProv, idleByProv map[string]int,
	installations []domain.Installation,
	machineID int64,
	excludedProvider, currentTool, currentModel string,
	now time.Time,
	zdrRequired bool,
) (*domain.Installation, string) {
	inst, m := pickFailoverTargetCore(
		arbiter, quotaAccounts, quotasByProv, activeByProv, idleByProv,
		installations, domain.BuiltinModelCatalog,
		machineID, excludedProvider, currentTool, currentModel, "", now, zdrRequired,
	)
	return inst, m.ID
}

func pickFailoverTargetCore(
	arbiter domain.Arbiter,
	quotaAccounts map[string]domain.QuotaAccount,
	quotasByProv map[string][]domain.QuotaWindow,
	activeByProv, idleByProv map[string]int,
	installations []domain.Installation,
	catalog []domain.AvailableModel,
	machineID int64,
	excludedProvider, currentTool, currentModel, currentEffort string,
	now time.Time,
	zdrRequired bool,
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
		if zdrRequired && !domain.ToolGuaranteesZDR(inst.Tool) {
			continue
		}
		instByTool[inst.Tool] = &installations[i]
	}
	if len(instByTool) == 0 {
		return nil, domain.AvailableModel{}
	}

	// Build available models installed on this machine excluding the saturated provider,
	// the current tool, any non-ZDR candidate when ZDR is required, and any provider/scope
	// already at preventive or wall threshold.
	var available []domain.AvailableModel
	for _, m := range catalog {
		if m.Account == excludedProvider {
			continue
		}
		if currentTool != "" && strings.EqualFold(m.Tool, currentTool) {
			continue
		}
		if zdrRequired && (!domain.ProviderGuaranteesZDR(m.Account) || !domain.ToolGuaranteesZDR(m.Tool)) {
			continue
		}
		if _, installed := instByTool[m.Tool]; !installed {
			continue
		}
		scopes := domain.ScopesForModel(m.Tool, m.ID, m.Account)
		if pws := quotasByProv[m.Account]; len(pws) > 0 {
			thresh5h := domain.PreventiveThreshold5h(
				m.Account, activeByProv[m.Account], idleByProv[m.Account],
				domain.PreventiveThreshold5hBase, domain.PreventiveThreshold5hFloor,
			)
			st, _ := domain.EvaluateAccountState(pws, now, domain.PreventiveThreshold, thresh5h, domain.WallThreshold, scopes)
			if st == domain.CreditStateWall || st == domain.CreditStatePreventive {
				continue
			}
		}
		if acc, ok := quotaAccounts[m.Account]; ok && acc.IsSaturatedFor(scopes) {
			continue
		}
		available = append(available, m)
	}
	if len(available) == 0 {
		return nil, domain.AvailableModel{}
	}

	targetRank := domain.StandardRank
	if strings.TrimSpace(currentModel) != "" {
		if r := domain.ModelRank(currentTool, currentModel); r > 0 {
			if lvl := domain.LevelOfRank(r); lvl > 0 {
				targetRank = lvl
			}
		}
		if r, ok := domain.EffortVariantRank(currentTool, currentModel, currentEffort, nil); ok {
			targetRank = r
		}
	}
	if targetRank == domain.StandardRank {
		for _, m := range catalog {
			if m.Tool == currentTool && (currentModel == "" || strings.EqualFold(m.ID, currentModel)) {
				if lvl := domain.LevelOfRank(m.Rank); lvl > 0 {
					targetRank = lvl
				}
				break
			}
		}
	}

	choice := arbiter.Choose(available, quotaAccounts, targetRank, nil, nil)
	if choice == nil {
		choice = arbiter.Fallback(available, quotaAccounts, targetRank, nil, nil)
	}
	if choice == nil {
		return nil, domain.AvailableModel{}
	}
	inst := instByTool[choice.Model.Tool]
	if inst == nil {
		return nil, domain.AvailableModel{}
	}
	return inst, choice.Model
}

type creditRescueContextProvider interface {
	BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error)
	ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error)
	ListRecentThreadMessages(ctx context.Context, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error)
}

func (s *WorkerService) buildRescueHandoffInstruction(
	ctx context.Context,
	sess ports.WorkerCreditSession,
	provider, targetTool, targetModel, reasoning string,
	now time.Time,
) string {
	var (
		threads  []domain.HandoffThreadInventory
		launched []domain.HandoffLaunchedSession
		recent   map[int64][]domain.HandoffRecentMessage
	)
	if prov, ok := s.repo.(creditRescueContextProvider); ok {
		if inv, err := prov.BuildSessionThreadInventory(ctx, sess.SessionID, sess.AgentID, now); err == nil {
			threads = inv
		}
		if l, err := prov.ListAliveSpawnedSessions(ctx, sess.SessionID); err == nil {
			launched = l
		}
		if len(threads) > 0 {
			tids := make([]int64, 0, len(threads))
			for _, t := range threads {
				tids = append(tids, t.ID)
			}
			if rm, err := prov.ListRecentThreadMessages(ctx, tids, domain.HandoffFallbackLastN); err == nil {
				recent = rm
			}
		}
	}

	var fallbackSheet strings.Builder
	fmt.Fprintf(&fallbackSheet, "Automatic credit rescue handoff for %s@%s#%s (%s exhausted -> %s / %s).",
		sess.AgentName, sess.MachineName, sess.Code, provider, targetTool, targetModel)
	if strings.TrimSpace(sess.LaunchBrief) != "" {
		fmt.Fprintf(&fallbackSheet, "\n\nInitial brief:\n%s", strings.TrimSpace(sess.LaunchBrief))
	}

	choice := &domain.HandoffChoice{
		Tool: targetTool,
	}
	if targetModel != "" {
		m := targetModel
		choice.Model = &m
	}
	if reasoning != "" {
		r := reasoning
		choice.Reasoning = &r
	}
	oldLabel := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	return domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      "Agora (credit failover)",
		OldSession:     oldLabel,
		HandoffNote:    fallbackSheet.String(),
		Threads:        threads,
		Choice:         choice,
		Launched:       launched,
		RecentMessages: recent,
		FallbackCredit: true,
	})
}

// --- 5. End-Without-Thread Loop ---

// RunEndWithoutThreadTick tracks spawned sessions that have no remaining open
// threads, warns once at the start of the grace period, and requests
// termination once the grace period elapses.
func (s *WorkerService) RunEndWithoutThreadTick(ctx context.Context) (int, error) {
	if s.cfg.EndWithoutThreadGrace <= 0 {
		return 0, nil
	}

	var (
		count         int
		threadEvents  []pendingThreadEvent
		machineEvents []pendingMachineEvent
	)
	now := s.clock.Now().UTC()

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyEndWithoutThread, func(lockCtx context.Context) error {
		// Clear persisted without_thread_warned_at for sessions that have regained an open thread.
		if err := s.repo.ClearWithoutThreadWarnedForActiveThreadSessions(lockCtx); err != nil {
			return err
		}

		candidates, err := s.repo.ListThreadlessSessions(lockCtx)
		if err != nil {
			return err
		}

		presences := make(map[int64]ports.SessionPresence)
		if s.ephemeral != nil && len(candidates) > 0 {
			ids := make([]int64, 0, len(candidates))
			for _, c := range candidates {
				ids = append(ids, c.SessionID)
			}
			if pm, err := s.ephemeral.GetPresences(lockCtx, ids); err == nil {
				presences = pm
			}
		}

		for _, c := range candidates {
			if c.HasOpenTerminate || c.HasActiveHandoff || c.IsLiaison {
				if c.WithoutThreadWarnedAt != nil {
					if err := s.repo.ClearSessionWithoutThreadWarnedAt(lockCtx, c.SessionID); err != nil {
						return err
					}
				}
				continue
			}

			// Do not count a session that is currently working in a turn.
			// Warning breadcrumbs wake the session; ignore working activity within
			// the post-warning notice trail so the grace timer is not reset in a loop.
			p := presences[c.SessionID]
			inTurn := p.InTurn != nil && *p.InTurn
			actState := strings.ToLower(strings.TrimSpace(p.ActivityState))
			atWork := false
			switch actState {
			case "idle", "inactif":
				atWork = false
			case "working", "travaille", "waiting", "attend":
				atWork = true
			default:
				if inTurn {
					atWork = true
				} else if c.LastActivityAt != nil && now.Sub(*c.LastActivityAt) < domain.EndWithoutThreadActiveWindow {
					atWork = true
				}
			}
			if atWork {
				if c.WithoutThreadWarnedAt != nil && !domain.NoticeTrail(c.LastActivityAt, *c.WithoutThreadWarnedAt, domain.EndWithoutThreadActiveWindow) {
					if err := s.repo.ClearSessionWithoutThreadWarnedAt(lockCtx, c.SessionID); err != nil {
						return err
					}
				}
				continue
			}

			label := fmt.Sprintf("%s@%s#%s", c.AgentName, c.MachineName, c.Code)
			if c.WithoutThreadWarnedAt == nil {
				// First calm observation without an open thread: persist timestamp and warn once.
				graceMin := int(math.Round(s.cfg.EndWithoutThreadGrace.Minutes()))
				content := fmt.Sprintf("Session %s has no open thread left and will be terminated in %d min.", label, graceMin)
				evData, _ := json.Marshal(map[string]any{
					"session": label,
					"minutes": graceMin,
				})
				var marked bool
				err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
					var txErr error
					marked, txErr = s.repo.SetSessionWithoutThreadWarnedAt(txCtx, c.SessionID, now)
					if txErr != nil || !marked {
						return txErr
					}
					if c.LaunchOriginThreadID != nil {
						_, _, _ = s.repo.InsertSystemMessage(txCtx, *c.LaunchOriginThreadID, content, "end_warned", evData, nil, nil, now)
					}
					_, txErr = s.repo.InsertBreadcrumb(txCtx, c.AgentID, &c.SessionID, c.LaunchOriginThreadID, domain.BreadcrumbKindSignal, content, nil, now)
					return txErr
				})
				if err != nil {
					return err
				}
				if !marked {
					continue
				}
				count++
				if c.LaunchOriginThreadID != nil {
					threadEvents = append(threadEvents, pendingThreadEvent{
						ThreadID:  *c.LaunchOriginThreadID,
						EventType: "session.end_warned",
						Payload: map[string]any{
							"thread_id":  *c.LaunchOriginThreadID,
							"session_id": c.SessionID,
						},
					})
				}
				continue
			}

			if now.Sub(*c.WithoutThreadWarnedAt) < s.cfg.EndWithoutThreadGrace {
				continue
			}

			// Grace elapsed: request session termination.
			var (
				parentActionID *int64
				spawnActPtr    *domain.Action
			)
			if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(lockCtx, c.SessionID, c.MachineID, c.SessionKey); spawnErr == nil {
				pid := spawnAct.ID
				parentActionID = &pid
				spawnCopy := spawnAct
				spawnActPtr = &spawnCopy
			}
			params, _ := json.Marshal(buildTerminateActionParams(terminatePayloadInput{
				MachineID:  c.MachineID,
				SessionID:  c.SessionID,
				Tool:       inferSessionTool(c.Adapter, c.AgentType),
				SessionKey: c.SessionKey,
				Code:       c.Code,
				PID:        c.PID,
				CWD:        c.CWD,
				Reason:     "no open thread left",
				SpawnAct:   spawnActPtr,
			}))
			var act domain.Action
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				var txErr error
				act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
					Type:            domain.ActionTypeSessionTerminate,
					TargetSessionID: &c.SessionID,
					RequesterKind:   "operator",
					RequesterHandle: "Agora",
					OriginThreadID:  c.LaunchOriginThreadID,
					ParentActionID:  parentActionID,
					Depth:           1,
					State:           domain.ActionStateRequested,
					Parameters:      params,
					RequestedAt:     now,
				})
				if txErr != nil {
					return txErr
				}
				if txErr = s.repo.ClearSessionWithoutThreadWarnedAt(txCtx, c.SessionID); txErr != nil {
					return txErr
				}
				if c.LaunchOriginThreadID != nil {
					evData, _ := json.Marshal(map[string]any{
						"session": label,
						"action":  act.ID,
						"reason":  "no open thread left",
					})
					content := fmt.Sprintf("End requested for %s (no open thread left, action #%d).", label, act.ID)
					_, _, _ = s.repo.InsertSystemMessage(txCtx, *c.LaunchOriginThreadID, content, "end_requested", evData, nil, nil, now)
				}
				return nil
			})
			if err != nil {
				return err
			}
			count++
			machineEvents = append(machineEvents, pendingMachineEvent{
				MachineID: c.MachineID,
				EventType: "action.created",
				Payload: map[string]any{
					"action_id":  act.ID,
					"machine_id": c.MachineID,
					"type":       act.Type,
				},
			})
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, threadEvents, now)
	s.publishMachineEvents(ctx, machineEvents, now)
	return count, nil
}

// --- 6. Silent Launches Loop ---

// RunSilentLaunchTick detects completed spawn actions whose session failed to
// declare itself within SilentLaunchDelay and reports them once in the origin thread.
func (s *WorkerService) RunSilentLaunchTick(ctx context.Context) (int, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()
	olderThan := now.Add(-s.cfg.SilentLaunchDelay)
	newerThan := now.Add(-s.cfg.SilentLaunchWindow)

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeySilentLaunch, func(lockCtx context.Context) error {
		launches, err := s.repo.ListSilentLaunches(lockCtx, olderThan, newerThan)
		if err != nil {
			return err
		}
		for _, sl := range launches {
			var reported bool
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				ok, err := s.repo.MarkSilentLaunchReported(txCtx, sl.ActionID, now)
				if err != nil || !ok {
					return err
				}
				reported = true
				if sl.OriginThreadID != nil {
					delaySec := int(s.cfg.SilentLaunchDelay.Seconds())
					evData, _ := json.Marshal(map[string]any{
						"machine":        sl.MachineName,
						"action":         sl.ActionID,
						"silent_seconds": delaySec,
					})
					content := fmt.Sprintf("Session spawned on %s (action #%d) did not declare itself within %d s.", sl.MachineName, sl.ActionID, delaySec)
					_, _, err = s.repo.InsertSystemMessage(txCtx, *sl.OriginThreadID, content, "launch_done", evData, nil, nil, now)
				}
				return err
			})
			if err != nil {
				return err
			}
			if reported {
				count++
				if sl.OriginThreadID != nil {
					events = append(events, pendingThreadEvent{
						ThreadID:  *sl.OriginThreadID,
						EventType: "launch.silent",
						Payload: map[string]any{
							"thread_id": *sl.OriginThreadID,
							"action_id": sl.ActionID,
						},
					})
				}
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	return count, nil
}

// --- 7. Deck Reading Filings Loop ---

// RunDeckReadingTick sends grouped breadcrumbs to deck authors after the filing
// undo grace period has elapsed, and marks those filings as signalled.
func (s *WorkerService) RunDeckReadingTick(ctx context.Context) (int, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()
	olderThan := now.Add(-s.cfg.FilingBreadcrumbDelay)

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyDeckReading, func(lockCtx context.Context) error {
		filings, err := s.repo.ListPendingFilings(lockCtx, olderThan)
		if err != nil {
			return err
		}
		if len(filings) == 0 {
			return nil
		}

		type groupKey struct {
			UserID       int64
			OwnerAgentID int64
			ThreadID     int64
		}
		groups := make(map[groupKey][]ports.WorkerPendingFiling)
		var order []groupKey
		for _, f := range filings {
			k := groupKey{UserID: f.UserID, OwnerAgentID: f.OwnerAgentID, ThreadID: f.ThreadID}
			if _, ok := groups[k]; !ok {
				order = append(order, k)
			}
			groups[k] = append(groups[k], f)
		}

		for _, k := range order {
			rows := groups[k]
			deckIDs := make([]int64, 0, len(rows))
			var humanCount int
			for _, r := range rows {
				deckIDs = append(deckIDs, r.DeckID)
				if r.DeckAudience == "human" {
					humanCount++
				}
			}
			first := rows[0]
			var sentBreadcrumb bool
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				if humanCount > 0 && first.ThreadState == domain.ThreadStateOpen {
					line := fmt.Sprintf("%s filed %d document(s) in thread #%d (%s).", first.UserName, humanCount, first.ThreadID, first.ThreadSubject)
					tid := first.ThreadID
					if _, err := s.repo.InsertBreadcrumb(txCtx, first.OwnerAgentID, nil, &tid, domain.BreadcrumbKindSignal, line, nil, now); err != nil {
						return err
					}
					sentBreadcrumb = true
				}
				return s.repo.MarkFilingsSignalled(txCtx, first.UserID, deckIDs, now)
			})
			if err != nil {
				return err
			}
			if sentBreadcrumb {
				count++
				events = append(events, pendingThreadEvent{
					ThreadID:  first.ThreadID,
					EventType: "deck.filed",
					Payload: map[string]any{
						"thread_id": first.ThreadID,
						"count":     humanCount,
					},
				})
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	return count, nil
}

// --- 8. Periodic Sweeper ---

// RunSweeperTick executes one full periodic sweeper pass:
// thread freshness, idle session expiry, orphan action expiry, handoff
// timeouts and gentle ends, pending invitation expiry, availability expiry,
// and retention purges.
func (s *WorkerService) RunSweeperTick(ctx context.Context) (int, error) {
	var (
		effects          int
		threadEvents     []pendingThreadEvent
		machineEvents    []pendingMachineEvent
		sweptPermissions []ports.SweptPermissionRequest
	)
	now := s.clock.Now().UTC()

	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeySweeper, func(lockCtx context.Context) error {
		// 1. Thread freshness: cold-close stale open threads, archive old closed threads.
		n, te, err := s.sweepThreadFreshness(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 2. Expire idle sessions and remove them cleanly from threads.
		n, te, err = s.sweepIdleSessions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 3. Expire orphan actions (requested/in_progress past timeout).
		n, te, err = s.sweepOrphanActions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 3b. Cancel open manual compaction actions whose target session has ended.
		if cs, ok := s.repo.(ports.WorkerCompactionSweeper); ok {
			cancelledCompactions, cErr := cs.CancelCompactionsOfEndedSessions(lockCtx, now)
			if cErr != nil {
				return cErr
			}
			effects += len(cancelledCompactions)
		}

		// 4. Expire timed-out handoffs and complete pending gentle ends.
		n, me, err := s.sweepHandoffs(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		machineEvents = append(machineEvents, me...)

		// 5. Expire overdue pending invitations.
		n, te, err = s.sweepPendingInvitations(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 6. Expire overdue team availabilities.
		n, te, err = s.sweepExpiredAvailabilities(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 7. Retention purges (activity_minutes > 7d, auth_refusals & ui_logins > 90d).
		actCutoff := now.AddDate(0, 0, -s.cfg.ActivityRetentionDays)
		authCutoff := now.AddDate(0, 0, -s.cfg.AuthRetentionDays)
		purged, err := s.repo.PurgeOldRecords(lockCtx, actCutoff, authCutoff, s.cfg.PurgeMaxRows)
		if err != nil {
			return err
		}
		if purged.ActivityMinutes > 0 || purged.AuthRefusals > 0 || purged.UILogins > 0 ||
			purged.ConductEvents > 0 || purged.WriteRefusals > 0 || purged.CommandUsage > 0 {
			s.logger.Info("sweeper purged expired records",
				slog.Int64("activity_minutes", purged.ActivityMinutes),
				slog.Int64("auth_refusals", purged.AuthRefusals),
				slog.Int64("ui_logins", purged.UILogins),
				slog.Int64("conduct_events", purged.ConductEvents),
				slog.Int64("write_refusals", purged.WriteRefusals),
				slog.Int64("command_usage", purged.CommandUsage),
			)
		}

		// 8. Archive unattached carrier=false attachments older than 24h (never delete).
		attCutoff := now.Add(-24 * time.Hour)
		archivedAtts, err := s.repo.ArchiveUnattachedAttachments(lockCtx, attCutoff, now)
		if err != nil {
			return err
		}
		if archivedAtts > 0 {
			effects += int(archivedAtts)
			s.logger.Info("sweeper archived unattached attachments", slog.Int64("count", archivedAtts))
		}

		// 9. Close permission wait cards and permission requests that can no
		// longer be answered (ended session, passed deadline).
		n, swept, err := s.sweepPermissions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		sweptPermissions = append(sweptPermissions, swept...)
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, threadEvents, now)
	s.publishMachineEvents(ctx, machineEvents, now)
	s.publishSweptPermissions(ctx, sweptPermissions, now)
	return effects, nil
}

// sweepPermissions closes the permission wait cards of ended sessions and the
// open permission requests whose session ended or whose deadline passed.
func (s *WorkerService) sweepPermissions(ctx context.Context, now time.Time) (int, []ports.SweptPermissionRequest, error) {
	sw, ok := s.repo.(ports.WorkerPermissionSweeper)
	if !ok {
		return 0, nil, nil
	}
	var (
		count int
		reqs  []ports.SweptPermissionRequest
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cards, err := sw.ClosePermissionWaitsOfEndedSessions(txCtx, now)
		if err != nil {
			return err
		}
		count += len(cards)
		reqs, err = sw.SweepPermissionRequests(txCtx, now)
		if err != nil {
			return err
		}
		count += len(reqs)
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return count, reqs, nil
}

func (s *WorkerService) publishSweptPermissions(ctx context.Context, swept []ports.SweptPermissionRequest, now time.Time) {
	if s.bus == nil {
		return
	}
	for _, sw := range swept {
		raw, _ := json.Marshal(map[string]any{"request_id": sw.RequestID, "state": sw.State})
		_ = s.bus.Publish(ctx, permissionChannel(sw.RequestID), ports.Event{
			Type:       "permission.closed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

func (s *WorkerService) sweepThreadFreshness(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	coldCutoff := now.Add(-s.cfg.ColdCloseAfter)
	staleThreads, err := s.repo.ListThreadsDueForColdClose(ctx, coldCutoff)
	if err != nil {
		return 0, nil, err
	}
	for _, th := range staleThreads {
		var closed bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.ColdCloseThread(txCtx, th.ID, coldCutoff, now)
			if err != nil || !ok {
				return err
			}
			closed = true
			evData, _ := json.Marshal(map[string]any{"reason": "cold"})
			_, _, err = s.repo.InsertSystemMessage(txCtx, th.ID, "Thread closed automatically after inactivity.", "closed_cold", evData, nil, nil, now)
			return err
		})
		if err != nil {
			return count, events, err
		}
		if closed {
			count++
			events = append(events, pendingThreadEvent{
				ThreadID:  th.ID,
				EventType: "thread.closed_cold",
				Payload: map[string]any{
					"thread_id": th.ID,
					"state":     domain.ThreadStateClosed,
					"reason":    "cold",
				},
			})
		}
	}

	archiveCutoff := now.Add(-s.cfg.ArchiveAfter)
	oldClosed, err := s.repo.ListThreadsDueForArchive(ctx, archiveCutoff)
	if err != nil {
		return count, events, err
	}
	for _, th := range oldClosed {
		var archived bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			archived, txErr = s.repo.ArchiveThread(txCtx, th.ID, now)
			return txErr
		})
		if err != nil {
			return count, events, err
		}
		if archived {
			count++
		}
	}
	return count, events, nil
}

func (s *WorkerService) sweepIdleSessions(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	defaultCutoff := now.Add(-s.cfg.SessionExpireAfter)
	byAdapter := make(map[string]time.Time, len(s.cfg.SessionExpireByAdapter))
	for adapter, dur := range s.cfg.SessionExpireByAdapter {
		if dur > 0 {
			byAdapter[adapter] = now.Add(-dur)
		}
	}

	var (
		expired []ports.WorkerExpiredSession
		events  []pendingThreadEvent
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		expired, txErr = s.repo.ExpireIdleSessions(txCtx, defaultCutoff, byAdapter, now)
		if txErr != nil {
			return txErr
		}
		for _, sess := range expired {
			tids, err := s.repo.RemoveExpiredSessionFromThreads(txCtx, sess, now)
			if err != nil {
				return err
			}
			for _, tid := range tids {
				events = append(events, pendingThreadEvent{
					ThreadID:  tid,
					EventType: "session.expired",
					Payload: map[string]any{
						"thread_id":  tid,
						"session_id": sess.SessionID,
					},
				})
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return len(expired), events, nil
}

func (s *WorkerService) sweepOrphanActions(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	openActions, err := s.repo.ListOpenActions(ctx)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, act := range openActions {
		// Manual compaction actions are human-driven ("type /compact") and
		// stay open until observed/closed or cancelled on session end.
		if isCompactActionType(act.Type) {
			continue
		}
		var reason string
		switch act.State {
		case domain.ActionStateRequested:
			if now.Sub(act.RequestedAt) >= s.cfg.OrphanRequestedTimeout {
				reason = fmt.Sprintf("Action was not picked up by %s within %s.", fallbackMachine(act.MachineName), s.cfg.OrphanRequestedTimeout)
			}
		case domain.ActionStateInProgress:
			if now.Sub(act.RequestedAt) >= s.cfg.OrphanInProgressTimeout {
				reason = fmt.Sprintf("Action timed out in progress on %s after %s.", fallbackMachine(act.MachineName), s.cfg.OrphanInProgressTimeout)
			}
		}
		if reason == "" {
			continue
		}

		resPayload, _ := json.Marshal(map[string]any{
			"status":         "expired",
			"detail":         reason,
			"expired":        true,
			"previous_state": act.State,
		})

		var failed bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.FailOrphanAction(txCtx, act.ID, act.State, resPayload, now)
			if err != nil || !ok {
				return err
			}
			failed = true
			if isLaunchActionType(act.Type) {
				if act.OriginThreadID != nil {
					evData, _ := json.Marshal(map[string]any{"action": act.ID, "reason": reason})
					content := fmt.Sprintf("Session launch failed (action #%d): %s", act.ID, reason)
					_, _, err = s.repo.InsertSystemMessage(txCtx, *act.OriginThreadID, content, "launch_failed", evData, nil, nil, now)
					if err != nil {
						return err
					}
				}
				_, _, err = s.repo.AbandonHandoffByLaunchAction(txCtx, act.ID, "Successor launch expired: "+reason, now)
				return err
			}
			if isTerminateActionType(act.Type) {
				if err := s.repo.MarkHandoffEndFailedByAction(txCtx, act.ID); err != nil {
					return err
				}
				if act.OriginThreadID != nil {
					evData, _ := json.Marshal(map[string]any{"action": act.ID, "reason": reason})
					content := fmt.Sprintf("Session termination failed (action #%d): %s", act.ID, reason)
					_, _, err = s.repo.InsertSystemMessage(txCtx, *act.OriginThreadID, content, "end_failed", evData, nil, nil, now)
					return err
				}
			}
			return nil
		})
		if err != nil {
			return count, events, err
		}
		if failed {
			count++
			if act.OriginThreadID != nil {
				events = append(events, pendingThreadEvent{
					ThreadID:  *act.OriginThreadID,
					EventType: "action.failed",
					Payload: map[string]any{
						"thread_id": *act.OriginThreadID,
						"action_id": act.ID,
						"type":      act.Type,
						"state":     domain.ActionStateFailed,
					},
				})
			}
		}
	}
	return count, events, nil
}

func (s *WorkerService) sweepHandoffs(ctx context.Context, now time.Time) (int, []pendingMachineEvent, error) {
	var (
		count         int
		machineEvents []pendingMachineEvent
	)

	// 1. Abandon overdue or broken active handoffs.
	activeHandoffs, err := s.repo.ListActiveHandoffs(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, h := range activeHandoffs {
		var reason string
		if h.DueAt != nil && !h.DueAt.After(now) {
			if h.State == domain.HandoffStateNote {
				reason = "Handoff note deadline expired."
			} else {
				reason = "Successor session declaration deadline expired."
			}
		} else if h.State == domain.HandoffStateNote && h.SessionEnded {
			reason = "Session ended before depositing its handoff note."
		} else if h.State == domain.HandoffStateLaunch && (h.ActionState == domain.ActionStateFailed || h.ActionState == domain.ActionStateRejected || h.ActionState == domain.ActionStateCancelled) {
			reason = fmt.Sprintf("Successor launch action ended in state %s.", h.ActionState)
		}
		if reason == "" {
			continue
		}

		var abandoned bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.AbandonHandoff(txCtx, h.ID, reason, now)
			if err != nil || !ok {
				return err
			}
			abandoned = true
			if !h.SessionEnded {
				line := fmt.Sprintf("Handoff #%d abandoned: %s", h.ID, reason)
				_, err = s.repo.InsertBreadcrumb(txCtx, h.AgentID, &h.SessionID, nil, domain.BreadcrumbKindSignal, line, nil, now)
			}
			return err
		})
		if err != nil {
			return count, machineEvents, err
		}
		if abandoned {
			count++
		}
	}

	// 2. Finish pending gentle ends for completed handoffs.
	pendingEnds, err := s.repo.ListPendingHandoffEnds(ctx)
	if err != nil {
		return count, machineEvents, err
	}
	for _, pe := range pendingEnds {
		force := now.Sub(pe.WaitEndsAt) >= s.cfg.HandoffGentleEndMaxWait
		if !pe.SessionEnded && !force && s.ephemeral != nil {
			if pres, err := s.ephemeral.GetPresence(ctx, pe.SessionID); err == nil && pres != nil && pres.InTurn != nil && *pres.InTurn {
				continue
			}
		}

		var (
			done bool
			act  domain.Action
		)
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			if pe.SessionEnded {
				ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "closed", nil)
				done = ok
				return err
			}
			if pe.LaunchedByAgora {
				var (
					parentActionID *int64
					spawnActPtr    *domain.Action
				)
				if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(txCtx, pe.SessionID, pe.MachineID, pe.SessionKey); spawnErr == nil {
					pid := spawnAct.ID
					parentActionID = &pid
					spawnCopy := spawnAct
					spawnActPtr = &spawnCopy
				}
				params, _ := json.Marshal(buildTerminateActionParams(terminatePayloadInput{
					MachineID:  pe.MachineID,
					SessionID:  pe.SessionID,
					Tool:       inferSessionTool(pe.Adapter, pe.AgentType),
					SessionKey: pe.SessionKey,
					Code:       pe.Code,
					PID:        pe.PID,
					CWD:        pe.CWD,
					HandoffID:  pe.ID,
					SpawnAct:   spawnActPtr,
				}))
				var txErr error
				act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
					Type:            domain.ActionTypeSessionTerminate,
					TargetSessionID: &pe.SessionID,
					RequesterKind:   "operator",
					RequesterHandle: "Agora",
					OriginThreadID:  pe.OriginThreadID,
					ParentActionID:  parentActionID,
					Depth:           1,
					State:           domain.ActionStateRequested,
					Parameters:      params,
					RequestedAt:     now,
				})
				if txErr != nil {
					return txErr
				}
				ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "terminated", &act.ID)
				done = ok
				return err
			}
			ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "marked", nil)
			if err != nil || !ok {
				return err
			}
			done = true
			line := fmt.Sprintf("Session handed off (handoff #%d completed).", pe.ID)
			_, err = s.repo.InsertBreadcrumb(txCtx, pe.AgentID, &pe.SessionID, nil, domain.BreadcrumbKindSignal, line, nil, now)
			return err
		})
		if err != nil {
			return count, machineEvents, err
		}
		if done {
			count++
			if act.ID > 0 {
				machineEvents = append(machineEvents, pendingMachineEvent{
					MachineID: pe.MachineID,
					EventType: "action.created",
					Payload: map[string]any{
						"action_id":  act.ID,
						"machine_id": pe.MachineID,
						"type":       act.Type,
					},
				})
			}
		}
	}

	return count, machineEvents, nil
}

func (s *WorkerService) sweepPendingInvitations(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	due, err := s.repo.ListDuePendingInvitations(ctx, now)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, inv := range due {
		var expired bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.ExpirePendingInvitation(txCtx, inv.ID, now)
			if err != nil || !ok {
				return err
			}
			expired = true
			if inv.ThreadState != domain.ThreadStateArchived {
				evData, _ := json.Marshal(map[string]any{
					"by":       inv.InvitedByKind,
					"who":      inv.InvitedByLabel,
					"invitee":  inv.AgentHandle,
					"agent_id": inv.AgentID,
					"pending":  "expired",
				})
				content := fmt.Sprintf("Pending invitation for %s expired without a session.", inv.AgentHandle)
				_, _, err = s.repo.InsertSystemMessage(txCtx, inv.ThreadID, content, "invited", evData, nil, nil, now)
			}
			return err
		})
		if err != nil {
			return count, events, err
		}
		if expired {
			count++
			events = append(events, pendingThreadEvent{
				ThreadID:  inv.ThreadID,
				EventType: "invitation.expired",
				Payload: map[string]any{
					"thread_id":     inv.ThreadID,
					"invitation_id": inv.ID,
				},
			})
		}
	}
	return count, events, nil
}

func (s *WorkerService) sweepExpiredAvailabilities(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	expiredRows, err := s.repo.ListExpiredAvailabilities(ctx, now)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, av := range expiredRows {
		var (
			tids []int64
			done bool
		)
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			tids, done, txErr = s.repo.ExpireAvailability(txCtx, av, now)
			return txErr
		})
		if err != nil {
			return count, events, err
		}
		if done {
			count++
			for _, tid := range tids {
				events = append(events, pendingThreadEvent{
					ThreadID:  tid,
					EventType: "availability.expired",
					Payload: map[string]any{
						"thread_id":       tid,
						"availability_id": av.ID,
					},
				})
			}
		}
	}
	return count, events, nil
}

// --- EventBus Fan-Out Helpers ---

func (s *WorkerService) publishThreadEvents(ctx context.Context, events []pendingThreadEvent, at time.Time) {
	if s.bus == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		raw, err := json.Marshal(ev.Payload)
		if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
			continue
		}
		channels := []string{
			fmt.Sprintf("thread_%d", ev.ThreadID),
		}
		if aud, err := s.repo.GetThreadAudience(ctx, ev.ThreadID); err == nil {
			for _, mid := range aud.MachineIDs {
				if mid > 0 {
					channels = append(channels, fmt.Sprintf("machine_%d", mid))
				}
			}
			for _, uid := range aud.UserIDs {
				if uid > 0 {
					channels = append(channels, fmt.Sprintf("user_%d", uid))
				}
			}
			if aud.TeamID != nil && *aud.TeamID > 0 {
				channels = append(channels, fmt.Sprintf("team_%d", *aud.TeamID))
			}
		}
		for _, ch := range channels {
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       ev.EventType,
				Payload:    raw,
				OccurredAt: at,
			})
		}
	}
}

func (s *WorkerService) publishMachineEvents(ctx context.Context, events []pendingMachineEvent, at time.Time) {
	if s.bus == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		if ev.MachineID <= 0 {
			continue
		}
		raw, err := json.Marshal(ev.Payload)
		if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
			continue
		}
		for _, ch := range []string{
			actionChannel(ev.MachineID),
			connectorChannel(ev.MachineID),
		} {
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       ev.EventType,
				Payload:    raw,
				OccurredAt: at,
			})
		}
	}
}

// RunStuckSessionsTick evaluates stuck-agent conditions under an advisory lock.
func (s *WorkerService) RunStuckSessionsTick(ctx context.Context) (int, error) {
	if s == nil || s.stuck == nil {
		return 0, nil
	}
	var count int
	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKeyStuckSessions, func(lockCtx context.Context) error {
		n, evalErr := s.stuck.Evaluate(lockCtx)
		count = n
		return evalErr
	})
	if err != nil || !acquired {
		return 0, err
	}
	return count, nil
}

func isLaunchActionType(t string) bool {
	return t == "agora/host.session.spawn" || t == "launch"
}

func isTerminateActionType(t string) bool {
	return t == "agora/session.terminate" || t == "terminate"
}

func isCompactActionType(t string) bool {
	return t == domain.ActionTypeSessionCompact || t == "compact" || t == "compacter"
}

func fallbackMachine(name string) string {
	if strings.TrimSpace(name) == "" {
		return "unknown host"
	}
	return name
}
