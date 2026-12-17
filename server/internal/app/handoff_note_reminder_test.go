package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// reminderFakeRepo is an in-memory OrchestrationRepository narrow double for
// the reminder path; only the methods the reminder service calls are real.
type reminderFakeRepo struct {
	ports.OrchestrationRepository
	mu               sync.Mutex
	handoff          domain.Handoff
	delivery         domain.DeliverySessionState
	breadcrumbs      []string
	nextBreadcrumbID int64
	recordedSignalBC int64
}

func (r *reminderFakeRepo) GetActiveHandoffBySession(_ context.Context, _ int64) (domain.Handoff, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handoff, nil
}

func (r *reminderFakeRepo) GetDeliverySessionState(_ context.Context, _ int64) (domain.DeliverySessionState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.delivery, nil
}

func (r *reminderFakeRepo) InsertSessionBreadcrumb(_ context.Context, _ int64, _ *int64, _ string, line string, _ time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.breadcrumbs = append(r.breadcrumbs, line)
	r.nextBreadcrumbID++
	return r.nextBreadcrumbID, nil
}

func (r *reminderFakeRepo) RecordHandoffNoteSignal(_ context.Context, handoffID, breadcrumbID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if handoffID == r.handoff.ID && r.handoff.NoteSignalBCID == nil {
		id := breadcrumbID
		r.handoff.NoteSignalBCID = &id
		r.recordedSignalBC = breadcrumbID
	}
	return nil
}

func (r *reminderFakeRepo) ListHandoffNoteReminderCandidates(_ context.Context) ([]domain.HandoffNoteReminderCandidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.handoff
	if h.State == domain.HandoffStateNote && h.NoteSignalBCID != nil && h.NoteSignalAckedAt != nil && h.NoteRemindedAt == nil {
		return []domain.HandoffNoteReminderCandidate{{HandoffID: h.ID, SessionID: h.SessionID}}, nil
	}
	return nil, nil
}

func (r *reminderFakeRepo) ClaimHandoffNoteReminder(_ context.Context, handoffID int64, now, graceDueAt time.Time) (domain.Handoff, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := &r.handoff
	if h.ID != handoffID || h.State != domain.HandoffStateNote || h.NoteSignalAckedAt == nil || h.NoteRemindedAt != nil {
		return domain.Handoff{}, false, nil
	}
	t := now
	h.NoteRemindedAt = &t
	if graceDueAt.After(*h.DueAt) {
		due := graceDueAt
		h.DueAt = &due
	}
	return *h, true, nil
}

type reminderFakeEphemeral struct {
	ports.EphemeralStore
	mu       sync.Mutex
	presence *ports.SessionPresence
}

func (e *reminderFakeEphemeral) GetPresence(_ context.Context, sessionID int64) (*ports.SessionPresence, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.presence == nil || e.presence.SessionID != sessionID {
		return nil, nil
	}
	cp := *e.presence
	return &cp, nil
}

func (e *reminderFakeEphemeral) UpsertPresence(_ context.Context, p ports.SessionPresence, _ time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := p
	e.presence = &cp
	return nil
}

type reminderRecordingBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *reminderRecordingBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *reminderRecordingBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

var reminderTestAckedAt = time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

func newReminderFixture(now time.Time) (*reminderFakeRepo, *reminderFakeEphemeral, *reminderRecordingBus, *stubClock, *OrchestrationService) {
	ackedAt := reminderTestAckedAt
	bcID := int64(42)
	busyAt := ackedAt.Add(5 * time.Second)
	dueAt := ackedAt.Add(time.Minute)
	repo := &reminderFakeRepo{
		handoff: domain.Handoff{
			ID: 9, SessionID: 77, AgentID: 5,
			State: domain.HandoffStateNote, TriggerKind: domain.HandoffTriggerManual,
			DueAt: &dueAt, NoteSignalBCID: &bcID, NoteSignalAckedAt: &ackedAt,
		},
		delivery: domain.DeliverySessionState{
			SessionID: 77, AgentID: 5, MachineID: 7, Deliverer: "connector",
		},
	}
	eph := &reminderFakeEphemeral{presence: &ports.SessionPresence{
		SessionID: 77, InTurn: boolPtr(false), ActivityState: "idle",
		PulseState: "alive_idle", LastBusyAt: &busyAt,
	}}
	bus := &reminderRecordingBus{}
	clk := &stubClock{now: now}
	svc := NewOrchestrationService(stubTxManager{}, repo, nil, nil, nil, bus, clk)
	svc.SetEphemeralStore(eph)
	return repo, eph, bus, clk, svc
}

