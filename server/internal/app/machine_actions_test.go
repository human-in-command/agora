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

type stubMachineActionsUIRepo struct {
	ports.UIRepository
	machines       map[int64]domain.Machine
	toolAccounts   map[int64]domain.ToolAccount
	sessionsEnded  int64
	lastRevokedBy  string
	lastReason     string
	lastMergeDstID int64
	lastChoiceKind string
	lastChoiceKey  string
	lastChoiceSt   string
	lastIgnoreKey  string
	lastIgnored    bool
}

var _ ports.MachineActionsRepository = (*stubMachineActionsUIRepo)(nil)

func (s *stubMachineActionsUIRepo) GetOwnedMachine(_ context.Context, machineID, ownerUserID int64) (domain.Machine, error) {
	m, ok := s.machines[machineID]
	if !ok || m.OwnerUserID != ownerUserID {
		return domain.Machine{}, domain.ErrNotFound
	}
	return m, nil
}

func (s *stubMachineActionsUIRepo) RevokeMachine(_ context.Context, _ int64, _ time.Time, revokedBy, reason string) (int64, error) {
	s.lastRevokedBy = revokedBy
	s.lastReason = reason
	return s.sessionsEnded, nil
}

func (s *stubMachineActionsUIRepo) WithdrawMachine(_ context.Context, _ int64, _ time.Time, revokedBy, reason string) (int64, error) {
	s.lastRevokedBy = revokedBy
	s.lastReason = reason
	return s.sessionsEnded, nil
}

func (s *stubMachineActionsUIRepo) MergeMachine(_ context.Context, _, dstMachineID int64, _ time.Time, revokedBy, reason string) (int64, error) {
	s.lastMergeDstID = dstMachineID
	s.lastRevokedBy = revokedBy
	s.lastReason = reason
	return s.sessionsEnded, nil
}

func (s *stubMachineActionsUIRepo) GetOwnedToolAccountKey(_ context.Context, accountID, ownerUserID int64) (string, error) {
	acc, ok := s.toolAccounts[accountID]
	if !ok || acc.OwnerUserID != ownerUserID {
		return "", domain.ErrNotFound
	}
	return acc.Key, nil
}

func (s *stubMachineActionsUIRepo) UpsertInventoryChoice(_ context.Context, _ int64, kind, key, state string, _ time.Time, decidedBy string) error {
	s.lastChoiceKind = kind
	s.lastChoiceKey = key
	s.lastChoiceSt = state
	s.lastRevokedBy = decidedBy
	return nil
}

func (s *stubMachineActionsUIRepo) SetIgnoredRepository(_ context.Context, _ int64, key string, ignored bool, _ time.Time, ignoredBy string) error {
	s.lastIgnoreKey = key
	s.lastIgnored = ignored
	s.lastRevokedBy = ignoredBy
	return nil
}

func int64Ptr(v int64) *int64 { return &v }

