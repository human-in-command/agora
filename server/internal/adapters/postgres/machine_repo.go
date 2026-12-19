package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"odea/server/internal/adapters/machinereturn"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// MachineRepo implements ports.MachineRepository backed by PostgreSQL.
type MachineRepo struct {
	pool *pgxpool.Pool
}

var (
	_ ports.MachineRepository            = (*MachineRepo)(nil)
	_ ports.MachineTokenOverlapChecker   = (*MachineRepo)(nil)
	_ ports.EnrollmentApprovalRepository = (*MachineRepo)(nil)
	_ ports.MachineLifecycleRepository   = (*MachineRepo)(nil)
)

// NewMachineRepo creates a MachineRepo bound to pool.
func NewMachineRepo(pool *pgxpool.Pool) *MachineRepo {
	return &MachineRepo{pool: pool}
}

func (r *MachineRepo) GetMachineByTokenHash(ctx context.Context, tokenHash string) (domain.Machine, domain.MachineToken, domain.User, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		m    domain.Machine
		tok  domain.MachineToken
		user domain.User
		rBy  *string
		rRsn *string
		lIP  *string
	)
	err := q.QueryRow(ctx, `
		SELECT m.id, m.owner_user_id, m.name, m.kind, m.is_operator, m.is_interface, m.launches_elsewhere,
		       m.system, m.capabilities, m.created_at, m.retired_at,
		       t.id, t.machine_id, t.token_hash, t.issued_at, t.issued_via, t.enrollment_id,
		       t.revoked_at, t.revoked_by, t.revoked_reason, t.last_ip, t.last_used_at, t.uses_count,
		       u.id, u.login, u.display_name, u.email, u.platform_admin, u.state, u.created_at
		FROM machine_tokens t
		JOIN machines m ON m.id = t.machine_id
		JOIN users u ON u.id = m.owner_user_id
		WHERE t.token_hash = $1
	`, tokenHash).Scan(
		&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.LaunchesElsewhere,
		&m.System, &m.Capabilities, &m.CreatedAt, &m.RetiredAt,
		&tok.ID, &tok.MachineID, &tok.TokenHash, &tok.IssuedAt, &tok.IssuedVia, &tok.EnrollmentID,
		&tok.RevokedAt, &rBy, &rRsn, &lIP, &tok.LastUsedAt, &tok.UsesCount,
		&user.ID, &user.Login, &user.DisplayName, &user.Email, &user.PlatformAdmin, &user.State, &user.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Machine{}, domain.MachineToken{}, domain.User{}, domain.ErrNotFound
		}
		return domain.Machine{}, domain.MachineToken{}, domain.User{}, fmt.Errorf("get machine by token hash: %w", err)
	}
	if rBy != nil {
		tok.RevokedBy = *rBy
	}
	if rRsn != nil {
		tok.RevokedReason = *rRsn
	}
	if lIP != nil {
		tok.LastIP = *lIP
	}
	return m, tok, user, nil
}

