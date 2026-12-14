package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type stubUIOperationsRepo struct {
	ports.UIRepository
	ownedMachines map[int64]int64
	streams       map[string]ports.ReconnectStreamView
	streamOwners  map[string]int64
	sessions      map[int64]ports.CompactSessionRow
	openCompacts  map[int64]*ports.CompactActionRow
	nextActionID  int64
	lastCreated   ports.CreateReconnectStreamParams
	lastCompact   ports.CreateCompactActionParams
}

var _ ports.UIOperationsRepository = (*stubUIOperationsRepo)(nil)

func (s *stubUIOperationsRepo) ListOpenThreadPermissions(context.Context, int64, int64, time.Time) ([]ports.ThreadPermissionRow, error) {
	return nil, nil
}

func (s *stubUIOperationsRepo) ListOpenThreadSessionIDs(context.Context, int64) (map[int64]struct{}, error) {
	return map[int64]struct{}{}, nil
}

func (s *stubUIOperationsRepo) EnsureReconnectTable(context.Context) error {
	return nil
}

func (s *stubUIOperationsRepo) OwnedActiveMachineExists(_ context.Context, machineID, ownerUserID int64) (bool, error) {
	owner, ok := s.ownedMachines[machineID]
	return ok && owner == ownerUserID, nil
}

func (s *stubUIOperationsRepo) CreateReconnectStream(_ context.Context, params ports.CreateReconnectStreamParams) error {
	s.lastCreated = params
	if s.streams == nil {
		s.streams = map[string]ports.ReconnectStreamView{}
	}
	if s.streamOwners == nil {
		s.streamOwners = map[string]int64{}
	}
	s.streams[params.ID] = ports.ReconnectStreamView{
		ID:        params.ID,
		Tool:      params.Tool,
		Step:      "request",
		ExpiresAt: params.ExpiresAt,
	}
	s.streamOwners[params.ID] = params.OwnerUserID
	return nil
}

func (s *stubUIOperationsRepo) GetReconnectStream(_ context.Context, streamID string, ownerUserID int64) (ports.ReconnectStreamView, error) {
	view, ok := s.streams[streamID]
	if !ok || s.streamOwners[streamID] != ownerUserID {
		return ports.ReconnectStreamView{}, domain.ErrNotFound
	}
	return view, nil
}

func (s *stubUIOperationsRepo) GetSessionForCompact(_ context.Context, sessionID int64) (ports.CompactSessionRow, error) {
	row, ok := s.sessions[sessionID]
	if !ok {
		return ports.CompactSessionRow{}, domain.ErrNotFound
	}
	return row, nil
}

func (s *stubUIOperationsRepo) FindOpenCompactAction(_ context.Context, sessionID int64) (*ports.CompactActionRow, error) {
	return s.openCompacts[sessionID], nil
}

func (s *stubUIOperationsRepo) CreateCompactAction(_ context.Context, params ports.CreateCompactActionParams) (int64, error) {
	s.lastCompact = params
	s.nextActionID++
	return s.nextActionID, nil
}

func TestStartAndGetReconnect(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	repo := &stubUIOperationsRepo{
		ownedMachines: map[int64]int64{10: 1, 20: 2},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}

	_, err := svc.StartReconnect(context.Background(), alice, int64Ptr(20), 5, "codex")
	assertRefusalStatus(t, err, http.StatusNotFound)

	res, err := svc.StartReconnect(context.Background(), alice, int64Ptr(10), 7, " codex ")
	if err != nil {
		t.Fatalf("StartReconnect unexpected error: %v", err)
	}
	if !strings.HasPrefix(res.ID, "rc-") || res.Tool != "codex" || res.Step != "request" {
		t.Fatalf("unexpected StartReconnectResult: %+v", res)
	}
	if !res.ExpiresAt.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("expiresAt = %v, want %v", res.ExpiresAt, now.Add(15*time.Minute))
	}

	view, err := svc.GetReconnect(context.Background(), alice, res.ID)
	if err != nil {
		t.Fatalf("GetReconnect unexpected error: %v", err)
	}
	if view.ID != res.ID || view.Tool != "codex" {
		t.Fatalf("unexpected ReconnectStreamView: %+v", view)
	}

	bob := domain.Actor{Kind: domain.ActorOperator, UserID: 2, UserLogin: "bob"}
	_, err = svc.GetReconnect(context.Background(), bob, res.ID)
	assertRefusalStatus(t, err, http.StatusNotFound)
}

func TestRequestSessionCompact(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Minute)
	role := "Dev Back"
	repo := &stubUIOperationsRepo{
		sessions: map[int64]ports.CompactSessionRow{
			1: {Code: "abc12", Role: &role, AgentName: "worker", OwnerUserID: 1, ContextUsed: intPtr(150), ContextMax: intPtr(200)},
			2: {Code: "def34", AgentName: "worker", OwnerUserID: 1, EndedAt: &ended},
			3: {Code: "ghi56", AgentName: "worker", OwnerUserID: 1},
		},
		openCompacts: map[int64]*ports.CompactActionRow{
			3: {
				ID:          42,
				Type:        domain.ActionTypeSessionCompact,
				State:       "requested",
				RequestedAt: now.Add(-2 * time.Minute),
				Parameters:  []byte(`{"lane":"human","reason":"existing","human_line":"line","percentage":80}`),
			},
		},
		nextActionID: 100,
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}
	bob := domain.Actor{Kind: domain.ActorOperator, UserID: 2, UserLogin: "bob"}

	// Missing or cross-user session -> 404.
	_, err := svc.RequestSessionCompact(context.Background(), alice, 999, nil, "")
	assertRefusalStatus(t, err, http.StatusNotFound)
	_, err = svc.RequestSessionCompact(context.Background(), bob, 1, nil, "")
	assertRefusalStatus(t, err, http.StatusNotFound)

	// Ended session -> 409.
	_, err = svc.RequestSessionCompact(context.Background(), alice, 2, nil, "")
	assertRefusalStatus(t, err, http.StatusConflict)

	// Idempotent open compact -> Created: false (200 OK).
	existing, err := svc.RequestSessionCompact(context.Background(), alice, 3, nil, "")
	if err != nil {
		t.Fatalf("idempotent compact error: %v", err)
	}
	if existing.Created || existing.ID != 42 || existing.Reason != "existing" {
		t.Fatalf("unexpected existing compact result: %+v", existing)
	}

	// New compact with context percentage -> Created: true (201 Created).
	created, err := svc.RequestSessionCompact(context.Background(), alice, 1, int64Ptr(50), "")
	if err != nil {
		t.Fatalf("new compact error: %v", err)
	}
	if !created.Created || created.ID != 101 || created.Percentage != 75 {
		t.Fatalf("unexpected created compact result: %+v", created)
	}
	if !strings.Contains(created.HumanLine.(string), "75%") {
		t.Fatalf("expected 75%% in human_line, got %v", created.HumanLine)
	}
	if repo.lastCompact.RequesterHandle != "alice@agora" {
		t.Fatalf("requester handle = %q, want alice@agora", repo.lastCompact.RequesterHandle)
	}
}
