package postgres

// Orchestration runtime permissions: permission requests and audit, reconnect
// streams and machine tokens.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strconv"
	"strings"
	"time"
)

func (r *OrchestrationRepo) UpsertPermissionRequest(ctx context.Context, pr domain.PermissionRequest) (domain.PermissionRequest, error) {
	q := QuerierFromContext(ctx, r.pool)
	opts := pr.Options
	if len(opts) == 0 {
		opts = []byte("[]")
	}
	row := q.QueryRow(ctx, `
		INSERT INTO permission_requests (
			request_id, machine_id, session_id, kind, tool, input, input_truncated,
			input_sha256, options, state, since, expires_on, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'open', $10, $11, $12, $12)
		ON CONFLICT (request_id) DO NOTHING
		RETURNING id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
		          input_sha256, options, state, decision, reason, decided_by,
		          since, expires_on, decided_at, created_at, updated_at
	`, pr.RequestID, pr.MachineID, pr.SessionID, pr.Kind, pr.Tool, nullableJSON(pr.Input),
		pr.InputTruncated, nullableText(pr.InputSHA256), opts, pr.Since, pr.ExpiresOn, pr.UpdatedAt)
	created, err := scanPermissionRequest(row)
	if err == nil {
		return created, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.PermissionRequest{}, err
	}

	existingRow := q.QueryRow(ctx, `
		SELECT id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
		       input_sha256, options, state, decision, reason, decided_by,
		       since, expires_on, decided_at, created_at, updated_at
		FROM permission_requests
		WHERE request_id = $1
	`, pr.RequestID)
	existing, err := scanPermissionRequest(existingRow)
	if err != nil {
		return domain.PermissionRequest{}, err
	}
	if existing.MachineID != pr.MachineID || existing.SessionID != pr.SessionID || existing.InputSHA256 != pr.InputSHA256 {
		return domain.PermissionRequest{}, domain.ErrConflict
	}
	return existing, nil
}

func (r *OrchestrationRepo) GetPermissionRequest(ctx context.Context, requestRef string) (domain.PermissionRequest, error) {
	q := QuerierFromContext(ctx, r.pool)
	if numID, err := strconv.ParseInt(requestRef, 10, 64); err == nil && numID > 0 {
		row := q.QueryRow(ctx, `
			SELECT id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
			       input_sha256, options, state, decision, reason, decided_by,
			       since, expires_on, decided_at, created_at, updated_at
			FROM permission_requests
			WHERE request_id = $1 OR id = $2
			LIMIT 1
		`, requestRef, numID)
		return scanPermissionRequest(row)
	}
	row := q.QueryRow(ctx, `
		SELECT id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
		       input_sha256, options, state, decision, reason, decided_by,
		       since, expires_on, decided_at, created_at, updated_at
		FROM permission_requests
		WHERE request_id = $1
	`, requestRef)
	return scanPermissionRequest(row)
}

func (r *OrchestrationRepo) GetPermissionOwner(ctx context.Context, requestRef string) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerUserID int64
	var err error
	if numID, parseErr := strconv.ParseInt(requestRef, 10, 64); parseErr == nil && numID > 0 {
		err = q.QueryRow(ctx, `
			SELECT m.owner_user_id
			FROM permission_requests pr
			JOIN machines m ON m.id = pr.machine_id
			WHERE pr.request_id = $1 OR pr.id = $2
			LIMIT 1
		`, requestRef, numID).Scan(&ownerUserID)
	} else {
		err = q.QueryRow(ctx, `
			SELECT m.owner_user_id
			FROM permission_requests pr
			JOIN machines m ON m.id = pr.machine_id
			WHERE pr.request_id = $1
		`, requestRef).Scan(&ownerUserID)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get owner for permission %q: %w", requestRef, err)
	}
	return ownerUserID, nil
}

func (r *OrchestrationRepo) GetMachineOwnership(ctx context.Context, machineID int64) (int64, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		ownerUserID int64
		retired     bool
	)
	err := q.QueryRow(ctx, `
		SELECT owner_user_id, (retired_at IS NOT NULL)
		FROM machines
		WHERE id = $1
	`, machineID).Scan(&ownerUserID, &retired)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, domain.ErrNotFound
		}
		return 0, false, fmt.Errorf("get ownership for machine %d: %w", machineID, err)
	}
	return ownerUserID, retired, nil
}

