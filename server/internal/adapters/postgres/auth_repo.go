package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// AuthRepo implements ports.AuthRepository backed by PostgreSQL.
type AuthRepo struct {
	pool *pgxpool.Pool
}

var (
	_ ports.AuthRepository      = (*AuthRepo)(nil)
	_ ports.EmailAuthRepository = (*AuthRepo)(nil)
)

// NewAuthRepo creates an AuthRepo bound to pool.
func NewAuthRepo(pool *pgxpool.Pool) *AuthRepo {
	return &AuthRepo{pool: pool}
}

func (r *AuthRepo) CountUsers(ctx context.Context) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var count int64
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}

func (r *AuthRepo) GetSoleActiveUser(ctx context.Context) (domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, login, email, display_name, platform_admin, state, created_at
		FROM users
		WHERE state = 'active'
		ORDER BY id ASC
		LIMIT 2
	`)
	if err != nil {
		return domain.User{}, fmt.Errorf("query sole active user: %w", err)
	}
	defer rows.Close()
	var users []domain.User
	for rows.Next() {
		var u domain.User
		if err := rows.Scan(&u.ID, &u.Login, &u.Email, &u.DisplayName, &u.PlatformAdmin, &u.State, &u.CreatedAt); err != nil {
			return domain.User{}, fmt.Errorf("scan sole active user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return domain.User{}, fmt.Errorf("iterate sole active user: %w", err)
	}
	if len(users) != 1 {
		return domain.User{}, domain.ErrNotFound
	}
	return users[0], nil
}

func (r *AuthRepo) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	state := u.State
	if state == "" {
		state = "active"
	}
	var out domain.User
	err := q.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, login, display_name, email, platform_admin, state, created_at
	`, u.Login, u.DisplayName, u.Email, u.PlatformAdmin, state).Scan(
		&out.ID, &out.Login, &out.DisplayName, &out.Email,
		&out.PlatformAdmin, &out.State, &out.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.User{}, fmt.Errorf("create user %q: %w", u.Login, domain.ErrConflict)
		}
		return domain.User{}, fmt.Errorf("create user %q: %w", u.Login, err)
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'default', 'Défaut', TRUE)
		ON CONFLICT (owner_user_id, key) DO NOTHING
	`, out.ID); err != nil {
		return domain.User{}, fmt.Errorf("seed default space for user %d: %w", out.ID, err)
	}
	return out, nil
}

func (r *AuthRepo) GetUserByID(ctx context.Context, id int64) (domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.User
	err := q.QueryRow(ctx, `
		SELECT id, login, display_name, email, platform_admin, state, created_at
		FROM users
		WHERE id = $1
	`, id).Scan(
		&out.ID, &out.Login, &out.DisplayName, &out.Email,
		&out.PlatformAdmin, &out.State, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("get user %d: %w", id, err)
	}
	return out, nil
}

func (r *AuthRepo) GetUserByLogin(ctx context.Context, login string) (domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.User
	err := q.QueryRow(ctx, `
		SELECT id, login, display_name, email, platform_admin, state, created_at
		FROM users
		WHERE lower(login) = lower($1)
	`, login).Scan(
		&out.ID, &out.Login, &out.DisplayName, &out.Email,
		&out.PlatformAdmin, &out.State, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("get user by login %q: %w", login, err)
	}
	return out, nil
}

func (r *AuthRepo) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.User
	err := q.QueryRow(ctx, `
		SELECT id, login, display_name, email, platform_admin, state, created_at
		FROM users
		WHERE email IS NOT NULL AND lower(email) = lower($1)
	`, email).Scan(
		&out.ID, &out.Login, &out.DisplayName, &out.Email,
		&out.PlatformAdmin, &out.State, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("get user by email %q: %w", email, err)
	}
	return out, nil
}

func (r *AuthRepo) CreateOrganization(ctx context.Context, name string) (domain.Organization, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Organization
	err := q.QueryRow(ctx, `
		INSERT INTO organizations (name)
		VALUES ($1)
		RETURNING id, name, state, created_at
	`, name).Scan(&out.ID, &out.Name, &out.State, &out.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Organization{}, fmt.Errorf("create organization %q: %w", name, domain.ErrConflict)
		}
		return domain.Organization{}, fmt.Errorf("create organization %q: %w", name, err)
	}
	return out, nil
}

func (r *AuthRepo) CreateMembership(ctx context.Context, orgID, userID int64, role string) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT (organization_id, user_id) DO UPDATE SET role = EXCLUDED.role
	`, orgID, userID, role)
	if err != nil {
		return fmt.Errorf("create membership org=%d user=%d: %w", orgID, userID, err)
	}
	return nil
}

