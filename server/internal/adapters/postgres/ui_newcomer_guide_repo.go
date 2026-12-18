package postgres

import (
	"context"
	"fmt"

	"agora/server/internal/domain"
)

// loadNewcomerGuide reads what the three-step guide is decided from (the person's
// machines, their tools and decisions, whether an agent has replied) and lets the domain
// decide. It returns nil once an agent has replied.
func (r *UIRepo) loadNewcomerGuide(ctx context.Context, userID int64) (*domain.NewcomerGuide, error) {
	var facts domain.NewcomerFacts
	// An agent replied: a message written by a non-human agent in a thread one of the
	// person's human agents takes part in.
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT EXISTS (
		  SELECT 1
		  FROM messages m
		  JOIN agents au ON au.id = m.author_agent AND au.agent_type <> 'human'
		  JOIN thread_participants tp ON tp.thread_id = m.thread_id
		  JOIN agents ah ON ah.id = tp.agent_id AND ah.user_id = $1
		  WHERE m.kind IN ('message', 'request'))
	`, userID).Scan(&facts.AgentReplied); err != nil {
		return nil, fmt.Errorf("query newcomer agent reply: %w", err)
	}
	if facts.AgentReplied {
		return nil, nil
	}

	rows, err := r.q(ctx).Query(ctx, `
		SELECT m.id, m.name FROM machines m
		WHERE m.owner_user_id = $1 AND m.kind = 'machine' AND m.retired_at IS NULL
		  AND NOT m.is_operator AND NOT m.is_interface
		ORDER BY m.id
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query newcomer machines: %w", err)
	}
	defer rows.Close()
	index := map[int64]int{}
	for rows.Next() {
		var (
			id   int64
			name string
		)
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan newcomer machine: %w", err)
		}
		index[id] = len(facts.Machines)
		facts.Machines = append(facts.Machines, domain.NewcomerMachine{ID: id, Name: name})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(facts.Machines) == 0 {
		return domain.BuildNewcomerGuide(facts, domain.DefaultToolCatalog()), nil
	}

	// Tools of those machines, with the owner's decision (none: ''), the "absent" mark the
	// connector puts in a tool's declaration.
	tools, err := r.q(ctx).Query(ctx, `
		SELECT i.machine_id, i.tool, COALESCE(i.version, ''),
		       COALESCE(c.state, ''),
		       COALESCE(i.capabilities->>'etat', i.capabilities->>'state', '') = 'absent',
		       COALESCE(jsonb_exists(i.capabilities->'missing', $2), false),
		       COALESCE(i.capabilities->'missing'->>$2, ''),
		       COALESCE(i.capabilities->'missing_kinds'->>$2, '')
		FROM installations i
		JOIN machines m ON m.id = i.machine_id
		LEFT JOIN inventory_choices c
		       ON c.machine_id = i.machine_id AND c.kind = 'tool' AND c.key = i.tool
		WHERE m.owner_user_id = $1 AND m.kind = 'machine' AND m.retired_at IS NULL
		  AND NOT m.is_operator AND NOT m.is_interface
		ORDER BY i.machine_id, i.tool
	`, userID, domain.SpawnCapabilityKey)
	if err != nil {
		return nil, fmt.Errorf("query newcomer tools: %w", err)
	}
	defer tools.Close()
	for tools.Next() {
		var (
			machineID int64
			t         domain.NewcomerTool
		)
		if err := tools.Scan(&machineID, &t.Tool, &t.Version, &t.Decision, &t.Absent, &t.SpawnMissing, &t.SpawnReason, &t.SpawnKind); err != nil {
			return nil, fmt.Errorf("scan newcomer tool: %w", err)
		}
		if i, ok := index[machineID]; ok {
			facts.Machines[i].Tools = append(facts.Machines[i].Tools, t)
		}
	}
	if err := tools.Err(); err != nil {
		return nil, err
	}
	return domain.BuildNewcomerGuide(facts, domain.DefaultToolCatalog()), nil
}
