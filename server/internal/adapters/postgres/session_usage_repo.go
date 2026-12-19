package postgres

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.SessionUsageRepository = (*SessionRepo)(nil)

// ListOwnerRepoColors returns the repository color slot assignments for ownerUserID.
func (r *SessionRepo) ListOwnerRepoColors(ctx context.Context, ownerUserID int64) (map[string]int, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT repo, slot FROM repo_colors WHERE owner_user_id = $1
	`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list owner repo colors: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int)
	for rows.Next() {
		var rName string
		var slot int
		if err := rows.Scan(&rName, &slot); err != nil {
			return nil, fmt.Errorf("scan owner repo color: %w", err)
		}
		out[rName] = slot
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owner repo colors: %w", err)
	}
	return out, nil
}

// ListUsageSessions returns non-human sessions owned by ownerUserID that are
// either still open before until or have activity minutes in [since, until).
func (r *SessionRepo) ListUsageSessions(ctx context.Context, ownerUserID int64, since, until time.Time) ([]ports.UsageSessionRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, COALESCE(s.code, ''), COALESCE(s.role, ''), a.name, a.agent_type, m.name,
		       COALESCE(NULLIF(a.repo, ''), '?'),
		       COALESCE(NULLIF(s.adapter, ''), a.agent_type),
		       s.tool_account_id,
		       COALESCE(ta.provider, ''),
		       COALESCE(ta.label, ''),
		       COALESCE(NULLIF(ta.billing_tier_override, ''), COALESCE(ta.billing_tier, '')),
		       s.model, s.reasoning, s.started_at, s.ended_at,
		       sm.context_used, sm.context_max, sm.nature,
		       COALESCE(SUM(am.input_tokens), 0),
		       COALESCE(SUM(am.output_tokens), 0),
		       COALESCE(SUM(am.cache_read_tokens), 0),
		       COALESCE(SUM(am.cache_write_tokens), 0),
		       COALESCE(SUM(am.requests), 0),
		       (sm.tokens_request_count IS NOT NULL)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		LEFT JOIN activity_minutes am ON am.session_id = s.id AND am.minute >= $2 AND am.minute < $3
		WHERE m.owner_user_id = $1
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND ((s.ended_at IS NULL AND s.started_at < $3) OR am.session_id IS NOT NULL)
		GROUP BY s.id, a.id, m.id, ta.id, sm.context_used, sm.context_max, sm.nature, sm.tokens_request_count
	`, ownerUserID, since, until)
	if err != nil {
		return nil, fmt.Errorf("list usage sessions: %w", err)
	}
	defer rows.Close()

	var out []ports.UsageSessionRow
	for rows.Next() {
		var row ports.UsageSessionRow
		if err := rows.Scan(
			&row.ID, &row.Code, &row.Role, &row.Agent, &row.AgentType, &row.Machine, &row.Repo, &row.Adapter,
			&row.ToolAccountID, &row.AccountProvider, &row.AccountLabel, &row.BillingTier,
			&row.Model, &row.Reasoning, &row.StartedAt, &row.EndedAt,
			&row.ContextUsed, &row.ContextMax, &row.ContextNature,
			&row.InTok, &row.OutTok, &row.CRTok, &row.CWTok, &row.Requests, &row.RequestsReported,
		); err != nil {
			return nil, fmt.Errorf("scan usage session: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage sessions: %w", err)
	}
	return out, nil
}

// ListSessionSpawnActions returns spawn actions whose result.session_id matches
// any ID in sessionIDs.
func (r *SessionRepo) ListSessionSpawnActions(ctx context.Context, sessionIDs []int64) ([]ports.SessionSpawnActionRow, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT result, requester_handle, origin_thread_id, parameters
		FROM actions
		WHERE type IN ('agora/host.session.spawn', 'spawn')
		  AND result IS NOT NULL
		  AND (result->>'session_id') ~ '^[0-9]+$'
		  AND (result->>'session_id')::bigint = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("list session spawn actions: %w", err)
	}
	defer rows.Close()

	var out []ports.SessionSpawnActionRow
	for rows.Next() {
		var row ports.SessionSpawnActionRow
		if err := rows.Scan(&row.ResultRaw, &row.RequesterHandle, &row.OriginThreadID, &row.ParametersRaw); err != nil {
			return nil, fmt.Errorf("scan session spawn action: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session spawn actions: %w", err)
	}
	return out, nil
}

