package postgres

// MessagingRepo core: struct, constructor, interface checks, team and availability
// access, and the shared row scan helpers.

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

// MessagingRepo implements ports.MessagingRepository backed by PostgreSQL.
type MessagingRepo struct {
	pool *pgxpool.Pool
}

var _ ports.MessagingRepository = (*MessagingRepo)(nil)

// NewMessagingRepo creates a MessagingRepo bound to pool.
func NewMessagingRepo(pool *pgxpool.Pool) *MessagingRepo {
	return &MessagingRepo{pool: pool}
}

func (r *MessagingRepo) ListUserTeamIDs(ctx context.Context, userID int64) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT tm.team_id
		FROM team_members tm
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		WHERE tm.user_id = $1
		  AND COALESCE(mb.role, 'member') <> 'guest'
		ORDER BY tm.team_id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list team IDs for user %d: %w", userID, err)
	}
	defer rows.Close()

	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan team ID: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team IDs: %w", err)
	}
	return out, nil
}

func (r *MessagingRepo) IsTeamMember(ctx context.Context, teamID, userID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM team_members tm
			JOIN teams team ON team.id = tm.team_id
			LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
			WHERE tm.team_id = $1 AND tm.user_id = $2 AND COALESCE(mb.role, 'member') <> 'guest'
		)
	`, teamID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check team membership (%d, %d): %w", teamID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveAvailability(ctx context.Context, agentID, teamID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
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
		)
	`, agentID, teamID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active availability (%d, %d): %w", agentID, teamID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveLiaisonAvailability(
	ctx context.Context,
	agentID, teamID int64,
	sessionID *int64,
	direction string,
) (bool, error) {
	if sessionID == nil || *sessionID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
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
			  AND av.liaison_session_id = $3
			  AND av.revoked_at IS NULL
			  AND (av.expires_at IS NULL OR av.expires_at > now())
			  AND COALESCE(mb.role, 'member') <> 'guest'
			  AND (
				$4 = '' OR $4 = 'any'
				OR ($4 = 'open' AND av.direction IN ('open', 'both'))
				OR ($4 = 'listen' AND av.direction IN ('listen', 'both'))
			  )
		)
	`, agentID, teamID, *sessionID, direction).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active liaison availability (%d, %d, %d): %w", agentID, teamID, *sessionID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) GetActiveListeningLiaison(
	ctx context.Context,
	agentID, teamID int64,
) (sessionID *int64, sessionCode, sessionRole string, ended, found bool, err error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		lsid     *int64
		sCode    *string
		sRole    *string
		sEndedAt *time.Time
	)
	qErr := q.QueryRow(ctx, `
		SELECT av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.agent_id = $1
		  AND av.team_id = $2
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > now())
		  AND av.direction IN ('listen', 'both')
		  AND COALESCE(mb.role, 'member') <> 'guest'
		LIMIT 1
	`, agentID, teamID).Scan(&lsid, &sCode, &sRole, &sEndedAt)
	if qErr != nil {
		if errors.Is(qErr, pgx.ErrNoRows) {
			return nil, "", "", false, false, nil
		}
		return nil, "", "", false, false, fmt.Errorf("get active listening liaison (%d, %d): %w", agentID, teamID, qErr)
	}
	if sCode != nil {
		sessionCode = *sCode
	}
	if sRole != nil {
		sessionRole = *sRole
	}
	return lsid, sessionCode, sessionRole, sEndedAt != nil, true, nil
}

func (r *MessagingRepo) ResolveTeamAvailabilityByID(
	ctx context.Context,
	availabilityID, teamID int64,
) (domain.Agent, string, *int64, string, string, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Agent
		resolvedMch string
		lsid        *int64
		sCode       *string
		sRole       *string
		sEndedAt    *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT a.id, a.machine_id, a.agent_type, a.name, a.repo,
		       COALESCE(a.user_id, m.owner_user_id), a.created_at, a.last_seen_at,
		       m.name, av.liaison_session_id, s.code, s.role, s.ended_at
		FROM availabilities av
		JOIN agents a ON a.id = av.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
		JOIN teams team ON team.id = tm.team_id
		LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		LEFT JOIN sessions s ON s.id = av.liaison_session_id
		WHERE av.id = $1
		  AND av.team_id = $2
		  AND av.revoked_at IS NULL
		  AND (av.expires_at IS NULL OR av.expires_at > now())
		  AND av.direction IN ('listen', 'both')
		  AND m.retired_at IS NULL
		  AND COALESCE(mb.role, 'member') <> 'guest'
		LIMIT 1
	`, availabilityID, teamID).Scan(
		&out.ID, &out.MachineID, &out.AgentType, &out.Name, &out.Repo,
		&out.UserID, &out.CreatedAt, &out.LastSeenAt,
		&resolvedMch, &lsid, &sCode, &sRole, &sEndedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Agent{}, "", nil, "", "", false, domain.ErrNotFound
		}
		return domain.Agent{}, "", nil, "", "", false, fmt.Errorf("resolve availability %d (team %d): %w", availabilityID, teamID, err)
	}
	code := ""
	if sCode != nil {
		code = *sCode
	}
	role := ""
	if sRole != nil {
		role = *sRole
	}
	return out, resolvedMch, lsid, code, role, sEndedAt != nil, nil
}

