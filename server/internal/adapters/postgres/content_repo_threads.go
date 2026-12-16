package postgres

// ContentRepo thread messaging: message appends (plain, reply, system), event data
// updates, human-agent resolution, thread requests, agent thread sessions, session
// chains and deck breadcrumbs.

import (
	"agora/server/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
	"unicode/utf8"
)

func (r *ContentRepo) AppendThreadMessage(
	ctx context.Context,
	thread domain.ThreadSummary,
	kind string,
	authorAgent *int64,
	authorSession *int64,
	causedByAgent *int64,
	causedBySession *int64,
	content string,
	viewingDoc *int64,
	event *string,
	now time.Time,
) (int64, error) {
	return r.AppendThreadMessageWithReply(ctx, thread, kind, authorAgent, authorSession, causedByAgent, causedBySession, content, nil, viewingDoc, event, now)
}

func (r *ContentRepo) AppendThreadMessageWithReply(
	ctx context.Context,
	thread domain.ThreadSummary,
	kind string,
	authorAgent *int64,
	authorSession *int64,
	causedByAgent *int64,
	causedBySession *int64,
	content string,
	replyTo *int64,
	viewingDoc *int64,
	event *string,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var validReplyTo *int64
	if replyTo != nil && *replyTo > 0 {
		var exists bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE id = $1 AND thread_id = $2)`, *replyTo, thread.ID).Scan(&exists); err == nil && exists {
			id := *replyTo
			validReplyTo = &id
		}
	}
	var msgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			author_agent, author_session, caused_by_agent, caused_by_session,
			content, reply_to, viewing_doc, event, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id
	`, thread.ID, thread.OwnerUserID, thread.TeamID, kind,
		authorAgent, authorSession, causedByAgent, causedBySession,
		content, validReplyTo, viewingDoc, event, now,
	).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert thread message in thread %d: %w", thread.ID, err)
	}

	_, err = q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = $1, last_activity_at = $2
		WHERE id = $3
	`, msgID, now, thread.ID)
	if err != nil {
		return 0, fmt.Errorf("update thread %d last_message_id: %w", thread.ID, err)
	}
	return msgID, nil
}

func (r *ContentRepo) AppendThreadSystemMessage(
	ctx context.Context,
	thread domain.ThreadSummary,
	causedByAgent *int64,
	causedBySession *int64,
	content string,
	event string,
	eventData map[string]any,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var rawEventData []byte
	if eventData != nil {
		var err error
		rawEventData, err = json.Marshal(eventData)
		if err != nil {
			return 0, fmt.Errorf("marshal system message event_data: %w", err)
		}
	}
	var evPtr *string
	if event != "" {
		evPtr = &event
	}
	var msgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		) VALUES ($1, $2, $3, 'system', $4, $5, $6, $7, $8, $9)
		RETURNING id
	`, thread.ID, thread.OwnerUserID, thread.TeamID,
		causedByAgent, causedBySession,
		content, evPtr, rawEventData, now,
	).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert thread system message in thread %d: %w", thread.ID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = $1, last_activity_at = $2
		WHERE id = $3
	`, msgID, now, thread.ID)
	if err != nil {
		return 0, fmt.Errorf("update thread %d last_message_id: %w", thread.ID, err)
	}
	return msgID, nil
}

func (r *ContentRepo) UpdateMessageEventData(ctx context.Context, messageID int64, eventData map[string]any) error {
	q := QuerierFromContext(ctx, r.pool)
	rawEventData, err := json.Marshal(eventData)
	if err != nil {
		return fmt.Errorf("marshal message %d event_data: %w", messageID, err)
	}
	_, err = q.Exec(ctx, `UPDATE messages SET event_data = $1 WHERE id = $2`, rawEventData, messageID)
	if err != nil {
		return fmt.Errorf("update message %d event_data: %w", messageID, err)
	}
	return nil
}

// --- Documents ---

func (r *ContentRepo) ResolveThreadHumanAgentIDs(ctx context.Context, thread domain.ThreadSummary, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT a.id
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		WHERE tp.thread_id = $1
		  AND a.agent_type IN ('human', 'humain')
		ORDER BY a.id ASC
	`, thread.ID)
	if err != nil {
		return nil, fmt.Errorf("resolve thread %d human participants: %w", thread.ID, err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan human participant: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(ids) > 0 {
		return ids, nil
	}
	if thread.OwnerUserID != nil && *thread.OwnerUserID > 0 {
		var ownerAgentID int64
		err := q.QueryRow(ctx, `
			SELECT id
			FROM agents
			WHERE user_id = $1 AND agent_type IN ('human', 'humain')
			ORDER BY id ASC
			LIMIT 1
		`, *thread.OwnerUserID).Scan(&ownerAgentID)
		if err == nil && ownerAgentID > 0 {
			return []int64{ownerAgentID}, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("lookup owner human agent for thread %d: %w", thread.ID, err)
		}
		var login string
		err = q.QueryRow(ctx, `SELECT login FROM users WHERE id = $1`, *thread.OwnerUserID).Scan(&login)
		if err == nil && login != "" {
			ensuredID, err := r.EnsureHumanAgent(ctx, *thread.OwnerUserID, login, now)
			if err != nil {
				return nil, err
			}
			return []int64{ensuredID}, nil
		}
	}
	return nil, nil
}

func (r *ContentRepo) AppendThreadRequest(
	ctx context.Context,
	thread domain.ThreadSummary,
	authorAgentID int64,
	content string,
	summary string,
	optionsJSON []byte,
	recommended *int,
	recipientAgentIDs []int64,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var summaryParam any
	if summary != "" {
		summaryParam = summary
	}
	var optionsParam any
	if len(optionsJSON) > 0 {
		optionsParam = optionsJSON
	}
	var msgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			author_agent, author_session, content, summary,
			options, recommended, created_at
		) VALUES ($1, $2, $3, 'request', $4, NULL, $5, $6, $7, $8, $9)
		RETURNING id
	`, thread.ID, thread.OwnerUserID, thread.TeamID,
		authorAgentID, content, summaryParam,
		optionsParam, recommended, now,
	).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert gateway ask request in thread %d: %w", thread.ID, err)
	}
	for _, recipientID := range recipientAgentIDs {
		if _, err := q.Exec(ctx, `
			INSERT INTO request_statuses (message_id, agent_id, session_id)
			VALUES ($1, $2, NULL)
		`, msgID, recipientID); err != nil {
			return 0, fmt.Errorf("insert request status for message %d recipient %d: %w", msgID, recipientID, err)
		}
	}
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = $1, last_activity_at = $2
		WHERE id = $3
	`, msgID, now, thread.ID); err != nil {
		return 0, fmt.Errorf("update thread %d last_message_id: %w", thread.ID, err)
	}
	return msgID, nil
}

