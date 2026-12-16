package postgres

// OrchestrationRepo launches: launch threads, briefs and system messages, liaison
// linking, spawned session auto-join, launch approvals and arbitration records.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (r *OrchestrationRepo) CreateLaunchThread(ctx context.Context, ownerUserID int64, actor domain.Actor, subject, goal, access string, now time.Time) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var creatorAgentID int64
	var creatorSessionID *int64

	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		creatorAgentID = actor.AgentID
		if actor.SessionID > 0 {
			sid := actor.SessionID
			creatorSessionID = &sid
		}
	} else if actor.Kind != domain.ActorOperator {
		return 0, domain.ErrUnauthorized
	} else {
		// Ensure a virtual human agent exists on an interface machine for this user.
		err := q.QueryRow(ctx, `
			SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' ORDER BY id ASC LIMIT 1
		`, ownerUserID).Scan(&creatorAgentID)
		if errors.Is(err, pgx.ErrNoRows) {
			var machID int64
			mErr := q.QueryRow(ctx, `
				INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
				VALUES ($1, 'agora', 'application', TRUE, $2)
				ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
				RETURNING id
			`, ownerUserID, now).Scan(&machID)
			if mErr != nil {
				return 0, fmt.Errorf("ensure interface machine for launch thread: %w", mErr)
			}
			login := strings.TrimSpace(actor.UserLogin)
			if len(login) < 2 {
				login = fmt.Sprintf("user-%d", ownerUserID)
			}
			aErr := q.QueryRow(ctx, `
				INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
				VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
				ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
				RETURNING id
			`, machID, login, ownerUserID, now).Scan(&creatorAgentID)
			if aErr != nil {
				return 0, fmt.Errorf("ensure human agent for launch thread: %w", aErr)
			}
		} else if err != nil {
			return 0, fmt.Errorf("lookup human agent for launch thread: %w", err)
		}
	}

	if access != "free" && access != "invitation" {
		access = "invitation"
	}
	var (
		goalReviewedAt *time.Time
		goalReviewedBy any
	)
	if strings.TrimSpace(goal) != "" {
		rev := now.UTC()
		goalReviewedAt = &rev
		if h := strings.TrimSpace(actor.Handle()); h != "" {
			goalReviewedBy = h
		}
	}
	var threadID int64
	err := q.QueryRow(ctx, `
		INSERT INTO threads (
			subject, created_by, created_session, created_at, last_activity_at,
			goal, goal_reviewed_at, goal_reviewed_by, scope, owner_user_id, access
		)
		VALUES ($1, $2, $3, $4, $4, $5, $6, $7, 'personal', $8, $9)
		RETURNING id
	`, subject, creatorAgentID, creatorSessionID, now, nullableText(goal), goalReviewedAt, goalReviewedBy, ownerUserID, access).Scan(&threadID)
	if err != nil {
		return 0, fmt.Errorf("insert launch thread: %w", err)
	}

	if _, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'creator', $4)
	`, threadID, creatorAgentID, creatorSessionID, now); err != nil {
		return 0, fmt.Errorf("insert launch thread creator participant: %w", err)
	}
	return threadID, nil
}

// resolveLaunchBriefAuthor resolves the brief's author agent (and session), bootstrapping
// the operator's human agent when missing.
func resolveLaunchBriefAuthor(ctx context.Context, q Querier, actor domain.Actor, ownerUserID int64, thOwner *int64, now time.Time) (int64, *int64, error) {
	var authorAgentID int64
	var authorSessionID *int64
	if actor.AgentID > 0 {
		authorAgentID = actor.AgentID
		if actor.SessionID > 0 {
			sid := actor.SessionID
			authorSessionID = &sid
		}
		return authorAgentID, authorSessionID, nil
	}
	if actor.Kind != domain.ActorOperator {
		return 0, nil, domain.ErrUnauthorized
	}
	uid := ownerUserID
	if uid <= 0 && thOwner != nil {
		uid = *thOwner
	}
	err := q.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type IN ('human', 'humain') ORDER BY id ASC LIMIT 1
	`, uid).Scan(&authorAgentID)
	if errors.Is(err, pgx.ErrNoRows) && uid > 0 {
		return ensureLaunchBriefHumanAgent(ctx, q, actor, uid, now)
	} else if err != nil {
		return 0, nil, fmt.Errorf("lookup human agent for launch brief: %w", err)
	}
	return authorAgentID, authorSessionID, nil
}

