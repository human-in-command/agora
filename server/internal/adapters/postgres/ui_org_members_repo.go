package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UIOrgMembersRepository = (*UIRepo)(nil)

type uiWithdrawnParticipation struct {
	threadID int64
	agentID  int64
}

// GetOrgMemberByLogin resolves an organization member by normalized login.
func (r *UIRepo) GetOrgMemberByLogin(ctx context.Context, orgID int64, normLogin string) (ports.UIOrgMemberRow, error) {
	var out ports.UIOrgMemberRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT u.id, u.login, m.role FROM memberships m
		JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1 AND u.login = $2`,
		orgID, normLogin).Scan(&out.UserID, &out.Login, &out.Role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIOrgMemberRow{}, domain.ErrNotFound
		}
		return ports.UIOrgMemberRow{}, fmt.Errorf("resolve org member %q: %w", normLogin, err)
	}
	return out, nil
}

// GetUserLoginByID returns the user's login, or "" when no row exists.
func (r *UIRepo) GetUserLoginByID(ctx context.Context, userID int64) (string, error) {
	var login string
	err := r.q(ctx).QueryRow(ctx, `SELECT login FROM users WHERE id = $1`, userID).Scan(&login)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("load user login %d: %w", userID, err)
	}
	return login, nil
}

// AddTeamMemberTx adds a user to a team and audits the addition when newly inserted.
func (r *UIRepo) AddTeamMemberTx(ctx context.Context, actorUserID, teamID, targetUserID int64, exactLogin string, now time.Time) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		tag, err := r.q(txCtx).Exec(txCtx, `
			INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			teamID, targetUserID, now)
		if err != nil {
			return fmt.Errorf("insert team member: %w", err)
		}
		if tag.RowsAffected() > 0 {
			uid := actorUserID
			tid := teamID
			if err := r.insertInvitationAuditLog(txCtx, now, &uid, "team.member.add", "team", &tid, map[string]any{
				"login": exactLogin,
			}); err != nil {
				return fmt.Errorf("audit team.member.add: %w", err)
			}
		}
		return nil
	})
}

// RemoveTeamMemberTx removes a user from a team, revokes their team availabilities/participations/takes, and audits the removal.
func (r *UIRepo) RemoveTeamMemberTx(ctx context.Context, p ports.RemoveTeamMemberTxParams) ([]int64, error) {
	threadsLeft := make([]int64, 0)
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		tag, err := r.q(txCtx).Exec(txCtx, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, p.TeamID, p.TargetUserID)
		if err != nil {
			return fmt.Errorf("delete team member: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		ids, err := r.cascadeRemoveTeamMemberTx(txCtx, p)
		if err != nil {
			return err
		}
		threadsLeft = ids
		return nil
	})
	return threadsLeft, err
}

func (r *UIRepo) cascadeRemoveTeamMemberTx(ctx context.Context, p ports.RemoveTeamMemberTxParams) ([]int64, error) {
	if err := r.revokeTeamAvailabilitiesAndAuditTx(ctx, p.Now, p.ActorUserID, p.TeamID, p.TargetUserID); err != nil {
		return nil, err
	}
	threadsLeft, err := r.removeTeamParticipationsAndAnnounceTx(ctx, p.Now, p.ActorUserID, p.TeamID, p.TargetUserID)
	if err != nil {
		return nil, err
	}
	if _, err := r.q(ctx).Exec(ctx, `
		UPDATE announcement_takes tk SET released_at = $1, released_reason = 'revoked'
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE tk.agent_id = a.id AND tk.released_at IS NULL
		  AND (a.user_id = $2 OR m.owner_user_id = $2)
		  AND tk.message_id IN (SELECT message_id FROM announcements WHERE team_id = $3)`,
		p.Now, p.TargetUserID, p.TeamID); err != nil {
		return nil, fmt.Errorf("release team announcement takes: %w", err)
	}
	uid := p.ActorUserID
	tid := p.TeamID
	if err := r.insertInvitationAuditLog(ctx, p.Now, &uid, "team.member.remove", "team", &tid, map[string]any{
		"login": p.TargetLogin, "threads": threadsLeft,
	}); err != nil {
		return nil, fmt.Errorf("audit team.member.remove: %w", err)
	}
	return threadsLeft, nil
}

func (r *UIRepo) revokeTeamAvailabilitiesAndAuditTx(ctx context.Context, now time.Time, actorUserID, teamID, targetUserID int64) error {
	rows, err := r.q(ctx).Query(ctx, `
		UPDATE availabilities av SET revoked_at = $1, revoked_by = $2
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE av.agent_id = a.id AND av.team_id = $3 AND av.revoked_at IS NULL
		  AND (a.user_id = $4 OR m.owner_user_id = $4)
		RETURNING av.id, av.agent_id, av.team_id`,
		now, actorUserID, teamID, targetUserID)
	if err != nil {
		return fmt.Errorf("revoke team availabilities: %w", err)
	}
	defer rows.Close()
	return r.auditRevokedAvailabilitiesTx(ctx, now, actorUserID, rows)
}

