package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// PasskeyLoginResult holds the authenticated user, issued UI session, and
// verification timestamp returned by CompletePasskeyLogin.
type PasskeyLoginResult struct {
	User    domain.User
	Session LoginResult
	Now     time.Time
}

// PasskeyRegistrationProfile holds the user identity fields and existing
// credential IDs used to build WebAuthn registration options.
type PasskeyRegistrationProfile struct {
	UserName             string
	DisplayName          string
	ExcludeCredentialIDs []string
}

// RegisterPasskeyParams holds the verified WebAuthn credential payload and
// client metadata needed to persist a new passkey factor.
type RegisterPasskeyParams struct {
	UserID       int64
	StoredData   []byte
	Label        string
	CredentialID string
	IP           string
	UserAgent    string
}

// WithdrawPasskeyParams holds the verified personal code and target factor ID
// needed to withdraw an existing passkey factor.
type WithdrawPasskeyParams struct {
	UserID    int64
	UserLogin string
	FactorID  int64
	Code      string
	IP        string
	UserAgent string
}

// CompletePasskeyLogin resolves a passkey credential, enforces lockout and
// active-account invariants, delegates cryptographic assertion verification to
// verifyFn, updates factor usage, and issues a durable UI session.
func (s *AuthService) CompletePasskeyLogin(
	ctx context.Context,
	credID, ip, userAgent string,
	verifyFn func(rawData []byte) (updatedData []byte, invalidStored bool, err error),
) (PasskeyLoginResult, error) {
	factor, err := s.auth.GetPasskeyFactorByCredentialID(ctx, credID)
	if err != nil {
		return PasskeyLoginResult{}, s.passkeyFailureRefusal(
			ctx, nil, "", ip, userAgent,
			domain.Unauthorized("passkey_rejected", "Passkey was not recognized.", "Try another passkey or sign in with your access code."),
		)
	}
	if lockSec := s.CheckLoginLock(ctx, ip, factor.User.Login); lockSec > 0 {
		return PasskeyLoginResult{}, domain.NewRefusal(
			429,
			apiv3.CodeLocked,
			fmt.Sprintf("Too many failed attempts: UI locked for %d s.", lockSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(lockSec)
	}
	if factor.User.State != "active" {
		return PasskeyLoginResult{}, s.passkeyFailureRefusal(
			ctx, &factor.User.ID, factor.User.Login, ip, userAgent,
			domain.Forbidden(apiv3.CodeAccountDisabled, "This account is suspended.", "Contact a platform administrator."),
		)
	}

	updatedData, invalidStored, err := verifyFn(factor.RawData)
	if err != nil {
		fallback := domain.Unauthorized("passkey_rejected", "Passkey verification failed.", "Try again or sign in with your access code.")
		if invalidStored {
			fallback = domain.Unauthorized("passkey_rejected", "Stored passkey data is invalid.", "Sign in with your access code.")
		}
		return PasskeyLoginResult{}, s.passkeyFailureRefusal(ctx, &factor.User.ID, factor.User.Login, ip, userAgent, fallback)
	}

	s.ClearLoginLock(ctx, ip, factor.User.Login)

	now := s.clock.Now().UTC()
	// Best-effort counter update; login still succeeds if metadata persistence fails.
	_ = s.auth.UpdatePasskeyFactorUsage(ctx, factor.FactorID, updatedData, now)

	loginRes, err := s.IssueUISession(ctx, factor.User, ip, userAgent, "passkey")
	if err != nil {
		return PasskeyLoginResult{}, err
	}
	return PasskeyLoginResult{
		User:    factor.User,
		Session: loginRes,
		Now:     now,
	}, nil
}

// LoadPasskeyRegistrationProfile loads the user's display identity and
// existing passkey credential IDs, falling back to fallbackLogin when absent.
func (s *AuthService) LoadPasskeyRegistrationProfile(ctx context.Context, userID int64, fallbackLogin string) PasskeyRegistrationProfile {
	profile := PasskeyRegistrationProfile{
		UserName:    fallbackLogin,
		DisplayName: fallbackLogin,
	}
	if email, dname, err := s.auth.GetUserPasskeyIdentity(ctx, userID); err == nil {
		if email != "" {
			profile.UserName = email
		}
		if dname != "" {
			profile.DisplayName = dname
		}
	}
	if ids, err := s.auth.ListUserPasskeyCredentialIDs(ctx, userID); err == nil {
		profile.ExcludeCredentialIDs = ids
	}
	return profile
}

// RegisterPasskey persists a verified passkey factor and records a best-effort
// security alert for the user.
func (s *AuthService) RegisterPasskey(ctx context.Context, p RegisterPasskeyParams) (int64, error) {
	now := s.clock.Now().UTC()
	factorID, err := s.auth.InsertPasskeyFactor(ctx, p.UserID, p.StoredData, p.Label, p.CredentialID, now)
	if err != nil {
		return 0, domain.Conflict("passkey_already_registered", "This passkey is already registered.", "No action needed.")
	}
	label := p.Label
	s.recordPasskeyAlert(ctx, p.UserID, now, "added", &label, p.IP, p.UserAgent)
	return factorID, nil
}

// RenamePasskey validates and updates the label of a user-owned passkey.
func (s *AuthService) RenamePasskey(ctx context.Context, userID, factorID int64, rawLabel string) (string, error) {
	label := strings.TrimSpace(rawLabel)
	if label == "" || len(label) > 60 || strings.ContainsAny(label, "\r\n") {
		return "", domain.InvalidInput(apiv3.CodeInvalidField, "Passkey label must be 1..60 single-line characters.", "Provide a valid label.")
	}
	found, err := s.auth.RenamePasskeyFactor(ctx, factorID, userID, label)
	if err != nil {
		return "", fmt.Errorf("rename passkey %d: %w", factorID, err)
	}
	if !found {
		return "", domain.NotFound(apiv3.CodeNotFound, "Passkey not found.", "Reload your sign-in methods.")
	}
	return label, nil
}

// WithdrawPasskey verifies the user's personal code, ensures at least one auth
// factor remains, deletes the passkey, and records a best-effort security alert.
func (s *AuthService) WithdrawPasskey(ctx context.Context, p WithdrawPasskeyParams) error {
	if err := s.VerifyUserCode(ctx, p.UserID, p.UserLogin, p.Code, p.IP, p.UserAgent); err != nil {
		return err
	}
	totalFactors, err := s.auth.CountUserAuthFactors(ctx, p.UserID)
	if err != nil {
		return fmt.Errorf("count auth factors: %w", err)
	}
	if totalFactors <= 1 {
		return domain.Conflict("last_auth_factor", "Cannot withdraw the last remaining authentication factor.", "Keep at least one sign-in method.")
	}
	label, err := s.auth.DeletePasskeyFactor(ctx, p.FactorID, p.UserID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Passkey not found.", "Reload your sign-in methods.")
		}
		return fmt.Errorf("withdraw passkey %d: %w", p.FactorID, err)
	}
	s.recordPasskeyAlert(ctx, p.UserID, s.clock.Now().UTC(), "removed", label, p.IP, p.UserAgent)
	return nil
}

// MarkAuthFactorAlertSeen marks a user-owned factor alert as acknowledged.
func (s *AuthService) MarkAuthFactorAlertSeen(ctx context.Context, userID, alertID int64) error {
	found, err := s.auth.MarkAuthFactorAlertSeen(ctx, alertID, userID, s.clock.Now().UTC())
	if err != nil {
		return fmt.Errorf("mark alert seen %d: %w", alertID, err)
	}
	if !found {
		return domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Reload For You.")
	}
	return nil
}

func (s *AuthService) passkeyFailureRefusal(ctx context.Context, userID *int64, login, ip, userAgent string, fallback error) error {
	if lockSec := s.RecordPasskeyLoginFailure(ctx, userID, login, ip, userAgent); lockSec > 0 {
		return domain.NewRefusal(
			429,
			apiv3.CodeLocked,
			fmt.Sprintf("Passkey rejected. Too many failed attempts: UI locked for %d s.", lockSec),
			"Wait for the lockout period to expire before trying again.",
		).WithRetryAfter(lockSec)
	}
	return fallback
}

func (s *AuthService) recordPasskeyAlert(ctx context.Context, userID int64, at time.Time, action string, label *string, rawIP, rawUA string) {
	// Best-effort audit alert; passkey mutation has already succeeded.
	_ = s.auth.InsertAuthFactorAlert(ctx, ports.AuthFactorAlertParams{
		UserID:  userID,
		At:      at,
		Action:  action,
		Kind:    "passkey",
		Label:   label,
		IP:      domain.TruncateRunes(rawIP, 64),
		Origin:  ClassifyOrigin(rawIP),
		Browser: domain.TruncateRunes(rawUA, 200),
	})
}
