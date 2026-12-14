package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type passkeyFakeTx struct{}

func (passkeyFakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (passkeyFakeTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	return fn(ctx)
}

type passkeyFakeClock struct{ now time.Time }

func (c passkeyFakeClock) Now() time.Time { return c.now }

type passkeyFakeAuthRepo struct {
	ports.AuthRepository
	factorByCred   map[string]ports.PasskeyLoginFactor
	updatedUsage   []int64
	identityEmail  string
	identityName   string
	identityErr    error
	credIDs        []string
	insertErr      error
	insertedID     int64
	renameFound    bool
	factorCount    int64
	deletedLabel   *string
	deleteErr      error
	alerts         []ports.AuthFactorAlertParams
	alertSeenFound bool
	codeFactor     []byte
	uiSessions     int
}

func (f *passkeyFakeAuthRepo) GetPasskeyFactorByCredentialID(_ context.Context, credID string) (ports.PasskeyLoginFactor, error) {
	if fac, ok := f.factorByCred[credID]; ok {
		return fac, nil
	}
	return ports.PasskeyLoginFactor{}, domain.ErrNotFound
}

func (f *passkeyFakeAuthRepo) UpdatePasskeyFactorUsage(_ context.Context, factorID int64, _ []byte, _ time.Time) error {
	f.updatedUsage = append(f.updatedUsage, factorID)
	return nil
}

func (f *passkeyFakeAuthRepo) GetUserPasskeyIdentity(context.Context, int64) (string, string, error) {
	return f.identityEmail, f.identityName, f.identityErr
}

func (f *passkeyFakeAuthRepo) ListUserPasskeyCredentialIDs(context.Context, int64) ([]string, error) {
	return f.credIDs, nil
}

func (f *passkeyFakeAuthRepo) InsertPasskeyFactor(context.Context, int64, []byte, string, string, time.Time) (int64, error) {
	if f.insertErr != nil {
		return 0, f.insertErr
	}
	return f.insertedID, nil
}

func (f *passkeyFakeAuthRepo) RenamePasskeyFactor(context.Context, int64, int64, string) (bool, error) {
	return f.renameFound, nil
}

func (f *passkeyFakeAuthRepo) CountUserAuthFactors(context.Context, int64) (int64, error) {
	return f.factorCount, nil
}

func (f *passkeyFakeAuthRepo) DeletePasskeyFactor(context.Context, int64, int64) (*string, error) {
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return f.deletedLabel, nil
}

func (f *passkeyFakeAuthRepo) InsertAuthFactorAlert(_ context.Context, p ports.AuthFactorAlertParams) error {
	f.alerts = append(f.alerts, p)
	return nil
}

func (f *passkeyFakeAuthRepo) MarkAuthFactorAlertSeen(context.Context, int64, int64, time.Time) (bool, error) {
	return f.alertSeenFound, nil
}

func (f *passkeyFakeAuthRepo) GetCodeAuthFactor(context.Context, int64) ([]byte, error) {
	return f.codeFactor, nil
}

func (f *passkeyFakeAuthRepo) CreateUISession(context.Context, domain.UISession) error {
	f.uiSessions++
	return nil
}

func (f *passkeyFakeAuthRepo) RecordUILogin(context.Context, *int64, bool, string, string, string, string) error {
	return nil
}

func assertPasskeyRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected refusal %d/%s, got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T (%v)", err, err)
	}
	if ref.HTTPStatus() != wantStatus || ref.Code != wantCode {
		t.Fatalf("refusal = %d/%s, want %d/%s", ref.HTTPStatus(), ref.Code, wantStatus, wantCode)
	}
}

func newPasskeyTestService(repo *passkeyFakeAuthRepo) *AuthService {
	return NewAuthService(passkeyFakeTx{}, repo, nil, nil, nil, passkeyFakeClock{now: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)})
}

func TestCompletePasskeyLogin_RefusalsAndSuccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	activeUser := domain.User{ID: 10, Login: "alice", DisplayName: "Alice", Email: "alice@example.com", State: "active"}
	suspendedUser := domain.User{ID: 2, Login: "bob", State: "suspended"}
	repo := &passkeyFakeAuthRepo{
		factorByCred: map[string]ports.PasskeyLoginFactor{
			"cred-ok":   {FactorID: 1, RawData: []byte(`{}`), User: activeUser},
			"cred-susp": {FactorID: 2, RawData: []byte(`{}`), User: suspendedUser},
		},
	}
	svc := newPasskeyTestService(repo)

	_, err := svc.CompletePasskeyLogin(ctx, "missing", "203.0.113.1", "TestUA", func([]byte) ([]byte, bool, error) { return nil, false, nil })
	assertPasskeyRefusal(t, err, 401, "passkey_rejected")

	_, err = svc.CompletePasskeyLogin(ctx, "cred-susp", "203.0.113.2", "TestUA", func([]byte) ([]byte, bool, error) { return nil, false, nil })
	assertPasskeyRefusal(t, err, 403, apiv3.CodeAccountDisabled)

	_, err = svc.CompletePasskeyLogin(ctx, "cred-ok", "203.0.113.3", "TestUA", func([]byte) ([]byte, bool, error) { return nil, true, errors.New("bad json") })
	assertPasskeyRefusal(t, err, 401, "passkey_rejected")

	_, err = svc.CompletePasskeyLogin(ctx, "cred-ok", "203.0.113.4", "TestUA", func([]byte) ([]byte, bool, error) { return nil, false, errors.New("bad sig") })
	assertPasskeyRefusal(t, err, 401, "passkey_rejected")

	for i := 0; i < 5; i++ {
		_, err = svc.CompletePasskeyLogin(ctx, "missing", "203.0.113.5", "TestUA", func([]byte) ([]byte, bool, error) { return nil, false, nil })
	}
	assertPasskeyRefusal(t, err, 429, apiv3.CodeLocked)

	res, err := svc.CompletePasskeyLogin(ctx, "cred-ok", "203.0.113.6", "TestUA", func([]byte) ([]byte, bool, error) {
		return []byte(`{"sign_count":2}`), false, nil
	})
	if err != nil {
		t.Fatalf("happy login: %v", err)
	}
	if res.User.ID != 10 || res.Session.CookieToken == "" || repo.uiSessions != 1 || len(repo.updatedUsage) != 1 {
		t.Fatalf("unexpected login result: %+v", res)
	}
}

