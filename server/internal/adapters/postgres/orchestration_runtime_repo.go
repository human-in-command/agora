package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

// deliveryHeldSQL is when the delivery to session s stopped because it is being
// switched to another subscription. Waking it then would put two sessions at
// work in the same files; what it does not get goes to its successor, or to it
// again if the switch is abandoned.
const deliveryHeldSQL = `(
		           SELECT hs.requested_at FROM handoffs hs
		           WHERE hs.session_id = s.id
		             AND hs.state = 'launch'
		             AND hs.parameters->>'credit_switch' = 'true'
		       )`

// switchingSuspensionsSQL lists the providers machine m's owner suspended whose open
// sessions must move elsewhere (domain.SwitchingSuspensions).
const switchingSuspensionsSQL = `ARRAY(
		           SELECT lower(ta.provider)
		           FROM tool_account_choices tac
		           JOIN tool_accounts ta ON ta.id = tac.tool_account_id
		           WHERE ta.owner_user_id = m.owner_user_id
		             AND tac.kind = 'suspended'
		             AND tac.state = 'confirmed'
		           GROUP BY lower(ta.provider)
		           HAVING bool_and(tac.switches_sessions)
		       )`

// deliverySuspended reports whether a session draws on one of these suspended
// providers: what it does not get is delivered to its successor, or to it when the
// provider is resumed.
func deliverySuspended(adapter, agentType string, suspended []string) bool {
	if len(suspended) == 0 {
		return false
	}
	prov := domain.ToolProvider(domain.SessionTool(adapter, agentType))
	return prov != "" && slices.Contains(suspended, prov)
}

type deliverySessionMeta struct {
	state          *domain.DeliverySessionState
	adapter        string
	agentType      string
	model          string
	linkedProvider string
}