func (r *OrchestrationRepo) DecidePermissionRequest(ctx context.Context, requestID, state, decision, reason, decidedBy string, now time.Time) (domain.PermissionRequest, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		UPDATE permission_requests
		SET state = $2,
		    decision = $3,
		    reason = $4,
		    decided_by = $5,
		    decided_at = $6,
		    updated_at = $6,
		    input = NULL
		WHERE request_id = $1
		  AND state = 'open'
		RETURNING id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
		          input_sha256, options, state, decision, reason, decided_by,
		          since, expires_on, decided_at, created_at, updated_at
	`, requestID, state, nullableText(decision), nullableText(reason), nullableText(decidedBy), now)
	pr, err := scanPermissionRequest(row)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.PermissionRequest{}, domain.ErrConflict
	}
	return pr, err
}

func (r *OrchestrationRepo) ClosePermissionRequest(ctx context.Context, requestID string, machineID int64, state, reason string, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE permission_requests
		SET state = $3,
		    reason = COALESCE($4, reason),
		    decided_at = COALESCE(decided_at, $5),
		    updated_at = $5,
		    input = NULL
		WHERE request_id = $1
		  AND machine_id = $2
		  AND state = 'open'
	`, requestID, machineID, state, nullableText(reason), now)
	if err != nil {
		return false, fmt.Errorf("close permission request %q: %w", requestID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *OrchestrationRepo) RecordAuditLog(ctx context.Context, entry domain.AuditLogEntry) error {
	q := QuerierFromContext(ctx, r.pool)
	actorKind := strings.TrimSpace(entry.ActorKind)
	if actorKind == "" {
		actorKind = "service"
	}
	if actorKind == "user" && (entry.ActorUserID == nil || *entry.ActorUserID <= 0) {
		actorKind = "service"
	}
	if actorKind == "agent" && (entry.ActorAgentID == nil || *entry.ActorAgentID <= 0) {
		actorKind = "service"
	}
	at := entry.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := q.Exec(ctx, `
		INSERT INTO audit_log (
			at, actor_kind, actor_user_id, actor_agent_id, actor_session_id,
			on_behalf_of_user_id, action, object_type, object_id, details
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`, at, actorKind, entry.ActorUserID, entry.ActorAgentID, entry.ActorSessionID,
		entry.OnBehalfOfUserID, entry.Action, nullableText(entry.ObjectType), entry.ObjectID,
		nullableJSON(entry.Details))
	if err != nil {
		return fmt.Errorf("record audit log %q: %w", entry.Action, err)
	}
	return nil
}

func scanPermissionRequest(row rowScanner) (domain.PermissionRequest, error) {
	var (
		pr        domain.PermissionRequest
		sha       *string
		decision  *string
		reason    *string
		decidedBy *string
	)
	err := row.Scan(
		&pr.ID, &pr.RequestID, &pr.MachineID, &pr.SessionID, &pr.Kind, &pr.Tool,
		&pr.Input, &pr.InputTruncated, &sha, &pr.Options, &pr.State,
		&decision, &reason, &decidedBy,
		&pr.Since, &pr.ExpiresOn, &pr.DecidedAt, &pr.CreatedAt, &pr.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.PermissionRequest{}, domain.ErrNotFound
		}
		return domain.PermissionRequest{}, fmt.Errorf("scan permission request: %w", err)
	}
	if sha != nil {
		pr.InputSHA256 = *sha
	}
	if decision != nil {
		pr.Decision = *decision
	}
	if reason != nil {
		pr.Reason = *reason
	}
	if decidedBy != nil {
		pr.DecidedBy = *decidedBy
	}
	return pr, nil
}

func (r *OrchestrationRepo) UpsertReconnectStream(ctx context.Context, rs domain.ReconnectStream) (domain.ReconnectStream, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		INSERT INTO reconnect_streams (
			id, machine_id, owner_user_id, tool, step, url, user_code,
			awaiting_code, code, message, created_at, updated_at, finished_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULL, $9, $10, $10, $11)
		ON CONFLICT (id) DO UPDATE
		SET step = EXCLUDED.step,
		    url = COALESCE(EXCLUDED.url, reconnect_streams.url),
		    user_code = COALESCE(EXCLUDED.user_code, reconnect_streams.user_code),
		    awaiting_code = EXCLUDED.awaiting_code,
		    code = NULL,
		    message = COALESCE(EXCLUDED.message, reconnect_streams.message),
		    updated_at = EXCLUDED.updated_at,
		    finished_at = COALESCE(EXCLUDED.finished_at, reconnect_streams.finished_at)
		RETURNING id, machine_id, owner_user_id, tool, step, url, user_code,
		          awaiting_code, code, message, created_at, updated_at, finished_at
	`, rs.ID, rs.MachineID, rs.OwnerUserID, rs.Tool, rs.Step,
		nullableText(rs.URL), nullableText(rs.UserCode), rs.AwaitingCode,
		nullableText(rs.Message), rs.UpdatedAt, rs.FinishedAt)
	return scanReconnectStream(row)
}

func (r *OrchestrationRepo) GetActiveReconnectStreamForMachine(ctx context.Context, machineID int64) (domain.ReconnectStream, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		SELECT rs.id, rs.machine_id, rs.owner_user_id, rs.tool, rs.step, rs.url, rs.user_code,
		       rs.awaiting_code, rs.code, rs.message, rs.created_at, rs.updated_at, rs.finished_at
		FROM reconnect_streams rs
		JOIN machines m ON m.id = rs.machine_id AND m.owner_user_id = rs.owner_user_id AND m.retired_at IS NULL
		WHERE rs.machine_id = $1
		  AND rs.finished_at IS NULL
		ORDER BY rs.updated_at DESC
		LIMIT 1
	`, machineID)
	return scanReconnectStream(row)
}

