package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// PasskeyLoginFactor holds the stored passkey factor and owning user resolved
// during WebAuthn assertion verification.
type PasskeyLoginFactor struct {
	FactorID int64
	RawData  []byte
	User     domain.User
}

// AuthFactorAlertParams holds the fields recorded in ui_factor_alerts when a
// user adds or removes an authentication factor.
type AuthFactorAlertParams struct {
	UserID  int64
	At      time.Time
	Action  string
	Kind    string
	Label   *string
	IP      string
	Origin  string
	Browser string
}

// PasskeyRepository manages WebAuthn passkey factors and factor-change alerts.
type PasskeyRepository interface {
	GetPasskeyFactorByCredentialID(ctx context.Context, credentialID string) (PasskeyLoginFactor, error)
	UpdatePasskeyFactorUsage(ctx context.Context, factorID int64, data []byte, lastUsedAt time.Time) error
	GetUserPasskeyIdentity(ctx context.Context, userID int64) (email, displayName string, err error)
	ListUserPasskeyCredentialIDs(ctx context.Context, userID int64) ([]string, error)
	InsertPasskeyFactor(ctx context.Context, userID int64, data []byte, label, credentialID string, createdAt time.Time) (int64, error)
	RenamePasskeyFactor(ctx context.Context, factorID, userID int64, label string) (bool, error)
	CountUserAuthFactors(ctx context.Context, userID int64) (int64, error)
	DeletePasskeyFactor(ctx context.Context, factorID, userID int64) (*string, error)
	InsertAuthFactorAlert(ctx context.Context, p AuthFactorAlertParams) error
	MarkAuthFactorAlertSeen(ctx context.Context, alertID, userID int64, seenAt time.Time) (bool, error)
}
