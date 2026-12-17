package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type fakeStuckWorkerRepo struct {
	ports.WorkerRepository
	sessions []ports.WorkerActiveSession
}

func (r *fakeStuckWorkerRepo) CountLaterThreadLaunches(context.Context, int64, int64, string, time.Time, int64) (int, error) {
	return 0, nil
}

func (f *fakeStuckWorkerRepo) ListOpenSessionsForStuckCheck(_ context.Context) ([]ports.WorkerActiveSession, error) {
	return f.sessions, nil
}

type fakeStuckEphemeral struct {
	ports.EphemeralStore
	presences map[int64]ports.SessionPresence
}

func (f *fakeStuckEphemeral) GetPresences(_ context.Context, _ []int64) (map[int64]ports.SessionPresence, error) {
	return f.presences, nil
}

type fakeStuckIncidentRepo struct {
	mu       sync.Mutex
	inserted []domain.ConnectorIncident
	counts   []domain.SessionIncidentCount
}

func (f *fakeStuckIncidentRepo) InsertIncidents(_ context.Context, incs []domain.ConnectorIncident) ([]domain.ConnectorIncident, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range incs {
		incs[i].ID = int64(len(f.inserted) + 1)
		f.inserted = append(f.inserted, incs[i])
	}
	return incs, nil
}

func (f *fakeStuckIncidentRepo) InsertIncidentIfAbsentForSession(_ context.Context, inc domain.ConnectorIncident) (*domain.ConnectorIncident, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.inserted {
		if existing.SessionCode == inc.SessionCode && existing.Kind == inc.Kind {
			return nil, false, nil
		}
	}
	inc.ID = int64(len(f.inserted) + 1)
	f.inserted = append(f.inserted, inc)
	saved := inc
	return &saved, true, nil
}

func (f *fakeStuckIncidentRepo) ListIncidents(_ context.Context, _ domain.IncidentFilter) ([]domain.ConnectorIncident, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]domain.ConnectorIncident, len(f.inserted))
	copy(cp, f.inserted)
	return cp, nil
}

func (f *fakeStuckIncidentRepo) CountRecentSessionIncidents(_ context.Context, _ time.Time, _ []string) ([]domain.SessionIncidentCount, error) {
	return f.counts, nil
}

func (f *fakeStuckIncidentRepo) HasRecentStuckAlert(_ context.Context, sessionCode, reason string, since time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inc := range f.inserted {
		if inc.SessionCode == sessionCode && inc.Kind == domain.IncidentKindSessionStuck && !inc.CreatedAt.Before(since) {
			var d map[string]any
			_ = json.Unmarshal(inc.Details, &d)
			if r, _ := d["reason"].(string); r == reason {
				return true, nil
			}
		}
	}
	return false, nil
}

type fakeStuckMetrics struct {
	mu        sync.Mutex
	stuck     map[string]int
	incidents map[string]int
}

func (f *fakeStuckMetrics) IncConnectorIncident(kind, severity string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.incidents == nil {
		f.incidents = make(map[string]int)
	}
	f.incidents[kind+":"+severity]++
}

func (f *fakeStuckMetrics) IncStuckSession(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stuck == nil {
		f.stuck = make(map[string]int)
	}
	f.stuck[reason]++
}