func (r *MessagingRepo) UserHasAdmittedAgentInThread(ctx context.Context, threadID, userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM threads t
			JOIN thread_participants tp ON tp.thread_id = t.id
			JOIN agents a ON a.id = tp.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE t.id = $1
			  AND a.agent_type NOT IN ('human', 'humain')
			  AND m.owner_user_id = $2
			  AND (
				(t.scope = 'personal' AND t.owner_user_id = $2)
				OR (
					t.scope = 'team'
					AND t.team_id IS NOT NULL
					AND tp.session_id IS NOT NULL
					AND EXISTS (
						SELECT 1
						FROM availabilities av
						JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = m.owner_user_id
						JOIN teams team ON team.id = tm.team_id
						LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
						WHERE av.agent_id = a.id
						  AND av.team_id = t.team_id
						  AND av.liaison_session_id = tp.session_id
						  AND av.revoked_at IS NULL
						  AND (av.expires_at IS NULL OR av.expires_at > now())
						  AND COALESCE(mb.role, 'member') <> 'guest'
					)
				)
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check admitted agent in thread (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) UserIsHumanParticipantInThread(ctx context.Context, threadID, userID int64) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM threads t
			JOIN thread_participants tp ON tp.thread_id = t.id
			JOIN agents a ON a.id = tp.agent_id
			WHERE t.id = $1
			  AND a.agent_type IN ('human', 'humain')
			  AND a.user_id = $2
			  AND (
				(t.scope = 'personal' AND t.owner_user_id = $2)
				OR (
					t.scope = 'team'
					AND t.team_id IS NOT NULL
					AND EXISTS (
						SELECT 1 FROM team_members tm
						WHERE tm.team_id = t.team_id AND tm.user_id = $2
					)
				)
			  )
		)
	`, threadID, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check human participant in thread (%d, %d): %w", threadID, userID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) HasActiveThreadAgentGrant(ctx context.Context, threadID, agentID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM thread_agent_grants g
			JOIN threads t ON t.id = g.thread_id
			WHERE g.thread_id = $1
			  AND g.agent_id = $2
			  AND g.revoked_at IS NULL
			  AND t.state = 'open'
		)
	`, threadID, agentID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active thread agent grant (%d, %d): %w", threadID, agentID, err)
	}
	return exists, nil
}

