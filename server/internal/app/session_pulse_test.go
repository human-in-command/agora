package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/ports"
)

type sessionPulseStubRepo struct {
	ports.SessionRepository
	agents          []ports.PulseAgentRow
	agentsErr       error
	threadPairs     []ports.PulseAgentThreadPair
	threadPairsErr  error
	endedPairs      []ports.PulseAgentSessionPair
	endedPairsErr   error
	openSessions    []ports.PulseOpenSessionRow
	openSessionsErr error

	threadsCalled bool
	endedCalled   bool
	openCalled    bool
}

var _ ports.SessionPulseRepository = (*sessionPulseStubRepo)(nil)

func (r *sessionPulseStubRepo) ListPulseAgents(context.Context, bool, int64) ([]ports.PulseAgentRow, error) {
	if r.agentsErr != nil {
		return nil, r.agentsErr
	}
	return r.agents, nil
}

func (r *sessionPulseStubRepo) ListPulseAgentThreadPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentThreadPair, error) {
	r.threadsCalled = true
	if r.threadPairsErr != nil {
		return nil, r.threadPairsErr
	}
	return r.threadPairs, nil
}

func (r *sessionPulseStubRepo) ListPulseEndedSessionPairs(context.Context, []int64, bool, int64) ([]ports.PulseAgentSessionPair, error) {
	r.endedCalled = true
	if r.endedPairsErr != nil {
		return nil, r.endedPairsErr
	}
	return r.endedPairs, nil
}

func (r *sessionPulseStubRepo) ListPulseOpenSessions(context.Context, []int64, bool, int64) ([]ports.PulseOpenSessionRow, error) {
	r.openCalled = true
	if r.openSessionsErr != nil {
		return nil, r.openSessionsErr
	}
	return r.openSessions, nil
}

func TestGetPulseSnapshotEmptyAgentsSkipsSecondaryReads(t *testing.T) {
	t.Parallel()
	repo := &sessionPulseStubRepo{}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetPulseSnapshot(context.Background(), false, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Agents) != 0 {
		t.Fatalf("expected 0 agents, got %d", len(snap.Agents))
	}
	if repo.threadsCalled || repo.endedCalled || repo.openCalled {
		t.Fatalf("expected secondary queries to be skipped, got threads=%v ended=%v open=%v",
			repo.threadsCalled, repo.endedCalled, repo.openCalled)
	}
}

func TestGetPulseSnapshotAgentsErrorPropagates(t *testing.T) {
	t.Parallel()
	repo := &sessionPulseStubRepo{agentsErr: errors.New("db down")}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	if _, err := svc.GetPulseSnapshot(context.Background(), false, 1); err == nil {
		t.Fatal("expected error when ListPulseAgents fails")
	}
	if repo.threadsCalled || repo.endedCalled || repo.openCalled {
		t.Fatal("expected secondary queries not to run on ListPulseAgents failure")
	}
}

func TestGetPulseSnapshotAggregatesAndDeduplicates(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	repo := &sessionPulseStubRepo{
		agents: []ports.PulseAgentRow{
			{ID: 1, MachineID: 10, OwnerUserID: 1, Name: "alice", Machine: "host-a", Handle: "alice@host-a", CreatedAt: now, LastSeenAt: now},
			{ID: 2, MachineID: 10, OwnerUserID: 1, Name: "bob", Machine: "host-a", Handle: "bob@host-a", CreatedAt: now, LastSeenAt: now},
			{ID: 3, MachineID: 0, OwnerUserID: 2, Name: "carol", Machine: "host-b", Handle: "carol@host-b", CreatedAt: now, LastSeenAt: now},
		},
		threadPairs: []ports.PulseAgentThreadPair{
			{AgentID: 1, ThreadID: 42},
			{AgentID: 2, ThreadID: 50},
		},
		endedPairs: []ports.PulseAgentSessionPair{
			{AgentID: 1, SessionID: 11},
		},
		openSessions: []ports.PulseOpenSessionRow{
			{AgentID: 1, SessionID: 21, Code: "s21", StartedAt: now, LastSeenAt: now},
			{AgentID: 1, SessionID: 22, Code: "s22", StartedAt: now, LastSeenAt: now},
			{AgentID: 2, SessionID: 23, Code: "s23", StartedAt: now, LastSeenAt: now},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetPulseSnapshot(context.Background(), true, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.MachineIDs) != 1 || snap.MachineIDs[0] != 10 {
		t.Fatalf("expected deduplicated MachineIDs [10], got %v", snap.MachineIDs)
	}
	if len(snap.ThreadIDs) != 2 || snap.ThreadIDs[0] != 42 || snap.ThreadIDs[1] != 50 {
		t.Fatalf("unexpected ThreadIDs: %v", snap.ThreadIDs)
	}
	if len(snap.EndedSessionIDs) != 1 || snap.EndedSessionIDs[0] != 11 {
		t.Fatalf("unexpected EndedSessionIDs: %v", snap.EndedSessionIDs)
	}
	if len(snap.OpenSessionsByAgent[1]) != 2 || len(snap.OpenSessionsByAgent[2]) != 1 {
		t.Fatalf("unexpected OpenSessionsByAgent grouping: %+v", snap.OpenSessionsByAgent)
	}
	if len(snap.AllOpenSessionIDs) != 3 {
		t.Fatalf("expected 3 AllOpenSessionIDs, got %v", snap.AllOpenSessionIDs)
	}
}

func TestGetPulseSnapshotBestEffortSecondaryReads(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	repo := &sessionPulseStubRepo{
		agents: []ports.PulseAgentRow{
			{ID: 1, MachineID: 10, OwnerUserID: 1, Name: "alice", Machine: "host-a", Handle: "alice@host-a", CreatedAt: now, LastSeenAt: now},
		},
		threadPairsErr:  errors.New("threads failed"),
		endedPairsErr:   errors.New("ended failed"),
		openSessionsErr: errors.New("open failed"),
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetPulseSnapshot(context.Background(), false, 1)
	if err != nil {
		t.Fatalf("expected best-effort nil error, got %v", err)
	}
	if len(snap.Agents) != 1 || len(snap.MachineIDs) != 1 {
		t.Fatalf("expected agent and machine preserved, got agents=%d machines=%d", len(snap.Agents), len(snap.MachineIDs))
	}
	if len(snap.ThreadPairs) != 0 || len(snap.EndedPairs) != 0 || len(snap.AllOpenSessionIDs) != 0 {
		t.Fatal("expected empty secondary slices on secondary errors")
	}
}
