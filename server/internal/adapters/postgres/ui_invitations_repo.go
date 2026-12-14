package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UIInvitationsRepository = (*UIRepo)(nil)

// GetInvitationPreviewByHash loads organization, role, and status fields for invitation preview.
func (r *UIRepo) GetInvitationPreviewByHash(ctx context.Context, codeHash string) (ports.InvitationPreviewRow, error) {
	var row ports.InvitationPreviewRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT org.name, org.state, inv.role, inv.email, inv.expires_at, inv.used_at, inv.revoked_at
		FROM invitations inv
		JOIN organizations org ON org.id = inv.organization_id
		WHERE inv.code_hash = $1
	`, codeHash).Scan(
		&row.OrganizationName,
		&row.OrganizationState,
		&row.Role,
		&row.Email,
		&row.ExpiresAt,
		&row.UsedAt,
		&row.RevokedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.InvitationPreviewRow{}, domain.ErrNotFound
		}
		return ports.InvitationPreviewRow{}, fmt.Errorf("preview invitation: %w", err)
	}
	return row, nil
}

// ListUserDisplayNames returns all existing user display names for collision-free name generation.
func (r *UIRepo) ListUserDisplayNames(ctx context.Context) ([]string, error) {
	rows, err := r.q(ctx).Query(ctx, `SELECT display_name FROM users`)
	if err != nil {
		return nil, fmt.Errorf("list user display names: %w", err)
	}
	defer rows.Close()

	names := make([]string, 0)
	for rows.Next() {
		var dn string
		if scanErr := rows.Scan(&dn); scanErr == nil {
			names = append(names, dn)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user display names: %w", err)
	}
	return names, nil
}

// GetInvitationStatusByHash loads minimal invitation status fields for read-only pre-validation.
func (r *UIRepo) GetInvitationStatusByHash(ctx context.Context, codeHash string) (ports.InvitationStatusRow, error) {
	var row ports.InvitationStatusRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT org.state, inv.expires_at, inv.used_at, inv.revoked_at
		FROM invitations inv
		JOIN organizations org ON org.id = inv.organization_id
		WHERE inv.code_hash = $1
	`, codeHash).Scan(&row.OrganizationState, &row.ExpiresAt, &row.UsedAt, &row.RevokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.InvitationStatusRow{}, domain.ErrNotFound
		}
		return ports.InvitationStatusRow{}, fmt.Errorf("check invitation: %w", err)
	}
	return row, nil
}

// AcceptInvitationTx executes invitation acceptance atomically inside a database transaction.
func (r *UIRepo) AcceptInvitationTx(
	ctx context.Context,
	p ports.AcceptInvitationTxParams,
	checkUsable func(inv ports.LockedInvitationRow) error,
	resolveNewUser func(inv ports.LockedInvitationRow, checkEmailTaken func(string) (bool, error), loadExisting func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
) (ports.AcceptInvitationTxResult, error) {
	var out ports.AcceptInvitationTxResult
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		inv, err := r.lockInvitationForUpdate(txCtx, p.CodeHash)
		if err != nil {
			return err
		}
		if err := checkUsable(inv); err != nil {
			return err
		}
		out.OrganizationID = inv.OrganizationID
		out.OrganizationName = inv.OrganizationName
		out.Role = inv.Role
		out.NewUser = !p.AsCurrentUser

		if err := r.applyInvitedAccount(txCtx, p, inv, resolveNewUser, &out); err != nil {
			return err
		}
		if err := r.completeInvitationMembership(txCtx, p, inv, &out); err != nil {
			return err
		}
		if out.NewUser && p.Session != nil {
			return r.insertInvitedUISession(txCtx, out.UserID, p.Now, *p.Session)
		}
		return nil
	})
	return out, err
}