func (r *MessagingRepo) GrantThreadAgent(ctx context.Context, threadID, agentID, grantedBy int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		INSERT INTO thread_agent_grants (thread_id, agent_id, granted_by, granted_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (thread_id, agent_id) WHERE revoked_at IS NULL DO NOTHING
	`, threadID, agentID, grantedBy, at)
	if err != nil {
		return fmt.Errorf("grant thread agent (%d, %d): %w", threadID, agentID, err)
	}
	return nil
}

func (r *MessagingRepo) RevokeThreadAgentGrants(ctx context.Context, threadID int64, revokedBy *int64, at time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	_, err := q.Exec(ctx, `
		UPDATE thread_agent_grants
		SET revoked_at = $2, revoked_by = $3
		WHERE thread_id = $1 AND revoked_at IS NULL
	`, threadID, at, revokedBy)
	if err != nil {
		return fmt.Errorf("revoke thread agent grants (%d): %w", threadID, err)
	}
	return nil
}

func (r *MessagingRepo) UpsertTeamAvailability(
	ctx context.Context,
	agentID, teamID int64,
	direction string,
	grantedBy int64,
	liaisonSessionID *int64,
	at time.Time,
) error {
	q := QuerierFromContext(ctx, r.pool)
	if direction != "listen" && direction != "open" && direction != "both" {
		direction = "listen"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (agent_id, team_id) WHERE revoked_at IS NULL DO UPDATE
		SET direction = EXCLUDED.direction,
		    updated_at = EXCLUDED.granted_at,
		    liaison_session_id = COALESCE(EXCLUDED.liaison_session_id, availabilities.liaison_session_id)
	`, agentID, teamID, direction, grantedBy, at, liaisonSessionID)
	if err != nil {
		return fmt.Errorf("upsert team availability (%d, %d): %w", agentID, teamID, err)
	}
	return nil
}

const threadColumns = `
	id, type, subject, created_by, created_session, created_at,
	state, closed_at, closed_by, COALESCE(closed_reason, ''), COALESCE(conclusion, ''),
	reopened_at, archived_at, last_message_id, last_activity_at,
	mandate_mode, mandate_holder, mandate_since, mandate_session,
	refers_to, COALESCE(human_quote, ''), COALESCE(goal, ''),
	goal_reviewed_at, COALESCE(goal_reviewed_by, ''),
	scope, owner_user_id, team_id, team_visibility, access, creator_absent
`

const threadColumnsPrefixed = `
	t.id, t.type, t.subject, t.created_by, t.created_session, t.created_at,
	t.state, t.closed_at, t.closed_by, COALESCE(t.closed_reason, ''), COALESCE(t.conclusion, ''),
	t.reopened_at, t.archived_at, t.last_message_id, t.last_activity_at,
	t.mandate_mode, t.mandate_holder, t.mandate_since, t.mandate_session,
	t.refers_to, COALESCE(t.human_quote, ''), COALESCE(t.goal, ''),
	t.goal_reviewed_at, COALESCE(t.goal_reviewed_by, ''),
	t.scope, t.owner_user_id, t.team_id, t.team_visibility, t.access, t.creator_absent
`

func scanThread(row rowScanner) (domain.Thread, error) {
	var t domain.Thread
	err := row.Scan(
		&t.ID, &t.Type, &t.Subject, &t.CreatedBy, &t.CreatedSession, &t.CreatedAt,
		&t.State, &t.ClosedAt, &t.ClosedBy, &t.ClosedReason, &t.Conclusion,
		&t.ReopenedAt, &t.ArchivedAt, &t.LastMessageID, &t.LastActivityAt,
		&t.MandateMode, &t.MandateHolder, &t.MandateSince, &t.MandateSession,
		&t.RefersTo, &t.HumanQuote, &t.Goal,
		&t.GoalReviewedAt, &t.GoalReviewedBy,
		&t.Scope, &t.OwnerUserID, &t.TeamID, &t.TeamVisibility, &t.Access, &t.CreatorAbsent,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Thread{}, domain.ErrNotFound
		}
		return domain.Thread{}, fmt.Errorf("scan thread: %w", err)
	}
	return t, nil
}

