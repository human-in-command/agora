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

var _ ports.UIOrgAdminRepository = (*UIRepo)(nil)

// GetOrgRights loads organization existence/metadata and the user's platform admin and org role flags.
func (r *UIRepo) GetOrgRights(ctx context.Context, userID, orgID int64) (ports.UIOrgRights, error) {
	var out ports.UIOrgRights
	err := r.q(ctx).QueryRow(ctx, `SELECT name, state FROM organizations WHERE id = $1`, orgID).Scan(&out.OrgName, &out.OrgState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		return out, fmt.Errorf("load organization %d: %w", orgID, err)
	}
	out.OrgExists = true
	_ = r.q(ctx).QueryRow(ctx, `SELECT platform_admin FROM users WHERE id = $1`, userID).Scan(&out.PlatformAdmin)
	_ = r.q(ctx).QueryRow(ctx, `SELECT role FROM memberships WHERE organization_id = $1 AND user_id = $2`, orgID, userID).Scan(&out.Role)
	return out, nil
}

// IsUserPlatformAdmin reports whether the given user has platform administrator privileges.
func (r *UIRepo) IsUserPlatformAdmin(ctx context.Context, userID int64) (bool, error) {
	var isPlatformAdmin bool
	if err := r.q(ctx).QueryRow(ctx, `SELECT platform_admin FROM users WHERE id = $1`, userID).Scan(&isPlatformAdmin); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check platform admin %d: %w", userID, err)
	}
	return isPlatformAdmin, nil
}

// CreateOrganizationTx creates an organization, its default team, and an audit log entry atomically.
func (r *UIRepo) CreateOrganizationTx(ctx context.Context, p ports.CreateOrganizationTxParams) (ports.CreateOrganizationTxResult, error) {
	var out ports.CreateOrganizationTxResult
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var exists bool
		if err := q.QueryRow(txCtx, `SELECT EXISTS(SELECT 1 FROM organizations WHERE name = $1)`, p.Name).Scan(&exists); err != nil {
			return fmt.Errorf("check org name: %w", err)
		}
		if exists {
			return ports.ErrOrgNameTaken
		}
		if err := q.QueryRow(txCtx, `
			INSERT INTO organizations (name, state, created_at)
			VALUES ($1, 'active', $2)
			RETURNING id
		`, p.Name, p.Now).Scan(&out.OrgID); err != nil {
			return fmt.Errorf("insert organization: %w", err)
		}
		if err := q.QueryRow(txCtx, `
			INSERT INTO teams (organization_id, name, is_default, created_at)
			VALUES ($1, $2, TRUE, $3)
			RETURNING id
		`, out.OrgID, p.DefaultTeamName, p.Now).Scan(&out.DefaultTeamID); err != nil {
			return fmt.Errorf("insert default team: %w", err)
		}
		uid := p.ActorUserID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "organization.create", "organization", &out.OrgID, map[string]any{
			"name": p.Name,
		}); err != nil {
			return fmt.Errorf("audit organization.create: %w", err)
		}
		return nil
	})
	return out, err
}

// RenameOrganizationTx renames an organization and records an audit log entry when the name changes.
func (r *UIRepo) RenameOrganizationTx(ctx context.Context, p ports.RenameOrganizationTxParams) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var conflict bool
		if err := q.QueryRow(txCtx, `SELECT EXISTS(SELECT 1 FROM organizations WHERE name = $1 AND id <> $2)`, p.NewName, p.OrgID).Scan(&conflict); err != nil {
			return fmt.Errorf("check org rename conflict: %w", err)
		}
		if conflict {
			return ports.ErrOrgNameTaken
		}
		if p.OldName == p.NewName {
			return nil
		}
		if _, err := q.Exec(txCtx, `UPDATE organizations SET name = $1 WHERE id = $2`, p.NewName, p.OrgID); err != nil {
			return fmt.Errorf("update organization name: %w", err)
		}
		uid := p.ActorUserID
		oid := p.OrgID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "organization.rename", "organization", &oid, map[string]any{
			"before": p.OldName,
			"after":  p.NewName,
		}); err != nil {
			return fmt.Errorf("audit organization.rename: %w", err)
		}
		return nil
	})
}

