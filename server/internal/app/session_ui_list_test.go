package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type sessionUIListStubRepo struct {
	ports.SessionRepository
	sessions        []ports.UISessionListRow
	sessionsErr     error
	parts           []ports.AgentThreadParticipationRow
	partsErr        error
	lastMsgs        map[int64]time.Time
	lastMsgsErr     error
	openActions     []ports.SessionOpenActionRow
	openActionsErr  error
	takeovers       []ports.SessionTakeoverRow
	takeoversErr    error
	spawnedIDs      map[int64]bool
	spawnedIDsErr   error
	secondaryCalled bool
}

var _ ports.SessionUIListRepository = (*sessionUIListStubRepo)(nil)

func (r *sessionUIListStubRepo) ListUISessions(context.Context, int64) ([]ports.UISessionListRow, error) {
	if r.sessionsErr != nil {
		return nil, r.sessionsErr
	}
	return r.sessions, nil
}

func (r *sessionUIListStubRepo) ListAgentThreadParticipations(context.Context, []int64) ([]ports.AgentThreadParticipationRow, error) {
	r.secondaryCalled = true
	if r.partsErr != nil {
		return nil, r.partsErr
	}
	return r.parts, nil
}

func (r *sessionUIListStubRepo) ListUISessionLastMessages(context.Context, []int64) (map[int64]time.Time, error) {
	r.secondaryCalled = true
	if r.lastMsgsErr != nil {
		return nil, r.lastMsgsErr
	}
	return r.lastMsgs, nil
}

func (r *sessionUIListStubRepo) ListOpenSessionActions(context.Context, []int64) ([]ports.SessionOpenActionRow, error) {
	r.secondaryCalled = true
	if r.openActionsErr != nil {
		return nil, r.openActionsErr
	}
	return r.openActions, nil
}

func (r *sessionUIListStubRepo) ListSessionTakeoverSources(context.Context, []int64) ([]ports.SessionTakeoverRow, error) {
	r.secondaryCalled = true
	if r.takeoversErr != nil {
		return nil, r.takeoversErr
	}
	return r.takeovers, nil
}

func (r *sessionUIListStubRepo) ListSpawnedSessionIDs(context.Context, []int64) (map[int64]bool, error) {
	r.secondaryCalled = true
	if r.spawnedIDsErr != nil {
		return nil, r.spawnedIDsErr
	}
	return r.spawnedIDs, nil
}

func TestGetUISessionsSnapshotEmptySkipsSecondaryReads(t *testing.T) {
	t.Parallel()
	repo := &sessionUIListStubRepo{}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetUISessionsSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Sessions) != 0 || repo.secondaryCalled {
		t.Fatalf("expected empty sessions and no secondary reads, got len=%d secondary=%v", len(snap.Sessions), repo.secondaryCalled)
	}
}

func TestGetUISessionsSnapshotErrorPropagates(t *testing.T) {
	t.Parallel()
	repo := &sessionUIListStubRepo{sessionsErr: errors.New("db down")}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	if _, err := svc.GetUISessionsSnapshot(context.Background(), 1); err == nil {
		t.Fatal("expected error when ListUISessions fails")
	}
	if repo.secondaryCalled {
		t.Fatal("expected secondary reads to be skipped on ListUISessions error")
	}
}

