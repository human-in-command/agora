package app_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/goleak"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

// fakeEventBus captures published events for assertions in worker tests.
type fakeEventBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *fakeEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *fakeEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, fmt.Errorf("not implemented in fakeEventBus")
}

func (b *fakeEventBus) hasChannelAndType(channel, evType string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ev := range b.events {
		if ev.Channel == channel && ev.Type == evType {
			return true
		}
	}
	return false
}

func (b *fakeEventBus) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

func startWorkerTestPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testpg.NewDatabase(t)
}

type workerFixture struct {
	userID    int64
	machineID int64
	agentID   int64
	sessionID int64
	threadID  int64
}

func seedWorkerFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, now time.Time) workerFixture {
	t.Helper()
	var fx workerFixture
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, auto_switch_on_unavailable)
		VALUES ('worker_op', 'Worker Operator', 'worker_op@example.test', TRUE, FALSE)
		RETURNING id
	`).Scan(&fx.userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'host-alpha', 'machine', TRUE)
		RETURNING id
	`, fx.userID).Scan(&fx.machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'agent-one', 'example/repo')
		RETURNING id
	`, fx.machineID).Scan(&fx.agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'wk001', 'claude-code', 'push', $2, $2)
		RETURNING id
	`, fx.agentID, now).Scan(&fx.sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('Worker Integration Thread', $1, $2, $3, 'open', $3, 'personal', $4)
		RETURNING id
	`, fx.agentID, fx.sessionID, now, fx.userID).Scan(&fx.threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'creator', $4)
	`, fx.threadID, fx.agentID, fx.sessionID, now); err != nil {
		t.Fatalf("seed participant: %v", err)
	}
	return fx
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestWorkerServiceIntegration(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	bus := &fakeEventBus{}
	txMgr := postgres.NewTxManager(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))

	cfg := app.DefaultWorkerConfig()
	cfg.StaggerLoops = false
	cfg.FastInterval = 40 * time.Millisecond
	cfg.SweeperInterval = 80 * time.Millisecond

	svc := app.NewWorkerService(txMgr, workerRepo, bus, ephemeral, clk, discardLogger, cfg)
	fx := seedWorkerFixture(t, ctx, pool, baseNow)

	// 1. One-shot wakeup due -> posts message, transitions to done, notifies EventBus.
	t.Run("OneShotWakeupDue", func(t *testing.T) {
		bus.reset()
		dueAt := baseNow.Add(-1 * time.Minute)
		var wakeupID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO wakeups (
				thread_id, number, body, first_fire_at, interval_seconds, ends_at,
				next_fire_at, set_by_agent, set_by_session, state
			) VALUES ($1, 1, 'Check deployment status', $2, NULL, $2, $2, $3, $4, 'active')
			RETURNING id
		`, fx.threadID, dueAt, fx.agentID, fx.sessionID).Scan(&wakeupID); err != nil {
			t.Fatalf("insert one-shot wakeup: %v", err)
		}

		n, err := svc.RunWakeupsTick(ctx)
		if err != nil {
			t.Fatalf("RunWakeupsTick: %v", err)
		}
		if n != 1 {
			t.Fatalf("RunWakeupsTick effects = %d, want 1", n)
		}

		var (
			state      string
			fireCount  int
			nextFireAt *time.Time
			lastMsgID  *int64
			finishedAt *time.Time
		)
		if err := pool.QueryRow(ctx, `
			SELECT state, fire_count, next_fire_at, last_message_id, finished_at
			FROM wakeups WHERE id = $1
		`, wakeupID).Scan(&state, &fireCount, &nextFireAt, &lastMsgID, &finishedAt); err != nil {
			t.Fatalf("query wakeup: %v", err)
		}
		if state != domain.WakeupStateDone {
			t.Fatalf("wakeup state = %q, want %q", state, domain.WakeupStateDone)
		}
		if fireCount != 1 || nextFireAt != nil || lastMsgID == nil || finishedAt == nil {
			t.Fatalf("unexpected wakeup post-fire fields: fireCount=%d nextFireAt=%v lastMsgID=%v finishedAt=%v",
				fireCount, nextFireAt, lastMsgID, finishedAt)
		}

		var msgContent, msgEvent string
		if err := pool.QueryRow(ctx, `SELECT content, event FROM messages WHERE id = $1`, *lastMsgID).Scan(&msgContent, &msgEvent); err != nil {
			t.Fatalf("query wakeup message: %v", err)
		}
		if msgEvent != "wake" || !strings.Contains(msgContent, "Check deployment status") {
			t.Fatalf("unexpected wakeup message: event=%q content=%q", msgEvent, msgContent)
		}
		if !bus.hasChannelAndType(fmt.Sprintf("thread_%d", fx.threadID), "message.created") {
			t.Fatal("expected EventBus notification on thread channel")
		}
		if !bus.hasChannelAndType(fmt.Sprintf("user_%d", fx.userID), "message.created") {
			t.Fatal("expected EventBus notification on owner user channel")
		}
	})

	// 2. Recurring wakeup -> posts message, advances next_fire_at, stops at ends_at.
	t.Run("RecurringWakeupAdvancesAndStopsAtUntil", func(t *testing.T) {
		bus.reset()
		firstFire := baseNow
		endsAt := baseNow.Add(10 * time.Minute)
		intervalSec := 300 // 5 minutes
		var wakeupID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO wakeups (
				thread_id, number, body, first_fire_at, interval_seconds, ends_at,
				next_fire_at, set_by_agent, set_by_session, state
			) VALUES ($1, 2, 'Recurring pulse check', $2, $3, $4, $2, $5, $6, 'active')
			RETURNING id
		`, fx.threadID, firstFire, intervalSec, endsAt, fx.agentID, fx.sessionID).Scan(&wakeupID); err != nil {
			t.Fatalf("insert recurring wakeup: %v", err)
		}

		// Tick 1 at T+0: fires #1, advances next_fire_at to T+5m.
		n, err := svc.RunWakeupsTick(ctx)
		if err != nil || n != 1 {
			t.Fatalf("tick 1: n=%d err=%v, want n=1", n, err)
		}
		var state string
		var fireCount int
		var nextFire *time.Time
		if err := pool.QueryRow(ctx, `SELECT state, fire_count, next_fire_at FROM wakeups WHERE id = $1`, wakeupID).Scan(&state, &fireCount, &nextFire); err != nil {
			t.Fatalf("query wakeup after tick 1: %v", err)
		}
		if state != domain.WakeupStateActive || fireCount != 1 || nextFire == nil || !nextFire.Equal(baseNow.Add(5*time.Minute)) {
			t.Fatalf("after tick 1: state=%q count=%d next=%v", state, fireCount, nextFire)
		}

		// Tick 2 at T+10m (at ends_at): fires #2, next would be T+15m > ends_at -> state = done.
		clk.Set(baseNow.Add(10 * time.Minute))
		n, err = svc.RunWakeupsTick(ctx)
		if err != nil || n != 1 {
			t.Fatalf("tick 2: n=%d err=%v, want n=1", n, err)
		}
		if err := pool.QueryRow(ctx, `SELECT state, fire_count, next_fire_at FROM wakeups WHERE id = $1`, wakeupID).Scan(&state, &fireCount, &nextFire); err != nil {
			t.Fatalf("query wakeup after tick 2: %v", err)
		}
		if state != domain.WakeupStateDone || fireCount != 2 || nextFire != nil {
			t.Fatalf("after tick 2: state=%q count=%d next=%v, want done/2/nil", state, fireCount, nextFire)
		}
		clk.Set(baseNow)
	})

	// 3. Expired gateway -> state becomes expired with system line + EventBus, idempotent.
	t.Run("ExpiredGatewayPostsSystemLine", func(t *testing.T) {
		bus.reset()
		var guestAgentID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			VALUES ($1, 'guest', 'guest-alex', '')
			RETURNING id
		`, fx.machineID).Scan(&guestAgentID); err != nil {
			t.Fatalf("seed guest agent: %v", err)
		}

		createdAt := baseNow.Add(-2 * time.Hour)
		expiresAt := baseNow.Add(-5 * time.Minute)
		activatedAt := baseNow.Add(-90 * time.Minute)
		var gwID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO gateways (
				thread_id, name, agent_id, salt, code_hash, token_hash,
				created_by, created_by_user_id, created_at, expires_at, activated_at
			) VALUES ($1, 'Alex', $2, 'salt1', $3, $4, 'Worker Operator', $5, $6, $7, $8)
			RETURNING id
		`, fx.threadID, guestAgentID, randomHex(32), randomHex(32), fx.userID, createdAt, expiresAt, activatedAt).Scan(&gwID); err != nil {
			t.Fatalf("seed gateway: %v", err)
		}

		gwRec := domain.GatewayRecord{ID: gwID, CreatedAt: createdAt, ExpiresAt: expiresAt, ActivatedAt: &activatedAt}
		if gwRec.State(baseNow) != "expired" {
			t.Fatalf("expected GatewayRecord.State = expired, got %q", gwRec.State(baseNow))
		}

		n, err := svc.RunGatewaysTick(ctx)
		if err != nil || n != 1 {
			t.Fatalf("RunGatewaysTick 1: n=%d err=%v, want n=1", n, err)
		}
		if !bus.hasChannelAndType(fmt.Sprintf("thread_%d", fx.threadID), "gateway.expired") {
			t.Fatal("expected gateway.expired EventBus notification")
		}

		// Idempotency check: second tick posts nothing.
		n2, err := svc.RunGatewaysTick(ctx)
		if err != nil || n2 != 0 {
			t.Fatalf("RunGatewaysTick 2 (idempotent): n=%d err=%v, want n=0", n2, err)
		}

		var msgCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM messages
			WHERE thread_id = $1 AND event = 'removed' AND event_data->>'by' = 'gateway' AND event_data->>'stage' = 'expired'
		`, fx.threadID).Scan(&msgCount); err != nil {
			t.Fatalf("count gateway expiry lines: %v", err)
		}
		if msgCount != 1 {
			t.Fatalf("gateway expiry system message count = %d, want 1", msgCount)
		}
	})

	// 4. Secret > 24 h -> secret_plaintexts deleted and secrets.erased_reason = timeout.
	t.Run("ExpiredSecretErasedAfter24h", func(t *testing.T) {
		var secretMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, '[secret entrusted]', $4)
			RETURNING id
		`, fx.threadID, fx.userID, fx.agentID, baseNow.Add(-25*time.Hour)).Scan(&secretMsgID); err != nil {
			t.Fatalf("seed secret message: %v", err)
		}

		var secretID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO secrets (
				message_id, thread_id, entrusted_by, entrusted_at, expires_at, recipient_count
			) VALUES ($1, $2, $3, $4, $5, 1)
			RETURNING id
		`, secretMsgID, fx.threadID, fx.agentID, baseNow.Add(-25*time.Hour), baseNow.Add(-1*time.Hour)).Scan(&secretID); err != nil {
			t.Fatalf("seed secret: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO secret_plaintexts (secret_id, ciphertext, nonce, key_id)
			VALUES ($1, $2, $3, 'v1')
		`, secretID, make([]byte, 32), make([]byte, 12)); err != nil {
			t.Fatalf("seed secret_plaintexts: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO secret_recipients (secret_id, session_id)
			VALUES ($1, $2)
		`, secretID, fx.sessionID); err != nil {
			t.Fatalf("seed secret_recipients: %v", err)
		}

		n, err := svc.RunSecretsTick(ctx)
		if err != nil || n != 1 {
			t.Fatalf("RunSecretsTick: n=%d err=%v, want n=1", n, err)
		}

		var erasedReason *string
		var plaintextCount int
		if err := pool.QueryRow(ctx, `SELECT erased_reason FROM secrets WHERE id = $1`, secretID).Scan(&erasedReason); err != nil {
			t.Fatalf("query secret: %v", err)
		}
		if erasedReason == nil || *erasedReason != "timeout" {
			t.Fatalf("erased_reason = %v, want timeout", erasedReason)
		}
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM secret_plaintexts WHERE secret_id = $1`, secretID).Scan(&plaintextCount); err != nil {
			t.Fatalf("count secret_plaintexts: %v", err)
		}
		if plaintextCount != 0 {
			t.Fatalf("secret_plaintexts count = %d, want 0", plaintextCount)
		}
	})

	// 5. Orphan action -> marked failed with launch_failed system line and linked handoff abandoned.
	t.Run("OrphanActionExpiredCleanly", func(t *testing.T) {
		bus.reset()
		var instID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO installations (machine_id, tool, version, compat_status)
			VALUES ($1, 'claude-code', '1.0.0', 'supported')
			RETURNING id
		`, fx.machineID).Scan(&instID); err != nil {
			t.Fatalf("seed installation: %v", err)
		}

		var actionID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (
				type, target_installation_id, requester_kind, requester_handle,
				origin_thread_id, depth, state, requested_at
			) VALUES ('agora/host.session.spawn', $1, 'operator', 'Agora', $2, 1, 'requested', $3)
			RETURNING id
		`, instID, fx.threadID, baseNow.Add(-20*time.Minute)).Scan(&actionID); err != nil {
			t.Fatalf("seed orphan action: %v", err)
		}

		var handoffID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, handoff_note, action_id, requested_at, due_at, deposited_at
			) VALUES ($1, $2, 'launch', 'operator', 'Agora', $3, 'handoff context', $4, $5, $6, $5)
			RETURNING id
		`, fx.sessionID, fx.agentID, fx.userID, actionID, baseNow.Add(-20*time.Minute), baseNow.Add(10*time.Minute)).Scan(&handoffID); err != nil {
			t.Fatalf("seed linked handoff: %v", err)
		}

		n, err := svc.RunSweeperTick(ctx)
		if err != nil {
			t.Fatalf("RunSweeperTick: %v", err)
		}
		if n < 1 {
			t.Fatalf("RunSweeperTick effects = %d, want >= 1", n)
		}

		var actState string
		var actFinished *time.Time
		if err := pool.QueryRow(ctx, `SELECT state, finished_at FROM actions WHERE id = $1`, actionID).Scan(&actState, &actFinished); err != nil {
			t.Fatalf("query orphan action: %v", err)
		}
		if actState != domain.ActionStateFailed || actFinished == nil {
			t.Fatalf("orphan action state=%q finished_at=%v, want failed/non-nil", actState, actFinished)
		}

		var handoffState string
		if err := pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, handoffID).Scan(&handoffState); err != nil {
			t.Fatalf("query linked handoff: %v", err)
		}
		if handoffState != domain.HandoffStateAbandoned {
			t.Fatalf("linked handoff state = %q, want abandoned", handoffState)
		}

		var failMsgCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM messages
			WHERE thread_id = $1 AND event = 'launch_failed' AND event_data->>'action' = $2
		`, fx.threadID, fmt.Sprintf("%d", actionID)).Scan(&failMsgCount); err != nil {
			t.Fatalf("count launch_failed messages: %v", err)
		}
		if failMsgCount != 1 {
			t.Fatalf("launch_failed message count = %d, want 1", failMsgCount)
		}
	})

	// 6. Unavailability failover respects auto_switch_on_unavailable = false and never wakes dormant sessions.
	t.Run("CreditFailoverRespectsDefaultOffAndDormantSessions", func(t *testing.T) {
		var accID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
			VALUES ($1, 'anthropic', 'Claude Main', 'subscription', 'anthropic:main')
			RETURNING id
		`, fx.userID).Scan(&accID); err != nil {
			t.Fatalf("seed tool_account: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO quotas (tool_account_id, scope, window_name, utilization, resets_at, measured_at, source, reliability)
			VALUES ($1, '', '5h', 100.0, $2, $3, 'connector', 'official')
		`, accID, baseNow.Add(2*time.Hour), baseNow); err != nil {
			t.Fatalf("seed quota: %v", err)
		}

		// Session is warm (started at baseNow), but auto_switch_on_unavailable is FALSE.
		_, err := svc.RunCreditFailoverTick(ctx)
		if err != nil {
			t.Fatalf("RunCreditFailoverTick: %v", err)
		}
		var autoHandoffs int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM handoffs WHERE session_id = $1 AND trigger_kind = 'auto'
		`, fx.sessionID).Scan(&autoHandoffs); err != nil {
			t.Fatalf("count auto handoffs: %v", err)
		}
		if autoHandoffs != 0 {
			t.Fatalf("auto handoffs = %d, want 0 when auto_switch_on_unavailable is false", autoHandoffs)
		}
	})

	// 7. Multi-instance concurrency: two worker instances ticking simultaneously fire a due wakeup only once.
	t.Run("MultiInstanceWakeupFiresOnce", func(t *testing.T) {
		svc2 := app.NewWorkerService(txMgr, workerRepo, bus, ephemeral, clk, discardLogger, cfg)
		dueAt := baseNow.Add(-30 * time.Second)
		var wakeupID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO wakeups (
				thread_id, number, body, first_fire_at, interval_seconds, ends_at,
				next_fire_at, set_by_agent, set_by_session, state
			) VALUES ($1, 3, 'Cluster dedup wakeup', $2, NULL, $2, $2, $3, $4, 'active')
			RETURNING id
		`, fx.threadID, dueAt, fx.agentID, fx.sessionID).Scan(&wakeupID); err != nil {
			t.Fatalf("insert cluster wakeup: %v", err)
		}

		var wg sync.WaitGroup
		counts := make([]int, 2)
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			counts[0], errs[0] = svc.RunWakeupsTick(ctx)
		}()
		go func() {
			defer wg.Done()
			counts[1], errs[1] = svc2.RunWakeupsTick(ctx)
		}()
		wg.Wait()

		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("concurrent RunWakeupsTick errors: %v / %v", errs[0], errs[1])
		}
		if counts[0]+counts[1] != 1 {
			t.Fatalf("concurrent RunWakeupsTick total effects = %d (%d + %d), want 1", counts[0]+counts[1], counts[0], counts[1])
		}
	})

	// 8. Silent launch, deck reading breadcrumb, and sweeper freshness/idle/invitation/purge checks.
	t.Run("SilentLaunchDeckReadingAndSweeperPurges", func(t *testing.T) {
		var instID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM installations WHERE machine_id = $1 LIMIT 1`, fx.machineID).Scan(&instID); err != nil {
			t.Fatalf("get installation: %v", err)
		}
		// Silent launch completed 2 min ago without attaching a session.
		var silentActID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (
				type, target_installation_id, requester_kind, requester_handle,
				origin_thread_id, depth, state, requested_at, finished_at
			) VALUES ('agora/host.session.spawn', $1, 'operator', 'Agora', $2, 1, 'done', $3, $4)
			RETURNING id
		`, instID, fx.threadID, baseNow.Add(-3*time.Minute), baseNow.Add(-2*time.Minute)).Scan(&silentActID); err != nil {
			t.Fatalf("seed silent launch: %v", err)
		}
		nSilent, err := svc.RunSilentLaunchTick(ctx)
		if err != nil || nSilent != 1 {
			t.Fatalf("RunSilentLaunchTick: n=%d err=%v, want 1", nSilent, err)
		}

		// Decks filed 5 min ago: the session that deposited one is told, the live successor
		// of an ended one too, even another agent's; nobody is for one without a live session.
		seedSession := func(agentID int64, code string, ended bool) (id int64) {
			t.Helper()
			var endedAt *time.Time
			if at := baseNow.Add(-time.Hour); ended {
				endedAt = &at
			}
			if err := pool.QueryRow(ctx, `
				INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
				VALUES ($1, $2, 'claude-code', 'push', $3, $3, $4, CASE WHEN $4::timestamptz IS NULL THEN NULL ELSE 'detached' END)
				RETURNING id
			`, agentID, code, baseNow.Add(-2*time.Hour), endedAt).Scan(&id); err != nil {
				t.Fatalf("seed session %s: %v", code, err)
			}
			return id
		}
		var otherAgentID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			VALUES ($1, 'codex', 'agent-two', 'example/repo')
			RETURNING id
		`, fx.machineID).Scan(&otherAgentID); err != nil {
			t.Fatalf("seed agent: %v", err)
		}
		relieved, over := seedSession(fx.agentID, "wk002", true), seedSession(fx.agentID, "wk003", true)
		successor := seedSession(otherAgentID, "wk004", false)
		if _, err := pool.Exec(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, successor_session_id, handoff_note, done_at)
			VALUES ($1, $2, 'done', 'operator', 'Agora', $3, 'Work to carry on.', $4)
		`, relieved, fx.agentID, successor, baseNow.Add(-time.Hour)); err != nil {
			t.Fatalf("seed handoff: %v", err)
		}
		for _, sessionID := range []int64{relieved, over} {
			if _, err := pool.Exec(ctx, `
				WITH d AS (
					INSERT INTO decks (thread_id, title, owner_agent, created_session, audience)
					VALUES ($1, 'Earlier Spec', $2, $3, 'human')
					RETURNING id
				)
				INSERT INTO deck_reads (user_id, deck_id, filed_at) SELECT $4, d.id, $5 FROM d
			`, fx.threadID, fx.agentID, sessionID, fx.userID, baseNow.Add(-5*time.Minute)); err != nil {
				t.Fatalf("seed filed deck: %v", err)
			}
		}
		var deckID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_session, audience)
			VALUES ($1, 'Design Spec', $2, $3, 'human')
			RETURNING id
		`, fx.threadID, fx.agentID, fx.sessionID).Scan(&deckID); err != nil {
			t.Fatalf("seed deck: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO deck_reads (user_id, deck_id, filed_at, filed_comment)
			VALUES ($1, $2, $3, 'read')
		`, fx.userID, deckID, baseNow.Add(-5*time.Minute)); err != nil {
			t.Fatalf("seed deck_read: %v", err)
		}
		nDeck, err := svc.RunDeckReadingTick(ctx)
		if err != nil || nDeck != 2 {
			t.Fatalf("RunDeckReadingTick: n=%d err=%v, want 2", nDeck, err)
		}
		var told, wanted int
		if err := pool.QueryRow(ctx, `
			SELECT count(*), count(*) FILTER (WHERE (to_agent, to_session) IN (($1, $2), ($3, $4)))
			FROM breadcrumbs WHERE line LIKE '% filed 1 document(s) %'
		`, fx.agentID, fx.sessionID, otherAgentID, successor).Scan(&told, &wanted); err != nil {
			t.Fatalf("read breadcrumbs: %v", err)
		}
		if told != 2 || wanted != 2 {
			t.Fatalf("told %d session(s), %d of the right ones, want 2", told, wanted)
		}
		var pending int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM deck_reads WHERE filed_at IS NOT NULL AND signalled_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
			t.Fatalf("pending filings: %d err=%v, want 0", pending, err)
		}

		// Stale open thread (> 14d), old closed thread (> 30d), expired pending invitation, and retention purge rows.
		var staleThreadID, oldClosedThreadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Stale Thread', $1, $2, 'open', $2, 'personal', $3)
			RETURNING id
		`, fx.agentID, baseNow.Add(-20*24*time.Hour), fx.userID).Scan(&staleThreadID); err != nil {
			t.Fatalf("seed stale thread: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, closed_at, closed_reason, last_activity_at, scope, owner_user_id)
			VALUES ('Old Closed Thread', $1, $2, 'closed', $3, 'cold', $2, 'personal', $4)
			RETURNING id
		`, fx.agentID, baseNow.Add(-60*24*time.Hour), baseNow.Add(-40*24*time.Hour), fx.userID).Scan(&oldClosedThreadID); err != nil {
			t.Fatalf("seed old closed thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO activity_minutes (session_id, minute, working_seconds)
			VALUES ($1, $2, 30)
		`, fx.sessionID, baseNow.Add(-10*24*time.Hour)); err != nil {
			t.Fatalf("seed old activity_minutes: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO auth_refusals (reason, subject, source_ip, first_at, last_at)
			VALUES ('bad_token', 'old', '127.0.0.1', $1, $1)
		`, baseNow.Add(-100*24*time.Hour)); err != nil {
			t.Fatalf("seed old auth_refusals: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_logins (at, ok, user_id, ip, origin, new_ip, seen_at)
			VALUES ($1, TRUE, $2, '10.0.0.1', 'lan', FALSE, NULL),
			       ($1, TRUE, $2, '10.0.0.2', 'public', TRUE, NULL)
		`, baseNow.Add(-100*24*time.Hour), fx.userID); err != nil {
			t.Fatalf("seed old ui_logins: %v", err)
		}

		if _, err := svc.RunSweeperTick(ctx); err != nil {
			t.Fatalf("RunSweeperTick: %v", err)
		}

		var staleState, oldClosedState string
		_ = pool.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, staleThreadID).Scan(&staleState)
		_ = pool.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, oldClosedThreadID).Scan(&oldClosedState)
		if staleState != domain.ThreadStateClosed || oldClosedState != domain.ThreadStateArchived {
			t.Fatalf("freshness states: stale=%q (want closed), oldClosed=%q (want archived)", staleState, oldClosedState)
		}

		var actLeft, refLeft, loginLeft int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_minutes`).Scan(&actLeft)
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM auth_refusals`).Scan(&refLeft)
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM ui_logins`).Scan(&loginLeft)
		if actLeft != 0 || refLeft != 0 || loginLeft != 1 {
			t.Fatalf("retention purge counts: activity=%d (want 0), refusals=%d (want 0), logins=%d (want 1 unseen new_ip)",
				actLeft, refLeft, loginLeft)
		}
	})

	// 9. workerSvc.Run(ctx) stops cleanly on cancel() with zero goroutine leaks (goleak).
	t.Run("RunStopsCleanlyWithoutGoroutineLeaks", func(t *testing.T) {
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			svc.Run(runCtx)
		}()

		time.Sleep(120 * time.Millisecond)
		cancel()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("workerSvc.Run did not stop within 5s after cancel")
		}

		// Ignore pgxpool's own background pool maintenance goroutines (closed on t.Cleanup).
		goleak.VerifyNone(t,
			goleak.IgnoreAnyFunction("github.com/jackc/puddle/v2.(*Pool[...]).backgroundHealthCheck"),
			goleak.IgnoreAnyFunction("github.com/jackc/pgx/v5/pgxpool.(*Pool).backgroundHealthCheck"),
		)
	})
}
