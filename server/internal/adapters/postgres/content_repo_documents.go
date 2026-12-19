package postgres

// ContentRepo documents and attachments: creation, reads, version updates and
// listings.

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *ContentRepo) CreateDocument(ctx context.Context, doc domain.Document, pinned bool, actorLabel string, now time.Time) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	audience := doc.Audience
	if audience == "" {
		audience = "human"
	}
	var pinnedAt *time.Time
	var pinnedBy *string
	if pinned {
		t := now
		pinnedAt = &t
		if actorLabel != "" {
			lbl := actorLabel
			pinnedBy = &lbl
		}
	}

	var deckID int64
	err := q.QueryRow(ctx, `
		INSERT INTO decks (
			thread_id, title, owner_agent, created_session, created_at,
			nature, audience, pinned_at, pinned_by,
			state, round, ready_at, ready_by, ready_session
		) VALUES ($1, $2, $3, $4, $5, 'read', $6, $7, $8, 'ready', 1, $5, $3, $4)
		RETURNING id
	`, doc.ThreadID, doc.Title, doc.CreatedBy, doc.CreatedSession, now, audience, pinnedAt, pinnedBy).Scan(&deckID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create backing deck for document: %w", err)
	}

	var blockID int64
	err = q.QueryRow(ctx, `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, content, version,
			created_by, created_session, created_at,
			owner_agent, updated_by, updated_session, updated_at, choices, beside
		) VALUES ($1, $2, 1, 1, 'text', $3, 1, $4, $5, $6, $4, $4, $5, $6, '[]', FALSE)
		RETURNING id
	`, deckID, doc.ThreadID, doc.Content, doc.CreatedBy, doc.CreatedSession, now).Scan(&blockID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create backing block for document: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, round, operation, content, position, archived, by_agent, by_session, at)
		VALUES ($1, 1, 1, 'add', $2, 1, FALSE, $3, $4, $5)
	`, blockID, doc.Content, doc.CreatedBy, doc.CreatedSession, now)
	if err != nil {
		return domain.Document{}, fmt.Errorf("create initial document block version: %w", err)
	}

	var docID int64
	err = q.QueryRow(ctx, `
		INSERT INTO documents (thread_id, deck_id, title, content, created_by, created_session, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, doc.ThreadID, deckID, doc.Title, doc.Content, doc.CreatedBy, doc.CreatedSession, now).Scan(&docID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("insert document: %w", err)
	}

	return r.GetDocument(ctx, doc.ThreadID, docID)
}

func (r *ContentRepo) GetDocument(ctx context.Context, threadID, docID int64) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Document
		pinnedBy    *string
		archivedBy  *string
		audience    *string
		sessionCode *string
		sessionRole *string
		version     *int
	)
	err := q.QueryRow(ctx, `
		SELECT
			d.id, d.thread_id, d.deck_id, d.title,
			COALESCE((SELECT b.content FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), d.content),
			d.created_by, d.created_session, d.created_at, dt.attached_at, d.archived_at, d.archived_by,
			dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_by END),
			COALESCE((SELECT b.version FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), 1),
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM documents d
		LEFT JOIN decks dk ON dk.id = d.deck_id
		LEFT JOIN deck_threads dt ON dt.deck_id = d.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.created_session
		WHERE (d.thread_id = $1 OR dt.thread_id = $1) AND d.id = $2
	`, threadID, docID).Scan(
		&out.ID, &out.ThreadID, &out.DeckID, &out.Title, &out.Content,
		&out.CreatedBy, &out.CreatedSession, &out.CreatedAt, &out.AttachedAt, &out.ArchivedAt, &archivedBy,
		&audience, &out.PinnedAt, &pinnedBy,
		&version,
		&out.Author.Name, &out.Author.Machine, &out.Author.AgentType, &out.Author.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Document{}, domain.ErrNotFound
		}
		return domain.Document{}, fmt.Errorf("get document (%d, %d): %w", threadID, docID, err)
	}
	out.Author.AgentID = out.CreatedBy
	out.Author.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Author.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Author.SessionRole = *sessionRole
	}
	if audience != nil {
		out.Audience = *audience
	} else {
		out.Audience = "human"
	}
	if pinnedBy != nil {
		out.PinnedBy = *pinnedBy
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	if version != nil && *version > 0 {
		out.Version = *version
	} else {
		out.Version = 1
	}
	return out, nil
}

