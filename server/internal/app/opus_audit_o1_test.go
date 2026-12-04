package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func startAuditTestPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()

	if dsn := os.Getenv("AGORA_TEST_POSTGRES_DSN"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pool, err := postgres.NewPool(ctx, dsn)
		if err != nil {
			t.Fatalf("connect AGORA_TEST_POSTGRES_DSN: %v", err)
		}
		if err := postgres.Migrate(ctx, pool); err != nil {
			pool.Close()
			t.Fatalf("migrate: %v", err)
		}
		t.Cleanup(pool.Close)
		return pool
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping postgres integration test: AGORA_TEST_POSTGRES_DSN not set and docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping postgres integration test: docker unavailable: %v", err)
	}

	const password = "agora_audit_test_pw"
	cmd := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+password,
		"-e", "POSTGRES_DB=agora_test",
		"postgres:16-alpine",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("skipping postgres integration test: docker run failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	outLines := strings.Split(strings.TrimSpace(string(out)), "\n")
	containerID := strings.TrimSpace(outLines[len(outLines)-1])
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerID).Run()
	})

	portOut, err := exec.Command("docker", "port", containerID, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port: %v (%s)", err, string(portOut))
	}
	line := strings.Split(strings.TrimSpace(string(portOut)), "\n")[0]
	_, port, err := net.SplitHostPort(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse docker port %q: %v", line, err)
	}
	dsn := fmt.Sprintf("postgres://agora:%s@127.0.0.1:%s/agora_test?sslmode=disable", password, port)

	var pool *pgxpool.Pool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		pool, err = postgres.NewPool(ctx, dsn)
		cancel()
		if err == nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("postgres container never became ready: %v", err)
	}
	t.Cleanup(pool.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func randomAuditSuffix(t *testing.T) string {
	t.Helper()
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(buf[:])
}

type auditClock struct {
	now time.Time
}

func (c *auditClock) Now() time.Time { return c.now }

type auditBus struct{}

func (b *auditBus) Publish(_ context.Context, _ string, _ ports.Event) error { return nil }
func (b *auditBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, fmt.Errorf("not implemented")
}

func TestWakeupISOWeekdaysAndEuropeParisDST(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}

	// 1. ParseWakeupScheduleSpec emits ISO 1..7 weekday numbers (1=Mon..7=Sun).
	now := time.Date(2026, 3, 27, 7, 0, 0, 0, time.UTC) // Friday 08:00 CET
	times5 := 5
	specRes, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		To:    "09:00",
		Every: "mon,tue,wed,thu,fri",
		Times: &times5,
	}, now)
	if ref != nil {
		t.Fatalf("unexpected refusal: %+v", ref)
	}
	if specRes.Days != "1,2,3,4,5" {
		t.Fatalf("days = %q, want 1,2,3,4,5", specRes.Days)
	}

	sunTimes := 2
	sunRes, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		To:    "10:00",
		Every: "sun",
		Times: &sunTimes,
	}, now)
	if ref != nil {
		t.Fatalf("unexpected refusal for sunday: %+v", ref)
	}
	if sunRes.Days != "7" {
		t.Fatalf("sunday days = %q, want 7", sunRes.Days)
	}

	// 2. computeNextWakeupFire on ISO 1..5 skips Saturday & Sunday and preserves
	// 09:00 Europe/Paris wall-clock time across the spring DST transition
	// (2026-03-29 02:00 CET -> 03:00 CEST).
	firstFri := time.Date(2026, 3, 27, 9, 0, 0, 0, paris).UTC() // 08:00 UTC (CET)
	endsAt := time.Date(2026, 4, 10, 23, 59, 0, 0, paris).UTC()
	row := ports.WorkerWakeupRow{
		ID:          1,
		FirstFireAt: firstFri,
		Days:        "1,2,3,4,5",
		EndsAt:      endsAt,
	}
	next := computeNextWakeupFire(row, firstFri)
	if next == nil {
		t.Fatalf("expected next fire after Friday, got nil")
	}
	nextParis := next.In(paris)
	if nextParis.Weekday() != time.Monday {
		t.Fatalf("next weekday = %s, want Monday (never Saturday)", nextParis.Weekday())
	}
	if nextParis.Year() != 2026 || nextParis.Month() != time.March || nextParis.Day() != 30 {
		t.Fatalf("next Paris date = %s, want 2026-03-30", nextParis.Format("2006-01-02"))
	}
	if nextParis.Hour() != 9 || nextParis.Minute() != 0 {
		t.Fatalf("next Paris time = %02d:%02d, want 09:00 after DST spring-forward", nextParis.Hour(), nextParis.Minute())
	}
	if next.UTC().Hour() != 7 {
		t.Fatalf("next UTC hour = %d, want 7 (09:00 CEST)", next.UTC().Hour())
	}

	// 3. computeNextWakeupFire with ISO day 7 fires on Sunday.
	sunRow := ports.WorkerWakeupRow{
		ID:          2,
		FirstFireAt: time.Date(2026, 3, 22, 10, 0, 0, 0, paris).UTC(),
		Days:        "7",
		EndsAt:      endsAt,
	}
	nextSun := computeNextWakeupFire(sunRow, firstFri)
	if nextSun == nil {
		t.Fatalf("expected Sunday wakeup to fire, got nil")
	}
	nextSunParis := nextSun.In(paris)
	if nextSunParis.Weekday() != time.Sunday || nextSunParis.Day() != 29 || nextSunParis.Hour() != 10 {
		t.Fatalf("next Sunday fire = %s, want Sun 2026-03-29 10:00 Paris", nextSunParis)
	}

	// 4. Fall-back DST transition (2026-10-25 CEST -> CET): Friday 09:00 CEST -> Monday 09:00 CET.
	fallFri := time.Date(2026, 10, 23, 9, 0, 0, 0, paris).UTC() // 07:00 UTC (CEST)
	fallRow := ports.WorkerWakeupRow{
		ID:          3,
		FirstFireAt: fallFri,
		Days:        "1,2,3,4,5",
		EndsAt:      time.Date(2026, 11, 5, 23, 59, 0, 0, paris).UTC(),
	}
	nextFall := computeNextWakeupFire(fallRow, fallFri)
	if nextFall == nil {
		t.Fatalf("expected next fire after fall-back Friday, got nil")
	}
	nextFallParis := nextFall.In(paris)
	if nextFallParis.Weekday() != time.Monday || nextFallParis.Hour() != 9 || nextFall.UTC().Hour() != 8 {
		t.Fatalf("fall-back next fire = %s (UTC %s), want Mon 09:00 CET (08:00 UTC)", nextFallParis, nextFall.UTC())
	}
}