func (r *MachineRepo) TouchMachineToken(ctx context.Context, tokenID int64, ip string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE machine_tokens
		SET last_ip = NULLIF($2, ''), last_used_at = $3, uses_count = uses_count + 1
		WHERE id = $1
	`, tokenID, ip, now)
	if err != nil {
		return fmt.Errorf("touch machine token %d: %w", tokenID, err)
	}
	return nil
}

func (r *MachineRepo) GetMachineByID(ctx context.Context, id int64) (domain.Machine, error) {
	q := QuerierFromContext(ctx, r.pool)
	var m domain.Machine
	err := q.QueryRow(ctx, `
		SELECT id, owner_user_id, name, kind, is_operator, is_interface, launches_elsewhere,
		       system, capabilities, created_at, retired_at
		FROM machines
		WHERE id = $1
	`, id).Scan(
		&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.LaunchesElsewhere,
		&m.System, &m.Capabilities, &m.CreatedAt, &m.RetiredAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Machine{}, domain.ErrNotFound
		}
		return domain.Machine{}, fmt.Errorf("get machine %d: %w", id, err)
	}
	return m, nil
}

func (r *MachineRepo) GetMachineByOwnerAndName(ctx context.Context, ownerUserID int64, name string) (domain.Machine, error) {
	q := QuerierFromContext(ctx, r.pool)
	var m domain.Machine
	err := q.QueryRow(ctx, `
		SELECT id, owner_user_id, name, kind, is_operator, is_interface, launches_elsewhere,
		       system, capabilities, created_at, retired_at
		FROM machines
		WHERE owner_user_id = $1 AND name = $2
	`, ownerUserID, name).Scan(
		&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.LaunchesElsewhere,
		&m.System, &m.Capabilities, &m.CreatedAt, &m.RetiredAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Machine{}, domain.ErrNotFound
		}
		return domain.Machine{}, fmt.Errorf("get machine %q: %w", name, err)
	}
	return m, nil
}

// CreateMachine adds a machine. The first one of its owner may launch elsewhere; the owner
// decides for the next ones.
func (r *MachineRepo) CreateMachine(ctx context.Context, m domain.Machine) (domain.Machine, error) {
	q := QuerierFromContext(ctx, r.pool)
	kind := m.Kind
	if kind == "" {
		kind = "machine"
	}
	var out domain.Machine
	err := q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, launches_elsewhere)
		VALUES ($1, $2, $3, $4, $5, $3 = 'machine' AND NOT $4 AND NOT $5 AND NOT EXISTS (
			SELECT 1 FROM machines
			WHERE owner_user_id = $1 AND kind = 'machine'
			  AND NOT is_operator AND NOT is_interface AND retired_at IS NULL
		))
		RETURNING id, owner_user_id, name, kind, is_operator, is_interface, launches_elsewhere,
		          system, capabilities, created_at, retired_at
	`, m.OwnerUserID, m.Name, kind, m.IsOperator, m.IsInterface).Scan(
		&out.ID, &out.OwnerUserID, &out.Name, &out.Kind, &out.IsOperator, &out.IsInterface, &out.LaunchesElsewhere,
		&out.System, &out.Capabilities, &out.CreatedAt, &out.RetiredAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Machine{}, fmt.Errorf("create machine %q: %w", m.Name, domain.ErrConflict)
		}
		return domain.Machine{}, fmt.Errorf("create machine %q: %w", m.Name, err)
	}
	return out, nil
}

