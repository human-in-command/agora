package app

// Sleeping branch of the end-without-thread loop (#1020): a session asleep in
// a warm hibernation follows the same rule as an open one — warned at the start
// of the grace period, ended through the orchestration path once it elapses,
// with no breadcrumb and nothing asked of a host. A wake-up wins.

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type fakeWarmHibernateOrchestrator struct {
	ended   []int64
	reasons []string
	moved   bool
}

func (f *fakeWarmHibernateOrchestrator) RequestHandoff(_ context.Context, _ domain.Actor, _ int64, _ RequestHandoffInput) (domain.Handoff, error) {
	return domain.Handoff{}, nil
}

func (f *fakeWarmHibernateOrchestrator) WakeHibernatedHandoffsForThread(_ context.Context, _ int64, _ *int64) (int, error) {
	return 0, nil
}

func (f *fakeWarmHibernateOrchestrator) GetDeliverySessionStates(_ context.Context, _ []int64) (map[int64]domain.DeliverySessionState, error) {
	return nil, nil
}

func (f *fakeWarmHibernateOrchestrator) EndSleepingSession(_ context.Context, sessionID int64, reason string, _ time.Time) (bool, error) {
	f.ended = append(f.ended, sessionID)
	f.reasons = append(f.reasons, reason)
	return f.moved, nil
}

func sleepingThreadlessCandidate(sessionID int64, startedAt time.Time, originThreadID int64) ports.WorkerThreadlessSession {
	return ports.WorkerThreadlessSession{
		SessionID:            sessionID,
		AgentID:              31,
		AgentName:            "worker-a",
		MachineID:            8,
		MachineName:          "node-1",
		Code:                 "w401",
		Adapter:              "claude-code",
		AgentType:            "claude-code",
		SessionKey:           "sk-401",
		StartedAt:            startedAt,
		LaunchOriginThreadID: &originThreadID,
		Sleeping:             true,
	}
}

func TestRunEndWithoutThreadTick_SleepingCandidateWarnsWithoutBreadcrumb(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clk := &stubClock{now: t0}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &stubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			sleepingThreadlessCandidate(401, t0.Add(-2*time.Hour), 90),
		},
		activeThreadSessionID: map[int64]bool{},
		endPromptAt:           map[int64]*time.Time{},
	}
	svc := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	svc.SetWarmHibernateOrchestrator(&fakeWarmHibernateOrchestrator{})

	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("warn tick: n=%d err=%v", n, err)
	}
	if repo.endPromptAt[401] == nil || !repo.endPromptAt[401].Equal(t0) {
		t.Fatalf("expected end_prompt_at=%v, got %v", t0, repo.endPromptAt[401])
	}
	if len(repo.sysMessages) != 1 {
		t.Fatalf("expected 1 end_warned message, got %d", len(repo.sysMessages))
	}
	if len(repo.breadcrumbs) != 0 {
		t.Fatalf("a sleeping session must not receive a breadcrumb, got %v", repo.breadcrumbs)
	}

	// Inside the grace period: nothing happens.
	clk.now = t0.Add(10 * time.Minute)
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("mid-grace tick: n=%d err=%v", n, err)
	}
	if len(repo.sysMessages) != 1 {
		t.Fatalf("expected no duplicate warning, got %d", len(repo.sysMessages))
	}
}

func TestRunEndWithoutThreadTick_SleepingCandidateEndedAfterGrace(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clk := &stubClock{now: t0}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &stubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			sleepingThreadlessCandidate(401, t0.Add(-2*time.Hour), 90),
		},
		activeThreadSessionID: map[int64]bool{},
		endPromptAt:           map[int64]*time.Time{401: ptrTo(t0)},
	}
	orch := &fakeWarmHibernateOrchestrator{moved: true}
	svc := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	svc.SetWarmHibernateOrchestrator(orch)

	clk.now = t0.Add(31 * time.Minute)
	eventsBefore := len(bus.events)
	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 1 {
		t.Fatalf("grace-elapsed tick: n=%d err=%v", n, err)
	}
	if len(orch.ended) != 1 || orch.ended[0] != 401 {
		t.Fatalf("expected the sleeping session to be ended once, got %v", orch.ended)
	}
	if len(orch.reasons) != 1 || orch.reasons[0] != "no open thread left" {
		t.Fatalf("expected reason %q, got %q", "no open thread left", orch.reasons)
	}
	// Nothing goes to a host: no terminate action is queued, no event is published.
	if len(repo.actions) != 0 {
		t.Fatalf("a sleeping session must not queue a host terminate action, got %d", len(repo.actions))
	}
	if len(bus.events) != eventsBefore {
		t.Fatalf("a sleeping session must not publish machine events, got %d more", len(bus.events)-eventsBefore)
	}
}

func TestRunEndWithoutThreadTick_SleepingWakeUpWins(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clk := &stubClock{now: t0.Add(31 * time.Minute)}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &stubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			sleepingThreadlessCandidate(401, t0.Add(-2*time.Hour), 90),
		},
		activeThreadSessionID: map[int64]bool{},
		endPromptAt:           map[int64]*time.Time{401: ptrTo(t0)},
	}
	orch := &fakeWarmHibernateOrchestrator{moved: false}
	svc := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})
	svc.SetWarmHibernateOrchestrator(orch)

	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("wake-up-wins tick: n=%d err=%v", n, err)
	}
	if len(orch.ended) != 1 {
		t.Fatalf("expected the end to be attempted once, got %v", orch.ended)
	}
	if len(repo.actions) != 0 || len(bus.events) != 0 {
		t.Fatalf("a wake-up that won must leave no action and no event, actions=%d events=%d", len(repo.actions), len(bus.events))
	}
}

func TestRunEndWithoutThreadTick_SleepingWithoutOrchestratorIsSkipped(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clk := &stubClock{now: t0.Add(31 * time.Minute)}
	bus := &recordingEventBus{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &stubWorkerRepo{
		threadless: []ports.WorkerThreadlessSession{
			sleepingThreadlessCandidate(401, t0.Add(-2*time.Hour), 90),
		},
		activeThreadSessionID: map[int64]bool{},
		endPromptAt:           map[int64]*time.Time{401: ptrTo(t0)},
	}
	svc := NewWorkerService(stubTxManager{}, repo, bus, nil, clk, logger, WorkerConfig{})

	if n, err := svc.RunEndWithoutThreadTick(ctx); err != nil || n != 0 {
		t.Fatalf("no-orchestrator tick: n=%d err=%v", n, err)
	}
	if len(repo.actions) != 0 {
		t.Fatalf("expected no terminate action without an orchestrator, got %d", len(repo.actions))
	}
}

func ptrTo[T any](v T) *T { return &v }