func TestMaybeSendHandoffNoteReminder_TurnEndAfterMixedLot(t *testing.T) {
	ackedAt := reminderTestAckedAt
	now := ackedAt.Add(20 * time.Second)
	repo, _, bus, _, svc := newReminderFixture(now)

	sent, err := svc.MaybeSendHandoffNoteReminder(context.Background(), 77)
	if err != nil {
		t.Fatalf("MaybeSendHandoffNoteReminder: %v", err)
	}
	if !sent {
		t.Fatal("expected the single reminder to be sent at turn end")
	}
	if len(repo.breadcrumbs) != 1 || !strings.HasPrefix(repo.breadcrumbs[0], "Handoff reminder:") ||
		!strings.Contains(repo.breadcrumbs[0], "odea handoff-note") {
		t.Fatalf("breadcrumbs = %v, want one autonomous reminder line", repo.breadcrumbs)
	}
	if repo.handoff.NoteRemindedAt == nil || !repo.handoff.NoteRemindedAt.Equal(now) {
		t.Fatalf("note_reminded_at = %v, want %v", repo.handoff.NoteRemindedAt, now)
	}
	wantDue := now.Add(domain.HandoffNoteReminderGraceFloor)
	if repo.handoff.DueAt == nil || !repo.handoff.DueAt.Equal(wantDue) {
		t.Fatalf("due_at = %v, want grace-extended %v", repo.handoff.DueAt, wantDue)
	}
	if len(bus.events) != 1 || bus.events[0].Channel != machineDeliveryChannel(7) ||
		bus.events[0].Type != "handoff.note_reminder" {
		t.Fatalf("bus events = %+v, want one handoff.note_reminder on %s", bus.events, machineDeliveryChannel(7))
	}

	// A second evaluation (metrics + activity + handler double trigger) is a no-op.
	sent, err = svc.MaybeSendHandoffNoteReminder(context.Background(), 77)
	if err != nil || sent || len(repo.breadcrumbs) != 1 {
		t.Fatalf("second evaluation = (%v, %v), breadcrumbs=%v; want (false, nil) and still 1", sent, err, repo.breadcrumbs)
	}
}

func TestMaybeSendHandoffNoteReminder_NoReminderCases(t *testing.T) {
	ackedAt := reminderTestAckedAt
	cases := []struct {
		name   string
		mutate func(repo *reminderFakeRepo, eph *reminderFakeEphemeral, clk *stubClock)
	}{
		{"note deposited in the turn", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			repo.handoff.State = domain.HandoffStateLaunch
		}},
		{"turn ended before signal ack", func(repo *reminderFakeRepo, eph *reminderFakeEphemeral, _ *stubClock) {
			repo.handoff.NoteSignalAckedAt = nil
			busy := ackedAt.Add(-time.Minute)
			eph.presence.LastBusyAt = &busy
		}},
		{"long turn writing the note", func(repo *reminderFakeRepo, eph *reminderFakeEphemeral, clk *stubClock) {
			clk.now = ackedAt.Add(3 * time.Minute)
			eph.presence.InTurn = boolPtr(true)
			eph.presence.ActivityState = "working"
			eph.presence.PulseState = "alive_busy"
		}},
		{"credit paused", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			repo.delivery.CreditPaused = true
		}},
		{"account suspended", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			repo.delivery.Suspended = true
		}},
		{"held", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			held := ackedAt
			repo.delivery.HeldAt = &held
		}},
		{"ended", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			ended := ackedAt
			repo.delivery.EndedAt = &ended
		}},
		{"no deliverer", func(repo *reminderFakeRepo, _ *reminderFakeEphemeral, _ *stubClock) {
			repo.delivery.Deliverer = ""
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, eph, bus, clk, svc := newReminderFixture(ackedAt.Add(20 * time.Second))
			tc.mutate(repo, eph, clk)
			sent, err := svc.MaybeSendHandoffNoteReminder(context.Background(), 77)
			if err != nil {
				t.Fatalf("MaybeSendHandoffNoteReminder: %v", err)
			}
			if sent || len(repo.breadcrumbs) != 0 || len(bus.events) != 0 {
				t.Fatalf("sent=%v breadcrumbs=%v events=%v; want no reminder", sent, repo.breadcrumbs, bus.events)
			}
		})
	}
}