func (r *UIRepo) removeTeamParticipationsAndAnnounceTx(ctx context.Context, now time.Time, actorUserID, teamID, targetUserID int64) ([]int64, error) {
	rows, err := r.q(ctx).Query(ctx, `
		DELETE FROM thread_participants tp
		USING threads t, agents a, machines m
		WHERE tp.thread_id = t.id AND tp.agent_id = a.id AND m.id = a.machine_id
		  AND t.team_id = $1 AND (a.user_id = $2 OR m.owner_user_id = $2)
		RETURNING tp.thread_id, tp.agent_id`,
		teamID, targetUserID)
	if err != nil {
		return nil, fmt.Errorf("remove team thread participations: %w", err)
	}
	defer rows.Close()
	pairs, ids, err := collectWithdrawnParticipations(rows)
	if err != nil {
		return nil, err
	}
	if err := r.announceWithdrawalsTx(ctx, now, actorUserID, pairs); err != nil {
		return nil, err
	}
	return ids, nil
}

// OrgDepartureTx removes a member from an organization, revokes org-scoped availabilities/participations/takes, and audits the departure.
func (r *UIRepo) OrgDepartureTx(ctx context.Context, p ports.OrgDepartureTxParams) ([]int64, error) {
	threadsLeft := make([]int64, 0)
	err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		if err := r.ensureNotLastOrgOwnerTx(txCtx, p.OrgID, p.TargetRole); err != nil {
			return err
		}
		ids, err := r.cascadeOrgDepartureTx(txCtx, p)
		if err != nil {
			return err
		}
		threadsLeft = ids
		return nil
	})
	return threadsLeft, err
}

func (r *UIRepo) ensureNotLastOrgOwnerTx(ctx context.Context, orgID int64, targetRole string) error {
	if targetRole != "owner" {
		return nil
	}
	var ownerCount int
	if err := r.q(ctx).QueryRow(ctx, `SELECT COUNT(*) FROM memberships WHERE organization_id = $1 AND role = 'owner'`, orgID).Scan(&ownerCount); err != nil {
		return fmt.Errorf("count owners: %w", err)
	}
	if ownerCount <= 1 {
		return ports.ErrLastOrgOwner
	}
	return nil
}

