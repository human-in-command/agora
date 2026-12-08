package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.WelcomeRepository = (*SessionRepo)(nil)

func (r *SessionRepo) GetWelcomeSessionExtras(ctx context.Context, sessionID int64) (ports.WelcomeSessionExtras, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out ports.WelcomeSessionExtras
	err := q.QueryRow(ctx, `
		SELECT s.relaunch_of,
		       prev.code,
		       prev.role,
		       s.push_paused_at,
		       s.shell,
		       s.capabilities,
		       s.installation_id,
		       s.repository_id,
		       s.inbox_msg_cursor,
		       s.inbox_bc_cursor,
		       s.deliverer,
		       s.deliverer_at,
		       m.system,
		       EXISTS (
		           SELECT 1 FROM availabilities av
		           WHERE av.liaison_session_id = s.id AND av.revoked_at IS NULL
		       ) AS is_liaison
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions prev ON prev.id = s.relaunch_of
		WHERE s.id = $1
	`, sessionID).Scan(
		&out.RelaunchOf,
		&out.RelaunchOfCode,
		&out.RelaunchOfRole,
		&out.PushPausedAt,
		&out.Shell,
		&out.SessionCapabilities,
		&out.InstallationID,
		&out.RepositoryID,
		&out.InboxMsgCursor,
		&out.InboxBCCursor,
		&out.Deliverer,
		&out.DelivererAt,
		&out.MachineSystem,
		&out.IsLiaison,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.WelcomeSessionExtras{}, domain.ErrNotFound
		}
		return ports.WelcomeSessionExtras{}, fmt.Errorf("welcome session extras %d: %w", sessionID, err)
	}
	return out, nil
}

func (r *SessionRepo) GetInstallationCapabilities(ctx context.Context, machineID int64, tool string) ([]byte, error) {
	if machineID <= 0 || strings.TrimSpace(tool) == "" {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var raw []byte
	err := q.QueryRow(ctx, `
		SELECT capabilities
		FROM installations
		WHERE machine_id = $1 AND tool = $2
	`, machineID, tool).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("installation capabilities (%d, %s): %w", machineID, tool, err)
	}
	return raw, nil
}

func (r *SessionRepo) GetAttachedLaunchAction(ctx context.Context, sessionID, agentID int64) (*ports.WelcomeLaunchAction, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out           ports.WelcomeLaunchAction
		originSubject *string
	)
	err := q.QueryRow(ctx, `
		SELECT act.id,
		       act.requester_handle,
		       act.origin_thread_id,
		       t.subject,
		       CASE
		           WHEN act.origin_thread_id IS NULL THEN FALSE
		           ELSE EXISTS (
		               SELECT 1 FROM thread_participants tp
		               WHERE tp.thread_id = act.origin_thread_id
		                 AND tp.agent_id = $2
		                 AND (tp.session_id IS NULL OR tp.session_id = $1)
		           )
		       END AS is_participant,
		       act.parameters
		FROM actions act
		LEFT JOIN threads t ON t.id = act.origin_thread_id
		WHERE act.target_session_id = $1
		  AND act.type IN ('launch', 'lancement', 'spawn', 'agora/host.session.spawn')
		ORDER BY act.id DESC
		LIMIT 1
	`, sessionID, agentID).Scan(
		&out.ActionID,
		&out.RequesterHandle,
		&out.OriginThreadID,
		&originSubject,
		&out.IsParticipant,
		&out.Parameters,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("attached launch action for session %d: %w", sessionID, err)
	}
	if originSubject != nil {
		out.OriginSubject = *originSubject
	}
	return &out, nil
}