// ListAgentThreadSessions returns the agent's participations in a thread: a nil
// entry stands for the whole agent, otherwise a session id.
func (r *ContentRepo) ListAgentThreadSessions(ctx context.Context, threadID, agentID int64) ([]*int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT session_id FROM thread_participants
		WHERE thread_id = $1 AND agent_id = $2
		ORDER BY id ASC
	`, threadID, agentID)
	if err != nil {
		return nil, fmt.Errorf("list agent thread sessions: %w", err)
	}
	defer rows.Close()
	var out []*int64
	for rows.Next() {
		var sid *int64
		if err := rows.Scan(&sid); err != nil {
			return nil, fmt.Errorf("scan agent thread session: %w", err)
		}
		out = append(out, sid)
	}
	return out, rows.Err()
}

const doneSessionChainMax = 32

// DoneSessionChain follows completed handoffs from a session to its successors.
// Each link tells whether the session is still open. A cycle or more than
// doneSessionChainMax links stops the walk.
func (r *ContentRepo) DoneSessionChain(ctx context.Context, sessionID int64) ([]domain.SessionChainLink, error) {
	return doneSessionChain(ctx, QuerierFromContext(ctx, r.pool), sessionID)
}

func doneSessionChain(ctx context.Context, q Querier, sessionID int64) ([]domain.SessionChainLink, error) {
	var out []domain.SessionChainLink
	seen := map[int64]struct{}{}
	cur := sessionID
	for cur > 0 && len(out) < doneSessionChainMax {
		if _, dup := seen[cur]; dup {
			break
		}
		seen[cur] = struct{}{}
		var endedAt *time.Time
		var agentID int64
		if err := q.QueryRow(ctx, `SELECT agent_id, ended_at FROM sessions WHERE id = $1`, cur).Scan(&agentID, &endedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			return nil, fmt.Errorf("load session %d for chain: %w", cur, err)
		}
		out = append(out, domain.SessionChainLink{SessionID: cur, AgentID: agentID, Alive: endedAt == nil})
		var next *int64
		err := q.QueryRow(ctx, `
			SELECT successor_session_id FROM handoffs
			WHERE session_id = $1 AND state = 'done' AND successor_session_id IS NOT NULL
			ORDER BY id DESC LIMIT 1
		`, cur).Scan(&next)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			return nil, fmt.Errorf("load successor of session %d: %w", cur, err)
		}
		if next == nil {
			break
		}
		cur = *next
	}
	return out, nil
}

// InsertDeckBreadcrumb stores a one-line signal for an agent (or one of its sessions).
func (r *ContentRepo) InsertDeckBreadcrumb(ctx context.Context, toAgent int64, toSession *int64, threadID int64, fromAgent int64, line string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	if len(line) > domain.BreadcrumbLineMax {
		line = line[:domain.BreadcrumbLineMax]
		for len(line) > 0 && !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
	}
	var from *int64
	if fromAgent > 0 {
		from = &fromAgent
	}
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, from_agent, kind, line, created_at)
		VALUES ($1, $2, $3, $4, 'signal', $5, $6)
		RETURNING id
	`, toAgent, toSession, threadID, from, line, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert deck breadcrumb: %w", err)
	}
	return id, nil
}

// GetAgentName returns an agent's display name.
func (r *ContentRepo) GetAgentName(ctx context.Context, agentID int64) (string, error) {
	q := QuerierFromContext(ctx, r.pool)
	var name string
	if err := q.QueryRow(ctx, `SELECT name FROM agents WHERE id = $1`, agentID).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", domain.ErrNotFound
		}
		return "", fmt.Errorf("get agent name: %w", err)
	}
	return name, nil
}

// GetAgentMachineID returns the owning machine ID for an agent so callers can
// publish real-time wakeups on the machine's EventBus channel.
func (r *ContentRepo) GetAgentMachineID(ctx context.Context, agentID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var machineID int64
	if err := q.QueryRow(ctx, `SELECT machine_id FROM agents WHERE id = $1`, agentID).Scan(&machineID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get agent machine id: %w", err)
	}
	return machineID, nil
}

// --- Multi-thread document attachments (deck_threads) ---
