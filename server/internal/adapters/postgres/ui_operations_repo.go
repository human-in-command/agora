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

var _ ports.UIOperationsRepository = (*UIRepo)(nil)

func (r *UIRepo) ListOpenThreadPermissions(ctx context.Context, threadID, ownerUserID int64, now time.Time) ([]ports.ThreadPermissionRow, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT pr.id, pr.request_id, pr.session_id, pr.kind, COALESCE(pr.tool, ''),
		       pr.input, pr.input_truncated, COALESCE(pr.input_sha256, ''),
		       pr.options, pr.state, pr.since, pr.expires_on, pr.created_at,
		       s.code, s.role, a.name || '@' || m.name, COALESCE(a.agent_type, ''),
		       COALESCE(a.repo, ''), m.name
		FROM permission_requests pr
		JOIN sessions s ON s.id = pr.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $2
		  AND pr.state = 'open'
		  AND pr.decided_at IS NULL
		  AND s.ended_at IS NULL
		  AND (pr.expires_on IS NULL OR pr.expires_on > $3)
		  AND EXISTS (
		      SELECT 1
		      FROM thread_participants tp
		      WHERE tp.thread_id = $1
		        AND (tp.session_id = s.id OR (tp.agent_id = a.id AND tp.session_id IS NULL))
		  )
		ORDER BY COALESCE(pr.since, pr.created_at) ASC, pr.id ASC
	`, threadID, ownerUserID, now)
	if err != nil {
		return nil, fmt.Errorf("list thread permissions: %w", err)
	}
	defer rows.Close()

	var out []ports.ThreadPermissionRow
	for rows.Next() {
		var row ports.ThreadPermissionRow
		if err := rows.Scan(
			&row.ID, &row.RequestID, &row.SessionID, &row.Kind, &row.Tool,
			&row.InputRaw, &row.InputTruncated, &row.InputSHA256,
			&row.OptionsRaw, &row.State, &row.Since, &row.ExpiresOn, &row.CreatedAt,
			&row.SessionCode, &row.SessionRole, &row.Handle, &row.AgentType,
			&row.Repo, &row.Machine,
		); err != nil {
			return nil, fmt.Errorf("scan permission request: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate permission requests: %w", err)
	}
	return out, nil
}

func (r *UIRepo) ListOpenThreadSessionIDs(ctx context.Context, threadID int64) (map[int64]struct{}, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT s.id FROM sessions s
		WHERE s.ended_at IS NULL
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = $1 AND tp.agent_id = s.agent_id
		        AND (tp.session_id IS NULL OR tp.session_id = s.id)
		  )
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list open thread session ids: %w", err)
	}
	defer rows.Close()

	out := map[int64]struct{}{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan thread session id: %w", err)
		}
		out[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread session ids: %w", err)
	}
	return out, nil
}

func (r *UIRepo) EnsureReconnectTable(ctx context.Context) error {
	_, err := r.q(ctx).Exec(ctx, `
		CREATE TABLE IF NOT EXISTS reconnect_streams (
			id            TEXT PRIMARY KEY,
			owner_user_id BIGINT NOT NULL REFERENCES users(id),
			machine_id    BIGINT REFERENCES machines(id),
			card_id       BIGINT,
			tool          TEXT NOT NULL DEFAULT '',
			step          TEXT NOT NULL DEFAULT 'request',
			url           TEXT,
			user_code     TEXT,
			awaiting_code BOOLEAN NOT NULL DEFAULT FALSE,
			pasted_code   TEXT,
			message       TEXT,
			created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
			expires_at    TIMESTAMPTZ NOT NULL DEFAULT (now() + interval '15 minutes')
		);
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS card_id BIGINT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS pasted_code TEXT;
		ALTER TABLE reconnect_streams ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ DEFAULT (now() + interval '15 minutes');
	`)
	return err
}

func (r *UIRepo) OwnedActiveMachineExists(ctx context.Context, machineID, ownerUserID int64) (bool, error) {
	var owned bool
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM machines
			WHERE id = $1 AND owner_user_id = $2 AND retired_at IS NULL
		)
	`, machineID, ownerUserID).Scan(&owned); err != nil {
		return false, fmt.Errorf("verify machine ownership: %w", err)
	}
	return owned, nil
}

