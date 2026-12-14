package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type stubToolAccountUIRepo struct {
	ports.UIRepository
	accounts      map[int64]domain.ToolAccount
	parallel      []domain.ToolAccount
	attachMachine string
	billingRes    ports.SetToolAccountBillingTierResult
	billingErr    error

	lastAttached       ports.AttachToolAccountParams
	lastDetachedMach   string
	lastChoiceKind     string
	lastChoiceState    string
	lastPreferredTool  string
	lastBillingParams  ports.SetToolAccountBillingTierParams
	lastSuspendedParam ports.SetProviderSuspendedParams
}

func (s *stubToolAccountUIRepo) GetToolAccountKeyAndProvider(_ context.Context, accountID, ownerUserID int64) (string, string, error) {
	acc, ok := s.accounts[accountID]
	if !ok || acc.OwnerUserID != ownerUserID {
		return "", "", domain.ErrNotFound
	}
	return acc.Key, acc.Provider, nil
}

func (s *stubToolAccountUIRepo) GetToolAccountProvider(_ context.Context, accountID, ownerUserID int64) (string, error) {
	acc, ok := s.accounts[accountID]
	if !ok || acc.OwnerUserID != ownerUserID {
		return "", domain.ErrNotFound
	}
	return acc.Provider, nil
}

func (s *stubToolAccountUIRepo) AttachToolAccountAlias(_ context.Context, params ports.AttachToolAccountParams) (string, error) {
	s.lastAttached = params
	if s.attachMachine != "" {
		return s.attachMachine, nil
	}
	return "ui", nil
}

func (s *stubToolAccountUIRepo) DetachToolAccountAlias(_ context.Context, _, _ int64, machine string) error {
	s.lastDetachedMach = machine
	return nil
}

func (s *stubToolAccountUIRepo) ToolAccountExists(_ context.Context, accountID, ownerUserID int64) (bool, error) {
	acc, ok := s.accounts[accountID]
	return ok && acc.OwnerUserID == ownerUserID, nil
}

func (s *stubToolAccountUIRepo) SetToolAccountChoice(_ context.Context, _ int64, kind, state string, _ time.Time, _ string) error {
	s.lastChoiceKind = kind
	s.lastChoiceState = state
	return nil
}

func (s *stubToolAccountUIRepo) GetToolAccountCandidate(_ context.Context, accountID, ownerUserID int64) (domain.ToolAccount, error) {
	acc, ok := s.accounts[accountID]
	if !ok || acc.OwnerUserID != ownerUserID {
		return domain.ToolAccount{}, domain.ErrNotFound
	}
	return acc, nil
}

func (s *stubToolAccountUIRepo) ListParallelToolAccounts(context.Context, int64, int64, string) ([]domain.ToolAccount, error) {
	return s.parallel, nil
}

func (s *stubToolAccountUIRepo) UpdateToolAccountPreferredTool(_ context.Context, _, _ int64, preferredTool string) error {
	s.lastPreferredTool = preferredTool
	return nil
}

func (s *stubToolAccountUIRepo) SetToolAccountBillingTier(_ context.Context, params ports.SetToolAccountBillingTierParams) (ports.SetToolAccountBillingTierResult, error) {
	s.lastBillingParams = params
	if s.billingErr != nil {
		return ports.SetToolAccountBillingTierResult{}, s.billingErr
	}
	if _, ok := s.accounts[params.AccountID]; !ok {
		return ports.SetToolAccountBillingTierResult{}, domain.ErrNotFound
	}
	return s.billingRes, nil
}

func (s *stubToolAccountUIRepo) SetProviderSuspendedChoice(_ context.Context, params ports.SetProviderSuspendedParams) error {
	s.lastSuspendedParam = params
	return nil
}

func boolPtr(v bool) *bool { return &v }

func assertRefusalStatus(t *testing.T, err error, wantStatus int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with status %d, got nil", wantStatus)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus {
		t.Fatalf("refusal status = %d, want %d (%v)", ref.HTTPStatus(), wantStatus, err)
	}
}