func (r *SessionRepo) ListAcceptedInvitations(ctx context.Context, sessionID int64) ([]domain.WelcomeInvitation, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT pi.thread_id, t.subject, pi.created_at, pi.invited_by_label
		FROM pending_invitations pi
		JOIN threads t ON t.id = pi.thread_id
		WHERE pi.session_id = $1 AND pi.state = 'accepted'
		ORDER BY pi.created_at ASC, pi.id ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("accepted invitations for session %d: %w", sessionID, err)
	}
	defer rows.Close()

	out := make([]domain.WelcomeInvitation, 0)
	for rows.Next() {
		var item domain.WelcomeInvitation
		if err := rows.Scan(&item.ThreadID, &item.Subject, &item.Since, &item.InvitedBy); err != nil {
			return nil, fmt.Errorf("scan accepted invitation: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate accepted invitations: %w", err)
	}
	return out, nil
}

func (r *SessionRepo) ListWelcomeOpenThreads(ctx context.Context, agentID, sessionID int64, limit int, briefExclude map[int64]int64) ([]ports.WelcomeOpenThreadRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = domain.WelcomeScanThreads
	}
	rows, err := q.Query(ctx, `
		SELECT t.id, t.subject, t.type, t.last_activity_at,
		       t.goal, t.mandate_holder, t.mandate_session, t.mandate_mode,
		       p.reads_from, p.session_id AS my_session,
		       COALESCE(ma.name, ''), COALESCE(mm.name, ''), COALESCE(mm.owner_user_id, 0)
		FROM threads t
		JOIN thread_participants p
		  ON p.thread_id = t.id
		 AND p.agent_id = $1
		 AND (p.session_id IS NULL OR p.session_id = $2)
		JOIN agents ca ON ca.id = $1
		LEFT JOIN machines cm ON cm.id = ca.machine_id
		LEFT JOIN agents ma ON ma.id = t.mandate_holder
		LEFT JOIN machines mm ON mm.id = ma.machine_id
		WHERE t.state = 'open'
		  AND t.archived_at IS NULL
		  AND (
		      (t.scope = 'personal' AND (t.owner_user_id IS NULL OR t.owner_user_id = COALESCE(ca.user_id, cm.owner_user_id)))
		      OR (t.scope = 'team' AND t.team_id IS NOT NULL AND (
		          (ca.agent_type IN ('human', 'humain') AND EXISTS (
		              SELECT 1 FROM team_members tm
		              WHERE tm.team_id = t.team_id AND tm.user_id = COALESCE(ca.user_id, cm.owner_user_id)
		          ))
		          OR ($2::bigint > 0 AND EXISTS (
		              SELECT 1
		              FROM availabilities av
		              JOIN team_members tm ON tm.team_id = av.team_id AND tm.user_id = cm.owner_user_id
		              JOIN teams team ON team.id = tm.team_id
		              LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
		              WHERE av.agent_id = $1
		                AND av.team_id = t.team_id
		                AND av.liaison_session_id = $2
		                AND av.revoked_at IS NULL
		                AND (av.expires_at IS NULL OR av.expires_at > now())
		                AND COALESCE(mb.role, 'member') <> 'guest'
		          ))
		          OR EXISTS (
		              SELECT 1 FROM thread_agent_grants g
		              WHERE g.thread_id = t.id AND g.agent_id = $1 AND g.revoked_at IS NULL
		          )
		      ))
		  )
		  AND NOT (
		      p.session_id IS NULL AND EXISTS (
		          SELECT 1 FROM thread_participants q2
		          WHERE q2.thread_id = t.id AND q2.agent_id = p.agent_id AND q2.session_id = $2
		      )
		  )
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $3
	`, agentID, sessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("welcome open threads: %w", err)
	}
	defer rows.Close()

	type threadMeta struct {
		row       ports.WelcomeOpenThreadRow
		readsFrom int64
		mySession *int64
	}
	var list []threadMeta
	for rows.Next() {
		var m threadMeta
		if err := rows.Scan(
			&m.row.ID, &m.row.Subject, &m.row.Type, &m.row.LastActivityAt,
			&m.row.Goal, &m.row.MandateHolder, &m.row.MandateSession, &m.row.MandateMode,
			&m.readsFrom, &m.mySession,
			&m.row.HolderName, &m.row.HolderMachine, &m.row.HolderOwnerID,
		); err != nil {
			return nil, fmt.Errorf("scan welcome open thread: %w", err)
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate welcome open threads: %w", err)
	}

	out := make([]ports.WelcomeOpenThreadRow, 0, len(list))
	for _, m := range list {
		var excludeID *int64
		if briefExclude != nil {
			if eid, ok := briefExclude[m.row.ID]; ok && eid > 0 {
				v := eid
				excludeID = &v
			}
		}
		unrecv, err := r.countThreadUnreceived(ctx, q, agentID, m.row.ID, m.readsFrom, m.mySession, excludeID)
		if err != nil {
			return nil, err
		}
		m.row.Unreceived = unrecv

		if m.row.Goal != nil && *m.row.Goal != "" {
			goalAt, msgsSince, err := r.getThreadGoalState(ctx, q, m.row.ID)
			if err != nil {
				return nil, err
			}
			m.row.GoalAt = goalAt
			m.row.MessagesSince = msgsSince
		}
		out = append(out, m.row)
	}
	return out, nil
}