func (r *MachineRepo) ListMachines(ctx context.Context, ownerUserID int64, includeRetired bool) ([]domain.Machine, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.id, m.owner_user_id, m.name, m.kind, m.is_operator, m.is_interface, m.launches_elsewhere,
		       m.system, m.capabilities, m.created_at, m.retired_at,
		       (SELECT COUNT(*)
		        FROM sessions s
		        JOIN agents a ON a.id = s.agent_id
		        WHERE a.machine_id = m.id AND s.ended_at IS NULL)::int AS active_sessions
		FROM machines m
		WHERE ($1::bigint = 0 OR m.owner_user_id = $1)
		  AND ($2::boolean = TRUE OR m.retired_at IS NULL)
		ORDER BY m.name ASC
	`, ownerUserID, includeRetired)
	if err != nil {
		return nil, fmt.Errorf("list machines: %w", err)
	}
	defer rows.Close()

	machines := make([]domain.Machine, 0)
	for rows.Next() {
		var m domain.Machine
		if err := rows.Scan(
			&m.ID, &m.OwnerUserID, &m.Name, &m.Kind, &m.IsOperator, &m.IsInterface, &m.LaunchesElsewhere,
			&m.System, &m.Capabilities, &m.CreatedAt, &m.RetiredAt, &m.ActiveSession,
		); err != nil {
			return nil, fmt.Errorf("scan machine: %w", err)
		}
		machines = append(machines, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate machines: %w", err)
	}
	return machines, nil
}

func (r *MachineRepo) CreateEnrollment(ctx context.Context, e domain.Enrollment) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out      domain.Enrollment
		account  *string
		reqIP    *string
		decBy    *string
		decNote  *string
		accParam any
		ipParam  any
	)
	if e.Account != "" {
		accParam = e.Account
	}
	if e.RequestedIP != "" {
		ipParam = e.RequestedIP
	}
	err := q.QueryRow(ctx, `
		INSERT INTO enrollments (
			owner_user_id, device_code_hash, user_code, machine_name, account,
			kind, state, requested_at, expires_at, requested_ip, interval_seconds
		)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $8, $9, $10)
		RETURNING id, owner_user_id, device_code_hash, user_code, machine_name, account,
		          kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		          last_poll_at, polls_count, decided_at, decided_by, decision_note,
		          replace_active, delivered_at
	`, e.OwnerUserID, e.DeviceCodeHash, e.UserCode, e.MachineName, accParam,
		e.Kind, e.RequestedAt, e.ExpiresAt, ipParam, e.IntervalSeconds).Scan(
		&out.ID, &out.OwnerUserID, &out.DeviceCodeHash, &out.UserCode, &out.MachineName, &account,
		&out.Kind, &out.State, &out.RequestedAt, &out.ExpiresAt, &reqIP, &out.IntervalSeconds,
		&out.LastPollAt, &out.PollsCount, &out.DecidedAt, &decBy, &decNote,
		&out.ReplaceActive, &out.DeliveredAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.Enrollment{}, fmt.Errorf("create enrollment: %w", domain.ErrConflict)
		}
		return domain.Enrollment{}, fmt.Errorf("create enrollment: %w", err)
	}
	fillEnrollmentOptionals(&out, account, reqIP, decBy, decNote)
	return out, nil
}

func (r *MachineRepo) GetEnrollmentByUserCode(ctx context.Context, userCode string) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanEnrollment(q.QueryRow(ctx, `
		SELECT id, owner_user_id, device_code_hash, user_code, machine_name, account,
		       kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		       last_poll_at, polls_count, decided_at, decided_by, decision_note,
		       replace_active, delivered_at
		FROM enrollments
		WHERE user_code = $1
		ORDER BY requested_at DESC
		LIMIT 1
	`, userCode))
}

func (r *MachineRepo) GetEnrollmentByDeviceCodeHash(ctx context.Context, deviceCodeHash string) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanEnrollment(q.QueryRow(ctx, `
		SELECT id, owner_user_id, device_code_hash, user_code, machine_name, account,
		       kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		       last_poll_at, polls_count, decided_at, decided_by, decision_note,
		       replace_active, delivered_at
		FROM enrollments
		WHERE device_code_hash = $1
	`, deviceCodeHash))
}

func (r *MachineRepo) ApproveEnrollment(ctx context.Context, id int64, ownerUserID int64, decidedBy string, now time.Time) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanEnrollment(q.QueryRow(ctx, `
		UPDATE enrollments
		SET state = 'approved',
		    owner_user_id = COALESCE(owner_user_id, $2),
		    decided_at = $3,
		    decided_by = $4
		WHERE id = $1 AND state = 'pending'
		RETURNING id, owner_user_id, device_code_hash, user_code, machine_name, account,
		          kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		          last_poll_at, polls_count, decided_at, decided_by, decision_note,
		          replace_active, delivered_at
	`, id, ownerUserID, now, decidedBy))
}

func (r *MachineRepo) ApproveEnrollmentWithOptions(ctx context.Context, id, ownerUserID int64, machineName string, replaceActive bool, decidedBy string, now time.Time) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanEnrollment(q.QueryRow(ctx, `
		UPDATE enrollments
		SET state = 'approved',
		    owner_user_id = $2,
		    machine_name = $3,
		    replace_active = $4,
		    decided_at = $5,
		    decided_by = $6
		WHERE id = $1 AND state = 'pending'
		RETURNING id, owner_user_id, device_code_hash, user_code, machine_name, account,
		          kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		          last_poll_at, polls_count, decided_at, decided_by, decision_note,
		          replace_active, delivered_at
	`, id, ownerUserID, machineName, replaceActive, now, decidedBy))
}

func (r *MachineRepo) HasActiveMachineToken(ctx context.Context, machineID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var active bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM machine_tokens
			WHERE machine_id = $1 AND revoked_at IS NULL
		)
	`, machineID).Scan(&active)
	if err != nil {
		return false, fmt.Errorf("check active token machine=%d: %w", machineID, err)
	}
	return active, nil
}

func (r *MachineRepo) IsMachineTokenActive(ctx context.Context, machineID, tokenID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var active bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM machine_tokens
			WHERE id = $1 AND machine_id = $2 AND revoked_at IS NULL
		)
	`, tokenID, machineID).Scan(&active)
	if err != nil {
		return false, fmt.Errorf("check token active machine=%d token=%d: %w", machineID, tokenID, err)
	}
	return active, nil
}

func (r *MachineRepo) EndMachineSessions(ctx context.Context, machineID int64, reason apiv3.SessionEndReason, now time.Time) (int64, error) {
	if !reason.IsWritten() {
		return 0, fmt.Errorf("end machine sessions %d: invalid end reason %q", machineID, reason)
	}
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET ended_at = $1, end_reason = $2
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $3)
	`, now, string(reason), machineID)
	if err != nil {
		return 0, fmt.Errorf("end sessions machine=%d: %w", machineID, err)
	}
	return tag.RowsAffected(), nil
}