func TestSweepHandoffNoteReminders_IdleFallback(t *testing.T) {
	ackedAt := reminderTestAckedAt
	repo, eph, _, clk, svc := newReminderFixture(ackedAt)
	// No busy observation at all: only the 90s sweeper fallback can fire.
	eph.presence.LastBusyAt = nil
	clk.now = ackedAt.Add(89 * time.Second)
	n, err := svc.SweepHandoffNoteReminders(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("sweep at +89s = (%d, %v), want (0, nil)", n, err)
	}
	clk.now = ackedAt.Add(91 * time.Second)
	n, err = svc.SweepHandoffNoteReminders(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("sweep at +91s = (%d, %v), want (1, nil)", n, err)
	}
	if len(repo.breadcrumbs) != 1 {
		t.Fatalf("breadcrumbs = %v, want the fallback reminder", repo.breadcrumbs)
	}
	// Claimed once: later sweeps stay silent.
	n, err = svc.SweepHandoffNoteReminders(context.Background())
	if err != nil || n != 0 || len(repo.breadcrumbs) != 1 {
		t.Fatalf("second sweep = (%d, %v) breadcrumbs=%v; want (0, nil) and 1 line", n, err, repo.breadcrumbs)
	}
}

// fakeReminderRescuer records the call order between the reminder sweep and
// the expired-manual rescue inside one worker sweep.
type fakeReminderRescuer struct {
	events []string
	sent   int
}

func (f *fakeReminderRescuer) RescueExpiredManualHandoff(_ context.Context, handoffID int64) (bool, error) {
	f.events = append(f.events, fmt.Sprintf("rescue:%d", handoffID))
	return true, nil
}

func (f *fakeReminderRescuer) SweepHandoffNoteReminders(_ context.Context) (int, error) {
	f.events = append(f.events, "sweep")
	return f.sent, nil
}

func TestSweepHandoffs_RemindsBeforeExpiryHandling(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, repo := rescueSweepService(t, []ports.WorkerActiveHandoff{expiredNoteHandoff(9, domain.HandoffTriggerManual)})
	rescuer := &fakeReminderRescuer{sent: 1}
	svc.SetExpiredHandoffRescuer(rescuer)

	n, _, err := svc.sweepHandoffs(context.Background(), now)
	if err != nil {
		t.Fatalf("sweepHandoffs: %v", err)
	}
	if len(rescuer.events) != 2 || rescuer.events[0] != "sweep" || rescuer.events[1] != "rescue:9" {
		t.Fatalf("call order = %v, want reminder sweep before rescue", rescuer.events)
	}
	if n != 2 {
		t.Fatalf("sweep counted %d, want 1 reminder + 1 rescue", n)
	}
	if len(repo.abandon) != 0 {
		t.Fatalf("rescued handoff must not be abandoned, got %v", repo.abandon)
	}
}