func (r *SessionRepo) countThreadUnreceived(ctx context.Context, q Querier, agentID, threadID, readsFrom int64, mySession, excludeID *int64) (int, error) {
	var n int
	if mySession != nil {
		err := q.QueryRow(ctx, `
			SELECT COUNT(*)::int
			FROM messages m
			WHERE m.thread_id = $1
			  AND m.id >= $2
			  AND m.kind <> 'system'
			  AND m.deleted_at IS NULL
			  AND m.archived_at IS NULL
			  AND (m.author_session IS NULL OR m.author_session <> $3)
			  AND (m.author_agent <> $4 OR m.created_at >= (SELECT started_at FROM sessions WHERE id = $3))
			  AND m.id > COALESCE((SELECT tr.received_upto FROM thread_receipts tr WHERE tr.session_id = $3 AND tr.thread_id = $1), 0)
			  AND ($5::bigint IS NULL OR m.id <> $5)
		`, threadID, readsFrom, *mySession, agentID, excludeID).Scan(&n)
		if err != nil {
			return 0, fmt.Errorf("count session unreceived for thread %d: %w", threadID, err)
		}
		return n, nil
	}
	err := q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM messages m
		WHERE m.thread_id = $1
		  AND m.id >= $2
		  AND m.kind <> 'system'
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND m.author_agent <> $3
		  AND m.id > COALESCE((
		      SELECT MAX(tr.received_upto)
		      FROM thread_receipts tr
		      JOIN sessions s ON s.id = tr.session_id
		      WHERE s.agent_id = $3 AND tr.thread_id = $1
		  ), 0)
	`, threadID, readsFrom, agentID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count agent unreceived for thread %d: %w", threadID, err)
	}
	return n, nil
}

func (r *SessionRepo) getThreadGoalState(ctx context.Context, q Querier, threadID int64) (*time.Time, int, error) {
	var (
		goalID *int64
		goalAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT id, created_at
		FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'goal'
		ORDER BY id DESC
		LIMIT 1
	`, threadID).Scan(&goalID, &goalAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, nil
		}
		return nil, 0, fmt.Errorf("thread %d goal state: %w", threadID, err)
	}
	if goalID == nil {
		return goalAt, 0, nil
	}
	var msgsSince int
	err = q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM messages
		WHERE thread_id = $1
		  AND id > $2
		  AND kind <> 'system'
		  AND deleted_at IS NULL
		  AND archived_at IS NULL
	`, threadID, *goalID).Scan(&msgsSince)
	if err != nil {
		return nil, 0, fmt.Errorf("thread %d messages since goal: %w", threadID, err)
	}
	return goalAt, msgsSince, nil
}

func (r *SessionRepo) ListAndMarkWelcomeRequests(ctx context.Context, agentID, sessionID int64, limit int, effectiveMode string, now time.Time) ([]domain.WelcomeRequestItem, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = domain.WelcomeShownMarks
	}
	if effectiveMode != "push" && effectiveMode != "poll" {
		effectiveMode = "poll"
	}

	var total int
	err := q.QueryRow(ctx, `
		SELECT COUNT(DISTINCT m.id)::int
		FROM request_statuses rs
		JOIN messages m ON m.id = rs.message_id
		JOIN threads t ON t.id = m.thread_id
		WHERE rs.agent_id = $1
		  AND (rs.session_id IS NULL OR rs.session_id = $2)
		  AND rs.done_at IS NULL
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND t.state = 'open'
	`, agentID, sessionID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count welcome requests: %w", err)
	}
	if total == 0 {
		return []domain.WelcomeRequestItem{}, 0, nil
	}

	rows, err := q.Query(ctx, `
		SELECT m.id,
		       m.thread_id,
		       t.subject,
		       COALESCE(a.id, 0),
		       COALESCE(a.agent_type, ''),
		       COALESCE(NULLIF(au.display_name, ''), au.login, ''),
		       CASE
		         WHEN a.id IS NULL THEN 'Agora'
		         WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
		         WHEN COALESCE(a.user_id, am.owner_user_id) IS NULL
		           OR COALESCE(va.user_id, vm.owner_user_id) IS NULL
		           OR COALESCE(a.user_id, am.owner_user_id) = COALESCE(va.user_id, vm.owner_user_id)
		           THEN COALESCE(a.name || '@' || am.name, a.name)
		         ELSE a.name
		       END AS author_handle,
		       (
		         COALESCE(a.user_id, am.owner_user_id) IS NOT NULL
		         AND COALESCE(va.user_id, vm.owner_user_id) IS NOT NULL
		         AND COALESCE(a.user_id, am.owner_user_id) <> COALESCE(va.user_id, vm.owner_user_id)
		       ) AS is_external,
		       m.created_at,
		       rs.id AS rs_id,
		       rs.received_at,
		       rs.received_mode,
		       rs.started_at,
		       rs.eta_minutes
		FROM request_statuses rs
		JOIN messages m ON m.id = rs.message_id
		JOIN threads t ON t.id = m.thread_id
		JOIN agents va ON va.id = $1
		LEFT JOIN machines vm ON vm.id = va.machine_id
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines am ON am.id = a.machine_id
		LEFT JOIN users au ON au.id = COALESCE(a.user_id, am.owner_user_id)
		WHERE rs.agent_id = $1
		  AND (rs.session_id IS NULL OR rs.session_id = $2)
		  AND rs.done_at IS NULL
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		ORDER BY m.created_at ASC, m.id ASC
		LIMIT $3
	`, agentID, sessionID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list welcome requests: %w", err)
	}
	defer rows.Close()

	type rawReq struct {
		item          domain.WelcomeRequestItem
		authorAgentID int64
		authorType    string
		authorOwner   string
		rsID          int64
		startedAt     *time.Time
	}
	var raw []rawReq
	var msgIDs []int64
	var foreignAuthorIDs []int64
	for rows.Next() {
		var rr rawReq
		if err := rows.Scan(
			&rr.item.ID,
			&rr.item.Thread.ID,
			&rr.item.Thread.Subject,
			&rr.authorAgentID,
			&rr.authorType,
			&rr.authorOwner,
			&rr.item.From,
			&rr.item.External,
			&rr.item.CreatedAt,
			&rr.rsID,
			&rr.item.ReceivedAt,
			&rr.item.ReceivedMode,
			&rr.startedAt,
			&rr.item.ETAMinutes,
		); err != nil {
			return nil, 0, fmt.Errorf("scan welcome request: %w", err)
		}
		if rr.item.External && rr.authorAgentID > 0 && !domain.IsHumanAgentType(rr.authorType) && !domain.IsGuestAgentType(rr.authorType) {
			foreignAuthorIDs = append(foreignAuthorIDs, rr.authorAgentID)
		}
		rr.item.Ago = domain.WelcomeAgo(rr.item.CreatedAt, now)
		raw = append(raw, rr)
		msgIDs = append(msgIDs, rr.item.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate welcome requests: %w", err)
	}
	if len(foreignAuthorIDs) > 0 {
		pubNames := resolvePublicAgentNames(ctx, q, foreignAuthorIDs, nil)
		for i := range raw {
			rr := &raw[i]
			if rr.item.External && rr.authorAgentID > 0 && !domain.IsHumanAgentType(rr.authorType) && !domain.IsGuestAgentType(rr.authorType) {
				if pn, ok := pubNames[rr.authorAgentID]; ok {
					rr.item.From = pn.Name
				} else {
					rr.item.From = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
						OwnerDisplayName: rr.authorOwner,
						AgentType:        rr.authorType,
					}).Name
				}
			}
		}
	}

	// Mark listed requests as received (first receipt wins).
	if len(msgIDs) > 0 {
		_, err = q.Exec(ctx, `
			UPDATE request_statuses
			SET received_at = COALESCE(received_at, $4),
			    received_mode = COALESCE(received_mode, $5),
			    received_session = COALESCE(received_session, $2)
			WHERE message_id = ANY($1)
			  AND agent_id = $3
			  AND (session_id IS NULL OR session_id = $2)
			  AND received_at IS NULL
		`, msgIDs, sessionID, agentID, now, effectiveMode)
		if err != nil {
			return nil, 0, fmt.Errorf("mark welcome requests received: %w", err)
		}
	}

	out := make([]domain.WelcomeRequestItem, 0, len(raw))
	for _, rr := range raw {
		if rr.item.ReceivedAt == nil {
			t := now
			m := effectiveMode
			rr.item.ReceivedAt = &t
			rr.item.ReceivedMode = &m
		}
		switch {
		case rr.startedAt != nil:
			rr.item.State = "in_progress"
		case rr.item.ReceivedAt != nil:
			rr.item.State = "received"
		default:
			rr.item.State = "pending"
		}
		out = append(out, rr.item)
	}
	return out, total, nil
}

func (r *SessionRepo) ListAndMarkWelcomeBreadcrumbs(ctx context.Context, agentID, sessionID int64, limit int, effectiveMode string, now time.Time) ([]domain.WelcomeBreadcrumbItem, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = domain.WelcomeShownMarks
	}
	if effectiveMode != "push" && effectiveMode != "poll" {
		effectiveMode = "poll"
	}

	var total int
	err := q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM breadcrumbs b
		WHERE b.to_agent = $1
		  AND (b.to_session IS NULL OR b.to_session = $2)
		  AND b.received_at IS NULL
	`, agentID, sessionID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count welcome breadcrumbs: %w", err)
	}
	if total == 0 {
		return []domain.WelcomeBreadcrumbItem{}, 0, nil
	}

	rows, err := q.Query(ctx, `
		SELECT b.id, b.kind, b.thread_id, b.line, b.created_at
		FROM breadcrumbs b
		WHERE b.to_agent = $1
		  AND (b.to_session IS NULL OR b.to_session = $2)
		  AND b.received_at IS NULL
		ORDER BY b.id ASC
		LIMIT $3
	`, agentID, sessionID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list welcome breadcrumbs: %w", err)
	}
	defer rows.Close()

	out := make([]domain.WelcomeBreadcrumbItem, 0)
	var ids []int64
	var maxID int64
	for rows.Next() {
		var item domain.WelcomeBreadcrumbItem
		if err := rows.Scan(&item.ID, &item.Kind, &item.ThreadID, &item.Line, &item.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan welcome breadcrumb: %w", err)
		}
		out = append(out, item)
		ids = append(ids, item.ID)
		if item.ID > maxID {
			maxID = item.ID
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate welcome breadcrumbs: %w", err)
	}

	if len(ids) > 0 {
		if _, err := q.Exec(ctx, `
			UPDATE breadcrumbs
			SET received_at = COALESCE(received_at, $2),
			    received_mode = COALESCE(received_mode, $3)
			WHERE id = ANY($1)
			  AND received_at IS NULL
		`, ids, now, effectiveMode); err != nil {
			return nil, 0, fmt.Errorf("mark welcome breadcrumbs received: %w", err)
		}
		// Advance only inbox_bc_cursor (never backwards); inbox_msg_cursor stays untouched.
		if _, err := q.Exec(ctx, `
			UPDATE sessions
			SET inbox_bc_cursor = GREATEST(inbox_bc_cursor, $2)
			WHERE id = $1
		`, sessionID, maxID); err != nil {
			return nil, 0, fmt.Errorf("advance session %d breadcrumb cursor: %w", sessionID, err)
		}
	}
	return out, total, nil
}