func (r *UIRepo) CreateReconnectStream(ctx context.Context, params ports.CreateReconnectStreamParams) error {
	_, err := r.q(ctx).Exec(ctx, `
		INSERT INTO reconnect_streams (id, owner_user_id, machine_id, card_id, tool, step, created_at, updated_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'request', $6, $6, $7)
	`, params.ID, params.OwnerUserID, params.MachineID, params.CardID, params.Tool, params.Now, params.ExpiresAt)
	if err != nil {
		return fmt.Errorf("start reconnect stream: %w", err)
	}
	return nil
}

func (r *UIRepo) GetReconnectStream(ctx context.Context, streamID string, ownerUserID int64) (ports.ReconnectStreamView, error) {
	out := ports.ReconnectStreamView{ID: streamID}
	err := r.q(ctx).QueryRow(ctx, `
		SELECT tool, step, url, user_code, awaiting_code, message, expires_at
		FROM reconnect_streams
		WHERE id = $1 AND owner_user_id = $2
	`, streamID, ownerUserID).Scan(
		&out.Tool, &out.Step, &out.URL, &out.UserCode,
		&out.AwaitingCode, &out.Message, &out.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.ReconnectStreamView{}, domain.ErrNotFound
	}
	if err != nil {
		return ports.ReconnectStreamView{}, fmt.Errorf("get reconnect %q: %w", streamID, err)
	}
	return out, nil
}

func (r *UIRepo) GetSessionForCompact(ctx context.Context, sessionID int64) (ports.CompactSessionRow, error) {
	var row ports.CompactSessionRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT s.code, s.role, a.name, m.id, COALESCE(m.owner_user_id, 0), s.ended_at,
		       sm.context_used, sm.context_max
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = $1
	`, sessionID).Scan(
		&row.Code, &row.Role, &row.AgentName, &row.MachineID,
		&row.OwnerUserID, &row.EndedAt, &row.ContextUsed, &row.ContextMax,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.CompactSessionRow{}, domain.ErrNotFound
	}
	if err != nil {
		return ports.CompactSessionRow{}, fmt.Errorf("load session for compact %d: %w", sessionID, err)
	}
	return row, nil
}

func (r *UIRepo) FindOpenCompactAction(ctx context.Context, sessionID int64) (*ports.CompactActionRow, error) {
	var row ports.CompactActionRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, type, state, requested_at, parameters
		FROM actions
		WHERE target_session_id = $1
		  AND type IN ('agora/session.compact', 'compact', 'compacter')
		  AND state IN ('requested', 'in_progress')
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&row.ID, &row.Type, &row.State, &row.RequestedAt, &row.Parameters)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find open compact action for session %d: %w", sessionID, err)
	}
	return &row, nil
}

func (r *UIRepo) CreateCompactAction(ctx context.Context, params ports.CreateCompactActionParams) (int64, error) {
	var actID int64
	err := r.q(ctx).QueryRow(ctx, `
		INSERT INTO actions (
			type, state, target_session_id, origin_thread_id,
			requester_handle, requester_kind, depth, parameters, requested_at
		)
		VALUES ($1, 'requested', $2, $3, $4, 'operator', 1, $5::jsonb, $6)
		RETURNING id
	`, params.ActionType, params.SessionID, params.OriginThreadID, params.RequesterHandle, params.Parameters, params.RequestedAt).Scan(&actID)
	if err != nil {
		return 0, fmt.Errorf("create compaction action for session %d: %w", params.SessionID, err)
	}
	return actID, nil
}