// TestHandoffNoteReminderPostgres exercises the real PostgreSQL chain:
// RequestHandoff records the signal breadcrumb id, the connector cursor ack
// stamps note_signal_acked_at once, concurrent triggers claim exactly one
// reminder (extending due_at by the grace floor), and the machine delivery
// channel is woken exactly once.
func TestHandoffNoteReminderPostgres(t *testing.T) {
	pool := startAuditTestPostgres(t)
	ctx := context.Background()
	suffix := randomAuditSuffix(t)
	now0 := time.Now().UTC().Truncate(time.Second)

	userID, machineID, _, agentAID, sessAID, _, _ := seedO4UserAndAgents(t, ctx, pool, suffix)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	clk := &p2aFakeClock{now: now0}
	bus := &reminderRecordingBus{}
	orchSvc := NewOrchestrationService(postgres.NewTxManager(pool), orchRepo, machRepo, sessRepo, nil, bus, clk)
	eph := &reminderFakeEphemeral{}
	orchSvc.SetEphemeralStore(eph)

	if _, err := orchRepo.UpsertInstallation(ctx, domain.Installation{
		MachineID: machineID, Tool: "claude-code", Version: "2.0.0",
	}); err != nil {
		t.Fatalf("upsert installation: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET deliverer = 'connector' WHERE id = $1`, sessAID); err != nil {
		t.Fatalf("set session deliverer: %v", err)
	}
	_ = agentAID

	actor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner", PlatformAdmin: true}
	h, err := orchSvc.RequestHandoff(ctx, actor, sessAID, RequestHandoffInput{Reason: "handoff note reminder postgres test"})
	if err != nil {
		t.Fatalf("RequestHandoff: %v", err)
	}
	if h.NoteSignalBCID == nil || *h.NoteSignalBCID <= 0 {
		t.Fatalf("returned handoff carries no signal breadcrumb id: %+v", h)
	}
	var dbSignalBC *int64
	if err := pool.QueryRow(ctx, `SELECT note_signal_bc_id FROM handoffs WHERE id = $1`, h.ID).Scan(&dbSignalBC); err != nil {
		t.Fatalf("read note_signal_bc_id: %v", err)
	}
	if dbSignalBC == nil || *dbSignalBC != *h.NoteSignalBCID {
		t.Fatalf("db note_signal_bc_id = %v, want %d", dbSignalBC, *h.NoteSignalBCID)
	}

	// Connector acknowledges the mixed lot up to the signal breadcrumb.
	machineActor := domain.Actor{Kind: domain.ActorMachine, MachineID: machineID, UserID: userID}
	acks, err := orchSvc.AckConnectorDelivery(ctx, machineActor, []ConnectorAckInput{{
		SessionID: sessAID,
		UpTo:      fmt.Sprintf("0.%d", *h.NoteSignalBCID),
	}})
	if err != nil {
		t.Fatalf("AckConnectorDelivery: %v", err)
	}
	if len(acks) != 1 || !acks[0].Taken {
		t.Fatalf("acks = %+v, want one taken ack", acks)
	}
	var ackedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT note_signal_acked_at FROM handoffs WHERE id = $1`, h.ID).Scan(&ackedAt); err != nil {
		t.Fatalf("read note_signal_acked_at: %v", err)
	}
	if ackedAt == nil || !ackedAt.Equal(now0) {
		t.Fatalf("note_signal_acked_at = %v, want stamped once at %v", ackedAt, now0)
	}

	// Shorten the deadline so the grace floor must extend it, then simulate
	// the observed turn end: busy after the ack, idle now.
	if _, err := pool.Exec(ctx, `UPDATE handoffs SET due_at = $2 WHERE id = $1`, h.ID, now0.Add(time.Minute)); err != nil {
		t.Fatalf("shorten due_at: %v", err)
	}
	busyAt := now0.Add(2 * time.Second)
	eph.presence = &ports.SessionPresence{
		SessionID: sessAID, InTurn: boolPtr(false), ActivityState: "idle",
		PulseState: "alive_idle", LastBusyAt: &busyAt,
	}
	clk.Advance(20 * time.Second)
	sendNow := now0.Add(20 * time.Second)

	const callers = 8
	var wg sync.WaitGroup
	sent := make([]bool, callers)
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sent[i], errs[i] = orchSvc.MaybeSendHandoffNoteReminder(ctx, sessAID)
		}(i)
	}
	wg.Wait()
	sentCount := 0
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent caller %d: %v", i, errs[i])
		}
		if sent[i] {
			sentCount++
		}
	}
	if sentCount != 1 {
		t.Fatalf("concurrent triggers sent %d reminders, want exactly 1", sentCount)
	}

	var reminderBCs int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM breadcrumbs
		WHERE to_session = $1 AND line LIKE 'Handoff reminder:%'
	`, sessAID).Scan(&reminderBCs); err != nil {
		t.Fatalf("count reminder breadcrumbs: %v", err)
	}
	if reminderBCs != 1 {
		t.Fatalf("reminder breadcrumbs = %d, want exactly 1", reminderBCs)
	}
	var remindedAt, dueAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT note_reminded_at, due_at FROM handoffs WHERE id = $1`, h.ID).Scan(&remindedAt, &dueAt); err != nil {
		t.Fatalf("read claim state: %v", err)
	}
	if remindedAt == nil || !remindedAt.Equal(sendNow) {
		t.Fatalf("note_reminded_at = %v, want %v", remindedAt, sendNow)
	}
	wantDue := sendNow.Add(domain.HandoffNoteReminderGraceFloor)
	if dueAt == nil || !dueAt.Equal(wantDue) {
		t.Fatalf("due_at = %v, want grace floor %v", dueAt, wantDue)
	}
	wakes := 0
	for _, ev := range bus.events {
		if ev.Type == "handoff.note_reminder" && ev.Channel == machineDeliveryChannel(machineID) {
			wakes++
		}
	}
	if wakes != 1 {
		t.Fatalf("delivery wakes = %d, want exactly 1 on %s (events=%+v)", wakes, machineDeliveryChannel(machineID), bus.events)
	}

	// The sweeper finds no candidate any more and stays silent.
	n, err := orchSvc.SweepHandoffNoteReminders(ctx)
	if err != nil || n != 0 {
		t.Fatalf("post-claim sweep = (%d, %v), want (0, nil)", n, err)
	}
}