func (r *AuthRepo) CreateTeam(ctx context.Context, orgID int64, name string, isDefault bool) (domain.Team, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.Team
	err := q.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default)
		VALUES ($1, $2, $3)
		RETURNING id, organization_id, name, is_default, created_at
	`, orgID, name, isDefault).Scan(&out.ID, &out.OrganizationID, &out.Name, &out.IsDefault, &out.CreatedAt)
	if err != nil {
		return domain.Team{}, fmt.Errorf("create team %q: %w", name, err)
	}
	return out, nil
}

func (r *AuthRepo) AddTeamMember(ctx context.Context, teamID, userID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id)
		VALUES ($1, $2)
		ON CONFLICT (team_id, user_id) DO NOTHING
	`, teamID, userID)
	if err != nil {
		return fmt.Errorf("add team member team=%d user=%d: %w", teamID, userID, err)
	}
	return nil
}

func (r *AuthRepo) UpsertCodeAuthFactor(ctx context.Context, userID int64, data []byte) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO auth_factors (user_id, kind, data)
		VALUES ($1, 'code', $2)
		ON CONFLICT (user_id) WHERE kind = 'code'
		DO UPDATE SET data = EXCLUDED.data
	`, userID, data)
	if err != nil {
		return fmt.Errorf("upsert code auth factor user=%d: %w", userID, err)
	}
	return nil
}

func (r *AuthRepo) GetCodeAuthFactor(ctx context.Context, userID int64) ([]byte, error) {
	q := QuerierFromContext(ctx, r.pool)
	var data []byte
	err := q.QueryRow(ctx, `
		SELECT data
		FROM auth_factors
		WHERE user_id = $1 AND kind = 'code'
	`, userID).Scan(&data)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, fmt.Errorf("get code auth factor user=%d: %w", userID, err)
	}
	return data, nil
}

func (r *AuthRepo) CreateUISession(ctx context.Context, sess domain.UISession) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, sess.TokenHash, sess.UserID, sess.ShortCode, sess.CreatedAt, sess.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create ui session user=%d: %w", sess.UserID, err)
	}
	return nil
}

func (r *AuthRepo) GetUISessionByTokenHash(ctx context.Context, tokenHash string) (domain.UISession, domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		sess domain.UISession
		user domain.User
	)
	err := q.QueryRow(ctx, `
		SELECT s.token_hash, s.user_id, s.short_code, s.created_at, s.expires_at,
		       u.id, u.login, u.display_name, u.email, u.platform_admin, u.state, u.created_at
		FROM ui_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
	`, tokenHash).Scan(
		&sess.TokenHash, &sess.UserID, &sess.ShortCode, &sess.CreatedAt, &sess.ExpiresAt,
		&user.ID, &user.Login, &user.DisplayName, &user.Email, &user.PlatformAdmin, &user.State, &user.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.UISession{}, domain.User{}, domain.ErrNotFound
		}
		return domain.UISession{}, domain.User{}, fmt.Errorf("get ui session: %w", err)
	}
	return sess, user, nil
}

func (r *AuthRepo) DeleteUISessionByTokenHash(ctx context.Context, tokenHash string) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `DELETE FROM ui_sessions WHERE token_hash = $1`, tokenHash)
	if err != nil {
		return fmt.Errorf("delete ui session: %w", err)
	}
	return nil
}

func (r *AuthRepo) RecordUILogin(ctx context.Context, userID *int64, ok bool, ip, origin, browser, method string) error {
	q := QuerierFromContext(ctx, r.pool)
	if ip == "" {
		ip = "127.0.0.1"
	}
	ip = domain.TruncateRunes(ip, 64)
	if origin != "lan" && origin != "public" {
		origin = "lan"
	}
	browser = domain.TruncateRunes(browser, 200)
	if method != "code" && method != "passkey" {
		method = "code"
	}
	newIP := false
	if ok && userID != nil && *userID > 0 {
		var hasPrior, seen bool
		err := q.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1
				FROM ui_logins
				WHERE ok = TRUE AND user_id = $1
			), EXISTS(
				SELECT 1
				FROM ui_logins
				WHERE ok = TRUE AND user_id = $1 AND ip = $2
			)
		`, *userID, ip).Scan(&hasPrior, &seen)
		if err != nil {
			return fmt.Errorf("check known login ip user=%d: %w", *userID, err)
		}
		newIP = domain.IsNewLoginAddress(hasPrior, seen)
	}
	_, err := q.Exec(ctx, `
		INSERT INTO ui_logins (ok, user_id, ip, origin, browser, new_ip, method)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, ok, userID, ip, origin, browser, newIP, method)
	if err != nil {
		return fmt.Errorf("record ui login: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
