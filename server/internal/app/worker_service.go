package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sort"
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
	lockKeyThreadZDR        int64 = 0x61676f726100000a
	lockKeyWarmHibernate    int64 = 0x61676f726100000b

	creditAlertTTL = 90 * 24 * time.Hour
	creditAlertCap = 4096

	// skippedTickAlertThreshold is the number of consecutive lock skips after
	// which a worker loop reports an error: one skip is normal mutual exclusion,
	// a run of them means the sweep is halted.
	skippedTickAlertThreshold = 3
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
	// Location is the instance time zone of recurring wake-ups (nil: UTC).
	Location *time.Location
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

type pendingThreadEvent struct {
	ThreadID  int64
	EventType string
	Payload   map[string]any
}

type pendingMachineEvent struct {
	MachineID    int64
	EventType    string
	Payload      map[string]any
	DeliveryOnly bool
}

// WorkerService executes all periodic background tasks in agora-server:
// fast 60-second loops (wakeups, gateways, secrets, credit failover,
// end-without-thread, silent launches, deck filing breadcrumbs) and the
// 10-minute periodic sweeper (thread freshness, idle sessions, orphan actions,
// handoffs, invitations, availabilities, and retention purges).
// WarmHibernateOrchestrator is the subset of OrchestrationService used by
// WorkerService to request warm hibernation handoffs and wake hibernated
// handoffs when scheduled wakeups fire.
type WarmHibernateOrchestrator interface {
	RequestHandoff(ctx context.Context, actor domain.Actor, sessionID int64, in RequestHandoffInput) (domain.Handoff, error)
	WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error)
}

type WorkerService struct {
	tx            ports.TxManager
	repo          ports.WorkerRepository
	bus           ports.EventBus
	ephemeral     ports.EphemeralStore
	clock         ports.Clock
	logger        *slog.Logger
	cfg           WorkerConfig
	stuck         *StuckSessionDetector
	warmHibernate WarmHibernateOrchestrator

	mu                   sync.Mutex
	creditAlertsSent     map[creditAlertKey]time.Time
	creditResetWakesSent map[creditResetWakeKey]time.Time
	skippedTicks         map[string]int
}

// SetStuckDetector attaches a StuckSessionDetector to be evaluated on each fast worker tick.
func (s *WorkerService) SetStuckDetector(d *StuckSessionDetector) {
	if s == nil {
		return
	}
	s.stuck = d
}

// SetWarmHibernateOrchestrator attaches the orchestration service used for
// warm hibernation triggers and wakeup-driven wakes.
func (s *WorkerService) SetWarmHibernateOrchestrator(o WarmHibernateOrchestrator) {
	if s == nil {
		return
	}
	s.warmHibernate = o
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
		tx:                   tx,
		repo:                 repo,
		bus:                  bus,
		ephemeral:            ephemeral,
		clock:                clk,
		logger:               logger,
		cfg:                  cfg.withDefaults(),
		creditAlertsSent:     make(map[creditAlertKey]time.Time),
		creditResetWakesSent: make(map[creditResetWakeKey]time.Time),
		skippedTicks:         make(map[string]int),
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
		{name: "thread_zdr", interval: s.cfg.FastInterval, fn: s.RunThreadZDRTick},
		{name: "warm_hibernate", interval: s.cfg.FastInterval, fn: s.RunWarmHibernateTick},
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
		// A panic in one tick must not kill the server: the loop reports it and
		// keeps its cadence on the next tick.
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("worker loop tick panicked",
					slog.String("loop", name),
					slog.Any("panic", r),
					slog.String("stack", string(debug.Stack())),
				)
			}
		}()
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

// withTickLock runs fn under the loop's advisory lock. A lock held by a
// neighbouring instance is normal mutual exclusion and stays silent; a run of
// consecutive skips means the sweep is halted, and only then does it deserve
// an error line.
func (s *WorkerService) withTickLock(ctx context.Context, loop string, lockKey int64, fn func(ctx context.Context) error) (bool, error) {
	acquired, err := s.repo.WithAdvisoryLock(ctx, lockKey, fn)
	if acquired || err != nil {
		s.resetSkippedTicks(loop)
		return acquired, err
	}
	if n := s.recordSkippedTick(loop); n >= skippedTickAlertThreshold {
		s.logger.Error("worker loop tick skipped repeatedly, advisory lock held by another instance",
			slog.String("loop", loop),
			slog.Int("consecutive_skips", n),
		)
	}
	return false, nil
}

