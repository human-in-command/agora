package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ContentRepo implements ports.ContentRepository backed by PostgreSQL.
type ContentRepo struct {
	pool *pgxpool.Pool
}

var _ ports.ContentRepository = (*ContentRepo)(nil)

// NewContentRepo creates a ContentRepo bound to pool.
func NewContentRepo(pool *pgxpool.Pool) *ContentRepo {
	return &ContentRepo{pool: pool}
}

func (r *ContentRepo) GetThreadSummary(ctx context.Context, threadID int64) (domain.ThreadSummary, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.ThreadSummary
	err := q.QueryRow(ctx, `
		SELECT id, subject, state, scope, COALESCE(access, 'free'), COALESCE(team_visibility, 'team'),
		       owner_user_id, team_id, created_by, last_message_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(
		&out.ID, &out.Subject, &out.State, &out.Scope, &out.Access, &out.TeamVisibility,
		&out.OwnerUserID, &out.TeamID, &out.CreatedBy, &out.LastMessageID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadSummary{}, domain.ErrNotFound
		}
		return domain.ThreadSummary{}, fmt.Errorf("get thread summary %d: %w", threadID, err)
	}
	return out, nil
}

func (r *ContentRepo) HasSessionTeamThreadScope(ctx context.Context, threadID, teamID, agentID int64, sessionID *int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM availabilities av
			JOIN agents a ON a.id = av.agent_id
			JOIN machines m ON m.id = a.machine_id
			JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE av.agent_id = $1
			  AND av.team_id = $2
			  AND av.revoked_at IS NULL
			  AND (av.expires_at IS NULL OR av.expires_at > now())
			  AND COALESCE(mb.role, 'member') <> 'guest'
			  AND $3::bigint IS NOT NULL
			  AND $3::bigint > 0
			  AND av.liaison_session_id = $3
		) OR EXISTS (
			SELECT 1
			FROM thread_agent_grants g
			JOIN threads t ON t.id = g.thread_id
			WHERE g.thread_id = $4
			  AND g.agent_id = $1
			  AND g.revoked_at IS NULL
			  AND t.state = 'open'
		)
	`, agentID, teamID, sessionID, threadID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check session team thread scope (%d, %d): %w", threadID, agentID, err)
	}
	return ok, nil
}

func (r *ContentRepo) IsAgentParticipantInAnyThread(ctx context.Context, agentID int64, threadIDs []int64) (bool, error) {
	if agentID <= 0 || len(threadIDs) == 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM thread_participants
			WHERE agent_id = $1 AND thread_id = ANY($2::bigint[])
		)
	`, agentID, threadIDs).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check agent %d participant in threads: %w", agentID, err)
	}
	return exists, nil
}

func (r *ContentRepo) IsThreadParticipant(ctx context.Context, threadID, agentID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
		)
	`, threadID, agentID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check thread participant (%d, %d): %w", threadID, agentID, err)
	}
	return exists, nil
}

func (r *ContentRepo) IsUserThreadMember(ctx context.Context, threadID, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM threads t
			WHERE t.id = $1
			  AND (
				  (t.scope = 'personal' AND t.owner_user_id = $2)
				  OR (
					  t.scope = 'team'
					  AND t.team_id IS NOT NULL
					  AND (
						  (
							  COALESCE(t.team_visibility, 'team') = 'team'
							  AND EXISTS (
								  SELECT 1 FROM team_members tm
								  JOIN teams team ON team.id = tm.team_id
								  LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
								  WHERE tm.team_id = t.team_id
								    AND tm.user_id = $2
								    AND COALESCE(mb.role, 'member') <> 'guest'
							  )
						  )
						  OR EXISTS (
							  SELECT 1 FROM thread_participants tp
							  JOIN agents a ON a.id = tp.agent_id
							  JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $2
							  WHERE tp.thread_id = t.id
							    AND a.user_id = $2
							    AND a.agent_type IN ('human', 'humain')
						  )
						  OR EXISTS (
							  SELECT 1 FROM thread_participants tp
							  JOIN agents a ON a.id = tp.agent_id
							  JOIN machines m ON m.id = a.machine_id
							  JOIN availabilities av ON av.agent_id = a.id
							    AND av.team_id = t.team_id
							    AND av.liaison_session_id = tp.session_id
							    AND av.revoked_at IS NULL
							    AND (av.expires_at IS NULL OR av.expires_at > now())
							  JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = m.owner_user_id
							  JOIN teams team ON team.id = tm.team_id
							  LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
							  WHERE tp.thread_id = t.id
							    AND tp.session_id IS NOT NULL
							    AND a.agent_type NOT IN ('human', 'humain')
							    AND m.owner_user_id = $2
							    AND COALESCE(mb.role, 'member') <> 'guest'
						  )
					  )
				  )
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check thread user member (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *ContentRepo) GetAgentOwnerUserID(ctx context.Context, agentID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var ownerUserID int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(m.owner_user_id, 0)
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, agentID).Scan(&ownerUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get agent %d owner_user_id: %w", agentID, err)
	}
	return ownerUserID, nil
}

func (r *ContentRepo) EnsureHumanAgent(ctx context.Context, userID int64, login string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var agentID int64
	err := q.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id LIMIT 1
	`, userID).Scan(&agentID)
	if err == nil {
		return agentID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("lookup human agent for user %d: %w", userID, err)
	}

	machineID, err := r.ensureVirtualMachine(ctx, userID, "agora", true, now)
	if err != nil {
		return 0, err
	}
	name := login
	if len(name) < 2 {
		name = fmt.Sprintf("user-%d", userID)
	}
	if len(name) > 63 {
		name = name[:63]
	}

	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
		ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id
	`, machineID, name, userID, now).Scan(&agentID)
	if err != nil {
		return 0, fmt.Errorf("ensure human agent for user %d: %w", userID, err)
	}
	return agentID, nil
}

func (r *ContentRepo) EnsureGuestAgent(ctx context.Context, ownerUserID int64, uniqueName string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	machineID, err := r.ensureVirtualMachine(ctx, ownerUserID, "gateway", false, now)
	if err != nil {
		return 0, err
	}
	if len(uniqueName) < 2 {
		uniqueName = "guest-user"
	}
	if len(uniqueName) > 63 {
		uniqueName = uniqueName[:63]
	}
	var agentID int64
	err = q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'guest', $2, 'gateway', NULL, $3, $3)
		RETURNING id
	`, machineID, uniqueName, now).Scan(&agentID)
	if err != nil {
		return 0, fmt.Errorf("create guest agent %q: %w", uniqueName, err)
	}
	return agentID, nil
}

func (r *ContentRepo) ensureVirtualMachine(ctx context.Context, ownerUserID int64, name string, isInterface bool, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		SELECT id FROM machines WHERE owner_user_id = $1 AND name = $2
	`, ownerUserID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("lookup virtual machine %q: %w", name, err)
	}
	err = q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, $2, 'application', FALSE, $3, $4)
		ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = machines.is_interface OR EXCLUDED.is_interface
		RETURNING id
	`, ownerUserID, name, isInterface, now).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("create virtual machine %q: %w", name, err)
	}
	return id, nil
}

func (r *ContentRepo) AddThreadParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64, role string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if role == "" {
		role = "member"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, threadID, agentID, sessionID, role, now)
	if err != nil {
		return fmt.Errorf("add thread participant (%d, %d): %w", threadID, agentID, err)
	}
	return nil
}

func (r *ContentRepo) ListActiveParticipantSessionIDs(ctx context.Context, threadID int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT s.id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		JOIN agents a ON a.id = tp.agent_id
		LEFT JOIN machines m ON m.id = a.machine_id
		JOIN sessions s ON s.agent_id = tp.agent_id
		LEFT JOIN session_deliverers sd ON sd.session_id = s.id
		WHERE tp.thread_id = $1
		  AND s.ended_at IS NULL
		  AND (tp.session_id IS NULL OR tp.session_id = s.id)
		  AND a.agent_type NOT IN ('human', 'humain')
		  AND COALESCE(sd.deliverer, s.deliverer) IN ('connector', 'connecteur')
		  AND (
		      (t.scope = 'personal' AND (t.owner_user_id IS NULL OR t.owner_user_id = COALESCE(a.user_id, m.owner_user_id)))
		      OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
		          EXISTS (
		              SELECT 1
		              FROM availabilities av
		              JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		              JOIN teams team ON team.id = tm.team_id
		              LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		              WHERE av.agent_id = a.id
		                AND av.team_id = t.team_id
		                AND av.liaison_session_id = s.id
		                AND av.revoked_at IS NULL
		                AND (av.expires_at IS NULL OR av.expires_at > now())
		                AND COALESCE(mb.role, 'member') <> 'guest'
		          )
		          OR EXISTS (
		              SELECT 1 FROM thread_agent_grants g
		              WHERE g.thread_id = t.id AND g.agent_id = a.id AND g.revoked_at IS NULL
		          )
		      ))
		  )
		ORDER BY s.id
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list active participant sessions for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan participant session id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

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

func (r *ContentRepo) CreateDocument(ctx context.Context, doc domain.Document, pinned bool, actorLabel string, now time.Time) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	audience := doc.Audience
	if audience == "" {
		audience = "human"
	}
	var pinnedAt *time.Time
	var pinnedBy *string
	if pinned {
		t := now
		pinnedAt = &t
		if actorLabel != "" {
			lbl := actorLabel
			pinnedBy = &lbl
		}
	}

	var deckID int64
	err := q.QueryRow(ctx, `
		INSERT INTO decks (
			thread_id, title, owner_agent, created_session, created_at,
			nature, audience, pinned_at, pinned_by,
			state, round, ready_at, ready_by, ready_session
		) VALUES ($1, $2, $3, $4, $5, 'read', $6, $7, $8, 'ready', 1, $5, $3, $4)
		RETURNING id
	`, doc.ThreadID, doc.Title, doc.CreatedBy, doc.CreatedSession, now, audience, pinnedAt, pinnedBy).Scan(&deckID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create backing deck for document: %w", err)
	}

	var blockID int64
	err = q.QueryRow(ctx, `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, content, version,
			created_by, created_session, created_at,
			owner_agent, updated_by, updated_session, updated_at, choices, beside
		) VALUES ($1, $2, 1, 1, 'text', $3, 1, $4, $5, $6, $4, $4, $5, $6, '[]', FALSE)
		RETURNING id
	`, deckID, doc.ThreadID, doc.Content, doc.CreatedBy, doc.CreatedSession, now).Scan(&blockID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create backing block for document: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, round, operation, content, position, archived, by_agent, by_session, at)
		VALUES ($1, 1, 1, 'add', $2, 1, FALSE, $3, $4, $5)
	`, blockID, doc.Content, doc.CreatedBy, doc.CreatedSession, now)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create initial document block version: %w", err)
	}

	var docID int64
	err = q.QueryRow(ctx, `
		INSERT INTO documents (thread_id, deck_id, title, content, created_by, created_session, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, doc.ThreadID, deckID, doc.Title, doc.Content, doc.CreatedBy, doc.CreatedSession, now).Scan(&docID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("insert document: %w", err)
	}

	return r.GetDocument(ctx, doc.ThreadID, docID)
}

func (r *ContentRepo) GetDocument(ctx context.Context, threadID, docID int64) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Document
		pinnedBy    *string
		archivedBy  *string
		audience    *string
		sessionCode *string
		sessionRole *string
		version     *int
	)
	err := q.QueryRow(ctx, `
		SELECT
			d.id, d.thread_id, d.deck_id, d.title,
			COALESCE((SELECT b.content FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), d.content),
			d.created_by, d.created_session, d.created_at, dt.attached_at, d.archived_at, d.archived_by,
			dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_by END),
			COALESCE((SELECT b.version FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), 1),
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM documents d
		LEFT JOIN decks dk ON dk.id = d.deck_id
		LEFT JOIN deck_threads dt ON dt.deck_id = d.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.created_session
		WHERE (d.thread_id = $1 OR dt.thread_id = $1) AND d.id = $2
	`, threadID, docID).Scan(
		&out.ID, &out.ThreadID, &out.DeckID, &out.Title, &out.Content,
		&out.CreatedBy, &out.CreatedSession, &out.CreatedAt, &out.AttachedAt, &out.ArchivedAt, &archivedBy,
		&audience, &out.PinnedAt, &pinnedBy,
		&version,
		&out.Author.Name, &out.Author.Machine, &out.Author.AgentType, &out.Author.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Document{}, domain.ErrNotFound
		}
		return domain.Document{}, fmt.Errorf("get document (%d, %d): %w", threadID, docID, err)
	}
	out.Author.AgentID = out.CreatedBy
	out.Author.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Author.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Author.SessionRole = *sessionRole
	}
	if audience != nil {
		out.Audience = *audience
	} else {
		out.Audience = "human"
	}
	if pinnedBy != nil {
		out.PinnedBy = *pinnedBy
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	if version != nil && *version > 0 {
		out.Version = *version
	} else {
		out.Version = 1
	}
	return out, nil
}

func (r *ContentRepo) ListDocuments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	rows, err := q.Query(ctx, `
		SELECT
			d.id, d.thread_id, d.deck_id, d.title,
			COALESCE(fb.content, d.content),
			d.created_by, d.created_session, d.created_at, dt.attached_at, d.archived_at, d.archived_by,
			dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_by END),
			COALESCE(fb.version, 1),
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM documents d
		LEFT JOIN decks dk ON dk.id = d.deck_id
		LEFT JOIN deck_threads dt ON dt.deck_id = d.deck_id AND dt.thread_id = $1
		LEFT JOIN LATERAL (
			SELECT b.content, b.version
			FROM blocks b
			WHERE b.deck_id = d.deck_id
			ORDER BY b.position ASC
			LIMIT 1
		) fb ON d.deck_id IS NOT NULL
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.created_session
		WHERE (d.thread_id = $1 OR dt.thread_id = $1)
		  AND ($2::boolean OR d.archived_at IS NULL)
		ORDER BY d.id ASC
		LIMIT $3
	`, threadID, includeArchived, limit)
	if err != nil {
		return nil, fmt.Errorf("list documents in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.Document
	for rows.Next() {
		var (
			d           domain.Document
			pinnedBy    *string
			archivedBy  *string
			audience    *string
			sessionCode *string
			sessionRole *string
			version     *int
		)
		if err := rows.Scan(
			&d.ID, &d.ThreadID, &d.DeckID, &d.Title, &d.Content,
			&d.CreatedBy, &d.CreatedSession, &d.CreatedAt, &d.AttachedAt, &d.ArchivedAt, &archivedBy,
			&audience, &d.PinnedAt, &pinnedBy,
			&version,
			&d.Author.Name, &d.Author.Machine, &d.Author.AgentType, &d.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan document: %w", err)
		}
		d.Author.AgentID = d.CreatedBy
		d.Author.SessionID = d.CreatedSession
		if sessionCode != nil {
			d.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			d.Author.SessionRole = *sessionRole
		}
		if audience != nil {
			d.Audience = *audience
		} else {
			d.Audience = "human"
		}
		if pinnedBy != nil {
			d.PinnedBy = *pinnedBy
		}
		if archivedBy != nil {
			d.ArchivedBy = *archivedBy
		}
		if version != nil && *version > 0 {
			d.Version = *version
		} else {
			d.Version = 1
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *ContentRepo) UpdateDocumentVersion(
	ctx context.Context,
	threadID, docID int64,
	title, content string,
	pinned *bool,
	actorAgentID int64,
	actorSessionID *int64,
	actorLabel string,
	now time.Time,
) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	cur, err := r.GetDocument(ctx, threadID, docID)
	if err != nil {
		return domain.Document{}, err
	}

	_, err = q.Exec(ctx, `
		UPDATE documents
		SET title = $1, content = $2
		WHERE id = $3
	`, title, content, docID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("update document %d: %w", docID, err)
	}

	if cur.DeckID != nil {
		if pinned != nil {
			if *pinned {
				_, err = q.Exec(ctx, `UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4`, now, actorLabel, *cur.DeckID, threadID)
				if err == nil {
					_, err = q.Exec(ctx, `UPDATE decks SET title = $1, pinned_at = CASE WHEN thread_id = $4 THEN $2 ELSE pinned_at END, pinned_by = CASE WHEN thread_id = $4 THEN $3 ELSE pinned_by END WHERE id = $5`, title, now, actorLabel, threadID, *cur.DeckID)
				}
			} else {
				_, err = q.Exec(ctx, `UPDATE deck_threads SET pinned_at = NULL, pinned_by = NULL WHERE deck_id = $1 AND thread_id = $2`, *cur.DeckID, threadID)
				if err == nil {
					_, err = q.Exec(ctx, `UPDATE decks SET title = $1, pinned_at = CASE WHEN thread_id = $2 THEN NULL ELSE pinned_at END, pinned_by = CASE WHEN thread_id = $2 THEN NULL ELSE pinned_by END WHERE id = $3`, title, threadID, *cur.DeckID)
				}
			}
		} else {
			_, err = q.Exec(ctx, `UPDATE decks SET title = $1 WHERE id = $2`, title, *cur.DeckID)
		}
		if err != nil {
			return domain.Document{}, fmt.Errorf("update backing deck %d: %w", *cur.DeckID, err)
		}

		var blockID int64
		var newVersion, blockRound int
		err = q.QueryRow(ctx, `
			UPDATE blocks
			SET content = $1, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
			WHERE id = (
				SELECT id FROM blocks WHERE deck_id = $5 ORDER BY position ASC LIMIT 1
			)
			RETURNING id, version, round
		`, content, actorAgentID, actorSessionID, now, *cur.DeckID).Scan(&blockID, &newVersion, &blockRound)
		if err != nil {
			return domain.Document{}, fmt.Errorf("increment document block version: %w", err)
		}
		if blockRound <= 0 {
			blockRound = 1
		}

		_, err = q.Exec(ctx, `
			INSERT INTO block_versions (block_id, version, round, operation, content, position, archived, by_agent, by_session, at)
			VALUES ($1, $2, $3, 'edit', $4, 1, FALSE, $5, $6, $7)
		`, blockID, newVersion, blockRound, content, actorAgentID, actorSessionID, now)
		if err != nil {
			return domain.Document{}, fmt.Errorf("insert document block version %d: %w", newVersion, err)
		}
	}

	return r.GetDocument(ctx, threadID, docID)
}

// --- Attachments ---

func (r *ContentRepo) CreateAttachment(ctx context.Context, att domain.Attachment, now time.Time) (domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO attachments (
			thread_id, message_id, name, content_type, size_bytes, sha256, object_key,
			created_by, created_session, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, att.ThreadID, att.MessageID, att.Name, att.ContentType, att.SizeBytes, att.SHA256, att.ObjectKey,
		att.CreatedBy, att.CreatedSession, now,
	).Scan(&id)
	if err != nil {
		return domain.Attachment{}, fmt.Errorf("insert attachment: %w", err)
	}
	if att.MessageID != nil && *att.MessageID > 0 {
		if _, err := q.Exec(ctx, `UPDATE messages SET carrier = TRUE WHERE id = $1`, *att.MessageID); err != nil {
			return domain.Attachment{}, fmt.Errorf("mark carrier message %d: %w", *att.MessageID, err)
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO message_files (message_id, attachment_id, position)
			VALUES ($1, $2, 1)
			ON CONFLICT DO NOTHING
		`, *att.MessageID, id); err != nil {
			return domain.Attachment{}, fmt.Errorf("link carrier message file (%d, %d): %w", *att.MessageID, id, err)
		}
	}
	return r.GetAttachment(ctx, att.ThreadID, id)
}

