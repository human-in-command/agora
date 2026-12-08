package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
)

// ConductRepo implements ports.ConductRepository against PostgreSQL.
type ConductRepo struct {
	pool *pgxpool.Pool
}

// NewConductRepo creates a PostgreSQL ConductRepository.
func NewConductRepo(pool *pgxpool.Pool) *ConductRepo {
	return &ConductRepo{pool: pool}
}

func marshalConductMeta(meta map[string]any) []byte {
	if len(meta) == 0 {
		return []byte("{}")
	}
	raw, err := json.Marshal(meta)
	if err != nil || len(raw) == 0 {
		return []byte("{}")
	}
	return raw
}

func normalizeEventTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

func positiveInt64Ptr(v *int64) *int64 {
	if v == nil || *v <= 0 {
		return nil
	}
	cp := *v
	return &cp
}

// RecordConductEvent persists a single content-free conduct event row.
func (r *ConductRepo) RecordConductEvent(ctx context.Context, ev domain.ConductEventRecord) error {
	if r == nil || r.pool == nil {
		return nil
	}
	rule := strings.TrimSpace(ev.Rule)
	if rule == "" {
		return nil
	}
	if len(rule) > 64 {
		rule = rule[:64]
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO conduct_events (
			at, rule, outcome, ref_event_id,
			agent_id, session_id, thread_id, owner_user_id,
			http_status, meta
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb)
		ON CONFLICT (ref_event_id) WHERE ref_event_id IS NOT NULL DO NOTHING
	`,
		normalizeEventTime(ev.At),
		rule,
		ev.Outcome,
		positiveInt64Ptr(ev.RefEventID),
		positiveInt64Ptr(ev.AgentID),
		positiveInt64Ptr(ev.SessionID),
		positiveInt64Ptr(ev.ThreadID),
		positiveInt64Ptr(ev.OwnerUserID),
		ev.HTTPStatus,
		marshalConductMeta(ev.Meta),
	)
	if err != nil {
		return fmt.Errorf("insert conduct_event (%s/%s): %w", rule, ev.Outcome, err)
	}
	return nil
}

// ResolveLatestSessionReminder marks the latest unfollowed reminder per
// matching rule for sessionID (optionally scoped to threadID) since cutoff as
// followed in a single query.
func (r *ConductRepo) ResolveLatestSessionReminder(
	ctx context.Context,
	sessionID int64,
	rules []string,
	threadID *int64,
	since time.Time,
	followed domain.ConductEventRecord,
) error {
	if r == nil || r.pool == nil || sessionID <= 0 || len(rules) == 0 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO conduct_events (
			at, rule, outcome, ref_event_id,
			agent_id, session_id, thread_id, owner_user_id, meta
		)
		SELECT
			$1, r.rule, 'followed', r.id,
			COALESCE($2, r.agent_id),
			COALESCE($3, r.session_id),
			COALESCE($4, r.thread_id),
			COALESCE($5, r.owner_user_id),
			$6::jsonb
		FROM (
			SELECT DISTINCT ON (rule) id, rule, agent_id, session_id, thread_id, owner_user_id
			FROM conduct_events
			WHERE session_id = $7
			  AND outcome = 'reminded'
			  AND rule = ANY($8::text[])
			  AND ($9::bigint IS NULL OR thread_id = $9)
			  AND at >= $10
			  AND NOT EXISTS (
				  SELECT 1 FROM conduct_events f WHERE f.ref_event_id = conduct_events.id
			  )
			ORDER BY rule, at DESC, id DESC
		) r
		ON CONFLICT (ref_event_id) WHERE ref_event_id IS NOT NULL DO NOTHING
	`,
		normalizeEventTime(followed.At),
		positiveInt64Ptr(followed.AgentID),
		positiveInt64Ptr(followed.SessionID),
		positiveInt64Ptr(followed.ThreadID),
		positiveInt64Ptr(followed.OwnerUserID),
		marshalConductMeta(followed.Meta),
		sessionID,
		rules,
		positiveInt64Ptr(threadID),
		since.UTC(),
	)
	if err != nil {
		return fmt.Errorf("resolve session conduct reminder: %w", err)
	}
	return nil
}

