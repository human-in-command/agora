package postgres

// MessagingRepo threads: creation, listing scopes, state transitions, goal and
// creator transfer.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (r *MessagingRepo) CreateThread(ctx context.Context, t domain.Thread) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	threadType := t.Type
	if threadType == "" {
		threadType = "closed"
	}
	state := t.State
	if state == "" {
		state = domain.ThreadStateOpen
	}
	mandateMode := t.MandateMode
	if mandateMode == "" {
		mandateMode = "floating"
	}
	teamVis := t.TeamVisibility
	if teamVis == "" {
		teamVis = "team"
	}
	access := t.Access
	if access == "" {
		access = domain.ThreadAccessInvitation
	}
	var (
		goalParam           any
		goalReviewedAtParam any
		goalReviewedByParam any
		quoteParam          any
	)
	if t.Goal != "" {
		goalParam = t.Goal
		if t.GoalReviewedAt != nil && !t.GoalReviewedAt.IsZero() {
			goalReviewedAtParam = t.GoalReviewedAt.UTC()
		} else if !t.CreatedAt.IsZero() {
			goalReviewedAtParam = t.CreatedAt.UTC()
		}
		if strings.TrimSpace(t.GoalReviewedBy) != "" {
			goalReviewedByParam = strings.TrimSpace(t.GoalReviewedBy)
		}
	}
	if t.HumanQuote != "" {
		quoteParam = t.HumanQuote
	}

	row := q.QueryRow(ctx, `
		INSERT INTO threads (
			type, subject, created_by, created_session, created_at,
			state, last_activity_at, mandate_mode, mandate_holder, mandate_since, mandate_session,
			refers_to, human_quote, goal, goal_reviewed_at, goal_reviewed_by,
			scope, owner_user_id, team_id, team_visibility,
			access, creator_absent
		)
		VALUES (
			$1, $2, $3, $4, $5,
			$6, $5, $7, $8, $9, $10,
			$11, $12, $13, $14, $15,
			$16, $17, $18, $19,
			$20, $21
		)
		RETURNING `+threadColumns,
		threadType, t.Subject, t.CreatedBy, t.CreatedSession, t.CreatedAt,
		state, mandateMode, t.MandateHolder, t.MandateSince, t.MandateSession,
		t.RefersTo, quoteParam, goalParam, goalReviewedAtParam, goalReviewedByParam,
		t.Scope, t.OwnerUserID, t.TeamID, teamVis,
		access, t.CreatorAbsent,
	)
	return scanThread(row)
}

func (r *MessagingRepo) GetThread(ctx context.Context, threadID int64) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	return scanThread(q.QueryRow(ctx, `SELECT `+threadColumns+` FROM threads WHERE id = $1`, threadID))
}

func (r *MessagingRepo) LockThread(ctx context.Context, threadID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	var lockedID int64
	if err := q.QueryRow(ctx, `SELECT id FROM threads WHERE id = $1 FOR UPDATE`, threadID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock thread %d: %w", threadID, err)
	}
	return nil
}

// threadListScopeWhere is the WHERE clause of the thread list (ListThreads, ListThreadIDs):
// the threads the caller may see, by state and, for a session, by participation. Parameters:
// $1 platform admin, $2 owner user, $3 team IDs, $4 agent, $5 state, $6 participant only,
// $7 participant session.
const threadListScopeWhere = `
		WHERE (
			(t.scope = 'personal' AND t.owner_user_id = $2)
			OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
				(COALESCE(t.team_visibility, 'team') = 'team' AND ($1::boolean OR t.team_id = ANY($3::bigint[])))
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN agents pa ON pa.id = tp.agent_id
					JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $2
					WHERE tp.thread_id = t.id
					  AND pa.agent_type IN ('human', 'humain')
					  AND pa.user_id = $2
				)
				OR EXISTS (
					SELECT 1
					FROM thread_participants tp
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
					  AND pm.owner_user_id = $2
					  AND tp.session_id IS NOT NULL
					  AND COALESCE(mb.role, 'member') <> 'guest'
				)
				OR ($4::bigint > 0 AND EXISTS (
					SELECT 1
					FROM thread_participants tp
					JOIN thread_agent_grants g ON g.thread_id = t.id AND g.agent_id = tp.agent_id AND g.revoked_at IS NULL
					WHERE tp.thread_id = t.id
					  AND tp.agent_id = $4
					  AND (tp.session_id IS NULL OR tp.session_id = $7)
					  AND t.state = 'open'
				))
			))
		)
		AND ($5::text = '' OR t.state = $5)
		AND (
			NOT $6::boolean
			OR (
				EXISTS (
					SELECT 1 FROM thread_participants tp
					WHERE tp.thread_id = t.id
					  AND tp.agent_id = $4
					  AND (tp.session_id IS NULL OR tp.session_id = $7)
				)
				AND (
					(t.scope = 'personal' AND t.owner_user_id = $2)
					OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
						($7::bigint > 0 AND EXISTS (
							SELECT 1
							FROM availabilities av
							JOIN agents a ON a.id = av.agent_id
							JOIN machines m ON m.id = a.machine_id
							JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
							JOIN teams team ON team.id = tm.team_id
							LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
							WHERE av.agent_id = $4
							  AND av.team_id = t.team_id
							  AND av.liaison_session_id = $7
							  AND av.revoked_at IS NULL
							  AND (av.expires_at IS NULL OR av.expires_at > now())
							  AND COALESCE(mb.role, 'member') <> 'guest'
						))
						OR EXISTS (
							SELECT 1 FROM thread_agent_grants g
							WHERE g.thread_id = t.id AND g.agent_id = $4 AND g.revoked_at IS NULL AND t.state = 'open'
						)
					))
				)
			)
		)
`