func (r *ContentRepo) GetAttachment(ctx context.Context, threadID, attID int64) (domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Attachment
		archivedBy  *string
		sessionCode *string
		sessionRole *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			att.id, att.thread_id, att.message_id, att.name, att.content_type,
			att.size_bytes, att.sha256, att.object_key,
			att.created_by, att.created_session, att.created_at, att.archived_at, att.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM attachments att
		JOIN agents a ON a.id = att.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = att.created_session
		WHERE att.id = $2
		  AND (
			att.thread_id = $1
			OR EXISTS (
				SELECT 1
				FROM blocks b
				JOIN deck_threads dt ON dt.deck_id = b.deck_id
				WHERE b.attachment_id = att.id
				  AND dt.thread_id = $1
			)
		  )
	`, threadID, attID).Scan(
		&out.ID, &out.ThreadID, &out.MessageID, &out.Name, &out.ContentType,
		&out.SizeBytes, &out.SHA256, &out.ObjectKey,
		&out.CreatedBy, &out.CreatedSession, &out.CreatedAt, &out.ArchivedAt, &archivedBy,
		&out.Author.Name, &out.Author.Machine, &out.Author.AgentType, &out.Author.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Attachment{}, domain.ErrNotFound
		}
		return domain.Attachment{}, fmt.Errorf("get attachment (%d, %d): %w", threadID, attID, err)
	}
	out.Author.AgentID = out.CreatedBy
	out.Author.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Author.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Author.SessionRole = *sessionRole
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	return out, nil
}

func (r *ContentRepo) ListAttachments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	rows, err := q.Query(ctx, `
		SELECT
			att.id, att.thread_id, att.message_id, att.name, att.content_type,
			att.size_bytes, att.sha256, att.object_key,
			att.created_by, att.created_session, att.created_at, att.archived_at, att.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM attachments att
		JOIN agents a ON a.id = att.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = att.created_session
		WHERE att.thread_id = $1
		  AND ($2::boolean OR att.archived_at IS NULL)
		ORDER BY att.id ASC
		LIMIT $3
	`, threadID, includeArchived, limit)
	if err != nil {
		return nil, fmt.Errorf("list attachments in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.Attachment
	for rows.Next() {
		var (
			att         domain.Attachment
			archivedBy  *string
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&att.ID, &att.ThreadID, &att.MessageID, &att.Name, &att.ContentType,
			&att.SizeBytes, &att.SHA256, &att.ObjectKey,
			&att.CreatedBy, &att.CreatedSession, &att.CreatedAt, &att.ArchivedAt, &archivedBy,
			&att.Author.Name, &att.Author.Machine, &att.Author.AgentType, &att.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		att.Author.AgentID = att.CreatedBy
		att.Author.SessionID = att.CreatedSession
		if sessionCode != nil {
			att.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			att.Author.SessionRole = *sessionRole
		}
		if archivedBy != nil {
			att.ArchivedBy = *archivedBy
		}
		out = append(out, att)
	}
	return out, rows.Err()
}

// --- Review Decks, Blocks, Remarks, Proposals ---

func (r *ContentRepo) CreateDeck(ctx context.Context, deck domain.Deck, pinned bool, actorLabel string, now time.Time) (domain.Deck, error) {
	q := QuerierFromContext(ctx, r.pool)
	nature := deck.Nature
	if nature == "" {
		nature = "read"
	}
	audience := deck.Audience
	if audience == "" {
		audience = "human"
	}
	choices := deck.Choices
	if len(choices) == 0 && nature == "decide" {
		choices = domain.DefaultDeckChoices()
	}
	var choiceJSON []byte
	if len(choices) > 0 {
		var err error
		choiceJSON, err = json.Marshal(choices)
		if err != nil {
			return domain.Deck{}, fmt.Errorf("marshal deck choices: %w", err)
		}
	}
	var pinnedAt *time.Time
	var pinnedBy *string
	if pinned {
		t := now
		pinnedAt = &t
		if actorLabel != "" {
			lbl := actorLabel
			pinnedBy = &lbl
		}
	}

	state := deck.State
	if state == "" {
		state = "ready"
	}
	round := deck.Round
	if round <= 0 {
		round = 1
	}
	readyAt := deck.ReadyAt
	readyBy := deck.ReadyBy
	readySession := deck.ReadySession
	if state == "ready" && readyAt == nil {
		t := now
		readyAt = &t
		if readyBy == nil {
			owner := deck.OwnerAgent
			readyBy = &owner
		}
		if readySession == nil {
			readySession = deck.CreatedSession
		}
	}

	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO decks (
			thread_id, title, owner_agent, created_session, created_at,
			nature, choice, audience, pinned_at, pinned_by,
			state, round, ready_at, ready_by, ready_session, reviewed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id
	`, deck.ThreadID, deck.Title, deck.OwnerAgent, deck.CreatedSession, now,
		nature, choiceJSON, audience, pinnedAt, pinnedBy,
		state, round, readyAt, readyBy, readySession, deck.ReviewedAt,
	).Scan(&id)
	if err != nil {
		return domain.Deck{}, fmt.Errorf("insert deck: %w", err)
	}
	return r.GetDeck(ctx, deck.ThreadID, id, false)
}