func TestStuckSessionDetectorBusyTimeoutRepeatedFailuresAndCooldown(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	stalledAt := now.Add(-20 * time.Minute)
	freshAt := now.Add(-5 * time.Minute)
	inTurnTrue := true
	inTurnFalse := false

	workerRepo := &fakeStuckWorkerRepo{
		sessions: []ports.WorkerActiveSession{
			{
				SessionID:   101,
				Code:        "stk01",
				AgentName:   "claude",
				AgentType:   "claude",
				MachineName: "box-a",
				Adapter:     "claude",
				StartedAt:   now.Add(-1 * time.Hour),
			},
			{
				SessionID:   102,
				Code:        "ok002",
				AgentName:   "codex",
				AgentType:   "codex",
				MachineName: "box-a",
				Adapter:     "codex",
				StartedAt:   now.Add(-1 * time.Hour),
			},
			{
				SessionID:   103,
				Code:        "idl03",
				AgentName:   "gemini",
				AgentType:   "gemini",
				MachineName: "box-a",
				Adapter:     "gemini",
				StartedAt:   now.Add(-1 * time.Hour),
			},
		},
	}
	ephemeral := &fakeStuckEphemeral{
		presences: map[int64]ports.SessionPresence{
			101: {
				SessionID:     101,
				InTurn:        &inTurnTrue,
				ActivityState: "working",
				ActivitySince: &stalledAt,
				ActivityAt:    &stalledAt,
				LastSeenAt:    stalledAt,
			},
			102: {
				SessionID:     102,
				InTurn:        &inTurnTrue,
				ActivityState: "working",
				ActivitySince: &freshAt,
				ActivityAt:    &freshAt,
				LastSeenAt:    freshAt,
			},
			103: {
				SessionID:     103,
				InTurn:        &inTurnFalse,
				ActivityState: "idle",
				ActivitySince: &stalledAt,
				ActivityAt:    &stalledAt,
				LastSeenAt:    stalledAt,
			},
		},
	}
	incRepo := &fakeStuckIncidentRepo{
		counts: []domain.SessionIncidentCount{
			{
				SessionCode:    "flp04",
				Agent:          "zcode",
				Machine:        "box-b",
				Tool:           "zcode",
				Count:          3,
				LastOccurredAt: now.Add(-1 * time.Minute),
			},
			{
				SessionCode:    "low05",
				Agent:          "zcode",
				Machine:        "box-b",
				Tool:           "zcode",
				Count:          2,
				LastOccurredAt: now.Add(-1 * time.Minute),
			},
		},
	}
	metrics := &fakeStuckMetrics{}
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	detector := NewStuckSessionDetector(workerRepo, incRepo, ephemeral, clk, logger, metrics, StuckSessionConfig{
		Threshold:        15 * time.Minute,
		FailureWindow:    10 * time.Minute,
		FailureThreshold: 3,
		Cooldown:         30 * time.Minute,
	})

	// First evaluation: expects 2 alerts (stk01 busy_timeout, flp04 repeated_failures).
	n, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if n != 2 {
		t.Fatalf("Evaluate() emitted = %d, want 2", n)
	}
	if len(incRepo.inserted) != 2 {
		t.Fatalf("inserted incidents = %d, want 2", len(incRepo.inserted))
	}
	for _, inc := range incRepo.inserted {
		if inc.Kind != domain.IncidentKindSessionStuck || inc.Severity != domain.IncidentSeverityCritical {
			t.Errorf("unexpected incident kind/severity: %+v", inc)
		}
	}
	if metrics.stuck[domain.StuckReasonBusyTimeout] != 1 {
		t.Errorf("busy_timeout counter = %d, want 1", metrics.stuck[domain.StuckReasonBusyTimeout])
	}
	if metrics.stuck[domain.StuckReasonRepeatedFailures] != 1 {
		t.Errorf("repeated_failures counter = %d, want 1", metrics.stuck[domain.StuckReasonRepeatedFailures])
	}
	logOut := logBuf.String()
	for _, want := range []string{`"session_code":"stk01"`, `"reason":"busy_timeout"`, `"session_code":"flp04"`, `"reason":"repeated_failures"`} {
		if !strings.Contains(logOut, want) {
			t.Errorf("expected %s in WARN log:\n%s", want, logOut)
		}
	}

	// The busy-timeout session is still open: its cooldown entry survives the prune.
	if len(detector.cooldowns) == 0 {
		t.Fatalf("cooldowns empty after first evaluation, want the open session entry")
	}

	// Second evaluation 10 minutes later (within 30m cooldown): must emit 0 alerts.
	clk.Advance(10 * time.Minute)
	n2, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate() #2 error = %v", err)
	}
	if n2 != 0 {
		t.Fatalf("Evaluate() #2 emitted = %d, want 0 (cooldown active)", n2)
	}

	// Third evaluation after cooldown expires (total +31 minutes): keep ok002 healthy.
	clk.Advance(21 * time.Minute)
	refreshed := clk.Now().UTC()
	p102 := ephemeral.presences[102]
	p102.ActivitySince = &refreshed
	p102.ActivityAt = &refreshed
	p102.LastSeenAt = refreshed
	ephemeral.presences[102] = p102
	n3, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate() #3 error = %v", err)
	}
	if n3 != 2 {
		t.Fatalf("Evaluate() #3 emitted = %d, want 2 (cooldown expired)", n3)
	}
}

