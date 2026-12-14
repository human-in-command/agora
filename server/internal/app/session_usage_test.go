package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type sessionUsageStubRepo struct {
	ports.SessionRepository
	repoColors      map[string]int
	repoColorsErr   error
	sessions        []ports.UsageSessionRow
	sessionsErr     error
	spawnActions    []ports.SessionSpawnActionRow
	spawnActionsErr error
	threadSubjects  map[int64]string
	subjectsErr     error
	oldestMinute    *time.Time
	oldestErr       error
	samples         map[int64][]domain.UsageMinuteSample
	samplesErr      error

	spawnCalled   bool
	threadsCalled bool
	samplesCalled bool
}

func (r *sessionUsageStubRepo) ListOwnerRepoColors(context.Context, int64) (map[string]int, error) {
	if r.repoColorsErr != nil {
		return nil, r.repoColorsErr
	}
	return r.repoColors, nil
}

func (r *sessionUsageStubRepo) ListUsageSessions(context.Context, int64, time.Time) ([]ports.UsageSessionRow, error) {
	if r.sessionsErr != nil {
		return nil, r.sessionsErr
	}
	return r.sessions, nil
}

func (r *sessionUsageStubRepo) ListSessionSpawnActions(context.Context, []int64) ([]ports.SessionSpawnActionRow, error) {
	r.spawnCalled = true
	if r.spawnActionsErr != nil {
		return nil, r.spawnActionsErr
	}
	return r.spawnActions, nil
}

func (r *sessionUsageStubRepo) ListThreadSubjectsByIDs(context.Context, []int64) (map[int64]string, error) {
	r.threadsCalled = true
	if r.subjectsErr != nil {
		return nil, r.subjectsErr
	}
	return r.threadSubjects, nil
}

func (r *sessionUsageStubRepo) GetOldestActivityMinute(context.Context) (*time.Time, error) {
	if r.oldestErr != nil {
		return nil, r.oldestErr
	}
	return r.oldestMinute, nil
}

func (r *sessionUsageStubRepo) ListUsageMinuteSamples(context.Context, []int64, time.Time, float64, int64) (map[int64][]domain.UsageMinuteSample, error) {
	r.samplesCalled = true
	if r.samplesErr != nil {
		return nil, r.samplesErr
	}
	return r.samples, nil
}

func TestGetUIUsageSnapshotEmptySessionsSkipsSecondaryReads(t *testing.T) {
	t.Parallel()
	oldest := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	repo := &sessionUsageStubRepo{oldestMinute: &oldest}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	since := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	win := domain.ParseUsageWindow("24h")
	snap, err := svc.GetUIUsageSnapshot(context.Background(), 7, since, win)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snap.Sessions) != 0 || len(snap.SessionIDs) != 0 {
		t.Fatalf("expected empty sessions, got %+v", snap)
	}
	if repo.spawnCalled || repo.threadsCalled || repo.samplesCalled {
		t.Fatalf("expected spawn, thread, and sample queries to be skipped when no sessions")
	}
	if snap.MeasuredSince == nil || !snap.MeasuredSince.Equal(oldest) {
		t.Fatalf("expected MeasuredSince=%v, got %v", oldest, snap.MeasuredSince)
	}
}

func TestGetUIUsageSnapshotParsesSpawnActionsAndLoadsSubjects(t *testing.T) {
	t.Parallel()
	tid := int64(42)
	oldest := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	repo := &sessionUsageStubRepo{
		repoColors: map[string]int{"agora": 2},
		sessions: []ports.UsageSessionRow{
			{ID: 101, Agent: "alice", Machine: "workstation", Repo: "agora"},
			{ID: 102, Agent: "bob", Machine: "laptop", Repo: "agora"},
		},
		spawnActions: []ports.SessionSpawnActionRow{
			{ResultRaw: []byte(`{"session_id":101}`), RequesterHandle: "alice@workstation", OriginThreadID: &tid, ParametersRaw: []byte(`{"level":"high"}`)},
			{ResultRaw: []byte(`{"session_id":102}`), RequesterHandle: ""},
			{ResultRaw: []byte(`{"session_id":0}`), RequesterHandle: "ignored@host"},
		},
		threadSubjects: map[int64]string{42: "Usage extraction"},
		oldestMinute:   &oldest,
		samples: map[int64][]domain.UsageMinuteSample{
			101: {{Bar: 1, Input: 100, Output: 50, Requests: 2}},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	since := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	snap, err := svc.GetUIUsageSnapshot(context.Background(), 7, since, domain.ParseUsageWindow("24h"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap.RepoSlots["agora"] != 2 {
		t.Fatalf("expected repo slot 2, got %v", snap.RepoSlots)
	}
	if len(snap.Launches) != 2 {
		t.Fatalf("expected 2 launches, got %d", len(snap.Launches))
	}
	if snap.Launches[101].Launcher != "alice" || snap.Launches[101].ThreadID == nil || *snap.Launches[101].ThreadID != 42 {
		t.Fatalf("unexpected launch 101: %+v", snap.Launches[101])
	}
	if snap.Launches[102].Launcher != "?" {
		t.Fatalf("expected fallback launcher '?', got %q", snap.Launches[102].Launcher)
	}
	if snap.ThreadSubjects[42] != "Usage extraction" {
		t.Fatalf("unexpected thread subjects: %v", snap.ThreadSubjects)
	}
	if len(snap.Samples[101]) != 1 {
		t.Fatalf("expected 1 sample for session 101, got %v", snap.Samples)
	}
}

func TestGetUIUsageSnapshotBestEffortSecondaryErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("db hiccup")
	repo := &sessionUsageStubRepo{
		repoColorsErr:   boom,
		sessions:        []ports.UsageSessionRow{{ID: 11, Agent: "alice"}},
		spawnActionsErr: boom,
		subjectsErr:     boom,
		oldestErr:       boom,
		samplesErr:      boom,
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")

	snap, err := svc.GetUIUsageSnapshot(context.Background(), 7, time.Now().UTC(), domain.ParseUsageWindow("24h"))
	if err != nil {
		t.Fatalf("expected best-effort nil error, got %v", err)
	}
	if len(snap.Sessions) != 1 || snap.RepoSlots == nil || snap.Launches == nil || snap.ThreadSubjects == nil || snap.Samples == nil {
		t.Fatalf("expected initialized maps and session row, got %+v", snap)
	}
	if snap.MeasuredSince != nil {
		t.Fatalf("expected nil MeasuredSince on error, got %v", snap.MeasuredSince)
	}
}