func (r *ContentRepo) GetDeck(ctx context.Context, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Deck
		choiceJSON  []byte
		archivedBy  *string
		pinnedBy    *string
		sessionCode *string
		sessionRole *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			dk.id, dk.thread_id, ot.subject, dt.is_origin, dt.access_mode,
			dk.title, dk.owner_agent, dk.created_session,
			dk.created_at, dk.archived_at, dk.archived_by,
			dk.nature, dk.choice, dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin THEN dk.pinned_by END),
			dk.state, dk.round, dk.ready_at, dk.ready_by, dk.ready_session, dk.reviewed_at,
			(SELECT d.id FROM documents d WHERE d.deck_id = dk.id ORDER BY d.id ASC LIMIT 1) AS legacy_document_id,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM decks dk
		JOIN deck_threads dt ON dt.deck_id = dk.id AND dt.thread_id = $1
		JOIN threads ot ON ot.id = dk.thread_id
		JOIN agents a ON a.id = dk.owner_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = dk.created_session
		WHERE dk.id = $2
	`, threadID, deckID).Scan(
		&out.ID, &out.ThreadID, &out.OriginThreadSubject, &out.IsOrigin, &out.AccessMode,
		&out.Title, &out.OwnerAgent, &out.CreatedSession,
		&out.CreatedAt, &out.ArchivedAt, &archivedBy,
		&out.Nature, &choiceJSON, &out.Audience, &out.PinnedAt, &pinnedBy,
		&out.State, &out.Round, &out.ReadyAt, &out.ReadyBy, &out.ReadySession, &out.ReviewedAt,
		&out.LegacyDocumentID,
		&out.Owner.Name, &out.Owner.Machine, &out.Owner.AgentType, &out.Owner.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, domain.ErrNotFound
		}
		return domain.Deck{}, fmt.Errorf("get deck (%d, %d): %w", threadID, deckID, err)
	}
	out.OriginThreadID = out.ThreadID
	out.Owner.AgentID = out.OwnerAgent
	out.Owner.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Owner.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Owner.SessionRole = *sessionRole
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	if pinnedBy != nil {
		out.PinnedBy = *pinnedBy
	}
	if len(choiceJSON) > 0 {
		_ = json.Unmarshal(choiceJSON, &out.Choices)
	}
	if len(out.Choices) == 0 && out.Nature == "decide" {
		out.Choices = domain.DefaultDeckChoices()
	}

	blocks, err := r.listDeckBlocks(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, err
	}
	out.Blocks = blocks
	globalRemarks, err := r.listDeckGlobalRemarks(ctx, deckID)
	if err != nil {
		return domain.Deck{}, err
	}
	out.GlobalRemarks = globalRemarks
	attachedThreads, err := r.ListDeckThreads(ctx, deckID)
	if err != nil {
		return domain.Deck{}, err
	}
	out.AttachedThreads = attachedThreads
	return out, nil
}

func (r *ContentRepo) GetDeckForRound(ctx context.Context, threadID, deckID int64, includeArchived bool, requestedRound int) (domain.Deck, []domain.DeckRoundSummary, error) {
	deck, err := r.GetDeck(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, nil, err
	}
	if deck.Round <= 0 {
		deck.Round = 1
	}
	targetRound := requestedRound
	if targetRound <= 0 {
		targetRound = deck.Round
	}

	q := QuerierFromContext(ctx, r.pool)
	rounds := make([]domain.DeckRoundSummary, 0, deck.Round)
	readyByRound := make(map[int]*time.Time)
	reviewedByRound := make(map[int]*time.Time)
	if rows, err := q.Query(ctx, `
		SELECT
			COALESCE((event_data->>'round')::int, 1) AS rnd,
			event_data->>'action' AS act,
			COALESCE((event_data->>'retours')::boolean, FALSE) OR COALESCE((event_data->>'fini')::boolean, FALSE) AS is_review,
			created_at
		FROM messages
		WHERE thread_id IN (SELECT thread_id FROM deck_threads WHERE deck_id = $1)
		  AND kind = 'system'
		  AND event = 'document'
		  AND deleted_at IS NULL
		  AND event_data->>'document' = $2
		ORDER BY id ASC
	`, deckID, fmt.Sprintf("%d", deckID)); err == nil {
		for rows.Next() {
			var rnd int
			var act *string
			var isReview bool
			var at time.Time
			if rows.Scan(&rnd, &act, &isReview, &at) == nil && rnd >= 1 {
				t := at.UTC()
				if act != nil && *act == "ready" {
					readyByRound[rnd] = &t
				}
				if isReview {
					reviewedByRound[rnd] = &t
				}
			}
		}
		rows.Close()
	}
	for n := 1; n <= deck.Round; n++ {
		s := domain.DeckRoundSummary{
			N:          n,
			ReadyAt:    readyByRound[n],
			ReviewedAt: reviewedByRound[n],
		}
		if n == deck.Round {
			if deck.ReadyAt != nil {
				s.ReadyAt = deck.ReadyAt
			}
			// the deck's last review dates the current round only if it came after
			// this round was delivered (#136)
			if reviewed := domain.ReviewOfRound(s.ReadyAt, deck.ReviewedAt); reviewed != nil {
				s.ReviewedAt = reviewed
			}
		}
		rounds = append(rounds, s)
	}

	filteredBlocks := make([]domain.Block, 0, len(deck.Blocks))
	for _, b := range deck.Blocks {
		blkRound := b.Round
		if blkRound <= 0 {
			blkRound = 1
		}
		if blkRound > targetRound {
			continue
		}
		if targetRound < deck.Round {
			var (
				vVer     int
				vContent *string
				vAttID   *int64
				vCaption *string
				vPos     int
				vArch    bool
				vStatus  *string
				vAt      time.Time
			)
			vErr := q.QueryRow(ctx, `
				SELECT version, content, attachment_id, caption, position, archived, status, at
				FROM block_versions
				WHERE block_id = $1 AND round <= $2
				ORDER BY version DESC
				LIMIT 1
			`, b.ID, targetRound).Scan(&vVer, &vContent, &vAttID, &vCaption, &vPos, &vArch, &vStatus, &vAt)
			if vErr == nil {
				b.Version = vVer
				b.Content = vContent
				b.AttachmentID = vAttID
				b.Caption = vCaption
				b.Position = vPos
				b.Status = vStatus
				b.UpdatedAt = vAt
				if vArch {
					t := vAt
					b.ArchivedAt = &t
				} else {
					b.ArchivedAt = nil
				}
			}
		}
		remFiltered := make([]domain.BlockRemark, 0, len(b.Remarks))
		for _, rm := range b.Remarks {
			rRnd := rm.Round
			if rRnd <= 0 {
				rRnd = 1
			}
			if rRnd == targetRound {
				remFiltered = append(remFiltered, rm)
			}
		}
		b.Remarks = remFiltered
		filteredBlocks = append(filteredBlocks, b)
	}
	deck.Blocks = filteredBlocks

	globalFiltered := make([]domain.BlockRemark, 0, len(deck.GlobalRemarks))
	for _, rm := range deck.GlobalRemarks {
		if domain.GlobalRemarkInRound(rm.Round, rm.ResolvedAt != nil, targetRound) {
			globalFiltered = append(globalFiltered, rm)
		}
	}
	deck.GlobalRemarks = globalFiltered
	return deck, rounds, nil
}

func (r *ContentRepo) AdvanceDeckToNextRound(ctx context.Context, deckID int64) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var newRound int
	if err := q.QueryRow(ctx, `
		UPDATE decks
		SET round = round + 1, state = 'draft'
		WHERE id = $1
		RETURNING round
	`, deckID).Scan(&newRound); err != nil {
		return 0, fmt.Errorf("advance deck %d round: %w", deckID, err)
	}
	return newRound, nil
}

func (r *ContentRepo) MarkDeckReady(ctx context.Context, threadID, deckID int64, byAgent int64, bySession *int64, now time.Time) (domain.Deck, int, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		state      string
		round      int
		archivedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT d.state, d.round, d.archived_at
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR UPDATE OF d
	`, deckID, threadID).Scan(&state, &round, &archivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, 0, 0, domain.ErrNotFound
		}
		return domain.Deck{}, 0, 0, fmt.Errorf("lock deck %d for ready: %w", deckID, err)
	}
	if archivedAt != nil {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot mark an archived document ready.",
			"Restore the document first.",
		)
	}
	if round <= 0 {
		round = 1
	}

	var roundBlockCount int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM blocks b
		WHERE b.deck_id = $1
		  AND b.archived_at IS NULL
		  AND (
			b.round = $2
			OR EXISTS (
				SELECT 1 FROM block_versions bv
				WHERE bv.block_id = b.id AND bv.round = $2
			)
		  )
	`, deckID, round).Scan(&roundBlockCount); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count current round blocks for deck %d: %w", deckID, err)
	}
	if roundBlockCount == 0 {
		return domain.Deck{}, 0, 0, domain.InvalidInput(
			apiv3.CodeEmptyRound,
			"This round has no active blocks to submit for review.",
			"Add or edit at least one block before marking the document ready.",
		)
	}

	if _, err := q.Exec(ctx, `
		UPDATE decks
		SET state = 'ready', ready_at = $1, ready_by = $2, ready_session = $3
		WHERE id = $4
	`, now, byAgent, bySession, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("mark deck %d ready: %w", deckID, err)
	}

	// Clear any prior filed or dismissed read state so every human reader sees
	// the newly delivered round back in their inbox.
	if _, err := q.Exec(ctx, `
		UPDATE deck_reads
		SET filed_at = NULL, filed_comment = NULL, dismissed_at = NULL
		WHERE deck_id = $1
	`, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("clear deck_reads filed state for deck %d: %w", deckID, err)
	}

	var totalBlocks, totalFiles int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE type = 'attachment')
		FROM blocks
		WHERE deck_id = $1 AND archived_at IS NULL
	`, deckID).Scan(&totalBlocks, &totalFiles); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count deck %d blocks/files: %w", deckID, err)
	}

	updated, err := r.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return domain.Deck{}, 0, 0, err
	}
	return updated, totalBlocks, totalFiles, nil
}