func (r *SessionRepo) CountInboxPending(ctx context.Context, agentID, sessionID int64, startedAt time.Time) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var msgCursor, bcCursor int64
	if err := q.QueryRow(ctx, `
		SELECT inbox_msg_cursor, inbox_bc_cursor
		FROM sessions
		WHERE id = $1
	`, sessionID).Scan(&msgCursor, &bcCursor); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("read session cursors %d: %w", sessionID, err)
	}

	var pendingMsgs int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM messages m
		JOIN thread_participants tp
		  ON tp.thread_id = m.thread_id
		 AND tp.agent_id = $1
		 AND (tp.session_id IS NULL OR tp.session_id = $2)
		JOIN threads t ON t.id = m.thread_id
		WHERE m.id > $3
		  AND m.id >= tp.reads_from
		  AND m.deleted_at IS NULL
		  AND m.archived_at IS NULL
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		  AND (m.author_session IS NULL OR m.author_session <> $2)
		  AND (m.author_agent IS NULL OR m.author_agent <> $1 OR m.created_at >= $4)
`+notSilentSystemMessageSQL, agentID, sessionID, msgCursor, startedAt).Scan(&pendingMsgs); err != nil {
		return 0, fmt.Errorf("count pending inbox messages: %w", err)
	}

	var pendingBC int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*)::int
		FROM breadcrumbs b
		WHERE b.to_agent = $1
		  AND (b.to_session IS NULL OR b.to_session = $2)
		  AND b.id > $3
		  AND b.received_at IS NULL
	`, agentID, sessionID, bcCursor).Scan(&pendingBC); err != nil {
		return 0, fmt.Errorf("count pending inbox breadcrumbs: %w", err)
	}

	return pendingMsgs + pendingBC, nil
}