func TestUIServiceRevokeWithdrawMergeMachine(t *testing.T) {
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	retiredAt := now.Add(-time.Hour)
	repo := &stubMachineActionsUIRepo{
		sessionsEnded: 2,
		machines: map[int64]domain.Machine{
			1: {ID: 1, OwnerUserID: 7, Name: "alpha"},
			2: {ID: 2, OwnerUserID: 7, Name: "beta"},
			3: {ID: 3, OwnerUserID: 7, Name: "admin", IsOperator: true},
			4: {ID: 4, OwnerUserID: 7, Name: "retired", RetiredAt: &retiredAt},
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7, UserLogin: "alice"}

	if _, err := svc.RevokeMachine(context.Background(), actor, 99, ""); err == nil {
		t.Fatal("expected 404 for unknown machine")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	revRes, err := svc.RevokeMachine(context.Background(), actor, 1, "  ")
	if err != nil || revRes.Machine != "alpha" || revRes.SessionsEnded != 2 || repo.lastReason != "Revoked by operator" {
		t.Fatalf("RevokeMachine = (%+v, %v), reason=%q", revRes, err, repo.lastReason)
	}

	if _, err := svc.WithdrawMachine(context.Background(), actor, 3, ""); err == nil {
		t.Fatal("expected 409 for operator machine withdraw")
	} else {
		assertRefusalStatus(t, err, http.StatusConflict)
	}
	wdRes, err := svc.WithdrawMachine(context.Background(), actor, 1, "done")
	if err != nil || wdRes.RetiredAt != now || repo.lastReason != "done" {
		t.Fatalf("WithdrawMachine = (%+v, %v), reason=%q", wdRes, err, repo.lastReason)
	}

	if _, err := svc.MergeMachine(context.Background(), actor, 1, 1, ""); err == nil {
		t.Fatal("expected 422 for self-merge")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.MergeMachine(context.Background(), actor, 3, 2, ""); err == nil {
		t.Fatal("expected 409 for operator source merge")
	} else {
		assertRefusalStatus(t, err, http.StatusConflict)
	}
	if _, err := svc.MergeMachine(context.Background(), actor, 1, 4, ""); err == nil {
		t.Fatal("expected 404 for retired target merge")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	if _, err := svc.MergeMachine(context.Background(), actor, 1, 3, ""); err == nil {
		t.Fatal("expected 409 for operator target merge")
	} else {
		assertRefusalStatus(t, err, http.StatusConflict)
	}

	longReason := strings.Repeat("x", 350)
	mRes, err := svc.MergeMachine(context.Background(), actor, 1, 2, longReason)
	if err != nil || mRes.MergedInto != "beta" || repo.lastMergeDstID != 2 || len([]rune(repo.lastReason)) != 300 {
		t.Fatalf("MergeMachine = (%+v, %v), dst=%d, reasonLen=%d", mRes, err, repo.lastMergeDstID, len([]rune(repo.lastReason)))
	}
}

func TestUIServiceMachineChoiceAndDismissProject(t *testing.T) {
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	retiredAt := now.Add(-time.Hour)
	repo := &stubMachineActionsUIRepo{
		machines: map[int64]domain.Machine{
			1: {ID: 1, OwnerUserID: 7, Name: "alpha"},
			2: {ID: 2, OwnerUserID: 7, Name: "retired", RetiredAt: &retiredAt},
		},
		toolAccounts: map[int64]domain.ToolAccount{
			10: {ID: 10, OwnerUserID: 7, Key: "acc-10"},
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7, UserLogin: "bob"}

	if _, err := svc.SetMachineChoice(context.Background(), actor, SetMachineChoiceParams{
		MachineID: 1, Kind: "invalid", State: "confirmed", Key: "k",
	}); err == nil {
		t.Fatal("expected 422 for invalid choice kind")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.SetMachineChoice(context.Background(), actor, SetMachineChoiceParams{
		MachineID: 1, Kind: "repository", State: "confirmed", Key: "relative/path",
	}); err == nil {
		t.Fatal("expected 422 for relative repository path")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.SetMachineChoice(context.Background(), actor, SetMachineChoiceParams{
		MachineID: 2, Kind: "tool", State: "confirmed", Key: "claude",
	}); err == nil {
		t.Fatal("expected 404 for retired machine")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	if _, err := svc.SetMachineChoice(context.Background(), actor, SetMachineChoiceParams{
		MachineID: 1, Kind: "tool_account", State: "confirmed", ToolAccountID: int64Ptr(99),
	}); err == nil {
		t.Fatal("expected 404 for unknown tool account")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}

	cRes, err := svc.SetMachineChoice(context.Background(), actor, SetMachineChoiceParams{
		MachineID: 1, Kind: "tool_account", State: "confirmed", ToolAccountID: int64Ptr(10),
	})
	if err != nil || cRes.Key != "acc-10" || repo.lastChoiceSt != "confirmed" {
		t.Fatalf("SetMachineChoice = (%+v, %v)", cRes, err)
	}

	if _, err := svc.DismissMachineProject(context.Background(), actor, 1, "  ", nil); err == nil {
		t.Fatal("expected 422 for empty key")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	dRes, err := svc.DismissMachineProject(context.Background(), actor, 1, "my-repo", boolPtr(false))
	if err != nil || dRes.Ignored || dRes.Key != "my-repo" || repo.lastIgnored {
		t.Fatalf("DismissMachineProject = (%+v, %v)", dRes, err)
	}
}