func (r *ContentRepo) WithdrawDeckReady(ctx context.Context, threadID, deckID int64) (domain.Deck, int, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		state      string
		round      int
		readyAt    *time.Time
		archivedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT d.state, d.round, d.ready_at, d.archived_at
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR UPDATE OF d
	`, deckID, threadID).Scan(&state, &round, &readyAt, &archivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, 0, 0, domain.ErrNotFound
		}
		return domain.Deck{}, 0, 0, fmt.Errorf("lock deck %d for withdraw: %w", deckID, err)
	}
	if archivedAt != nil {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot withdraw an archived document.",
			"Restore the document first.",
		)
	}
	if round <= 0 {
		round = 1
	}

	if readyAt != nil {
		var opened bool
		if err := q.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM deck_reads
				WHERE deck_id = $1 AND opened_at IS NOT NULL AND opened_at > $2
			)
		`, deckID, *readyAt).Scan(&opened); err != nil {
			return domain.Deck{}, 0, 0, fmt.Errorf("check deck_reads for withdraw: %w", err)
		}
		if opened {
			return domain.Deck{}, 0, 0, domain.Conflict(
				apiv3.CodeReviewStarted,
				"Review has already started: a human has opened this document.",
				"Wait for the review to complete, then open the next round with your updates.",
			)
		}
	}

	var hasVerdict bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM block_versions bv
			JOIN blocks b ON b.id = bv.block_id
			WHERE b.deck_id = $1
			  AND bv.round = $2
			  AND bv.operation = 'status'
			  AND COALESCE(bv.status, '') NOT IN ('', 'to_review', 'a_voir')
		) OR EXISTS (
			SELECT 1
			FROM blocks b
			WHERE b.deck_id = $1
			  AND b.round = $2
			  AND b.archived_at IS NULL
			  AND COALESCE(b.status, '') NOT IN ('', 'to_review', 'a_voir')
		)
	`, deckID, round).Scan(&hasVerdict); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("check verdicts for withdraw: %w", err)
	}
	if hasVerdict {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeReviewStarted,
			"Review has already started: at least one block has a verdict in this round.",
			"Wait for the review to complete, then open the next round with your updates.",
		)
	}

	var hasHumanRemark bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM block_remarks br
			JOIN agents a ON a.id = br.by_agent
			WHERE br.deck_id = $1
			  AND br.round = $2
			  AND a.agent_type IN ('human', 'humain')
		)
	`, deckID, round).Scan(&hasHumanRemark); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("check human remarks for withdraw: %w", err)
	}
	if hasHumanRemark {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeReviewStarted,
			"Review has already started: a human has commented on this round.",
			"Wait for the review to complete, then open the next round with your updates.",
		)
	}

	if _, err := q.Exec(ctx, `
		UPDATE decks SET state = 'draft' WHERE id = $1
	`, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("withdraw deck %d ready state: %w", deckID, err)
	}

	var totalBlocks, totalFiles int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE type = 'attachment')
		FROM blocks
		WHERE deck_id = $1 AND archived_at IS NULL
	`, deckID).Scan(&totalBlocks, &totalFiles); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count deck %d blocks/files: %w", deckID, err)
	}

	updated, err := r.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return domain.Deck{}, 0, 0, err
	}
	return updated, totalBlocks, totalFiles, nil
}

func (r *ContentRepo) GetRemarkDeckID(ctx context.Context, remarkID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var deckID int64
	err := q.QueryRow(ctx, `SELECT deck_id FROM block_remarks WHERE id = $1`, remarkID).Scan(&deckID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("get remark %d deck_id: %w", remarkID, err)
	}
	return deckID, nil
}

func (r *ContentRepo) ListDecks(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Deck, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	rows, err := q.Query(ctx, `
		SELECT
			dk.id, dk.thread_id, ot.subject, dt.is_origin, dt.access_mode,
			dk.title, dk.owner_agent, dk.created_session,
			dk.created_at, dk.archived_at, dk.archived_by,
			dk.nature, dk.choice, dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin THEN dk.pinned_by END),
			dk.state, dk.round, dk.ready_at, dk.ready_by, dk.ready_session, dk.reviewed_at,
			ld.id AS legacy_document_id,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM deck_threads dt
		JOIN decks dk ON dk.id = dt.deck_id
		JOIN threads ot ON ot.id = dk.thread_id
		LEFT JOIN LATERAL (
			SELECT d.id
			FROM documents d
			WHERE d.thread_id = dk.thread_id AND d.deck_id = dk.id
			ORDER BY d.id ASC
			LIMIT 1
		) ld ON true
		JOIN agents a ON a.id = dk.owner_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = dk.created_session
		WHERE dt.thread_id = $1
		  AND ($2::boolean OR dk.archived_at IS NULL)
		ORDER BY dk.id ASC
		LIMIT $3
	`, threadID, includeArchived, limit)
	if err != nil {
		return nil, fmt.Errorf("list decks in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.Deck
	var deckIDs []int64
	for rows.Next() {
		var (
			dk          domain.Deck
			choiceJSON  []byte
			archivedBy  *string
			pinnedBy    *string
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&dk.ID, &dk.ThreadID, &dk.OriginThreadSubject, &dk.IsOrigin, &dk.AccessMode,
			&dk.Title, &dk.OwnerAgent, &dk.CreatedSession,
			&dk.CreatedAt, &dk.ArchivedAt, &archivedBy,
			&dk.Nature, &choiceJSON, &dk.Audience, &dk.PinnedAt, &pinnedBy,
			&dk.State, &dk.Round, &dk.ReadyAt, &dk.ReadyBy, &dk.ReadySession, &dk.ReviewedAt,
			&dk.LegacyDocumentID,
			&dk.Owner.Name, &dk.Owner.Machine, &dk.Owner.AgentType, &dk.Owner.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan deck: %w", err)
		}
		dk.OriginThreadID = dk.ThreadID
		dk.Owner.AgentID = dk.OwnerAgent
		dk.Owner.SessionID = dk.CreatedSession
		if sessionCode != nil {
			dk.Owner.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			dk.Owner.SessionRole = *sessionRole
		}
		if archivedBy != nil {
			dk.ArchivedBy = *archivedBy
		}
		if pinnedBy != nil {
			dk.PinnedBy = *pinnedBy
		}
		if len(choiceJSON) > 0 {
			_ = json.Unmarshal(choiceJSON, &dk.Choices)
		}
		if len(dk.Choices) == 0 && dk.Nature == "decide" {
			dk.Choices = domain.DefaultDeckChoices()
		}
		out = append(out, dk)
		deckIDs = append(deckIDs, dk.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(deckIDs) > 0 {
		byDeck, err := r.listDeckThreadsBulk(ctx, deckIDs)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].AttachedThreads = byDeck[out[i].ID]
		}
	}
	return out, nil
}

func (r *ContentRepo) listDeckBlocks(ctx context.Context, threadID, deckID int64, includeArchived bool) ([]domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			b.id, b.deck_id, b.thread_id, b.position, b.round, b.type,
			b.content, b.attachment_id, b.caption, b.status, b.version,
			b.created_by, b.created_session, b.owner_agent, b.updated_by, b.updated_session,
			b.created_at, b.updated_at, b.archived_at, b.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role,
			oa.name, om.name, oa.agent_type, oa.repo,
			ua.name, um.name, ua.agent_type, ua.repo,
			us.code, us.role,
			att.id, att.name, att.content_type, att.size_bytes,
			b.panel_id, EXISTS (SELECT 1 FROM blocks c WHERE c.panel_id = b.id AND c.archived_at IS NULL),
			b.beside, b.choices, dk.nature, dk.choice
		FROM blocks b
		JOIN decks dk ON dk.id = b.deck_id
		JOIN agents a ON a.id = b.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = b.created_session
		LEFT JOIN agents oa ON oa.id = b.owner_agent
		LEFT JOIN machines om ON om.id = oa.machine_id
		LEFT JOIN agents ua ON ua.id = b.updated_by
		LEFT JOIN machines um ON um.id = ua.machine_id
		LEFT JOIN sessions us ON us.id = b.updated_session
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.deck_id = $1
		  AND ($2::boolean OR b.archived_at IS NULL)
		ORDER BY b.position ASC, b.id ASC
	`, deckID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("list blocks for deck %d: %w", deckID, err)
	}
	defer rows.Close()

	var (
		out              []domain.Block
		currentSectionID *int64
	)
	for rows.Next() {
		var (
			b              domain.Block
			sessionCode    *string
			sessionRole    *string
			ownerName      *string
			ownerMachine   *string
			ownerType      *string
			ownerRepo      *string
			updName        *string
			updMachine     *string
			updType        *string
			updRepo        *string
			updSessionCode *string
			updSessionRole *string
			attID          *int64
			attName        *string
			attCT          *string
			attSize        *int64
			own            blockChoiceColumns
		)
		if err := rows.Scan(
			&b.ID, &b.DeckID, &b.ThreadID, &b.Position, &b.Round, &b.Type,
			&b.Content, &b.AttachmentID, &b.Caption, &b.Status, &b.Version,
			&b.CreatedBy, &b.CreatedSession, &b.OwnerAgent, &b.UpdatedBy, &b.UpdatedSession,
			&b.CreatedAt, &b.UpdatedAt, &b.ArchivedAt, &b.ArchivedBy,
			&b.Author.Name, &b.Author.Machine, &b.Author.AgentType, &b.Author.Repo,
			&sessionCode, &sessionRole,
			&ownerName, &ownerMachine, &ownerType, &ownerRepo,
			&updName, &updMachine, &updType, &updRepo,
			&updSessionCode, &updSessionRole,
			&attID, &attName, &attCT, &attSize,
			&b.PanelID, &b.HasContents,
			&b.Beside, &own.choices, &own.deckNature, &own.deckChoices,
		); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		b.Choices = own.resolve(b)
		b.Author.AgentID = b.CreatedBy
		b.Author.SessionID = b.CreatedSession
		if sessionCode != nil {
			b.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			b.Author.SessionRole = *sessionRole
		}
		b.Owner = domain.ActorIdentity{
			AgentID: b.OwnerAgent,
		}
		if ownerName != nil {
			b.Owner.Name = *ownerName
		} else {
			b.Owner = b.Author
		}
		if ownerMachine != nil {
			b.Owner.Machine = *ownerMachine
		}
		if ownerType != nil {
			b.Owner.AgentType = *ownerType
		}
		if ownerRepo != nil {
			b.Owner.Repo = *ownerRepo
		}
		b.UpdatedByActor = domain.ActorIdentity{
			AgentID:   b.UpdatedBy,
			SessionID: b.UpdatedSession,
		}
		if updName != nil {
			b.UpdatedByActor.Name = *updName
		} else {
			b.UpdatedByActor = b.Author
		}
		if updMachine != nil {
			b.UpdatedByActor.Machine = *updMachine
		}
		if updType != nil {
			b.UpdatedByActor.AgentType = *updType
		}
		if updRepo != nil {
			b.UpdatedByActor.Repo = *updRepo
		}
		if updSessionCode != nil {
			b.UpdatedByActor.SessionCode = *updSessionCode
		}
		if updSessionRole != nil {
			b.UpdatedByActor.SessionRole = *updSessionRole
		}
		if b.AttachmentID != nil {
			if attID != nil {
				att := &domain.BlockAttachment{
					ID:      *attID,
					Deleted: false,
				}
				if attName != nil {
					att.Name = *attName
				}
				if attCT != nil {
					att.ContentType = *attCT
				}
				if attSize != nil {
					att.SizeBytes = *attSize
				}
				b.Attachment = att
			} else {
				b.Attachment = &domain.BlockAttachment{
					ID:          *b.AttachmentID,
					ContentType: "application/octet-stream",
					Deleted:     true,
				}
			}
		}
		if b.Type == "section" {
			if b.ArchivedAt == nil {
				secID := b.ID
				currentSectionID = &secID
			}
		} else if currentSectionID != nil {
			secID := *currentSectionID
			b.SectionID = &secID
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Hydrate remarks and open proposals per block.
	for i := range out {
		remarks, err := r.listBlockRemarks(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Remarks = remarks
		proposals, err := r.ListBlockProposals(ctx, threadID, out[i].ID)
		if err != nil {
			return nil, err
		}
		var openProps []domain.BlockProposal
		for _, p := range proposals {
			if p.State == "open" {
				openProps = append(openProps, p)
			}
		}
		out[i].OpenProposals = openProps
	}
	return out, nil
}

func (r *ContentRepo) listDeckGlobalRemarks(ctx context.Context, deckID int64) ([]domain.BlockRemark, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			br.id, br.block_id, br.deck_id, br.thread_id, br.round, br.reply_to, br.body,
			br.by_agent, br.by_session, br.at, br.anchor, br.anchor_version,
			br.resolved_at, br.resolved_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM block_remarks br
		JOIN agents a ON a.id = br.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = br.by_session
		WHERE br.deck_id = $1 AND br.block_id IS NULL
		ORDER BY br.id ASC
	`, deckID)
	if err != nil {
		return nil, fmt.Errorf("list global remarks for deck %d: %w", deckID, err)
	}
	defer rows.Close()

	var out []domain.BlockRemark
	for rows.Next() {
		var (
			rm          domain.BlockRemark
			resolvedBy  *string
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Round, &rm.ReplyTo, &rm.Body,
			&rm.ByAgent, &rm.BySession, &rm.At, &rm.Anchor, &rm.AnchorVersion,
			&rm.ResolvedAt, &resolvedBy,
			&rm.Author.Name, &rm.Author.Machine, &rm.Author.AgentType, &rm.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan global remark: %w", err)
		}
		rm.Author.AgentID = rm.ByAgent
		rm.Author.SessionID = rm.BySession
		if sessionCode != nil {
			rm.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			rm.Author.SessionRole = *sessionRole
		}
		if resolvedBy != nil {
			rm.ResolvedBy = *resolvedBy
		}
		out = append(out, rm)
	}
	return out, rows.Err()
}

func (r *ContentRepo) listBlockRemarks(ctx context.Context, blockID int64) ([]domain.BlockRemark, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			br.id, br.block_id, br.deck_id, br.thread_id, br.round, br.reply_to, br.body,
			br.by_agent, br.by_session, br.at, br.anchor, br.anchor_version,
			br.resolved_at, br.resolved_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM block_remarks br
		JOIN agents a ON a.id = br.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = br.by_session
		WHERE br.block_id = $1
		ORDER BY br.id ASC
	`, blockID)
	if err != nil {
		return nil, fmt.Errorf("list block remarks for block %d: %w", blockID, err)
	}
	defer rows.Close()

	var out []domain.BlockRemark
	for rows.Next() {
		var (
			rm          domain.BlockRemark
			resolvedBy  *string
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Round, &rm.ReplyTo, &rm.Body,
			&rm.ByAgent, &rm.BySession, &rm.At, &rm.Anchor, &rm.AnchorVersion,
			&rm.ResolvedAt, &resolvedBy,
			&rm.Author.Name, &rm.Author.Machine, &rm.Author.AgentType, &rm.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan block remark: %w", err)
		}
		rm.Author.AgentID = rm.ByAgent
		rm.Author.SessionID = rm.BySession
		if sessionCode != nil {
			rm.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			rm.Author.SessionRole = *sessionRole
		}
		if resolvedBy != nil {
			rm.ResolvedBy = *resolvedBy
		}
		out = append(out, rm)
	}
	return out, rows.Err()
}

// blockChoiceColumns carries the columns domain.BlockChoices needs: the block's own
// choices, and the deck's, which still rule the blocks that predate per-panel choices.
type blockChoiceColumns struct {
	choices     []byte
	deckNature  string
	deckChoices []byte
}

func (c blockChoiceColumns) resolve(b domain.Block) []domain.DeckChoice {
	return domain.BlockChoices(b.Type, b.Content, c.choices, c.deckNature, domain.ParseDeckChoices(c.deckChoices))
}

// RefreshDeckNature sets a deck to decide when a live block offers choices of its own,
// keeps it so while it holds blocks that predate per-panel choices, and to read
// otherwise. The older blocks of a deck to read keep asking nothing when it turns to
// decide: that is written on them first.
func (r *ContentRepo) RefreshDeckNature(ctx context.Context, deckID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE blocks b SET choices = '[]'
		FROM decks d
		WHERE d.id = b.deck_id AND d.id = $1 AND d.nature = 'read' AND b.choices IS NULL
	`, deckID); err != nil {
		return fmt.Errorf("settle older blocks of deck %d: %w", deckID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE decks d SET nature = CASE
			WHEN EXISTS (
				SELECT 1 FROM blocks b
				WHERE b.deck_id = d.id AND b.archived_at IS NULL AND jsonb_array_length(b.choices) > 0
			) THEN 'decide'
			WHEN d.nature = 'decide' AND EXISTS (
				SELECT 1 FROM blocks b
				WHERE b.deck_id = d.id AND b.type <> 'section' AND b.choices IS NULL
			) THEN 'decide'
			ELSE 'read'
		END
		WHERE d.id = $1
	`, deckID); err != nil {
		return fmt.Errorf("refresh nature of deck %d: %w", deckID, err)
	}
	return nil
}

