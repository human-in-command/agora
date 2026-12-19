package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"github.com/jackc/pgx/v5"
)

func (rt *Router) lookupDeckActor(ctx context.Context, actor domain.Actor) (agentID int64, sessionID *int64, displayName string, err error) {
	if actor.Kind == domain.ActorOperator {
		if actor.UserID <= 0 {
			return 0, nil, "", domain.Conflict(apiv3.RefusalCode("no_user"), "This action requires a signed-in human operator.", "Sign in to the web interface.")
		}
		agID, handle, err := rt.ensureHumanAgent(ctx, actor)
		if err != nil {
			return 0, nil, "", err
		}
		name := rt.lookupHumanDisplayName(ctx, actor.UserID)
		if name == "" {
			name = strings.Split(handle, "@")[0]
		}
		return agID, nil, name, nil
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var sid *int64
		if actor.SessionID > 0 {
			v := actor.SessionID
			sid = &v
		}
		name := actor.AgentName
		if name == "" {
			name = actor.SessionCode
		}
		return actor.AgentID, sid, name, nil
	}
	return 0, nil, "", domain.ErrUnauthorized
}

func (rt *Router) loadThreadForDeckAction(ctx context.Context, actor domain.Actor, threadID int64, requireOpen bool) (domain.ThreadSummary, error) {
	if actor.Kind == domain.ActorOperator {
		t, err := rt.loadVisibleThread(ctx, actor.UserID, threadID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if requireOpen && t.State != "open" {
			return domain.ThreadSummary{}, deckThreadClosedConflict()
		}
		return domain.ThreadSummary{
			ID:          t.ID,
			OwnerUserID: t.OwnerUserID,
			TeamID:      t.TeamID,
			Subject:     t.Subject,
			State:       t.State,
		}, nil
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		ts, err := rt.readSessionDeckThread(ctx, actor, threadID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if requireOpen && ts.State != "open" {
			return domain.ThreadSummary{}, deckThreadClosedConflict()
		}
		return ts, nil
	}
	return domain.ThreadSummary{}, domain.ErrUnauthorized
}

func deckThreadClosedConflict() error {
	return domain.Conflict(apiv3.CodeThreadClosed, "This thread is closed or archived.", "Reopen the thread before modifying its documents.")
}

// readSessionDeckThread loads the thread a session works in: through the content
// service when there is one, else straight from the database with the
// participation and scope checks.
func (rt *Router) readSessionDeckThread(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if rt.deps.Content != nil {
		return rt.deps.Content.RequireThreadReadable(ctx, actor, threadID)
	}
	var ts domain.ThreadSummary
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT id, scope, owner_user_id, team_id, subject, state
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&ts.ID, &ts.Scope, &ts.OwnerUserID, &ts.TeamID, &ts.Subject, &ts.State)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.ThreadSummary{}, fmt.Errorf("load thread %d: %w", threadID, err)
	}
	var participant bool
	_ = rt.deps.DB.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM thread_participants WHERE thread_id = $1 AND agent_id = $2)
	`, threadID, actor.AgentID).Scan(&participant)
	if !participant {
		if !domain.IsThreadInSessionScope(actor, ts, false) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.ThreadSummary{}, domain.Forbidden(apiv3.CodeNotParticipant, "You are not a participant of this thread.", "Join the thread first.")
	}
	return ts, nil
}

func (rt *Router) insertDeckSystemMessage(ctx context.Context, tx pgx.Tx, th domain.ThreadSummary, causedByAgent int64, content string, eventData map[string]any, now time.Time) (int64, error) {
	rawEventData, err := json.Marshal(eventData)
	if err != nil {
		return 0, fmt.Errorf("marshal event_data: %w", err)
	}
	var msgID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', NULL, $4, $5, 'document', $6::jsonb, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, causedByAgent, content, rawEventData, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert deck system message: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, th.ID); err != nil {
		return 0, fmt.Errorf("update thread last_message_id: %w", err)
	}
	return msgID, nil
}
