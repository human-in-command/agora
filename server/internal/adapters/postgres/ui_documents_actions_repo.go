package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/ports"
)

var _ ports.UIDocumentActionsRepository = (*ContentRepo)(nil)

const visibleDeckThreadSQL = `(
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
)`

const upsertDeckReadMarkerSQL = `
	INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id)
	VALUES (
		$1, $2, $3,
		(SELECT COALESCE(MAX(id), 0) FROM blocks),
		(SELECT COALESCE(MAX(id), 0) FROM block_remarks),
		(SELECT COALESCE(MAX(id), 0) FROM block_versions)
	)
	ON CONFLICT (user_id, deck_id) DO UPDATE SET
		seen_at = EXCLUDED.seen_at,
		max_block_id = EXCLUDED.max_block_id,
		max_remark_id = EXCLUDED.max_remark_id,
		max_version_id = EXCLUDED.max_version_id
`

const seedDeckReadRowSQL = `
	INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id)
	VALUES (
		$1, $2, $3,
		(SELECT COALESCE(MAX(id), 0) FROM blocks),
		(SELECT COALESCE(MAX(id), 0) FROM block_remarks),
		(SELECT COALESCE(MAX(id), 0) FROM block_versions)
	)
	ON CONFLICT (user_id, deck_id) DO NOTHING
`

func (r *ContentRepo) IsDeckVisibleInThread(ctx context.Context, userID, deckID, threadID int64) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	err := q.QueryRow(ctx, fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM deck_threads dt
			JOIN decks d ON d.id = dt.deck_id
			JOIN threads t ON t.id = dt.thread_id
			WHERE dt.deck_id = $2 AND dt.thread_id = $3
			  AND %s
		)
	`, visibleDeckThreadSQL), userID, deckID, threadID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check deck visibility for visit: %w", err)
	}
	return exists, nil
}

func (r *ContentRepo) GetDeckReadFiledAt(ctx context.Context, userID, deckID int64) (*time.Time, error) {
	q := QuerierFromContext(ctx, r.pool)
	var filedAt *time.Time
	err := q.QueryRow(ctx, `
		SELECT filed_at FROM deck_reads WHERE user_id = $1 AND deck_id = $2
	`, userID, deckID).Scan(&filedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("load existing deck read: %w", err)
	}
	return filedAt, nil
}

func (r *ContentRepo) UpsertDeckReadMarker(ctx context.Context, userID, deckID int64, seenAt time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, upsertDeckReadMarkerSQL, userID, deckID, seenAt); err != nil {
		return fmt.Errorf("upsert deck read marker: %w", err)
	}
	return nil
}

func (r *ContentRepo) SeedDeckReadRow(ctx context.Context, userID, deckID int64, seenAt time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, seedDeckReadRowSQL, userID, deckID, seenAt); err != nil {
		return fmt.Errorf("seed deck read row: %w", err)
	}
	return nil
}

func (r *ContentRepo) UpdateDeckReadFiled(ctx context.Context, userID, deckID int64, filedAt time.Time, signalledAt *time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE deck_reads
		SET filed_at = $1,
		    filed_comment = CASE WHEN opened_at IS NULL THEN 'unopened' ELSE 'read' END,
		    signalled_at = $4
		WHERE user_id = $2 AND deck_id = $3
	`, filedAt, userID, deckID, signalledAt); err != nil {
		return fmt.Errorf("update deck filed state: %w", err)
	}
	return nil
}

func (r *ContentRepo) MarkHumanDeckReviewed(ctx context.Context, deckID int64, reviewedAt time.Time) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE decks
		SET state = 'reviewed', reviewed_at = $1
		WHERE id = $2 AND audience = 'human'
	`, reviewedAt, deckID); err != nil {
		return fmt.Errorf("mark deck reviewed on file: %w", err)
	}
	return nil
}

func (r *ContentRepo) UpdateDeckReadTakenOut(ctx context.Context, userID, deckID int64, dismissedAt time.Time, resetToNew bool) error {
	q := QuerierFromContext(ctx, r.pool)
	updateSQL := `
		UPDATE deck_reads
		SET filed_at = NULL, filed_comment = NULL, signalled_at = NULL, dismissed_at = $1
		WHERE user_id = $2 AND deck_id = $3
	`
	if resetToNew {
		updateSQL = `
			UPDATE deck_reads
			SET filed_at = NULL, filed_comment = NULL, signalled_at = NULL, dismissed_at = $1, opened_at = NULL
			WHERE user_id = $2 AND deck_id = $3
		`
	}
	if _, err := q.Exec(ctx, updateSQL, dismissedAt, userID, deckID); err != nil {
		return fmt.Errorf("update deck state: %w", err)
	}
	return nil
}

func (r *ContentRepo) UpdateDeckReadOpened(ctx context.Context, userID, deckID int64, openedAt time.Time, clearFiled bool) error {
	q := QuerierFromContext(ctx, r.pool)
	updateSQL := `UPDATE deck_reads SET opened_at = $1 WHERE user_id = $2 AND deck_id = $3`
	if clearFiled {
		updateSQL = `UPDATE deck_reads SET opened_at = $1, filed_at = NULL, filed_comment = NULL, signalled_at = NULL WHERE user_id = $2 AND deck_id = $3`
	}
	if _, err := q.Exec(ctx, updateSQL, openedAt, userID, deckID); err != nil {
		return fmt.Errorf("update deck opened_at: %w", err)
	}
	return nil
}