func (r *ContentRepo) CreateBlock(ctx context.Context, block domain.Block, now time.Time) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	pos := block.Position
	if pos <= 0 {
		err := q.QueryRow(ctx, `SELECT COALESCE(MAX(position), 0) + 1 FROM blocks WHERE deck_id = $1`, block.DeckID).Scan(&pos)
		if err != nil {
			return domain.Block{}, fmt.Errorf("compute next block position: %w", err)
		}
	} else {
		if _, err := q.Exec(ctx, `
			UPDATE blocks
			SET position = position + 1
			WHERE deck_id = $1 AND position >= $2
		`, block.DeckID, pos); err != nil {
			return domain.Block{}, fmt.Errorf("shift blocks for insertion at position %d: %w", pos, err)
		}
	}
	round := block.Round
	if round <= 0 {
		round = 1
	}
	choices, err := domain.EncodeBlockChoices(block.Choices)
	if err != nil {
		return domain.Block{}, fmt.Errorf("encode block choices: %w", err)
	}
	var id int64
	err = q.QueryRow(ctx, `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, content, attachment_id, caption, status,
			version, created_by, created_session, created_at,
			owner_agent, updated_by, updated_session, updated_at, choices, beside, panel_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1, $10, $11, $12, $13, $10, $11, $12, $14, $15, $16)
		RETURNING id
	`, block.DeckID, block.ThreadID, pos, round, block.Type, block.Content, block.AttachmentID, block.Caption, block.Status,
		block.CreatedBy, block.CreatedSession, now, block.OwnerAgent, choices, block.Beside, block.PanelID,
	).Scan(&id)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert block: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		) VALUES ($1, 1, $2, 'add', $3, $4, $5, $6, FALSE, $7, $8, $9, $10)
	`, id, round, block.Content, block.AttachmentID, block.Caption, pos, block.Status, block.CreatedBy, block.CreatedSession, now)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert initial block version: %w", err)
	}

	return r.GetBlock(ctx, block.ThreadID, id)
}

// GetBlockDetail returns a block hydrated like the deck listing: author, enclosing
// section, remarks and open proposals.
func (r *ContentRepo) GetBlockDetail(ctx context.Context, threadID, blockID int64) (domain.Block, error) {
	b, err := r.GetBlock(ctx, threadID, blockID)
	if err != nil {
		return domain.Block{}, err
	}
	if b.Type != "section" {
		q := QuerierFromContext(ctx, r.pool)
		var secID int64
		err := q.QueryRow(ctx, `
			SELECT id FROM blocks
			WHERE deck_id = $1 AND type = 'section' AND archived_at IS NULL AND position <= $2 AND id <> $3
			ORDER BY position DESC, id DESC
			LIMIT 1
		`, b.DeckID, b.Position, b.ID).Scan(&secID)
		if err == nil {
			b.SectionID = &secID
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, fmt.Errorf("lookup block section: %w", err)
		}
	}
	remarks, err := r.listBlockRemarks(ctx, b.ID)
	if err != nil {
		return domain.Block{}, err
	}
	b.Remarks = remarks
	proposals, err := r.ListBlockProposals(ctx, threadID, b.ID)
	if err != nil {
		return domain.Block{}, err
	}
	for _, p := range proposals {
		if p.State == "open" {
			b.OpenProposals = append(b.OpenProposals, p)
		}
	}
	return b, nil
}

func (r *ContentRepo) GetBlock(ctx context.Context, threadID, blockID int64) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		b              domain.Block
		sessionCode    *string
		sessionRole    *string
		ownerName      *string
		ownerMachine   *string
		ownerType      *string
		ownerRepo      *string
		updName        *string
		updMachine     *string
		updType        *string
		updRepo        *string
		updSessionCode *string
		updSessionRole *string
		attID          *int64
		attName        *string
		attCT          *string
		attSize        *int64
		own            blockChoiceColumns
	)
	err := q.QueryRow(ctx, `
		SELECT
			b.id, b.deck_id, b.thread_id, b.position, b.round, b.type,
			b.content, b.attachment_id, b.caption, b.status, b.version,
			b.created_by, b.created_session, b.owner_agent, b.updated_by, b.updated_session,
			b.created_at, b.updated_at, b.archived_at, b.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role,
			oa.name, om.name, oa.agent_type, oa.repo,
			ua.name, um.name, ua.agent_type, ua.repo,
			us.code, us.role,
			att.id, att.name, att.content_type, att.size_bytes,
			b.panel_id, EXISTS (SELECT 1 FROM blocks c WHERE c.panel_id = b.id AND c.archived_at IS NULL),
			b.beside, b.choices, dk.nature, dk.choice
		FROM blocks b
		JOIN decks dk ON dk.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = b.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = b.created_session
		LEFT JOIN agents oa ON oa.id = b.owner_agent
		LEFT JOIN machines om ON om.id = oa.machine_id
		LEFT JOIN agents ua ON ua.id = b.updated_by
		LEFT JOIN machines um ON um.id = ua.machine_id
		LEFT JOIN sessions us ON us.id = b.updated_session
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.id = $2
	`, threadID, blockID).Scan(
		&b.ID, &b.DeckID, &b.ThreadID, &b.Position, &b.Round, &b.Type,
		&b.Content, &b.AttachmentID, &b.Caption, &b.Status, &b.Version,
		&b.CreatedBy, &b.CreatedSession, &b.OwnerAgent, &b.UpdatedBy, &b.UpdatedSession,
		&b.CreatedAt, &b.UpdatedAt, &b.ArchivedAt, &b.ArchivedBy,
		&b.Author.Name, &b.Author.Machine, &b.Author.AgentType, &b.Author.Repo,
		&sessionCode, &sessionRole,
		&ownerName, &ownerMachine, &ownerType, &ownerRepo,
		&updName, &updMachine, &updType, &updRepo,
		&updSessionCode, &updSessionRole,
		&attID, &attName, &attCT, &attSize,
		&b.PanelID, &b.HasContents,
		&b.Beside, &own.choices, &own.deckNature, &own.deckChoices,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, domain.ErrNotFound
		}
		return domain.Block{}, fmt.Errorf("get block (%d, %d): %w", threadID, blockID, err)
	}
	b.Choices = own.resolve(b)
	b.Author.AgentID = b.CreatedBy
	b.Author.SessionID = b.CreatedSession
	if sessionCode != nil {
		b.Author.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		b.Author.SessionRole = *sessionRole
	}
	b.Owner = domain.ActorIdentity{AgentID: b.OwnerAgent}
	if ownerName != nil {
		b.Owner.Name = *ownerName
	} else {
		b.Owner = b.Author
	}
	if ownerMachine != nil {
		b.Owner.Machine = *ownerMachine
	}
	if ownerType != nil {
		b.Owner.AgentType = *ownerType
	}
	if ownerRepo != nil {
		b.Owner.Repo = *ownerRepo
	}
	b.UpdatedByActor = domain.ActorIdentity{AgentID: b.UpdatedBy, SessionID: b.UpdatedSession}
	if updName != nil {
		b.UpdatedByActor.Name = *updName
	} else {
		b.UpdatedByActor = b.Author
	}
	if updMachine != nil {
		b.UpdatedByActor.Machine = *updMachine
	}
	if updType != nil {
		b.UpdatedByActor.AgentType = *updType
	}
	if updRepo != nil {
		b.UpdatedByActor.Repo = *updRepo
	}
	if updSessionCode != nil {
		b.UpdatedByActor.SessionCode = *updSessionCode
	}
	if updSessionRole != nil {
		b.UpdatedByActor.SessionRole = *updSessionRole
	}
	if b.AttachmentID != nil {
		if attID != nil {
			att := &domain.BlockAttachment{
				ID:      *attID,
				Deleted: false,
			}
			if attName != nil {
				att.Name = *attName
			}
			if attCT != nil {
				att.ContentType = *attCT
			}
			if attSize != nil {
				att.SizeBytes = *attSize
			}
			b.Attachment = att
		} else {
			b.Attachment = &domain.BlockAttachment{
				ID:          *b.AttachmentID,
				ContentType: "application/octet-stream",
				Deleted:     true,
			}
		}
	}
	return b, nil
}

func (r *ContentRepo) UpdateBlockStatus(
	ctx context.Context,
	threadID, blockID int64,
	status *string,
	expectedVersion int,
	byAgent int64,
	bySession *int64,
	now time.Time,
) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	cur, err := r.GetBlock(ctx, threadID, blockID)
	if err != nil {
		return domain.Block{}, err
	}
	if cur.ArchivedAt != nil {
		return domain.Block{}, domain.Conflict(
			apiv3.CodeBlockArchived,
			"Cannot set verdict on an archived block.",
			"Restore the block first.",
		)
	}
	if cur.Type == "section" {
		return domain.Block{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Section blocks do not have a verdict status.",
			"Set verdicts on text or attachment blocks instead.",
			apiv3.FieldProblem{Name: "block_id", Problem: "section blocks do not have a status"},
		)
	}
	if expectedVersion > 0 && cur.Version != expectedVersion {
		return domain.Block{}, domain.Conflict(
			apiv3.CodeStaleVersion,
			fmt.Sprintf("Block version mismatch: expected %d, current is %d.", expectedVersion, cur.Version),
			"Reload the deck and retry with the current block version.",
		)
	}

	var newVersion int
	err = q.QueryRow(ctx, `
		UPDATE blocks
		SET status = $1, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = $5 AND deck_id = $6 AND version = $7
		RETURNING version
	`, status, byAgent, bySession, now, blockID, cur.DeckID, cur.Version).Scan(&newVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, domain.Conflict(
				apiv3.CodeStaleVersion,
				"Block was modified concurrently.",
				"Reload the deck and retry.",
			)
		}
		return domain.Block{}, fmt.Errorf("update block status %d: %w", blockID, err)
	}

	var deckRound int
	if err := q.QueryRow(ctx, `SELECT round FROM decks WHERE id = $1`, cur.DeckID).Scan(&deckRound); err != nil || deckRound <= 0 {
		deckRound = cur.Round
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		) VALUES ($1, $2, $3, 'status', $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, blockID, newVersion, deckRound, cur.Content, cur.AttachmentID, cur.Caption, cur.Position, cur.ArchivedAt != nil, status, byAgent, bySession, now)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert block status version: %w", err)
	}

	return r.GetBlock(ctx, threadID, blockID)
}

func (r *ContentRepo) CreateBlockRemark(ctx context.Context, remark domain.BlockRemark, now time.Time) (domain.BlockRemark, error) {
	q := QuerierFromContext(ctx, r.pool)
	round := remark.Round
	if round <= 0 {
		round = 1
	}
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO block_remarks (
			block_id, deck_id, thread_id, round, reply_to, body, by_agent, by_session, at, anchor, anchor_version
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id
	`, remark.BlockID, remark.DeckID, remark.ThreadID, round, remark.ReplyTo, remark.Body,
		remark.ByAgent, remark.BySession, now, remark.Anchor, remark.AnchorVersion,
	).Scan(&id)
	if err != nil {
		return domain.BlockRemark{}, fmt.Errorf("insert block remark: %w", err)
	}
	remark.ID = id
	remark.Round = round
	remark.At = now
	return remark, nil
}

