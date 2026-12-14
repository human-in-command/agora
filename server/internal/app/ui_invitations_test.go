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

type stubUIInvitationsRepo struct {
	ports.UIRepository
	previewRow    ports.InvitationPreviewRow
	previewErr    error
	displayNames  []string
	statusRow     ports.InvitationStatusRow
	statusErr     error
	lockedInv     ports.LockedInvitationRow
	lockErr       error
	emailTaken    bool
	existingUsers []ports.ExistingUserIdentity
	alreadyMember bool
	currentUser   ports.ExistingUserIdentity
	txResult      ports.AcceptInvitationTxResult
	lastTxParams  ports.AcceptInvitationTxParams
	lastNewUser   ports.ResolvedInvitationNewUser
}

var _ ports.UIInvitationsRepository = (*stubUIInvitationsRepo)(nil)

func (s *stubUIInvitationsRepo) GetInvitationPreviewByHash(context.Context, string) (ports.InvitationPreviewRow, error) {
	if s.previewErr != nil {
		return ports.InvitationPreviewRow{}, s.previewErr
	}
	return s.previewRow, nil
}

func (s *stubUIInvitationsRepo) ListUserDisplayNames(context.Context) ([]string, error) {
	return s.displayNames, nil
}

func (s *stubUIInvitationsRepo) GetInvitationStatusByHash(context.Context, string) (ports.InvitationStatusRow, error) {
	if s.statusErr != nil {
		return ports.InvitationStatusRow{}, s.statusErr
	}
	return s.statusRow, nil
}

func (s *stubUIInvitationsRepo) AcceptInvitationTx(
	_ context.Context,
	p ports.AcceptInvitationTxParams,
	checkUsable func(ports.LockedInvitationRow) error,
	resolveNewUser func(ports.LockedInvitationRow, func(string) (bool, error), func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	s.lastTxParams = p
	if s.lockErr != nil {
		return ports.AcceptInvitationTxResult{}, s.lockErr
	}
	if err := checkUsable(s.lockedInv); err != nil {
		return ports.AcceptInvitationTxResult{}, err
	}
	out := s.txResult
	out.OrganizationID = s.lockedInv.OrganizationID
	out.OrganizationName = s.lockedInv.OrganizationName
	out.Role = s.lockedInv.Role
	out.NewUser = !p.AsCurrentUser
	if !p.AsCurrentUser {
		resolved, err := resolveNewUser(
			s.lockedInv,
			func(string) (bool, error) { return s.emailTaken, nil },
			func() ([]ports.ExistingUserIdentity, error) { return s.existingUsers, nil },
		)
		if err != nil {
			return ports.AcceptInvitationTxResult{}, err
		}
		s.lastNewUser = resolved
		out.UserID = 10
		out.Login = resolved.Login
		out.DisplayName = resolved.DisplayName
		out.Email = resolved.Email
		return out, nil
	}
	if s.alreadyMember {
		return out, ports.ErrAlreadyOrganizationMember
	}
	out.UserID = p.CurrentUserID
	out.Login = s.currentUser.Login
	out.DisplayName = s.currentUser.DisplayName
	out.Email = s.currentUser.Email
	return out, nil
}

func assertInvitationRefusal(t *testing.T, err error, wantStatus int, wantCode apiv3.RefusalCode) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error (status %d, code %s), got nil", wantStatus, wantCode)
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %T: %v", err, err)
	}
	if ref.HTTPStatus() != wantStatus {
		t.Fatalf("status = %d, want %d (err: %v)", ref.HTTPStatus(), wantStatus, err)
	}
	if ref.Code != wantCode {
		t.Fatalf("code = %q, want %q", ref.Code, wantCode)
	}
}

func TestPreviewInvitationValidationAndHappyPath(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()

	svc := NewUIService(&stubUIInvitationsRepo{}, clk, "test")
	_, err := svc.PreviewInvitation(ctx, "bad-code")
	assertInvitationRefusal(t, err, 404, apiv3.CodeUnknownInvitation)

	past := now.Add(-time.Hour)
	svc = NewUIService(&stubUIInvitationsRepo{
		previewRow: ports.InvitationPreviewRow{OrganizationName: "Acme", OrganizationState: "active", ExpiresAt: past},
	}, clk, "test")
	_, err = svc.PreviewInvitation(ctx, "0123-4567-89AB-CDEF")
	assertInvitationRefusal(t, err, 410, apiv3.CodeInvitationExpired)

	svc = NewUIService(&stubUIInvitationsRepo{
		previewRow: ports.InvitationPreviewRow{OrganizationName: "Acme", OrganizationState: "active", ExpiresAt: now.Add(time.Hour), RevokedAt: &past},
	}, clk, "test")
	_, err = svc.PreviewInvitation(ctx, "0123-4567-89AB-CDEF")
	assertInvitationRefusal(t, err, 410, apiv3.CodeInvitationRevoked)

	svc = NewUIService(&stubUIInvitationsRepo{
		previewRow: ports.InvitationPreviewRow{OrganizationName: "Acme", OrganizationState: "active", ExpiresAt: now.Add(time.Hour), UsedAt: &past},
	}, clk, "test")
	_, err = svc.PreviewInvitation(ctx, "0123-4567-89AB-CDEF")
	assertInvitationRefusal(t, err, 410, apiv3.CodeInvitationUsed)

	svc = NewUIService(&stubUIInvitationsRepo{
		previewRow: ports.InvitationPreviewRow{OrganizationName: "Acme", OrganizationState: "suspended", ExpiresAt: now.Add(time.Hour)},
	}, clk, "test")
	_, err = svc.PreviewInvitation(ctx, "0123-4567-89AB-CDEF")
	assertInvitationRefusal(t, err, 410, apiv3.CodeOrganizationSuspend)

	email := "alice.smith@example.com"
	svc = NewUIService(&stubUIInvitationsRepo{
		previewRow:   ports.InvitationPreviewRow{OrganizationName: "Acme", OrganizationState: "active", Role: "member", Email: &email, ExpiresAt: now.Add(time.Hour)},
		displayNames: []string{"Alice Smith"},
	}, clk, "test")
	res, err := svc.PreviewInvitation(ctx, "0123-4567-89AB-CDEF")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.DisplayName == nil || *res.DisplayName != "Alice Smith 2" {
		t.Fatalf("proposed display name = %v, want Alice Smith 2", res.DisplayName)
	}
}

