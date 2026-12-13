package postgres

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.ConnectorBatchRepository = (*OrchestrationRepo)(nil)

// GetConnectorSessionGuards loads machine, ended state and last context_used for
// many sessions in one query.
func (r *OrchestrationRepo) GetConnectorSessionGuards(ctx context.Context, sessionIDs []int64) (map[int64]ports.ConnectorSessionGuard, error) {
	out := make(map[int64]ports.ConnectorSessionGuard, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT s.id, a.machine_id, s.ended_at IS NOT NULL, sm.context_used,
		       COALESCE(s.model, ''), COALESCE(s.reasoning, '')
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		LEFT JOIN session_metrics sm ON sm.session_id = s.id
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return nil, fmt.Errorf("query connector session guards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var g ports.ConnectorSessionGuard
		if err := rows.Scan(&g.SessionID, &g.MachineID, &g.Ended, &g.ContextUsed, &g.Model, &g.Reasoning); err != nil {
			return nil, fmt.Errorf("scan connector session guard: %w", err)
		}
		out[g.SessionID] = g
	}
	return out, rows.Err()
}

func intPtrToInt64(v *int) *int64 {
	if v == nil {
		return nil
	}
	x := int64(*v)
	return &x
}

func textPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// UpsertSessionMetricsBatch applies the UpsertSessionMetrics semantics to every
// record with one upsert and one sessions update. Session IDs must be distinct.
func (r *OrchestrationRepo) UpsertSessionMetricsBatch(ctx context.Context, recs []domain.SessionMetricRecord) error {
	if len(recs) == 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	// Fixed lock order, so two overlapping batches cannot deadlock each other.
	recs = slices.Clone(recs)
	slices.SortFunc(recs, func(a, b domain.SessionMetricRecord) int { return cmp.Compare(a.SessionID, b.SessionID) })
	n := len(recs)
	ids := make([]int64, n)
	ctxUsed := make([]*int64, n)
	ctxMax := make([]*int64, n)
	tIn := make([]*int64, n)
	tOut := make([]*int64, n)
	tCR := make([]*int64, n)
	tCW := make([]*int64, n)
	tReq := make([]*int64, n)
	tAt := make([]*time.Time, n)
	nature := make([]*string, n)
	mState := make([]*string, n)
	mReason := make([]*string, n)
	measuredAt := make([]*time.Time, n)
	measuredFor := make([]*time.Time, n)
	var (
		metaIDs   []int64
		metaModel []*string
		metaReas  []*string
		metaCaps  []*string
		metaSeen  []*time.Time
	)
	for i, rec := range recs {
		ids[i] = rec.SessionID
		ctxUsed[i], ctxMax[i] = intPtrToInt64(rec.ContextUsed), intPtrToInt64(rec.ContextMax)
		tIn[i], tOut[i], tCR[i], tCW[i] = rec.TokensInput, rec.TokensOutput, rec.TokensCacheRead, rec.TokensCacheWrite
		tReq[i] = intPtrToInt64(rec.TokensRequestCount)
		tAt[i] = rec.TokensAt
		nature[i], mState[i], mReason[i] = textPtr(rec.Nature), textPtr(rec.MetricState), textPtr(rec.MetricReason)
		measuredAt[i], measuredFor[i] = rec.MeasuredAt, rec.MeasuredFor
		if rec.Model != "" || rec.Reasoning != "" || len(rec.Capabilities) > 0 {
			metaIDs = append(metaIDs, rec.SessionID)
			metaModel = append(metaModel, textPtr(rec.Model))
			metaReas = append(metaReas, textPtr(rec.Reasoning))
			var caps *string
			if len(rec.Capabilities) > 0 {
				c := string(rec.Capabilities)
				caps = &c
			}
			metaCaps = append(metaCaps, caps)
			metaSeen = append(metaSeen, rec.MeasuredAt)
		}
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO session_metrics (
			session_id, context_used, context_max,
			tokens_input, tokens_output, tokens_cache_read, tokens_cache_write,
			tokens_request_count, tokens_at,
			nature, metric_state, metric_reason, measured_at, measured_for
		)
		SELECT * FROM unnest(
			$1::bigint[], $2::bigint[], $3::bigint[],
			$4::bigint[], $5::bigint[], $6::bigint[], $7::bigint[],
			$8::bigint[], $9::timestamptz[],
			$10::text[], $11::text[], $12::text[], $13::timestamptz[], $14::timestamptz[]
		)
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
	`, ids, ctxUsed, ctxMax, tIn, tOut, tCR, tCW, tReq, tAt, nature, mState, mReason, measuredAt, measuredFor); err != nil {
		return fmt.Errorf("batch upsert session metrics (%d sessions): %w", n, err)
	}
	if len(metaIDs) == 0 {
		return nil
	}
	if _, err := q.Exec(ctx, `
		UPDATE sessions s
		SET model = COALESCE(v.model, s.model),
		    reasoning = COALESCE(v.reasoning, s.reasoning),
		    capabilities = COALESCE(v.caps::jsonb, s.capabilities),
		    last_seen_at = COALESCE(v.seen, s.last_seen_at)
		FROM unnest($1::bigint[], $2::text[], $3::text[], $4::text[], $5::timestamptz[])
		     AS v(id, model, reasoning, caps, seen)
		WHERE s.id = v.id
	`, metaIDs, metaModel, metaReas, metaCaps, metaSeen); err != nil {
		return fmt.Errorf("batch update session metadata (%d sessions): %w", len(metaIDs), err)
	}
	return nil
}

// UpsertActivityMinutesBatch accumulates every record into activity_minutes with
// one statement. Records must have distinct (session_id, minute) pairs.
func (r *OrchestrationRepo) UpsertActivityMinutesBatch(ctx context.Context, recs []domain.ActivityMinuteRecord) error {
	if len(recs) == 0 {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	// Fixed lock order, so two overlapping batches cannot deadlock each other.
	recs = slices.Clone(recs)
	slices.SortFunc(recs, func(a, b domain.ActivityMinuteRecord) int {
		if c := cmp.Compare(a.SessionID, b.SessionID); c != 0 {
			return c
		}
		return a.Minute.Compare(b.Minute)
	})
	n := len(recs)
	ids := make([]int64, n)
	minutes := make([]time.Time, n)
	work := make([]int32, n)
	in, out, cr, cw := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	req := make([]int32, n)
	reasonings := make([]*string, n)
	for i, rec := range recs {
		ids[i] = rec.SessionID
		minutes[i] = rec.Minute.UTC().Truncate(time.Minute)
		work[i] = int32(rec.WorkingSeconds)
		in[i], out[i], cr[i], cw[i] = rec.InputTokens, rec.OutputTokens, rec.CacheReadTokens, rec.CacheWriteTokens
		req[i] = int32(rec.Requests)
		reasonings[i] = textPtr(domain.NormalizeUsageReasoning(rec.Reasoning))
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO activity_minutes (
			session_id, minute, working_seconds,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests, reasoning
		)
		SELECT * FROM unnest(
			$1::bigint[], $2::timestamptz[], $3::int[],
			$4::bigint[], $5::bigint[], $6::bigint[], $7::bigint[], $8::int[], $9::text[]
		)
		ON CONFLICT (session_id, minute) DO UPDATE
		SET working_seconds = activity_minutes.working_seconds + EXCLUDED.working_seconds,
		    input_tokens = activity_minutes.input_tokens + EXCLUDED.input_tokens,
		    output_tokens = activity_minutes.output_tokens + EXCLUDED.output_tokens,
		    cache_read_tokens = activity_minutes.cache_read_tokens + EXCLUDED.cache_read_tokens,
		    cache_write_tokens = activity_minutes.cache_write_tokens + EXCLUDED.cache_write_tokens,
		    requests = activity_minutes.requests + EXCLUDED.requests,
		    reasoning = COALESCE(EXCLUDED.reasoning, activity_minutes.reasoning)
	`, ids, minutes, work, in, out, cr, cw, req, reasonings); err != nil {
		return fmt.Errorf("batch upsert activity minutes (%d rows): %w", n, err)
	}
	return nil
}