// ensureLaunchBriefHumanAgent creates the interface machine and human agent of an
// operator posting a launch brief without an agent yet.
func ensureLaunchBriefHumanAgent(ctx context.Context, q Querier, actor domain.Actor, uid int64, now time.Time) (int64, *int64, error) {
	var machID int64
	mErr := q.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_interface, created_at)
		VALUES ($1, 'agora', 'application', TRUE, $2)
		ON CONFLICT (owner_user_id, name) DO UPDATE SET is_interface = TRUE
		RETURNING id
	`, uid, now).Scan(&machID)
	if mErr != nil {
		return 0, nil, fmt.Errorf("ensure interface machine for launch brief: %w", mErr)
	}
	login := strings.TrimSpace(actor.UserLogin)
	if len(login) < 2 {
		login = fmt.Sprintf("user-%d", uid)
	}
	var authorAgentID int64
	aErr := q.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', $2, 'agora', $3, $4, $4)
		ON CONFLICT (machine_id, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id
	`, machID, login, uid, now).Scan(&authorAgentID)
	if aErr != nil {
		return 0, nil, fmt.Errorf("ensure human agent for launch brief: %w", aErr)
	}
	return authorAgentID, nil, nil
}

func (r *OrchestrationRepo) PostLaunchBriefMessage(
	ctx context.Context,
	threadID, ownerUserID int64,
	actor domain.Actor,
	brief, summary string,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner *int64
		thTeam  *int64
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.ErrNotFound
		}
		return 0, fmt.Errorf("lookup thread %d for launch brief: %w", threadID, err)
	}

	authorAgentID, authorSessionID, err := resolveLaunchBriefAuthor(ctx, q, actor, ownerUserID, thOwner, now)
	if err != nil {
		return 0, err
	}
	if authorAgentID <= 0 {
		return 0, nil
	}

	// Reuse an identical brief already posted in this thread by the same requester.
	var existingMsgID int64
	dupErr := q.QueryRow(ctx, `
		SELECT (a.parameters->>'brief_message_id')::bigint
		FROM actions a
		JOIN messages m ON m.id = (a.parameters->>'brief_message_id')::bigint
		WHERE a.type IN ('agora/host.session.spawn', 'launch')
		  AND a.origin_thread_id = $1
		  AND a.parameters ? 'brief_message_id'
		  AND m.author_agent = $2
		  AND COALESCE(m.author_session, 0) = COALESCE($3::bigint, 0)
		  AND m.content = $4
		  AND m.deleted_at IS NULL
		ORDER BY a.id ASC
		LIMIT 1
	`, threadID, authorAgentID, authorSessionID, brief).Scan(&existingMsgID)
	if dupErr == nil && existingMsgID > 0 {
		return existingMsgID, nil
	}

	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			author_agent, author_session, content, summary, created_at
		)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7, $8)
		RETURNING id
	`, threadID, thOwner, thTeam, authorAgentID, authorSessionID, brief, nullableText(summary), now).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert launch brief message: %w", err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return msgID, nil
}

func (r *OrchestrationRepo) PostThreadSystemMessage(
	ctx context.Context,
	threadID int64,
	content, event string,
	eventData []byte,
	now time.Time,
) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner    *int64
		thTeam     *int64
		archivedAt *time.Time
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id, archived_at
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("lookup thread %d for system message: %w", threadID, err)
	}
	if archivedAt != nil {
		return 0, nil
	}
	if thTeam != nil {
		var show bool
		if content, eventData, show = domain.TeamThreadSystemLine(event, content, eventData); !show {
			return 0, nil
		}
	}

	var evPtr *string
	if trimmed := strings.TrimSpace(event); trimmed != "" {
		evPtr = &trimmed
	}
	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, threadID, thOwner, thTeam, content, evPtr, nullableJSON(eventData), now).Scan(&msgID); err != nil {
		return 0, fmt.Errorf("insert system message for thread %d: %w", threadID, err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return msgID, nil
}

func (r *OrchestrationRepo) LinkAvailabilityLiaison(ctx context.Context, availabilityID, sessionID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE availabilities
		SET liaison_session_id = $2
		WHERE id = $1
		  AND revoked_at IS NULL
		  AND (
		    liaison_session_id IS NULL
		    OR EXISTS (
		      SELECT 1 FROM sessions s
		      WHERE s.id = availabilities.liaison_session_id
		        AND s.ended_at IS NOT NULL
		    )
		  )
	`, availabilityID, sessionID); err != nil {
		return fmt.Errorf("link availability %d liaison session %d: %w", availabilityID, sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) AutoJoinSpawnedSession(
	ctx context.Context,
	threadID, agentID, sessionID int64,
	addedBy *int64,
	briefMessageID int64,
	systemContent string,
	eventData []byte,
	now time.Time,
) (bool, int64, error) {
	q := QuerierFromContext(ctx, r.pool)

	var (
		thOwner    *int64
		thTeam     *int64
		archivedAt *time.Time
	)
	if err := q.QueryRow(ctx, `
		SELECT owner_user_id, team_id, archived_at
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&thOwner, &thTeam, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, 0, nil
		}
		return false, 0, fmt.Errorf("lookup thread %d for auto-join: %w", threadID, err)
	}
	if archivedAt != nil {
		return false, 0, nil
	}

	// Keep reads_from = 0 so the spawned session can read prior thread history.
	// Seed thread_receipts instead to prevent historical push replay while still
	// delivering the launch brief.
	tag, err := q.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, added_by, reads_from)
		VALUES ($1, $2, $3, 'member', $4, $5, 0)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, threadID, agentID, sessionID, now, addedBy)
	if err != nil {
		return false, 0, fmt.Errorf("insert auto-joined participant for thread %d session %d: %w", threadID, sessionID, err)
	}
	if tag.RowsAffected() == 0 {
		return false, 0, nil
	}

	var receiptUpto int64
	if briefMessageID > 0 {
		receiptUpto = briefMessageID - 1
	} else {
		if err := q.QueryRow(ctx, `
			SELECT COALESCE(MAX(id), 0) FROM messages WHERE thread_id = $1
		`, threadID).Scan(&receiptUpto); err != nil {
			return false, 0, fmt.Errorf("lookup max message id for thread %d: %w", threadID, err)
		}
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
		VALUES ($1, $2, $3, $4, 'push')
		ON CONFLICT (session_id, thread_id) DO NOTHING
	`, sessionID, threadID, receiptUpto, now); err != nil {
		return false, 0, fmt.Errorf("seed thread receipt for spawned session %d thread %d: %w", sessionID, threadID, err)
	}

	// Rewind the new session's inbox message cursor just before the brief so
	// the brief itself is delivered while older messages remain skipped.
	if briefMessageID > 0 {
		if _, err := q.Exec(ctx, `
			UPDATE sessions
			SET inbox_msg_cursor = LEAST(inbox_msg_cursor, $2)
			WHERE id = $1
		`, sessionID, receiptUpto); err != nil {
			return false, 0, fmt.Errorf("rewind inbox cursor for spawned session %d: %w", sessionID, err)
		}
	}

	var msgID int64
	if err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, 'joined', $5, $6)
		RETURNING id
	`, threadID, thOwner, thTeam, systemContent, nullableJSON(eventData), now).Scan(&msgID); err != nil {
		return false, 0, fmt.Errorf("insert auto-join system message for thread %d: %w", threadID, err)
	}
	_, _ = q.Exec(ctx, `
		UPDATE threads
		SET last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1
	`, threadID, now)
	return true, msgID, nil
}

// GetLaunchApproval implements ports.LaunchApprovalRepository. Participation
// uses the same rule as MessagingRepo.FindParticipant: an agent-level row, or
// a row bound to the launching session.
func (r *OrchestrationRepo) GetLaunchApproval(ctx context.Context, messageID, launcherAgentID int64, launcherSessionID *int64) (domain.LaunchApproval, error) {
	out := domain.LaunchApproval{MessageID: messageID}
	if messageID <= 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var (
		agentType    *string
		authorUserID *int64
	)
	err := q.QueryRow(ctx, `
		WITH launcher AS (
			SELECT tp.joined_at
			FROM thread_participants tp
			JOIN messages m ON m.id = $1 AND tp.thread_id = m.thread_id
			WHERE tp.agent_id = $2
			  AND (tp.session_id IS NULL OR ($3::bigint IS NOT NULL AND tp.session_id = $3))
		)
		SELECT msg.thread_id, msg.created_at, msg.kind,
		       msg.author_session IS NOT NULL,
		       msg.deleted_at IS NOT NULL OR msg.archived_at IS NOT NULL,
		       msg.withdrawn_at IS NOT NULL,
		       a.agent_type, a.user_id,
		       EXISTS (SELECT 1 FROM launcher),
		       EXISTS (SELECT 1 FROM launcher l WHERE l.joined_at < msg.created_at),
		       EXISTS (SELECT 1 FROM max_level_approvals mla WHERE mla.message_id = msg.id)
		FROM messages msg
		LEFT JOIN agents a ON a.id = msg.author_agent
		WHERE msg.id = $1
	`, messageID, launcherAgentID, launcherSessionID).Scan(
		&out.ThreadID, &out.CreatedAt, &out.Kind, &out.AuthoredBySession,
		&out.Deleted, &out.Withdrawn,
		&agentType, &authorUserID,
		&out.LauncherIsParticipant, &out.LauncherJoinedBefore, &out.AlreadyUsed,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		return out, fmt.Errorf("load launch approval message %d: %w", messageID, err)
	}
	out.Found = true
	out.AuthorIsHuman = agentType != nil && domain.IsHumanAgentType(*agentType)
	if authorUserID != nil {
		out.AuthorUserID = *authorUserID
	}
	return out, nil
}

// ConsumeLaunchApproval implements ports.LaunchApprovalRepository: the
// primary key on max_level_approvals.message_id makes the spend single-use.
func (r *OrchestrationRepo) ConsumeLaunchApproval(ctx context.Context, messageID int64, purpose string, actionID, handoffID, agentID, sessionID *int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		INSERT INTO max_level_approvals (
			message_id, purpose, action_id, handoff_id,
			consumed_by_agent, consumed_by_session, consumed_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (message_id) DO NOTHING
	`, messageID, purpose, actionID, handoffID, agentID, sessionID, now)
	if err != nil {
		return false, fmt.Errorf("consume launch approval message %d: %w", messageID, err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *OrchestrationRepo) RecordArbitrationDecision(ctx context.Context, entry domain.ArbitrationAuditEntry) error {
	if entry.OwnerUserID <= 0 || r.pool == nil {
		return nil
	}
	q := QuerierFromContext(ctx, r.pool)
	snap := entry.QuotaSnapshot
	if len(snap) == 0 {
		snap = []byte("{}")
	}
	_, err := q.Exec(ctx, `
		INSERT INTO arbitration_audit_log (
			owner_user_id, kind, requested_level, chosen_tool, chosen_model,
			account_provider, reason, quota_snapshot
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
	`,
		entry.OwnerUserID,
		strings.TrimSpace(entry.Kind),
		strings.TrimSpace(entry.RequestedLevel),
		strings.TrimSpace(entry.ChosenTool),
		strings.TrimSpace(entry.ChosenModel),
		strings.TrimSpace(entry.AccountProvider),
		strings.TrimSpace(entry.Reason),
		string(snap),
	)
	if err != nil {
		return fmt.Errorf("record arbitration decision: %w", err)
	}
	return nil
}

// FailSpawnAction marks a spawn failed even after it was reported done: its
// first turn failed. False when it had already failed.
func (r *OrchestrationRepo) FailSpawnAction(ctx context.Context, actionID int64, result []byte, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE actions
		SET state = 'failed',
		    result = COALESCE(result, '{}'::jsonb) || $2::jsonb,
		    finished_at = $3
		WHERE id = $1
		  AND type IN ('agora/host.session.spawn', 'launch')
		  AND state IN ('requested', 'in_progress', 'done')
	`, actionID, result, now)
	if err != nil {
		return false, fmt.Errorf("fail spawn action %d: %w", actionID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// SessionHasWritten reports whether a session has written a message.
func (r *OrchestrationRepo) SessionHasWritten(ctx context.Context, sessionID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var written bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM messages WHERE author_session = $1 AND kind <> 'system')
	`, sessionID).Scan(&written); err != nil {
		return false, fmt.Errorf("messages of session %d: %w", sessionID, err)
	}
	return written, nil
}

