package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/ports"
)

func (r *UIRepo) GetOverviewCounts(ctx context.Context, userID int64, onlineSince time.Time) (ports.UIOverviewCounts, error) {
	var counts ports.UIOverviewCounts

	// Open threads visible to the user (personal, visible team, participant, or Rule 12).
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT COUNT(*)
		FROM threads t
		WHERE t.state = 'open'
		  AND `+uiUserSeesThreadSQL+`
	`, userID).Scan(&counts.OpenThreads); err != nil {
		return ports.UIOverviewCounts{}, fmt.Errorf("count open threads: %w", err)
	}

	// Active sessions belonging to the user's machines.
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT COUNT(*)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND m.retired_at IS NULL
		  AND m.owner_user_id = $1
	`, userID).Scan(&counts.ActiveSessions); err != nil {
		return ports.UIOverviewCounts{}, fmt.Errorf("count active sessions: %w", err)
	}

	// Online machines: active (non-retired) machines owned by the user with a
	// recently active session or recently used machine token.
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT COUNT(DISTINCT m.id)
		FROM machines m
		WHERE m.owner_user_id = $1
		  AND m.retired_at IS NULL
		  AND (
		      EXISTS (
		          SELECT 1 FROM sessions s
		          JOIN agents a ON a.id = s.agent_id
		          WHERE a.machine_id = m.id
		            AND s.ended_at IS NULL
		            AND s.last_seen_at >= $2
		      )
		      OR EXISTS (
		          SELECT 1 FROM machine_tokens mt
		          WHERE mt.machine_id = m.id
		            AND mt.revoked_at IS NULL
		            AND mt.last_used_at >= $2
		      )
		  )
	`, userID, onlineSince.UTC()).Scan(&counts.OnlineMachines); err != nil {
		return ports.UIOverviewCounts{}, fmt.Errorf("count online machines: %w", err)
	}

	// Open requests in visible open threads.
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT COUNT(DISTINCT m.id)
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		JOIN request_statuses rs ON rs.message_id = m.id
		WHERE m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND m.answered_at IS NULL
		  AND t.state = 'open'
		  AND rs.done_at IS NULL
		  AND `+uiUserSeesThreadSQL+`
	`, userID).Scan(&counts.OpenRequests); err != nil {
		return ports.UIOverviewCounts{}, fmt.Errorf("count open requests: %w", err)
	}

	// Active projects owned by the user.
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT COUNT(*)
		FROM repositories
		WHERE owner_user_id = $1 AND status = 'active'
	`, userID).Scan(&counts.Projects); err != nil {
		return ports.UIOverviewCounts{}, fmt.Errorf("count projects: %w", err)
	}

	return counts, nil
}

func (r *UIRepo) GetNetworkGraph(ctx context.Context, userID int64, since time.Time, onlineSince time.Time) (ports.UINetworkGraph, error) {
	graph := ports.UINetworkGraph{
		Machines: make([]ports.UINetworkMachine, 0),
		Sessions: make([]ports.UINetworkSession, 0),
		Threads:  make([]ports.UINetworkThread, 0),
		Links:    make([]ports.UINetworkLink, 0),
	}

	machines, err := r.loadNetworkMachines(ctx, userID, onlineSince)
	if err != nil {
		return ports.UINetworkGraph{}, err
	}
	graph.Machines = append(graph.Machines, machines...)

	// 2. Active sessions on the user's machines.
	// Resolve repository using the unified priority: repo-scoped agent ->
	// basename(s.repo_root) -> basename(s.cwd) -> a.repo.
	sessions, sessionIDList, sessionLinks, err := r.loadNetworkSessions(ctx, userID)
	if err != nil {
		return ports.UINetworkGraph{}, err
	}
	graph.Sessions = append(graph.Sessions, sessions...)
	graph.Links = append(graph.Links, sessionLinks...)

	// 3. Visible threads active since the window boundary (or open).
	threads, threadIDList, err := r.loadNetworkThreads(ctx, userID, since)
	if err != nil {
		return ports.UINetworkGraph{}, err
	}
	graph.Threads = append(graph.Threads, threads...)

	// 4. Session <-> thread participation links, filtered to the loaded sessions and threads.
	partLinks, err := r.loadNetworkParticipationLinks(ctx, sessionIDList, threadIDList)
	if err != nil {
		return ports.UINetworkGraph{}, err
	}
	graph.Links = append(graph.Links, partLinks...)

	return graph, nil
}

func (r *UIRepo) loadNetworkMachines(ctx context.Context, userID int64, onlineSince time.Time) ([]ports.UINetworkMachine, error) {
	machines := make([]ports.UINetworkMachine, 0)
	machRows, err := r.q(ctx).Query(ctx, `
		SELECT m.id, m.name, m.kind,
		       (
		           SELECT COUNT(*)
		           FROM sessions s
		           JOIN agents a ON a.id = s.agent_id
		           WHERE a.machine_id = m.id AND s.ended_at IS NULL
		       ) AS active_sessions,
		       (
		           EXISTS (
		               SELECT 1 FROM sessions s
		               JOIN agents a ON a.id = s.agent_id
		               WHERE a.machine_id = m.id AND s.ended_at IS NULL AND s.last_seen_at >= $2
		           )
		           OR EXISTS (
		               SELECT 1 FROM machine_tokens mt
		               WHERE mt.machine_id = m.id AND mt.revoked_at IS NULL AND mt.last_used_at >= $2
		           )
		       ) AS online
		FROM machines m
		WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
		ORDER BY m.name ASC
	`, userID, onlineSince.UTC())
	if err != nil {
		return nil, fmt.Errorf("query network machines: %w", err)
	}
	defer machRows.Close()

	for machRows.Next() {
		var m ports.UINetworkMachine
		if err := machRows.Scan(&m.ID, &m.Name, &m.Kind, &m.ActiveSessions, &m.Online); err != nil {
			return nil, fmt.Errorf("scan network machine: %w", err)
		}
		machines = append(machines, m)
	}
	if err := machRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate network machines: %w", err)
	}

	return machines, nil
}

func (r *UIRepo) loadNetworkSessions(ctx context.Context, userID int64) ([]ports.UINetworkSession, []int64, []ports.UINetworkLink, error) {
	sessions := make([]ports.UINetworkSession, 0)
	links := make([]ports.UINetworkLink, 0)
	sessRows, err := r.q(ctx).Query(ctx, `
		SELECT s.id, s.code, a.name, a.agent_type, m.id, m.name,
		       COALESCE(
		           CASE WHEN a.name <> a.agent_type THEN NULLIF(a.repo, '') END,
		           NULLIF(regexp_replace(regexp_replace(COALESCE(s.repo_root, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''),
		           NULLIF(regexp_replace(regexp_replace(COALESCE(s.cwd, ''), '[/\\]+$', ''), '^.*[/\\]', ''), ''),
		           NULLIF(a.repo, ''),
		           ''
		       ) AS repo,
		       s.role, s.last_seen_at
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.ended_at IS NULL
		  AND m.retired_at IS NULL
		  AND m.owner_user_id = $1
		ORDER BY s.last_seen_at DESC
		LIMIT 200
	`, userID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query network sessions: %w", err)
	}
	defer sessRows.Close()

	sessionIDList := make([]int64, 0)
	for sessRows.Next() {
		var (
			s    ports.UINetworkSession
			role *string
		)
		if err := sessRows.Scan(
			&s.ID, &s.Code, &s.AgentName, &s.AgentType,
			&s.MachineID, &s.MachineName, &s.Repo, &role, &s.LastSeenAt,
		); err != nil {
			return nil, nil, nil, fmt.Errorf("scan network session: %w", err)
		}
		s.Role = derefText(role)
		s.Handle = s.AgentName + "@" + s.MachineName
		sessionIDList = append(sessionIDList, s.ID)
		sessions = append(sessions, s)
		links = append(links, ports.UINetworkLink{
			SourceType: "machine",
			SourceID:   s.MachineID,
			TargetType: "session",
			TargetID:   s.ID,
			Kind:       "runs",
			Weight:     1,
		})
	}
	if err := sessRows.Err(); err != nil {
		return nil, nil, nil, fmt.Errorf("iterate network sessions: %w", err)
	}

	return sessions, sessionIDList, links, nil
}

func (r *UIRepo) loadNetworkThreads(ctx context.Context, userID int64, since time.Time) ([]ports.UINetworkThread, []int64, error) {
	threads := make([]ports.UINetworkThread, 0)
	threadRows, err := r.q(ctx).Query(ctx, `
		SELECT t.id, t.subject, t.state, t.last_activity_at,
		       (
		           SELECT COUNT(*)
		           FROM messages msg
		           WHERE msg.thread_id = t.id AND msg.deleted_at IS NULL
		       ) AS msg_count
		FROM threads t
		WHERE (t.state = 'open' OR t.last_activity_at >= $2)
		  AND t.state <> 'archived'
		  AND `+uiUserSeesThreadSQL+`
		ORDER BY t.last_activity_at DESC
		LIMIT 200
	`, userID, since.UTC())
	if err != nil {
		return nil, nil, fmt.Errorf("query network threads: %w", err)
	}
	defer threadRows.Close()

	threadIDList := make([]int64, 0)
	for threadRows.Next() {
		var th ports.UINetworkThread
		if err := threadRows.Scan(&th.ID, &th.Subject, &th.State, &th.LastActivityAt, &th.MessageCount); err != nil {
			return nil, nil, fmt.Errorf("scan network thread: %w", err)
		}
		threadIDList = append(threadIDList, th.ID)
		threads = append(threads, th)
	}
	if err := threadRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate network threads: %w", err)
	}

	return threads, threadIDList, nil
}

func (r *UIRepo) loadNetworkParticipationLinks(ctx context.Context, sessionIDList, threadIDList []int64) ([]ports.UINetworkLink, error) {
	links := make([]ports.UINetworkLink, 0)
	if len(sessionIDList) == 0 || len(threadIDList) == 0 {
		return links, nil
	}
	linkRows, err := r.q(ctx).Query(ctx, `
		SELECT tp.session_id, tp.thread_id,
		       GREATEST(1, COALESCE(mc.cnt, 0)) AS weight
		FROM thread_participants tp
		LEFT JOIN (
			SELECT thread_id, author_session, COUNT(*) AS cnt
			FROM messages
			WHERE thread_id = ANY($2::bigint[])
			  AND author_session = ANY($1::bigint[])
			  AND deleted_at IS NULL
			GROUP BY thread_id, author_session
		) mc ON mc.thread_id = tp.thread_id AND mc.author_session = tp.session_id
		WHERE tp.session_id = ANY($1::bigint[])
		  AND tp.thread_id = ANY($2::bigint[])
	`, sessionIDList, threadIDList)
	if err != nil {
		return nil, fmt.Errorf("query network links: %w", err)
	}
	defer linkRows.Close()

	for linkRows.Next() {
		var sid, tid int64
		var weight int
		if err := linkRows.Scan(&sid, &tid, &weight); err != nil {
			return nil, fmt.Errorf("scan network link: %w", err)
		}
		links = append(links, ports.UINetworkLink{
			SourceType: "session",
			SourceID:   sid,
			TargetType: "thread",
			TargetID:   tid,
			Kind:       "participates",
			Weight:     weight,
		})
	}
	if err := linkRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate network links: %w", err)
	}

	return links, nil
}

func (r *UIRepo) ListActivity(ctx context.Context, userID int64, platformAdmin bool, filter ports.UIActivityFilter) ([]ports.UIActivityEntry, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var (
		clauses []string
		args    []any
	)
	if !platformAdmin {
		args = append(args, userID)
		p := len(args)
		clauses = append(clauses, fmt.Sprintf("(actor_user_id = $%d OR on_behalf_of_user_id = $%d)", p, p))
	}
	if act := strings.TrimSpace(filter.Action); act != "" {
		args = append(args, act)
		clauses = append(clauses, fmt.Sprintf("action = $%d", len(args)))
	}
	if objType := strings.TrimSpace(filter.ObjectType); objType != "" {
		args = append(args, objType)
		clauses = append(clauses, fmt.Sprintf("object_type = $%d", len(args)))
	}
	if filter.Since != nil {
		args = append(args, filter.Since.UTC())
		clauses = append(clauses, fmt.Sprintf("at >= $%d", len(args)))
	}

	whereSQL := ""
	if len(clauses) > 0 {
		whereSQL = "WHERE " + strings.Join(clauses, " AND ")
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT id, at, actor_kind, actor_user_id, actor_agent_id, actor_session_id,
		       action, object_type, object_id, details
		FROM audit_log
		%s
		ORDER BY at DESC, id DESC
		LIMIT $%d
	`, whereSQL, len(args))

	rows, err := r.q(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	defer rows.Close()

	entries := make([]ports.UIActivityEntry, 0)
	for rows.Next() {
		var (
			e       ports.UIActivityEntry
			objType *string
		)
		if err := rows.Scan(
			&e.ID, &e.At, &e.ActorKind, &e.ActorUserID, &e.ActorAgentID, &e.ActorSessionID,
			&e.Action, &objType, &e.ObjectID, &e.Details,
		); err != nil {
			return nil, fmt.Errorf("scan activity entry: %w", err)
		}
		e.ObjectType = derefText(objType)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate activity entries: %w", err)
	}
	return entries, nil
}