// applyCreditPaused sets CreditPaused on each delivery session state whose
// effective provider (session/installation linked account if present, else the
// machine's installation for the tool, else ToolProvider) has a fresh quota
// reading >= 100% blocking the session's model scopes.
func (r *OrchestrationRepo) applyCreditPaused(ctx context.Context, metas []deliverySessionMeta) error {
	if len(metas) == 0 {
		return nil
	}
	now := r.nowUTC()
	ownerSet := make(map[int64]struct{}, len(metas))
	ownerIDs := make([]int64, 0, len(metas))
	for _, m := range metas {
		if m.state.OwnerUserID <= 0 {
			continue
		}
		if _, ok := ownerSet[m.state.OwnerUserID]; !ok {
			ownerSet[m.state.OwnerUserID] = struct{}{}
			ownerIDs = append(ownerIDs, m.state.OwnerUserID)
		}
	}
	if len(ownerIDs) == 0 {
		return nil
	}

	q := QuerierFromContext(ctx, r.pool)
	qRows, err := q.Query(ctx, `
		SELECT ta.owner_user_id, lower(ta.provider), q.scope, q.window_name,
		       q.utilization, q.resets_at, q.measured_at
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = ANY($1::bigint[])
		  AND q.utilization IS NOT NULL
		  AND q.utilization >= $2
		  AND q.measured_at >= $3
		  AND (q.resets_at IS NULL OR q.resets_at > $4)
	`, ownerIDs, domain.WallThreshold, now.Add(-domain.CreditMeasureMaxAge), now)
	if err != nil {
		return fmt.Errorf("load exhausted quotas for delivery state: %w", err)
	}
	defer qRows.Close()

	exhaustedByOwnerProv := make(map[int64]map[string][]domain.QuotaWindow)
	for qRows.Next() {
		var (
			ownerID int64
			prov    string
			w       domain.QuotaWindow
		)
		if err := qRows.Scan(&ownerID, &prov, &w.Scope, &w.WindowName, &w.Utilization, &w.ResetsAt, &w.MeasuredAt); err != nil {
			return fmt.Errorf("scan exhausted quota for delivery state: %w", err)
		}
		if exhaustedByOwnerProv[ownerID] == nil {
			exhaustedByOwnerProv[ownerID] = make(map[string][]domain.QuotaWindow)
		}
		exhaustedByOwnerProv[ownerID][prov] = append(exhaustedByOwnerProv[ownerID][prov], w)
	}
	if err := qRows.Err(); err != nil {
		return fmt.Errorf("iterate exhausted quotas for delivery state: %w", err)
	}
	if len(exhaustedByOwnerProv) == 0 {
		return nil
	}

	machineSet := make(map[int64]struct{})
	var machineIDs []int64
	for _, m := range metas {
		if m.linkedProvider != "" || len(exhaustedByOwnerProv[m.state.OwnerUserID]) == 0 || m.state.MachineID <= 0 {
			continue
		}
		if _, ok := machineSet[m.state.MachineID]; !ok {
			machineSet[m.state.MachineID] = struct{}{}
			machineIDs = append(machineIDs, m.state.MachineID)
		}
	}
	instProvByMachineTool := make(map[int64]map[string]string)
	if len(machineIDs) > 0 {
		iRows, err := q.Query(ctx, `
			SELECT i.machine_id, lower(i.tool), lower(ta.provider)
			FROM installations i
			JOIN tool_accounts ta ON ta.id = i.tool_account_id
			WHERE i.machine_id = ANY($1::bigint[])
		`, machineIDs)
		if err != nil {
			return fmt.Errorf("load machine installation providers for delivery state: %w", err)
		}
		defer iRows.Close()
		for iRows.Next() {
			var (
				machID int64
				tool   string
				prov   string
			)
			if err := iRows.Scan(&machID, &tool, &prov); err != nil {
				return fmt.Errorf("scan machine installation provider: %w", err)
			}
			normTool := strings.ToLower(domain.NormalizeToolAlias(tool))
			if instProvByMachineTool[machID] == nil {
				instProvByMachineTool[machID] = make(map[string]string)
			}
			instProvByMachineTool[machID][normTool] = prov
		}
		if err := iRows.Err(); err != nil {
			return fmt.Errorf("iterate machine installation providers: %w", err)
		}
	}

	for _, m := range metas {
		byProv := exhaustedByOwnerProv[m.state.OwnerUserID]
		if len(byProv) == 0 {
			continue
		}
		tool := domain.SessionTool(m.adapter, m.agentType)
		prov := strings.ToLower(strings.TrimSpace(m.linkedProvider))
		if prov == "" && tool != "" {
			normTool := strings.ToLower(domain.NormalizeToolAlias(tool))
			prov = instProvByMachineTool[m.state.MachineID][normTool]
		}
		if prov == "" && tool != "" {
			prov = domain.ToolProvider(tool)
		}
		if prov == "" {
			continue
		}
		if domain.CreditExhausted(byProv[prov], domain.ScopesForModel(tool, m.model, prov), now) != nil {
			m.state.CreditPaused = true
		}
	}
	return nil
}

func (r *OrchestrationRepo) GetDeliverySessionState(ctx context.Context, sessionID int64) (domain.DeliverySessionState, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		st             domain.DeliverySessionState
		deliverer      *string
		blocked        *string
		adapter        string
		agentType      string
		model          string
		linkedProvider string
		suspended      []string
	)
	err := q.QueryRow(ctx, `
		SELECT s.id, s.agent_id, a.machine_id, m.owner_user_id, s.code, s.wake_mode,
		       COALESCE(sd.deliverer, s.deliverer),
		       `+deliveryHeldSQL+`, s.ended_at, s.inbox_msg_cursor, s.inbox_bc_cursor,
		       s.delivery_blocked, s.adapter, a.agent_type,
		       COALESCE(s.model, ''), COALESCE(ta_sess.provider, ''),
		       `+switchingSuspensionsSQL+`
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN installations inst_sess ON inst_sess.id = s.installation_id
		LEFT JOIN tool_accounts ta_sess ON ta_sess.id = COALESCE(s.tool_account_id, inst_sess.tool_account_id)
		WHERE s.id = $1
	`, sessionID).Scan(
		&st.SessionID, &st.AgentID, &st.MachineID, &st.OwnerUserID, &st.Code, &st.WakeMode,
		&deliverer, &st.HeldAt, &st.EndedAt, &st.InboxMsgCursor, &st.InboxBCCursor,
		&blocked, &adapter, &agentType, &model, &linkedProvider, &suspended,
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
	st.Suspended = deliverySuspended(adapter, agentType, suspended)
	if err := r.applyCreditPaused(ctx, []deliverySessionMeta{{
		state:          &st,
		adapter:        adapter,
		agentType:      agentType,
		model:          model,
		linkedProvider: linkedProvider,
	}}); err != nil {
		return domain.DeliverySessionState{}, err
	}
	return st, nil
}

