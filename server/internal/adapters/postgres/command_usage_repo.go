package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// CommandUsageRepo implements ports.CommandUsageRepository against PostgreSQL.
type CommandUsageRepo struct {
	pool *pgxpool.Pool
}

var _ ports.CommandUsageRepository = (*CommandUsageRepo)(nil)

// NewCommandUsageRepo creates a CommandUsageRepo bound to pool.
func NewCommandUsageRepo(pool *pgxpool.Pool) *CommandUsageRepo {
	return &CommandUsageRepo{pool: pool}
}

// AddCommandUsage adds a batch in one statement, all or nothing.
func (r *CommandUsageRepo) AddCommandUsage(
	ctx context.Context,
	machineID int64,
	day time.Time,
	totals []domain.CommandUsageTotal,
) error {
	if len(totals) == 0 {
		return nil
	}
	n := len(totals)
	sessions, commands, outcomes := make([]int64, n), make([]string, n), make([]string, n)
	errs, bounds, uses := make([]string, n), make([]int32, n), make([]int64, n)
	for i, t := range totals {
		sessions[i], commands[i], outcomes[i] = t.SessionID, t.Command, t.Outcome
		errs[i], bounds[i], uses[i] = t.Error, int32(t.LeMS), t.Uses
	}
	// Sorted, so that two batches of the same day never lock each other.
	_, err := QuerierFromContext(ctx, r.pool).Exec(ctx, `
		INSERT INTO command_usage AS u (day, agent_id, command, outcome, error, le_ms, uses)
		SELECT $1::date, COALESCE(a.id, 0), t.command, t.outcome, t.error, t.le_ms, SUM(t.uses)::bigint
		FROM unnest($3::bigint[], $4::text[], $5::text[], $6::text[], $7::int[], $8::bigint[])
		     AS t(session_id, command, outcome, error, le_ms, uses)
		LEFT JOIN sessions s ON s.id = t.session_id
		LEFT JOIN agents a ON a.id = s.agent_id AND a.machine_id = $2
		GROUP BY COALESCE(a.id, 0), t.command, t.outcome, t.error, t.le_ms
		ORDER BY 2, 3, 4, 5, 6
		ON CONFLICT (day, agent_id, command, outcome, error, le_ms)
		DO UPDATE SET uses = u.uses + EXCLUDED.uses
	`, day.UTC(), machineID, sessions, commands, outcomes, errs, bounds, uses)
	if err != nil {
		return fmt.Errorf("add command usage: %w", err)
	}
	return nil
}

// QueryCommandUsage aggregates the totals since a day.
func (r *CommandUsageRepo) QueryCommandUsage(ctx context.Context, days int, since time.Time) (domain.CommandUsageWindow, error) {
	empty := domain.BuildCommandUsageWindow(days, nil, nil)

	rows, err := r.pool.Query(ctx, `
		SELECT command, outcome, error, le_ms, SUM(uses)::bigint
		FROM command_usage
		WHERE day >= $1::date
		GROUP BY command, outcome, error, le_ms
	`, since.UTC())
	if err != nil {
		return empty, fmt.Errorf("query command usage: %w", err)
	}
	defer rows.Close()
	var commands []domain.CommandUsageCount
	for rows.Next() {
		var c domain.CommandUsageCount
		if err := rows.Scan(&c.Command, &c.Outcome, &c.Error, &c.LeMS, &c.Uses); err != nil {
			return empty, fmt.Errorf("scan command usage: %w", err)
		}
		commands = append(commands, c)
	}
	if err := rows.Err(); err != nil {
		return empty, fmt.Errorf("iterate command usage: %w", err)
	}

	agentRows, err := r.pool.Query(ctx, `
		SELECT u.agent_id, m.owner_user_id, a.name || '@' || m.name, u.outcome, SUM(u.uses)::bigint
		FROM command_usage u
		JOIN agents a ON a.id = u.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE u.day >= $1::date
		GROUP BY u.agent_id, m.owner_user_id, a.name, m.name, u.outcome
	`, since.UTC())
	if err != nil {
		return empty, fmt.Errorf("query command usage by agent: %w", err)
	}
	defer agentRows.Close()
	var agents []domain.CommandAgentCount
	for agentRows.Next() {
		var a domain.CommandAgentCount
		if err := agentRows.Scan(&a.AgentID, &a.OwnerUserID, &a.AgentHandle, &a.Outcome, &a.Uses); err != nil {
			return empty, fmt.Errorf("scan command usage by agent: %w", err)
		}
		agents = append(agents, a)
	}
	if err := agentRows.Err(); err != nil {
		return empty, fmt.Errorf("iterate command usage by agent: %w", err)
	}
	return domain.BuildCommandUsageWindow(days, commands, agents), nil
}