// ThreadForWakeFailure returns the open thread that last moved among those of
// a session, or 0 when it has none or when one of them already says that the
// session cannot be woken and it has not written anywhere since.
func (r *OrchestrationRepo) ThreadForWakeFailure(ctx context.Context, sessionID int64) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var threadID int64
	err := q.QueryRow(ctx, `
		SELECT t.id
		FROM threads t
		JOIN thread_participants tp ON tp.thread_id = t.id AND tp.session_id = $1
		WHERE t.state = 'open' AND t.archived_at IS NULL
		  AND NOT EXISTS (
		      SELECT 1
		      FROM thread_participants mine
		      JOIN messages f ON f.thread_id = mine.thread_id
		      WHERE mine.session_id = $1
		        AND f.event = 'invited'
		        AND f.event_data->>'by' = 'wake_failed'
		        AND f.event_data->>'session_id' = ($1::bigint)::text
		        AND NOT EXISTS (
		            SELECT 1 FROM messages m
		            WHERE m.author_session = $1 AND m.created_at > f.created_at
		        )
		  )
		ORDER BY t.last_activity_at DESC NULLS LAST, t.id DESC
		LIMIT 1
	`, sessionID).Scan(&threadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("thread for wake failure of session %d: %w", sessionID, err)
	}
	return threadID, nil
}