func (s *WorkerService) recordSkippedTick(loop string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skippedTicks[loop]++
	return s.skippedTicks[loop]
}

func (s *WorkerService) resetSkippedTicks(loop string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.skippedTicks, loop)
}

// --- 1. Wakeups Loop ---

// RunWakeupsTick stops wakeups on closed/archived threads and atomically claims
// and fires all active wakeups whose next_fire_at <= now.
func (s *WorkerService) RunWakeupsTick(ctx context.Context) (int, error) {
	var (
		total          int
		events         []pendingThreadEvent
		firedThreadIDs []int64
	)
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "wakeups", lockKeyWakeups, func(lockCtx context.Context) error {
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

				recipients, err := s.repo.CountWakeupRecipients(txCtx, w.ThreadID)
				if err != nil {
					return err
				}
				if recipients == 0 {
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

				nextFire := computeNextWakeupFire(w, now, s.cfg.Location)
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
					"delivered_to": recipients,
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
				if err := s.repo.MarkWakeupFired(txCtx, w.ID, msgID, recipients, nextFire, newState, endReason, now); err != nil {
					return err
				}
				total++
				firedThreadIDs = append(firedThreadIDs, w.ThreadID)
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
	if s.warmHibernate != nil && len(firedThreadIDs) > 0 {
		seenThreads := make(map[int64]struct{}, len(firedThreadIDs))
		for _, tid := range firedThreadIDs {
			if _, dup := seenThreads[tid]; dup {
				continue
			}
			seenThreads[tid] = struct{}{}
			if _, wakeErr := s.warmHibernate.WakeHibernatedHandoffsForThread(ctx, tid, nil); wakeErr != nil {
				s.logger.Warn("wake hibernated handoffs on scheduled wakeup failed",
					slog.Int64("thread_id", tid),
					slog.String("error", wakeErr.Error()),
				)
			}
		}
	}
	return total, nil
}

// RunWarmHibernateTick evaluates open sessions whose owners enabled warm
// hibernation and triggers a 'hibernate' handoff while the prompt cache is
// still warm.
func (s *WorkerService) RunWarmHibernateTick(ctx context.Context) (int, error) {
	if s.warmHibernate == nil {
		return 0, nil
	}
	whRepo, ok := s.repo.(ports.WarmHibernateWorkerRepository)
	if !ok {
		return 0, nil
	}
	var triggered int
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "warm_hibernate", lockKeyWarmHibernate, func(lockCtx context.Context) error {
		candidates, err := whRepo.ListWarmHibernateCandidates(lockCtx)
		if err != nil {
			return err
		}
		for _, row := range candidates {
			inTurn := false
			if s.ephemeral != nil {
				if pres, pErr := s.ephemeral.GetPresence(lockCtx, row.SessionID); pErr == nil && pres != nil {
					if (pres.InTurn != nil && *pres.InTurn) ||
						pres.PulseState == "alive_busy" ||
						pres.ActivityState == "working" {
						inTurn = true
					}
				}
			}
			lastActivity := row.StartedAt
			if row.LastMessageAt != nil && row.LastMessageAt.After(lastActivity) {
				lastActivity = *row.LastMessageAt
			}
			if row.LastActivityMinute != nil && row.LastActivityMinute.After(lastActivity) {
				lastActivity = *row.LastActivityMinute
			}

			dec := domain.EvaluateWarmHibernate(row.Settings, domain.WarmHibernateCandidate{
				SessionID:              row.SessionID,
				SessionEnded:           row.SessionEnded,
				AutoSuccessorExcluded:  row.AutoSuccessorExcluded,
				LaunchedByAgora:        row.LaunchedByAgora,
				HasActiveHandoff:       row.HasActiveHandoff,
				AlreadyRelayed:         row.AlreadyRelayed,
				HasPendingTerminate:      row.HasPendingTerminate,
				HasOpenThread:            row.HasOpenThread,
				InTurn:                   inTurn,
				AbandonedHibernateCount:  row.AbandonedHibernateCount,
				LastAbandonedHibernateAt: row.LastAbandonedHibernateAt,
				LastActivityAt:           lastActivity,
				MetricNature:           row.MetricNature,
				ContextUsed:            row.ContextUsed,
				TokensRequestCount:     row.TokensRequestCount,
				ActivityCumulativeToks: row.ActivityCumulativeToks,
			}, now)
			if !dec.Eligible {
				continue
			}

			opActor := domain.Actor{
				Kind:      domain.ActorOperator,
				UserID:    row.OwnerUserID,
				UserLogin: row.OwnerLogin,
			}
			_, hErr := s.warmHibernate.RequestHandoff(lockCtx, opActor, row.SessionID, RequestHandoffInput{
				Reason:           dec.Reason,
				TriggerKind:      domain.HandoffTriggerHibernate,
				TriggerContext:   dec.TriggerContext,
				TriggerThreshold: dec.TriggerThreshold,
			})
			if hErr != nil {
				s.logger.Warn("warm hibernate handoff request failed",
					slog.Int64("session_id", row.SessionID),
					slog.Int64("owner_user_id", row.OwnerUserID),
					slog.String("floor_kind", dec.FloorKind),
					slog.String("error", hErr.Error()),
				)
				continue
			}
			triggered++
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}
	return triggered, nil
}

func computeNextWakeupFire(w ports.WorkerWakeupRow, now time.Time, loc *time.Location) *time.Time {
	return domain.ComputeNextWakeupFire(w.FirstFireAt, w.IntervalSeconds, w.Days, w.EndsAt, now, loc)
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

	acquired, err := s.withTickLock(ctx, "gateways", lockKeyGateways, func(lockCtx context.Context) error {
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

	acquired, err := s.withTickLock(ctx, "secrets", lockKeySecrets, func(lockCtx context.Context) error {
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
	accounts, err := s.repo.ListOwnerToolAccounts(ctx, ownerID)
	if err != nil || len(accounts) == 0 {
		return 0, nil, nil, err
	}
	quotas, err := s.repo.ListOwnerQuotas(ctx, ownerID)
	if err != nil {
		return 0, nil, nil, err
	}
	suspensions := domain.SwitchingSuspensions(accounts)
	launchOutcomes, err := s.repo.ListRecentProviderLaunchOutcomes(ctx, ownerID, now.Add(-domain.LaunchFailureWindow))
	if err != nil {
		return 0, nil, nil, err
	}
	failingProviders := domain.ProviderRepeatedLaunchFailures(launchOutcomes, now)
	if len(quotas) == 0 && len(suspensions) == 0 && len(failingProviders) == 0 {
		return 0, nil, nil, nil
	}
	sessions, err := s.repo.ListOpenCreditSessions(ctx, ownerID)
	if err != nil || len(sessions) == 0 {
		return 0, nil, nil, err
	}
	var heldMessages map[int64]ports.WorkerHeldMessages
	if len(suspensions) > 0 {
		since := now
		for _, at := range suspensions {
			if at.Before(since) {
				since = at
			}
		}
		if heldMessages, err = s.repo.ListHeldMessages(ctx, ownerID, since); err != nil {
			return 0, nil, nil, err
		}
	}
	autoSwitch, err := s.repo.GetOwnerAutoSwitchOnUnavailable(ctx, ownerID)
	if err != nil {
		return 0, nil, nil, err
	}
	installations, err := s.repo.ListOwnerInstallations(ctx, ownerID)
	if err != nil {
		return 0, nil, nil, err
	}
	overrides, err := s.repo.ListUserLevelOverrides(ctx, ownerID)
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

	var (
		effects       int
		switches      int
		threadEvents  []pendingThreadEvent
		machineEvents []pendingMachineEvent
	)

	// Wake machines whose credit-paused sessions had an exhausted window pass
	// resets_at + CreditResetWakeDelay (30s) and are no longer blocked.
	wokenMachines := make(map[int64]bool)
	for _, sess := range sessions {
		if wokenMachines[sess.MachineID] {
			continue
		}
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		prov := domain.ToolInstallationsProviderOnMachine(tool, sess.MachineID, installations, accounts)
		if prov == "" {
			prov = domain.ProviderOfTool(tool)
		}
		if prov == "" {
			continue
		}
		scopes := domain.ScopesForModel(tool, sess.Model, prov)
		windows := quotasByProv[prov]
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

	// Sessions stopped by an unavailable subscription (exhausted credit,
	// human suspension, or repeated launch failures) while something awaits
	// them: a message, or the handoff note they can no longer write.
	type blockedSession struct {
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
	var blocked []blockedSession
	for _, sess := range sessions {
		tool := inferSessionTool(sess.Adapter, sess.AgentType)
		prov := domain.ToolInstallationsProviderOnMachine(tool, sess.MachineID, installations, accounts)
		if prov == "" {
			prov = domain.ProviderOfTool(tool)
		}
		if prov == "" {
			continue
		}
		provKey := prov
		c := blockedSession{sess: sess, tool: tool, provider: prov}
		if at, ok := suspensions[provKey]; ok {
			c.cause = domain.UnavailableCauseSuspended
			c.suspendedAt = &at
		} else if window := domain.CreditExhausted(quotasByProv[prov], domain.ScopesForModel(tool, sess.Model, prov), now); window != nil {
			c.cause = domain.UnavailableCauseExhausted
			c.window = *window
		} else if _, ok := failingProviders[provKey]; ok {
			c.cause = domain.UnavailableCauseLaunchFailures
		} else {
			continue
		}
		c.handoffWaiting = sess.HasActiveHandoff && sess.ActiveHandoffID != nil && sess.ActiveHandoffState == domain.HandoffStateNote
		if sess.HasPendingTerminate || (sess.HasActiveHandoff && !c.handoffWaiting) {
			continue // already leaving
		}
		awaited := domain.MessageAwaitsSession(sess.WaitingSince, now)
		if c.cause == domain.UnavailableCauseSuspended {
			awaited = domain.MessageHeldBySuspension(heldMessages[sess.SessionID].Since, *c.suspendedAt)
		}
		if !c.handoffWaiting && !awaited {
			continue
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
		if c.cause != domain.UnavailableCauseSuspended && !c.project.ClientZDR && manualOnly[prov] {
			continue
		}
		blocked = append(blocked, c)
	}
	if len(blocked) == 0 {
		return effects, threadEvents, machineEvents, nil
	}

	// Waiting handoffs first, then the sessions a human works with.
	sort.SliceStable(blocked, func(i, j int) bool {
		prio := func(c blockedSession) int {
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

	quotaAccounts := make(map[string]domain.QuotaAccount, len(quotasByProv))
	for prov, windows := range quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, windows, now)
	}
	arbiter := domain.NewDefaultArbiter()
	arbiter.ManualOnly = manualOnly
	arbiter.Suspended = domain.SuspendedProviders(accounts)
	arbiter.Unknown = domain.UnknownFillings(accounts, quotas, now)
	arbiter.Weights = domain.LaunchWeights(accounts)
	arbiter.AccountTiers = domain.BillingTiersOf(accounts)
	arbiter.QuotaPaused = domain.QuotaPausedProviders(accounts, now)
	var activeByAccount map[int64]int
	hasLocal := false
	for _, acc := range accounts {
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
	arbiter.LocalUnavailable = domain.LocalUnavailableOf(installations, accounts, activeByAccount)
	// A suspended account is never a failover target.
	targetInstallations := domain.WithoutSuspendedInstallations(installations, accounts)

	var lastSwitchByProv map[string]time.Time
	if acRepo, ok := s.repo.(ports.CreditAntiCascadeRepository); ok {
		if recentSwitches, swErr := acRepo.ListRecentCreditSwitches(ctx, ownerID, now.Add(-domain.CreditTargetCooldown)); swErr == nil {
			lastSwitchByProv = domain.LatestCreditSwitchByProvider(recentSwitches, now)
		}
	}

	for _, c := range blocked {
		idle, idleKnown := creditSessionIdle(presences[c.sess.SessionID])

		var (
			targetInst *domain.Installation
			target     domain.AvailableModel
		)
		switchHistory := domain.CreditSwitchHistory{
			// Once per lineage prevents back and forth on quota or launch failures.
			// A suspension is a human act and never targets a suspended subscription.
			LineageSwitched: c.sess.CreditSwitchedLineage && c.cause != domain.UnavailableCauseSuspended,
			LaunchedByAgora: c.sess.LaunchedByAgora,
			Excluded:        c.sess.AutoSuccessorExcluded,
			AlreadyRelayed:  c.sess.AlreadyRelayed,
			AbandonedCount:  c.sess.AbandonedAutoCount,
			LastAbandonedAt: c.sess.LastAbandonedAt,
		}
		// Suspending is the human's own act: it always switches, regardless of
		// auto_switch_on_unavailable. Exhausted credit and repeated launch
		// failures require the setting.
		if c.projectErr == nil && (autoSwitch || c.cause == domain.UnavailableCauseSuspended) && domain.CreditSwitchAllowed(switchHistory, now) {
			// Find the best target of the same level on the same machine, respecting ZDR.
			zdrRequired := true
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
					for _, inst := range installations {
						if inst.MachineID == c.sess.MachineID {
							machInsts = append(machInsts, inst)
						}
					}
					zdrRequired = domain.SessionRequiresZDR(c.sess.CWD, c.sess.Repo, machInsts, choices)
				}
			}
			rank := domain.ContinuationRank(c.tool, c.sess.Model, c.sess.Reasoning, overrides)
			sessInstallations := domain.InstallationsForProject(targetInstallations, accounts, c.project)
			var onMachine []domain.Installation
			for _, inst := range sessInstallations {
				if inst.MachineID == c.sess.MachineID {
					onMachine = append(onMachine, inst)
				}
			}
			// As for a launch, a model of the grid takes the exact ID its tool declares:
			// the host connector refuses any other. ZDR is judged in pickFailoverTarget,
			// once the repository and the owner's marks have been read.
			sessCatalog := resolveArbitrableModelsForAccounts(onMachine, accounts, false, overrides)
			if c.project.ClientZDR || c.project.NoSupervised {
				if c.project.ClientZDR {
					// The owner's marks replace the ZDR requirement of the repository.
					zdrRequired = false
				}
				sessCatalog = domain.ModelsOffered(sessCatalog, onMachine, accounts, c.project, c.project.ClientZDR || zdrRequired)
			}
			targetInst, target = pickFailoverTarget(
				arbiter.ForProject(c.project, accounts), sessCatalog, quotaAccounts, quotasByProv, lastSwitchByProv, sessInstallations, accounts,
				c.sess.MachineID, c.provider, c.tool, rank, c.cause, failingProviders, now, zdrRequired,
			)
			// No successor in a project the owner has not approved.
			if targetInst != nil && choicesRead &&
				domain.RepositoryToApprove(targetInst.Tool, machInsts, c.sess.Repo, c.sess.CWD, machChoices) != nil {
				targetInst = nil
			}
		}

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
			n, events := s.postCreditAlert(ctx, c.sess, c.provider, c.window, c.suspendedAt, heldMessages[c.sess.SessionID].ThreadIDs, c.project, now)
			effects += n
			threadEvents = append(threadEvents, events...)
			continue
		}
		if !idle || switches >= 1 ||
			(c.sess.LastGlobalAutoAt != nil && now.Before(c.sess.LastGlobalAutoAt.Add(time.Minute))) {
			continue // next tick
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
		if c.sess.LaunchOriginThreadID != nil {
			paramsMap["thread_id"] = *c.sess.LaunchOriginThreadID
		}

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
					RequesterHandle: "Agora",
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
			params, _ := json.Marshal(paramsMap)
			targetAccountID := resolveTargetAccountID(*targetInst, target.Account, accounts)
			var txErr error
			act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
				Type:                 domain.ActionTypeSessionSpawn,
				TargetInstallationID: &targetInst.ID,
				TargetToolAccountID:  targetAccountID,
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

func (s *WorkerService) sessionProjectMarks(ctx context.Context, ownerID, sessionID int64) (domain.ProjectMarks, error) {
	repository, ok := s.repo.(ports.ProjectMarksRepository)
	if !ok {
		return domain.ProjectMarks{NoProject: true}, nil
	}
	return sessionProjectMarks(ctx, repository, ownerID, sessionID)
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

// postCreditAlert tells the threads where a message awaits the session that its
// subscription is exhausted or suspended, once each time in each thread.
func (s *WorkerService) postCreditAlert(
	ctx context.Context,
	sess ports.WorkerCreditSession,
	provider string,
	window domain.QuotaWindow,
	suspendedAt *time.Time,
	heldThreadIDs []int64,
	project domain.ProjectMarks,
	now time.Time,
) (int, []pendingThreadEvent) {
	label := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	evMap := map[string]any{
		"by":       "credit_exhausted",
		"session":  label,
		"provider": provider,
	}
	var resetKey, content string
	threadIDs := sess.WaitingThreadIDs
	if suspendedAt != nil {
		resetKey = "suspended:" + suspendedAt.UTC().Format(time.RFC3339)
		content = fmt.Sprintf("Subscription suspended: messages for %s wait (%s).", label, provider)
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
		if window.ResetsAt != nil {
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

	var (
		posted int
		events []pendingThreadEvent
	)
	acRepo, hasACRepo := s.repo.(ports.CreditAntiCascadeRepository)
	for _, tid := range threadIDs {
		if suspendedAt == nil {
			if hasACRepo {
				if already, err := acRepo.CreditPauseNoticeAlreadyPosted(ctx, tid, provider, resetKey); err == nil && already {
					continue
				}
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

func installationHasZDRProvider(inst domain.Installation, accounts []domain.ToolAccount) bool {
	if len(inst.Accounts) > 0 {
		accByID := make(map[int64]string, len(accounts))
		for _, acc := range accounts {
			accByID[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
		}
		checked := false
		for _, ia := range inst.Accounts {
			if prov := accByID[ia.ToolAccountID]; prov != "" {
				checked = true
				if domain.ProviderGuaranteesZDR(prov) {
					return true
				}
			}
		}
		if checked {
			return false
		}
	}
	return domain.InstallationGuaranteesZDR(inst, accounts)
}

// pickFailoverTarget returns the installation and model a session of this level
// moves to on its machine, when its own provider is unavailable.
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
		if !installationHasHealthyProvider(inst, accounts, failingProviders) {
			continue
		}
		if zdrRequired && !installationHasZDRProvider(inst, accounts) {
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
		if zdrRequired && !domain.ModelGuaranteesZDR(m) {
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

type creditRescueContextProvider interface {
	BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error)
	ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error)
	ListRecentThreadMessages(ctx context.Context, sessionID int64, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error)
}

func (s *WorkerService) buildRescueHandoffInstruction(
	ctx context.Context,
	sess ports.WorkerCreditSession,
	cause domain.UnavailableCause,
	targetTool, targetModel, reasoning string,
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
			if rm, err := prov.ListRecentThreadMessages(ctx, sess.SessionID, tids, domain.HandoffFallbackLastN); err == nil {
				recent = rm
			}
		}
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
		Requester:      "Agora",
		OldSession:     oldLabel,
		OriginalRole:   sess.Role,
		OriginalBrief:  sess.LaunchBrief,
		EmergencyCause: cause,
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

	acquired, err := s.withTickLock(ctx, "end_without_thread", lockKeyEndWithoutThread, func(lockCtx context.Context) error {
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

	acquired, err := s.withTickLock(ctx, "silent_launch", lockKeySilentLaunch, func(lockCtx context.Context) error {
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

// RunDeckReadingTick tells the session that deposited a deck, or the one that took over
// from it, that the human filed it, once the undo grace period has elapsed. When neither
// is alive, nobody is told. The filings are marked as signalled either way.
func (s *WorkerService) RunDeckReadingTick(ctx context.Context) (int, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()
	olderThan := now.Add(-s.cfg.FilingBreadcrumbDelay)

	acquired, err := s.withTickLock(ctx, "deck_reading", lockKeyDeckReading, func(lockCtx context.Context) error {
		filings, err := s.repo.ListPendingFilings(lockCtx, olderThan)
		if err != nil {
			return err
		}
		if len(filings) == 0 {
			return nil
		}

		type groupKey struct {
			UserID, AgentID, SessionID, ThreadID int64 // no session: nobody to tell
		}
		targets := make(map[int64]domain.WakeTarget)
		groups := make(map[groupKey][]ports.WorkerPendingFiling)
		var order []groupKey
		for _, f := range filings {
			k := groupKey{UserID: f.UserID, ThreadID: f.ThreadID}
			if f.CreatedSession != nil {
				target, known := targets[*f.CreatedSession]
				if !known {
					chain, err := s.repo.DoneSessionChain(lockCtx, *f.CreatedSession)
					if err != nil {
						return err
					}
					target, _ = domain.SessionToTell(chain)
					targets[*f.CreatedSession] = target
				}
				if target.SessionID != nil {
					k.AgentID, k.SessionID = target.AgentID, *target.SessionID
				}
			}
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
				if k.SessionID > 0 && humanCount > 0 && first.ThreadState == domain.ThreadStateOpen {
					line := fmt.Sprintf("%s filed %d document(s) in thread #%d (%s).", first.UserName, humanCount, first.ThreadID, first.ThreadSubject)
					tid := first.ThreadID
					if _, err := s.repo.InsertBreadcrumb(txCtx, k.AgentID, &k.SessionID, &tid, domain.BreadcrumbKindSignal, line, nil, now); err != nil {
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

	acquired, err := s.withTickLock(ctx, "sweeper", lockKeySweeper, func(lockCtx context.Context) error {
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
		silent := false
		if h.State == domain.HandoffStateNote && h.SessionEnded {
			// The session is already closed: silently cancel the pending
			// handoff_note handoff without notifying the operator that it
			// "remains in place".
			reason = "Session ended before depositing its handoff note."
			silent = true
		} else if h.DueAt != nil && !h.DueAt.After(now) {
			if h.State == domain.HandoffStateNote {
				reason = "Handoff note deadline expired."
			} else {
				reason = "Successor session declaration deadline expired."
			}
		} else if h.State == domain.HandoffStateLaunch && (h.ActionState == domain.ActionStateFailed || h.ActionState == domain.ActionStateRejected || h.ActionState == domain.ActionStateCancelled) {
			reason = fmt.Sprintf("Successor launch action ended in state %s.", h.ActionState)
		} else if domain.LaunchCompletedWithoutSession(h.ActionState, h.ActionResult) {
			// A finished launch that declared no successor session left the
			// relay with nothing to wait for: fail it now, not on its deadline.
			reason = "Successor launch action completed without declaring a session."
		}
		if reason == "" {
			continue
		}

		var abandoned bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			if silent {
				ok, err := s.repo.SilentlyCancelHandoff(txCtx, h.ID, reason, now)
				if err != nil || !ok {
					return err
				}
				abandoned = true
				return nil
			}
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
		channels := []string{
			actionChannel(ev.MachineID),
			connectorChannel(ev.MachineID),
		}
		if ev.DeliveryOnly {
			channels = []string{machineDeliveryChannel(ev.MachineID)}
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

// RunStuckSessionsTick evaluates stuck-agent conditions under an advisory lock.
func (s *WorkerService) RunStuckSessionsTick(ctx context.Context) (int, error) {
	if s == nil || s.stuck == nil {
		return 0, nil
	}
	var count int
	acquired, err := s.withTickLock(ctx, "stuck_sessions", lockKeyStuckSessions, func(lockCtx context.Context) error {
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
