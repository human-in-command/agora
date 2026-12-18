package postgres

import (
	"context"
	"errors"
	"fmt"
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
	items, foreignReqs, foreignAgentIDs, err := r.loadForYouPendingRequests(ctx, userID)
	if err != nil {
		return ports.UIForYouData{}, err
	}
	out.PendingRequests = items
	r.applyForYouPublicRequestNames(ctx, out.PendingRequests, foreignReqs, foreignAgentIDs, userID, now)
	visible := out.PendingRequests[:0]
	for _, q := range out.PendingRequests {
		if domain.ReminderRankAt(q.RemindAt, now) != domain.ReminderRankHidden {
			visible = append(visible, q)
		}
	}
	out.PendingRequests = visible

	// 2. Pending machine enrollments (platform administrators only).
	if platformAdmin {
		enrollments, err := r.loadForYouPendingEnrollments(ctx, now)
		if err != nil {
			return ports.UIForYouData{}, err
		}
		out.PendingEnrollments = enrollments
	}

	// 3. Unresolved project alerts for the user.
	alerts, err := r.loadForYouProjectAlerts(ctx, userID)
	if err != nil {
		return ports.UIForYouData{}, err
	}
	out.ProjectAlerts = alerts

	// 4. Unseen abandoned handoffs and silent completed handoffs for the user.
	handoffs, err := r.loadForYouUnseenHandoffs(ctx, userID, now)
	if err != nil {
		return ports.UIForYouData{}, err
	}
	out.UnseenHandoffs = handoffs

	// 5. Unresolved project drifts for the user.
	drifts, err := r.loadForYouProjectDrifts(ctx, userID)
	if err != nil {
		return ports.UIForYouData{}, err
	}
	out.Drifts = drifts

	return out, nil
}

type forYouPendingReqMeta struct {
	idx       int
	agentID   int64
	teamID    *int64
	agentType string
	ownerName string
}

func (r *UIRepo) loadForYouPendingRequests(ctx context.Context, userID int64) ([]ports.UIPendingRequest, []forYouPendingReqMeta, []int64, error) {
	items := make([]ports.UIPendingRequest, 0)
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
		       rs.received_at, rs.started_at, rs.eta_minutes, qr.remind_at
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		JOIN request_statuses rs ON rs.message_id = m.id
		JOIN agents ta ON ta.id = rs.agent_id
		LEFT JOIN question_reminders qr ON qr.message_id = m.id AND qr.user_id = $1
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
		return nil, nil, nil, fmt.Errorf("query pending requests: %w", err)
	}
	defer reqRows.Close()

	var foreignReqs []forYouPendingReqMeta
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
			&item.ReceivedAt, &item.StartedAt, &item.ETAMinutes, &item.RemindAt,
		); err != nil {
			return nil, nil, nil, fmt.Errorf("scan pending request: %w", err)
		}
		item.Summary = derefText(summary)
		item.AuthorAgentType = authorType
		idx := len(items)
		items = append(items, item)
		if authorID > 0 && authorOwner > 0 && authorOwner != userID && !isGuest && !domain.IsHumanAgentType(authorType) && !domain.IsGuestAgentType(authorType) {
			foreignReqs = append(foreignReqs, forYouPendingReqMeta{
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
		return nil, nil, nil, fmt.Errorf("iterate pending requests: %w", err)
	}

	return items, foreignReqs, foreignAgentIDs, nil
}

func (r *UIRepo) applyForYouPublicRequestNames(ctx context.Context, items []ports.UIPendingRequest, foreignReqs []forYouPendingReqMeta, foreignAgentIDs []int64, userID int64, now time.Time) {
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
			it := &items[fm.idx]
			it.AuthorHandle = pn.Name
			it.AuthorExternal = true
			it.AuthorPublicNameSource = pn.Source
			it.AuthorOwnerName = pn.Owner
			it.AuthorRef = ref
		}
	}
}

func (r *UIRepo) loadForYouPendingEnrollments(ctx context.Context, now time.Time) ([]domain.Enrollment, error) {
	enrollments := make([]domain.Enrollment, 0)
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
		return nil, fmt.Errorf("query pending enrollments: %w", err)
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
			return nil, fmt.Errorf("scan pending enrollment: %w", err)
		}
		e.Account = derefText(account)
		e.RequestedIP = derefText(requestedIP)
		e.DecidedBy = derefText(decidedBy)
		e.DecisionNote = derefText(decisionNote)
		enrollments = append(enrollments, e)
	}
	if err := enrRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending enrollments: %w", err)
	}

	return enrollments, nil
}

func (r *UIRepo) loadForYouProjectAlerts(ctx context.Context, userID int64) ([]ports.UIProjectAlert, error) {
	alerts := make([]ports.UIProjectAlert, 0)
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
		return nil, fmt.Errorf("query project alerts: %w", err)
	}
	defer alertRows.Close()

	for alertRows.Next() {
		var item ports.UIProjectAlert
		if err := alertRows.Scan(
			&item.ID, &item.RepositoryID, &item.RepositoryKey, &item.RepositoryName, &item.Spaces, &item.AllSpaces,
			&item.Kind, &item.BaseVersion, &item.NewVersion, &item.ActorLabel,
			&item.Reason, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan project alert: %w", err)
		}
		alerts = append(alerts, item)
	}
	if err := alertRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project alerts: %w", err)
	}

	return alerts, nil
}

func (r *UIRepo) loadForYouUnseenHandoffs(ctx context.Context, userID int64, now time.Time) ([]ports.UIUnseenHandoff, error) {
	silentCutoff := now.UTC().Add(-time.Duration(domain.HandoffDefaultReturnDelayMins * float64(time.Minute)))
	handoffs := make([]ports.UIUnseenHandoff, 0)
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
		return nil, fmt.Errorf("query unseen handoffs: %w", err)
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
			return nil, fmt.Errorf("scan unseen handoff: %w", err)
		}
		item.Reason = derefText(reason)
		item.Silent = item.State == "done"
		handoffs = append(handoffs, item)
	}
	if err := handoffRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unseen handoffs: %w", err)
	}

	return handoffs, nil
}

func (r *UIRepo) loadForYouProjectDrifts(ctx context.Context, userID int64) ([]ports.UIProjectDrift, error) {
	drifts := make([]ports.UIProjectDrift, 0)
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
		return nil, fmt.Errorf("query project drifts: %w", err)
	}
	defer driftRows.Close()

	for driftRows.Next() {
		var item ports.UIProjectDrift
		if err := driftRows.Scan(
			&item.ID, &item.RepositoryID, &item.RepositoryKey, &item.RepositoryName, &item.Spaces, &item.AllSpaces,
			&item.MachineID, &item.MachineName, &item.Kind, &item.Subject,
			&item.Summary, &item.DetectedAt,
		); err != nil {
			return nil, fmt.Errorf("scan project drift: %w", err)
		}
		drifts = append(drifts, item)
	}
	if err := driftRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project drifts: %w", err)
	}

	return drifts, nil
}