func (r *ContentRepo) CreateBlockProposal(ctx context.Context, prop domain.BlockProposal, now time.Time) (domain.BlockProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO block_proposals (
			block_id, deck_id, thread_id, operation, content, caption, reason,
			version_base, state, by_agent, by_session, at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'open', $9, $10, $11)
		RETURNING id
	`, prop.BlockID, prop.DeckID, prop.ThreadID, prop.Operation, prop.Content, prop.Caption, prop.Reason,
		prop.VersionBase, prop.ByAgent, prop.BySession, now,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.BlockProposal{}, domain.Conflict(
				apiv3.CodeAlreadyOpen,
				"You already have an open proposal on this block.",
				"Withdraw or wait for the existing proposal to be decided before opening another.",
			)
		}
		return domain.BlockProposal{}, fmt.Errorf("insert block proposal: %w", err)
	}
	prop.ID = id
	prop.State = "open"
	prop.At = now
	return prop, nil
}

func (r *ContentRepo) ListBlockProposals(ctx context.Context, threadID, blockID int64) ([]domain.BlockProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			bp.id, bp.block_id, bp.deck_id, bp.thread_id, bp.operation,
			bp.content, bp.caption, bp.reason, bp.version_base, bp.state,
			bp.by_agent, bp.by_session, bp.at,
			bp.decided_by, bp.decided_session, bp.decided_at, bp.decision_reason, bp.result_version,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM block_proposals bp
		JOIN deck_threads dt ON dt.deck_id = bp.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = bp.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = bp.by_session
		WHERE bp.block_id = $2
		ORDER BY bp.id ASC
	`, threadID, blockID)
	if err != nil {
		return nil, fmt.Errorf("list block proposals for block %d: %w", blockID, err)
	}
	defer rows.Close()

	var out []domain.BlockProposal
	for rows.Next() {
		var (
			p           domain.BlockProposal
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&p.ID, &p.BlockID, &p.DeckID, &p.ThreadID, &p.Operation,
			&p.Content, &p.Caption, &p.Reason, &p.VersionBase, &p.State,
			&p.ByAgent, &p.BySession, &p.At,
			&p.DecidedBy, &p.DecidedSession, &p.DecidedAt, &p.DecisionReason, &p.ResultVersion,
			&p.Author.Name, &p.Author.Machine, &p.Author.AgentType, &p.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan block proposal: %w", err)
		}
		p.Author.AgentID = p.ByAgent
		p.Author.SessionID = p.BySession
		if sessionCode != nil {
			p.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			p.Author.SessionRole = *sessionRole
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- Gateways ---

func (r *ContentRepo) CreateGateway(ctx context.Context, gw domain.GatewayRecord, now time.Time) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO gateways (
			thread_id, name, agent_id, salt, code_hash, token_hash,
			created_by, created_by_user_id, created_at, expires_at,
			include_history, since_message_id, permissions
		) VALUES ($1, $2, $3, $4, $5, NULL, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id
	`, gw.ThreadID, gw.Name, gw.AgentID, gw.Salt, gw.CodeHash,
		gw.CreatedBy, gw.CreatedByUserID, now, gw.ExpiresAt,
		gw.IncludeHistory, gw.SinceMessageID, gw.NormalizedPermissions(),
	).Scan(&id)
	if err != nil {
		return domain.GatewayRecord{}, fmt.Errorf("insert gateway: %w", err)
	}
	return r.GetGatewayByID(ctx, id)
}

func (r *ContentRepo) ListGateways(ctx context.Context, threadID int64) ([]domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			id, thread_id, name, agent_id, salt, code_hash, token_hash,
			created_by, created_by_user_id, created_at, expires_at,
			activated_at, last_seen_at, revoked_at, revoked_by_user,
			include_history, since_message_id, read_up_to, permissions
		FROM gateways
		WHERE thread_id = $1
		ORDER BY id ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list gateways in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.GatewayRecord
	for rows.Next() {
		gw, err := scanGatewayRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, gw)
	}
	return out, rows.Err()
}

func (r *ContentRepo) GetGatewayByCodeHash(ctx context.Context, codeHash string) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		SELECT
			id, thread_id, name, agent_id, salt, code_hash, token_hash,
			created_by, created_by_user_id, created_at, expires_at,
			activated_at, last_seen_at, revoked_at, revoked_by_user,
			include_history, since_message_id, read_up_to, permissions
		FROM gateways
		WHERE code_hash = $1
	`, codeHash)
	gw, err := scanGatewayRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.GatewayRecord{}, domain.ErrNotFound
		}
		return domain.GatewayRecord{}, fmt.Errorf("get gateway by code hash: %w", err)
	}
	return gw, nil
}

func (r *ContentRepo) GetGatewayByID(ctx context.Context, gwID int64) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		SELECT
			id, thread_id, name, agent_id, salt, code_hash, token_hash,
			created_by, created_by_user_id, created_at, expires_at,
			activated_at, last_seen_at, revoked_at, revoked_by_user,
			include_history, since_message_id, read_up_to, permissions
		FROM gateways
		WHERE id = $1
	`, gwID)
	gw, err := scanGatewayRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.GatewayRecord{}, domain.ErrNotFound
		}
		return domain.GatewayRecord{}, fmt.Errorf("get gateway %d: %w", gwID, err)
	}
	return gw, nil
}

func (r *ContentRepo) ActivateGateway(ctx context.Context, gwID int64, tokenHash string, now time.Time) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE gateways
		SET token_hash = $1, activated_at = $2, last_seen_at = $2
		WHERE id = $3 AND activated_at IS NULL AND revoked_at IS NULL AND expires_at > $2
	`, tokenHash, now, gwID)
	if err != nil {
		return domain.GatewayRecord{}, fmt.Errorf("activate gateway %d: %w", gwID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.GatewayRecord{}, domain.Unauthorized(
			apiv3.RefusalCode("gateway_closed"),
			"This guest code or token is invalid (already used, expired, revoked, or unknown).",
			"Ask the person who invited you for a new code; they can find or recreate it from the thread.",
		)
	}
	return r.GetGatewayByID(ctx, gwID)
}

func (r *ContentRepo) TouchGateway(ctx context.Context, gwID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `UPDATE gateways SET previous_call_at = last_seen_at, last_seen_at = $1 WHERE id = $2`, now, gwID)
	if err != nil {
		return fmt.Errorf("touch gateway %d: %w", gwID, err)
	}
	return nil
}

func (r *ContentRepo) RevokeGateway(ctx context.Context, threadID, gwID int64, revokedBy string, now time.Time) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE gateways
		SET revoked_at = $1, revoked_by_user = $2
		WHERE id = $3 AND thread_id = $4 AND revoked_at IS NULL
	`, now, revokedBy, gwID, threadID)
	if err != nil {
		return domain.GatewayRecord{}, fmt.Errorf("revoke gateway %d: %w", gwID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.GatewayRecord{}, domain.ErrNotFound
	}
	return r.GetGatewayByID(ctx, gwID)
}

func (r *ContentRepo) ExtendGateway(ctx context.Context, threadID, gwID int64, newExpiresAt time.Time) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE gateways
		SET expires_at = $1
		WHERE id = $2 AND thread_id = $3 AND revoked_at IS NULL
	`, newExpiresAt, gwID, threadID)
	if err != nil {
		return domain.GatewayRecord{}, fmt.Errorf("extend gateway %d: %w", gwID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.GatewayRecord{}, domain.ErrNotFound
	}
	return r.GetGatewayByID(ctx, gwID)
}

func (r *ContentRepo) RearmGateway(ctx context.Context, threadID, gwID int64, newSalt, newCodeHash string, newExpiresAt time.Time, includeHistory *bool, sinceMessageID *int64) (domain.GatewayRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		tag pgconn.CommandTag
		err error
	)
	if includeHistory != nil {
		var since any
		if !*includeHistory {
			since = sinceMessageID
		}
		tag, err = q.Exec(ctx, `
			UPDATE gateways
			SET salt = $1, code_hash = $2, token_hash = NULL, activated_at = NULL, revoked_at = NULL, revoked_by_user = NULL,
			    expires_at = $3, include_history = $4, since_message_id = $5
			WHERE id = $6 AND thread_id = $7
		`, newSalt, newCodeHash, newExpiresAt, *includeHistory, since, gwID, threadID)
	} else {
		tag, err = q.Exec(ctx, `
			UPDATE gateways
			SET salt = $1, code_hash = $2, token_hash = NULL, activated_at = NULL, revoked_at = NULL, revoked_by_user = NULL, expires_at = $3
			WHERE id = $4 AND thread_id = $5
		`, newSalt, newCodeHash, newExpiresAt, gwID, threadID)
	}
	if err != nil {
		return domain.GatewayRecord{}, fmt.Errorf("rearm gateway %d: %w", gwID, err)
	}
	if tag.RowsAffected() == 0 {
		return domain.GatewayRecord{}, domain.ErrNotFound
	}
	return r.GetGatewayByID(ctx, gwID)
}

func (r *ContentRepo) ListGatewayMessages(ctx context.Context, threadID int64, sinceMsgID *int64, afterID int64, limit int) ([]ports.GatewayMessageRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	minID := afterID
	if sinceMsgID != nil && *sinceMsgID > minID {
		minID = *sinceMsgID
	}
	rows, err := q.Query(ctx, `
		SELECT
			msg.id, msg.kind, msg.content, msg.created_at,
			COALESCE(a.id, 0),
			COALESCE(a.agent_type, ''),
			COALESCE(NULLIF(au.display_name, ''), au.login, ''),
			COALESCE(s.role, ''),
			COALESCE(
				gw.name,
				CASE
					WHEN msg.kind IN ('system', 'systeme') OR a.id IS NULL THEN 'Agora'
					WHEN a.agent_type IN ('human', 'humain') OR m.is_interface THEN a.name
					ELSE COALESCE(NULLIF(s.role, ''), a.name)
				END
			),
			CASE
				WHEN msg.kind IN ('system', 'systeme') OR a.id IS NULL THEN 'system'
				WHEN gw.id IS NOT NULL THEN 'guest'
				WHEN a.agent_type IN ('human', 'humain') OR m.is_interface THEN 'human'
				ELSE 'agent'
			END,
			CASE
				WHEN msg.kind IN ('system', 'systeme') OR a.id IS NULL THEN ''
				WHEN gw.id IS NOT NULL THEN COALESCE(NULLIF(gw.name, ''), 'guest:' || gw.id::text)
				WHEN a.agent_type IN ('human', 'humain') OR m.is_interface THEN a.name || '@agora'
				ELSE COALESCE(NULLIF(s.role, ''), a.name)
			END,
			COALESCE(msg.event, ''),
			msg.event_data,
			COALESCE(msg.caused_by_agent, 0)
		FROM messages msg
		LEFT JOIN agents a ON a.id = msg.author_agent
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users au ON au.id = COALESCE(a.user_id, m.owner_user_id)
		LEFT JOIN sessions s ON s.id = msg.author_session
		LEFT JOIN gateways gw ON gw.agent_id = msg.author_agent AND gw.thread_id = msg.thread_id
		WHERE msg.thread_id = $1
		  AND msg.deleted_at IS NULL
		  AND msg.archived_at IS NULL
		  AND msg.id > $2
		ORDER BY msg.id ASC
		LIMIT $3
	`, threadID, minID, limit)
	if err != nil {
		return nil, fmt.Errorf("list gateway messages for thread %d: %w", threadID, err)
	}

	type gwRowMeta struct {
		idx       int
		agentID   int64
		agentType string
		ownerName string
		sessRole  string
	}
	var (
		out        []ports.GatewayMessageRow
		agentMetas []gwRowMeta
		agentIDs   []int64
		sysIdxs    []int
		sysBatch   []systemMessageToSanitize
	)
	for rows.Next() {
		var (
			row           ports.GatewayMessageRow
			agentID       int64
			agentType     string
			ownerName     string
			sessRole      string
			evtRaw        []byte
			causedByAgent int64
		)
		if err := rows.Scan(
			&row.Message.ID,
			&row.Message.Kind,
			&row.Message.Content,
			&row.Message.CreatedAt,
			&agentID,
			&agentType,
			&ownerName,
			&sessRole,
			&row.Message.Author,
			&row.Message.AuthorKind,
			&row.Message.AuthorHandle,
			&row.Event,
			&evtRaw,
			&causedByAgent,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan gateway message: %w", err)
		}
		if len(evtRaw) > 0 {
			var parsed map[string]any
			if err := json.Unmarshal(evtRaw, &parsed); err == nil {
				row.EventData = parsed
			}
		}
		idx := len(out)
		out = append(out, row)
		if row.Message.AuthorKind == "agent" && agentID > 0 && strings.TrimSpace(sessRole) == "" {
			agentMetas = append(agentMetas, gwRowMeta{
				idx:       idx,
				agentID:   agentID,
				agentType: agentType,
				ownerName: ownerName,
				sessRole:  sessRole,
			})
			agentIDs = append(agentIDs, agentID)
		}
		if row.Message.Kind == domain.MessageKindSystem || row.Message.Kind == "systeme" {
			sysIdxs = append(sysIdxs, idx)
			sysBatch = append(sysBatch, systemMessageToSanitize{
				ThreadID:      threadID,
				CausedByAgent: causedByAgent,
				EventData:     evtRaw,
				Content:       row.Message.Content,
			})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(agentMetas) > 0 {
		pubNames := resolvePublicAgentNames(ctx, q, agentIDs, nil)
		for _, meta := range agentMetas {
			var pub string
			if pn, ok := pubNames[meta.agentID]; ok {
				pub = pn.Name
			} else {
				pub = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: meta.ownerName,
					AgentType:        meta.agentType,
				}).Name
			}
			out[meta.idx].Message.Author = pub
			out[meta.idx].Message.AuthorHandle = pub
		}
	}
	if len(sysBatch) > 0 {
		sanitized := sanitizeSystemMessagesBatch(ctx, q, 0, true, sysBatch)
		for k, idx := range sysIdxs {
			out[idx].Message.Content = sanitized[k]
		}
	}
	return out, nil
}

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

