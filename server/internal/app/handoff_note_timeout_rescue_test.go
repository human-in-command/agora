package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// rescueTestOrchRepo extends stubOrchRepo with handoff-by-ID lookup and an
// optional conflict injection on the note-and-launch transition.
type rescueTestOrchRepo struct {
	*stubOrchRepo
	conflictOnUpdate bool
}

func (r *rescueTestOrchRepo) GetHandoffByID(_ context.Context, id int64) (domain.Handoff, error) {
	for _, h := range r.handoffs {
		if h.ID == id {
			return h, nil
		}
	}
	return domain.Handoff{}, domain.ErrNotFound
}

func (r *rescueTestOrchRepo) UpdateHandoffNoteAndLaunch(ctx context.Context, handoffID int64, note string, actionID int64, now time.Time) (domain.Handoff, error) {
	if r.conflictOnUpdate {
		return domain.Handoff{}, domain.ErrConflict
	}
	return r.stubOrchRepo.UpdateHandoffNoteAndLaunch(ctx, handoffID, note, actionID, now)
}

func rescueTestSession(sessionID int64) domain.SessionDetail {
	return domain.SessionDetail{
		Session: domain.Session{
			ID:      sessionID,
			AgentID: 11,
			Role:    "reviewer",
			Adapter: "claude-code",
			CWD:     "/workspace/app",
		},
		AgentName:   "claude-reviewer",
		AgentType:   "claude-code",
		Repo:        "org/app",
		MachineID:   7,
		MachineName: "build-host",
		OwnerUserID: 1,
	}
}

func rescueTestService(t *testing.T, handoff domain.Handoff, conflict, sessionEnded bool) (*OrchestrationService, *rescueTestOrchRepo) {
	t.Helper()
	handoffParams, _ := json.Marshal(map[string]any{"tool": "codex"})
	if handoff.Parameters == nil {
		handoff.Parameters = handoffParams
	}
	inner := &stubOrchRepo{
		handoffs:     map[int64]domain.Handoff{handoff.SessionID: handoff},
		spawnActions: map[int64]domain.Action{},
	}
	repo := &rescueTestOrchRepo{stubOrchRepo: inner, conflictOnUpdate: conflict}
	clk := &stubClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	sess := rescueTestSession(handoff.SessionID)
	if sessionEnded {
		ended := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
		sess.EndedAt = &ended
	}
	sessRepo := &stubSessionRepo{sessions: map[int64]domain.SessionDetail{handoff.SessionID: sess}}
	svc := NewOrchestrationService(stubTxManager{}, repo, nil, sessRepo, nil, &recordingEventBus{}, clk)
	return svc, repo
}

func TestRescueExpiredManualHandoff_LaunchesEmergencySuccessor(t *testing.T) {
	due := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	svc, repo := rescueTestService(t, domain.Handoff{
		ID: 9, SessionID: 201, AgentID: 11,
		State: domain.HandoffStateNote, TriggerKind: domain.HandoffTriggerManual,
		RequesterHandle: "coord@sentinel", DueAt: &due,
	}, false, false)

	rescued, err := svc.RescueExpiredManualHandoff(context.Background(), 9)
	if err != nil || !rescued {
		t.Fatalf("RescueExpiredManualHandoff: rescued=%v err=%v", rescued, err)
	}
	updated := repo.handoffs[201]
	if updated.State != domain.HandoffStateLaunch {
		t.Fatalf("expected handoff state launch, got %q", updated.State)
	}
	if updated.HandoffNote != expiredHandoffRescueNote {
		t.Fatalf("unexpected stored rescue note: %q", updated.HandoffNote)
	}
	if len(repo.created) != 1 {
		t.Fatalf("expected 1 spawn action, got %d", len(repo.created))
	}
	var params map[string]any
	if err := json.Unmarshal(repo.created[0].Parameters, &params); err != nil {
		t.Fatalf("unmarshal launch params: %v", err)
	}
	instruction, _ := params["instruction"].(string)
	for _, want := range []string{
		"EMERGENCY RELAUNCH",
		"Cause: predecessor did not deposit a handoff note before the deadline.",
		"no handoff note from predecessor",
	} {
		if !strings.Contains(instruction, want) {
			t.Errorf("rescue instruction missing %q\n--- full ---\n%s", want, instruction)
		}
	}
	if params["tool"] != "codex" {
		t.Fatalf("expected stored tool codex, got %v", params["tool"])
	}
}