func (r *OrchestrationRepo) GetReconnectStreamByID(ctx context.Context, id string) (domain.ReconnectStream, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		SELECT id, machine_id, owner_user_id, tool, step, url, user_code,
		       awaiting_code, code, message, created_at, updated_at, finished_at
		FROM reconnect_streams
		WHERE id = $1
	`, id)
	return scanReconnectStream(row)
}

func (r *OrchestrationRepo) UpdateReconnectStreamStep(
	ctx context.Context,
	id string,
	machineID int64,
	step, url, userCode string,
	awaitingCode *bool,
	message string,
	now time.Time,
) (domain.ReconnectStream, error) {
	q := QuerierFromContext(ctx, r.pool)
	var finishedAt *time.Time
	if step == "done" || step == "failed" || step == "cancelled" || step == "expired" {
		t := now
		finishedAt = &t
	}
	row := q.QueryRow(ctx, `
		UPDATE reconnect_streams
		SET step = $3,
		    url = COALESCE($4, url),
		    user_code = COALESCE($5, user_code),
		    awaiting_code = COALESCE($6, awaiting_code),
		    code = NULL,
		    message = COALESCE($7, message),
		    updated_at = $8,
		    finished_at = COALESCE($9, finished_at)
		WHERE id = $1 AND machine_id = $2
		RETURNING id, machine_id, owner_user_id, tool, step, url, user_code,
		          awaiting_code, code, message, created_at, updated_at, finished_at
	`, id, machineID, step, nullableText(url), nullableText(userCode), awaitingCode, nullableText(message), now, finishedAt)
	return scanReconnectStream(row)
}

func scanReconnectStream(row rowScanner) (domain.ReconnectStream, error) {
	var (
		rs       domain.ReconnectStream
		url      *string
		userCode *string
		code     *string
		message  *string
	)
	err := row.Scan(
		&rs.ID, &rs.MachineID, &rs.OwnerUserID, &rs.Tool, &rs.Step,
		&url, &userCode, &rs.AwaitingCode, &code, &message,
		&rs.CreatedAt, &rs.UpdatedAt, &rs.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ReconnectStream{}, domain.ErrNotFound
		}
		return domain.ReconnectStream{}, fmt.Errorf("scan reconnect stream: %w", err)
	}
	if url != nil {
		rs.URL = *url
	}
	if userCode != nil {
		rs.UserCode = *userCode
	}
	if code != nil {
		rs.Code = *code
	}
	if message != nil {
		rs.Message = *message
	}
	return rs, nil
}

func (r *OrchestrationRepo) GetActiveMachineToken(ctx context.Context, machineID int64) (domain.MachineToken, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		tok  domain.MachineToken
		rBy  *string
		rRsn *string
		lIP  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, machine_id, token_hash, issued_at, issued_via, enrollment_id,
		       revoked_at, revoked_by, revoked_reason, last_ip, last_used_at, uses_count
		FROM machine_tokens
		WHERE machine_id = $1 AND revoked_at IS NULL
		ORDER BY issued_at DESC
		LIMIT 1
	`, machineID).Scan(
		&tok.ID, &tok.MachineID, &tok.TokenHash, &tok.IssuedAt, &tok.IssuedVia, &tok.EnrollmentID,
		&tok.RevokedAt, &rBy, &rRsn, &lIP, &tok.LastUsedAt, &tok.UsesCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MachineToken{}, domain.ErrNotFound
		}
		return domain.MachineToken{}, fmt.Errorf("get active token for machine %d: %w", machineID, err)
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
	return tok, nil
}