func TestDefaultSessionExpiry720Hours(t *testing.T) {
	cfg := DefaultWorkerConfig()
	if cfg.SessionExpireAfter != 720*time.Hour {
		t.Fatalf("SessionExpireAfter = %s, want 720h", cfg.SessionExpireAfter)
	}
}

func TestHandoffFullLifecyclePostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suf := randomAuditSuffix(t)
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	clk := &auditClock{now: t0}

	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	authRepo := postgres.NewAuthRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	bus := &auditBus{}

	msgSvc := NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	orchSvc := NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	sessSvc := NewSessionService(txMgr, sessRepo, nil, clk, "test")
	sessSvc.SetSpawnAttacher(orchSvc)

	// Seed user, machine, agent, predecessor session, and two threads (one open, one closed).
	var userID, machineID, agentID, predSessionID, openThreadID, closedThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, email, display_name, state, platform_admin, created_at)
		VALUES ($1, $2, 'Owner', 'active', FALSE, $3)
		RETURNING id
	`, "owner-"+suf, "owner-"+suf+"@example.test", t0).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ($1, 'machine', $2, $3)
		RETURNING id
	`, "box-"+suf, userID, t0).Scan(&machineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', $2, 'agora', $3, $3)
		RETURNING id
	`, machineID, "dev-"+suf, t0).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, session_key, started_at, last_seen_at)
		VALUES ($1, $2, 'lead', 'claude-code', 'push', $3, $4, $4)
		RETURNING id
	`, agentID, "p"+suf[:4], "pred-key-"+suf, t0).Scan(&predSessionID); err != nil {
		t.Fatalf("insert predecessor session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ($1, 'Open Handoff Thread', $2, $3, 'open', 'personal', $4, $4)
		RETURNING id
	`, userID, agentID, predSessionID, t0).Scan(&openThreadID); err != nil {
		t.Fatalf("insert open thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ($1, 'Closed Handoff Thread', $2, $3, 'closed', 'personal', $4, $4)
		RETURNING id
	`, userID, agentID, predSessionID, t0).Scan(&closedThreadID); err != nil {
		t.Fatalf("insert closed thread: %v", err)
	}
	for _, tid := range []int64{openThreadID, closedThreadID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'member', $4, 0)
		`, tid, agentID, predSessionID, t0); err != nil {
			t.Fatalf("insert participant thread %d: %v", tid, err)
		}
	}

	machActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "box-" + suf,
	}
	predActor := domain.Actor{
		Kind:        domain.ActorSession,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "box-" + suf,
		AgentID:     agentID,
		AgentName:   "dev-" + suf,
		SessionID:   predSessionID,
		SessionCode: "p" + suf[:4],
	}

	// 1. Request handoff then deposit handoff note.
	handoff, err := orchSvc.RequestHandoff(ctx, machActor, predSessionID, RequestHandoffInput{
		Reason: "Context full",
	})
	if err != nil {
		t.Fatalf("RequestHandoff: %v", err)
	}
	updatedHandoff, launchAct, err := orchSvc.DepositHandoffNote(ctx, predActor, predSessionID, "Continue work on open thread.")
	if err != nil {
		t.Fatalf("DepositHandoffNote: %v", err)
	}
	if updatedHandoff.State != domain.HandoffStateLaunch {
		t.Fatalf("handoff state = %q, want launch", updatedHandoff.State)
	}
	if launchAct.TargetSessionID != nil {
		t.Fatalf("launch action target_session_id = %v, want nil", *launchAct.TargetSessionID)
	}
	var launchParams map[string]any
	if err := json.Unmarshal(launchAct.Parameters, &launchParams); err != nil {
		t.Fatalf("unmarshal launch params: %v", err)
	}
	if int64(launchParams["handoff_id"].(float64)) != handoff.ID {
		t.Fatalf("launch params handoff_id = %v, want %d", launchParams["handoff_id"], handoff.ID)
	}
	if int64(launchParams["predecessor_session_id"].(float64)) != predSessionID {
		t.Fatalf("launch params predecessor_session_id = %v, want %d", launchParams["predecessor_session_id"], predSessionID)
	}

	// 2. FindSpawnActionForSession(predecessor) must NOT return the successor's spawn action.
	if found, err := orchRepo.FindSpawnActionForSession(ctx, predSessionID, machineID, "pred-key-"+suf); err == nil {
		t.Fatalf("FindSpawnActionForSession(predecessor) unexpectedly returned action %d", found.ID)
	}

	// 3. Successor declares session referencing launchAct.ID -> attaches & completes handoff.
	clk.now = t0.Add(2 * time.Minute)
	actionID := launchAct.ID
	declRes, err := sessSvc.DeclareSession(ctx, machActor, DeclareSessionInput{
		Name:       "dev-" + suf,
		AgentType:  "claude-code",
		Repo:       "agora",
		Adapter:    "claude-code",
		SessionKey: "succ-key-" + suf,
		ActionID:   &actionID,
	})
	if err != nil {
		t.Fatalf("DeclareSession successor: %v", err)
	}
	succID := declRes.Session.ID

	// Verify handoff state='done', successor_session_id, done_at, wait_ends_at.
	finalHandoff, err := orchRepo.GetHandoffByID(ctx, handoff.ID)
	if err != nil {
		t.Fatalf("GetHandoffByID: %v", err)
	}
	if finalHandoff.State != domain.HandoffStateDone {
		t.Fatalf("final handoff state = %q, want done", finalHandoff.State)
	}
	if finalHandoff.SuccessorSessionID == nil || *finalHandoff.SuccessorSessionID != succID {
		t.Fatalf("successor_session_id = %v, want %d", finalHandoff.SuccessorSessionID, succID)
	}
	if finalHandoff.DoneAt == nil {
		t.Fatalf("expected done_at to be set")
	}
	if finalHandoff.WaitEndsAt == nil {
		t.Fatalf("expected wait_ends_at to be set for gentle end")
	}
	if finalHandoff.DueAt != nil {
		t.Fatalf("expected due_at to be NULL once done")
	}

	// Verify launch action is now attached to successor, NOT predecessor.
	attachedAct, err := orchRepo.GetActionByID(ctx, launchAct.ID)
	if err != nil {
		t.Fatalf("GetActionByID: %v", err)
	}
	if attachedAct.TargetSessionID == nil || *attachedAct.TargetSessionID != succID {
		t.Fatalf("launch action target_session_id = %v, want %d", attachedAct.TargetSessionID, succID)
	}
	if found, err := orchRepo.FindSpawnActionForSession(ctx, predSessionID, machineID, "pred-key-"+suf); err == nil {
		t.Fatalf("FindSpawnActionForSession(predecessor) returned %d after attach, want ErrNotFound", found.ID)
	}

	// Verify open thread transferred to successor and removed from predecessor; closed thread NOT transferred.
	var succOpenCount, predOpenCount, succClosedCount int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, openThreadID, succID).Scan(&succOpenCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, openThreadID, predSessionID).Scan(&predOpenCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, closedThreadID, succID).Scan(&succClosedCount)
	if succOpenCount != 1 || predOpenCount != 0 || succClosedCount != 0 {
		t.Fatalf("thread transfer counts: succOpen=%d predOpen=%d succClosed=%d (want 1, 0, 0)", succOpenCount, predOpenCount, succClosedCount)
	}

	// Verify role transferred from predecessor to successor.
	if declRes.Session.Role != "lead" {
		t.Fatalf("successor role = %q, want lead", declRes.Session.Role)
	}

	// Verify ListPendingHandoffEnds sees the completed handoff.
	pendingEnds, err := workerRepo.ListPendingHandoffEnds(ctx)
	if err != nil {
		t.Fatalf("ListPendingHandoffEnds: %v", err)
	}
	foundPending := false
	for _, pe := range pendingEnds {
		if pe.ID == handoff.ID {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Fatalf("expected handoff %d in ListPendingHandoffEnds", handoff.ID)
	}

	// 4. Verify auto-handoff refusal guards on already-relayed session and recent-abandoned session.
	if _, err := pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1
	`, userID); err != nil {
		t.Fatalf("enable auto_successor: %v", err)
	}
	highCtx := 250000
	acks, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: predSessionID, ContextUsed: &highCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics on relayed session: %v", err)
	}
	if len(acks) != 1 || acks[0].AutoHandoffTriggered {
		t.Fatalf("expected auto-handoff refused for already-relayed session, got %+v", acks)
	}

	// Insert an abandoned handoff 10 minutes ago on successor session -> must refuse due to DB cooldown.
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, requested_at, abandoned_at, trigger_kind)
		VALUES ($1, $2, 'abandoned', 'operator', 'Agora', $3, $4, $4, 'auto')
	`, succID, agentID, userID, clk.now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("insert abandoned handoff: %v", err)
	}
	acks2, err := orchSvc.PutConnectorSessionMetrics(ctx, machActor, []ConnectorSessionMetricInput{
		{SessionID: succID, ContextUsed: &highCtx, Nature: "fill", MetricState: "ok"},
	})
	if err != nil {
		t.Fatalf("PutConnectorSessionMetrics on recently-abandoned session: %v", err)
	}
	if len(acks2) != 1 || acks2[0].AutoHandoffTriggered {
		t.Fatalf("expected auto-handoff refused within DB abandonment cooldown, got %+v", acks2)
	}
}

func TestWithoutThreadWarnedAtSeparateFromEndPromptAtPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suf := randomAuditSuffix(t)
	t0 := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
	clk := &auditClock{now: t0}

	txMgr := postgres.NewTxManager(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	bus := &auditBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	workerSvc := NewWorkerService(txMgr, workerRepo, bus, nil, clk, logger, DefaultWorkerConfig())

	var userID, machineID, agentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, email, display_name, state, platform_admin, created_at)
		VALUES ($1, $2, 'Owner', 'active', FALSE, $3)
		RETURNING id
	`, "wt-owner-"+suf, "wt-owner-"+suf+"@example.test", t0).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ($1, 'machine', $2, $3)
		RETURNING id
	`, "wt-box-"+suf, userID, t0).Scan(&machineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', $2, 'agora', $3, $3)
		RETURNING id
	`, machineID, "wt-dev-"+suf, t0).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, $2, 'claude-code', 'push', $3, $3)
		RETURNING id
	`, agentID, "w"+suf[:4], t0).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ($1, 'Closed Thread', $2, $3, 'closed', 'personal', $4, $4)
		RETURNING id
	`, userID, agentID, sessionID, t0).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'member', $4, 0)
	`, threadID, agentID, sessionID, t0); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	// Mark session as spawned by Agora so ListThreadlessSessions selects it.
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, origin_thread_id, depth, state, requested_at)
		VALUES ('agora/host.session.spawn', $1, 'operator', 'Agora', $2, 1, 'done', $3)
	`, sessionID, threadID, t0); err != nil {
		t.Fatalf("insert spawn action: %v", err)
	}

	// Mark end_prompt_at via repository end-prompt flow.
	endPromptTime := t0.Add(-5 * time.Minute)
	marked, err := orchRepo.MarkSessionEndPrompted(ctx, sessionID, endPromptTime)
	if err != nil || !marked {
		t.Fatalf("MarkSessionEndPrompted: marked=%v err=%v", marked, err)
	}

	// RunEndWithoutThreadTick must set without_thread_warned_at without modifying end_prompt_at.
	if _, err := workerSvc.RunEndWithoutThreadTick(ctx); err != nil {
		t.Fatalf("RunEndWithoutThreadTick: %v", err)
	}
	var gotEndPrompt, gotWarned *time.Time
	if err := pool.QueryRow(ctx, `SELECT end_prompt_at, without_thread_warned_at FROM sessions WHERE id = $1`, sessionID).Scan(&gotEndPrompt, &gotWarned); err != nil {
		t.Fatalf("query session timestamps: %v", err)
	}
	if gotWarned == nil || !gotWarned.Equal(t0) {
		t.Fatalf("without_thread_warned_at = %v, want %v", gotWarned, t0)
	}
	if gotEndPrompt == nil || !gotEndPrompt.Equal(endPromptTime) {
		t.Fatalf("end_prompt_at = %v, want untouched %v", gotEndPrompt, endPromptTime)
	}

	// Re-open the thread: ClearWithoutThreadWarnedForActiveThreadSessions clears without_thread_warned_at
	// while preserving end_prompt_at.
	if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'open' WHERE id = $1`, threadID); err != nil {
		t.Fatalf("reopen thread: %v", err)
	}
	if _, err := workerSvc.RunEndWithoutThreadTick(ctx); err != nil {
		t.Fatalf("RunEndWithoutThreadTick after reopen: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT end_prompt_at, without_thread_warned_at FROM sessions WHERE id = $1`, sessionID).Scan(&gotEndPrompt, &gotWarned); err != nil {
		t.Fatalf("query session timestamps after reopen: %v", err)
	}
	if gotWarned != nil {
		t.Fatalf("expected without_thread_warned_at cleared, got %v", gotWarned)
	}
	if gotEndPrompt == nil || !gotEndPrompt.Equal(endPromptTime) {
		t.Fatalf("expected end_prompt_at preserved (%v), got %v", endPromptTime, gotEndPrompt)
	}
}