func (r *ContentRepo) ListDocuments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Document, error) {
	return r.listDocuments(ctx, threadID, includeArchived, limit, true)
}

// ListDocumentHeads lists the documents of a thread like ListDocuments, without
// their text: Content is empty and Version is 1. It is for lists that show a
// title, an author and a date, and must not read every document in full.
func (r *ContentRepo) ListDocumentHeads(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Document, error) {
	return r.listDocuments(ctx, threadID, includeArchived, limit, false)
}

func (r *ContentRepo) listDocuments(ctx context.Context, threadID int64, includeArchived bool, limit int, withContent bool) ([]domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	contentExpr, versionExpr, blockJoin := "''", "1", ""
	if withContent {
		contentExpr, versionExpr = "COALESCE(fb.content, d.content)", "COALESCE(fb.version, 1)"
		blockJoin = `LEFT JOIN LATERAL (
			SELECT b.content, b.version
			FROM blocks b
			WHERE b.deck_id = d.deck_id
			ORDER BY b.position ASC
			LIMIT 1
		) fb ON d.deck_id IS NOT NULL`
	}
	rows, err := q.Query(ctx, `
		SELECT
			d.id, d.thread_id, d.deck_id, d.title,
			`+contentExpr+`,
			d.created_by, d.created_session, d.created_at, dt.attached_at, d.archived_at, d.archived_by,
			dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin OR dt.thread_id IS NULL THEN dk.pinned_by END),
			`+versionExpr+`,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM documents d
		LEFT JOIN decks dk ON dk.id = d.deck_id
		LEFT JOIN deck_threads dt ON dt.deck_id = d.deck_id AND dt.thread_id = $1
		`+blockJoin+`
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = d.created_session
		WHERE (d.thread_id = $1 OR dt.thread_id = $1)
		  AND ($2::boolean OR d.archived_at IS NULL)
		ORDER BY d.id ASC
		LIMIT $3
	`, threadID, includeArchived, limit)
	if err != nil {
		return nil, fmt.Errorf("list documents in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.Document
	for rows.Next() {
		var (
			d           domain.Document
			pinnedBy    *string
			archivedBy  *string
			audience    *string
			sessionCode *string
			sessionRole *string
			version     *int
		)
		if err := rows.Scan(
			&d.ID, &d.ThreadID, &d.DeckID, &d.Title, &d.Content,
			&d.CreatedBy, &d.CreatedSession, &d.CreatedAt, &d.AttachedAt, &d.ArchivedAt, &archivedBy,
			&audience, &d.PinnedAt, &pinnedBy,
			&version,
			&d.Author.Name, &d.Author.Machine, &d.Author.AgentType, &d.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan document: %w", err)
		}
		d.Author.AgentID = d.CreatedBy
		d.Author.SessionID = d.CreatedSession
		if sessionCode != nil {
			d.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			d.Author.SessionRole = *sessionRole
		}
		if audience != nil {
			d.Audience = *audience
		} else {
			d.Audience = "human"
		}
		if pinnedBy != nil {
			d.PinnedBy = *pinnedBy
		}
		if archivedBy != nil {
			d.ArchivedBy = *archivedBy
		}
		if version != nil && *version > 0 {
			d.Version = *version
		} else {
			d.Version = 1
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *ContentRepo) UpdateDocumentVersion(
	ctx context.Context,
	threadID, docID int64,
	title, content string,
	pinned *bool,
	actorAgentID int64,
	actorSessionID *int64,
	actorLabel string,
	now time.Time,
) (domain.Document, error) {
	q := QuerierFromContext(ctx, r.pool)
	cur, err := r.GetDocument(ctx, threadID, docID)
	if err != nil {
		return domain.Document{}, err
	}

	_, err = q.Exec(ctx, `
		UPDATE documents
		SET title = $1, content = $2
		WHERE id = $3
	`, title, content, docID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("update document %d: %w", docID, err)
	}

	if cur.DeckID != nil {
		if err := syncBackingDeckOnDocumentUpdate(ctx, q, *cur.DeckID, threadID, title, pinned, actorLabel, now); err != nil {
			return domain.Document{}, err
		}
		if err := bumpDocumentBlockVersion(ctx, q, *cur.DeckID, content, actorAgentID, actorSessionID, now); err != nil {
			return domain.Document{}, err
		}
	}

	return r.GetDocument(ctx, threadID, docID)
}

// syncBackingDeckOnDocumentUpdate mirrors a document edit onto its backing deck
// (title, pin state) when the document is deck-backed.
func syncBackingDeckOnDocumentUpdate(ctx context.Context, q Querier, deckID, threadID int64, title string, pinned *bool, actorLabel string, now time.Time) error {
	var err error
	if pinned != nil {
		if *pinned {
			_, err = q.Exec(ctx, `UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4`, now, actorLabel, deckID, threadID)
			if err == nil {
				_, err = q.Exec(ctx, `UPDATE decks SET title = $1, pinned_at = CASE WHEN thread_id = $4 THEN $2 ELSE pinned_at END, pinned_by = CASE WHEN thread_id = $4 THEN $3 ELSE pinned_by END WHERE id = $5`, title, now, actorLabel, threadID, deckID)
			}
		} else {
			_, err = q.Exec(ctx, `UPDATE deck_threads SET pinned_at = NULL, pinned_by = NULL WHERE deck_id = $1 AND thread_id = $2`, deckID, threadID)
			if err == nil {
				_, err = q.Exec(ctx, `UPDATE decks SET title = $1, pinned_at = CASE WHEN thread_id = $2 THEN NULL ELSE pinned_at END, pinned_by = CASE WHEN thread_id = $2 THEN NULL ELSE pinned_by END WHERE id = $3`, title, threadID, deckID)
			}
		}
	} else {
		_, err = q.Exec(ctx, `UPDATE decks SET title = $1 WHERE id = $2`, title, deckID)
	}
	if err != nil {
		return fmt.Errorf("update backing deck %d: %w", deckID, err)
	}
	return nil
}

// bumpDocumentBlockVersion increments the deck-backed document's first block and
// records the edit in its version history.
func bumpDocumentBlockVersion(ctx context.Context, q Querier, deckID int64, content string, actorAgentID int64, actorSessionID *int64, now time.Time) error {
	var blockID int64
	var newVersion, blockRound int
	err := q.QueryRow(ctx, `
		UPDATE blocks
		SET content = $1, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = (
			SELECT id FROM blocks WHERE deck_id = $5 ORDER BY position ASC LIMIT 1
		)
		RETURNING id, version, round
	`, content, actorAgentID, actorSessionID, now, deckID).Scan(&blockID, &newVersion, &blockRound)
	if err != nil {
		return fmt.Errorf("increment document block version: %w", err)
	}
	if blockRound <= 0 {
		blockRound = 1
	}

	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, round, operation, content, position, archived, by_agent, by_session, at)
		VALUES ($1, $2, $3, 'edit', $4, 1, FALSE, $5, $6, $7)
	`, blockID, newVersion, blockRound, content, actorAgentID, actorSessionID, now)
	if err != nil {
		return fmt.Errorf("insert document block version %d: %w", newVersion, err)
	}
	return nil
}

// SetDocumentArchived writes the archive markers of one document, or clears them
// when archivedAt is nil. Callers keep the surrounding gesture in one transaction.
func (r *ContentRepo) SetDocumentArchived(ctx context.Context, threadID, docID int64, archivedAt *time.Time, archivedBy *string) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE documents SET archived_at = $1, archived_by = $2 WHERE id = $3 AND thread_id = $4
	`, archivedAt, archivedBy, docID, threadID); err != nil {
		return fmt.Errorf("set document %d archived: %w", docID, err)
	}
	return nil
}

// --- Attachments ---

func (r *ContentRepo) CreateAttachment(ctx context.Context, att domain.Attachment, now time.Time) (domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO attachments (
			thread_id, message_id, name, content_type, size_bytes, sha256, object_key,
			created_by, created_session, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, att.ThreadID, att.MessageID, att.Name, att.ContentType, att.SizeBytes, att.SHA256, att.ObjectKey,
		att.CreatedBy, att.CreatedSession, now,
	).Scan(&id)
	if err != nil {
		return domain.Attachment{}, fmt.Errorf("insert attachment: %w", err)
	}
	if att.MessageID != nil && *att.MessageID > 0 {
		if _, err := q.Exec(ctx, `UPDATE messages SET carrier = TRUE WHERE id = $1`, *att.MessageID); err != nil {
			return domain.Attachment{}, fmt.Errorf("mark carrier message %d: %w", *att.MessageID, err)
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO message_files (message_id, attachment_id, position)
			VALUES ($1, $2, 1)
			ON CONFLICT DO NOTHING
		`, *att.MessageID, id); err != nil {
			return domain.Attachment{}, fmt.Errorf("link carrier message file (%d, %d): %w", *att.MessageID, id, err)
		}
	}
	return r.GetAttachment(ctx, att.ThreadID, id)
}

func (r *ContentRepo) GetAttachment(ctx context.Context, threadID, attID int64) (domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Attachment
		archivedBy  *string
		sessionCode *string
		sessionRole *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			att.id, att.thread_id, att.message_id, att.name, att.content_type,
			att.size_bytes, att.sha256, att.object_key,
			att.created_by, att.created_session, att.created_at, att.archived_at, att.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM attachments att
		JOIN agents a ON a.id = att.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = att.created_session
		WHERE att.id = $2
		  AND (
			att.thread_id = $1
			OR EXISTS (
				SELECT 1
				FROM blocks b
				JOIN deck_threads dt ON dt.deck_id = b.deck_id
				WHERE b.attachment_id = att.id
				  AND dt.thread_id = $1
			)
		  )
	`, threadID, attID).Scan(
		&out.ID, &out.ThreadID, &out.MessageID, &out.Name, &out.ContentType,
		&out.SizeBytes, &out.SHA256, &out.ObjectKey,
		&out.CreatedBy, &out.CreatedSession, &out.CreatedAt, &out.ArchivedAt, &archivedBy,
		&out.Author.Name, &out.Author.Machine, &out.Author.AgentType, &out.Author.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Attachment{}, domain.ErrNotFound
		}
		return domain.Attachment{}, fmt.Errorf("get attachment (%d, %d): %w", threadID, attID, err)
	}
	out.Author.AgentID = out.CreatedBy
	out.Author.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Author.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Author.SessionRole = *sessionRole
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	return out, nil
}

func (r *ContentRepo) ListAttachments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Attachment, error) {
	q := QuerierFromContext(ctx, r.pool)
	if limit <= 0 {
		limit = apiv3.PageLimitDefault
	}
	rows, err := q.Query(ctx, `
		SELECT
			att.id, att.thread_id, att.message_id, att.name, att.content_type,
			att.size_bytes, att.sha256, att.object_key,
			att.created_by, att.created_session, att.created_at, att.archived_at, att.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM attachments att
		JOIN agents a ON a.id = att.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = att.created_session
		WHERE att.thread_id = $1
		  AND ($2::boolean OR att.archived_at IS NULL)
		ORDER BY att.id ASC
		LIMIT $3
	`, threadID, includeArchived, limit)
	if err != nil {
		return nil, fmt.Errorf("list attachments in thread %d: %w", threadID, err)
	}
	defer rows.Close()

	var out []domain.Attachment
	for rows.Next() {
		var (
			att         domain.Attachment
			archivedBy  *string
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&att.ID, &att.ThreadID, &att.MessageID, &att.Name, &att.ContentType,
			&att.SizeBytes, &att.SHA256, &att.ObjectKey,
			&att.CreatedBy, &att.CreatedSession, &att.CreatedAt, &att.ArchivedAt, &archivedBy,
			&att.Author.Name, &att.Author.Machine, &att.Author.AgentType, &att.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		att.Author.AgentID = att.CreatedBy
		att.Author.SessionID = att.CreatedSession
		if sessionCode != nil {
			att.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			att.Author.SessionRole = *sessionRole
		}
		if archivedBy != nil {
			att.ArchivedBy = *archivedBy
		}
		out = append(out, att)
	}
	return out, rows.Err()
}

// --- Review Decks, Blocks, Remarks, Proposals ---
