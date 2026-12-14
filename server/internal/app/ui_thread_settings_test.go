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

type stubUIThreadSettingsRepo struct {
	ports.UIRepository
	pinKind       string
	pinNote       *string
	access        string
	openedTeam    bool
	participantOK bool
	colorSlot     int
	colorHex      string
	colorSetBy    string
	dismissFound  bool
	rejectFound   bool
	rejectLine    string
}

var _ ports.UIThreadSettingsRepository = (*stubUIThreadSettingsRepo)(nil)

func (s *stubUIThreadSettingsRepo) PinThread(context.Context, int64, int64, time.Time) (bool, error) {
	return false, nil
}
func (s *stubUIThreadSettingsRepo) SetThreadPinMark(_ context.Context, _ int64, _ int64, kind string, note *string, now time.Time) (time.Time, error) {
	s.pinKind = kind
	s.pinNote = note
	return now, nil
}
func (s *stubUIThreadSettingsRepo) UnpinThread(context.Context, int64, int64) error { return nil }
func (s *stubUIThreadSettingsRepo) UpdateThreadAccess(_ context.Context, _ int64, access string) error {
	s.access = access
	return nil
}
func (s *stubUIThreadSettingsRepo) IsAgentThreadParticipant(context.Context, int64, int64) (bool, error) {
	return s.participantOK, nil
}
func (s *stubUIThreadSettingsRepo) OpenThreadToTeam(context.Context, int64) error {
	s.openedTeam = true
	return nil
}
func (s *stubUIThreadSettingsRepo) SetRepoColorSlot(_ context.Context, _ int64, _ string, slot int, setBy string, _ time.Time) error {
	s.colorSlot = slot
	s.colorSetBy = setBy
	return nil
}
func (s *stubUIThreadSettingsRepo) SetRepoCustomColor(_ context.Context, _ int64, _ string, hexColor, setBy string, _ time.Time, _ int) error {
	s.colorHex = hexColor
	s.colorSetBy = setBy
	return nil
}
func (s *stubUIThreadSettingsRepo) DismissJoinRequest(context.Context, int64, int64) (bool, error) {
	return s.dismissFound, nil
}
func (s *stubUIThreadSettingsRepo) RejectJoinRequest(_ context.Context, _ int64, _ int64, line string) (ports.RejectedJoinRequest, error) {
	if !s.rejectFound {
		return ports.RejectedJoinRequest{}, domain.ErrNotFound
	}
	s.rejectLine = line
	return ports.RejectedJoinRequest{ThreadID: 10, AgentID: 2, SessionID: 5, BreadcrumbID: 42, MachineID: 3}, nil
}

func TestSetThreadPinMarkValidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	repo := &stubUIThreadSettingsRepo{}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}

	note := "waiting   for   review"
	res, err := svc.SetThreadPinMark(context.Background(), alice, 10, "attente", &note)
	if err != nil {
		t.Fatalf("SetThreadPinMark unexpected error: %v", err)
	}
	if res.Kind != "waiting" || res.Pinned || res.Note == nil || *res.Note != "waiting for review" {
		t.Fatalf("unexpected pin mark result: %+v", res)
	}

	_, err = svc.SetThreadPinMark(context.Background(), alice, 10, "epingle", &note)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)

	longNote := strings.Repeat("a", 121)
	_, err = svc.SetThreadPinMark(context.Background(), alice, 10, "waiting", &longNote)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)

	_, err = svc.SetThreadPinMark(context.Background(), alice, 10, "unknown", nil)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
}

func TestSetThreadAccessAndOpenToTeam(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	repo := &stubUIThreadSettingsRepo{}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "alice"}

	_, err := svc.SetThreadAccess(context.Background(), alice, 10, "open", "personal", "invitation", "invalid")
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	_, err = svc.SetThreadAccess(context.Background(), alice, 10, "archived", "personal", "invitation", "free")
	assertRefusalStatus(t, err, http.StatusConflict)
	_, err = svc.SetThreadAccess(context.Background(), alice, 10, "open", "team", "invitation", "free")
	assertRefusalStatus(t, err, http.StatusConflict)

	res, err := svc.SetThreadAccess(context.Background(), alice, 10, "open", "personal", "free", "FREE")
	if err != nil || res.Changed || res.Access != "free" {
		t.Fatalf("expected no-op free access, got %+v, err=%v", res, err)
	}
	res, err = svc.SetThreadAccess(context.Background(), alice, 10, "open", "personal", "invitation", "free")
	if err != nil || !res.Changed || repo.access != "free" {
		t.Fatalf("expected changed free access, got %+v, err=%v", res, err)
	}

	err = svc.OpenThreadToTeam(context.Background(), domain.Actor{}, 10, "team", true)
	assertRefusalStatus(t, err, http.StatusUnauthorized)
	err = svc.OpenThreadToTeam(context.Background(), alice, 10, "team", false)
	assertRefusalStatus(t, err, http.StatusConflict)
	err = svc.OpenThreadToTeam(context.Background(), alice, 10, "personal", true)
	assertRefusalStatus(t, err, http.StatusConflict)

	agent := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 50, SessionID: 7}
	err = svc.OpenThreadToTeam(context.Background(), agent, 10, "team", true)
	assertRefusalStatus(t, err, http.StatusNotFound)

	repo.participantOK = true
	if err := svc.OpenThreadToTeam(context.Background(), agent, 10, "team", true); err != nil || !repo.openedTeam {
		t.Fatalf("expected participant agent to open thread to team, err=%v", err)
	}
}

func TestSetNetworkColorAndJoinRequests(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	repo := &stubUIThreadSettingsRepo{}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	alice := domain.Actor{Kind: domain.ActorOperator, UserID: 1}

	_, err := svc.SetNetworkColor(context.Background(), alice, " ", intPtr(1), nil)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	hex := "#AABBCC"
	_, err = svc.SetNetworkColor(context.Background(), alice, "agora", intPtr(1), &hex)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	_, err = svc.SetNetworkColor(context.Background(), alice, "agora", intPtr(networkColorPaletteSize), nil)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	badHex := "#12345z"
	_, err = svc.SetNetworkColor(context.Background(), alice, "agora", nil, &badHex)
	assertRefusalStatus(t, err, http.StatusUnprocessableEntity)

	res, err := svc.SetNetworkColor(context.Background(), alice, "agora", nil, &hex)
	if err != nil || res.Color == nil || *res.Color != "#aabbcc" || repo.colorSetBy != "interface" {
		t.Fatalf("unexpected SetNetworkColor result: %+v, err=%v", res, err)
	}

	assertRefusalStatus(t, svc.DismissJoinRequest(context.Background(), alice, 42), http.StatusNotFound)
	_, err = svc.RejectJoinRequest(context.Background(), alice, 42, "no")
	assertRefusalStatus(t, err, http.StatusNotFound)

	repo.dismissFound = true
	if err := svc.DismissJoinRequest(context.Background(), alice, 42); err != nil {
		t.Fatalf("DismissJoinRequest unexpected error: %v", err)
	}

	repo.rejectFound = true
	longReason := strings.Repeat("b", 250)
	rej, err := svc.RejectJoinRequest(context.Background(), alice, 42, longReason)
	if err != nil || rej.BreadcrumbID != 42 || len([]rune(repo.rejectLine)) != 200 {
		t.Fatalf("unexpected RejectJoinRequest result: %+v, lineLen=%d, err=%v", rej, len([]rune(repo.rejectLine)), err)
	}
}