func (r *UIRepo) applyInvitedAccount(
	ctx context.Context,
	p ports.AcceptInvitationTxParams,
	inv ports.LockedInvitationRow,
	resolveNewUser func(inv ports.LockedInvitationRow, checkEmailTaken func(string) (bool, error), loadExisting func() ([]ports.ExistingUserIdentity, error)) (ports.ResolvedInvitationNewUser, error),
	out *ports.AcceptInvitationTxResult,
) error {
	if !p.AsCurrentUser {
		checkEmailTaken := func(email string) (bool, error) {
			var emailTaken bool
			if err := r.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email) = lower($1))`, email).Scan(&emailTaken); err != nil {
				return false, fmt.Errorf("check email taken: %w", err)
			}
			return emailTaken, nil
		}
		loadExisting := func() ([]ports.ExistingUserIdentity, error) {
			return r.loadExistingUserIdentities(ctx)
		}
		resolved, err := resolveNewUser(inv, checkEmailTaken, loadExisting)
		if err != nil {
			return err
		}
		uid, err := r.insertInvitedUserAndAgent(ctx, p.Now, resolved)
		if err != nil {
			return err
		}
		out.UserID = uid
		out.Login = resolved.Login
		out.DisplayName = resolved.DisplayName
		out.Email = resolved.Email
		return nil
	}

	var alreadyMember bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM memberships WHERE organization_id = $1 AND user_id = $2)
	`, inv.OrganizationID, p.CurrentUserID).Scan(&alreadyMember); err != nil {
		return fmt.Errorf("check existing membership: %w", err)
	}
	if alreadyMember {
		return ports.ErrAlreadyOrganizationMember
	}
	var login, displayName, email string
	if err := r.q(ctx).QueryRow(ctx, `SELECT login, display_name, email FROM users WHERE id = $1`, p.CurrentUserID).Scan(&login, &displayName, &email); err != nil {
		return fmt.Errorf("load current user: %w", err)
	}
	out.UserID = p.CurrentUserID
	out.Login = login
	out.DisplayName = displayName
	out.Email = email
	return nil
}

func (r *UIRepo) completeInvitationMembership(
	ctx context.Context,
	p ports.AcceptInvitationTxParams,
	inv ports.LockedInvitationRow,
	out *ports.AcceptInvitationTxResult,
) error {
	q := r.q(ctx)
	if _, err := q.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, $3, $4)
	`, inv.OrganizationID, out.UserID, inv.Role, p.Now); err != nil {
		return fmt.Errorf("insert membership: %w", err)
	}

	// Add only to the invitation's explicitly targeted team (never silently to any default team).
	if inv.TeamID != nil && *inv.TeamID > 0 {
		if _, err := q.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id, created_at)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`, *inv.TeamID, out.UserID, p.Now); err != nil {
			return fmt.Errorf("add to invitation team: %w", err)
		}
	}

	tag, err := q.Exec(ctx, `
		UPDATE invitations
		SET used_at = $1, used_by_user_id = $2
		WHERE id = $3 AND used_at IS NULL AND revoked_at IS NULL
	`, p.Now, out.UserID, inv.ID)
	if err != nil {
		return fmt.Errorf("mark invitation used: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrInvitationAlreadyUsed
	}

	uid := out.UserID
	if out.NewUser {
		if err := r.insertInvitationAuditLog(ctx, p.Now, &uid, "user.create", "user", &uid, map[string]any{
			"login": out.Login,
			"via":   "invitation",
		}); err != nil {
			return fmt.Errorf("audit user.create: %w", err)
		}
	}
	invID := inv.ID
	if err := r.insertInvitationAuditLog(ctx, p.Now, &uid, "invitation.accept", "invitation", &invID, map[string]any{
		"organization_id": inv.OrganizationID,
		"role":            inv.Role,
	}); err != nil {
		return fmt.Errorf("audit invitation.accept: %w", err)
	}
	return nil
}