func (r *SessionRepo) GetOwnerHuman(ctx context.Context, ownerUserID int64) (domain.WelcomeAskHuman, error) {
	if ownerUserID <= 0 {
		return domain.WelcomeAskHuman{}, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	var (
		name        string
		machineName string
		displayName *string
	)
	err := q.QueryRow(ctx, `
		SELECT a.name, m.name, u.display_name
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users u ON u.id = COALESCE(a.user_id, m.owner_user_id)
		WHERE a.agent_type = 'human'
		  AND (a.user_id = $1 OR m.owner_user_id = $1)
		ORDER BY a.id ASC
		LIMIT 1
	`, ownerUserID).Scan(&name, &machineName, &displayName)
	if err == nil {
		h := name + "@agora"
		if machineName != "" && machineName != "agora" {
			h = name + "@" + machineName
		}
		n := name
		if displayName != nil && strings.TrimSpace(*displayName) != "" {
			n = strings.TrimSpace(*displayName)
		}
		return domain.WelcomeAskHuman{Handle: &h, Name: &n}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.WelcomeAskHuman{}, fmt.Errorf("owner human agent for user %d: %w", ownerUserID, err)
	}

	// Fallback to the owner's user row if no human agent row exists yet.
	var login string
	err = q.QueryRow(ctx, `SELECT login, display_name FROM users WHERE id = $1`, ownerUserID).Scan(&login, &displayName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.WelcomeAskHuman{}, nil
		}
		return domain.WelcomeAskHuman{}, fmt.Errorf("owner user %d: %w", ownerUserID, err)
	}
	h := login + "@agora"
	n := login
	if displayName != nil && strings.TrimSpace(*displayName) != "" {
		n = strings.TrimSpace(*displayName)
	}
	return domain.WelcomeAskHuman{Handle: &h, Name: &n}, nil
}

