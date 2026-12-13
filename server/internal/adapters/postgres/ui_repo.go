package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// UIRepo implements ports.UIRepository backed by PostgreSQL.
type UIRepo struct {
	pool *pgxpool.Pool
}

var _ ports.UIRepository = (*UIRepo)(nil)

// NewUIRepo constructs a UIRepo bound to pool.
func NewUIRepo(pool *pgxpool.Pool) *UIRepo {
	return &UIRepo{pool: pool}
}

func (r *UIRepo) q(ctx context.Context) Querier {
	return QuerierFromContext(ctx, r.pool)
}

func (r *UIRepo) GetUserProfile(ctx context.Context, userID int64) (ports.UIUserProfile, error) {
	var (
		profile ports.UIUserProfile
		display *string
	)
	err := r.q(ctx).QueryRow(ctx, `
		SELECT id, login, display_name, email, platform_admin, state, created_at,
		       display, auto_successor, auto_successor_threshold, auto_switch_on_unavailable,
		       wakeups_paused,
		       warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min,
		       warm_hibernate_fallback_requests, warm_hibernate_fallback_tokens
		FROM users
		WHERE id = $1
	`, userID).Scan(
		&profile.User.ID,
		&profile.User.Login,
		&profile.User.DisplayName,
		&profile.User.Email,
		&profile.User.PlatformAdmin,
		&profile.User.State,
		&profile.User.CreatedAt,
		&display,
		&profile.AutoSuccessor,
		&profile.AutoSuccessorThreshold,
		&profile.AutoSwitchOnUnavailable,
		&profile.WakeupsPaused,
		&profile.WarmHibernateEnabled,
		&profile.WarmHibernateIdleMinutes,
		&profile.WarmHibernateContextMin,
		&profile.WarmHibernateFallbackRequests,
		&profile.WarmHibernateFallbackTokens,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.UIUserProfile{}, domain.ErrNotFound
		}
		return ports.UIUserProfile{}, fmt.Errorf("get ui user profile %d: %w", userID, err)
	}
	profile.Display = derefText(display)
	if profile.AutoSuccessorThreshold == nil || *profile.AutoSuccessorThreshold <= 0 {
		def := domain.DefaultAutoSuccessorThreshold
		profile.AutoSuccessorThreshold = &def
	}
	if profile.WarmHibernateIdleMinutes <= 0 {
		profile.WarmHibernateIdleMinutes = domain.WarmHibernateDefaultIdleMinutes
	}
	if profile.WarmHibernateContextMin <= 0 {
		profile.WarmHibernateContextMin = domain.WarmHibernateDefaultContextMin
	}

	rows, err := r.q(ctx).Query(ctx, `
		SELECT o.id, o.name, m.role, o.state
		FROM memberships m
		JOIN organizations o ON o.id = m.organization_id
		WHERE m.user_id = $1
		ORDER BY o.id ASC
	`, userID)
	if err != nil {
		return ports.UIUserProfile{}, fmt.Errorf("list user organizations %d: %w", userID, err)
	}
	defer rows.Close()

	profile.Organizations = make([]ports.UIOrganizationMembership, 0)
	for rows.Next() {
		var org ports.UIOrganizationMembership
		if err := rows.Scan(&org.ID, &org.Name, &org.Role, &org.State); err != nil {
			return ports.UIUserProfile{}, fmt.Errorf("scan user organization: %w", err)
		}
		profile.Organizations = append(profile.Organizations, org)
	}
	if err := rows.Err(); err != nil {
		return ports.UIUserProfile{}, fmt.Errorf("iterate user organizations: %w", err)
	}
	return profile, nil
}

const uiUserSeesThreadSQL = `(
	(t.scope = 'personal' AND t.owner_user_id = $1)
	OR (
		t.scope = 'team'
		AND t.team_id IS NOT NULL
		AND (
			(COALESCE(t.team_visibility, 'team') = 'team' AND EXISTS (
				SELECT 1
				FROM team_members tm
				JOIN teams team ON team.id = tm.team_id
				LEFT JOIN memberships mb ON mb.organization_id = team.organization_id AND mb.user_id = tm.user_id
				WHERE tm.team_id = t.team_id
				  AND tm.user_id = $1
				  AND COALESCE(mb.role, 'member') <> 'guest'
			))
			OR EXISTS (
				SELECT 1
				FROM thread_participants tp
				JOIN agents pa ON pa.id = tp.agent_id
				JOIN team_members tm ON tm.team_id = t.team_id AND tm.user_id = $1
				WHERE tp.thread_id = t.id
				  AND pa.agent_type IN ('human', 'humain')
				  AND pa.user_id = $1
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
				  AND pm.owner_user_id = $1
				  AND tp.session_id IS NOT NULL
				  AND COALESCE(mb.role, 'member') <> 'guest'
			)
		)
	)
)`