func (r *UIRepo) cascadeOrgDepartureTx(ctx context.Context, p ports.OrgDepartureTxParams) ([]int64, error) {
	q := r.q(ctx)
	if _, err := q.Exec(ctx, `
		DELETE FROM team_members WHERE user_id = $1 AND team_id IN (SELECT id FROM teams WHERE organization_id = $2)`,
		p.TargetUserID, p.OrgID); err != nil {
		return nil, fmt.Errorf("delete org team memberships: %w", err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM memberships WHERE organization_id = $1 AND user_id = $2`, p.OrgID, p.TargetUserID); err != nil {
		return nil, fmt.Errorf("delete org membership: %w", err)
	}
	if err := r.revokeOrgAvailabilitiesAndAuditTx(ctx, p.Now, p.ActorUserID, p.TargetUserID, p.OrgID); err != nil {
		return nil, err
	}
	threadsLeft, err := r.removeOrgParticipationsAndAnnounceTx(ctx, p.Now, p.ActorUserID, p.OrgID, p.TargetUserID)
	if err != nil {
		return nil, err
	}
	if _, err := q.Exec(ctx, `
		UPDATE announcement_takes tk SET released_at = $1, released_reason = 'revoked'
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE tk.agent_id = a.id AND tk.released_at IS NULL
		  AND (a.user_id = $2 OR m.owner_user_id = $2)
		  AND tk.message_id IN (
			  SELECT an.message_id FROM announcements an
			  JOIN teams tm ON tm.id = an.team_id WHERE tm.organization_id = $3
		  )`,
		p.Now, p.TargetUserID, p.OrgID); err != nil {
		return nil, fmt.Errorf("release org announcement takes: %w", err)
	}
	action := "membership.remove"
	if p.TargetUserID == p.ActorUserID {
		action = "membership.leave"
	}
	uid := p.ActorUserID
	oid := p.OrgID
	if err := r.insertInvitationAuditLog(ctx, p.Now, &uid, action, "organization", &oid, map[string]any{
		"login": p.TargetLogin, "role": p.TargetRole, "threads": threadsLeft,
	}); err != nil {
		return nil, fmt.Errorf("audit %s: %w", action, err)
	}
	return threadsLeft, nil
}

func (r *UIRepo) revokeOrgAvailabilitiesAndAuditTx(ctx context.Context, now time.Time, actorUserID, targetUserID, orgID int64) error {
	rows, err := r.q(ctx).Query(ctx, `
		UPDATE availabilities av SET revoked_at = $1, revoked_by = $2
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE av.agent_id = a.id AND av.revoked_at IS NULL
		  AND (a.user_id = $3 OR m.owner_user_id = $3)
		  AND av.team_id IN (SELECT id FROM teams WHERE organization_id = $4)
		RETURNING av.id, av.agent_id, av.team_id`,
		now, actorUserID, targetUserID, orgID)
	if err != nil {
		return fmt.Errorf("revoke org availabilities: %w", err)
	}
	defer rows.Close()
	return r.auditRevokedAvailabilitiesTx(ctx, now, actorUserID, rows)
}

func (r *UIRepo) removeOrgParticipationsAndAnnounceTx(ctx context.Context, now time.Time, actorUserID, orgID, targetUserID int64) ([]int64, error) {
	rows, err := r.q(ctx).Query(ctx, `
		DELETE FROM thread_participants tp
		USING threads t, teams tm, agents a, machines m
		WHERE tp.thread_id = t.id AND t.team_id = tm.id AND tp.agent_id = a.id AND m.id = a.machine_id
		  AND tm.organization_id = $1 AND (a.user_id = $2 OR m.owner_user_id = $2)
		RETURNING tp.thread_id, tp.agent_id`,
		orgID, targetUserID)
	if err != nil {
		return nil, fmt.Errorf("remove org thread participations: %w", err)
	}
	defer rows.Close()
	pairs, ids, err := collectWithdrawnParticipations(rows)
	if err != nil {
		return nil, err
	}
	if err := r.announceWithdrawalsTx(ctx, now, actorUserID, pairs); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetOrgAccountStateTarget loads a target user's organization-scoped account state metadata.
func (r *UIRepo) GetOrgAccountStateTarget(ctx context.Context, orgID int64, normLogin string) (ports.UIOrgAccountStateRow, error) {
	var out ports.UIOrgAccountStateRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT u.id, u.login, u.platform_admin,
		       (SELECT m.role FROM memberships m WHERE m.organization_id = $1 AND m.user_id = u.id),
		       EXISTS(SELECT 1 FROM invitations i WHERE i.organization_id = $1 AND i.used_by_user_id = u.id),
		       (SELECT COUNT(*) FROM memberships m2 WHERE m2.user_id = u.id AND m2.organization_id <> $1)
		FROM users u WHERE u.login = $2`,
		orgID, normLogin).Scan(&out.UserID, &out.Login, &out.PlatformAdmin, &out.Role, &out.InvitedHere, &out.OtherOrgsCount)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIOrgAccountStateRow{}, domain.ErrNotFound
		}
		return ports.UIOrgAccountStateRow{}, fmt.Errorf("load account %q: %w", normLogin, err)
	}
	return out, nil
}

// SetOrgAccountStateTx updates a user's active/suspended state, revokes UI sessions when suspending, and records an audit entry.
func (r *UIRepo) SetOrgAccountStateTx(ctx context.Context, p ports.SetOrgAccountStateTxParams) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		if p.TargetState != "active" && p.TargetRole != nil && (*p.TargetRole == "owner" || *p.TargetRole == "admin") {
			var otherManagers int
			if err := q.QueryRow(txCtx, `
				SELECT COUNT(*) FROM memberships m JOIN users u ON u.id = m.user_id
				WHERE m.organization_id = $1 AND m.role IN ('owner', 'admin') AND u.state = 'active' AND u.id <> $2`,
				p.OrgID, p.TargetUserID).Scan(&otherManagers); err != nil {
				return fmt.Errorf("count active managers: %w", err)
			}
			if otherManagers < 1 {
				return ports.ErrLastActiveOrgAdmin
			}
		}

		if _, err := q.Exec(txCtx, `UPDATE users SET state = $1 WHERE id = $2`, p.TargetState, p.TargetUserID); err != nil {
			return fmt.Errorf("update user state: %w", err)
		}
		if p.TargetState != "active" {
			if _, err := q.Exec(txCtx, `DELETE FROM ui_sessions WHERE user_id = $1`, p.TargetUserID); err != nil {
				return fmt.Errorf("revoke ui sessions: %w", err)
			}
		}
		action := "user.enable"
		if p.TargetState != "active" {
			action = "user.disable"
		}
		uid := p.ActorUserID
		tid := p.TargetUserID
		if err := r.insertInvitationAuditLog(txCtx, p.Now, &uid, action, "user", &tid, map[string]any{
			"login": p.TargetLogin, "organization_id": p.OrgID,
		}); err != nil {
			return fmt.Errorf("audit %s: %w", action, err)
		}
		return nil
	})
}

