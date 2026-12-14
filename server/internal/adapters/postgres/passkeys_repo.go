package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.PasskeyRepository = (*AuthRepo)(nil)

func (r *AuthRepo) GetPasskeyFactorByCredentialID(ctx context.Context, credentialID string) (ports.PasskeyLoginFactor, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out ports.PasskeyLoginFactor
	err := q.QueryRow(ctx, `
		SELECT af.id, af.data,
		       u.id, u.login, u.display_name, u.email, u.platform_admin, u.state, u.created_at
		FROM auth_factors af
		JOIN users u ON u.id = af.user_id
		WHERE af.kind = 'passkey' AND af.credential_id = $1
	`, credentialID).Scan(
		&out.FactorID, &out.RawData,
		&out.User.ID, &out.User.Login, &out.User.DisplayName, &out.User.Email,
		&out.User.PlatformAdmin, &out.User.State, &out.User.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.PasskeyLoginFactor{}, domain.ErrNotFound
		}
		return ports.PasskeyLoginFactor{}, fmt.Errorf("get passkey factor by credential id: %w", err)
	}
	return out, nil
}

func (r *AuthRepo) UpdatePasskeyFactorUsage(ctx context.Context, factorID int64, data []byte, lastUsedAt time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE auth_factors SET data = $1, last_used_at = $2 WHERE id = $3
	`, data, lastUsedAt, factorID)
	if err != nil {
		return fmt.Errorf("update passkey factor %d usage: %w", factorID, err)
	}
	return nil
}

func (r *AuthRepo) GetUserPasskeyIdentity(ctx context.Context, userID int64) (string, string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var email, displayName string
	err := q.QueryRow(ctx, `SELECT email, display_name FROM users WHERE id = $1`, userID).Scan(&email, &displayName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", domain.ErrNotFound
		}
		return "", "", fmt.Errorf("get user %d passkey identity: %w", userID, err)
	}
	return email, displayName, nil
}

func (r *AuthRepo) ListUserPasskeyCredentialIDs(ctx context.Context, userID int64) ([]string, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT credential_id FROM auth_factors
		WHERE user_id = $1 AND kind = 'passkey' AND credential_id IS NOT NULL
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user %d passkey credential ids: %w", userID, err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			return nil, fmt.Errorf("scan user %d passkey credential id: %w", userID, err)
		}
		if cid != "" {
			ids = append(ids, cid)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user %d passkey credential ids: %w", userID, err)
	}
	return ids, nil
}

func (r *AuthRepo) InsertPasskeyFactor(ctx context.Context, userID int64, data []byte, label, credentialID string, createdAt time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var factorID int64
	err := q.QueryRow(ctx, `
		INSERT INTO auth_factors (user_id, kind, data, label, credential_id, created_at)
		VALUES ($1, 'passkey', $2, $3, $4, $5)
		RETURNING id
	`, userID, data, label, credentialID, createdAt).Scan(&factorID)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, fmt.Errorf("insert passkey factor for user %d: %w", userID, domain.ErrConflict)
		}
		return 0, fmt.Errorf("insert passkey factor for user %d: %w", userID, err)
	}
	return factorID, nil
}

func (r *AuthRepo) RenamePasskeyFactor(ctx context.Context, factorID, userID int64, label string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE auth_factors SET label = $1
		WHERE id = $2 AND user_id = $3 AND kind = 'passkey'
	`, label, factorID, userID)
	if err != nil {
		return false, fmt.Errorf("rename passkey %d: %w", factorID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *AuthRepo) CountUserAuthFactors(ctx context.Context, userID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var count int64
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM auth_factors WHERE user_id = $1`, userID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count auth factors for user %d: %w", userID, err)
	}
	return count, nil
}

func (r *AuthRepo) DeletePasskeyFactor(ctx context.Context, factorID, userID int64) (*string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var label *string
	err := q.QueryRow(ctx, `
		DELETE FROM auth_factors
		WHERE id = $1 AND user_id = $2 AND kind = 'passkey'
		RETURNING label
	`, factorID, userID).Scan(&label)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("delete passkey %d: %w", factorID, err)
	}
	return label, nil
}

func (r *AuthRepo) InsertAuthFactorAlert(ctx context.Context, p ports.AuthFactorAlertParams) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO ui_factor_alerts (user_id, at, action, kind, label, ip, origin, browser)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, p.UserID, p.At, p.Action, p.Kind, p.Label, p.IP, p.Origin, p.Browser)
	if err != nil {
		return fmt.Errorf("insert auth factor alert for user %d: %w", p.UserID, err)
	}
	return nil
}

func (r *AuthRepo) MarkAuthFactorAlertSeen(ctx context.Context, alertID, userID int64, seenAt time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE ui_factor_alerts SET seen_at = $1
		WHERE id = $2 AND user_id = $3
	`, seenAt, alertID, userID)
	if err != nil {
		return false, fmt.Errorf("mark alert seen %d: %w", alertID, err)
	}
	return tag.RowsAffected() > 0, nil
}