type gatewayRowScanner interface {
	Scan(dest ...any) error
}

func scanGatewayRow(row gatewayRowScanner) (domain.GatewayRecord, error) {
	var (
		gw        domain.GatewayRecord
		revokedBy *string
	)
	err := row.Scan(
		&gw.ID, &gw.ThreadID, &gw.Name, &gw.AgentID, &gw.Salt, &gw.CodeHash, &gw.TokenHash,
		&gw.CreatedBy, &gw.CreatedByUserID, &gw.CreatedAt, &gw.ExpiresAt,
		&gw.ActivatedAt, &gw.LastSeenAt, &gw.RevokedAt, &revokedBy,
		&gw.IncludeHistory, &gw.SinceMessageID, &gw.ReadUpTo, &gw.Permissions,
	)
	if err != nil {
		return domain.GatewayRecord{}, err
	}
	if revokedBy != nil {
		gw.RevokedByUser = *revokedBy
	}
	return gw, nil
}

// --- Encrypted Secrets ---

func (r *ContentRepo) CreateSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope, recipientSessionIDs []int64) (domain.SecretRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO secrets (
			message_id, thread_id, note, entrusted_by, entrusted_at, expires_at, recipient_count, received_count
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 0)
		RETURNING id
	`, rec.MessageID, rec.ThreadID, rec.Note, rec.EntrustedBy, rec.EntrustedAt, rec.ExpiresAt, len(recipientSessionIDs)).Scan(&id)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert secret: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO secret_plaintexts (secret_id, ciphertext, nonce, key_id)
		VALUES ($1, $2, $3, $4)
	`, id, env.Ciphertext, env.Nonce, env.KeyID)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert secret plaintext envelope: %w", err)
	}

	for _, sessID := range recipientSessionIDs {
		_, err = q.Exec(ctx, `
			INSERT INTO secret_recipients (secret_id, session_id)
			VALUES ($1, $2)
			ON CONFLICT (secret_id, session_id) DO NOTHING
		`, id, sessID)
		if err != nil {
			return domain.SecretRecord{}, fmt.Errorf("insert secret recipient %d: %w", sessID, err)
		}
	}

	rec.ID = id
	rec.RecipientCount = len(recipientSessionIDs)
	return rec, nil
}

func (r *ContentRepo) CreateHumanSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope) (domain.SecretRecord, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO secrets (
			message_id, thread_id, note, entrusted_by, entrusted_at, expires_at,
			recipient_count, received_count, for_human, author_agent, author_session
		) VALUES ($1, $2, $3, $4, $5, $6, 1, 0, TRUE, $7, $8)
		RETURNING id
	`, rec.MessageID, rec.ThreadID, rec.Note, rec.EntrustedBy, rec.EntrustedAt, rec.ExpiresAt,
		rec.AuthorAgent, rec.AuthorSession,
	).Scan(&id)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert human secret: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO secret_plaintexts (secret_id, ciphertext, nonce, key_id)
		VALUES ($1, $2, $3, $4)
	`, id, env.Ciphertext, env.Nonce, env.KeyID)
	if err != nil {
		return domain.SecretRecord{}, fmt.Errorf("insert human secret plaintext envelope: %w", err)
	}

	rec.ID = id
	rec.RecipientCount = 1
	rec.ForHuman = true
	return rec, nil
}

func (r *ContentRepo) ListHumanSecrets(ctx context.Context, threadID int64, now time.Time, limit int) ([]domain.HumanSecretMeta, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			s.id,
			s.thread_id,
			COALESCE(s.note, ''),
			COALESCE(a.name, ''),
			COALESCE(m.name, ''),
			sess.role,
			s.entrusted_at,
			s.expires_at,
			s.consumed_at,
			s.destroyed_at,
			s.erased_at,
			s.erased_reason
		FROM secrets s
		LEFT JOIN agents a ON a.id = COALESCE(s.author_agent, s.entrusted_by)
		LEFT JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions sess ON sess.id = s.author_session
		WHERE s.thread_id = $1 AND s.for_human = TRUE
		ORDER BY s.entrusted_at DESC, s.id DESC
		LIMIT $2
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list human secrets for thread %d: %w", threadID, err)
	}
	defer rows.Close()

	out := make([]domain.HumanSecretMeta, 0)
	for rows.Next() {
		var (
			item         domain.HumanSecretMeta
			agentName    string
			machineName  string
			erasedAt     *time.Time
			erasedReason *string
		)
		if err := rows.Scan(
			&item.ID, &item.ThreadID, &item.Label,
			&agentName, &machineName, &item.AuthorRole,
			&item.CreatedAt, &item.ExpiresAt,
			&item.ConsumedAt, &item.DestroyedAt,
			&erasedAt, &erasedReason,
		); err != nil {
			return nil, fmt.Errorf("scan human secret: %w", err)
		}
		if agentName != "" && machineName != "" {
			item.AuthorHandle = agentName + "@" + machineName
		} else {
			item.AuthorHandle = agentName
		}
		item.Status = domain.HumanSecretStatus(item.ConsumedAt, item.DestroyedAt, erasedAt, erasedReason, item.ExpiresAt, now)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate human secrets: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) GetHumanSecretForUpdate(ctx context.Context, threadID, secretID int64) (domain.SecretRecord, domain.SecretEnvelope, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		rec        domain.SecretRecord
		env        domain.SecretEnvelope
		ciphertext []byte
		nonce      []byte
		keyID      *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			s.id, s.message_id, s.thread_id, s.note, s.entrusted_by, s.entrusted_at,
			s.expires_at, s.recipient_count, s.received_count, s.erased_at, s.erased_reason,
			s.for_human, s.author_agent, s.author_session,
			s.consumed_at, s.consumed_by, s.destroyed_at, s.destroyed_by,
			sp.ciphertext, sp.nonce, sp.key_id
		FROM secrets s
		LEFT JOIN secret_plaintexts sp ON sp.secret_id = s.id
		WHERE s.thread_id = $1 AND s.id = $2 AND s.for_human = TRUE
		FOR UPDATE OF s
	`, threadID, secretID).Scan(
		&rec.ID, &rec.MessageID, &rec.ThreadID, &rec.Note, &rec.EntrustedBy, &rec.EntrustedAt,
		&rec.ExpiresAt, &rec.RecipientCount, &rec.ReceivedCount, &rec.ErasedAt, &rec.ErasedReason,
		&rec.ForHuman, &rec.AuthorAgent, &rec.AuthorSession,
		&rec.ConsumedAt, &rec.ConsumedBy, &rec.DestroyedAt, &rec.DestroyedBy,
		&ciphertext, &nonce, &keyID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SecretRecord{}, domain.SecretEnvelope{}, domain.ErrNotFound
		}
		return domain.SecretRecord{}, domain.SecretEnvelope{}, fmt.Errorf("get human secret %d for update: %w", secretID, err)
	}
	if keyID != nil {
		env = domain.SecretEnvelope{
			Ciphertext: ciphertext,
			Nonce:      nonce,
			KeyID:      *keyID,
		}
	}
	return rec, env, nil
}

func (r *ContentRepo) ConsumeHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID); err != nil {
		return fmt.Errorf("wipe human secret plaintext %d: %w", secretID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE secrets
		SET consumed_at = $1,
		    consumed_by = $2,
		    received_count = 1,
		    erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, 'delivered')
		WHERE id = $3
	`, now, userID, secretID); err != nil {
		return fmt.Errorf("mark human secret %d consumed: %w", secretID, err)
	}
	return nil
}

func (r *ContentRepo) DestroyHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID); err != nil {
		return fmt.Errorf("wipe human secret plaintext %d: %w", secretID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE secrets
		SET destroyed_at = COALESCE(destroyed_at, $1),
		    destroyed_by = COALESCE(destroyed_by, $2),
		    erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, 'destroyed')
		WHERE id = $3
	`, now, userID, secretID); err != nil {
		return fmt.Errorf("mark human secret %d destroyed: %w", secretID, err)
	}
	return nil
}

func (r *ContentRepo) GetSecretForRecipient(ctx context.Context, threadID, secretID, sessionID int64) (domain.SecretRecord, domain.SecretEnvelope, *time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		rec        domain.SecretRecord
		env        domain.SecretEnvelope
		receivedAt *time.Time
		ciphertext []byte
		nonce      []byte
		keyID      *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			s.id, s.message_id, s.thread_id, s.note, s.entrusted_by, s.entrusted_at,
			s.expires_at, s.recipient_count, s.received_count, s.erased_at, s.erased_reason,
			sp.ciphertext, sp.nonce, sp.key_id,
			sr.received_at
		FROM secrets s
		JOIN secret_recipients sr ON sr.secret_id = s.id AND sr.session_id = $3
		LEFT JOIN secret_plaintexts sp ON sp.secret_id = s.id
		WHERE s.thread_id = $1 AND s.id = $2
	`, threadID, secretID, sessionID).Scan(
		&rec.ID, &rec.MessageID, &rec.ThreadID, &rec.Note, &rec.EntrustedBy, &rec.EntrustedAt,
		&rec.ExpiresAt, &rec.RecipientCount, &rec.ReceivedCount, &rec.ErasedAt, &rec.ErasedReason,
		&ciphertext, &nonce, &keyID,
		&receivedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.SecretRecord{}, domain.SecretEnvelope{}, nil, domain.ErrNotFound
		}
		return domain.SecretRecord{}, domain.SecretEnvelope{}, nil, fmt.Errorf("get secret %d for session %d: %w", secretID, sessionID, err)
	}
	if keyID != nil {
		env = domain.SecretEnvelope{
			Ciphertext: ciphertext,
			Nonce:      nonce,
			KeyID:      *keyID,
		}
	}
	return rec, env, receivedAt, nil
}

