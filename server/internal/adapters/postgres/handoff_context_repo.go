package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// handoffDocDateLabel formats a document/deck date for the successor inventory
// ("02/01 15:04" UTC, like message time labels). Empty when unknown.
func handoffDocDateLabel(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format("02/01 15:04")
}

// ResolveHandoffOriginalContext walks predecessor sessions to the first non-handoff spawn.
func (r *OrchestrationRepo) ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error) {
	q := QuerierFromContext(ctx, r.pool)
	for depth := 0; sessionID > 0 && depth < 100; depth++ {
		action, err := r.GetSessionLastSpawnAction(ctx, sessionID)
		if err != nil {
			return "", "", err
		}
		if action == nil || len(action.Parameters) == 0 {
			return "", "", nil
		}
		var params map[string]any
		if err := json.Unmarshal(action.Parameters, &params); err != nil {
			return "", "", fmt.Errorf("decode spawn context for session %d: %w", sessionID, err)
		}
		role, _ := params["original_role"].(string)
		brief, _ := params["original_brief"].(string)
		if strings.TrimSpace(role) != "" || strings.TrimSpace(brief) != "" {
			return strings.TrimSpace(role), strings.TrimSpace(brief), nil
		}
		handoffID := 0
		switch value := params["handoff_id"].(type) {
		case float64:
			handoffID = int(value)
		case int64:
			handoffID = int(value)
		}
		if handoffID == 0 {
			role, _ = params["role"].(string)
			brief, _ = params["brief"].(string)
			return strings.TrimSpace(role), strings.TrimSpace(brief), nil
		}
		if err := q.QueryRow(ctx, `SELECT session_id FROM handoffs WHERE id = $1`, handoffID).Scan(&sessionID); err != nil {
			return "", "", fmt.Errorf("resolve predecessor for handoff %d: %w", handoffID, err)
		}
	}
	return "", "", nil
}

// ResolveHandoffOriginalContext delegates lineage lookup for rescue instructions.
func (r *WorkerRepo) ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error) {
	return (&OrchestrationRepo{pool: r.pool}).ResolveHandoffOriginalContext(ctx, sessionID)
}
