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
)

func (r *SessionRepo) ListAndMarkWelcomeRequests(ctx context.Context, agentID, sessionID int64, limit int, effectiveMode string, now time.Time) ([]domain.WelcomeRequestItem, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = domain.WelcomeShownMarks
	}
	if effectiveMode != "push" && effectiveMode != "poll" {
		effectiveMode = "poll"
	}
	total, err := countWelcomeRequests(ctx, q, agentID, sessionID)
	if err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []domain.WelcomeRequestItem{}, 0, nil
	}
	raw, msgIDs, err := loadWelcomeRequests(ctx, q, agentID, sessionID, limit, now)
	if err != nil {
		return nil, 0, err
	}
	if err := markWelcomeRequestsReceived(ctx, q, msgIDs, sessionID, agentID, now, effectiveMode); err != nil {
		return nil, 0, err
	}
	return buildWelcomeRequestItems(raw, now, effectiveMode), total, nil
}

type welcomeRequestRaw struct {
	item          domain.WelcomeRequestItem
	authorAgentID int64
	authorType    string
	authorOwner   string
	rsID          int64
	startedAt     *time.Time
}

func countWelcomeRequests(ctx context.Context, q Querier, agentID, sessionID int64) (int, error) {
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
		return 0, fmt.Errorf("count welcome requests: %w", err)
	}

	return total, nil
}

func loadWelcomeRequests(ctx context.Context, q Querier, agentID, sessionID int64, limit int, now time.Time) ([]welcomeRequestRaw, []int64, error) {
	rows, err := q.Query(ctx, `
		SELECT m.id,
		       m.thread_id,
		       t.subject,
		       COALESCE(a.id, 0),
		       COALESCE(a.agent_type, ''),
		       COALESCE(NULLIF(au.display_name, ''), au.login, ''),
		       CASE
		         WHEN a.id IS NULL THEN 'Odea'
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
		return nil, nil, fmt.Errorf("list welcome requests: %w", err)
	}
	defer rows.Close()

	var raw []welcomeRequestRaw
	var msgIDs []int64
	var foreignAuthorIDs []int64
	for rows.Next() {
		var rr welcomeRequestRaw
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
			return nil, nil, fmt.Errorf("scan welcome request: %w", err)
		}
		if rr.item.External && rr.authorAgentID > 0 && !domain.IsHumanAgentType(rr.authorType) && !domain.IsGuestAgentType(rr.authorType) {
			foreignAuthorIDs = append(foreignAuthorIDs, rr.authorAgentID)
		}
		rr.item.Ago = domain.WelcomeAgo(rr.item.CreatedAt, now)
		raw = append(raw, rr)
		msgIDs = append(msgIDs, rr.item.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate welcome requests: %w", err)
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

	return raw, msgIDs, nil
}

func markWelcomeRequestsReceived(ctx context.Context, q Querier, msgIDs []int64, sessionID, agentID int64, now time.Time, effectiveMode string) error {
	// Mark listed requests as received (first receipt wins).
	if len(msgIDs) > 0 {
		_, err := q.Exec(ctx, `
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
			return fmt.Errorf("mark welcome requests received: %w", err)
		}
	}

	return nil
}

func buildWelcomeRequestItems(raw []welcomeRequestRaw, now time.Time, effectiveMode string) []domain.WelcomeRequestItem {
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
	return out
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

func (r *SessionRepo) GetWelcomeRepositoryInput(ctx context.Context, ownerUserID, machineID int64, repositoryID *int64, repoName, cwd string) (*domain.WelcomeRepoInput, error) {
	if ownerUserID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	ignoredKeys, ignored := loadWelcomeIgnoredKeys(ctx, q, machineID, cwd, repoName)
	if ignored {
		return nil, nil
	}
	repoID, presencePath := resolveWelcomeRepositoryID(ctx, q, ownerUserID, machineID, repositoryID, ignoredKeys, cwd, repoName)
	if repoID == 0 {
		return nil, nil
	}
	in, err := loadWelcomeRepositoryRow(ctx, q, repoID, machineID, ignoredKeys, presencePath, cwd)
	if err != nil {
		return nil, err
	}
	if in == nil {
		return nil, nil
	}
	if err := loadWelcomeRepositorySheet(ctx, q, in); err != nil {
		return nil, err
	}
	if err := loadWelcomeRepositoryDrifts(ctx, q, in); err != nil {
		return nil, err
	}
	return in, nil
}

func loadWelcomeIgnoredKeys(ctx context.Context, q Querier, machineID int64, cwd, repoName string) ([]string, bool) {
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
			return ignoredKeys, true
		}
	}

	return ignoredKeys, false
}

func resolveWelcomeRepositoryID(ctx context.Context, q Querier, ownerUserID, machineID int64, repositoryID *int64, ignoredKeys []string, cwd, repoName string) (int64, string) {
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
	return repoID, presencePath
}

func loadWelcomeRepositoryRow(ctx context.Context, q Querier, repoID, machineID int64, ignoredKeys []string, presencePath, cwd string) (*domain.WelcomeRepoInput, error) {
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
	return &in, nil
}

func loadWelcomeRepositorySheet(ctx context.Context, q Querier, in *domain.WelcomeRepoInput) error {
	if in.CurrentVersion > 0 {
		var (
			issuesRaw []byte
			createdAt time.Time
		)
		err := q.QueryRow(ctx, `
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
			return fmt.Errorf("welcome repository %d sheet v%d: %w", in.ID, in.CurrentVersion, err)
		}
	}
	return nil
}

func loadWelcomeRepositoryDrifts(ctx context.Context, q Querier, in *domain.WelcomeRepoInput) error {
	driftRows, err := q.Query(ctx, `
		SELECT id, machine_id, summary, detected_at
		FROM repository_drifts
		WHERE repository_id = $1 AND resolved_at IS NULL
		ORDER BY detected_at ASC, id ASC
	`, in.ID)
	if err != nil {
		return fmt.Errorf("welcome repository %d drifts: %w", in.ID, err)
	}
	defer driftRows.Close()
	for driftRows.Next() {
		var d domain.WelcomeRepoDriftInput
		if err := driftRows.Scan(&d.ID, &d.MachineID, &d.Summary, &d.DetectedAt); err != nil {
			return fmt.Errorf("scan welcome repository drift: %w", err)
		}
		in.Drifts = append(in.Drifts, d)
	}
	if err := driftRows.Err(); err != nil {
		return fmt.Errorf("iterate welcome repository drifts: %w", err)
	}
	return nil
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