// ListThreadIDs returns the IDs of every thread the filter's caller may see (the thread
// list's scope and state; limit and cursors ignored), in the list's order.
func (r *MessagingRepo) ListThreadIDs(ctx context.Context, filter domain.ThreadFilter) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	teamIDs := filter.TeamIDs
	if teamIDs == nil {
		teamIDs = []int64{}
	}
	rows, err := q.Query(ctx, `SELECT t.id FROM threads t `+threadListScopeWhere+`
		ORDER BY t.last_activity_at DESC, t.id DESC`,
		filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list thread ids: %w", err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan thread id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread ids: %w", err)
	}
	return ids, nil
}

func (r *MessagingRepo) ListThreads(ctx context.Context, filter domain.ThreadFilter) ([]domain.Thread, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	limit := filter.Limit
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax+1 {
		limit = apiv3.PageLimitMax + 1
	}
	teamIDs := filter.TeamIDs
	if teamIDs == nil {
		teamIDs = []int64{}
	}

	var total int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM threads t `+threadListScopeWhere,
		filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count threads: %w", err)
	}

	var (
		afterAt  *time.Time
		beforeAt *time.Time
	)
	if filter.AfterID > 0 {
		var ts time.Time
		if err := q.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, filter.AfterID).Scan(&ts); err == nil {
			afterAt = &ts
		}
	}
	if filter.BeforeID > 0 {
		var ts time.Time
		if err := q.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, filter.BeforeID).Scan(&ts); err == nil {
			beforeAt = &ts
		}
	}

	rows, err := q.Query(ctx, `
		SELECT `+threadColumnsPrefixed+`
		FROM threads t
		`+threadListScopeWhere+`
		  AND (
			$8::bigint = 0
			OR ($9::timestamptz IS NOT NULL AND (t.last_activity_at, t.id) < ($9, $8))
			OR ($9::timestamptz IS NULL AND t.id < $8)
		  )
		  AND (
			$10::bigint = 0
			OR ($11::timestamptz IS NOT NULL AND (t.last_activity_at, t.id) < ($11, $10))
			OR ($11::timestamptz IS NULL AND t.id < $10)
		  )
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $12
	`, filter.PlatformAdmin, filter.OwnerUserID, teamIDs, filter.AgentID, filter.State,
		filter.ParticipantOnly, filter.ParticipantSessionID,
		filter.AfterID, afterAt, filter.BeforeID, beforeAt, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list threads: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Thread, 0)
	for rows.Next() {
		item, err := scanThread(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate threads: %w", err)
	}
	return out, total, nil
}

func (r *MessagingRepo) UpdateThreadLastActivity(ctx context.Context, threadID int64, lastMessageID *int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE threads
		SET last_message_id = COALESCE($2, last_message_id),
		    last_activity_at = GREATEST(last_activity_at, $3)
		WHERE id = $1
	`, threadID, lastMessageID, at)
	if err != nil {
		return fmt.Errorf("update thread %d last activity: %w", threadID, err)
	}
	return nil
}

