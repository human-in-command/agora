package app

// Worker service: configuration, construction, run loops and tick locks.

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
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
	WarmHibernateBatchLimit int
	EndWithoutThreadGrace   time.Duration
	SilentLaunchDelay       time.Duration
	SilentLaunchWindow      time.Duration
	FilingBreadcrumbDelay   time.Duration
	ColdCloseAfter          time.Duration
	NoAgentCloseAfter       time.Duration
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
		WarmHibernateBatchLimit: DefaultWarmHibernateBatchLimit,
		EndWithoutThreadGrace:   30 * time.Minute,
		SilentLaunchDelay:       90 * time.Second,
		SilentLaunchWindow:      30 * time.Minute,
		FilingBreadcrumbDelay:   2 * time.Minute,
		ColdCloseAfter:          72 * time.Hour,
		NoAgentCloseAfter:       domain.NoAgentCloseAfter,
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
	if c.WarmHibernateBatchLimit <= 0 {
		c.WarmHibernateBatchLimit = d.WarmHibernateBatchLimit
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
	if c.NoAgentCloseAfter <= 0 {
		c.NoAgentCloseAfter = d.NoAgentCloseAfter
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

// WorkerService executes all periodic background tasks in odea-server:
// fast 60-second loops (wakeups, gateways, secrets, credit failover,
// end-without-thread, silent launches, deck filing breadcrumbs) and the
// 10-minute periodic sweeper (thread freshness, idle sessions, orphan actions,
// handoffs, invitations, availabilities, and retention purges).
// WarmHibernateOrchestrator is the subset of OrchestrationService used by
// WorkerService to request warm hibernation handoffs, wake hibernated
// handoffs when scheduled wakeups fire, and end sleeping sessions the
// end-without-thread loop has kept waiting through its grace period.
type WarmHibernateOrchestrator interface {
	RequestHandoff(ctx context.Context, actor domain.Actor, sessionID int64, in RequestHandoffInput) (domain.Handoff, error)
	WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error)
	GetDeliverySessionStates(ctx context.Context, sessionIDs []int64) (map[int64]domain.DeliverySessionState, error)
	// EndSleepingSession ends a sleeping session on behalf of the
	// end-without-thread loop. It reports false when a wake-up claimed the
	// session first: the wake-up wins, and there is nothing left to end.
	EndSleepingSession(ctx context.Context, sessionID int64, reason string, now time.Time) (bool, error)
}

type WorkerService struct {
	tx                  ports.TxManager
	repo                ports.WorkerRepository
	bus                 ports.EventBus
	ephemeral           ports.EphemeralStore
	clock               ports.Clock
	logger              *slog.Logger
	cfg                 WorkerConfig
	stuck               *StuckSessionDetector
	warmHibernate       WarmHibernateOrchestrator
	handoffRescuer      ExpiredHandoffRescuer
	handoffNoteReminder HandoffNoteReminderSweeper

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

// SetExpiredHandoffRescuer attaches the orchestration service used to rescue
// expired manual handoffs still waiting for a handoff note. The same service
// sweeps due handoff-note reminders (#858), so it is attached here too when
// it implements that sweep.
func (s *WorkerService) SetExpiredHandoffRescuer(r ExpiredHandoffRescuer) {
	if s == nil {
		return
	}
	s.handoffRescuer = r
	if sweeper, ok := r.(HandoffNoteReminderSweeper); ok {
		s.handoffNoteReminder = sweeper
	}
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
