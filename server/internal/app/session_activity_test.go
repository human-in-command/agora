package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type sessionActivityStubRepo struct {
	ports.SessionRepository
	sessions      []ports.ActivitySessionRow
	sessionsErr   error
	lastMsgs      map[int64]time.Time
	lastMsgsErr   error
	hourSums      map[int64]ports.ActivityHourSummary
	hourSumsErr   error
	historyRows   []ports.ActivityMinuteRow
	historyErr    error
	lastMsgCalled bool
	hourCalled    bool
}

func (r *sessionActivityStubRepo) ListVisibleActivitySessions(context.Context, bool, int64, string) ([]ports.ActivitySessionRow, error) {
	if r.sessionsErr != nil {
		return nil, r.sessionsErr
	}
	return r.sessions, nil
}

func (r *sessionActivityStubRepo) ListSessionLastMessages(context.Context, []int64, bool, int64) (map[int64]time.Time, error) {
	r.lastMsgCalled = true
	if r.lastMsgsErr != nil {
		return nil, r.lastMsgsErr
	}
	return r.lastMsgs, nil
}

func (r *sessionActivityStubRepo) SumSessionActivityMinutesSince(context.Context, []int64, time.Time) (map[int64]ports.ActivityHourSummary, error) {
	r.hourCalled = true
	if r.hourSumsErr != nil {
		return nil, r.hourSumsErr
	}
	return r.hourSums, nil
}

func (r *sessionActivityStubRepo) ListActivityHistoryMinutes(context.Context, time.Time, time.Time, int64, string) ([]ports.ActivityMinuteRow, error) {
	if r.historyErr != nil {
		return nil, r.historyErr
	}
	return r.historyRows, nil
}

func TestGetActivitySnapshotWithAndWithoutSessions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 30, 15, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7}

	emptyRepo := &sessionActivityStubRepo{}
	svcEmpty := NewSessionService(nil, emptyRepo, nil, nil, "test")
	snapEmpty, err := svcEmpty.GetActivitySnapshot(context.Background(), actor, "", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snapEmpty.Sessions) != 0 || len(snapEmpty.SessionIDs) != 0 {
		t.Fatalf("expected empty snapshot, got %+v", snapEmpty)
	}
	if emptyRepo.lastMsgCalled || emptyRepo.hourCalled {
		t.Fatalf("expected secondary queries to be skipped when no sessions")
	}

	msgTime := now.Add(-5 * time.Minute)
	repo := &sessionActivityStubRepo{
		sessions: []ports.ActivitySessionRow{
			{SessionID: 11, Code: "aaaaa", MachineName: "workstation", OwnerUserID: 7, AgentName: "alice"},
			{SessionID: 22, Code: "bbbbb", MachineName: "laptop", OwnerUserID: 8, AgentName: "bob"},
		},
		lastMsgs: map[int64]time.Time{11: msgTime},
		hourSums: map[int64]ports.ActivityHourSummary{11: {WorkingSeconds: 120, Requests: 3}},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")
	snap, err := svc.GetActivitySnapshot(context.Background(), actor, "", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.SessionIDs) != 2 || snap.SessionIDs[0] != 11 || snap.SessionIDs[1] != 22 {
		t.Fatalf("unexpected session IDs: %v", snap.SessionIDs)
	}
	if !snap.LastMessages[11].Equal(msgTime) || snap.LastHourBySID[11].WorkingSeconds != 120 {
		t.Fatalf("unexpected secondary data: %+v", snap)
	}
}

func TestGetActivitySnapshotBestEffortSecondaryReads(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7}
	repo := &sessionActivityStubRepo{
		sessions:    []ports.ActivitySessionRow{{SessionID: 11, Code: "aaaaa", AgentName: "alice"}},
		lastMsgsErr: errors.New("messages unavailable"),
		hourSumsErr: errors.New("activity unavailable"),
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetActivitySnapshot(context.Background(), actor, "", now)
	if err != nil {
		t.Fatalf("expected best-effort secondary reads, got error: %v", err)
	}
	if len(snap.Sessions) != 1 || len(snap.LastMessages) != 0 || len(snap.LastHourBySID) != 0 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestGetActivityHistoryAggregatesBucketsAndFiltersWindow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 30, 20, 0, time.UTC)
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7}

	repo := &sessionActivityStubRepo{
		historyRows: []ports.ActivityMinuteRow{
			{SessionID: 20, Minute: base.Add(-1 * time.Minute), WorkingSeconds: 99, Code: "old", AgentName: "alice", MachineName: "m1"},
			{SessionID: 20, Minute: now, WorkingSeconds: 99, Code: "future", AgentName: "alice", MachineName: "m1"},
			{SessionID: 20, Minute: base.Add(11 * time.Minute), WorkingSeconds: 30, InputTokens: 100, Requests: 1, Code: "s20", AgentName: "alice", AgentType: "claude", MachineName: "m1"},
			{SessionID: 20, Minute: base.Add(12 * time.Minute), WorkingSeconds: 45, InputTokens: 50, Requests: 2, Code: "s20", AgentName: "alice", AgentType: "claude", MachineName: "m1"},
			{SessionID: 20, Minute: base.Add(2 * time.Minute), WorkingSeconds: 15, OutputTokens: 40, Requests: 1, Code: "s20", AgentName: "alice", AgentType: "claude", MachineName: "m1"},
			{SessionID: 10, Minute: base.Add(6 * time.Minute), WorkingSeconds: 20, Code: "s10", AgentName: "bob", AgentType: "codex", MachineName: "m2", Ended: true},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	sessions, gotStart, err := svc.GetActivityHistory(context.Background(), actor, "", 30, 5, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !gotStart.Equal(base) {
		t.Fatalf("want baseStart %v, got %v", base, gotStart)
	}
	if len(sessions) != 2 || sessions[0].ID != 20 || sessions[1].ID != 10 {
		t.Fatalf("unexpected deterministic order: %+v", sessions)
	}
	if len(sessions[0].Slices) != 2 {
		t.Fatalf("want 2 buckets for session 20, got %+v", sessions[0].Slices)
	}
	if sessions[0].Slices[0].Index != 0 || sessions[0].Slices[0].WorkingSeconds != 15 {
		t.Fatalf("unexpected first bucket: %+v", sessions[0].Slices[0])
	}
	if sessions[0].Slices[1].Index != 2 || sessions[0].Slices[1].WorkingSeconds != 75 || sessions[0].Slices[1].InputTokens != 150 || sessions[0].Slices[1].Requests != 3 {
		t.Fatalf("unexpected aggregated bucket: %+v", sessions[0].Slices[1])
	}
	if !sessions[1].Ended || len(sessions[1].Slices) != 1 || sessions[1].Slices[0].Index != 1 {
		t.Fatalf("unexpected second session: %+v", sessions[1])
	}
}

func TestGetActivityHistoryPropagatesError(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	svc := NewSessionService(nil, &sessionActivityStubRepo{historyErr: errors.New("db down")}, nil, nil, "test")

	_, _, err := svc.GetActivityHistory(context.Background(), domain.Actor{Kind: domain.ActorOperator, UserID: 1}, "", 30, 5, now)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}