const messageSelect = `
	SELECT msg.id, msg.thread_id, msg.owner_user_id, msg.team_id, msg.kind,
	       msg.author_agent, msg.author_session,
	       COALESCE(a.name, ''),
	       COALESCE(NULLIF(gw.name, ''), ''),
	       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN 'agora' ELSE m.name END, ''),
	       COALESCE(s.code, ''),
	       msg.caused_by_agent, msg.caused_by_session,
	       msg.content, COALESCE(msg.summary, ''),
	       msg.reply_to, msg.reply_to_defaulted,
	       COALESCE(msg.event, ''), msg.event_data, COALESCE(msg.display, ''),
	       msg.options, msg.recommended, msg.carrier,
	       msg.created_at, msg.deleted_at, COALESCE(msg.deleted_by, ''), COALESCE(msg.deleted_reason, ''),
	       msg.archived_at, COALESCE(msg.archived_by, ''), msg.withdrawn_at, COALESCE(msg.withdrawn_reason, '')
	FROM messages msg
	LEFT JOIN agents a ON a.id = msg.author_agent
	LEFT JOIN machines m ON m.id = a.machine_id
	LEFT JOIN sessions s ON s.id = msg.author_session
	LEFT JOIN gateways gw ON gw.agent_id = msg.author_agent AND gw.thread_id = msg.thread_id
`

func scanMessage(row rowScanner) (domain.Message, error) {
	var msg domain.Message
	err := row.Scan(
		&msg.ID, &msg.ThreadID, &msg.OwnerUserID, &msg.TeamID, &msg.Kind,
		&msg.AuthorAgent, &msg.AuthorSession,
		&msg.AuthorName, &msg.AuthorDisplayName, &msg.AuthorMachine, &msg.AuthorCode,
		&msg.CausedByAgent, &msg.CausedBySession,
		&msg.Content, &msg.Summary,
		&msg.ReplyTo, &msg.ReplyToDefaulted,
		&msg.Event, &msg.EventData, &msg.Display,
		&msg.Options, &msg.Recommended, &msg.Carrier,
		&msg.CreatedAt, &msg.DeletedAt, &msg.DeletedBy, &msg.DeletedReason,
		&msg.ArchivedAt, &msg.ArchivedBy, &msg.WithdrawnAt, &msg.WithdrawnReason,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Message{}, domain.ErrNotFound
		}
		return domain.Message{}, fmt.Errorf("scan message: %w", err)
	}
	return msg, nil
}

const wakeupSelect = `
	SELECT wk.id, wk.thread_id, wk.number, wk.body, wk.first_fire_at,
	       wk.interval_seconds, COALESCE(wk.days, ''), wk.ends_at, wk.next_fire_at,
	       wk.fire_count, wk.last_fired_at, wk.last_message_id, wk.last_delivered_count,
	       wk.set_by_agent, wk.set_by_session, a.name, m.name,
	       wk.set_at, wk.state, COALESCE(wk.end_reason, ''), wk.finished_at
	FROM wakeups wk
	JOIN agents a ON a.id = wk.set_by_agent
	JOIN machines m ON m.id = a.machine_id
`

func scanWakeup(row rowScanner) (domain.Wakeup, error) {
	var w domain.Wakeup
	err := row.Scan(
		&w.ID, &w.ThreadID, &w.Number, &w.Body, &w.FirstFireAt,
		&w.IntervalSeconds, &w.Days, &w.EndsAt, &w.NextFireAt,
		&w.FireCount, &w.LastFiredAt, &w.LastMessageID, &w.LastDeliveredCount,
		&w.SetByAgent, &w.SetBySession, &w.SetByName, &w.SetByMachine,
		&w.SetAt, &w.State, &w.EndReason, &w.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Wakeup{}, domain.ErrNotFound
		}
		return domain.Wakeup{}, fmt.Errorf("scan wakeup: %w", err)
	}
	return w, nil
}

// optStringScanner scans nullable TEXT columns into a plain Go string.
type optStringScanner struct {
	dst *string
}

func scanOptString(dst *string) *optStringScanner {
	return &optStringScanner{dst: dst}
}

func (s *optStringScanner) Scan(src any) error {
	if src == nil {
		*s.dst = ""
		return nil
	}
	switch v := src.(type) {
	case string:
		*s.dst = v
		return nil
	case []byte:
		*s.dst = string(v)
		return nil
	default:
		return fmt.Errorf("unsupported scan type %T for string", src)
	}
}