func TestAuthServiceRefreshesSessionLastSeenDebouncedPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suf := randomAuditSuffix(t)
	t0 := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
	clk := &auditClock{now: t0}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	authSvc := NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)

	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, email, display_name, state, platform_admin, created_at)
		VALUES ($1, $2, 'Owner', 'active', FALSE, $3)
		RETURNING id
	`, "ls-owner-"+suf, "ls-owner-"+suf+"@example.test", t0).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id, created_at)
		VALUES ($1, 'machine', $2, $3)
		RETURNING id
	`, "ls-box-"+suf, userID, t0).Scan(&machineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	rawTok := "tok-" + suf + "-secret"
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
	`, machineID, SHA256Hex(rawTok), t0); err != nil {
		t.Fatalf("insert machine token: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', $2, 'agora', $3, $3)
		RETURNING id
	`, machineID, "ls-dev-"+suf, t0).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	stale := t0.Add(-10 * time.Minute)
	code := "s" + suf[:4]
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, $2, 'claude-code', 'push', $3, $3)
		RETURNING id
	`, agentID, code, stale).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	actor, err := authSvc.ResolveActor(ctx, NewAuthCredentials(rawTok, code, "", false, "", "127.0.0.1", "test"))
	if err != nil {
		t.Fatalf("ResolveActor: %v", err)
	}
	if actor.Kind != domain.ActorSession || actor.SessionID != sessionID {
		t.Fatalf("actor = %+v, want session %d", actor, sessionID)
	}
	var refreshed time.Time
	if err := pool.QueryRow(ctx, `SELECT last_seen_at FROM sessions WHERE id = $1`, sessionID).Scan(&refreshed); err != nil {
		t.Fatalf("query last_seen_at: %v", err)
	}
	if !refreshed.Equal(t0) {
		t.Fatalf("last_seen_at = %v, want refreshed %v", refreshed, t0)
	}
}
