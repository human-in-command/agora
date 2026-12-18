package httpapi

import (
	"context"
	"fmt"
	"strings"

	"agora/server/internal/domain"
)

func (rt *Router) ensureHumanAgent(ctx context.Context, actor domain.Actor) (int64, string, error) {
	if err := rt.requireDB(); err != nil {
		return 0, "", err
	}
	var (
		agentID   int64
		agentName string
		machName  string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.user_id = $1 AND a.agent_type = 'human'
		ORDER BY a.id ASC
		LIMIT 1
	`, actor.UserID).Scan(&agentID, &agentName, &machName)
	if err == nil {
		return agentID, agentName + "@" + machName, nil
	}
	if !isNoRows(err) {
		return 0, "", fmt.Errorf("lookup human agent: %w", err)
	}

	// Ensure an interface machine exists for the user, then create their human agent row.
	var machID int64
	err = rt.deps.DB.QueryRow(ctx, `
		SELECT id, name FROM machines
		WHERE owner_user_id = $1 AND is_interface = TRUE AND retired_at IS NULL
		ORDER BY id ASC
		LIMIT 1
	`, actor.UserID).Scan(&machID, &machName)
	if isNoRows(err) {
		machName = "agora"
		err = rt.deps.DB.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
			VALUES ($1, $2, 'application', TRUE, TRUE)
			ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
			RETURNING id, name
		`, actor.UserID, machName).Scan(&machID, &machName)
	}
	if err != nil {
		return 0, "", fmt.Errorf("ensure interface machine: %w", err)
	}

	name := strings.ToLower(strings.TrimSpace(actor.UserLogin))
	if len(name) < 2 {
		name = "human"
	}
	err = rt.deps.DB.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
		VALUES ($1, 'human', $2, '', $3)
		ON CONFLICT (machine_id, name) DO UPDATE
		SET last_seen_at = now(),
		    user_id = COALESCE(agents.user_id, EXCLUDED.user_id)
		RETURNING id, name
	`, machID, name, actor.UserID).Scan(&agentID, &agentName)
	if err != nil {
		return 0, "", fmt.Errorf("ensure human agent: %w", err)
	}
	return agentID, agentName + "@" + machName, nil
}
