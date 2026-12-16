package postgres

// Orchestration runtime cursors: delivery cursor advance, turn waits and
// repository end context.

import (
	"agora/server/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// upsertDeliveryThreadReceipts advances the session's thread receipts, using the
// incremental out-of-order window after the first acknowledgement.
func (r *OrchestrationRepo) upsertDeliveryThreadReceipts(ctx context.Context, q Querier, sessionID, agentID, prevMsg, newMsg int64, mode string, now time.Time) error {
	var err error
	if prevMsg > 0 {
		// Incremental window matches the out-of-order commit lookback in
		// FetchUndeliveredItems, avoiding a full-history messages scan on
		// every acknowledgement.
		_, err = q.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			SELECT $1, m.thread_id, MAX(m.id), $5, $6
			FROM messages m
			WHERE m.id > GREATEST(0::bigint, $3 - 200)
			  AND m.id <= $4
			  AND m.deleted_at IS NULL
			  AND m.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
			  AND EXISTS (
			      SELECT 1 FROM thread_participants tp
			      WHERE tp.thread_id = m.thread_id
			        AND tp.agent_id = $2
			        AND (tp.session_id IS NULL OR tp.session_id = $1)
			        AND m.id > tp.reads_from
			  )
			GROUP BY m.thread_id
			ON CONFLICT (session_id, thread_id) DO UPDATE
			SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
			    received_at = EXCLUDED.received_at,
			    mode = EXCLUDED.mode
			WHERE thread_receipts.received_upto < EXCLUDED.received_upto
		`, sessionID, agentID, prevMsg, newMsg, now, mode)
	} else {
		// First acknowledgement for a session: use a per-thread backward
		// index lookup instead of scanning the entire messages table.
		_, err = q.Exec(ctx, `
			INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode)
			SELECT $1, tp.thread_id, MAX(m.id), $4, $5
			FROM thread_participants tp
			JOIN LATERAL (
			    SELECT id
			    FROM messages
			    WHERE thread_id = tp.thread_id
			      AND id <= $3
			      AND id > tp.reads_from
			      AND deleted_at IS NULL
			      AND xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
			    ORDER BY id DESC
			    LIMIT 1
			) m ON true
			WHERE tp.agent_id = $2
			  AND (tp.session_id IS NULL OR tp.session_id = $1)
			GROUP BY tp.thread_id
			ON CONFLICT (session_id, thread_id) DO UPDATE
			SET received_upto = GREATEST(thread_receipts.received_upto, EXCLUDED.received_upto),
			    received_at = EXCLUDED.received_at,
			    mode = EXCLUDED.mode
			WHERE thread_receipts.received_upto < EXCLUDED.received_upto
		`, sessionID, agentID, newMsg, now, mode)
	}
	if err != nil {
		return fmt.Errorf("upsert thread receipts for session %d: %w", sessionID, err)
	}
	return nil
}

// markRequestsReceivedOnCursor marks the acknowledged request statuses received.
func markRequestsReceivedOnCursor(ctx context.Context, q Querier, sessionID, agentID, prevMsg, newMsg int64, mode string, now time.Time) error {
	_, err := q.Exec(ctx, `
		UPDATE request_statuses rs
		SET received_at = COALESCE(rs.received_at, $5),
		    received_mode = COALESCE(rs.received_mode, $6),
		    received_session = COALESCE(rs.received_session, $1)
		WHERE rs.agent_id = $2
		  AND (rs.session_id IS NULL OR rs.session_id = $1)
		  AND rs.message_id <= $4
		  AND ($3 = 0::bigint OR rs.message_id > GREATEST(0::bigint, $3 - 200))
		  AND rs.received_at IS NULL
	`, sessionID, agentID, prevMsg, newMsg, now, mode)
	if err != nil {
		return fmt.Errorf("mark request statuses received for session %d: %w", sessionID, err)
	}
	return nil
}

// markBreadcrumbsReceivedOnCursor marks the acknowledged breadcrumbs received.
func markBreadcrumbsReceivedOnCursor(ctx context.Context, q Querier, sessionID, agentID, prevBC, newBC int64, mode string, now time.Time) error {
	_, err := q.Exec(ctx, `
		UPDATE breadcrumbs b
		SET received_at = COALESCE(b.received_at, $5),
		    received_mode = COALESCE(b.received_mode, $6)
		WHERE b.to_agent = $2
		  AND (b.to_session IS NULL OR b.to_session = $1)
		  AND b.id <= $4
		  AND ($3 = 0::bigint OR b.id > GREATEST(0::bigint, $3 - 200))
		  AND b.received_at IS NULL
		  AND b.xmin::text::xid8 < pg_snapshot_xmin(pg_current_snapshot())
	`, sessionID, agentID, prevBC, newBC, now, mode)
	if err != nil {
		return fmt.Errorf("mark breadcrumbs received for session %d: %w", sessionID, err)
	}
	return nil
}

func (r *OrchestrationRepo) AdvanceDeliveryCursor(
	ctx context.Context,
	sessionID, msgCursor, bcCursor int64,
	mode string,
	now time.Time,
) (int64, int64, error) {
	q := QuerierFromContext(ctx, r.pool)
	if mode != "push" && mode != "poll" {
		mode = "push"
	}
	var (
		agentID         int64
		prevMsg, prevBC int64
		newMsg, newBC   int64
	)
	err := q.QueryRow(ctx, `
		WITH prev AS (
			SELECT id, agent_id, inbox_msg_cursor, inbox_bc_cursor
			FROM sessions
			WHERE id = $1
			FOR UPDATE
		)
		UPDATE sessions s
		SET inbox_msg_cursor = GREATEST(prev.inbox_msg_cursor, $2),
		    inbox_bc_cursor = GREATEST(prev.inbox_bc_cursor, $3),
		    last_seen_at = $4
		FROM prev
		WHERE s.id = prev.id
		RETURNING prev.agent_id, prev.inbox_msg_cursor, prev.inbox_bc_cursor,
		          s.inbox_msg_cursor, s.inbox_bc_cursor
	`, sessionID, msgCursor, bcCursor, now).Scan(&agentID, &prevMsg, &prevBC, &newMsg, &newBC)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, domain.ErrNotFound
		}
		return 0, 0, fmt.Errorf("advance delivery cursor for session %d: %w", sessionID, err)
	}

	if newMsg > 0 {
		if err := r.upsertDeliveryThreadReceipts(ctx, q, sessionID, agentID, prevMsg, newMsg, mode, now); err != nil {
			return 0, 0, err
		}
		if err := markRequestsReceivedOnCursor(ctx, q, sessionID, agentID, prevMsg, newMsg, mode, now); err != nil {
			return 0, 0, err
		}
	}

	if newBC > 0 {
		if err := markBreadcrumbsReceivedOnCursor(ctx, q, sessionID, agentID, prevBC, newBC, mode, now); err != nil {
			return 0, 0, err
		}
		// Handoff-note reminder (#858): the first cursor advance reaching
		// the initial signal breadcrumb stamps its acknowledgement once.
		if _, err := q.Exec(ctx, `
			UPDATE handoffs
			SET note_signal_acked_at = $3
			WHERE session_id = $1
			  AND state = 'handoff_note'
			  AND note_signal_bc_id IS NOT NULL
			  AND note_signal_bc_id <= $2
			  AND note_signal_acked_at IS NULL
		`, sessionID, newBC, now); err != nil {
			return 0, 0, fmt.Errorf("stamp handoff note signal ack for session %d: %w", sessionID, err)
		}
	}

	return newMsg, newBC, nil
}

func (r *OrchestrationRepo) CreateTurnWait(
	ctx context.Context,
	sessionID, threadID, lineID int64,
	messageIDs []int64,
	since, now time.Time,
) (domain.TurnWait, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.TurnWait
	err := q.QueryRow(ctx, `
		INSERT INTO turn_waits (line_id, session_id, thread_id, message_ids, since, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING line_id, session_id, thread_id, message_ids, since, delivered_at, created_at
	`, lineID, sessionID, threadID, messageIDs, since, now).Scan(
		&out.LineID, &out.SessionID, &out.ThreadID, &out.MessageIDs,
		&out.Since, &out.DeliveredAt, &out.CreatedAt,
	)
	if err != nil {
		return domain.TurnWait{}, fmt.Errorf("create turn wait line %d: %w", lineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) GetTurnWait(ctx context.Context, sessionID, lineID int64) (domain.TurnWait, error) {
	q := QuerierFromContext(ctx, r.pool)
	var out domain.TurnWait
	err := q.QueryRow(ctx, `
		SELECT line_id, session_id, thread_id, message_ids, since, delivered_at, created_at
		FROM turn_waits
		WHERE session_id = $1 AND line_id = $2
	`, sessionID, lineID).Scan(
		&out.LineID, &out.SessionID, &out.ThreadID, &out.MessageIDs,
		&out.Since, &out.DeliveredAt, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.TurnWait{}, domain.ErrNotFound
		}
		return domain.TurnWait{}, fmt.Errorf("get turn wait (%d/%d): %w", sessionID, lineID, err)
	}
	return out, nil
}

func (r *OrchestrationRepo) MarkTurnWaitDelivered(ctx context.Context, sessionID, lineID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	tag, err := q.Exec(ctx, `
		UPDATE turn_waits
		SET delivered_at = $3
		WHERE session_id = $1 AND line_id = $2 AND delivered_at IS NULL
	`, sessionID, lineID, now)
	if err != nil {
		return false, fmt.Errorf("mark turn wait delivered (%d/%d): %w", sessionID, lineID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// resolveEndContextInput carries the session's repository resolution hints.
type resolveEndContextInput struct {
	ownerID      int64
	machineID    int64
	machineName  string
	repositoryID *int64
	remote       string
	root, wd     string
}

// resolveEndContextRepository resolves the session's repository from its linked id,
// normalized remote and machine presences, in the same order as the end context rules.
func resolveEndContextRepository(ctx context.Context, q Querier, in resolveEndContextInput) (int64, bool, error) {
	var repoID int64
	var err error
	found := false
	if in.repositoryID != nil {
		var owner int64
		err := q.QueryRow(ctx, `SELECT owner_user_id FROM repositories WHERE id = $1`, *in.repositoryID).Scan(&owner)
		if err == nil && owner == in.ownerID {
			repoID, found = *in.repositoryID, true
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, false, err
		}
	}
	if !found && in.remote != "" {
		repoID, found, err = resolveByRemoteKey(ctx, q, in.ownerID, in.remote)
		if err != nil {
			return 0, false, err
		}
	}
	repoID, found, err = resolveByPresencePaths(ctx, q, in, repoID, found)
	if err != nil {
		return 0, false, err
	}
	return repoID, found, nil
}

// lookupRepositoryByKey looks up a repository by canonical or alias key for an
// owner, returning found=false (and no error) when no row matches.
func lookupRepositoryByKey(ctx context.Context, q Querier, ownerID int64, key string) (int64, bool, error) {
	if key == "" {
		return 0, false, nil
	}
	var id int64
	err := q.QueryRow(ctx, `
		SELECT id FROM repositories WHERE owner_user_id = $1 AND canonical_key = $2
		UNION ALL
		SELECT repository_id FROM repository_key_aliases WHERE owner_user_id = $1 AND alias_key = $2
		LIMIT 1`, ownerID, key).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return 0, false, err
}

// resolveByRemoteKey resolves the repository from the normalized remote, applying the
// owner's forge aliases.
func resolveByRemoteKey(ctx context.Context, q Querier, ownerID int64, remote string) (int64, bool, error) {
	aliases := map[string]string{}
	arows, err := q.Query(ctx, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1`, ownerID)
	if err != nil {
		return 0, false, err
	}
	for arows.Next() {
		var a, c string
		if err := arows.Scan(&a, &c); err != nil {
			arows.Close()
			return 0, false, err
		}
		aliases[a] = c
	}
	arows.Close()
	return lookupRepositoryByKey(ctx, q, ownerID, domain.NormalizeRemote(remote, aliases))
}

// resolveByPresencePaths resolves the repository from the session's machine presence
// paths, falling back to derived repository keys.
func resolveByPresencePaths(ctx context.Context, q Querier, in resolveEndContextInput, repoID int64, found bool) (int64, bool, error) {
	for _, path := range []string{in.root, in.wd} {
		if found || path == "" {
			continue
		}
		var presenceID int64
		err := q.QueryRow(ctx, `
			SELECT p.repository_id FROM repository_presences p
			JOIN repositories rep ON rep.id = p.repository_id
			WHERE rep.owner_user_id = $1 AND p.machine_id = $2 AND p.path = $3 AND p.archived_at IS NULL
			ORDER BY p.id LIMIT 1`, in.ownerID, in.machineID, path).Scan(&presenceID)
		if err == nil {
			repoID, found = presenceID, true
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return repoID, found, err
		}
		id, ok, err := lookupRepositoryByKey(ctx, q, in.ownerID, domain.FallbackRepoKey(in.machineName, path))
		if err != nil {
			return repoID, found, err
		}
		if ok {
			repoID, found = id, true
		}
	}
	return repoID, found, nil
}

// followRepositoryMerges walks reversible merges up to the active repository.
func followRepositoryMerges(ctx context.Context, q Querier, repoID int64) (int64, error) {
	for depth := 0; depth < 16; depth++ {
		var into *int64
		if err := q.QueryRow(ctx, `SELECT merged_into_id FROM repositories WHERE id = $1`, repoID).Scan(&into); err != nil {
			return 0, err
		}
		if into == nil {
			break
		}
		repoID = *into
	}
	return repoID, nil
}

// GetRepositoryEndContext resolves the tracked repository of a session (following merges)
// and whether the session already touched its sheet. It returns a nil repository when the
// session's repository is ignored on its machine, belongs to another owner, or is untracked.
func (r *OrchestrationRepo) GetRepositoryEndContext(ctx context.Context, sessionID int64, authorLabel string) (domain.RepositoryEndContext, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out                       domain.RepositoryEndContext
		machineID, ownerID        int64
		machineName, agentRepo    string
		cwd, repoRoot, repoRemote *string
		repositoryID              *int64
		startedAt                 time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT a.machine_id, m.owner_user_id, m.name, a.repo, s.cwd, s.repo_root, s.repo_remote,
		       s.repository_id, s.started_at,
		       EXISTS (SELECT 1 FROM availabilities av WHERE av.liaison_session_id = s.id)
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(&machineID, &ownerID, &machineName, &agentRepo, &cwd, &repoRoot, &repoRemote,
		&repositoryID, &startedAt, &out.IsLiaison)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, domain.ErrNotFound
		}
		return out, fmt.Errorf("get repository end context %d: %w", sessionID, err)
	}
	if out.IsLiaison {
		return out, nil
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	root, wd, remote := deref(repoRoot), deref(cwd), deref(repoRemote)

	rows, err := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return out, fmt.Errorf("list ignored repositories: %w", err)
	}
	var ignored []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return out, err
		}
		ignored = append(ignored, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if domain.IsRepositoryIgnored(ignored, root, wd, agentRepo) {
		return out, nil
	}

	repoID, found, err := resolveEndContextRepository(ctx, q, resolveEndContextInput{
		ownerID: ownerID, machineID: machineID, machineName: machineName,
		repositoryID: repositoryID, remote: remote, root: root, wd: wd,
	})
	if err != nil {
		return out, err
	}
	if !found {
		return out, nil
	}
	repoID, err = followRepositoryMerges(ctx, q, repoID)
	if err != nil {
		return out, err
	}
	view := &domain.EndOfSessionRepoView{ID: repoID}
	if err := q.QueryRow(ctx, `SELECT display_name, status, current_version FROM repositories WHERE id = $1`, repoID).
		Scan(&view.DisplayName, &view.Status, &view.CurrentVersion); err != nil {
		return out, err
	}
	out.Repo = view
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM repository_sheet_versions WHERE repository_id = $1 AND author_session_id = $2)
		    OR ($3 <> '' AND EXISTS (SELECT 1 FROM repositories WHERE id = $1 AND verified_at >= $4 AND verified_by = $3))
	`, repoID, sessionID, authorLabel, startedAt).Scan(&out.Touched); err != nil {
		return out, err
	}
	return out, nil
}