func (r *UIRepo) auditRevokedAvailabilitiesTx(ctx context.Context, now time.Time, byUserID int64, rows pgx.Rows) error {
	defer rows.Close()
	type rev struct{ id, agentID, teamID int64 }
	revs := make([]rev, 0)
	for rows.Next() {
		var item rev
		if err := rows.Scan(&item.id, &item.agentID, &item.teamID); err != nil {
			return fmt.Errorf("scan revoked availability: %w", err)
		}
		revs = append(revs, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate revoked availabilities: %w", err)
	}
	rows.Close()

	uid := byUserID
	for _, item := range revs {
		id := item.id
		if err := r.insertInvitationAuditLog(ctx, now, &uid, "availability.revoke", "availability", &id, map[string]any{
			"agent_id": item.agentID, "team_id": item.teamID,
		}); err != nil {
			return fmt.Errorf("audit availability.revoke: %w", err)
		}
	}
	return nil
}

func collectWithdrawnParticipations(rows pgx.Rows) ([]uiWithdrawnParticipation, []int64, error) {
	defer rows.Close()
	pairs := make([]uiWithdrawnParticipation, 0)
	seen := make(map[int64]struct{})
	ids := make([]int64, 0)
	for rows.Next() {
		var p uiWithdrawnParticipation
		if err := rows.Scan(&p.threadID, &p.agentID); err != nil {
			return nil, nil, fmt.Errorf("scan withdrawn participation: %w", err)
		}
		pairs = append(pairs, p)
		if _, ok := seen[p.threadID]; !ok {
			seen[p.threadID] = struct{}{}
			ids = append(ids, p.threadID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate withdrawn participations: %w", err)
	}
	rows.Close()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return pairs, ids, nil
}

func (r *UIRepo) announceWithdrawalsTx(ctx context.Context, now time.Time, byUserID int64, pairs []uiWithdrawnParticipation) error {
	if len(pairs) == 0 {
		return nil
	}
	var byLabel string
	if err := r.q(ctx).QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, byUserID).Scan(&byLabel); err != nil {
		byLabel = "an administrator"
	}
	done := make(map[[2]int64]struct{})
	for _, p := range pairs {
		key := [2]int64{p.threadID, p.agentID}
		if _, ok := done[key]; ok {
			continue
		}
		done[key] = struct{}{}
		if err := r.announceSingleWithdrawalTx(ctx, now, byLabel, p); err != nil {
			return err
		}
	}
	return nil
}

func (r *UIRepo) announceSingleWithdrawalTx(ctx context.Context, now time.Time, byLabel string, p uiWithdrawnParticipation) error {
	q := r.q(ctx)
	var (
		state, subject, agentName, teamName string
		ownerUserID, teamID, holder         *int64
		holderSession                       *int64
	)
	err := q.QueryRow(ctx, `
		SELECT t.state, t.subject, t.owner_user_id, t.team_id, COALESCE(tm.name, ''),
		       t.mandate_holder, t.mandate_session, (SELECT name FROM agents WHERE id = $2)
		FROM threads t LEFT JOIN teams tm ON tm.id = t.team_id WHERE t.id = $1`,
		p.threadID, p.agentID).Scan(&state, &subject, &ownerUserID, &teamID, &teamName, &holder, &holderSession, &agentName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("load thread %d for withdrawal line: %w", p.threadID, err)
	}
	_ = subject
	if state != "open" {
		return nil
	}
	liftMandate := holder != nil && *holder == p.agentID
	if liftMandate {
		if _, err := q.Exec(ctx, `
			UPDATE threads SET mandate_mode = 'floating', mandate_holder = NULL, mandate_since = NULL, mandate_session = NULL
			WHERE id = $1`, p.threadID); err != nil {
			return fmt.Errorf("lift mandate on thread %d: %w", p.threadID, err)
		}
	}
	content := fmt.Sprintf("%s is no longer available to %s (withdrawn by %s).", agentName, teamName, byLabel)
	if liftMandate {
		content += fmt.Sprintf(" Mandate lifted: %s, who held it, is gone. The mandate is free (floating).", agentName)
	}
	evData, _ := json.Marshal(map[string]any{
		"agent":          agentName,
		"agent_id":       p.agentID,
		"team":           teamName,
		"withdrawn_by":   byLabel,
		"mandate_lifted": liftMandate,
	})
	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, 'removed', $5, $6) RETURNING id`,
		p.threadID, ownerUserID, teamID, content, evData, now).Scan(&msgID); err != nil {
		return fmt.Errorf("write withdrawal line in thread %d: %w", p.threadID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads SET last_message_id = $2, last_activity_at = GREATEST(last_activity_at, $3) WHERE id = $1`,
		p.threadID, msgID, now); err != nil {
		return fmt.Errorf("update thread %d activity: %w", p.threadID, err)
	}
	return nil
}