func TestRescueExpiredManualHandoff_Guards(t *testing.T) {
	past := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	cases := map[string]domain.Handoff{
		"auto trigger": {ID: 1, SessionID: 201, State: domain.HandoffStateNote, TriggerKind: domain.HandoffTriggerAuto, DueAt: &past},
		"hibernate":    {ID: 2, SessionID: 201, State: domain.HandoffStateNote, TriggerKind: domain.HandoffTriggerHibernate, DueAt: &past},
		"not expired":  {ID: 3, SessionID: 201, State: domain.HandoffStateNote, TriggerKind: domain.HandoffTriggerManual, DueAt: &time.Time{}},
		"wrong state":  {ID: 4, SessionID: 201, State: domain.HandoffStateLaunch, TriggerKind: domain.HandoffTriggerManual, DueAt: &past},
	}
	for name, handoff := range cases {
		if name == "not expired" {
			future := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
			handoff.DueAt = &future
		}
		svc, repo := rescueTestService(t, handoff, false, false)
		rescued, err := svc.RescueExpiredManualHandoff(context.Background(), handoff.ID)
		if err != nil || rescued {
			t.Fatalf("%s: rescued=%v err=%v, want false/nil", name, rescued, err)
		}
		if len(repo.created) != 0 {
			t.Fatalf("%s: expected no spawn action, got %d", name, len(repo.created))
		}
	}

	// An unknown handoff is not rescued.
	svc, repo := rescueTestService(t, domain.Handoff{
		ID: 5, SessionID: 201, State: domain.HandoffStateNote,
		TriggerKind: domain.HandoffTriggerManual, DueAt: &past,
	}, false, false)
	rescued, err := svc.RescueExpiredManualHandoff(context.Background(), 999)
	if err != nil || rescued {
		t.Fatalf("unknown handoff: rescued=%v err=%v, want false/nil", rescued, err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("unknown handoff: expected no spawn action, got %d", len(repo.created))
	}

	// An open-session guard: an ended session is never rescued.
	svc, repo = rescueTestService(t, domain.Handoff{
		ID: 5, SessionID: 201, State: domain.HandoffStateNote,
		TriggerKind: domain.HandoffTriggerManual, DueAt: &past,
	}, false, true)
	rescued, err = svc.RescueExpiredManualHandoff(context.Background(), 5)
	if err != nil || rescued {
		t.Fatalf("ended session: rescued=%v err=%v, want false/nil", rescued, err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("ended session: expected no spawn action, got %d", len(repo.created))
	}
}

func TestRescueExpiredManualHandoff_ConflictLosesToConcurrentDeposit(t *testing.T) {
	past := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	svc, repo := rescueTestService(t, domain.Handoff{
		ID: 9, SessionID: 201, State: domain.HandoffStateNote,
		TriggerKind: domain.HandoffTriggerManual, DueAt: &past,
	}, true, false)

	rescued, err := svc.RescueExpiredManualHandoff(context.Background(), 9)
	if err != nil || rescued {
		t.Fatalf("conflict: rescued=%v err=%v, want false/nil", rescued, err)
	}
	// The concurrent deposit owns the handoff: it must still be waiting in
	// handoff_note, never flipped to launch by the losing rescue.
	if got := repo.handoffs[201].State; got != domain.HandoffStateNote {
		t.Fatalf("conflict: handoff state %q, want %q", got, domain.HandoffStateNote)
	}
}

// fakeExpiredHandoffRescuer records rescue attempts and replays a fixed outcome.
type fakeExpiredHandoffRescuer struct {
	calls   []int64
	rescued bool
	err     error
}

func (f *fakeExpiredHandoffRescuer) RescueExpiredManualHandoff(_ context.Context, handoffID int64) (bool, error) {
	f.calls = append(f.calls, handoffID)
	return f.rescued, f.err
}

// rescueSweepRepo extends stubWorkerRepo with active-handoff sweeping fixtures.
type rescueSweepRepo struct {
	*stubWorkerRepo
	active  []ports.WorkerActiveHandoff
	abandon []int64
}

func (r *rescueSweepRepo) ListActiveHandoffs(context.Context) ([]ports.WorkerActiveHandoff, error) {
	return r.active, nil
}

func (r *rescueSweepRepo) AbandonHandoff(_ context.Context, handoffID int64, _ string, _ time.Time) (bool, error) {
	r.abandon = append(r.abandon, handoffID)
	return true, nil
}

func rescueSweepService(t *testing.T, active []ports.WorkerActiveHandoff) (*WorkerService, *rescueSweepRepo) {
	t.Helper()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &rescueSweepRepo{stubWorkerRepo: &stubWorkerRepo{}, active: active}
	svc := NewWorkerService(stubTxManager{}, repo, &recordingEventBus{}, nil, &stubClock{now: now}, logger, DefaultWorkerConfig())
	return svc, repo
}

func expiredNoteHandoff(id int64, triggerKind string) ports.WorkerActiveHandoff {
	due := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	return ports.WorkerActiveHandoff{
		ID: id, SessionID: 200 + id, AgentID: 11,
		State: domain.HandoffStateNote, DueAt: &due, TriggerKind: triggerKind,
	}
}

func TestSweepHandoffs_RescuesExpiredManualNoteHandoff(t *testing.T) {
	svc, repo := rescueSweepService(t, []ports.WorkerActiveHandoff{expiredNoteHandoff(9, domain.HandoffTriggerManual)})
	rescuer := &fakeExpiredHandoffRescuer{rescued: true}
	svc.SetExpiredHandoffRescuer(rescuer)

	n, _, err := svc.sweepHandoffs(context.Background(), time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("sweepHandoffs: %v", err)
	}
	if n != 1 {
		t.Fatalf("sweep counted %d handoffs, want 1 rescued", n)
	}
	if len(rescuer.calls) != 1 || rescuer.calls[0] != 9 {
		t.Fatalf("expected rescue attempt on handoff 9, got %v", rescuer.calls)
	}
	if len(repo.abandon) != 0 {
		t.Fatalf("rescued handoff must not be abandoned, got %v", repo.abandon)
	}
}

func TestSweepHandoffs_AutoAndHibernateStillAbandoned(t *testing.T) {
	svc, repo := rescueSweepService(t, []ports.WorkerActiveHandoff{
		expiredNoteHandoff(1, domain.HandoffTriggerAuto),
		expiredNoteHandoff(2, domain.HandoffTriggerHibernate),
	})
	rescuer := &fakeExpiredHandoffRescuer{rescued: true}
	svc.SetExpiredHandoffRescuer(rescuer)

	n, _, err := svc.sweepHandoffs(context.Background(), time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("sweepHandoffs: %v", err)
	}
	if n != 2 {
		t.Fatalf("sweep counted %d handoffs, want 2 abandoned", n)
	}
	if len(rescuer.calls) != 0 {
		t.Fatalf("non-manual handoffs must never reach the rescuer, got %v", rescuer.calls)
	}
	if len(repo.abandon) != 2 || repo.abandon[0] != 1 || repo.abandon[1] != 2 {
		t.Fatalf("expected handoffs 1 and 2 abandoned, got %v", repo.abandon)
	}
}

func TestSweepHandoffs_RescueFailureFallsBackToAbandon(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	// A failing rescuer still abandons the expired manual handoff.
	svc, repo := rescueSweepService(t, []ports.WorkerActiveHandoff{expiredNoteHandoff(9, domain.HandoffTriggerManual)})
	svc.SetExpiredHandoffRescuer(&fakeExpiredHandoffRescuer{err: errors.New("rescue boom")})
	n, _, err := svc.sweepHandoffs(context.Background(), now)
	if err != nil {
		t.Fatalf("sweepHandoffs with failing rescuer: %v", err)
	}
	if n != 1 || len(repo.abandon) != 1 || repo.abandon[0] != 9 {
		t.Fatalf("expected fallback abandon of handoff 9: n=%d abandon=%v", n, repo.abandon)
	}

	// A rescuer that declines (rescued=false, no error) lost a race with a
	// concurrent deposit: the handoff must be left alone, not abandoned.
	svc2, repo2 := rescueSweepService(t, []ports.WorkerActiveHandoff{expiredNoteHandoff(8, domain.HandoffTriggerManual)})
	svc2.SetExpiredHandoffRescuer(&fakeExpiredHandoffRescuer{})
	n, _, err = svc2.sweepHandoffs(context.Background(), now)
	if err != nil {
		t.Fatalf("sweepHandoffs with declining rescuer: %v", err)
	}
	if n != 0 || len(repo2.abandon) != 0 {
		t.Fatalf("declined rescue must not abandon: n=%d abandon=%v", n, repo2.abandon)
	}

	// No rescuer wired at all: abandon as before.
	svc3, repo3 := rescueSweepService(t, []ports.WorkerActiveHandoff{expiredNoteHandoff(7, domain.HandoffTriggerManual)})
	n, _, err = svc3.sweepHandoffs(context.Background(), now)
	if err != nil {
		t.Fatalf("sweepHandoffs without rescuer: %v", err)
	}
	if n != 1 || len(repo3.abandon) != 1 || repo3.abandon[0] != 7 {
		t.Fatalf("expected abandon of handoff 7: n=%d abandon=%v", n, repo3.abandon)
	}
}