// ResolveThreadReminders marks all unfollowed reminders for (threadID, rule)
// since cutoff as followed.
func (r *ConductRepo) ResolveThreadReminders(
	ctx context.Context,
	threadID int64,
	rule string,
	since time.Time,
	followed domain.ConductEventRecord,
) error {
	if r == nil || r.pool == nil || threadID <= 0 || strings.TrimSpace(rule) == "" {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO conduct_events (
			at, rule, outcome, ref_event_id,
			agent_id, session_id, thread_id, owner_user_id, meta
		)
		SELECT
			$1, r.rule, 'followed', r.id,
			COALESCE($2, r.agent_id),
			COALESCE($3, r.session_id),
			r.thread_id,
			COALESCE($4, r.owner_user_id),
			$5::jsonb
		FROM conduct_events r
		WHERE r.thread_id = $6
		  AND r.outcome = 'reminded'
		  AND r.rule = $7
		  AND r.at >= $8
		  AND NOT EXISTS (
			  SELECT 1 FROM conduct_events f WHERE f.ref_event_id = r.id
		  )
		ON CONFLICT (ref_event_id) WHERE ref_event_id IS NOT NULL DO NOTHING
	`,
		normalizeEventTime(followed.At),
		positiveInt64Ptr(followed.AgentID),
		positiveInt64Ptr(followed.SessionID),
		positiveInt64Ptr(followed.OwnerUserID),
		marshalConductMeta(followed.Meta),
		threadID,
		rule,
		since.UTC(),
	)
	if err != nil {
		return fmt.Errorf("resolve thread conduct reminders (%s): %w", rule, err)
	}
	return nil
}

// ResolveLatestAgentReminder marks the latest unfollowed reminder for
// (agentID, rule) since cutoff as followed.
func (r *ConductRepo) ResolveLatestAgentReminder(
	ctx context.Context,
	agentID int64,
	rule string,
	since time.Time,
	followed domain.ConductEventRecord,
) error {
	if r == nil || r.pool == nil || agentID <= 0 || strings.TrimSpace(rule) == "" {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO conduct_events (
			at, rule, outcome, ref_event_id,
			agent_id, session_id, thread_id, owner_user_id, meta
		)
		SELECT
			$1, r.rule, 'followed', r.id,
			COALESCE($2, r.agent_id),
			COALESCE($3, r.session_id),
			COALESCE($4, r.thread_id),
			COALESCE($5, r.owner_user_id),
			$6::jsonb
		FROM (
			SELECT id, rule, agent_id, session_id, thread_id, owner_user_id
			FROM conduct_events
			WHERE agent_id = $7
			  AND outcome = 'reminded'
			  AND rule = $8
			  AND at >= $9
			  AND NOT EXISTS (
				  SELECT 1 FROM conduct_events f WHERE f.ref_event_id = conduct_events.id
			  )
			ORDER BY at DESC, id DESC
			LIMIT 1
		) r
		ON CONFLICT (ref_event_id) WHERE ref_event_id IS NOT NULL DO NOTHING
	`,
		normalizeEventTime(followed.At),
		positiveInt64Ptr(followed.AgentID),
		positiveInt64Ptr(followed.SessionID),
		positiveInt64Ptr(followed.ThreadID),
		positiveInt64Ptr(followed.OwnerUserID),
		marshalConductMeta(followed.Meta),
		agentID,
		rule,
		since.UTC(),
	)
	if err != nil {
		return fmt.Errorf("resolve agent conduct reminder (%s): %w", rule, err)
	}
	return nil
}