func TestPasskeyLifecycle_ProfileRegisterRenameWithdrawAlert(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hash, err := hashPersonalCode("correct-horse-code")
	if err != nil {
		t.Fatalf("hashPersonalCode: %v", err)
	}
	lbl := "Laptop Key"
	repo := &passkeyFakeAuthRepo{
		identityEmail: "alice@example.com",
		identityName:  "Alice",
		credIDs:       []string{"c1"},
		insertedID:    42,
		renameFound:   true,
		factorCount:   2,
		deletedLabel:  &lbl,
		codeFactor:    hash,
	}
	svc := newPasskeyTestService(repo)

	prof := svc.LoadPasskeyRegistrationProfile(ctx, 10, "alice")
	if prof.UserName != "alice@example.com" || prof.DisplayName != "Alice" || len(prof.ExcludeCredentialIDs) != 1 {
		t.Fatalf("unexpected profile: %+v", prof)
	}
	repo.identityErr = domain.ErrNotFound
	fallback := svc.LoadPasskeyRegistrationProfile(ctx, 10, "alice")
	if fallback.UserName != "alice" || fallback.DisplayName != "alice" {
		t.Fatalf("unexpected fallback profile: %+v", fallback)
	}

	id, err := svc.RegisterPasskey(ctx, RegisterPasskeyParams{UserID: 10, StoredData: []byte("{}"), Label: lbl, CredentialID: "c2", IP: "127.0.0.1", UserAgent: "UA"})
	if err != nil || id != 42 || len(repo.alerts) != 1 || repo.alerts[0].Action != "added" {
		t.Fatalf("register failed: id=%d err=%v alerts=%+v", id, err, repo.alerts)
	}
	repo.insertErr = domain.ErrConflict
	_, err = svc.RegisterPasskey(ctx, RegisterPasskeyParams{UserID: 10, CredentialID: "c2"})
	assertPasskeyRefusal(t, err, 409, "passkey_already_registered")

	gotLbl, err := svc.RenamePasskey(ctx, 10, 42, "  Desk Key  ")
	if err != nil || gotLbl != "Desk Key" {
		t.Fatalf("rename failed: %q %v", gotLbl, err)
	}
	_, err = svc.RenamePasskey(ctx, 10, 42, strings.Repeat("a", 61))
	assertPasskeyRefusal(t, err, 422, apiv3.CodeInvalidField)
	_, err = svc.RenamePasskey(ctx, 10, 42, "bad\nline")
	assertPasskeyRefusal(t, err, 422, apiv3.CodeInvalidField)
	repo.renameFound = false
	_, err = svc.RenamePasskey(ctx, 10, 42, "Valid")
	assertPasskeyRefusal(t, err, 404, apiv3.CodeNotFound)

	err = svc.WithdrawPasskey(ctx, WithdrawPasskeyParams{UserID: 10, UserLogin: "alice", FactorID: 42, Code: "wrong-code", IP: "127.0.0.1"})
	assertPasskeyRefusal(t, err, 403, apiv3.CodeWrongInterfaceCode)
	repo.factorCount = 1
	err = svc.WithdrawPasskey(ctx, WithdrawPasskeyParams{UserID: 10, UserLogin: "alice", FactorID: 42, Code: "correct-horse-code", IP: "127.0.0.1"})
	assertPasskeyRefusal(t, err, 409, "last_auth_factor")
	repo.factorCount = 2
	repo.deleteErr = domain.ErrNotFound
	err = svc.WithdrawPasskey(ctx, WithdrawPasskeyParams{UserID: 10, UserLogin: "alice", FactorID: 42, Code: "correct-horse-code", IP: "127.0.0.1"})
	assertPasskeyRefusal(t, err, 404, apiv3.CodeNotFound)
	repo.deleteErr = nil
	if err := svc.WithdrawPasskey(ctx, WithdrawPasskeyParams{UserID: 10, UserLogin: "alice", FactorID: 42, Code: "correct-horse-code", IP: "127.0.0.1", UserAgent: "UA"}); err != nil {
		t.Fatalf("happy withdraw: %v", err)
	}
	if len(repo.alerts) != 2 || repo.alerts[1].Action != "removed" {
		t.Fatalf("expected removed alert, got %+v", repo.alerts)
	}

	assertPasskeyRefusal(t, svc.MarkAuthFactorAlertSeen(ctx, 10, 1), 404, apiv3.CodeNotFound)
	repo.alertSeenFound = true
	if err := svc.MarkAuthFactorAlertSeen(ctx, 10, 1); err != nil {
		t.Fatalf("happy alert seen: %v", err)
	}
}