func TestUIServiceAttachAndDetachToolAccount(t *testing.T) {
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	repo := &stubToolAccountUIRepo{
		attachMachine: "workstation",
		accounts: map[int64]domain.ToolAccount{
			1: {ID: 1, OwnerUserID: 7, Provider: "anthropic", Key: "acc-1"},
			2: {ID: 2, OwnerUserID: 7, Provider: "anthropic", Key: "acc-2"},
			3: {ID: 3, OwnerUserID: 7, Provider: "openai", Key: "acc-3"},
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7, UserLogin: "alice"}

	if _, err := svc.AttachToolAccount(context.Background(), actor, 1, 1); err == nil {
		t.Fatal("expected self-attach refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.AttachToolAccount(context.Background(), actor, 99, 2); err == nil {
		t.Fatal("expected missing source refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	if _, err := svc.AttachToolAccount(context.Background(), actor, 1, 3); err == nil {
		t.Fatal("expected provider mismatch refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}

	res, err := svc.AttachToolAccount(context.Background(), actor, 1, 2)
	if err != nil {
		t.Fatalf("AttachToolAccount: %v", err)
	}
	if res.Machine != "workstation" || res.TargetAccountID != 2 || repo.lastAttached.SetByUser != "alice" {
		t.Fatalf("unexpected attach result: %+v, params=%+v", res, repo.lastAttached)
	}

	if _, err := svc.DetachToolAccount(context.Background(), actor, 1, "  "); err == nil {
		t.Fatal("expected empty machine refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	mach, err := svc.DetachToolAccount(context.Background(), actor, 1, " workstation ")
	if err != nil || mach != "workstation" || repo.lastDetachedMach != "workstation" {
		t.Fatalf("DetachToolAccount = (%q, %v), want workstation", mach, err)
	}
}

func TestUIServiceToolAccountChoicesAndPreferredTool(t *testing.T) {
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	repo := &stubToolAccountUIRepo{
		accounts: map[int64]domain.ToolAccount{
			10: {ID: 10, OwnerUserID: 7, Provider: "anthropic", Label: "work", Key: "k10"},
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7}

	if _, err := svc.SetToolAccountManualOnly(context.Background(), actor, 10, nil); err == nil {
		t.Fatal("expected nil manual_only refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.SetToolAccountAutoPick(context.Background(), actor, 99, boolPtr(true)); err == nil {
		t.Fatal("expected 404 for unknown account")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}

	got, err := svc.SetToolAccountManualOnly(context.Background(), actor, 10, boolPtr(true))
	if err != nil || !got || repo.lastChoiceKind != "manual_only" || repo.lastChoiceState != "confirmed" {
		t.Fatalf("SetToolAccountManualOnly = (%v, %v), choice=(%s,%s)", got, err, repo.lastChoiceKind, repo.lastChoiceState)
	}
	got, err = svc.SetToolAccountAutoPick(context.Background(), actor, 10, boolPtr(false))
	if err != nil || got || repo.lastChoiceKind != "auto_pick" || repo.lastChoiceState != "excluded" {
		t.Fatalf("SetToolAccountAutoPick = (%v, %v), choice=(%s,%s)", got, err, repo.lastChoiceKind, repo.lastChoiceState)
	}

	if _, err := svc.SetToolAccountPreferredTool(context.Background(), actor, 10, strings.Repeat("a", 41)); err == nil {
		t.Fatal("expected overlong preferred_tool refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	if _, err := svc.SetToolAccountPreferredTool(context.Background(), actor, 99, "claude"); err == nil {
		t.Fatal("expected 404 for unknown account")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	tool, err := svc.SetToolAccountPreferredTool(context.Background(), actor, 10, "claude")
	if err != nil || tool != "claude-code" || repo.lastPreferredTool != "claude-code" {
		t.Fatalf("SetToolAccountPreferredTool = (%q, %v), want claude-code", tool, err)
	}
}

func TestUIServiceBillingTierAndSuspended(t *testing.T) {
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	repo := &stubToolAccountUIRepo{
		accounts: map[int64]domain.ToolAccount{
			10: {ID: 10, OwnerUserID: 7, Provider: "openai", Key: "k10"},
		},
		billingRes: ports.SetToolAccountBillingTierResult{
			AccountID:     10,
			DetectedTier:  domain.BillingTierPaid,
			Override:      domain.BillingTierFree,
			EffectiveTier: domain.BillingTierFree,
			OverrideAt:    &now,
		},
	}
	svc := NewUIService(repo, ports.NewFakeClock(now), "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 7, UserLogin: "alice"}

	if _, err := svc.SetToolAccountBillingTier(context.Background(), actor, 99, domain.BillingTierFree); err == nil {
		t.Fatal("expected 404 for unknown account")
	} else {
		assertRefusalStatus(t, err, http.StatusNotFound)
	}
	tierRes, err := svc.SetToolAccountBillingTier(context.Background(), actor, 10, domain.BillingTierFree)
	if err != nil || tierRes.EffectiveTier != domain.BillingTierFree || repo.lastBillingParams.Now != now {
		t.Fatalf("SetToolAccountBillingTier = (%+v, %v)", tierRes, err)
	}

	if _, err := svc.SetToolAccountSuspended(context.Background(), actor, 10, nil); err == nil {
		t.Fatal("expected nil suspended refusal")
	} else {
		assertRefusalStatus(t, err, http.StatusUnprocessableEntity)
	}
	suspRes, err := svc.SetToolAccountSuspended(context.Background(), actor, 10, boolPtr(true))
	if err != nil || !suspRes.Suspended || suspRes.Provider != "openai" || repo.lastSuspendedParam.State != "confirmed" {
		t.Fatalf("SetToolAccountSuspended = (%+v, %v), param=%+v", suspRes, err, repo.lastSuspendedParam)
	}
}
