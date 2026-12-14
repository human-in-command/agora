package postgres

import (
	"context"
	"fmt"
	"strings"

	"agora/server/internal/ports"
)

var _ ports.UIDocumentsReadRepository = (*ContentRepo)(nil)

func deckInboxCandidateOrderSQL(userParam string) string {
	return `(t.state = 'open') DESC, EXISTS (
		SELECT 1 FROM thread_participants tp
		JOIN agents pa ON pa.id = tp.agent_id
		WHERE tp.thread_id = t.id
		  AND pa.agent_type IN ('human', 'humain')
		  AND pa.user_id = ` + userParam + `
	) DESC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC`
}

func (r *ContentRepo) ListHumanSelfAgentIDs(ctx context.Context, userID int64) (map[int64]struct{}, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human'
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("load human agents for user %d: %w", userID, err)
	}
	defer rows.Close()

	out := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan human agent id: %w", err)
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func (r *ContentRepo) ListDeckInboxRows(ctx context.Context, userID int64, threadID *int64, onlyIDs []int64) ([]ports.DeckInboxQueryRow, error) {
	q := QuerierFromContext(ctx, r.pool)
	args := []any{userID}
	whereParts := []string{
		"t.state <> 'archived'",
		// only a first draft is left out: a deck revised in a later round stays listed (#130)
		"NOT (COALESCE(NULLIF(d.state, ''), 'published') = 'draft' AND COALESCE(d.round, 1) <= 1)",
		visibleDeckThreadSQL,
	}
	selectPrefix := "SELECT DISTINCT ON (d.id)"
	orderSuffix := "ORDER BY d.id, " + deckInboxCandidateOrderSQL("$1")
	if threadID != nil {
		args = append(args, *threadID)
		whereParts = append(whereParts, fmt.Sprintf("dt.thread_id = $%d", len(args)))
		selectPrefix = "SELECT"
		orderSuffix = ""
	}
	if len(onlyIDs) > 0 {
		args = append(args, onlyIDs)
		whereParts = append(whereParts, fmt.Sprintf("d.id = ANY($%d::bigint[])", len(args)))
	}

	query := fmt.Sprintf(`
		%s d.id, dt.thread_id, t.subject, d.thread_id, ot.subject, dt.is_origin, dt.access_mode,
		       d.title, d.nature, d.audience,
		       COALESCE(NULLIF(d.state, ''), 'published'), COALESCE(d.round, 1), d.ready_at,
		       d.created_at, d.archived_at, dt.pinned_at, dt.pinned_by, d.owner_agent,
		       t.state, t.closed_at,
		       COALESCE(oa.name, ''), COALESCE(oa.agent_type, ''), COALESCE(oa.user_id, om.owner_user_id, 0),
		       COALESCE(NULLIF(ou.display_name, ''), ou.login, ''), COALESCE(cs.role, ''),
		       dr.seen_at, COALESCE(dr.max_block_id, 0), COALESCE(dr.max_remark_id, 0), COALESCE(dr.max_version_id, 0),
		       dr.opened_at, dr.filed_at, dr.filed_comment, dr.dismissed_at,
		       (SELECT COUNT(*) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL) AS live_blocks,
		       (SELECT COALESCE(MAX(b.version), 1) FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL) AS version_max,
		       (
		         EXISTS (SELECT 1 FROM blocks b WHERE b.deck_id = d.id AND b.archived_at IS NULL AND b.status = 'to_redo')
		         OR EXISTS (
		           SELECT 1 FROM block_remarks r
		           JOIN agents ra ON ra.id = r.by_agent
		           WHERE r.deck_id = d.id AND ra.agent_type = 'human' AND r.resolved_at IS NULL
		             AND r.at >= COALESCE(
		               (SELECT MAX(b2.updated_at) FROM blocks b2 WHERE b2.deck_id = d.id AND b2.updated_by <> r.by_agent),
		               '-infinity'::timestamptz
		             )
		         )
		       ) AS waiting_agent,
		       (SELECT MAX(b.updated_at) FROM blocks b WHERE b.deck_id = d.id) AS block_updated_at,
		       (SELECT MAX(r.at) FROM block_remarks r WHERE r.deck_id = d.id) AS remark_at
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		JOIN threads t ON t.id = dt.thread_id
		JOIN threads ot ON ot.id = d.thread_id
		LEFT JOIN agents oa ON oa.id = d.owner_agent
		LEFT JOIN machines om ON om.id = oa.machine_id
		LEFT JOIN users ou ON ou.id = COALESCE(oa.user_id, om.owner_user_id)
		LEFT JOIN sessions cs ON cs.id = d.created_session
		LEFT JOIN deck_reads dr ON dr.deck_id = d.id AND dr.user_id = $1
		WHERE %s
		%s
	`, selectPrefix, strings.Join(whereParts, " AND "), orderSuffix)

	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query deck inbox rows: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckInboxQueryRow, 0)
	for rows.Next() {
		var row ports.DeckInboxQueryRow
		if err := rows.Scan(
			&row.ID, &row.ThreadID, &row.ThreadSubject, &row.OriginThreadID, &row.OriginThreadSubject, &row.IsOrigin, &row.AccessMode,
			&row.Title, &row.Nature, &row.Audience,
			&row.DeckState, &row.Round, &row.ReadyAt,
			&row.CreatedAt, &row.ArchivedAt, &row.PinnedAt, &row.PinnedBy, &row.OwnerAgent,
			&row.ThreadState, &row.ThreadClosedAt,
			&row.Author, &row.OwnerAgentType, &row.OwnerUserID, &row.OwnerDisplayName, &row.AuthorRole,
			&row.SeenAt, &row.MaxBlockID, &row.MaxRemarkID, &row.MaxVersionID,
			&row.OpenedAt, &row.FiledAt, &row.FiledComment, &row.DismissedAt,
			&row.LiveBlocks, &row.VersionMax, &row.WaitingAgent,
			&row.BlockUpdatedAt, &row.RemarkAt,
		); err != nil {
			return nil, fmt.Errorf("scan deck inbox row: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck inbox rows: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListDeckToReviewBlocks(ctx context.Context, deckIDs []int64) ([]ports.DeckToReviewBlockRow, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	// `content` is only read to recognise a heading of a block that predates per-panel
	// choices: a long or plain text is not carried over.
	// Two NOT EXISTS rather than one with an OR, which would rule out the indexes.
	rows, err := q.Query(ctx, `
		SELECT b.deck_id, b.type, b.status, b.choices, d.nature, d.choice,
		       CASE
		         WHEN b.type = 'text' AND octet_length(b.content) <= 4096
		              AND ltrim(b.content, E' \t\n\v\f\r\u00a0') LIKE '#%'
		         THEN b.content
		       END
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.deck_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		  AND (jsonb_array_length(b.choices) > 0 OR (b.choices IS NULL AND d.nature = 'decide'))
		  AND COALESCE(b.status, '') IN ('', 'to_review', 'a_voir')
		  AND NOT EXISTS (
		    SELECT 1 FROM block_remarks r
		    JOIN agents a ON a.id = r.by_agent
		    WHERE a.agent_type = 'human' AND r.block_id = b.id
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM blocks c
		    JOIN block_remarks r ON r.block_id = c.id
		    JOIN agents a ON a.id = r.by_agent
		    WHERE a.agent_type = 'human' AND c.panel_id = b.id
		  )
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query blocks to review: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckToReviewBlockRow, 0)
	for rows.Next() {
		var row ports.DeckToReviewBlockRow
		if err := rows.Scan(&row.DeckID, &row.BlockType, &row.Status, &row.ChoicesJSON, &row.DeckNature, &row.DeckChoicesJSON, &row.Content); err != nil {
			return nil, fmt.Errorf("scan block to review: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate blocks to review: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListAddedDeckBlockRefs(ctx context.Context, userID int64, deckIDs []int64) ([]ports.DeckBlockAuthorRef, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT b.id, b.deck_id, b.created_by
		FROM blocks b
		LEFT JOIN deck_reads dr ON dr.deck_id = b.deck_id AND dr.user_id = $1
		WHERE b.deck_id = ANY($2::bigint[])
		  AND b.id > COALESCE(dr.max_block_id, 0)
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query added deck blocks: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckBlockAuthorRef, 0)
	for rows.Next() {
		var ref ports.DeckBlockAuthorRef
		if err := rows.Scan(&ref.BlockID, &ref.DeckID, &ref.ActorAgentID); err != nil {
			return nil, fmt.Errorf("scan added deck block: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate added deck blocks: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListModifiedDeckVersionRefs(ctx context.Context, userID int64, deckIDs []int64) ([]ports.DeckBlockAuthorRef, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT v.block_id, b.deck_id, v.by_agent
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		LEFT JOIN deck_reads dr ON dr.deck_id = b.deck_id AND dr.user_id = $1
		WHERE b.deck_id = ANY($2::bigint[])
		  AND v.id > COALESCE(dr.max_version_id, 0)
		  AND v.operation <> 'add'
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query modified deck versions: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckBlockAuthorRef, 0)
	for rows.Next() {
		var ref ports.DeckBlockAuthorRef
		if err := rows.Scan(&ref.BlockID, &ref.DeckID, &ref.ActorAgentID); err != nil {
			return nil, fmt.Errorf("scan modified deck version: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate modified deck versions: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListNewDeckRemarkRefs(ctx context.Context, userID int64, deckIDs []int64) ([]ports.DeckRemarkNewsRef, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT r.deck_id, r.by_agent, (a.agent_type = 'human') AS is_human
		FROM block_remarks r
		JOIN agents a ON a.id = r.by_agent
		LEFT JOIN deck_reads dr ON dr.deck_id = r.deck_id AND dr.user_id = $1
		WHERE r.deck_id = ANY($2::bigint[])
		  AND r.id > COALESCE(dr.max_remark_id, 0)
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck remarks news: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckRemarkNewsRef, 0)
	for rows.Next() {
		var ref ports.DeckRemarkNewsRef
		if err := rows.Scan(&ref.DeckID, &ref.ByAgent, &ref.IsHuman); err != nil {
			return nil, fmt.Errorf("scan deck remark news: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck remarks news: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListDeckPreviewBlocks(ctx context.Context, deckIDs []int64) ([]ports.DeckPreviewBlockRow, error) {
	if len(deckIDs) == 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT b.deck_id, b.type,
		       CASE WHEN b.type = 'text' THEN LEFT(COALESCE(b.content, ''), 2048) ELSE '' END,
		       b.attachment_id, COALESCE(a.name, ''), COALESCE(a.content_type, '')
		FROM blocks b
		LEFT JOIN attachments a ON a.id = b.attachment_id
		WHERE b.deck_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		ORDER BY b.deck_id ASC, b.position ASC, b.id ASC
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck previews: %w", err)
	}
	defer rows.Close()

	out := make([]ports.DeckPreviewBlockRow, 0)
	for rows.Next() {
		var row ports.DeckPreviewBlockRow
		if err := rows.Scan(&row.DeckID, &row.BlockType, &row.Content, &row.AttachmentID, &row.AttachmentName, &row.AttachmentContentType); err != nil {
			return nil, fmt.Errorf("scan deck preview block: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck preview blocks: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) ListAttachmentParentDecks(ctx context.Context, attachmentIDs []int64) (map[int64]ports.AttachmentDeckInfo, error) {
	out := make(map[int64]ports.AttachmentDeckInfo, len(attachmentIDs))
	if len(attachmentIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (b.attachment_id)
		       b.attachment_id, d.id, d.title
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.attachment_id = ANY($1::bigint[])
		  AND b.archived_at IS NULL
		ORDER BY b.attachment_id ASC, b.id ASC
	`, attachmentIDs)
	if err != nil {
		return nil, fmt.Errorf("query attachment parent decks: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			attID int64
			info  ports.AttachmentDeckInfo
		)
		if err := rows.Scan(&attID, &info.DeckID, &info.DocumentTitle); err != nil {
			return nil, fmt.Errorf("scan attachment parent deck: %w", err)
		}
		out[attID] = info
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attachment parent decks: %w", err)
	}
	return out, nil
}