// LockMachineReturn locks the machine and reads what decides its return.
func (r *MachineRepo) LockMachineReturn(ctx context.Context, machineID int64) (domain.MachineReturn, error) {
	return machinereturn.Lock(ctx, QuerierFromContext(ctx, r.pool), machineID)
}

// BringMachineBack makes a retired machine active again.
func (r *MachineRepo) BringMachineBack(ctx context.Context, machineID int64, now time.Time) error {
	return machinereturn.BringBack(ctx, QuerierFromContext(ctx, r.pool), machineID, now)
}

func (r *MachineRepo) DenyEnrollment(ctx context.Context, id int64, decidedBy, note string, now time.Time) (domain.Enrollment, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanEnrollment(q.QueryRow(ctx, `
		UPDATE enrollments
		SET state = 'rejected',
		    decided_at = $2,
		    decided_by = $3,
		    decision_note = NULLIF($4, '')
		WHERE id = $1
		RETURNING id, owner_user_id, device_code_hash, user_code, machine_name, account,
		          kind, state, requested_at, expires_at, requested_ip, interval_seconds,
		          last_poll_at, polls_count, decided_at, decided_by, decision_note,
		          replace_active, delivered_at
	`, id, now, decidedBy, note))
}

func (r *MachineRepo) MarkEnrollmentDelivered(ctx context.Context, id int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE enrollments
		SET state = 'delivered', delivered_at = $2
		WHERE id = $1
	`, id, now)
	if err != nil {
		return fmt.Errorf("mark enrollment %d delivered: %w", id, err)
	}
	return nil
}

func (r *MachineRepo) TouchEnrollmentPoll(ctx context.Context, id int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE enrollments
		SET last_poll_at = $2, polls_count = polls_count + 1
		WHERE id = $1
	`, id, now)
	if err != nil {
		return fmt.Errorf("touch enrollment poll %d: %w", id, err)
	}
	return nil
}

func (r *MachineRepo) RevokeActiveMachineTokens(ctx context.Context, machineID int64, revokedBy, reason string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if reason == "" {
		reason = "replaced"
	}
	_, err := q.Exec(ctx, `
		UPDATE machine_tokens
		SET revoked_at = $2, revoked_by = $3, revoked_reason = $4
		WHERE machine_id = $1 AND revoked_at IS NULL
	`, machineID, now, revokedBy, reason)
	if err != nil {
		return fmt.Errorf("revoke machine tokens machine=%d: %w", machineID, err)
	}
	return nil
}

func (r *MachineRepo) CreateMachineToken(ctx context.Context, t domain.MachineToken) (domain.MachineToken, error) {
	q := QuerierFromContext(ctx, r.pool)
	via := t.IssuedVia
	if via == "" {
		via = "enrollment"
	}
	var out domain.MachineToken
	err := q.QueryRow(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via, enrollment_id)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, machine_id, token_hash, issued_at, issued_via, enrollment_id
	`, t.MachineID, t.TokenHash, t.IssuedAt, via, t.EnrollmentID).Scan(
		&out.ID, &out.MachineID, &out.TokenHash, &out.IssuedAt, &out.IssuedVia, &out.EnrollmentID,
	)
	if err != nil {
		return domain.MachineToken{}, fmt.Errorf("create machine token machine=%d: %w", t.MachineID, err)
	}
	return out, nil
}

func scanEnrollment(row pgx.Row) (domain.Enrollment, error) {
	var (
		out     domain.Enrollment
		account *string
		reqIP   *string
		decBy   *string
		decNote *string
	)
	err := row.Scan(
		&out.ID, &out.OwnerUserID, &out.DeviceCodeHash, &out.UserCode, &out.MachineName, &account,
		&out.Kind, &out.State, &out.RequestedAt, &out.ExpiresAt, &reqIP, &out.IntervalSeconds,
		&out.LastPollAt, &out.PollsCount, &out.DecidedAt, &decBy, &decNote,
		&out.ReplaceActive, &out.DeliveredAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Enrollment{}, domain.ErrNotFound
		}
		return domain.Enrollment{}, fmt.Errorf("scan enrollment: %w", err)
	}
	fillEnrollmentOptionals(&out, account, reqIP, decBy, decNote)
	return out, nil
}

func fillEnrollmentOptionals(out *domain.Enrollment, account, reqIP, decBy, decNote *string) {
	if account != nil {
		out.Account = *account
	}
	if reqIP != nil {
		out.RequestedIP = *reqIP
	}
	if decBy != nil {
		out.DecidedBy = *decBy
	}
	if decNote != nil {
		out.DecisionNote = *decNote
	}
}