func (r *OrchestrationRepo) GetDeliverySessionStates(ctx context.Context, sessionIDs []int64) (map[int64]domain.DeliverySessionState, error) {
	out := make(map[int64]domain.DeliverySessionState, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, s.agent_id, a.machine_id, m.owner_user_id, s.code, s.wake_mode,
		       COALESCE(sd.deliverer, s.deliverer),
		       `+deliveryHeldSQL+`, s.ended_at, s.inbox_msg_cursor, s.inbox_bc_cursor,
		       s.delivery_blocked, s.adapter, a.agent_type,
		       COALESCE(s.model, ''), COALESCE(ta_sess.provider, ''),
		       `+switchingSuspensionsSQL+`
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		LEFT JOIN installations inst_sess ON inst_sess.id = s.installation_id
		LEFT JOIN tool_accounts ta_sess ON ta_sess.id = COALESCE(s.tool_account_id, inst_sess.tool_account_id)
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("get delivery states for %d sessions: %w", len(sessionIDs), err)
	}
	defer rows.Close()

	states := make([]domain.DeliverySessionState, 0, len(sessionIDs))
	metas := make([]deliverySessionMeta, 0, len(sessionIDs))
	for rows.Next() {
		var (
			st             domain.DeliverySessionState
			deliverer      *string
			blocked        *string
			adapter        string
			agentType      string
			model          string
			linkedProvider string
			suspended      []string
		)
		if err := rows.Scan(
			&st.SessionID, &st.AgentID, &st.MachineID, &st.OwnerUserID, &st.Code, &st.WakeMode,
			&deliverer, &st.HeldAt, &st.EndedAt, &st.InboxMsgCursor, &st.InboxBCCursor,
			&blocked, &adapter, &agentType, &model, &linkedProvider, &suspended,
		); err != nil {
			return nil, fmt.Errorf("scan delivery session state: %w", err)
		}
		if deliverer != nil {
			st.Deliverer = *deliverer
		}
		if blocked != nil {
			st.DeliveryBlocked = *blocked
		}
		st.Suspended = deliverySuspended(adapter, agentType, suspended)
		states = append(states, st)
		metas = append(metas, deliverySessionMeta{
			adapter:        adapter,
			agentType:      agentType,
			model:          model,
			linkedProvider: linkedProvider,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate delivery session states: %w", err)
	}
	for i := range states {
		metas[i].state = &states[i]
	}
	if err := r.applyCreditPaused(ctx, metas); err != nil {
		return nil, err
	}
	for _, st := range states {
		out[st.SessionID] = st
	}
	return out, nil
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
			trimmed = domain.TruncateRunes(trimmed, 200)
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

// HasOtherDeliveryClaimSince implements ports.ConnectorDeliveryParityRepository.
// deliverer_at moves at every claim, including one that renews an older claim.
func (r *OrchestrationRepo) HasOtherDeliveryClaimSince(ctx context.Context, machineID int64, since time.Time, known []int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var found bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM session_deliverers sd
			JOIN sessions s ON s.id = sd.session_id
			WHERE sd.machine_id = $1 AND sd.deliverer = 'connector'
			  AND s.ended_at IS NULL AND s.deliverer_at > $2
			  AND NOT (s.id = ANY($3::bigint[]))
		)
	`, machineID, since, known).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("check delivery claims of machine %d: %w", machineID, err)
	}
	return found, nil
}

// UpdateDeliveryBlockageOnly updates delivery_blocked/delivery_blocked_at without
// refreshing last_seen_at or session_deliverers.heartbeat_at (used when listening=false).
func (r *OrchestrationRepo) UpdateDeliveryBlockageOnly(ctx context.Context, sessionID int64, blocked string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	trimmed := strings.TrimSpace(blocked)
	var blockedParam *string
	var blockedAt *time.Time
	if trimmed != "" {
		trimmed = domain.TruncateRunes(trimmed, 200)
		blockedParam = &trimmed
		t := now
		blockedAt = &t
	}
	_, err := q.Exec(ctx, `
		UPDATE sessions
		SET delivery_blocked = $2,
		    delivery_blocked_at = $3
		WHERE id = $1
	`, sessionID, blockedParam, blockedAt)
	if err != nil {
		return fmt.Errorf("update delivery blockage only for session %d: %w", sessionID, err)
	}
	return nil
}

// GetMaxDeliveryIDs returns the current highest message ID and breadcrumb ID.
func (r *OrchestrationRepo) GetMaxDeliveryIDs(ctx context.Context) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var maxMsg, maxBC int64
	if err := q.QueryRow(ctx, `
		SELECT COALESCE((SELECT MAX(id) FROM messages), 0),
		       COALESCE((SELECT MAX(id) FROM breadcrumbs), 0)
	`).Scan(&maxMsg, &maxBC); err != nil {
		return 0, 0, fmt.Errorf("query max delivery ids: %w", err)
	}
	return maxMsg, maxBC, nil
}

// GetSessionSuccessorID returns the most recent successor session ID for an ended session, if any.
func (r *OrchestrationRepo) GetSessionSuccessorID(ctx context.Context, sessionID int64) (*int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var succID int64
	err := q.QueryRow(ctx, `
		SELECT id
		FROM sessions
		WHERE relaunch_of = $1
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&succID)
	if err == nil {
		return &succID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("query session successor by relaunch_of for %d: %w", sessionID, err)
	}
	err = q.QueryRow(ctx, `
		SELECT successor_session_id
		FROM handoffs
		WHERE source_session_id = $1
		  AND successor_session_id IS NOT NULL
		ORDER BY id DESC
		LIMIT 1
	`, sessionID).Scan(&succID)
	if err == nil {
		return &succID, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return nil, fmt.Errorf("query session successor by handoff for %d: %w", sessionID, err)
}

// GetSessionContextUsed returns the previously recorded context_used for a session, if any.
func (r *OrchestrationRepo) GetSessionContextUsed(ctx context.Context, sessionID int64) (*int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ctxUsed *int
	err := q.QueryRow(ctx, `
		SELECT context_used
		FROM session_metrics
		WHERE session_id = $1
	`, sessionID).Scan(&ctxUsed)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query session context_used for %d: %w", sessionID, err)
	}
	return ctxUsed, nil
}

// CompleteOpenCompactionsForSession closes all open manual compaction actions
// for a session as 'done' when a metrics update observes context dropping by >50%.
func (r *OrchestrationRepo) CompleteOpenCompactionsForSession(
	ctx context.Context,
	sessionID int64,
	contextBefore, contextAfter int,
	now time.Time,
) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	resJSON, _ := json.Marshal(map[string]any{
		"observed":       "metrics",
		"context_before": contextBefore,
		"context_after":  contextAfter,
	})
	rows, err := q.Query(ctx, `
		UPDATE actions
		SET state = 'done',
		    finished_at = $2,
		    result = $3::jsonb
		WHERE target_session_id = $1
		  AND type IN ('agora/session.compact', 'compact', 'compacter')
		  AND state IN ('requested', 'in_progress')
		RETURNING id
	`, sessionID, now, resJSON)
	if err != nil {
		return nil, fmt.Errorf("complete open compactions for session %d: %w", sessionID, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan completed compaction id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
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
	var (
		agentID         int64
		prevMsg, prevBC int64
		newMsg, newBC   int64
	)
	err := q.QueryRow(ctx, `
		WITH prev AS (
			SELECT id, agent_id, inbox_msg_cursor, inbox_bc_cursor
			FROM sessions
			WHERE id = $1
			FOR UPDATE
		)
		UPDATE sessions s
		SET inbox_msg_cursor = GREATEST(prev.inbox_msg_cursor, $2),
		    inbox_bc_cursor = GREATEST(prev.inbox_bc_cursor, $3),
		    last_seen_at = $4
		FROM prev
		WHERE s.id = prev.id
		RETURNING prev.agent_id, prev.inbox_msg_cursor, prev.inbox_bc_cursor,
		          s.inbox_msg_cursor, s.inbox_bc_cursor
	`, sessionID, msgCursor, bcCursor, now).Scan(&agentID, &prevMsg, &prevBC, &newMsg, &newBC)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, domain.ErrNotFound
		}
		return 0, 0, fmt.Errorf("advance delivery cursor for session %d: %w", sessionID, err)
	}

	if newMsg > 0 {
		if prevMsg > 0 {
			// Incremental window matches the out-of-order commit lookback in
			// FetchUndeliveredItems, avoiding a full-history messages scan on
			// every acknowledgement.
			_, err = q.Exec(ctx, `
				INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
				SELECT $1, m.thread_id, MAX(m.id), $5, $6
				FROM messages m
				WHERE m.id > GREATEST(0::bigint, $3 - 200)
				  AND m.id <= $4
				  AND m.deleted_at IS NULL
				  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
				  AND EXISTS (
				      SELECT 1 FROM thread_participants tp
				      WHERE tp.thread_id = m.thread_id
				        AND tp.agent_id = $2
				        AND (tp.session_id IS NULL OR tp.session_id = $1)
				        AND m.id > tp.reads_from
				  )
				GROUP BY m.thread_id
				ON CONFLICT (session_id, thread_id) DO UPDATE
				SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
				    received_at = EXCLUDED.received_at,
				    mode = EXCLUDED.mode
				WHERE thread_receipts.received_upto < EXCLUDED.received_upto
			`, sessionID, agentID, prevMsg, newMsg, now, mode)
		} else {
			// First acknowledgement for a session: use a per-thread backward
			// index lookup instead of scanning the entire messages table.
			_, err = q.Exec(ctx, `
				INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
				SELECT $1, tp.thread_id, MAX(m.id), $4, $5
				FROM thread_participants tp
				JOIN LATERAL (
				    SELECT id
				    FROM messages
				    WHERE thread_id = tp.thread_id
				      AND id <= $3
				      AND id > tp.reads_from
				      AND deleted_at IS NULL
				      AND xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
				    ORDER BY id DESC
				    LIMIT 1
				) m ON true
				WHERE tp.agent_id = $2
				  AND (tp.session_id IS NULL OR tp.session_id = $1)
				GROUP BY tp.thread_id
				ON CONFLICT (session_id, thread_id) DO UPDATE
				SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
				    received_at = EXCLUDED.received_at,
				    mode = EXCLUDED.mode
				WHERE thread_receipts.received_upto < EXCLUDED.received_upto
			`, sessionID, agentID, newMsg, now, mode)
		}
		if err != nil {
			return 0, 0, fmt.Errorf("upsert thread receipts for session %d: %w", sessionID, err)
		}

		_, err = q.Exec(ctx, `
			UPDATE request_statuses rs
			SET received_at = COALESCE(rs.received_at, $5),
			    received_mode = COALESCE(rs.received_mode, $6),
			    received_session = COALESCE(rs.received_session, $1)
			WHERE rs.agent_id = $2
			  AND (rs.session_id IS NULL OR rs.session_id = $1)
			  AND rs.message_id <= $4
			  AND ($3 = 0::bigint OR rs.message_id > GREATEST(0::bigint, $3 - 200))
			  AND rs.received_at IS NULL
		`, sessionID, agentID, prevMsg, newMsg, now, mode)
		if err != nil {
			return 0, 0, fmt.Errorf("mark request statuses received for session %d: %w", sessionID, err)
		}
	}

	if newBC > 0 {
		_, err = q.Exec(ctx, `
			UPDATE breadcrumbs b
			SET received_at = COALESCE(b.received_at, $5),
			    received_mode = COALESCE(b.received_mode, $6)
			WHERE b.to_agent = $2
			  AND (b.to_session IS NULL OR b.to_session = $1)
			  AND b.id <= $4
			  AND ($3 = 0::bigint OR b.id > GREATEST(0::bigint, $3 - 200))
			  AND b.received_at IS NULL
			  AND b.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
		`, sessionID, agentID, prevBC, newBC, now, mode)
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

// GetRepositoryEndContext resolves the tracked repository of a session (following merges)
// and whether the session already touched its sheet. It returns a nil repository when the
// session's repository is ignored on its machine, belongs to another owner, or is untracked.
func (r *OrchestrationRepo) GetRepositoryEndContext(ctx context.Context, sessionID int64, authorLabel string) (domain.RepositoryEndContext, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out                       domain.RepositoryEndContext
		machineID, ownerID        int64
		machineName, agentRepo    string
		cwd, repoRoot, repoRemote *string
		repositoryID              *int64
		startedAt                 time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT a.machine_id, m.owner_user_id, m.name, a.repo, s.cwd, s.repo_root, s.repo_remote,
		       s.repository_id, s.started_at,
		       EXISTS (SELECT 1 FROM availabilities av WHERE av.liaison_session_id = s.id)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(&machineID, &ownerID, &machineName, &agentRepo, &cwd, &repoRoot, &repoRemote,
		&repositoryID, &startedAt, &out.IsLiaison)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, domain.ErrNotFound
		}
		return out, fmt.Errorf("get repository end context %d: %w", sessionID, err)
	}
	if out.IsLiaison {
		return out, nil
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	root, wd, remote := deref(repoRoot), deref(cwd), deref(repoRemote)

	rows, err := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return out, fmt.Errorf("list ignored repositories: %w", err)
	}
	var ignored []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return out, err
		}
		ignored = append(ignored, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if domain.IsRepositoryIgnored(ignored, root, wd, agentRepo) {
		return out, nil
	}

	var repoID int64
	found := false
	if repositoryID != nil {
		var owner int64
		err := q.QueryRow(ctx, `SELECT owner_user_id FROM repositories WHERE id = $1`, *repositoryID).Scan(&owner)
		if err == nil && owner == ownerID {
			repoID, found = *repositoryID, true
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
	}
	byKey := func(key string) error {
		if found || key == "" {
			return nil
		}
		err := q.QueryRow(ctx, `
			SELECT id FROM repositories WHERE owner_user_id = $1 AND canonical_key = $2
			UNION ALL
			SELECT repository_id FROM repository_key_aliases WHERE owner_user_id = $1 AND alias_key = $2
			LIMIT 1`, ownerID, key).Scan(&repoID)
		if err == nil {
			found = true
			return nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if !found && remote != "" {
		aliases := map[string]string{}
		arows, err := q.Query(ctx, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1`, ownerID)
		if err != nil {
			return out, err
		}
		for arows.Next() {
			var a, c string
			if err := arows.Scan(&a, &c); err != nil {
				arows.Close()
				return out, err
			}
			aliases[a] = c
		}
		arows.Close()
		if err := byKey(domain.NormalizeRemote(remote, aliases)); err != nil {
			return out, err
		}
	}
	for _, path := range []string{root, wd} {
		if found || path == "" {
			continue
		}
		err := q.QueryRow(ctx, `
			SELECT p.repository_id FROM repository_presences p
			JOIN repositories rep ON rep.id = p.repository_id
			WHERE rep.owner_user_id = $1 AND p.machine_id = $2 AND p.path = $3 AND p.archived_at IS NULL
			ORDER BY p.id LIMIT 1`, ownerID, machineID, path).Scan(&repoID)
		if err == nil {
			found = true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		if err := byKey(domain.FallbackRepoKey(machineName, path)); err != nil {
			return out, err
		}
	}
	if !found {
		return out, nil
	}
	// Follow reversible merges to the active repository.
	for depth := 0; depth < 16; depth++ {
		var into *int64
		if err := q.QueryRow(ctx, `SELECT merged_into_id FROM repositories WHERE id = $1`, repoID).Scan(&into); err != nil {
			return out, err
		}
		if into == nil {
			break
		}
		repoID = *into
	}
	view := &domain.EndOfSessionRepoView{ID: repoID}
	if err := q.QueryRow(ctx, `SELECT display_name, status, current_version FROM repositories WHERE id = $1`, repoID).
		Scan(&view.DisplayName, &view.Status, &view.CurrentVersion); err != nil {
		return out, err
	}
	out.Repo = view
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM repository_sheet_versions WHERE repository_id = $1 AND author_session_id = $2)
		    OR ($3 <> '' AND EXISTS (SELECT 1 FROM repositories WHERE id = $1 AND verified_at >= $4 AND verified_by = $3))
	`, repoID, sessionID, authorLabel, startedAt).Scan(&out.Touched); err != nil {
		return out, err
	}
	return out, nil
}