func TestGetUISessionsSnapshotFullAggregation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	repo := &sessionUIListStubRepo{
		sessions: []ports.UISessionListRow{
			{ID: 11, AgentID: 1, MachineID: 10, Code: "s11", Agent: "alice", StartedAt: now, LastSeenAt: now},
			{ID: 12, AgentID: 1, MachineID: 10, Code: "s12", Agent: "alice", StartedAt: now, LastSeenAt: now},
			{ID: 13, AgentID: 2, MachineID: 20, Code: "s13", Agent: "bob", StartedAt: now, LastSeenAt: now},
		},
		parts: []ports.AgentThreadParticipationRow{
			{AgentID: 1, ThreadID: 42, Subject: "Topic A", State: "open"},
			{AgentID: 2, ThreadID: 50, Subject: "Topic B", State: "closed"},
		},
		lastMsgs: map[int64]time.Time{11: now.Add(time.Minute)},
		openActions: []ports.SessionOpenActionRow{
			{TargetSessionID: 11, ID: 101, Type: "compact", State: "queued", RequestedAt: now},
			{TargetSessionID: 11, ID: 100, Type: "compact", State: "running", RequestedAt: now},
			{TargetSessionID: 11, ID: 102, Type: "terminer", State: "queued", RequestedAt: now},
			{TargetSessionID: 11, ID: 103, Type: domain.ActionTypeSessionEffortSet, State: "queued", Parameters: []byte(`{"reasoning":"high"}`), RequestedAt: now},
			{TargetSessionID: 12, ID: 104, Type: "effort", State: "queued", Parameters: []byte(`{"effort":"medium"}`), RequestedAt: now},
		},
		takeovers: []ports.SessionTakeoverRow{
			{SuccessorSessionID: 12, PrevID: 11, PrevCode: "s11", PrevName: "Lead"},
			{SuccessorSessionID: 12, PrevID: 9, PrevCode: "s9", PrevName: "Older"},
		},
		spawnedIDs: map[int64]bool{13: true},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetUISessionsSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.SessionIDs) != 3 || len(snap.MachineIDs) != 2 {
		t.Fatalf("unexpected IDs: sessions=%v machines=%v", snap.SessionIDs, snap.MachineIDs)
	}
	if len(snap.PartsByAgent[1]) != 1 || len(snap.PartsByAgent[2]) != 1 {
		t.Fatalf("unexpected PartsByAgent: %+v", snap.PartsByAgent)
	}
	if snap.CompactionBySess[11].ID != 101 || snap.RequestedEndBySess[11].ID != 102 {
		t.Fatalf("unexpected compact/end actions: compact=%+v end=%+v", snap.CompactionBySess[11], snap.RequestedEndBySess[11])
	}
	if snap.RequestedEffortBySess[11].Level != "high" || snap.RequestedEffortBySess[12].Level != "medium" {
		t.Fatalf("unexpected effort actions: s11=%+v s12=%+v", snap.RequestedEffortBySess[11], snap.RequestedEffortBySess[12])
	}
	if snap.TakeoverOfBySess[12].ID != 11 || snap.TakeoverOfBySess[12].Name != "Lead" {
		t.Fatalf("unexpected takeover: %+v", snap.TakeoverOfBySess[12])
	}
	if !snap.SpawnedByAgora[12] || !snap.SpawnedByAgora[13] || snap.SpawnedByAgora[11] {
		t.Fatalf("unexpected SpawnedByAgora: %+v", snap.SpawnedByAgora)
	}
}

func TestGetUISessionsSnapshotBestEffortSecondaryErrors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	repo := &sessionUIListStubRepo{
		sessions:       []ports.UISessionListRow{{ID: 11, AgentID: 1, MachineID: 10, Code: "s11", StartedAt: now, LastSeenAt: now}},
		partsErr:       errors.New("parts failed"),
		lastMsgsErr:    errors.New("msgs failed"),
		openActionsErr: errors.New("actions failed"),
		takeoversErr:   errors.New("takeovers failed"),
		spawnedIDsErr:  errors.New("spawned failed"),
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetUISessionsSnapshot(context.Background(), 1)
	if err != nil {
		t.Fatalf("expected nil error on secondary failures, got %v", err)
	}
	if len(snap.Sessions) != 1 || len(snap.MachineIDs) != 1 {
		t.Fatalf("expected primary session preserved, got %+v", snap)
	}
	if len(snap.PartsByAgent) != 0 || len(snap.LastMsgBySession) != 0 || len(snap.SpawnedByAgora) != 0 {
		t.Fatal("expected empty secondary maps on secondary errors")
	}
}
