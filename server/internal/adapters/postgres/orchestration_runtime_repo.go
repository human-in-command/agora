package postgres

// Orchestration runtime repository: machine inventory and folders, session metrics
// and activity, auto-successor config, served welcomes and tool connections.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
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
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests, reasoning
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))
		ON CONFLICT (session_id, minute) DO UPDATE
		SET working_seconds = activity_minutes.working_seconds + EXCLUDED.working_seconds,
		    input_tokens = activity_minutes.input_tokens + EXCLUDED.input_tokens,
		    output_tokens = activity_minutes.output_tokens + EXCLUDED.output_tokens,
		    cache_read_tokens = activity_minutes.cache_read_tokens + EXCLUDED.cache_read_tokens,
		    cache_write_tokens = activity_minutes.cache_write_tokens + EXCLUDED.cache_write_tokens,
		    requests = activity_minutes.requests + EXCLUDED.requests,
		    reasoning = COALESCE(activity_minutes.reasoning, EXCLUDED.reasoning)
	`,
		rec.SessionID, rec.Minute.UTC().Truncate(time.Minute),
		rec.WorkingSeconds, rec.InputTokens, rec.OutputTokens,
		rec.CacheReadTokens, rec.CacheWriteTokens, rec.Requests,
		domain.NormalizeUsageReasoning(rec.Reasoning),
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
	cfg := domain.UserAutoSuccessorConfig{
		Enabled:   enabled,
		Threshold: domain.DefaultAutoSuccessorThreshold,
	}
	if threshold != nil && *threshold > 0 {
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