func (r *UIRepo) lockInvitationForUpdate(ctx context.Context, codeHash string) (ports.LockedInvitationRow, error) {
	var inv ports.LockedInvitationRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT inv.id, inv.organization_id, org.name, org.state, inv.team_id, inv.role,
		       inv.email, inv.expires_at, inv.used_at, inv.revoked_at
		FROM invitations inv
		JOIN organizations org ON org.id = inv.organization_id
		WHERE inv.code_hash = $1
		FOR UPDATE OF inv
	`, codeHash).Scan(
		&inv.ID,
		&inv.OrganizationID,
		&inv.OrganizationName,
		&inv.OrganizationState,
		&inv.TeamID,
		&inv.Role,
		&inv.Email,
		&inv.ExpiresAt,
		&inv.UsedAt,
		&inv.RevokedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.LockedInvitationRow{}, domain.ErrNotFound
		}
		return ports.LockedInvitationRow{}, fmt.Errorf("lock invitation: %w", err)
	}
	return inv, nil
}

func (r *UIRepo) loadExistingUserIdentities(ctx context.Context) ([]ports.ExistingUserIdentity, error) {
	rows, err := r.q(ctx).Query(ctx, `SELECT login, display_name, email FROM users`)
	if err != nil {
		return nil, fmt.Errorf("load existing users: %w", err)
	}
	defer rows.Close()

	identities := make([]ports.ExistingUserIdentity, 0)
	for rows.Next() {
		var item ports.ExistingUserIdentity
		if scanErr := rows.Scan(&item.Login, &item.DisplayName, &item.Email); scanErr == nil {
			identities = append(identities, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate existing users: %w", err)
	}
	return identities, nil
}

func (r *UIRepo) insertInvitedUserAndAgent(ctx context.Context, now time.Time, u ports.ResolvedInvitationNewUser) (int64, error) {
	q := r.q(ctx)
	var uid int64
	if err := q.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ($1, $2, $3, FALSE, 'active', $4)
		RETURNING id
	`, u.Login, u.DisplayName, u.Email, now).Scan(&uid); err != nil {
		return 0, fmt.Errorf("insert user: %w", err)
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO auth_factors (user_id, kind, data, created_at)
		VALUES ($1, 'code', $2::jsonb, $3)
	`, uid, string(u.CodeFactorHash), now); err != nil {
		return 0, fmt.Errorf("insert code auth factor: %w", err)
	}
	// Ensure the new user's interface machine and human agent exist with user_id linked
	// so display_name resolves consistently on messages and thread participants.
	var ifaceMachID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'agora', 'application', FALSE, TRUE, $2)
		ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
		RETURNING id
	`, uid, now).Scan(&ifaceMachID); err != nil {
		return 0, fmt.Errorf("ensure invited user interface machine: %w", err)
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', $2, '', $3, $4, $4)
		ON CONFLICT (machine_id, name) DO UPDATE
		SET last_seen_at = EXCLUDED.last_seen_at,
		    user_id = COALESCE(agents.user_id, EXCLUDED.user_id)
	`, ifaceMachID, u.Login, uid, now); err != nil {
		return 0, fmt.Errorf("ensure invited user human agent: %w", err)
	}
	return uid, nil
}

func (r *UIRepo) insertInvitedUISession(ctx context.Context, userID int64, now time.Time, s ports.InvitationSessionParams) error {
	q := r.q(ctx)
	if _, err := q.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, s.TokenHash, userID, now, s.ExpiresAt); err != nil {
		return fmt.Errorf("insert ui session: %w", err)
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO ui_logins (at, ok, user_id, ip, origin, browser, new_ip, method)
		VALUES ($1, TRUE, $2, $3, $4, $5, FALSE, 'code')
	`, now, userID, s.ClientIP, s.Origin, s.Browser); err != nil {
		return fmt.Errorf("insert ui login record: %w", err)
	}
	return nil
}

func (r *UIRepo) insertInvitationAuditLog(
	ctx context.Context,
	now time.Time,
	userID *int64,
	action, objectType string,
	objectID *int64,
	details map[string]any,
) error {
	var rawDetails []byte
	if details != nil {
		b, err := json.Marshal(details)
		if err != nil {
			return fmt.Errorf("marshal audit details: %w", err)
		}
		rawDetails = b
	}
	actorKind := "system"
	if userID != nil && *userID > 0 {
		actorKind = "user"
	}
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO audit_log (at, actor_kind, actor_user_id, action, object_type, object_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, now, actorKind, userID, action, objectType, objectID, rawDetails)
	return err
}