func (r *ContentRepo) MarkSecretReceived(ctx context.Context, secretID, sessionID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE secret_recipients
		SET received_at = $1
		WHERE secret_id = $2 AND session_id = $3 AND received_at IS NULL
	`, now, secretID, sessionID)
	if err != nil {
		return false, fmt.Errorf("mark secret recipient received: %w", err)
	}

	var receivedCount, recipientCount int
	if tag.RowsAffected() > 0 {
		err = q.QueryRow(ctx, `
			UPDATE secrets
			SET received_count = received_count + 1
			WHERE id = $1
			RETURNING received_count, recipient_count
		`, secretID).Scan(&receivedCount, &recipientCount)
	} else {
		err = q.QueryRow(ctx, `
			SELECT received_count, recipient_count FROM secrets WHERE id = $1
		`, secretID).Scan(&receivedCount, &recipientCount)
	}
	if err != nil {
		return false, fmt.Errorf("update secret received_count: %w", err)
	}

	if receivedCount >= recipientCount {
		if err := r.EraseSecret(ctx, secretID, "delivered", now); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func (r *ContentRepo) EraseSecret(ctx context.Context, secretID int64, reason string, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `DELETE FROM secret_plaintexts WHERE secret_id = $1`, secretID)
	if err != nil {
		return fmt.Errorf("delete secret plaintext %d: %w", secretID, err)
	}
	_, err = q.Exec(ctx, `
		UPDATE secrets
		SET erased_at = COALESCE(erased_at, $1),
		    erased_reason = COALESCE(erased_reason, $2)
		WHERE id = $3
	`, now, reason, secretID)
	if err != nil {
		return fmt.Errorf("mark secret %d erased: %w", secretID, err)
	}
	return nil
}

// --- Gateway proposals ---

const gatewayProposalColumns = `id, thread_id, action, target_gateway_id, name, duration_h, include_history, permissions,
	requester_agent_id, requester_session_id, requester_handle,
	state, reason, gateway_id, created_at, decided_at`

func scanGatewayProposal(row pgx.Row) (domain.GatewayProposal, error) {
	var p domain.GatewayProposal
	err := row.Scan(
		&p.ID, &p.ThreadID, &p.Action, &p.TargetGatewayID, &p.Name, &p.DurationHours, &p.IncludeHistory, &p.Permissions,
		&p.RequesterAgentID, &p.RequesterSession, &p.RequesterHandle,
		&p.State, &p.Reason, &p.GatewayID, &p.CreatedAt, &p.DecidedAt,
	)
	return p, err
}

func (r *ContentRepo) CreateGatewayProposal(ctx context.Context, p domain.GatewayProposal, now time.Time) (domain.GatewayProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	action := p.NormalizedAction()
	row := q.QueryRow(ctx, `
		INSERT INTO gateway_proposals (
			thread_id, action, target_gateway_id, name, duration_h, include_history, permissions,
			requester_agent_id, requester_session_id, requester_handle, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+gatewayProposalColumns,
		p.ThreadID, action, p.TargetGatewayID, p.Name, p.DurationHours, p.IncludeHistory, p.NormalizedPermissions(),
		p.RequesterAgentID, p.RequesterSession, p.RequesterHandle, now)
	out, err := scanGatewayProposal(row)
	if err != nil {
		return domain.GatewayProposal{}, fmt.Errorf("insert gateway proposal: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) GetGatewayProposal(ctx context.Context, id int64) (domain.GatewayProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `SELECT `+gatewayProposalColumns+` FROM gateway_proposals WHERE id = $1 FOR UPDATE`, id)
	out, err := scanGatewayProposal(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.GatewayProposal{}, domain.ErrNotFound
		}
		return domain.GatewayProposal{}, fmt.Errorf("get gateway proposal %d: %w", id, err)
	}
	return out, nil
}

func (r *ContentRepo) DecideGatewayProposal(ctx context.Context, id int64, state, reason string, gatewayID *int64, decidedBy *int64, now time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE gateway_proposals
		SET state = $2, reason = $3, gateway_id = $4, decided_by = $5, decided_at = $6
		WHERE id = $1
	`, id, state, reason, gatewayID, decidedBy, now)
	if err != nil {
		return fmt.Errorf("decide gateway proposal %d: %w", id, err)
	}
	return nil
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
	q := QuerierFromContext(ctx, r.pool)
	var out []domain.SessionChainLink
	seen := map[int64]struct{}{}
	cur := sessionID
	for cur > 0 && len(out) < doneSessionChainMax {
		if _, dup := seen[cur]; dup {
			break
		}
		seen[cur] = struct{}{}
		var endedAt *time.Time
		if err := q.QueryRow(ctx, `SELECT ended_at FROM sessions WHERE id = $1`, cur).Scan(&endedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			return nil, fmt.Errorf("load session %d for chain: %w", cur, err)
		}
		out = append(out, domain.SessionChainLink{SessionID: cur, Alive: endedAt == nil})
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

func (r *ContentRepo) ResolveDeckID(ctx context.Context, rawID int64) (int64, error) {
	if rawID <= 0 {
		return 0, domain.ErrNotFound
	}
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `SELECT id FROM decks WHERE id = $1`, rawID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("resolve deck %d: %w", rawID, err)
	}
	return r.ResolveLegacyDocumentDeckID(ctx, rawID)
}

func (r *ContentRepo) ResolveLegacyDocumentDeckID(ctx context.Context, legacyDocID int64) (int64, error) {
	if legacyDocID <= 0 {
		return 0, domain.ErrNotFound
	}
	q := QuerierFromContext(ctx, r.pool)
	var deckID *int64
	err := q.QueryRow(ctx, `SELECT deck_id FROM documents WHERE id = $1`, legacyDocID).Scan(&deckID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("resolve legacy document %d: %w", legacyDocID, err)
	}
	if deckID == nil || *deckID <= 0 {
		return 0, domain.ErrNotFound
	}
	return *deckID, nil
}

func (r *ContentRepo) GetThreadDeckPolicy(ctx context.Context, threadID int64, now time.Time) (domain.ThreadDeckPolicy, error) {
	q := QuerierFromContext(ctx, r.pool)
	var p domain.ThreadDeckPolicy
	err := q.QueryRow(ctx, `
		SELECT
			t.id, t.state, t.scope, COALESCE(t.access, 'free'), COALESCE(t.team_visibility, 'team'),
			t.owner_user_id, t.team_id, t.created_by,
			EXISTS (
				SELECT 1 FROM gateways g
				WHERE g.thread_id = t.id
				  AND g.revoked_at IS NULL
				  AND g.expires_at > $2
			) AS has_active_gateway
		FROM threads t
		WHERE t.id = $1
	`, threadID, now).Scan(
		&p.ID, &p.State, &p.Scope, &p.Access, &p.TeamVisibility,
		&p.OwnerUserID, &p.TeamID, &p.CreatedBy, &p.HasActiveGateway,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ThreadDeckPolicy{}, domain.ErrNotFound
		}
		return domain.ThreadDeckPolicy{}, fmt.Errorf("get thread deck policy %d: %w", threadID, err)
	}
	return p, nil
}

func (r *ContentRepo) GetDeckPolicyInfo(ctx context.Context, deckID int64, now time.Time) (ports.DeckPolicyInfo, error) {
	q := QuerierFromContext(ctx, r.pool)
	var info ports.DeckPolicyInfo
	err := q.QueryRow(ctx, `
		SELECT
			dk.id, dk.title, dk.archived_at, dk.owner_agent,
			t.id, t.state, t.scope, COALESCE(t.access, 'free'), COALESCE(t.team_visibility, 'team'),
			t.owner_user_id, t.team_id, t.created_by,
			EXISTS (
				SELECT 1 FROM gateways g
				WHERE g.thread_id = t.id
				  AND g.revoked_at IS NULL
				  AND g.expires_at > $2
			) AS has_active_gateway
		FROM decks dk
		JOIN threads t ON t.id = dk.thread_id
		WHERE dk.id = $1
	`, deckID, now).Scan(
		&info.DeckID, &info.Title, &info.ArchivedAt, &info.OwnerAgent,
		&info.OriginThread.ID, &info.OriginThread.State, &info.OriginThread.Scope,
		&info.OriginThread.Access, &info.OriginThread.TeamVisibility,
		&info.OriginThread.OwnerUserID, &info.OriginThread.TeamID,
		&info.OriginThread.CreatedBy, &info.OriginThread.HasActiveGateway,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.DeckPolicyInfo{}, domain.ErrNotFound
		}
		return ports.DeckPolicyInfo{}, fmt.Errorf("get deck policy info %d: %w", deckID, err)
	}

	rows, err := q.Query(ctx, `SELECT thread_id FROM deck_threads WHERE deck_id = $1 ORDER BY is_origin DESC, attached_at ASC`, deckID)
	if err != nil {
		return ports.DeckPolicyInfo{}, fmt.Errorf("list deck %d attached thread ids: %w", deckID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return ports.DeckPolicyInfo{}, fmt.Errorf("scan attached thread id: %w", err)
		}
		info.AttachedThreadIDs = append(info.AttachedThreadIDs, tid)
	}
	if err := rows.Err(); err != nil {
		return ports.DeckPolicyInfo{}, err
	}
	return info, nil
}

func (r *ContentRepo) AttachDeckToThread(ctx context.Context, link domain.DeckThreadLink) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	mode := link.AccessMode
	if mode == "" {
		mode = domain.DeckAccessModeEdit
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO deck_threads (
			deck_id, thread_id, is_origin, access_mode, attached_at, attached_by_agent, attached_by_session
		) VALUES ($1, $2, FALSE, $3, $4, $5, $6)
		ON CONFLICT (deck_id, thread_id) DO NOTHING
	`, link.DeckID, link.ThreadID, mode, link.AttachedAt, link.AttachedByAgent, link.AttachedBySession)
	if err != nil {
		return false, fmt.Errorf("attach deck %d to thread %d: %w", link.DeckID, link.ThreadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) UpdateDeckThreadAccessMode(ctx context.Context, deckID, threadID int64, accessMode string) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE deck_threads
		SET access_mode = $3
		WHERE deck_id = $1 AND thread_id = $2 AND NOT is_origin AND access_mode <> $3
	`, deckID, threadID, accessMode)
	if err != nil {
		return false, fmt.Errorf("update deck %d thread %d access_mode: %w", deckID, threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) ListVisibleDeckThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	out := make(map[int64][]domain.DeckThreadLink, len(deckIDs))
	if userID <= 0 || len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = ANY($2::bigint[])
		  AND (
			(t.scope = 'personal' AND t.owner_user_id = $1)
			OR (
				t.scope = 'team'
				AND t.team_id IS NOT NULL
				AND (
					(COALESCE(t.team_visibility, 'team') = 'team' AND EXISTS (
						SELECT 1 FROM team_members tm
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE tm.team_id = t.team_id AND tm.user_id = $1 AND COALESCE(mb.role, 'member') <> 'guest'
					))
					OR EXISTS (
						SELECT 1 FROM thread_participants tp
						JOIN agents pa ON pa.id = tp.agent_id
						JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $1
						WHERE tp.thread_id = t.id
						  AND pa.agent_type IN ('human', 'humain')
						  AND pa.user_id = $1
					)
					OR EXISTS (
						SELECT 1 FROM thread_participants tp
						JOIN agents pa ON pa.id = tp.agent_id
						JOIN machines pm ON pm.id = pa.machine_id
						JOIN availabilities av ON av.agent_id = pa.id
						                       AND av.team_id = t.team_id
						                       AND av.liaison_session_id = tp.session_id
						                       AND av.revoked_at IS NULL
						                       AND (av.expires_at IS NULL OR av.expires_at > now())
						JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = pm.owner_user_id
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE tp.thread_id = t.id
						  AND pa.agent_type NOT IN ('human', 'humain')
						  AND pm.owner_user_id = $1
						  AND tp.session_id IS NOT NULL
						  AND COALESCE(mb.role, 'member') <> 'guest'
					)
				)
			)
		  )
		ORDER BY dt.deck_id ASC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("list visible deck threads bulk: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			l        domain.DeckThreadLink
			pinnedBy *string
		)
		if err := rows.Scan(
			&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
			&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
			&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
		); err != nil {
			return nil, fmt.Errorf("scan visible deck thread link: %w", err)
		}
		if pinnedBy != nil {
			l.PinnedBy = *pinnedBy
		}
		out[l.DeckID] = append(out[l.DeckID], l)
	}
	return out, rows.Err()
}

func (r *ContentRepo) DetachDeckFromThread(ctx context.Context, deckID, threadID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		DELETE FROM deck_threads
		WHERE deck_id = $1 AND thread_id = $2 AND NOT is_origin
	`, deckID, threadID)
	if err != nil {
		return false, fmt.Errorf("detach deck %d from thread %d: %w", deckID, threadID, err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *ContentRepo) ListDeckThreads(ctx context.Context, deckID int64) ([]domain.DeckThreadLink, error) {
	byDeck, err := r.listDeckThreadsBulk(ctx, []int64{deckID})
	if err != nil {
		return nil, err
	}
	return byDeck[deckID], nil
}

func (r *ContentRepo) listDeckThreadsBulk(ctx context.Context, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	out := make(map[int64][]domain.DeckThreadLink, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = ANY($1::bigint[])
		ORDER BY dt.deck_id ASC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("list deck threads bulk: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			l        domain.DeckThreadLink
			pinnedBy *string
		)
		if err := rows.Scan(
			&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
			&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
			&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
		); err != nil {
			return nil, fmt.Errorf("scan deck thread link: %w", err)
		}
		if pinnedBy != nil {
			l.PinnedBy = *pinnedBy
		}
		out[l.DeckID] = append(out[l.DeckID], l)
	}
	return out, rows.Err()
}

func (r *ContentRepo) GetDeckThreadLink(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, "")
}

func (r *ContentRepo) GetDeckThreadLinkForShare(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, " FOR SHARE OF dt")
}

func (r *ContentRepo) GetDeckThreadLinkForUpdate(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error) {
	return r.getDeckThreadLink(ctx, deckID, threadID, " FOR UPDATE OF dt")
}

func (r *ContentRepo) getDeckThreadLink(ctx context.Context, deckID, threadID int64, lockClause string) (domain.DeckThreadLink, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		l        domain.DeckThreadLink
		pinnedBy *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			dt.deck_id, dt.thread_id, t.subject, t.state,
			dt.is_origin, dt.access_mode, dt.pinned_at, dt.pinned_by,
			dt.attached_at, dt.attached_by_agent, dt.attached_by_session
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = $1 AND dt.thread_id = $2`+lockClause, deckID, threadID).Scan(
		&l.DeckID, &l.ThreadID, &l.ThreadSubject, &l.ThreadState,
		&l.IsOrigin, &l.AccessMode, &l.PinnedAt, &pinnedBy,
		&l.AttachedAt, &l.AttachedByAgent, &l.AttachedBySession,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DeckThreadLink{}, domain.ErrNotFound
		}
		return domain.DeckThreadLink{}, fmt.Errorf("get deck thread link (%d, %d): %w", deckID, threadID, err)
	}
	if pinnedBy != nil {
		l.PinnedBy = *pinnedBy
	}
	return l, nil
}