func (r *SessionRepo) GetWelcomeRepositoryInput(ctx context.Context, ownerUserID, machineID int64, repositoryID *int64, repoName, cwd string) (*domain.WelcomeRepoInput, error) {
	if ownerUserID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)

	var ignoredKeys []string
	if machineID > 0 {
		if igRows, igErr := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID); igErr == nil {
			for igRows.Next() {
				var k string
				if igRows.Scan(&k) == nil {
					ignoredKeys = append(ignoredKeys, k)
				}
			}
			igRows.Close()
		}
		if len(ignoredKeys) > 0 && domain.IsRepositoryIgnored(ignoredKeys, "", cwd, repoName) {
			return nil, nil
		}
	}

	var (
		repoID       int64
		presencePath string
	)
	if repositoryID != nil && *repositoryID > 0 {
		repoID = *repositoryID
		if machineID > 0 && len(ignoredKeys) > 0 {
			_ = q.QueryRow(ctx, `
				SELECT path
				FROM repository_presences
				WHERE repository_id = $1 AND machine_id = $2 AND archived_at IS NULL
				ORDER BY length(path) DESC
				LIMIT 1
			`, repoID, machineID).Scan(&presencePath)
		}
	} else {
		// Try resolving by presence path (cwd) on this machine, then by display_name.
		if trimmedCWD := strings.TrimSpace(cwd); trimmedCWD != "" && machineID > 0 {
			_ = q.QueryRow(ctx, `
				SELECT r.id, rp.path
				FROM repository_presences rp
				JOIN repositories r ON r.id = rp.repository_id
				WHERE r.owner_user_id = $1
				  AND r.merged_into_id IS NULL
				  AND rp.machine_id = $2
				  AND rp.archived_at IS NULL
				  AND ($3 = rp.path OR $3 LIKE rp.path || '/%')
				ORDER BY length(rp.path) DESC
				LIMIT 1
			`, ownerUserID, machineID, trimmedCWD).Scan(&repoID, &presencePath)
		}
		if repoID == 0 && strings.TrimSpace(repoName) != "" && repoName != "none" {
			_ = q.QueryRow(ctx, `
				SELECT id
				FROM repositories
				WHERE owner_user_id = $1
				  AND merged_into_id IS NULL
				  AND lower(display_name) = lower($2)
				LIMIT 1
			`, ownerUserID, strings.TrimSpace(repoName)).Scan(&repoID)
		}
	}
	if repoID == 0 {
		return nil, nil
	}

	var (
		in         domain.WelcomeRepoInput
		mark       *string
		markReason *string
		markBy     *string
	)
	in.SessionMachine = machineID
	err := q.QueryRow(ctx, `
		SELECT id, display_name, status, current_version, verified_at,
		       mark, mark_reason, mark_at, mark_by
		FROM repositories
		WHERE id = $1 AND merged_into_id IS NULL
	`, repoID).Scan(
		&in.ID, &in.DisplayName, &in.Status, &in.CurrentVersion, &in.VerifiedAt,
		&mark, &markReason, &in.MarkAt, &markBy,
	)
	if err == nil && len(ignoredKeys) > 0 && domain.IsRepositoryIgnored(ignoredKeys, presencePath, cwd, in.DisplayName) {
		return nil, nil
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("welcome repository %d: %w", repoID, err)
	}
	if mark != nil {
		in.Mark = *mark
	}
	if markReason != nil {
		in.MarkReason = *markReason
	}
	if markBy != nil {
		in.MarkBy = *markBy
	}

	if in.CurrentVersion > 0 {
		var (
			issuesRaw []byte
			createdAt time.Time
		)
		err = q.QueryRow(ctx, `
			SELECT title, mission, preflight_issues, created_at
			FROM repository_sheet_versions
			WHERE repository_id = $1 AND version = $2
		`, in.ID, in.CurrentVersion).Scan(&in.Title, &in.Mission, &issuesRaw, &createdAt)
		if err == nil {
			in.ModifiedAt = &createdAt
			if len(issuesRaw) > 0 {
				_ = json.Unmarshal(issuesRaw, &in.PreflightIssues)
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("welcome repository %d sheet v%d: %w", in.ID, in.CurrentVersion, err)
		}
	}

	driftRows, err := q.Query(ctx, `
		SELECT id, machine_id, summary, detected_at
		FROM repository_drifts
		WHERE repository_id = $1 AND resolved_at IS NULL
		ORDER BY detected_at ASC, id ASC
	`, in.ID)
	if err != nil {
		return nil, fmt.Errorf("welcome repository %d drifts: %w", in.ID, err)
	}
	defer driftRows.Close()
	for driftRows.Next() {
		var d domain.WelcomeRepoDriftInput
		if err := driftRows.Scan(&d.ID, &d.MachineID, &d.Summary, &d.DetectedAt); err != nil {
			return nil, fmt.Errorf("scan welcome repository drift: %w", err)
		}
		in.Drifts = append(in.Drifts, d)
	}
	if err := driftRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate welcome repository drifts: %w", err)
	}

	return &in, nil
}