// TeamBelongsToOrg reports whether the team exists within the specified organization.
func (r *UIRepo) TeamBelongsToOrg(ctx context.Context, teamID, orgID int64) (bool, error) {
	var ok bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM teams WHERE id = $1 AND organization_id = $2)
	`, teamID, orgID).Scan(&ok); err != nil {
		return false, fmt.Errorf("check invitation team: %w", err)
	}
	return ok, nil
}

// CreateInvitationTx inserts an invitation and records an audit log entry atomically.
func (r *UIRepo) CreateInvitationTx(ctx context.Context, p ports.CreateInvitationTxParams) (int64, error) {
	var invID int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		if err := q.QueryRow(txCtx, `
			INSERT INTO invitations (code_hash, organization_id, team_id, role, label, email, created_by_user_id, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id
		`, p.CodeHash, p.OrgID, p.TeamID, p.Role, p.Label, p.Email, p.ActorUserID, p.Now, p.ExpiresAt).Scan(&invID); err != nil {
			return fmt.Errorf("insert invitation: %w", err)
		}
		uid := p.ActorUserID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "invitation.create", "invitation", &invID, map[string]any{
			"organization_id": p.OrgID,
			"role":            p.Role,
			"team_id":         p.TeamID,
			"label":           nullableStringPtrValue(p.Label),
			"email":           nullableStringPtrValue(p.Email),
			"expires_at":      p.ExpiresAt.Format(time.RFC3339Nano),
		}); err != nil {
			return fmt.Errorf("audit invitation.create: %w", err)
		}
		return nil
	})
	return invID, err
}

// RevokeInvitationTx loads, validates via checkAllowed, revokes, and audits an invitation atomically.
func (r *UIRepo) RevokeInvitationTx(
	ctx context.Context,
	orgID, invID, actorUserID int64,
	now time.Time,
	checkAllowed func(ports.RevokeInvitationRow) error,
) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var row ports.RevokeInvitationRow
		err := q.QueryRow(txCtx, `
			SELECT created_by_user_id, expires_at, used_at, revoked_at
			FROM invitations
			WHERE id = $1 AND organization_id = $2
		`, invID, orgID).Scan(&row.CreatedByUserID, &row.ExpiresAt, &row.UsedAt, &row.RevokedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("load invitation %d: %w", invID, err)
		}
		if err := checkAllowed(row); err != nil {
			return err
		}
		if _, err := q.Exec(txCtx, `
			UPDATE invitations SET revoked_at = $1 WHERE id = $2 AND used_at IS NULL AND revoked_at IS NULL
		`, now, invID); err != nil {
			return fmt.Errorf("revoke invitation %d: %w", invID, err)
		}
		uid := actorUserID
		id := invID
		if err := r.insertInvitationAuditLog(txCtx, now, &uid, "invitation.revoke", "invitation", &id, map[string]any{
			"organization_id": orgID,
		}); err != nil {
			return fmt.Errorf("audit invitation.revoke: %w", err)
		}
		return nil
	})
}

// CreateTeamTx creates a team, adds the creator as a member, and audits the creation atomically.
func (r *UIRepo) CreateTeamTx(ctx context.Context, p ports.CreateTeamTxParams) (int64, error) {
	var teamID int64
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var exists bool
		if err := q.QueryRow(txCtx, `SELECT EXISTS(SELECT 1 FROM teams WHERE organization_id = $1 AND name = $2)`, p.OrgID, p.Name).Scan(&exists); err != nil {
			return fmt.Errorf("check team name: %w", err)
		}
		if exists {
			return ports.ErrTeamNameTaken
		}
		if err := q.QueryRow(txCtx, `
			INSERT INTO teams (organization_id, name, is_default, created_at)
			VALUES ($1, $2, FALSE, $3)
			RETURNING id
		`, p.OrgID, p.Name, p.Now).Scan(&teamID); err != nil {
			return fmt.Errorf("insert team: %w", err)
		}
		if _, err := q.Exec(txCtx, `
			INSERT INTO team_members (team_id, user_id, created_at)
			VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING
		`, teamID, p.ActorUserID, p.Now); err != nil {
			return fmt.Errorf("add team creator: %w", err)
		}
		uid := p.ActorUserID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, "team.create", "team", &teamID, map[string]any{
			"organization_id": p.OrgID,
			"name":            p.Name,
		}); err != nil {
			return fmt.Errorf("audit team.create: %w", err)
		}
		return nil
	})
	return teamID, err
}

// GetTeamSummary loads the organization ID and name of a team.
func (r *UIRepo) GetTeamSummary(ctx context.Context, teamID int64) (ports.UITeamSummary, error) {
	out := ports.UITeamSummary{ID: teamID}
	err := r.q(ctx).QueryRow(ctx, `
		SELECT organization_id, name FROM teams WHERE id = $1
	`, teamID).Scan(&out.OrganizationID, &out.Name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UITeamSummary{}, domain.ErrNotFound
		}
		return ports.UITeamSummary{}, fmt.Errorf("load team %d: %w", teamID, err)
	}
	return out, nil
}

// DeleteTeamTx locks the team, verifies it has no threads, detaches invitations, deletes related rows, and audits.
func (r *UIRepo) DeleteTeamTx(ctx context.Context, teamID, orgID, actorUserID int64, teamName string, now time.Time) (ports.DeleteTeamTxResult, error) {
	var out ports.DeleteTeamTxResult
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var lockedID int64
		if err := q.QueryRow(txCtx, `
			SELECT id FROM teams WHERE id = $1 FOR UPDATE
		`, teamID).Scan(&lockedID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				out.NotFound = true
				return nil
			}
			return fmt.Errorf("lock team %d: %w", teamID, err)
		}
		if err := q.QueryRow(txCtx, `
			SELECT COUNT(*) FROM threads WHERE team_id = $1
		`, teamID).Scan(&out.ThreadCount); err != nil {
			return fmt.Errorf("count team threads: %w", err)
		}
		if out.ThreadCount > 0 {
			return nil
		}
		// Clear invitation references (revoking any still-pending invitations targeting this team).
		if _, err := q.Exec(txCtx, `
			UPDATE invitations
			SET team_id = NULL,
			    revoked_at = CASE WHEN used_at IS NULL AND revoked_at IS NULL THEN $2::timestamptz ELSE revoked_at END
			WHERE team_id = $1
		`, teamID, now); err != nil {
			return fmt.Errorf("detach team invitations: %w", err)
		}
		if _, err := q.Exec(txCtx, `DELETE FROM availabilities WHERE team_id = $1`, teamID); err != nil {
			return fmt.Errorf("delete team availabilities: %w", err)
		}
		if _, err := q.Exec(txCtx, `DELETE FROM team_members WHERE team_id = $1`, teamID); err != nil {
			return fmt.Errorf("delete team members: %w", err)
		}
		if _, err := q.Exec(txCtx, `DELETE FROM teams WHERE id = $1`, teamID); err != nil {
			return fmt.Errorf("delete team: %w", err)
		}
		uid := actorUserID
		id := teamID
		if err := r.insertInvitationAuditLog(txCtx, now, &uid, "team.delete", "team", &id, map[string]any{
			"organization_id": orgID,
			"name":            teamName,
		}); err != nil {
			return fmt.Errorf("audit team.delete: %w", err)
		}
		return nil
	})
	return out, err
}

func nullableStringPtrValue(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