func (r *UIRepo) GetForYou(ctx context.Context, userID int64, platformAdmin bool, now time.Time) (ports.UIForYouData, error) {
	out := ports.UIForYouData{
		PendingRequests:    make([]ports.UIPendingRequest, 0),
		PendingEnrollments: make([]domain.Enrollment, 0),
		ProjectAlerts:      make([]ports.UIProjectAlert, 0),
		UnseenHandoffs:     make([]ports.UIUnseenHandoff, 0),
		Drifts:             make([]ports.UIProjectDrift, 0),
	}

	// The welcome stays until the user has connected a machine, or written in a thread
	// (a message, or the answer to a question).
	if err := r.q(ctx).QueryRow(ctx, `
		SELECT NOT EXISTS (
		         SELECT 1 FROM machines
		         WHERE owner_user_id = $1 AND kind = 'machine' AND retired_at IS NULL
		           AND NOT is_operator AND NOT is_interface)
		   AND NOT EXISTS (
		         SELECT 1 FROM agents a JOIN messages m ON m.author_agent = a.id
		         WHERE a.user_id = $1)
		   AND NOT EXISTS (
		         SELECT 1 FROM agents a JOIN request_statuses rs ON rs.agent_id = a.id
		         WHERE a.user_id = $1 AND rs.done_at IS NOT NULL)
	`, userID).Scan(&out.Welcome); err != nil {
		return ports.UIForYouData{}, fmt.Errorf("query welcome: %w", err)
	}

	// 1. Open requests targeting the user's human agents in visible open threads.
	reqRows, err := r.q(ctx).Query(ctx, `
		SELECT DISTINCT ON (m.id)
		       m.id, m.thread_id, t.subject, t.team_id,
		       COALESCE(aa.id, 0), COALESCE(aa.agent_type, ''),
		       COALESCE(aa.user_id, am.owner_user_id, 0),
		       COALESCE(NULLIF(au.display_name, ''), au.login, ''),
		       (gw.id IS NOT NULL) AS is_guest,
		       CASE
		         WHEN aa.id IS NULL THEN ''
		         WHEN gw.id IS NOT NULL THEN gw.name
		         WHEN aa.agent_type IN ('human', 'humain') THEN aa.name || '@agora'
		         WHEN am.owner_user_id = $1 OR am.owner_user_id IS NULL THEN COALESCE(aa.name || '@' || am.name, aa.name)
		         ELSE aa.name
		       END,
		       CASE
		         WHEN am.owner_user_id = $1 OR am.owner_user_id IS NULL THEN s.code
		         ELSE NULL
		       END,
		       s.role,
		       CASE
		         WHEN am.owner_user_id = $1 OR am.owner_user_id IS NULL THEN NULLIF(aa.repo, '')
		         ELSE NULL
		       END,
		       COALESCE(NULLIF(BTRIM(m.content), ''), NULLIF(BTRIM(m.summary), ''), ''),
		       m.summary, m.options, m.recommended, m.created_at,
		       rs.received_at, rs.started_at, rs.eta_minutes
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		JOIN request_statuses rs ON rs.message_id = m.id
		JOIN agents ta ON ta.id = rs.agent_id
		LEFT JOIN agents aa ON aa.id = m.author_agent
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN users au ON au.id = COALESCE(aa.user_id, am.owner_user_id)
		LEFT JOIN sessions s ON s.id = m.author_session
		LEFT JOIN gateways gw ON gw.agent_id = m.author_agent AND gw.thread_id = m.thread_id
		WHERE m.kind IN ('request', 'demande')
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND t.state IN ('open', 'ouvert')
		  AND rs.done_at IS NULL
		  AND ta.agent_type IN ('human', 'humain')
		  AND (ta.user_id = $1 OR (t.owner_user_id = $1 AND ta.user_id IS NULL))
		  AND `+uiUserSeesThreadSQL+`
		ORDER BY m.id ASC, ta.id ASC
		LIMIT 100
	`, userID)
	if err != nil {
		return ports.UIForYouData{}, fmt.Errorf("query pending requests: %w", err)
	}
	defer reqRows.Close()

	type pendingReqMeta struct {
		idx       int
		agentID   int64
		teamID    *int64
		agentType string
		ownerName string
	}
	var foreignReqs []pendingReqMeta
	var foreignAgentIDs []int64
	for reqRows.Next() {
		var (
			item        ports.UIPendingRequest
			summary     *string
			teamID      *int64
			authorID    int64
			authorType  string
			authorOwner int64
			ownerName   string
			isGuest     bool
		)
		if err := reqRows.Scan(
			&item.MessageID, &item.ThreadID, &item.ThreadSubject, &teamID,
			&authorID, &authorType, &authorOwner, &ownerName, &isGuest,
			&item.AuthorHandle, &item.AuthorSessionCode, &item.AuthorSessionRole, &item.AuthorRepo,
			&item.Content, &summary, &item.Options,
			&item.Recommended, &item.CreatedAt,
			&item.ReceivedAt, &item.StartedAt, &item.ETAMinutes,
		); err != nil {
			return ports.UIForYouData{}, fmt.Errorf("scan pending request: %w", err)
		}
		item.Summary = derefText(summary)
		item.AuthorAgentType = authorType
		idx := len(out.PendingRequests)
		out.PendingRequests = append(out.PendingRequests, item)
		if authorID > 0 && authorOwner > 0 && authorOwner != userID && !isGuest && !domain.IsHumanAgentType(authorType) && !domain.IsGuestAgentType(authorType) {
			foreignReqs = append(foreignReqs, pendingReqMeta{
				idx:       idx,
				agentID:   authorID,
				teamID:    teamID,
				agentType: authorType,
				ownerName: ownerName,
			})
			foreignAgentIDs = append(foreignAgentIDs, authorID)
		}
	}
	if err := reqRows.Err(); err != nil {
		return ports.UIForYouData{}, fmt.Errorf("iterate pending requests: %w", err)
	}
	if len(foreignReqs) > 0 {
		pubNames := resolvePublicAgentNames(ctx, r.q(ctx), foreignAgentIDs, nil)
		availByTeam := make(map[int64]map[int64]string)
		for _, fm := range foreignReqs {
			pn, ok := pubNames[fm.agentID]
			if !ok {
				pn = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: fm.ownerName,
					AgentType:        fm.agentType,
				})
			}
			ref := domain.FormatPublicAgentRef(fm.agentID)
			if fm.teamID != nil && *fm.teamID > 0 {
				refs, loaded := availByTeam[*fm.teamID]
				if !loaded {
					refs = lookupAgentAvailabilityRefs(ctx, r.q(ctx), *fm.teamID, foreignAgentIDs, now)
					availByTeam[*fm.teamID] = refs
				}
				if rStr := refs[fm.agentID]; rStr != "" {
					ref = rStr
				}
			}
			it := &out.PendingRequests[fm.idx]
			it.AuthorHandle = pn.Name
			it.AuthorExternal = true
			it.AuthorPublicNameSource = pn.Source
			it.AuthorOwnerName = pn.Owner
			it.AuthorRef = ref
		}
	}

	// 2. Pending machine enrollments (platform administrators only).
	if platformAdmin {
		enrRows, err := r.q(ctx).Query(ctx, `
			SELECT id, owner_user_id, device_code_hash, user_code, machine_name,
			       account, kind, state, requested_at, expires_at, requested_ip,
			       interval_seconds, last_poll_at, polls_count, decided_at,
			       decided_by, decision_note, replace_active, delivered_at
			FROM enrollments
			WHERE state = 'pending' AND expires_at > $1
			ORDER BY requested_at DESC
			LIMIT 50
		`, now.UTC())
		if err != nil {
			return ports.UIForYouData{}, fmt.Errorf("query pending enrollments: %w", err)
		}
		defer enrRows.Close()

		for enrRows.Next() {
			var (
				e                                             domain.Enrollment
				account, requestedIP, decidedBy, decisionNote *string
			)
			if err := enrRows.Scan(
				&e.ID, &e.OwnerUserID, &e.DeviceCodeHash, &e.UserCode, &e.MachineName,
				&account, &e.Kind, &e.State, &e.RequestedAt, &e.ExpiresAt, &requestedIP,
				&e.IntervalSeconds, &e.LastPollAt, &e.PollsCount, &e.DecidedAt,
				&decidedBy, &decisionNote, &e.ReplaceActive, &e.DeliveredAt,
			); err != nil {
				return ports.UIForYouData{}, fmt.Errorf("scan pending enrollment: %w", err)
			}
			e.Account = derefText(account)
			e.RequestedIP = derefText(requestedIP)
			e.DecidedBy = derefText(decidedBy)
			e.DecisionNote = derefText(decisionNote)
			out.PendingEnrollments = append(out.PendingEnrollments, e)
		}
		if err := enrRows.Err(); err != nil {
			return ports.UIForYouData{}, fmt.Errorf("iterate pending enrollments: %w", err)
		}
	}

	// 3. Unresolved project alerts for the user.
	alertRows, err := r.q(ctx).Query(ctx, `
		SELECT a.id, a.repository_id, r.canonical_key, r.display_name,
		       ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = r.id ORDER BY s.key ASC),
		       r.all_spaces,
		       a.kind, a.base_version, a.new_version, a.actor_label, a.reason, a.created_at
		FROM repository_alerts a
		JOIN repositories r ON r.id = a.repository_id
		WHERE a.owner_user_id = $1 AND a.resolved_at IS NULL
		ORDER BY a.created_at DESC
		LIMIT 100
	`, userID)
	if err != nil {
		return ports.UIForYouData{}, fmt.Errorf("query project alerts: %w", err)
	}
	defer alertRows.Close()

	for alertRows.Next() {
		var item ports.UIProjectAlert
		if err := alertRows.Scan(
			&item.ID, &item.RepositoryID, &item.RepositoryKey, &item.RepositoryName, &item.Spaces, &item.AllSpaces,
			&item.Kind, &item.BaseVersion, &item.NewVersion, &item.ActorLabel,
			&item.Reason, &item.CreatedAt,
		); err != nil {
			return ports.UIForYouData{}, fmt.Errorf("scan project alert: %w", err)
		}
		out.ProjectAlerts = append(out.ProjectAlerts, item)
	}
	if err := alertRows.Err(); err != nil {
		return ports.UIForYouData{}, fmt.Errorf("iterate project alerts: %w", err)
	}

	// 4. Unseen abandoned handoffs and silent completed handoffs for the user.
	silentCutoff := now.UTC().Add(-time.Duration(domain.HandoffDefaultReturnDelayMins * float64(time.Minute)))
	handoffRows, err := r.q(ctx).Query(ctx, `
		SELECT h.id, h.session_id, s.code, h.state, h.trigger_kind,
		       h.reason, h.requested_at, h.abandoned_at, h.done_at
		FROM handoffs h
		JOIN sessions s ON s.id = h.session_id
		WHERE h.owner_user_id = $1
		  AND h.seen_at IS NULL
		  AND (
		      h.state = 'abandoned'
		      OR (
		          h.state = 'done'
		          AND h.done_at IS NOT NULL
		          AND h.done_at < $2
		          AND h.successor_session_id IS NOT NULL
		          AND NOT EXISTS (
		              SELECT 1 FROM messages m
		              WHERE m.author_session = h.successor_session_id
		                AND m.kind IN ('message', 'request')
		                AND m.deleted_at IS NULL
		                AND m.created_at >= h.done_at
		          )
		      )
		  )
		ORDER BY h.requested_at DESC
		LIMIT 50
	`, userID, silentCutoff)
	if err != nil {
		return ports.UIForYouData{}, fmt.Errorf("query unseen handoffs: %w", err)
	}
	defer handoffRows.Close()

	for handoffRows.Next() {
		var (
			item   ports.UIUnseenHandoff
			reason *string
		)
		if err := handoffRows.Scan(
			&item.ID, &item.SessionID, &item.SessionCode, &item.State,
			&item.TriggerKind, &reason, &item.RequestedAt, &item.AbandonedAt, &item.DoneAt,
		); err != nil {
			return ports.UIForYouData{}, fmt.Errorf("scan unseen handoff: %w", err)
		}
		item.Reason = derefText(reason)
		item.Silent = item.State == "done"
		out.UnseenHandoffs = append(out.UnseenHandoffs, item)
	}
	if err := handoffRows.Err(); err != nil {
		return ports.UIForYouData{}, fmt.Errorf("iterate unseen handoffs: %w", err)
	}

	// 5. Unresolved project drifts for the user.
	driftRows, err := r.q(ctx).Query(ctx, `
		SELECT d.id, d.repository_id, r.canonical_key, r.display_name,
		       ARRAY(SELECT s.key FROM repository_spaces rs JOIN spaces s ON s.id = rs.space_id WHERE rs.repository_id = r.id ORDER BY s.key ASC),
		       r.all_spaces,
		       d.machine_id, m.name, d.kind, d.subject, d.summary, d.detected_at
		FROM repository_drifts d
		JOIN repositories r ON r.id = d.repository_id
		JOIN machines m ON m.id = d.machine_id
		WHERE d.owner_user_id = $1 AND d.resolved_at IS NULL
		ORDER BY d.detected_at DESC
		LIMIT 100
	`, userID)
	if err != nil {
		return ports.UIForYouData{}, fmt.Errorf("query project drifts: %w", err)
	}
	defer driftRows.Close()

	for driftRows.Next() {
		var item ports.UIProjectDrift
		if err := driftRows.Scan(
			&item.ID, &item.RepositoryID, &item.RepositoryKey, &item.RepositoryName, &item.Spaces, &item.AllSpaces,
			&item.MachineID, &item.MachineName, &item.Kind, &item.Subject,
			&item.Summary, &item.DetectedAt,
		); err != nil {
			return ports.UIForYouData{}, fmt.Errorf("scan project drift: %w", err)
		}
		out.Drifts = append(out.Drifts, item)
	}
	if err := driftRows.Err(); err != nil {
		return ports.UIForYouData{}, fmt.Errorf("iterate project drifts: %w", err)
	}

	return out, nil
}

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

	// 1. Machines owned by the user.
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
		return ports.UINetworkGraph{}, fmt.Errorf("query network machines: %w", err)
	}
	defer machRows.Close()

	for machRows.Next() {
		var m ports.UINetworkMachine
		if err := machRows.Scan(&m.ID, &m.Name, &m.Kind, &m.ActiveSessions, &m.Online); err != nil {
			return ports.UINetworkGraph{}, fmt.Errorf("scan network machine: %w", err)
		}
		graph.Machines = append(graph.Machines, m)
	}
	if err := machRows.Err(); err != nil {
		return ports.UINetworkGraph{}, fmt.Errorf("iterate network machines: %w", err)
	}

	// 2. Active sessions on the user's machines.
	// Resolve repository using the unified priority: repo-scoped agent ->
	// basename(s.repo_root) -> basename(s.cwd) -> a.repo.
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
		return ports.UINetworkGraph{}, fmt.Errorf("query network sessions: %w", err)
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
			return ports.UINetworkGraph{}, fmt.Errorf("scan network session: %w", err)
		}
		s.Role = derefText(role)
		s.Handle = s.AgentName + "@" + s.MachineName
		sessionIDList = append(sessionIDList, s.ID)
		graph.Sessions = append(graph.Sessions, s)
		graph.Links = append(graph.Links, ports.UINetworkLink{
			SourceType: "machine",
			SourceID:   s.MachineID,
			TargetType: "session",
			TargetID:   s.ID,
			Kind:       "runs",
			Weight:     1,
		})
	}
	if err := sessRows.Err(); err != nil {
		return ports.UINetworkGraph{}, fmt.Errorf("iterate network sessions: %w", err)
	}

	// 3. Visible threads active since the window boundary (or open).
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
		return ports.UINetworkGraph{}, fmt.Errorf("query network threads: %w", err)
	}
	defer threadRows.Close()

	threadIDList := make([]int64, 0)
	for threadRows.Next() {
		var th ports.UINetworkThread
		if err := threadRows.Scan(&th.ID, &th.Subject, &th.State, &th.LastActivityAt, &th.MessageCount); err != nil {
			return ports.UINetworkGraph{}, fmt.Errorf("scan network thread: %w", err)
		}
		threadIDList = append(threadIDList, th.ID)
		graph.Threads = append(graph.Threads, th)
	}
	if err := threadRows.Err(); err != nil {
		return ports.UINetworkGraph{}, fmt.Errorf("iterate network threads: %w", err)
	}

	// 4. Session <-> thread participation links, filtered to the loaded sessions and threads.
	if len(sessionIDList) > 0 && len(threadIDList) > 0 {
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
			return ports.UINetworkGraph{}, fmt.Errorf("query network links: %w", err)
		}
		defer linkRows.Close()

		for linkRows.Next() {
			var sid, tid int64
			var weight int
			if err := linkRows.Scan(&sid, &tid, &weight); err != nil {
				return ports.UINetworkGraph{}, fmt.Errorf("scan network link: %w", err)
			}
			graph.Links = append(graph.Links, ports.UINetworkLink{
				SourceType: "session",
				SourceID:   sid,
				TargetType: "thread",
				TargetID:   tid,
				Kind:       "participates",
				Weight:     weight,
			})
		}
		if err := linkRows.Err(); err != nil {
			return ports.UINetworkGraph{}, fmt.Errorf("iterate network links: %w", err)
		}
	}

	return graph, nil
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