// ListThreadSubjectsByIDs returns a map from thread ID to subject for threadIDs.
func (r *SessionRepo) ListThreadSubjectsByIDs(ctx context.Context, threadIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(threadIDs))
	if len(threadIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id, subject FROM threads WHERE id = ANY($1::bigint[])
	`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list thread subjects: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var tid int64
		var subj string
		if err := rows.Scan(&tid, &subj); err != nil {
			return nil, fmt.Errorf("scan thread subject: %w", err)
		}
		out[tid] = subj
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread subjects: %w", err)
	}
	return out, nil
}

// GetOldestActivityMinute returns the oldest minute retained in activity_minutes.
func (r *SessionRepo) GetOldestActivityMinute(ctx context.Context) (*time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var oldest *time.Time
	if err := q.QueryRow(ctx, `SELECT min(minute) FROM activity_minutes`).Scan(&oldest); err != nil {
		return nil, fmt.Errorf("get oldest activity minute: %w", err)
	}
	return oldest, nil
}

// ListUsageMinuteSamples aggregates token and request counters per (session, bar, reasoning)
// bucket inside [since, until).
func (r *SessionRepo) ListUsageMinuteSamples(
	ctx context.Context,
	sessionIDs []int64,
	since, until time.Time,
	stepSeconds float64,
	maxBar int64,
) (map[int64][]domain.UsageMinuteSample, error) {
	out := make(map[int64][]domain.UsageMinuteSample)
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_id,
		       LEAST(GREATEST(FLOOR(EXTRACT(EPOCH FROM minute - $2) / $4)::bigint, 0), $5) AS bar,
		       COALESCE(reasoning, ''),
		       SUM(input_tokens)::bigint, SUM(output_tokens)::bigint,
		       SUM(cache_read_tokens)::bigint, SUM(cache_write_tokens)::bigint,
		       SUM(requests)::bigint
		FROM activity_minutes
		WHERE minute >= $2 AND minute < $3 AND session_id = ANY($1::bigint[])
		GROUP BY session_id, bar, COALESCE(reasoning, '')
		HAVING SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) > 0
		    OR SUM(requests) > 0
		ORDER BY session_id, bar, COALESCE(reasoning, '')
	`, sessionIDs, since, until, stepSeconds, maxBar)
	if err != nil {
		return nil, fmt.Errorf("list usage minute samples: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var s domain.UsageMinuteSample
		if err := rows.Scan(&id, &s.Bar, &s.Reasoning, &s.Input, &s.Output, &s.CacheRead, &s.CacheWrite, &s.Requests); err != nil {
			return nil, fmt.Errorf("scan usage minute sample: %w", err)
		}
		out[id] = append(out[id], s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage minute samples: %w", err)
	}
	return out, nil
}

// ListSessionMessageCounts returns non-system message counts per session within
// [since, until) and over the session's lifetime.
func (r *SessionRepo) ListSessionMessageCounts(
	ctx context.Context,
	sessionIDs []int64,
	since, until time.Time,
) (map[int64]ports.SessionMessageCounts, error) {
	out := make(map[int64]ports.SessionMessageCounts, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT author_session,
		       COUNT(*) FILTER (WHERE created_at >= $2 AND created_at < $3)::bigint,
		       COUNT(*)::bigint
		FROM messages
		WHERE author_session = ANY($1::bigint[])
		  AND kind <> 'system'
		  AND deleted_at IS NULL
		GROUP BY author_session
	`, sessionIDs, since, until)
	if err != nil {
		return nil, fmt.Errorf("list session message counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sid int64
		var c ports.SessionMessageCounts
		if err := rows.Scan(&sid, &c.InWindow, &c.Total); err != nil {
			return nil, fmt.Errorf("scan session message count: %w", err)
		}
		out[sid] = c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session message counts: %w", err)
	}
	return out, nil
}

// ListOwnerQuotaHistoryInRange returns chronological quota_history readings for
// ownerUserID within [since, until].
func (r *SessionRepo) ListOwnerQuotaHistoryInRange(
	ctx context.Context,
	ownerUserID int64,
	since, until time.Time,
) ([]domain.QuotaHistorySample, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT qh.tool_account_id, ta.provider, qh.scope, qh.window_name,
		       qh.utilization, qh.resets_at, qh.measured_at
		FROM quota_history qh
		JOIN tool_accounts ta ON ta.id = qh.tool_account_id
		WHERE qh.owner_user_id = $1
		  AND qh.measured_at >= $2
		  AND qh.measured_at <= $3
		  AND qh.utilization IS NOT NULL
		ORDER BY qh.measured_at ASC, qh.id ASC
	`, ownerUserID, since, until)
	if err != nil {
		return nil, fmt.Errorf("list owner quota history in range: %w", err)
	}
	defer rows.Close()

	var out []domain.QuotaHistorySample
	for rows.Next() {
		var s domain.QuotaHistorySample
		if err := rows.Scan(&s.ToolAccountID, &s.Provider, &s.Scope, &s.Window, &s.Utilization, &s.ResetsAt, &s.MeasuredAt); err != nil {
			return nil, fmt.Errorf("scan quota history sample: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate owner quota history in range: %w", err)
	}
	return out, nil
}

// ListOwnerAccountUsageSummary aggregates real observed token/request/session
// consumption over the trailing 24h and 7d (plus 7 daily buckets) per account
// and per resolved provider.
func (r *SessionRepo) ListOwnerAccountUsageSummary(
	ctx context.Context,
	ownerUserID int64,
	now time.Time,
) (ports.OwnerAccountUsageSummary, error) {
	res := ports.OwnerAccountUsageSummary{
		ByAccount:  make(map[int64]ports.AccountUsageSummary),
		ByProvider: make(map[string]ports.AccountUsageSummary),
	}
	since7d := now.UTC().Add(-7 * 24 * time.Hour)
	since24h := now.UTC().Add(-24 * time.Hour)

	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.tool_account_id,
		       COALESCE(ta.provider, ''),
		       COALESCE(s.model, ''),
		       a.agent_type,
		       COALESCE(NULLIF(s.adapter, ''), a.agent_type),
		       LEAST(GREATEST(FLOOR(EXTRACT(EPOCH FROM am.minute - $2) / 86400.0)::int, 0), 6) AS day_idx,
		       am.minute >= $3 AS is_24h,
		       s.id,
		       SUM(am.input_tokens)::bigint,
		       SUM(am.output_tokens)::bigint,
		       SUM(am.cache_read_tokens)::bigint,
		       SUM(am.cache_write_tokens)::bigint,
		       SUM(am.requests)::bigint
		FROM activity_minutes am
		JOIN sessions s ON s.id = am.session_id
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN tool_accounts ta ON ta.id = s.tool_account_id
		WHERE m.owner_user_id = $1
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND am.minute >= $2
		  AND am.minute <= $4
		GROUP BY s.tool_account_id, ta.provider, s.model, a.agent_type, s.adapter, day_idx, is_24h, s.id
	`, ownerUserID, since7d, since24h, now.UTC())
	if err != nil {
		return res, fmt.Errorf("list owner account usage summary: %w", err)
	}
	defer rows.Close()

	acc := newAccountUsageAccumulator()
	for rows.Next() {
		var row accountUsageRow
		if err := rows.Scan(
			&row.accID, &row.accProv, &row.model, &row.agType, &row.adapter,
			&row.dayIdx, &row.is24h, &row.sid,
			&row.inTok, &row.outTok, &row.crTok, &row.cwTok, &row.reqs,
		); err != nil {
			return res, fmt.Errorf("scan account usage summary: %w", err)
		}
		acc.add(&res, row)
	}
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("iterate account usage summary: %w", err)
	}
	acc.finalize(&res)
	return res, nil
}

type accountUsageRow struct {
	accID                            *int64
	accProv, model, agType, adapter  string
	dayIdx                           int
	is24h                            bool
	sid, inTok, outTok, crTok, cwTok int64
	reqs                             int64
}

type accountUsageAccumulator struct {
	accSess24  map[int64]map[int64]struct{}
	accSess7d  map[int64]map[int64]struct{}
	provSess24 map[string]map[int64]struct{}
	provSess7d map[string]map[int64]struct{}
}

func newAccountUsageAccumulator() *accountUsageAccumulator {
	return &accountUsageAccumulator{
		accSess24:  make(map[int64]map[int64]struct{}),
		accSess7d:  make(map[int64]map[int64]struct{}),
		provSess24: make(map[string]map[int64]struct{}),
		provSess7d: make(map[string]map[int64]struct{}),
	}
}

func (a *accountUsageAccumulator) add(res *ports.OwnerAccountUsageSummary, row accountUsageRow) {
	tok := row.inTok + row.outTok + row.crTok + row.cwTok
	if row.accID != nil && *row.accID > 0 {
		id := *row.accID
		sum := res.ByAccount[id]
		applyAccountUsageRow(&sum, row, tok)
		markSessionSet(a.accSess7d, id, row.sid)
		if row.is24h {
			markSessionSet(a.accSess24, id, row.sid)
		}
		res.ByAccount[id] = sum
	}
	if prov := domain.ResolveUsageSessionProvider(row.accProv, row.model, row.agType, row.adapter); prov != "" {
		sum := res.ByProvider[prov]
		applyAccountUsageRow(&sum, row, tok)
		markSessionSetStr(a.provSess7d, prov, row.sid)
		if row.is24h {
			markSessionSetStr(a.provSess24, prov, row.sid)
		}
		res.ByProvider[prov] = sum
	}
}

func (a *accountUsageAccumulator) finalize(res *ports.OwnerAccountUsageSummary) {
	for id, sum := range res.ByAccount {
		sum.Last7d.Sessions = int64(len(a.accSess7d[id]))
		sum.Last24h.Sessions = int64(len(a.accSess24[id]))
		res.ByAccount[id] = sum
	}
	for prov, sum := range res.ByProvider {
		sum.Last7d.Sessions = int64(len(a.provSess7d[prov]))
		sum.Last24h.Sessions = int64(len(a.provSess24[prov]))
		res.ByProvider[prov] = sum
	}
}

func applyAccountUsageRow(sum *ports.AccountUsageSummary, row accountUsageRow, tok int64) {
	addAccountBucket(&sum.Last7d, tok, row.inTok, row.outTok, row.crTok, row.cwTok, row.reqs)
	if row.dayIdx >= 0 && row.dayIdx < 7 {
		sum.Daily7d[row.dayIdx] += tok
	}
	if row.is24h {
		addAccountBucket(&sum.Last24h, tok, row.inTok, row.outTok, row.crTok, row.cwTok, row.reqs)
	}
}

func addAccountBucket(b *ports.AccountUsageBucket, tok, inTok, outTok, crTok, cwTok, reqs int64) {
	b.Tokens += tok
	b.Input += inTok
	b.Output += outTok
	b.CacheRead += crTok
	b.CacheWrite += cwTok
	b.Requests += reqs
}

func markSessionSet(m map[int64]map[int64]struct{}, key, sid int64) {
	s, ok := m[key]
	if !ok {
		s = make(map[int64]struct{})
		m[key] = s
	}
	s[sid] = struct{}{}
}

func markSessionSetStr(m map[string]map[int64]struct{}, key string, sid int64) {
	s, ok := m[key]
	if !ok {
		s = make(map[int64]struct{})
		m[key] = s
	}
	s[sid] = struct{}{}
}

// ListUsageCacheMinutes returns the per-minute token counters of the given
// sessions from since minus the cold-reload lookback until until, keeping only
// minutes with a positive token total.
func (r *SessionRepo) ListUsageCacheMinutes(
	ctx context.Context,
	sessionIDs []int64,
	since, until time.Time,
) (map[int64][]domain.UsageCacheMinute, error) {
	out := make(map[int64][]domain.UsageCacheMinute)
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_id, minute,
		       SUM(input_tokens)::bigint, SUM(cache_read_tokens)::bigint, SUM(cache_write_tokens)::bigint
		FROM activity_minutes
		WHERE session_id = ANY($1::bigint[])
		  AND minute >= $2 AND minute < $3
		GROUP BY session_id, minute
		HAVING SUM(input_tokens + cache_read_tokens + cache_write_tokens) > 0
		ORDER BY session_id, minute
	`, sessionIDs, since.Add(-domain.CacheColdReloadLookback), until)
	if err != nil {
		return nil, fmt.Errorf("list usage cache minutes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var m domain.UsageCacheMinute
		if err := rows.Scan(&id, &m.Minute, &m.Input, &m.CacheRead, &m.CacheWrite); err != nil {
			return nil, fmt.Errorf("scan usage cache minute: %w", err)
		}
		out[id] = append(out[id], m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage cache minutes: %w", err)
	}
	return out, nil
}