func (r *OrchestrationRepo) GetMachineTokenByHash(ctx context.Context, machineID int64, tokenHash string) (domain.MachineToken, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		tok  domain.MachineToken
		rBy  *string
		rRsn *string
		lIP  *string
	)
	err := q.QueryRow(ctx, `
		SELECT id, machine_id, token_hash, issued_at, issued_via, enrollment_id,
		       revoked_at, revoked_by, revoked_reason, last_ip, last_used_at, uses_count
		FROM machine_tokens
		WHERE machine_id = $1 AND token_hash = $2
		LIMIT 1
	`, machineID, tokenHash).Scan(
		&tok.ID, &tok.MachineID, &tok.TokenHash, &tok.IssuedAt, &tok.IssuedVia, &tok.EnrollmentID,
		&tok.RevokedAt, &rBy, &rRsn, &lIP, &tok.LastUsedAt, &tok.UsesCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MachineToken{}, domain.ErrNotFound
		}
		return domain.MachineToken{}, fmt.Errorf("get machine token by hash for machine %d: %w", machineID, err)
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
	return tok, nil
}

func (r *OrchestrationRepo) RotateMachineToken(
	ctx context.Context,
	machineID, tokenID int64,
	newTokenHash string,
	now time.Time,
) (domain.MachineToken, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		revokedAt    *time.Time
		revokedBy    *string
		revokedRsn   *string
		enrollmentID *int64
	)
	err := q.QueryRow(ctx, `
		SELECT revoked_at, revoked_by, revoked_reason, enrollment_id
		FROM machine_tokens
		WHERE id = $1 AND machine_id = $2
		FOR UPDATE
	`, tokenID, machineID).Scan(&revokedAt, &revokedBy, &revokedRsn, &enrollmentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MachineToken{}, domain.ErrConflict
		}
		return domain.MachineToken{}, fmt.Errorf("lock machine token %d for rotation: %w", tokenID, err)
	}

	if revokedAt == nil {
		// Normal rotation: revoke the active token first so the partial unique
		// index allows inserting its successor.
		tag, err := q.Exec(ctx, `
			UPDATE machine_tokens
			SET revoked_at = $3,
			    revoked_by = $4,
			    revoked_reason = $5
			WHERE id = $1 AND machine_id = $2 AND revoked_at IS NULL
		`, tokenID, machineID, now, domain.RotationRevokedBy, domain.RotationReason(0))
		if err != nil {
			return domain.MachineToken{}, fmt.Errorf("revoke active token %d for rotation: %w", tokenID, err)
		}
		if tag.RowsAffected() != 1 {
			return domain.MachineToken{}, domain.ErrConflict
		}
	} else {
		// Interrupted-rotation catch-up: the caller authenticated with an
		// already-rotated token still in overlap; abandon its unreceived
		// successor and issue a fresh one without extending the overlap window.
		rBy, rRsn := "", ""
		if revokedBy != nil {
			rBy = *revokedBy
		}
		if revokedRsn != nil {
			rRsn = *revokedRsn
		}
		successorID, ok := domain.ParseRotationSuccessorID(rBy, rRsn)
		if !ok {
			return domain.MachineToken{}, domain.ErrConflict
		}
		var abandonedID int64
		err := q.QueryRow(ctx, `
			UPDATE machine_tokens
			SET revoked_at = $3,
			    revoked_by = $4,
			    revoked_reason = $5
			WHERE id = $1 AND machine_id = $2 AND revoked_at IS NULL
			RETURNING id
		`, successorID, machineID, now, domain.RotationAbandonedBy, "rotation token never received, replaced").Scan(&abandonedID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.MachineToken{}, domain.ErrConflict
			}
			return domain.MachineToken{}, fmt.Errorf("abandon unreceived successor token %d: %w", successorID, err)
		}
	}

	var created domain.MachineToken
	err = q.QueryRow(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via, enrollment_id)
		VALUES ($1, $2, $3, 'enrollment', $4)
		RETURNING id, machine_id, token_hash, issued_at, issued_via, enrollment_id, uses_count
	`, machineID, newTokenHash, now, enrollmentID).Scan(
		&created.ID, &created.MachineID, &created.TokenHash, &created.IssuedAt,
		&created.IssuedVia, &created.EnrollmentID, &created.UsesCount,
	)
	if err != nil {
		return domain.MachineToken{}, fmt.Errorf("insert rotated machine token: %w", err)
	}

	if _, err := q.Exec(ctx, `
		UPDATE machine_tokens
		SET revoked_reason = $3
		WHERE id = $1 AND machine_id = $2
	`, tokenID, machineID, domain.RotationReason(created.ID)); err != nil {
		return domain.MachineToken{}, fmt.Errorf("link rotated token %d to successor %d: %w", tokenID, created.ID, err)
	}

	return created, nil
}
