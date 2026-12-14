package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.SessionSupportRepository = (*SessionRepo)(nil)

// ListGuestMessageMeta returns authorship and event metadata for the given message IDs.
func (r *SessionRepo) ListGuestMessageMeta(ctx context.Context, messageIDs []int64) ([]ports.GuestMessageMetaRow, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT m.id, m.kind, m.reply_to, m.event, m.event_data,
		       COALESCE(a.agent_type, ''), COALESCE(a.name, ''),
		       COALESCE(u.display_name, '')
		FROM messages m
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN users u ON u.id = a.user_id
		WHERE m.id = ANY($1::bigint[])
	`, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list guest message meta: %w", err)
	}
	defer rows.Close()

	var out []ports.GuestMessageMetaRow
	for rows.Next() {
		var row ports.GuestMessageMetaRow
		if err := rows.Scan(
			&row.ID, &row.Kind, &row.ReplyTo, &row.Event, &row.EventData,
			&row.AgentType, &row.AgentName, &row.UserDisplayName,
		); err != nil {
			return nil, fmt.Errorf("scan guest message meta: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate guest message meta: %w", err)
	}
	return out, nil
}

// ListActiveToolOutages returns disconnected tool connection records for the given machines.
func (r *SessionRepo) ListActiveToolOutages(ctx context.Context, machineIDs []int64) ([]ports.ActiveToolOutageRow, error) {
	if len(machineIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tc.machine_id, tc.tool, tc.since, tc.updated_at, m.name
		FROM tool_connections tc
		JOIN machines m ON m.id = tc.machine_id
		WHERE tc.machine_id = ANY($1::bigint[])
		  AND tc.state = 'disconnected'
	`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list active tool outages: %w", err)
	}
	defer rows.Close()

	var out []ports.ActiveToolOutageRow
	for rows.Next() {
		var row ports.ActiveToolOutageRow
		if err := rows.Scan(&row.MachineID, &row.Tool, &row.Since, &row.UpdatedAt, &row.MachineName); err != nil {
			return nil, fmt.Errorf("scan active tool outage: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active tool outages: %w", err)
	}
	return out, nil
}

// ListSessionSpawnParameters returns raw spawn action parameters for the given sessions.
func (r *SessionRepo) ListSessionSpawnParameters(ctx context.Context, sessionIDs []int64) ([]ports.SessionLaunchParamsRow, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, a.parameters
		FROM sessions s
		JOIN actions a ON a.id = s.spawn_action_id
		WHERE s.id = ANY($1::bigint[])
		  AND a.parameters IS NOT NULL
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list session spawn parameters: %w", err)
	}
	defer rows.Close()

	var out []ports.SessionLaunchParamsRow
	for rows.Next() {
		var row ports.SessionLaunchParamsRow
		if err := rows.Scan(&row.SessionID, &row.Parameters); err != nil {
			return nil, fmt.Errorf("scan session spawn parameters: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session spawn parameters: %w", err)
	}
	return out, nil
}

// ListCandidateOpenSessions returns open sessions owned by ownerUserID not yet in threadID.
func (r *SessionRepo) ListCandidateOpenSessions(ctx context.Context, ownerUserID, threadID int64) ([]ports.CandidateOpenSessionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.code, COALESCE(s.role, ''), a.name, m.name, a.agent_type,
		       COALESCE(NULLIF(a.repo, ''), 'aucun'),
		       s.model,
		       COALESCE(sd.deliverer, s.deliverer),
		       COALESCE(sd.heartbeat_at, s.deliverer_at)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		WHERE s.ended_at IS NULL AND m.owner_user_id = $1
		  AND ($2::bigint = 0 OR NOT EXISTS (
		    SELECT 1 FROM thread_participants tp WHERE tp.thread_id = $2 AND tp.session_id = s.id
		  ))
		ORDER BY s.id ASC
	`, ownerUserID, threadID)
	if err != nil {
		return nil, fmt.Errorf("list candidate open sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.CandidateOpenSessionRow
	for rows.Next() {
		var row ports.CandidateOpenSessionRow
		if err := rows.Scan(
			&row.ID, &row.Code, &row.Role, &row.AgentName, &row.MachineName, &row.AgentType,
			&row.Repo, &row.Model, &row.Deliverer, &row.HeartbeatAt,
		); err != nil {
			return nil, fmt.Errorf("scan candidate open session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate candidate open sessions: %w", err)
	}
	return out, nil
}

// ListCandidateIdleAgents returns non-human agents without open sessions owned by ownerUserID.
func (r *SessionRepo) ListCandidateIdleAgents(ctx context.Context, ownerUserID, threadID int64) ([]ports.CandidateIdleAgentRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT a.name, m.id, m.name, a.agent_type, COALESCE(NULLIF(a.repo, ''), 'aucun'), a.last_seen_at
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.agent_id = a.id AND s.ended_at IS NULL)
		  AND ($2::bigint = 0 OR NOT EXISTS (
		    SELECT 1 FROM thread_participants tp WHERE tp.thread_id = $2 AND tp.agent_id = a.id
		  ))
		ORDER BY a.id ASC
	`, ownerUserID, threadID)
	if err != nil {
		return nil, fmt.Errorf("list candidate idle agents: %w", err)
	}
	defer rows.Close()

	var out []ports.CandidateIdleAgentRow
	for rows.Next() {
		var row ports.CandidateIdleAgentRow
		if err := rows.Scan(
			&row.AgentName, &row.MachineID, &row.MachineName, &row.AgentType,
			&row.Repo, &row.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan candidate idle agent: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate candidate idle agents: %w", err)
	}
	return out, nil
}

// GetSessionOwnerUserID returns the owning user ID for sessionID, or domain.ErrNotFound.
func (r *SessionRepo) GetSessionOwnerUserID(ctx context.Context, sessionID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerID int64
	err := q.QueryRow(ctx, `
		SELECT m.owner_user_id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(&ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("check session %d owner: %w", sessionID, err)
	}
	return ownerID, nil
}

// GetServedWelcome returns the persisted served welcome sheet for sessionID, or domain.ErrNotFound.
func (r *SessionRepo) GetServedWelcome(ctx context.Context, sessionID int64) (ports.ServedWelcomeRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	var row ports.ServedWelcomeRow
	err := q.QueryRow(ctx, `
		SELECT session_id, tool, source, body, characters, bytes, max_characters, max_bytes, is_short, served_at
		FROM served_welcomes
		WHERE session_id = $1
	`, sessionID).Scan(
		&row.SessionID, &row.Tool, &row.Source, &row.Body,
		&row.Characters, &row.Bytes, &row.MaxCharacters, &row.MaxBytes,
		&row.IsShort, &row.ServedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.ServedWelcomeRow{}, domain.ErrNotFound
		}
		return ports.ServedWelcomeRow{}, fmt.Errorf("query served_welcomes for session %d: %w", sessionID, err)
	}
	return row, nil
}

// GetUserDisplayName returns the user's non-empty display name or login, or "" if absent.
func (r *SessionRepo) GetUserDisplayName(ctx context.Context, userID int64) (string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var name string
	err := q.QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, userID).Scan(&name)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("query user %d display name: %w", userID, err)
	}
	return name, nil
}