// RecordWriteRefusal persists a 4xx write refusal into write_refusals.
func (r *ConductRepo) RecordWriteRefusal(ctx context.Context, rec domain.WriteRefusalRecord) error {
	if r == nil || r.pool == nil {
		return nil
	}
	norm := domain.NormalizeWriteRefusalRecord(rec)
	if norm.Status < 400 || norm.Status > 599 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO write_refusals (at, session_id, agent_id, thread_id, operation, status, code, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`,
		normalizeEventTime(norm.At),
		norm.SessionID,
		norm.AgentID,
		norm.ThreadID,
		norm.Operation,
		norm.Status,
		norm.Code,
		norm.UserAgent,
	)
	if err != nil {
		return fmt.Errorf("insert write_refusal (%s): %w", norm.Code, err)
	}
	return nil
}

// QueryConductWindow aggregates conduct events since cutoff into per-rule and
// per-agent summaries for GET /api/v3/admin/telemetry/functional.
func (r *ConductRepo) QueryConductWindow(
	ctx context.Context,
	days int,
	since time.Time,
	maxAgents int,
) (domain.ConductWindowReport, error) {
	if r == nil || r.pool == nil {
		return domain.EmptyConductWindowReport(days), nil
	}
	if maxAgents <= 0 {
		maxAgents = 30
	}
	cutoff := since.UTC()

	ruleRows, err := r.pool.Query(ctx, `
		SELECT
			e.rule,
			COUNT(*) FILTER (WHERE e.outcome = 'reminded')::bigint AS reminded,
			COUNT(*) FILTER (
				WHERE e.outcome = 'reminded'
				  AND EXISTS (SELECT 1 FROM conduct_events f WHERE f.ref_event_id = e.id)
			)::bigint AS followed,
			COUNT(*) FILTER (WHERE e.outcome = 'blocked')::bigint AS blocked
		FROM conduct_events e
		WHERE e.at >= $1
		  AND e.outcome IN ('reminded', 'blocked')
		GROUP BY e.rule
	`, cutoff)
	if err != nil {
		return domain.EmptyConductWindowReport(days), fmt.Errorf("query conduct by rule: %w", err)
	}
	defer ruleRows.Close()

	var rawRules []domain.ConductRuleStats
	for ruleRows.Next() {
		var row domain.ConductRuleStats
		if scanErr := ruleRows.Scan(&row.Rule, &row.Reminded, &row.Followed, &row.Blocked); scanErr != nil {
			return domain.EmptyConductWindowReport(days), fmt.Errorf("scan conduct rule: %w", scanErr)
		}
		rawRules = append(rawRules, row)
	}
	if err := ruleRows.Err(); err != nil {
		return domain.EmptyConductWindowReport(days), fmt.Errorf("iterate conduct rules: %w", err)
	}

	agentRows, err := r.pool.Query(ctx, `
		SELECT
			e.agent_id,
			COALESCE(m.owner_user_id, 0)::bigint AS owner_user_id,
			COALESCE(
				CASE
					WHEN a.name IS NOT NULL AND m.name IS NOT NULL AND m.name <> '' THEN a.name || '@' || m.name
					ELSE a.name
				END,
				''
			) AS agent_handle,
			COUNT(*) FILTER (WHERE e.outcome = 'reminded')::bigint AS reminded,
			COUNT(*) FILTER (
				WHERE e.outcome = 'reminded'
				  AND EXISTS (SELECT 1 FROM conduct_events f WHERE f.ref_event_id = e.id)
			)::bigint AS followed,
			COUNT(*) FILTER (WHERE e.outcome = 'blocked')::bigint AS blocked
		FROM conduct_events e
		LEFT JOIN agents a ON a.id = e.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		WHERE e.at >= $1
		  AND e.outcome IN ('reminded', 'blocked')
		  AND e.agent_id IS NOT NULL
		GROUP BY e.agent_id, m.owner_user_id, a.name, m.name
		ORDER BY (
			COUNT(*) FILTER (WHERE e.outcome = 'reminded') +
			COUNT(*) FILTER (WHERE e.outcome = 'blocked')
		) DESC, agent_handle ASC, e.agent_id ASC
		LIMIT $2
	`, cutoff, maxAgents)
	if err != nil {
		return domain.EmptyConductWindowReport(days), fmt.Errorf("query conduct by agent: %w", err)
	}
	defer agentRows.Close()

	var rawAgents []domain.ConductAgentStats
	for agentRows.Next() {
		var row domain.ConductAgentStats
		if scanErr := agentRows.Scan(&row.AgentID, &row.OwnerUserID, &row.AgentHandle, &row.Reminded, &row.Followed, &row.Blocked); scanErr != nil {
			return domain.EmptyConductWindowReport(days), fmt.Errorf("scan conduct agent: %w", scanErr)
		}
		rawAgents = append(rawAgents, row)
	}
	if err := agentRows.Err(); err != nil {
		return domain.EmptyConductWindowReport(days), fmt.Errorf("iterate conduct agents: %w", err)
	}

	return domain.BuildConductWindowReport(days, rawRules, rawAgents), nil
}