func TestAcceptInvitationNewAndExistingUser(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	ctx := context.Background()
	validStatus := ports.InvitationStatusRow{OrganizationState: "active", ExpiresAt: now.Add(time.Hour)}
	validLocked := ports.LockedInvitationRow{ID: 1, OrganizationID: 2, OrganizationName: "Acme", OrganizationState: "active", Role: "member", ExpiresAt: now.Add(time.Hour)}
	badLogin := "A"
	shortCode := "1234"
	goodCode := "secret-pass-123"
	email := "alice@example.com"
	takenLogin := "bob"
	takenName := "Bob"

	svc := NewUIService(&stubUIInvitationsRepo{statusRow: validStatus}, clk, "test")
	_, err := svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", Login: &badLogin, PersonalCode: &goodCode})
	assertInvitationRefusal(t, err, 422, apiv3.CodeInvalidField)

	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", PersonalCode: &shortCode})
	assertInvitationRefusal(t, err, 422, apiv3.CodeInvalidField)

	svc = NewUIService(&stubUIInvitationsRepo{statusRow: validStatus, lockedInv: validLocked, emailTaken: true}, clk, "test")
	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", Email: &email, PersonalCode: &goodCode})
	assertInvitationRefusal(t, err, 409, apiv3.CodeAddressTaken)

	svc = NewUIService(&stubUIInvitationsRepo{
		statusRow: validStatus, lockedInv: validLocked,
		existingUsers: []ports.ExistingUserIdentity{{Login: "bob", DisplayName: "Bob", Email: "bob@example.com"}},
	}, clk, "test")
	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", Login: &takenLogin, PersonalCode: &goodCode})
	assertInvitationRefusal(t, err, 409, apiv3.CodeIdentifierTaken)

	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", DisplayName: &takenName, PersonalCode: &goodCode})
	assertInvitationRefusal(t, err, 409, apiv3.CodeDisplayNameTaken)

	repo := &stubUIInvitationsRepo{statusRow: validStatus, lockedInv: validLocked}
	svc = NewUIService(repo, clk, "test")
	res, err := svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", Email: &email, PersonalCode: &goodCode, IsHTTPS: true})
	if err != nil {
		t.Fatalf("new user accept: %v", err)
	}
	if !res.NewUser || res.RawSessionToken == "" || res.SessionTTLSeconds <= 0 {
		t.Fatalf("unexpected new user result: %+v", res)
	}

	// Default display name when no email, login, or name is supplied must fall back to "Member".
	repo = &stubUIInvitationsRepo{statusRow: validStatus, lockedInv: validLocked}
	svc = NewUIService(repo, clk, "test")
	res, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", PersonalCode: &goodCode})
	if err != nil {
		t.Fatalf("default fallback new user accept: %v", err)
	}
	if res.DisplayName != "Member" || res.Login != "member" {
		t.Fatalf("fallback user = (%q, %q), want (Member, member)", res.DisplayName, res.Login)
	}

	// Unauthenticated as_current_user must fail with 401 after code validation.
	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", AsCurrentUser: true})
	assertInvitationRefusal(t, err, 401, apiv3.CodeInterfaceLocked)

	svc = NewUIService(&stubUIInvitationsRepo{lockedInv: validLocked, alreadyMember: true}, clk, "test")
	_, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", AsCurrentUser: true, CurrentUserID: 42})
	assertInvitationRefusal(t, err, 409, apiv3.CodeAlreadyMember)

	svc = NewUIService(&stubUIInvitationsRepo{
		lockedInv:   validLocked,
		currentUser: ports.ExistingUserIdentity{Login: "alice", DisplayName: "Alice", Email: "alice@example.com"},
	}, clk, "test")
	res, err = svc.AcceptInvitation(ctx, UIAcceptInvitationInput{Code: "0123-4567-89AB-CDEF", AsCurrentUser: true, CurrentUserID: 42})
	if err != nil {
		t.Fatalf("existing user accept: %v", err)
	}
	if res.NewUser || res.RawSessionToken != "" || res.UserID != 42 {
		t.Fatalf("unexpected existing user result: %+v", res)
	}
}
