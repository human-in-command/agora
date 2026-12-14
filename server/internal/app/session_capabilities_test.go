package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type sessionCapsStubRepo struct {
	ports.SessionRepository
	row        ports.SessionCapabilitiesRow
	rowErr     error
	account    ports.SessionToolAccountSummary
	hasAccount bool
	accountErr error
	modelsRaw  []ports.InstallationDeclaredModelsRow
	modelsErr  error
	quotas     []ports.SessionQuotaRow
	quotasErr  error
	launched   []ports.SessionLaunchedActionRow
	launchErr  error
}

func (r *sessionCapsStubRepo) GetSessionCapabilitiesRow(_ context.Context, _ int64) (ports.SessionCapabilitiesRow, error) {
	if r.rowErr != nil {
		return ports.SessionCapabilitiesRow{}, r.rowErr
	}
	return r.row, nil
}

func (r *sessionCapsStubRepo) ResolveSessionToolAccount(_ context.Context, _ *int64, _ int64, _ string) (ports.SessionToolAccountSummary, bool, error) {
	if r.accountErr != nil {
		return ports.SessionToolAccountSummary{}, false, r.accountErr
	}
	return r.account, r.hasAccount, nil
}

func (r *sessionCapsStubRepo) ListInstallationDeclaredModelsRaw(_ context.Context, _ int64) ([]ports.InstallationDeclaredModelsRow, error) {
	if r.modelsErr != nil {
		return nil, r.modelsErr
	}
	return r.modelsRaw, nil
}

func (r *sessionCapsStubRepo) ListToolAccountQuotas(_ context.Context, _ int64) ([]ports.SessionQuotaRow, error) {
	if r.quotasErr != nil {
		return nil, r.quotasErr
	}
	return r.quotas, nil
}

func (r *sessionCapsStubRepo) ListSessionLaunchedActions(_ context.Context, _ int64) ([]ports.SessionLaunchedActionRow, error) {
	if r.launchErr != nil {
		return nil, r.launchErr
	}
	return r.launched, nil
}

func TestGetSessionCapabilitiesSnapshotUnauthenticated(t *testing.T) {
	t.Parallel()
	svc := NewSessionService(nil, &sessionCapsStubRepo{}, nil, nil, "test")

	_, err := svc.GetSessionCapabilitiesSnapshot(context.Background(), domain.Actor{}, 42)
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Status != 401 || ref.Code != apiv3.CodeMissingToken {
		t.Fatalf("want 401 %s, got %v", apiv3.CodeMissingToken, err)
	}
}

func TestGetSessionCapabilitiesSnapshotUnknownSession(t *testing.T) {
	t.Parallel()
	svc := NewSessionService(nil, &sessionCapsStubRepo{rowErr: domain.ErrNotFound}, nil, nil, "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 10}

	_, err := svc.GetSessionCapabilitiesSnapshot(context.Background(), actor, 999)
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Status != 404 || ref.Code != apiv3.CodeUnknownSession {
		t.Fatalf("want 404 %s, got %v", apiv3.CodeUnknownSession, err)
	}
}

func TestGetSessionCapabilitiesSnapshotSealsCrossUserEvenForPlatformAdmin(t *testing.T) {
	t.Parallel()
	repo := &sessionCapsStubRepo{
		row: ports.SessionCapabilitiesRow{
			SessionID:   77,
			Code:        "abcde",
			AgentName:   "alice",
			AgentType:   "claude-code",
			MachineID:   5,
			MachineName: "workstation",
			OwnerUserID: 10,
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")
	otherAdmin := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        20,
		PlatformAdmin: true,
	}

	_, err := svc.GetSessionCapabilitiesSnapshot(context.Background(), otherAdmin, 77)
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Status != 404 || ref.Code != apiv3.CodeUnknownSession {
		t.Fatalf("cross-user platform_admin must be sealed with 404 %s, got %v", apiv3.CodeUnknownSession, err)
	}
}

func TestGetSessionCapabilitiesSnapshotHappyPath(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	accID := int64(33)
	targetSID := int64(88)
	targetCode := "xy12z"
	repo := &sessionCapsStubRepo{
		row: ports.SessionCapabilitiesRow{
			SessionID:     42,
			Code:          "ab12c",
			AgentName:     "bob",
			AgentType:     "claude-code",
			MachineID:     7,
			MachineName:   "alpha",
			OwnerUserID:   10,
			WakeMode:      "push",
			ToolAccountID: &accID,
		},
		account: ports.SessionToolAccountSummary{
			ID:       accID,
			Provider: "anthropic",
			Label:    "bob-work",
		},
		hasAccount: true,
		modelsRaw: []ports.InstallationDeclaredModelsRow{
			{Tool: "claude-code", ModelsRaw: []byte(`[{"id":"claude-sonnet-4-6","window":1000000}]`)},
		},
		quotas: []ports.SessionQuotaRow{
			{Scope: "account", WindowName: "5h", MeasuredAt: now},
		},
		launched: []ports.SessionLaunchedActionRow{
			{ActionID: 501, TargetSessionID: &targetSID, TargetCode: &targetCode, RequestedAt: now},
		},
	}
	svc := NewSessionService(nil, repo, nil, nil, "test")
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 10}

	snap, err := svc.GetSessionCapabilitiesSnapshot(context.Background(), actor, 42)
	if err != nil {
		t.Fatalf("GetSessionCapabilitiesSnapshot: %v", err)
	}
	if snap.Row.SessionID != 42 || !snap.HasAccount || snap.Account.ID != accID {
		t.Fatalf("unexpected snapshot identity/account: %+v", snap)
	}
	if len(snap.DeclaredModelsRaw) != 1 || len(snap.Quotas) != 1 || len(snap.Launched) != 1 {
		t.Fatalf("unexpected snapshot slices: models=%d quotas=%d launched=%d",
			len(snap.DeclaredModelsRaw), len(snap.Quotas), len(snap.Launched))
	}
}
