package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

func (r *OrchestrationRepo) ListInventoryChoicesByMachine(ctx context.Context, machineID int64) ([]domain.InventoryChoice, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, machine_id, kind, key, state, decided_at, decided_by
		FROM inventory_choices
		WHERE machine_id = $1
		ORDER BY kind ASC, key ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list inventory choices for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	out := make([]domain.InventoryChoice, 0)
	for rows.Next() {
		var c domain.InventoryChoice
		if err := rows.Scan(&c.ID, &c.MachineID, &c.Kind, &c.Key, &c.State, &c.DecidedAt, &c.DecidedBy); err != nil {
			return nil, fmt.Errorf("scan inventory choice: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *OrchestrationRepo) UpsertInventoryChoice(ctx context.Context, c domain.InventoryChoice) (domain.InventoryChoice, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.InventoryChoice
	err := q.QueryRow(ctx, `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_at, decided_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (machine_id, kind, key) DO UPDATE
		SET state = EXCLUDED.state,
		    decided_at = EXCLUDED.decided_at,
		    decided_by = EXCLUDED.decided_by
		RETURNING id, machine_id, kind, key, state, decided_at, decided_by
	`, c.MachineID, c.Kind, c.Key, c.State, c.DecidedAt, c.DecidedBy).Scan(
		&out.ID, &out.MachineID, &out.Kind, &out.Key, &out.State, &out.DecidedAt, &out.DecidedBy,
	)
	if err != nil {
		return domain.InventoryChoice{}, fmt.Errorf("upsert inventory choice (%s/%s): %w", c.Kind, c.Key, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ListMachineFolders(ctx context.Context, machineID int64, limit int) ([]string, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := q.Query(ctx, `
		SELECT s.cwd
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		WHERE a.machine_id = $1
		  AND s.cwd IS NOT NULL
		  AND length(trim(s.cwd)) > 0
		GROUP BY s.cwd
		ORDER BY MAX(s.last_seen_at) DESC
		LIMIT $2
	`, machineID, limit)
	if err != nil {
		return nil, fmt.Errorf("list folders for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	folders := make([]string, 0)
	for rows.Next() {
		var folder string
		if err := rows.Scan(&folder); err != nil {
			return nil, fmt.Errorf("scan machine folder: %w", err)
		}
		folders = append(folders, folder)
	}
	return folders, rows.Err()
}

func (r *OrchestrationRepo) UpsertSessionMetrics(ctx context.Context, rec domain.SessionMetricRecord) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO session_metrics (
			session_id, context_used, context_max,
			tokens_input, tokens_output, tokens_cache_read, tokens_cache_write,
			tokens_request_count, tokens_at,
			nature, metric_state, metric_reason, measured_at, measured_for
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (session_id) DO UPDATE
		SET context_used = COALESCE(EXCLUDED.context_used, session_metrics.context_used),
		    context_max = COALESCE(EXCLUDED.context_max, session_metrics.context_max),
		    tokens_input = COALESCE(EXCLUDED.tokens_input, session_metrics.tokens_input),
		    tokens_output = COALESCE(EXCLUDED.tokens_output, session_metrics.tokens_output),
		    tokens_cache_read = COALESCE(EXCLUDED.tokens_cache_read, session_metrics.tokens_cache_read),
		    tokens_cache_write = COALESCE(EXCLUDED.tokens_cache_write, session_metrics.tokens_cache_write),
		    tokens_request_count = COALESCE(EXCLUDED.tokens_request_count, session_metrics.tokens_request_count),
		    tokens_at = COALESCE(EXCLUDED.tokens_at, session_metrics.tokens_at),
		    nature = COALESCE(EXCLUDED.nature, session_metrics.nature),
		    metric_state = COALESCE(EXCLUDED.metric_state, session_metrics.metric_state),
		    metric_reason = EXCLUDED.metric_reason,
		    measured_at = COALESCE(EXCLUDED.measured_at, session_metrics.measured_at),
		    measured_for = COALESCE(EXCLUDED.measured_for, session_metrics.measured_for)
	`,
		rec.SessionID, rec.ContextUsed, rec.ContextMax,
		rec.TokensInput, rec.TokensOutput, rec.TokensCacheRead, rec.TokensCacheWrite,
		rec.TokensRequestCount, rec.TokensAt,
		nullableText(rec.Nature), nullableText(rec.MetricState), nullableText(rec.MetricReason),
		rec.MeasuredAt, rec.MeasuredFor,
	)
	if err != nil {
		return fmt.Errorf("upsert session metrics for session %d: %w", rec.SessionID, err)
	}
	if rec.Model != "" || rec.Reasoning != "" || len(rec.Capabilities) > 0 {
		_, err = q.Exec(ctx, `
			UPDATE sessions
			SET model = COALESCE($2, model),
			    reasoning = COALESCE($3, reasoning),
			    capabilities = COALESCE($4, capabilities),
			    last_seen_at = COALESCE($5, last_seen_at)
			WHERE id = $1
		`, rec.SessionID, nullableText(rec.Model), nullableText(rec.Reasoning), nullableJSON(rec.Capabilities), rec.MeasuredAt)
		if err != nil {
			return fmt.Errorf("update session metadata for session %d: %w", rec.SessionID, err)
		}
	}
	return nil
}

func (r *OrchestrationRepo) GetSessionTokenBaseline(ctx context.Context, sessionID int64) (*domain.SessionTokenBaseline, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		inTok, outTok, crTok, cwTok *int64
		reqCount                    *int
	)
	err := q.QueryRow(ctx, `
		SELECT tokens_input, tokens_output, tokens_cache_read, tokens_cache_write, tokens_request_count
		FROM session_metrics
		WHERE session_id = $1 AND tokens_at IS NOT NULL
	`, sessionID).Scan(&inTok, &outTok, &crTok, &cwTok, &reqCount)
	if err == nil {
		return sessionTokenBaselineFromNullable(inTok, outTok, crTok, cwTok, reqCount), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("get session token baseline for session %d: %w", sessionID, err)
	}

	// On first send for a relaunched conversation (same agent + session_key),
	// start from the previous session's cumulative counters to avoid double counting.
	err = q.QueryRow(ctx, `
		SELECT pm.tokens_input, pm.tokens_output, pm.tokens_cache_read, pm.tokens_cache_write, pm.tokens_request_count
		FROM sessions s
		JOIN sessions p
		  ON p.agent_id = s.agent_id
		 AND p.session_key = s.session_key
		 AND p.id <> s.id
		JOIN session_metrics pm ON pm.session_id = p.id
		WHERE s.id = $1
		  AND s.session_key IS NOT NULL
		  AND pm.tokens_at IS NOT NULL
		ORDER BY pm.tokens_at DESC
		LIMIT 1
	`, sessionID).Scan(&inTok, &outTok, &crTok, &cwTok, &reqCount)
	if err == nil {
		return sessionTokenBaselineFromNullable(inTok, outTok, crTok, cwTok, reqCount), nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return nil, fmt.Errorf("get conversation token baseline for session %d: %w", sessionID, err)
}

func sessionTokenBaselineFromNullable(inTok, outTok, crTok, cwTok *int64, reqCount *int) *domain.SessionTokenBaseline {
	b := &domain.SessionTokenBaseline{Requests: reqCount}
	if inTok != nil {
		b.Input = *inTok
	}
	if outTok != nil {
		b.Output = *outTok
	}
	if crTok != nil {
		b.CacheRead = *crTok
	}
	if cwTok != nil {
		b.CacheWrite = *cwTok
	}
	return b
}

func (r *OrchestrationRepo) UpsertActivityMinute(ctx context.Context, rec domain.ActivityMinuteRecord) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO activity_minutes (
			session_id, minute, working_seconds,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (session_id, minute) DO UPDATE
		SET working_seconds = activity_minutes.working_seconds + EXCLUDED.working_seconds,
		    input_tokens = activity_minutes.input_tokens + EXCLUDED.input_tokens,
		    output_tokens = activity_minutes.output_tokens + EXCLUDED.output_tokens,
		    cache_read_tokens = activity_minutes.cache_read_tokens + EXCLUDED.cache_read_tokens,
		    cache_write_tokens = activity_minutes.cache_write_tokens + EXCLUDED.cache_write_tokens,
		    requests = activity_minutes.requests + EXCLUDED.requests
	`,
		rec.SessionID, rec.Minute.UTC().Truncate(time.Minute),
		rec.WorkingSeconds, rec.InputTokens, rec.OutputTokens,
		rec.CacheReadTokens, rec.CacheWriteTokens, rec.Requests,
	)
	if err != nil {
		return fmt.Errorf("upsert activity minute for session %d: %w", rec.SessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) GetUserAutoSuccessorConfig(ctx context.Context, userID int64) (domain.UserAutoSuccessorConfig, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		enabled   bool
		threshold *int
	)
	err := q.QueryRow(ctx, `
		SELECT auto_successor, auto_successor_threshold
		FROM users
		WHERE id = $1
	`, userID).Scan(&enabled, &threshold)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.UserAutoSuccessorConfig{}, domain.ErrNotFound
		}
		return domain.UserAutoSuccessorConfig{}, fmt.Errorf("get auto-successor config for user %d: %w", userID, err)
	}
	cfg := domain.UserAutoSuccessorConfig{Enabled: enabled}
	if threshold != nil {
		cfg.Threshold = *threshold
	}
	return cfg, nil
}

func (r *OrchestrationRepo) IsSessionAutoSuccessorExcluded(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var excluded bool
	err := q.QueryRow(ctx, `SELECT auto_successor_excluded FROM sessions WHERE id = $1`, sessionID).Scan(&excluded)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, domain.ErrNotFound
		}
		return false, fmt.Errorf("check auto_successor_excluded for session %d: %w", sessionID, err)
	}
	return excluded, nil
}

func (r *OrchestrationRepo) UpsertServedWelcome(ctx context.Context, sw domain.ServedWelcome) (domain.ServedWelcome, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.ServedWelcome
	err := q.QueryRow(ctx, `
		INSERT INTO served_welcomes (
			session_id, tool, source, body, characters, bytes, max_characters, max_bytes, is_short, served_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (session_id) DO UPDATE
		SET tool = EXCLUDED.tool,
		    source = EXCLUDED.source,
		    body = EXCLUDED.body,
		    characters = EXCLUDED.characters,
		    bytes = EXCLUDED.bytes,
		    max_characters = EXCLUDED.max_characters,
		    max_bytes = EXCLUDED.max_bytes,
		    is_short = EXCLUDED.is_short,
		    served_at = EXCLUDED.served_at
		RETURNING session_id, tool, source, body, characters, bytes, max_characters, max_bytes, is_short, served_at
	`, sw.SessionID, sw.Tool, sw.Source, sw.Body, sw.Characters, sw.Bytes, sw.MaxCharacters, sw.MaxBytes, sw.IsShort, sw.ServedAt).Scan(
		&out.SessionID, &out.Tool, &out.Source, &out.Body, &out.Characters,
		&out.Bytes, &out.MaxCharacters, &out.MaxBytes, &out.IsShort, &out.ServedAt,
	)
	if err != nil {
		return domain.ServedWelcome{}, fmt.Errorf("upsert served welcome for session %d: %w", sw.SessionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetSessionRepositoryInfo(ctx context.Context, sessionID int64) (domain.SessionRepositoryInfo, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		info     domain.SessionRepositoryInfo
		repoRoot *string
		repoName *string
	)
	err := q.QueryRow(ctx, `
		SELECT s.id, a.machine_id, m.owner_user_id, s.ended_at, s.end_prompt_at,
		       a.repo, s.repo_root, s.repository_id, rep.display_name
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN repositories rep ON rep.id = s.repository_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&info.SessionID, &info.MachineID, &info.OwnerUserID, &info.EndedAt, &info.EndPromptAt,
		&info.Repo, &repoRoot, &info.RepositoryID, &repoName,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SessionRepositoryInfo{}, domain.ErrNotFound
		}
		return domain.SessionRepositoryInfo{}, fmt.Errorf("get session repository info %d: %w", sessionID, err)
	}
	if repoRoot != nil {
		info.RepoRoot = *repoRoot
	}
	if repoName != nil {
		info.RepositoryName = *repoName
	}
	return info, nil
}

func (r *OrchestrationRepo) MarkSessionEndPrompted(ctx context.Context, sessionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE sessions
		SET end_prompt_at = $2
		WHERE id = $1 AND end_prompt_at IS NULL
	`, sessionID, now)
	if err != nil {
		return false, fmt.Errorf("mark session %d end prompted: %w", sessionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *OrchestrationRepo) UpsertToolConnection(ctx context.Context, tc domain.ToolConnection) (domain.ToolConnection, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out    domain.ToolConnection
		reason *string
		source *string
	)
	err := q.QueryRow(ctx, `
		INSERT INTO tool_connections (
			machine_id, tool, state, since, expires_on, reconnect, reason, source, pending, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (machine_id, tool) DO UPDATE
		SET state = EXCLUDED.state,
		    since = EXCLUDED.since,
		    expires_on = EXCLUDED.expires_on,
		    reconnect = EXCLUDED.reconnect,
		    reason = EXCLUDED.reason,
		    source = EXCLUDED.source,
		    pending = EXCLUDED.pending,
		    updated_at = EXCLUDED.updated_at
		RETURNING machine_id, tool, state, since, expires_on, reconnect, reason, source, pending, updated_at
	`, tc.MachineID, tc.Tool, tc.State, tc.Since, tc.ExpiresOn, tc.Reconnect,
		nullableText(tc.Reason), nullableText(tc.Source), tc.Pending, tc.UpdatedAt).Scan(
		&out.MachineID, &out.Tool, &out.State, &out.Since, &out.ExpiresOn,
		&out.Reconnect, &reason, &source, &out.Pending, &out.UpdatedAt,
	)
	if err != nil {
		return domain.ToolConnection{}, fmt.Errorf("upsert tool connection (%d/%s): %w", tc.MachineID, tc.Tool, err)
	}
	if reason != nil {
		out.Reason = *reason
	}
	if source != nil {
		out.Source = *source
	}
	return out, nil
}

func (r *OrchestrationRepo) ListToolConnectionsByMachine(ctx context.Context, machineID int64) ([]domain.ToolConnection, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT machine_id, tool, state, since, expires_on, reconnect, reason, source, pending, updated_at
		FROM tool_connections
		WHERE machine_id = $1
		ORDER BY tool ASC
	`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list tool connections for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	out := make([]domain.ToolConnection, 0)
	for rows.Next() {
		var (
			tc     domain.ToolConnection
			reason *string
			source *string
		)
		if err := rows.Scan(
			&tc.MachineID, &tc.Tool, &tc.State, &tc.Since, &tc.ExpiresOn,
			&tc.Reconnect, &reason, &source, &tc.Pending, &tc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan tool connection: %w", err)
		}
		if reason != nil {
			tc.Reason = *reason
		}
		if source != nil {
			tc.Source = *source
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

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
		ON CONFLICT (request_id) DO UPDATE
		SET tool = EXCLUDED.tool,
		    input = EXCLUDED.input,
		    input_truncated = EXCLUDED.input_truncated,
		    input_sha256 = EXCLUDED.input_sha256,
		    options = EXCLUDED.options,
		    expires_on = EXCLUDED.expires_on,
		    updated_at = EXCLUDED.updated_at
		RETURNING id, request_id, machine_id, session_id, kind, tool, input, input_truncated,
		          input_sha256, options, state, decision, reason, decided_by,
		          since, expires_on, decided_at, created_at, updated_at
	`, pr.RequestID, pr.MachineID, pr.SessionID, pr.Kind, pr.Tool, nullableJSON(pr.Input),
		pr.InputTruncated, nullableText(pr.InputSHA256), opts, pr.Since, pr.ExpiresOn, pr.UpdatedAt)
	return scanPermissionRequest(row)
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
		    updated_at = $6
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
		    updated_at = $5
		WHERE request_id = $1
		  AND machine_id = $2
		  AND state = 'open'
	`, requestID, machineID, state, nullableText(reason), now)
	if err != nil {
		return false, fmt.Errorf("close permission request %q: %w", requestID, err)
	}
	return tag.RowsAffected() > 0, nil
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
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $12)
		ON CONFLICT (id) DO UPDATE
		SET step = EXCLUDED.step,
		    url = COALESCE(EXCLUDED.url, reconnect_streams.url),
		    user_code = COALESCE(EXCLUDED.user_code, reconnect_streams.user_code),
		    awaiting_code = EXCLUDED.awaiting_code,
		    code = COALESCE(EXCLUDED.code, reconnect_streams.code),
		    message = COALESCE(EXCLUDED.message, reconnect_streams.message),
		    updated_at = EXCLUDED.updated_at,
		    finished_at = COALESCE(EXCLUDED.finished_at, reconnect_streams.finished_at)
		RETURNING id, machine_id, owner_user_id, tool, step, url, user_code,
		          awaiting_code, code, message, created_at, updated_at, finished_at
	`, rs.ID, rs.MachineID, rs.OwnerUserID, rs.Tool, rs.Step,
		nullableText(rs.URL), nullableText(rs.UserCode), rs.AwaitingCode,
		nullableText(rs.Code), nullableText(rs.Message), rs.UpdatedAt, rs.FinishedAt)
	return scanReconnectStream(row)
}

func (r *OrchestrationRepo) GetActiveReconnectStreamForMachine(ctx context.Context, machineID int64) (domain.ReconnectStream, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		SELECT id, machine_id, owner_user_id, tool, step, url, user_code,
		       awaiting_code, code, message, created_at, updated_at, finished_at
		FROM reconnect_streams
		WHERE machine_id = $1
		  AND finished_at IS NULL
		ORDER BY updated_at DESC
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

func (r *OrchestrationRepo) ClaimSessionDelivery(ctx context.Context, sessionID, machineID int64, deliverer string, now time.Time) (domain.SessionDeliverer, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.SessionDeliverer
	err := q.QueryRow(ctx, `
		INSERT INTO session_deliverers (session_id, machine_id, deliverer, claimed_at, heartbeat_at)
		VALUES ($1, $2, $3, $4, $4)
		ON CONFLICT (session_id) DO UPDATE
		SET machine_id = EXCLUDED.machine_id,
		    deliverer = EXCLUDED.deliverer,
		    heartbeat_at = EXCLUDED.heartbeat_at
		RETURNING session_id, machine_id, deliverer, claimed_at, heartbeat_at
	`, sessionID, machineID, deliverer, now).Scan(
		&out.SessionID, &out.MachineID, &out.Deliverer, &out.ClaimedAt, &out.HeartbeatAt,
	)
	if err != nil {
		return domain.SessionDeliverer{}, fmt.Errorf("claim delivery for session %d: %w", sessionID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE sessions
		SET deliverer = $2, deliverer_at = $3, last_seen_at = $3
		WHERE id = $1
	`, sessionID, deliverer, now)
	if err != nil {
		return domain.SessionDeliverer{}, fmt.Errorf("sync session deliverer %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) ReleaseSessionDelivery(ctx context.Context, sessionID, machineID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		DELETE FROM session_deliverers
		WHERE session_id = $1 AND machine_id = $2
	`, sessionID, machineID)
	if err != nil {
		return fmt.Errorf("release delivery for session %d: %w", sessionID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE sessions
		SET deliverer = NULL, deliverer_at = NULL
		WHERE id = $1
	`, sessionID)
	if err != nil {
		return fmt.Errorf("clear session deliverer %d: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) GetDeliverySessionState(ctx context.Context, sessionID int64) (domain.DeliverySessionState, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		st        domain.DeliverySessionState
		deliverer *string
		blocked   *string
	)
	err := q.QueryRow(ctx, `
		SELECT s.id, s.agent_id, a.machine_id, m.owner_user_id, s.code, s.wake_mode,
		       COALESCE(sd.deliverer, s.deliverer),
		       s.push_paused_at, s.ended_at, s.inbox_msg_cursor, s.inbox_bc_cursor,
		       s.delivery_blocked
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		WHERE s.id = $1
	`, sessionID).Scan(
		&st.SessionID, &st.AgentID, &st.MachineID, &st.OwnerUserID, &st.Code, &st.WakeMode,
		&deliverer, &st.PushPausedAt, &st.EndedAt, &st.InboxMsgCursor, &st.InboxBCCursor,
		&blocked,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeliverySessionState{}, domain.ErrNotFound
		}
		return domain.DeliverySessionState{}, fmt.Errorf("get delivery state for session %d: %w", sessionID, err)
	}
	if deliverer != nil {
		st.Deliverer = *deliverer
	}
	if blocked != nil {
		st.DeliveryBlocked = *blocked
	}
	return st, nil
}

func (r *OrchestrationRepo) UpdateDeliveryHeartbeat(ctx context.Context, sessionID int64, blocked *string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if blocked == nil {
		_, err := q.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, now)
		if err != nil {
			return fmt.Errorf("update delivery heartbeat for session %d: %w", sessionID, err)
		}
	} else {
		trimmed := strings.TrimSpace(*blocked)
		var blockedParam *string
		var blockedAt *time.Time
		if trimmed != "" {
			if len(trimmed) > 200 {
				trimmed = trimmed[:200]
			}
			blockedParam = &trimmed
			t := now
			blockedAt = &t
		}
		_, err := q.Exec(ctx, `
			UPDATE sessions
			SET last_seen_at = $2,
			    delivery_blocked = $3,
			    delivery_blocked_at = $4
			WHERE id = $1
		`, sessionID, now, blockedParam, blockedAt)
		if err != nil {
			return fmt.Errorf("update delivery blockage for session %d: %w", sessionID, err)
		}
	}
	_, _ = q.Exec(ctx, `UPDATE session_deliverers SET heartbeat_at = $2 WHERE session_id = $1`, sessionID, now)
	return nil
}

func (r *OrchestrationRepo) FetchUndeliveredItems(
	ctx context.Context,
	st domain.DeliverySessionState,
	afterMsgID, afterBCID int64,
	limit int,
) ([]domain.DeliveryItem, error) {
	if st.PushPausedAt != nil {
		return []domain.DeliveryItem{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := QuerierFromContext(ctx, r.pool)

	msgRows, err := q.Query(ctx, `
		SELECT m.id, m.thread_id, th.subject, m.kind, m.content, m.created_at,
		       COALESCE(CASE WHEN aa.agent_type IN ('human', 'humain') THEN aa.name || '@agora' ELSE aa.name || '@' || am.name END, ''),
		       COALESCE(aa.name, ''),
		       COALESCE(aa.agent_type, ''),
		       COALESCE(asess.role, ''),
		       EXISTS (
		           SELECT 1 FROM request_statuses rs
		           WHERE rs.message_id = m.id
		             AND rs.agent_id = $1
		             AND (rs.session_id IS NULL OR rs.session_id = $2)
		       ) AS request_for_me
		FROM messages m
		JOIN threads th ON th.id = m.thread_id
		LEFT JOIN agents aa ON aa.id = m.author_agent
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN sessions asess ON asess.id = m.author_session
		WHERE m.id > GREATEST(0::bigint, $3 - 200)
		  AND NOT EXISTS (
		      SELECT 1 FROM thread_receipts tr
		      WHERE tr.session_id = $2
		        AND tr.thread_id = m.thread_id
		        AND tr.received_upto >= m.id
		  )
		  AND m.deleted_at IS NULL
		  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		  AND COALESCE(m.author_session, 0) <> $2
		  AND COALESCE(m.caused_by_session, 0) <> $2
		  AND (m.event IS NULL OR m.event <> 'waiting_turn')
		  AND EXISTS (
		      SELECT 1 FROM thread_participants tp
		      WHERE tp.thread_id = m.thread_id
		        AND tp.agent_id = $1
		        AND (tp.session_id IS NULL OR tp.session_id = $2)
		        AND m.id > tp.reads_from
		  )
		ORDER BY m.id ASC
		LIMIT $4
	`, st.AgentID, st.SessionID, afterMsgID, limit)
	if err != nil {
		return nil, fmt.Errorf("fetch undelivered messages for session %d: %w", st.SessionID, err)
	}
	defer msgRows.Close()

	msgItems := make([]domain.DeliveryItem, 0)
	for msgRows.Next() {
		var it domain.DeliveryItem
		it.Kind = "message"
		if err := msgRows.Scan(
			&it.MessageID, &it.ThreadID, &it.ThreadSubject, &it.MessageKind,
			&it.Content, &it.CreatedAt, &it.AuthorHandle, &it.AuthorName,
			&it.AuthorType, &it.AuthorRole, &it.RequestForMe,
		); err != nil {
			return nil, fmt.Errorf("scan undelivered message: %w", err)
		}
		it.IsRequest = it.MessageKind == domain.MessageKindRequest
		msgItems = append(msgItems, it)
	}
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	bcRows, err := q.Query(ctx, `
		SELECT b.id, COALESCE(b.thread_id, 0), COALESCE(th.subject, ''),
		       b.kind, b.line, b.created_at,
		       COALESCE(CASE WHEN fa.agent_type IN ('human', 'humain') THEN fa.name || '@agora' ELSE fa.name || '@' || fm.name END, ''),
		       COALESCE(fa.name, '')
		FROM breadcrumbs b
		LEFT JOIN threads th ON th.id = b.thread_id
		LEFT JOIN agents fa ON fa.id = b.from_agent
		LEFT JOIN machines fm ON fm.id = fa.machine_id
		WHERE (
		      b.id > $3
		      OR (
		          b.id > GREATEST(0::bigint, $3 - 200)
		          AND b.received_at IS NULL
		      )
		  )
		  AND b.to_agent = $1
		  AND (b.to_session IS NULL OR b.to_session = $2)
		  AND b.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		ORDER BY b.id ASC
		LIMIT $4
	`, st.AgentID, st.SessionID, afterBCID, limit)
	if err != nil {
		return nil, fmt.Errorf("fetch undelivered breadcrumbs for session %d: %w", st.SessionID, err)
	}
	defer bcRows.Close()

	bcItems := make([]domain.DeliveryItem, 0)
	for bcRows.Next() {
		var it domain.DeliveryItem
		it.Kind = "breadcrumb"
		if err := bcRows.Scan(
			&it.BreadcrumbID, &it.ThreadID, &it.ThreadSubject,
			&it.BreadcrumbKind, &it.Content, &it.CreatedAt,
			&it.AuthorHandle, &it.AuthorName,
		); err != nil {
			return nil, fmt.Errorf("scan undelivered breadcrumb: %w", err)
		}
		bcItems = append(bcItems, it)
	}
	if err := bcRows.Err(); err != nil {
		return nil, err
	}

	// Merge the two ID-ordered streams by timestamp without ever reordering two
	// messages or two breadcrumbs relative to their own primary key, so a limit
	// truncation can never skip a lower ID.
	items := make([]domain.DeliveryItem, 0, min(limit, len(msgItems)+len(bcItems)))
	mi, bi := 0, 0
	for len(items) < limit && (mi < len(msgItems) || bi < len(bcItems)) {
		if mi < len(msgItems) && (bi >= len(bcItems) || !bcItems[bi].CreatedAt.Before(msgItems[mi].CreatedAt)) {
			items = append(items, msgItems[mi])
			mi++
		} else {
			items = append(items, bcItems[bi])
			bi++
		}
	}

	curMsg := afterMsgID
	curBC := afterBCID
	for i := range items {
		if items[i].Kind == "message" && items[i].MessageID > curMsg {
			curMsg = items[i].MessageID
		}
		if items[i].Kind == "breadcrumb" && items[i].BreadcrumbID > curBC {
			curBC = items[i].BreadcrumbID
		}
		items[i].Cursor = fmt.Sprintf("%d.%d", curMsg, curBC)
	}
	return items, nil
}

func (r *OrchestrationRepo) AdvanceDeliveryCursor(
	ctx context.Context,
	sessionID, msgCursor, bcCursor int64,
	mode string,
	now time.Time,
) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	if mode != "push" && mode != "poll" {
		mode = "push"
	}
	var newMsg, newBC int64
	err := q.QueryRow(ctx, `
		UPDATE sessions
		SET inbox_msg_cursor = GREATEST(inbox_msg_cursor, $2),
		    inbox_bc_cursor = GREATEST(inbox_bc_cursor, $3),
		    last_seen_at = $4
		WHERE id = $1
		RETURNING inbox_msg_cursor, inbox_bc_cursor
	`, sessionID, msgCursor, bcCursor, now).Scan(&newMsg, &newBC)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, domain.ErrNotFound
		}
		return 0, 0, fmt.Errorf("advance delivery cursor for session %d: %w", sessionID, err)
	}

	if newMsg > 0 {
		_, err = q.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			SELECT $1, m.thread_id, MAX(m.id), $3, $4
			FROM messages m
			JOIN sessions s ON s.id = $1
			WHERE m.id <= $2
			  AND m.deleted_at IS NULL
			  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
			  AND EXISTS (
			      SELECT 1 FROM thread_participants tp
			      WHERE tp.thread_id = m.thread_id
			        AND tp.agent_id = s.agent_id
			        AND (tp.session_id IS NULL OR tp.session_id = s.id)
			        AND m.id > tp.reads_from
			  )
			GROUP BY m.thread_id
			ON CONFLICT (session_id, thread_id) DO UPDATE
			SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
			    received_at = EXCLUDED.received_at,
			    mode = EXCLUDED.mode
		`, sessionID, newMsg, now, mode)
		if err != nil {
			return 0, 0, fmt.Errorf("upsert thread receipts for session %d: %w", sessionID, err)
		}

		_, err = q.Exec(ctx, `
			UPDATE request_statuses rs
			SET received_at = COALESCE(rs.received_at, $3),
			    received_mode = COALESCE(rs.received_mode, $4),
			    received_session = COALESCE(rs.received_session, $1)
			FROM sessions s
			WHERE s.id = $1
			  AND rs.message_id <= $2
			  AND rs.agent_id = s.agent_id
			  AND (rs.session_id IS NULL OR rs.session_id = s.id)
			  AND rs.received_at IS NULL
		`, sessionID, newMsg, now, mode)
		if err != nil {
			return 0, 0, fmt.Errorf("mark request statuses received for session %d: %w", sessionID, err)
		}
	}

	if newBC > 0 {
		_, err = q.Exec(ctx, `
			UPDATE breadcrumbs b
			SET received_at = COALESCE(b.received_at, $3),
			    received_mode = COALESCE(b.received_mode, $4)
			FROM sessions s
			WHERE s.id = $1
			  AND b.id <= $2
			  AND b.to_agent = s.agent_id
			  AND (b.to_session IS NULL OR b.to_session = s.id)
			  AND b.received_at IS NULL
			  AND b.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		`, sessionID, newBC, now, mode)
		if err != nil {
			return 0, 0, fmt.Errorf("mark breadcrumbs received for session %d: %w", sessionID, err)
		}
	}

	return newMsg, newBC, nil
}

func (r *OrchestrationRepo) CreateTurnWait(
	ctx context.Context,
	sessionID, threadID, lineID int64,
	messageIDs []int64,
	since, now time.Time,
) (domain.TurnWait, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.TurnWait
	err := q.QueryRow(ctx, `
		INSERT INTO turn_waits (line_id, session_id, thread_id, message_ids, since, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING line_id, session_id, thread_id, message_ids, since, delivered_at, created_at
	`, lineID, sessionID, threadID, messageIDs, since, now).Scan(
		&out.LineID, &out.SessionID, &out.ThreadID, &out.MessageIDs,
		&out.Since, &out.DeliveredAt, &out.CreatedAt,
	)
	if err != nil {
		return domain.TurnWait{}, fmt.Errorf("create turn wait line %d: %w", lineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetTurnWait(ctx context.Context, sessionID, lineID int64) (domain.TurnWait, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.TurnWait
	err := q.QueryRow(ctx, `
		SELECT line_id, session_id, thread_id, message_ids, since, delivered_at, created_at
		FROM turn_waits
		WHERE session_id = $1 AND line_id = $2
	`, sessionID, lineID).Scan(
		&out.LineID, &out.SessionID, &out.ThreadID, &out.MessageIDs,
		&out.Since, &out.DeliveredAt, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.TurnWait{}, domain.ErrNotFound
		}
		return domain.TurnWait{}, fmt.Errorf("get turn wait (%d/%d): %w", sessionID, lineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) MarkTurnWaitDelivered(ctx context.Context, sessionID, lineID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE turn_waits
		SET delivered_at = $3
		WHERE session_id = $1 AND line_id = $2 AND delivered_at IS NULL
	`, sessionID, lineID, now)
	if err != nil {
		return false, fmt.Errorf("mark turn wait delivered (%d/%d): %w", sessionID, lineID, err)
	}
	return tag.RowsAffected() > 0, nil
}
