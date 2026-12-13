package app_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestSilentCancelHandoffOnSessionClosePG17 verifies on real PostgreSQL 17
// (GH #507) that:
//  1. Closing a session (SessionService.CloseSession) with a pending
//     handoff_note handoff silently cancels it (state='abandoned', seen_at set)
//     without surfacing a "remains in place" alert in For You or unseen
//     handoff lists.
//  2. Terminating a live session (OrchestrationService.TerminateSession) with
//     a pending handoff_note handoff silently cancels it immediately so the
//     sweeper cannot emit a "remains in place" alert before the host connector
//     finishes.
//  3. Sweeping an already-ended session whose handoff_note handoff is still
//     pending (even past due_at) silently cancels it with seen_at set and
//     emits neither a For You alert nor a breadcrumb.
//  4. Warm-hibernated handoffs (state='hibernated') remain intact across both
//     CloseSession and TerminateSession.
func TestSilentCancelHandoffOnSessionClosePG17(t *testing.T) {
	pool := startWorkerTestPostgres(t)
	ctx := context.Background()

	baseNow := time.Date(2026, 12, 13, 19, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseNow)
	tx := postgres.NewTxManager(pool)
	bus := &fakeEventBus{}
	eph := postgres.NewEphemeralStore(pool, clk)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)

	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetLogger(logger)

	workerCfg := app.DefaultWorkerConfig()
	workerCfg.Location = time.UTC
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, workerCfg)

	var ownerID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('silent_op', 'Silent Operator', 'silent_op@example.test', TRUE, $1)
		RETURNING id
	`, baseNow).Scan(&ownerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, created_at)
		VALUES ($1, 'silent-host', 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, baseNow).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'worker', 'agora', $2, $2)
		RETURNING id
	`, machineID, baseNow).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	opActor := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        ownerID,
		UserLogin:     "silent_op",
		PlatformAdmin: true,
	}
	machineActor := domain.Actor{
		Kind:      domain.ActorMachine,
		UserID:    ownerID,
		MachineID: machineID,
	}

	seedSession := func(code string, endedAt *time.Time) int64 {
		t.Helper()
		var sid int64
		var endReason *string
		if endedAt != nil {
			r := "detached"
			endReason = &r
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, role, started_at, last_seen_at, ended_at, end_reason)
			VALUES ($1, $2, 'claude-code', 'push', 'Worker', $3, $3, $4, $5)
			RETURNING id
		`, agentID, code, baseNow, endedAt, endReason).Scan(&sid); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return sid
	}

	seedPendingNote := func(sessionID int64, dueAt time.Time, reason string) int64 {
		t.Helper()
		var hid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, trigger_kind, reason, requested_at, due_at
			) VALUES ($1, $2, 'handoff_note', 'operator', 'Agora', $3, 'auto', $4, $5, $6)
			RETURNING id
		`, sessionID, agentID, ownerID, reason, baseNow.Add(-2*time.Minute), dueAt).Scan(&hid); err != nil {
			t.Fatalf("seed pending handoff_note for session %d: %v", sessionID, err)
		}
		return hid
	}

	seedHibernated := func(sessionID int64) int64 {
		t.Helper()
		var hid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, trigger_kind, handoff_note, requested_at, deposited_at
			) VALUES ($1, $2, 'hibernated', 'operator', 'Agora', $3, 'hibernate', 'warm hibernation note', $4, $5)
			RETURNING id
		`, sessionID, agentID, ownerID, baseNow.Add(-5*time.Minute), baseNow.Add(-1*time.Minute)).Scan(&hid); err != nil {
			t.Fatalf("seed hibernated handoff for session %d: %v", sessionID, err)
		}
		return hid
	}

	type handoffRow struct {
		state       string
		dueAt       *time.Time
		abandonedAt *time.Time
		seenAt      *time.Time
		note        *string
	}
	loadHandoff := func(id int64) handoffRow {
		t.Helper()
		var row handoffRow
		if err := pool.QueryRow(ctx, `
			SELECT state, due_at, abandoned_at, seen_at, handoff_note
			FROM handoffs
			WHERE id = $1
		`, id).Scan(&row.state, &row.dueAt, &row.abandonedAt, &row.seenAt, &row.note); err != nil {
			t.Fatalf("load handoff %d: %v", id, err)
		}
		return row
	}

	// 1. CloseSession with a pending handoff_note handoff -> silently cancelled, 0 For You alert.
	sessCloseID := seedSession("cl507", nil)
	hCloseID := seedPendingNote(sessCloseID, baseNow.Add(10*time.Minute), "Automatic handoff: context reached 85%.")

	if _, err := sessSvc.CloseSession(ctx, machineActor, sessCloseID, "detached"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	hClose := loadHandoff(hCloseID)
	if hClose.state != domain.HandoffStateAbandoned {
		t.Fatalf("CloseSession handoff state = %q, want abandoned", hClose.state)
	}
	if hClose.dueAt != nil {
		t.Fatalf("CloseSession handoff due_at = %v, want nil", hClose.dueAt)
	}
	if hClose.abandonedAt == nil || hClose.seenAt == nil {
		t.Fatalf("CloseSession handoff abandoned_at=%v seen_at=%v, want both non-nil", hClose.abandonedAt, hClose.seenAt)
	}

	// 2. TerminateSession on a live session with a pending handoff_note -> silently cancelled immediately.
	sessTermID := seedSession("tm507", nil)
	hTermID := seedPendingNote(sessTermID, baseNow.Add(5*time.Minute), "Automatic handoff: context reached 90%.")

	if _, err := orchSvc.TerminateSession(ctx, opActor, sessTermID, "work complete"); err != nil {
		t.Fatalf("TerminateSession(live): %v", err)
	}
	hTerm := loadHandoff(hTermID)
	if hTerm.state != domain.HandoffStateAbandoned {
		t.Fatalf("TerminateSession handoff state = %q, want abandoned", hTerm.state)
	}
	if hTerm.dueAt != nil {
		t.Fatalf("TerminateSession handoff due_at = %v, want nil", hTerm.dueAt)
	}
	if hTerm.abandonedAt == nil || hTerm.seenAt == nil {
		t.Fatalf("TerminateSession handoff abandoned_at=%v seen_at=%v, want both non-nil", hTerm.abandonedAt, hTerm.seenAt)
	}

	// 3. Sweeper on an already-ended session with an overdue pending handoff_note -> silently cancelled, 0 alert, 0 breadcrumb.
	endedAt := baseNow.Add(-2 * time.Minute)
	sessSweepID := seedSession("sw507", &endedAt)
	hSweepID := seedPendingNote(sessSweepID, baseNow.Add(-1*time.Minute), "Automatic handoff: context reached 88%.")

	// 4. Warm-hibernated handoffs must remain untouched on both CloseSession and TerminateSession.
	sessHibCloseID := seedSession("hc507", nil)
	hHibCloseID := seedHibernated(sessHibCloseID)
	if _, err := sessSvc.CloseSession(ctx, machineActor, sessHibCloseID, "detached"); err != nil {
		t.Fatalf("CloseSession(hibernated): %v", err)
	}
	hHibClose := loadHandoff(hHibCloseID)
	if hHibClose.state != domain.HandoffStateHibernated || hHibClose.abandonedAt != nil || hHibClose.seenAt != nil {
		t.Fatalf("hibernated handoff altered by CloseSession: %+v", hHibClose)
	}
	if hHibClose.note == nil || *hHibClose.note != "warm hibernation note" {
		t.Fatalf("hibernated handoff note lost on CloseSession: %v", hHibClose.note)
	}

	sessHibTermID := seedSession("ht507", nil)
	hHibTermID := seedHibernated(sessHibTermID)
	if _, err := orchSvc.TerminateSession(ctx, opActor, sessHibTermID, "warm hibernate"); err != nil {
		t.Fatalf("TerminateSession(hibernated): %v", err)
	}
	hHibTerm := loadHandoff(hHibTermID)
	if hHibTerm.state != domain.HandoffStateHibernated || hHibTerm.abandonedAt != nil || hHibTerm.seenAt != nil {
		t.Fatalf("hibernated handoff altered by TerminateSession: %+v", hHibTerm)
	}

	// Advance clock past all handoff deadlines and run the sweeper.
	clk.Advance(15 * time.Minute)
	if _, err := workerSvc.RunSweeperTick(ctx); err != nil {
		t.Fatalf("RunSweeperTick: %v", err)
	}

	hSweep := loadHandoff(hSweepID)
	if hSweep.state != domain.HandoffStateAbandoned {
		t.Fatalf("swept ended-session handoff state = %q, want abandoned", hSweep.state)
	}
	if hSweep.dueAt != nil || hSweep.abandonedAt == nil || hSweep.seenAt == nil {
		t.Fatalf("swept ended-session handoff due_at=%v abandoned_at=%v seen_at=%v, want nil/non-nil/non-nil",
			hSweep.dueAt, hSweep.abandonedAt, hSweep.seenAt)
	}
	var sweepBreadcrumbs int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM breadcrumbs WHERE to_session = $1
	`, sessSweepID).Scan(&sweepBreadcrumbs); err != nil {
		t.Fatalf("count breadcrumbs for swept ended session: %v", err)
	}
	if sweepBreadcrumbs != 0 {
		t.Fatalf("swept ended session breadcrumbs = %d, want 0", sweepBreadcrumbs)
	}

	// Verify 0 "remains in place" operator alerts in For You and 0 unseen handoffs.
	fy, err := uiRepo.GetForYou(ctx, ownerID, true, clk.Now().UTC())
	if err != nil {
		t.Fatalf("GetForYou: %v", err)
	}
	if len(fy.UnseenHandoffs) != 0 {
		t.Fatalf("ForYou UnseenHandoffs = %+v, want 0 (no 'remains in place' alert for closed sessions)", fy.UnseenHandoffs)
	}
	unseen, err := orchRepo.ListHandoffsByOwner(ctx, ownerID, false, 50)
	if err != nil {
		t.Fatalf("ListHandoffsByOwner: %v", err)
	}
	for _, h := range unseen {
		if h.State == domain.HandoffStateAbandoned {
			t.Fatalf("unexpected unseen abandoned handoff %d in ListHandoffsByOwner: %+v", h.ID, h)
		}
	}
}