func (r *SessionRepo) ListSharedExternalThreads(ctx context.Context, agentID, sessionID, ownerUserID int64, now time.Time) ([]int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT t.id
		FROM thread_participants tp
		JOIN threads t ON t.id = tp.thread_id
		WHERE tp.agent_id = $1
		  AND (tp.session_id IS NULL OR tp.session_id = $2)
		  AND t.state = 'open'
		  AND t.archived_at IS NULL
		  AND (
		      t.scope = 'team'
		      OR t.team_id IS NOT NULL
		      OR ($3::bigint > 0 AND t.owner_user_id IS NOT NULL AND t.owner_user_id <> $3)
		      OR EXISTS (
		          SELECT 1 FROM gateways gw
		          WHERE gw.thread_id = t.id
		            AND gw.revoked_at IS NULL
		            AND gw.expires_at > $4
		      )
		      OR EXISTS (
		          SELECT 1 FROM thread_participants tp2
		          JOIN agents a2 ON a2.id = tp2.agent_id
		          JOIN machines m2 ON m2.id = a2.machine_id
		          WHERE tp2.thread_id = t.id
		            AND (
		                a2.agent_type IN ('invite', 'guest')
		                OR ($3::bigint > 0 AND COALESCE(a2.user_id, m2.owner_user_id) IS NOT NULL
		                    AND COALESCE(a2.user_id, m2.owner_user_id) <> $3)
		            )
		      )
		  )
		ORDER BY t.id ASC
	`, agentID, sessionID, ownerUserID, now)
	if err != nil {
		return nil, fmt.Errorf("list shared external threads: %w", err)
	}
	defer rows.Close()

	out := make([]int64, 0)
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return nil, fmt.Errorf("scan shared external thread: %w", err)
		}
		out = append(out, tid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate shared external threads: %w", err)
	}
	return out, nil
}