func TestStuckSessionDetectorPrunesEndedSessionCooldowns(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	stalledAt := now.Add(-35 * time.Minute)
	inTurn := true

	workerRepo := &fakeStuckWorkerRepo{
		sessions: []ports.WorkerActiveSession{
			{
				SessionID:   301,
				Code:        "end01",
				AgentName:   "claude",
				AgentType:   "claude",
				MachineName: "box-a",
				Adapter:     "claude",
				StartedAt:   now.Add(-1 * time.Hour),
			},
		},
	}
	ephemeral := &fakeStuckEphemeral{
		presences: map[int64]ports.SessionPresence{
			301: {
				SessionID:     301,
				InTurn:        &inTurn,
				ActivityState: "working",
				ActivitySince: &stalledAt,
				ActivityAt:    &stalledAt,
				LastSeenAt:    stalledAt,
			},
		},
	}
	var logBuf bytes.Buffer
	detector := NewStuckSessionDetector(workerRepo, &fakeStuckIncidentRepo{}, ephemeral, clk, slog.New(slog.NewTextHandler(&logBuf, nil)), nil, StuckSessionConfig{})

	n, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if n != 1 {
		t.Fatalf("Evaluate() emitted = %d, want 1", n)
	}
	if len(detector.cooldowns) != 1 {
		t.Fatalf("cooldowns after alert = %d, want 1", len(detector.cooldowns))
	}

	// The session ends: its cooldown entry must not outlive it.
	workerRepo.sessions = nil
	ephemeral.presences = map[int64]ports.SessionPresence{}
	n2, err := detector.Evaluate(context.Background())
	if err != nil {
		t.Fatalf("Evaluate() after end error = %v", err)
	}
	if n2 != 0 {
		t.Fatalf("Evaluate() after end emitted = %d, want 0", n2)
	}
	if len(detector.cooldowns) != 0 {
		t.Fatalf("cooldowns after the session ended = %d, want 0 (purged)", len(detector.cooldowns))
	}
}

func TestStuckSessionDetectorDefaultThreshold30m(t *testing.T) {
	t.Parallel()

	busySince := func(now time.Time, stall time.Duration) map[int64]ports.SessionPresence {
		inTurn := true
		since := now.Add(-stall)
		return map[int64]ports.SessionPresence{
			301: {SessionID: 301, InTurn: &inTurn, ActivityState: "working", ActivitySince: &since, ActivityAt: &since, LastSeenAt: since},
		}
	}
	run := func(cfg StuckSessionConfig, stall time.Duration) int {
		now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
		workerRepo := &fakeStuckWorkerRepo{sessions: []ports.WorkerActiveSession{{
			SessionID: 301, Code: "stk01", AgentName: "claude", AgentType: "claude",
			MachineName: "box-a", Adapter: "claude", StartedAt: now.Add(-1 * time.Hour),
		}}}
		detector := NewStuckSessionDetector(workerRepo, &fakeStuckIncidentRepo{},
			&fakeStuckEphemeral{presences: busySince(now, stall)}, ports.NewFakeClock(now),
			slog.New(slog.NewTextHandler(io.Discard, nil)), nil, cfg)
		n, err := detector.Evaluate(context.Background())
		if err != nil {
			t.Fatalf("Evaluate (stall %s): %v", stall, err)
		}
		return n
	}

	// Default config: below the 30m default nothing fires, above it one alert.
	if n := run(StuckSessionConfig{}, 22*time.Minute); n != 0 {
		t.Errorf("default threshold at 22m emitted %d, want 0", n)
	}
	if n := run(StuckSessionConfig{}, 31*time.Minute); n != 1 {
		t.Errorf("default threshold at 31m emitted %d, want 1", n)
	}
	// Explicit override keeps the previous 15m behavior.
	if n := run(StuckSessionConfig{Threshold: 15 * time.Minute}, 20*time.Minute); n != 1 {
		t.Errorf("15m override at 20m emitted %d, want 1", n)
	}
}
