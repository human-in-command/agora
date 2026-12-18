package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type noAgentWorkerRepo struct {
	ports.WorkerRepository
	threads   []ports.WorkerThreadPresence
	closed    []int64
	stopped   []string
	wakeups   []domain.CancelledWakeup
	lines     []string
	events    []string
	eventData [][]byte
}

func (r *noAgentWorkerRepo) ListThreadPresenceFacts(_ context.Context, only int64) ([]ports.WorkerThreadPresence, error) {
	if only == 0 {
		return r.threads, nil
	}
	for _, t := range r.threads {
		if t.ThreadID == only {
			return []ports.WorkerThreadPresence{t}, nil
		}
	}
	return nil, nil
}

func (r *noAgentWorkerRepo) CloseThreadNoAgent(_ context.Context, id int64, _ time.Time) (bool, error) {
	r.closed = append(r.closed, id)
	return true, nil
}

func (r *noAgentWorkerRepo) StopThreadWakeups(_ context.Context, _ int64, reason string, _ time.Time) ([]domain.CancelledWakeup, error) {
	r.stopped = append(r.stopped, reason)
	return r.wakeups, nil
}

func (r *noAgentWorkerRepo) InsertSystemMessage(_ context.Context, _ int64, content, event string, data []byte, _, _ *int64, _ time.Time) (int64, bool, error) {
	r.lines = append(r.lines, content)
	r.events = append(r.events, event)
	r.eventData = append(r.eventData, data)
	return 1, true, nil
}

func TestSweepThreadsWithoutAgentClosesAndNamesCancelledWakeups(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * time.Hour)
	repo := &noAgentWorkerRepo{
		threads: []ports.WorkerThreadPresence{
			{ThreadID: 10, Facts: domain.ThreadPresenceFacts{Sessions: []domain.SessionPresence{{EndedAt: &old}}}},
			{ThreadID: 11, Facts: domain.ThreadPresenceFacts{Sessions: []domain.SessionPresence{{Live: true}}}},
			{ThreadID: 12, Facts: domain.ThreadPresenceFacts{}},
		},
		wakeups: []domain.CancelledWakeup{{Number: 2, Body: "Monday watch"}},
	}
	svc := &WorkerService{tx: stubTxManager{}, repo: repo, cfg: WorkerConfig{NoAgentCloseAfter: domain.NoAgentCloseAfter}}
	n, evs, err := svc.sweepThreadsWithoutAgent(context.Background(), now)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if n != 1 || len(repo.closed) != 1 || repo.closed[0] != 10 {
		t.Fatalf("closed = %v (n=%d), want only thread 10", repo.closed, n)
	}
	if len(evs) != 1 || evs[0].EventType != "thread.closed_no_agent" {
		t.Fatalf("events = %+v", evs)
	}
	if len(repo.stopped) != 1 || repo.stopped[0] != "thread_closed" {
		t.Fatalf("wake-ups must end with thread_closed: %v", repo.stopped)
	}
	line := repo.lines[0]
	if repo.events[0] != "closed_no_agent" || !strings.Contains(line, "1 wake-up(s) cancelled") || !strings.Contains(line, "#2") || !strings.Contains(line, "Monday watch") {
		t.Fatalf("the line must name the cancelled wake-up: %q (%s)", line, repo.events[0])
	}
	if !strings.Contains(string(repo.eventData[0]), `"number":2`) {
		t.Fatalf("event data lacks the wake-up: %s", repo.eventData[0])
	}
}
