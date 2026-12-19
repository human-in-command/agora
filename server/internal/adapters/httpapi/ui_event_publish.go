package httpapi

import (
	"context"
	"encoding/json"
	"fmt"

	"agora/server/internal/ports"
)

func (rt *Router) publishUIEvent(ctx context.Context, eventType string, threadID int64, payload any) {
	if rt.deps.EventBus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := ports.Event{
		Type:       eventType,
		Payload:    raw,
		OccurredAt: rt.deps.Clock.Now().UTC(),
	}
	if threadID <= 0 {
		return
	}

	seen := make(map[string]struct{}, 8)
	publishOnce := func(ch string) {
		if ch == "" {
			return
		}
		if _, dup := seen[ch]; dup {
			return
		}
		seen[ch] = struct{}{}
		evCopy := ev
		evCopy.Channel = ch
		_ = rt.deps.EventBus.Publish(ctx, ch, evCopy)
	}

	publishOnce(fmt.Sprintf("thread_%d", threadID))
	if rt.deps.DB == nil {
		return
	}

	// Route UI updates only to the thread's owner, team channel, and participating
	// human users, and wake up participating machine connectors.
	var (
		ownerUserID *int64
		teamID      *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&ownerUserID, &teamID); err == nil {
		if ownerUserID != nil && *ownerUserID > 0 {
			publishOnce(UIUserEventChannel(*ownerUserID))
		}
		if teamID != nil && *teamID > 0 {
			publishOnce(UITeamEventChannel(*teamID))
		}
	}

	rt.publishThreadParticipantChannels(ctx, threadID, publishOnce)
}

// publishThreadParticipantChannels routes UI updates to the machines and human
// users participating in the thread, so their connectors wake up on the event.
func (rt *Router) publishThreadParticipantChannels(ctx context.Context, threadID int64, publishOnce func(string)) {
	if rt.deps.DB == nil {
		return
	}
	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT a.machine_id, a.user_id
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		WHERE tp.thread_id = $1
	`, threadID)
	if qErr != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var (
			machineID *int64
			userID    *int64
		)
		if scanErr := rows.Scan(&machineID, &userID); scanErr == nil {
			if machineID != nil && *machineID > 0 {
				publishOnce(fmt.Sprintf("machine_%d", *machineID))
			}
			if userID != nil && *userID > 0 {
				publishOnce(UIUserEventChannel(*userID))
			}
		}
	}
}