func (r *MessagingRepo) CloseThread(ctx context.Context, threadID int64, closedByAgentID int64, reason, conclusion string, at time.Time) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		UPDATE threads
		SET state = 'closed',
		    closed_at = $2,
		    closed_by = $3,
		    closed_reason = $4,
		    conclusion = $5,
		    last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1 AND state = 'open'
		RETURNING `+threadColumns,
		threadID, at, closedByAgentID, reason, conclusion,
	)
	updated, err := scanThread(row)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Thread{}, lostThreadTransition(ctx, q, threadID, domain.ThreadStateClosed)
	}
	return updated, err
}

func (r *MessagingRepo) ReopenThread(ctx context.Context, threadID int64, at time.Time) (domain.Thread, error) {
	q := QuerierFromContext(ctx, r.pool)
	row := q.QueryRow(ctx, `
		UPDATE threads
		SET state = 'open',
		    closed_at = NULL,
		    closed_by = NULL,
		    closed_reason = NULL,
		    reopened_at = $2,
		    last_activity_at = GREATEST(last_activity_at, $2)
		WHERE id = $1 AND state = 'closed'
		RETURNING `+threadColumns,
		threadID, at,
	)
	updated, err := scanThread(row)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Thread{}, lostThreadTransition(ctx, q, threadID, domain.ThreadStateOpen)
	}
	return updated, err
}

// lostThreadTransition resolves a guarded state transition that matched no row:
// the thread is gone (ErrNotFound) or its state changed since the caller
// validated it, in which case the re-read state is turned into the matching
// 409 refusal instead of overwriting the newer state.
func lostThreadTransition(ctx context.Context, q Querier, threadID int64, target string) error {
	var current string
	err := q.QueryRow(ctx, `SELECT state FROM threads WHERE id = $1`, threadID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("re-read state of thread %d: %w", threadID, err)
	}
	return domain.RefuseLostThreadTransition(current, target)
}

func (r *MessagingRepo) ApplyThreadGoal(ctx context.Context, in ports.ApplyThreadGoalInput) (int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	var reviewedByParam any
	if rb := strings.TrimSpace(in.ReviewedBy); rb != "" {
		rb = domain.TruncateRunes(rb, 120)
		reviewedByParam = rb
	}

	var sysMsgID int64
	err := q.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, team_id, kind,
			caused_by_agent, caused_by_session,
			content, event, event_data, created_at
		)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, 'goal', $7, $8)
		RETURNING id
	`, in.ThreadID, in.OwnerUserID, in.TeamID, in.CausedByAgent, in.CausedBySession, in.SystemContent, in.SystemEventData, in.ReviewedAt).Scan(&sysMsgID)
	if err != nil {
		return 0, fmt.Errorf("insert goal system message for thread %d: %w", in.ThreadID, err)
	}

	if in.BumpLastActivity {
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET goal = $1,
			    goal_reviewed_at = $2,
			    goal_reviewed_by = $3,
			    last_message_id = $4,
			    last_activity_at = $5
			WHERE id = $6
		`, in.Goal, in.ReviewedAt, reviewedByParam, sysMsgID, in.ReviewedAt, in.ThreadID); err != nil {
			return 0, fmt.Errorf("update thread goal %d: %w", in.ThreadID, err)
		}
	} else {
		// Silent confirmation advances last_message_id so page reloads include the
		// trace line, while leaving last_activity_at intact so dormant threads do
		// not jump to the top of lists or welcome sheets.
		if _, err := q.Exec(ctx, `
			UPDATE threads
			SET goal_reviewed_at = $1,
			    goal_reviewed_by = $2,
			    last_message_id = $3
			WHERE id = $4
		`, in.ReviewedAt, reviewedByParam, sysMsgID, in.ThreadID); err != nil {
			return 0, fmt.Errorf("confirm thread goal %d: %w", in.ThreadID, err)
		}
	}
	return sysMsgID, nil
}

// TransferThreadCreator reassigns thread ownership to the chosen successor row
// and promotes that participant's role to creator.
func (r *MessagingRepo) TransferThreadCreator(ctx context.Context, threadID, newAgentID int64, newSessionID *int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET created_by = $2,
		    created_session = $3
		WHERE id = $1
	`, threadID, newAgentID, newSessionID); err != nil {
		return fmt.Errorf("transfer creator on thread %d: %w", threadID, err)
	}
	if _, err := q.Exec(ctx, `
		UPDATE thread_participants
		SET role = $4
		WHERE thread_id = $1
		  AND agent_id = $2
		  AND session_id IS NOT DISTINCT FROM $3
	`, threadID, newAgentID, newSessionID, domain.ParticipantRoleCreator); err != nil {
		return fmt.Errorf("promote successor role on thread %d: %w", threadID, err)
	}
	return nil
}

// ClearThreadMandate lifts the active mandate on a thread, resetting it to
// floating mode so the fixed-mandate check constraint remains satisfied.
func (r *MessagingRepo) ClearThreadMandate(ctx context.Context, threadID int64) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE threads
		SET mandate_holder = NULL,
		    mandate_session = NULL,
		    mandate_since = NULL,
		    mandate_mode = 'floating'
		WHERE id = $1
	`, threadID); err != nil {
		return fmt.Errorf("clear mandate on thread %d: %w", threadID, err)
	}
	return nil
}
