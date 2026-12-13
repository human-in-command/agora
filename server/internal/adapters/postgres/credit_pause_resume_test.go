package postgres_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type creditPauseEventBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *creditPauseEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *creditPauseEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

func (b *creditPauseEventBus) count(channel, evType string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, ev := range b.events {
		if ev.Channel == channel && ev.Type == evType {
			n++
		}
	}
	return n
}

func (b *creditPauseEventBus) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

func TestCreditPauseResumeAndAntiCascadePG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool).WithClock(clk)
	workerRepo := postgres.NewWorkerRepo(pool)
	bus := &creditPauseEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, bus, clk)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "pause_owner", DisplayName: "Owner", Email: "pause@example.test", PlatformAdmin: true, State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "host-pause", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	deliveryCh := fmt.Sprintf("machine_delivery_%d", mach.ID)

	machineActor := domain.Actor{
		Kind: domain.ActorMachine, UserID: user.ID, MachineID: mach.ID, MachineName: mach.Name,
	}

	// Register installations so claude-code draws on anthropic and zcode draws on zai.
	_, err = orchSvc.UpsertConnectorInstallations(ctx, machineActor, []app.InstallationItemInput{
		{Tool: "claude-code", Version: "2.5.0", Provider: "anthropic"},
		{Tool: "gemini", Version: "1.4.2", Provider: "google"},
	})
	if err != nil {
		t.Fatalf("UpsertConnectorInstallations: %v", err)
	}

	agent1, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "claude-code", "worker-claude-1", "agora", now)
	if err != nil {
		t.Fatalf("create agent1: %v", err)
	}
	sess1, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agent1.ID, Code: "cp001", Adapter: "claude-code", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create sess1: %v", err)
	}
	agent2, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "claude-code", "worker-claude-2", "agora", now)
	if err != nil {
		t.Fatalf("create agent2: %v", err)
	}
	sess2, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: agent2.ID, Code: "cp002", Adapter: "claude-code", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create sess2: %v", err)
	}
	peerAgent, err := sessionRepo.GetOrCreateAgent(ctx, mach.ID, "codex", "peer-sender", "agora", now)
	if err != nil {
		t.Fatalf("create peerAgent: %v", err)
	}
	peerSess, err := sessionRepo.CreateSession(ctx, domain.Session{
		AgentID: peerAgent.ID, Code: "cp003", Adapter: "codex", WakeMode: "push", StartedAt: now,
	})
	if err != nil {
		t.Fatalf("create peerSess: %v", err)
	}

	// Create an open thread with both claude sessions and peer sender, and post a waiting message.
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, scope, state, created_at)
		VALUES ($1, 'Credit pause test thread', $2, 'personal', 'open', $3)
		RETURNING id
	`, user.ID, peerAgent.ID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	for _, p := range []struct {
		agID, sID int64
	}{
		{agent1.ID, sess1.ID},
		{agent2.ID, sess2.ID},
		{peerAgent.ID, peerSess.ID},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
			VALUES ($1, $2, $3, 'member')
		`, threadID, p.agID, p.sID); err != nil {
			t.Fatalf("insert participant: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'Please continue once credit is back.', $5)
	`, threadID, user.ID, peerAgent.ID, peerSess.ID, now.Add(time.Minute)); err != nil {
		t.Fatalf("insert waiting message: %v", err)
	}

	// 1. Fresh 100% quota pauses delivery via CreditPaused (distinct from HeldAt and Suspended).
	u100 := 100.0
	reset1 := now.Add(30 * time.Minute)
	if _, err := orchSvc.PutConnectorToolAccounts(ctx, machineActor, []app.ConnectorToolAccountInput{{
		Provider:    "anthropic",
		Label:       "Anthropic",
		Type:        "subscription",
		Identifier:  "anthropic:default",
		Reliability: "official",
		Quotas: []app.ConnectorToolAccountQuotaInput{{
			Window:      "5h",
			Utilization: &u100,
			ResetsAt:    &reset1,
		}},
	}}); err != nil {
		t.Fatalf("PutConnectorToolAccounts (100%%): %v", err)
	}

	stOne, err := orchRepo.GetDeliverySessionState(ctx, sess1.ID)
	if err != nil {
		t.Fatalf("GetDeliverySessionState: %v", err)
	}
	stMany, err := orchRepo.GetDeliverySessionStates(ctx, []int64{sess1.ID, peerSess.ID})
	if err != nil {
		t.Fatalf("GetDeliverySessionStates: %v", err)
	}
	if !stOne.CreditPaused || !stMany[sess1.ID].CreditPaused {
		t.Fatalf("expected CreditPaused=true for exhausted provider, got one=%+v many=%+v", stOne, stMany[sess1.ID])
	}
	if stOne.HeldAt != nil || stOne.Suspended {
		t.Fatalf("CreditPaused must be distinct from HeldAt and Suspended: %+v", stOne)
	}
	if stMany[peerSess.ID].CreditPaused {
		t.Fatalf("unrelated provider session must not be CreditPaused: %+v", stMany[peerSess.ID])
	}

	// Messages sent while paused are held, not delivered.
	heldItems, err := orchRepo.FetchUndeliveredItems(ctx, stOne, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems while paused: %v", err)
	}
	if len(heldItems) != 0 {
		t.Fatalf("expected 0 items while CreditPaused, got %d", len(heldItems))
	}

	// 2. System pause line deduplicated once per (thread_id, provider, reset_cycle)
	// across multiple sessions and across WorkerService restarts (DB-backed via event_data).
	clk.Set(now.Add(2 * time.Minute))
	worker1 := app.NewWorkerService(txMgr, workerRepo, bus, nil, clk, logger, app.DefaultWorkerConfig())
	if _, err := worker1.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("worker1.RunCreditFailoverTick: %v", err)
	}
	// Fresh WorkerService simulates a restart with empty in-memory state.
	worker2 := app.NewWorkerService(txMgr, workerRepo, bus, nil, clk, logger, app.DefaultWorkerConfig())
	if _, err := worker2.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("worker2.RunCreditFailoverTick: %v", err)
	}

	var pauseLines int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1
		  AND kind = 'system'
		  AND event = 'invited'
		  AND event_data->>'by' = 'credit_exhausted'
		  AND event_data->>'provider' = 'anthropic'
	`, threadID).Scan(&pauseLines); err != nil {
		t.Fatalf("count pause system lines: %v", err)
	}
	if pauseLines != 1 {
		t.Fatalf("pause system lines = %d, want 1 (deduplicated per thread, provider, reset_cycle)", pauseLines)
	}

	// 3. Auto-wake on machineDeliveryChannel when quota drops < 95%, and held message delivered.
	bus.reset()
	u96 := 96.0
	if _, err := orchSvc.PutConnectorToolAccounts(ctx, machineActor, []app.ConnectorToolAccountInput{{
		Provider:    "anthropic",
		Label:       "Anthropic",
		Type:        "subscription",
		Identifier:  "anthropic:default",
		Reliability: "official",
		Quotas: []app.ConnectorToolAccountQuotaInput{{
			Window:      "5h",
			Utilization: &u96,
			ResetsAt:    &reset1,
		}},
	}}); err != nil {
		t.Fatalf("PutConnectorToolAccounts (96%%): %v", err)
	}
	if got := bus.count(deliveryCh, "credit.resumed"); got != 0 {
		t.Fatalf("96%% reading must not wake delivery channel, got %d events", got)
	}

	// Put back to 100%, then drop to 90% (< 95%) -> must wake machineDeliveryChannel.
	if _, err := orchSvc.PutConnectorToolAccounts(ctx, machineActor, []app.ConnectorToolAccountInput{{
		Provider:    "anthropic",
		Label:       "Anthropic",
		Type:        "subscription",
		Identifier:  "anthropic:default",
		Reliability: "official",
		Quotas: []app.ConnectorToolAccountQuotaInput{{
			Window:      "5h",
			Utilization: &u100,
			ResetsAt:    &reset1,
		}},
	}}); err != nil {
		t.Fatalf("PutConnectorToolAccounts (100%% again): %v", err)
	}
	u90 := 90.0
	if _, err := orchSvc.PutConnectorToolAccounts(ctx, machineActor, []app.ConnectorToolAccountInput{{
		Provider:    "anthropic",
		Label:       "Anthropic",
		Type:        "subscription",
		Identifier:  "anthropic:default",
		Reliability: "official",
		Quotas: []app.ConnectorToolAccountQuotaInput{{
			Window:      "5h",
			Utilization: &u90,
			ResetsAt:    &reset1,
		}},
	}}); err != nil {
		t.Fatalf("PutConnectorToolAccounts (90%%): %v", err)
	}
	if got := bus.count(deliveryCh, "credit.resumed"); got != 1 {
		t.Fatalf("90%% reading must wake %s once, got %d", deliveryCh, got)
	}

	stResumed, err := orchRepo.GetDeliverySessionState(ctx, sess1.ID)
	if err != nil {
		t.Fatalf("GetDeliverySessionState after resume: %v", err)
	}
	if stResumed.CreditPaused {
		t.Fatalf("expected CreditPaused=false after 90%% reading, got %+v", stResumed)
	}
	delivered, err := orchRepo.FetchUndeliveredItems(ctx, stResumed, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems after resume: %v", err)
	}
	if len(delivered) != 1 {
		t.Fatalf("expected held message delivered after resume, got %d items", len(delivered))
	}

	// 4. Auto-wake 30 seconds after resets_at in RunCreditFailoverTick.
	reset2 := clk.Now().Add(10 * time.Minute)
	if _, err := orchSvc.PutConnectorToolAccounts(ctx, machineActor, []app.ConnectorToolAccountInput{{
		Provider:    "anthropic",
		Label:       "Anthropic",
		Type:        "subscription",
		Identifier:  "anthropic:default",
		Reliability: "official",
		Quotas: []app.ConnectorToolAccountQuotaInput{{
			Window:      "5h",
			Utilization: &u100,
			ResetsAt:    &reset2,
		}},
	}}); err != nil {
		t.Fatalf("PutConnectorToolAccounts (reset2 100%%): %v", err)
	}

	bus.reset()
	worker3 := app.NewWorkerService(txMgr, workerRepo, bus, nil, clk, logger, app.DefaultWorkerConfig())
	clk.Set(reset2.Add(10 * time.Second))
	if _, err := worker3.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("RunCreditFailoverTick (+10s): %v", err)
	}
	if got := bus.count(deliveryCh, "credit.resumed"); got != 0 {
		t.Fatalf("resets_at+10s must not wake yet, got %d", got)
	}

	clk.Set(reset2.Add(30 * time.Second))
	if _, err := worker3.RunCreditFailoverTick(ctx); err != nil {
		t.Fatalf("RunCreditFailoverTick (+30s): %v", err)
	}
	if got := bus.count(deliveryCh, "credit.resumed"); got != 1 {
		t.Fatalf("resets_at+30s must wake %s once, got %d", deliveryCh, got)
	}

	// 5. Refusal (429) at wake re-arms pause for 5 minutes without relay.
	rearmNow := reset2.Add(35 * time.Second)
	clk.Set(rearmNow)
	sid := sess1.ID
	if _, err := orchSvc.ReportOutOfCredit(ctx, machineActor, app.OutOfCreditInput{
		Provider:  "anthropic",
		Window:    "5h",
		SessionID: &sid,
	}); err != nil {
		t.Fatalf("ReportOutOfCredit on refusal: %v", err)
	}

	var storedReset time.Time
	if err := pool.QueryRow(ctx, `
		SELECT q.resets_at
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1 AND lower(ta.provider) = 'anthropic' AND q.window_name = '5h'
	`, user.ID).Scan(&storedReset); err != nil {
		t.Fatalf("query re-armed resets_at: %v", err)
	}
	wantRearm := rearmNow.Add(domain.CreditRefusalRearmDelay)
	if !storedReset.UTC().Equal(wantRearm) {
		t.Fatalf("re-armed resets_at = %v, want %v", storedReset.UTC(), wantRearm)
	}
	stRearmed, err := orchRepo.GetDeliverySessionState(ctx, sess1.ID)
	if err != nil {
		t.Fatalf("GetDeliverySessionState after re-arm: %v", err)
	}
	if !stRearmed.CreditPaused {
		t.Fatalf("expected CreditPaused=true during 5m re-arm")
	}

	var handoffCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM handoffs WHERE owner_user_id = $1`, user.ID).Scan(&handoffCount); err != nil {
		t.Fatalf("count handoffs: %v", err)
	}
	if handoffCount != 0 {
		t.Fatalf("ReportOutOfCredit refusal must not trigger a relay, got %d handoffs", handoffCount)
	}

	// 6. ListRecentCreditSwitches returns target provider for anti-cascade cooldown.
	if _, err := pool.Exec(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id, parameters, handoff_note, requested_at, due_at, trigger_kind)
		VALUES ($1, $2, 'launch', 'operator', 'Agora', $3, '{"credit_switch":true,"tool":"gemini"}'::jsonb, 'note', $4, $5, 'auto')
	`, sess1.ID, agent1.ID, user.ID, rearmNow.Add(-2*time.Minute), rearmNow.Add(13*time.Minute)); err != nil {
		t.Fatalf("insert recent credit switch handoff: %v", err)
	}
	recent, err := workerRepo.ListRecentCreditSwitches(ctx, user.ID, rearmNow.Add(-domain.CreditTargetCooldown))
	if err != nil {
		t.Fatalf("ListRecentCreditSwitches: %v", err)
	}
	if len(recent) != 1 || recent[0].TargetProvider != "google" {
		t.Fatalf("ListRecentCreditSwitches = %+v, want 1 switch targeting google", recent)
	}
}
