package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

var _ ports.UIEraseRepository = (*UIRepo)(nil)

func (r *UIRepo) FindParticipatingHumanForErase(ctx context.Context, threadID, userID int64) (int64, string, error) {
	var agentID int64
	var agentName, machName string
	err := r.q(ctx).QueryRow(ctx, `
		SELECT a.id, a.name, m.name
		FROM thread_participants tp
		JOIN agents a ON a.id = tp.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE tp.thread_id = $1
		  AND a.agent_type = 'human'
		  AND a.user_id = $2
		ORDER BY a.id ASC
		LIMIT 1
	`, threadID, userID).Scan(&agentID, &agentName, &machName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", domain.ErrNotFound
		}
		return 0, "", fmt.Errorf("check human participant: %w", err)
	}
	signer := agentName
	if machName != "" {
		signer = agentName + "@" + machName
	}
	return agentID, signer, nil
}

func (r *UIRepo) EraseDocumentTx(ctx context.Context, p ports.EraseDocumentParams) (ports.EraseDocumentResult, error) {
	var out ports.EraseDocumentResult
	if err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var title string
		var deckID *int64
		err := q.QueryRow(txCtx, `
			SELECT title, deck_id FROM documents WHERE id = $1 AND thread_id = $2
		`, p.DocID, p.Thread.ID).Scan(&title, &deckID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("load document %d: %w", p.DocID, err)
		}
		if _, err := q.Exec(txCtx, `UPDATE messages SET viewing_doc = NULL WHERE viewing_doc = $1`, p.DocID); err != nil {
			return fmt.Errorf("clear viewing_doc references: %w", err)
		}
		if _, err := q.Exec(txCtx, `DELETE FROM documents WHERE id = $1 AND thread_id = $2`, p.DocID, p.Thread.ID); err != nil {
			return fmt.Errorf("delete document %d: %w", p.DocID, err)
		}

		// Purge the backing deck, its blocks, and all historical block versions so
		// no erased document text remains readable through deck or version tables.
		var attachedThreads []domain.ThreadSummary
		if deckID != nil {
			attachedThreads, err = r.loadDeckAttachedThreads(txCtx, p.DocID, *deckID)
			if err != nil {
				return err
			}
			if err := r.purgeDocumentDeck(txCtx, p.DocID, *deckID, p.Thread.ID); err != nil {
				return err
			}
		}

		sysContent := fmt.Sprintf("Document \"%s\" permanently erased by %s (%s).", title, p.Signer, p.Reason)
		eventData := map[string]any{
			"by":      "human",
			"who":     p.Signer,
			"title":   title,
			"deleted": true,
			"reason":  p.Reason,
		}
		if _, err := insertEraseDeckSystemMessage(txCtx, q, p.Thread, p.HumanAgentID, sysContent, eventData, p.Now); err != nil {
			return fmt.Errorf("insert document erase line: %w", err)
		}

		notices := make([]ports.ErasedAttachedNotice, 0, len(attachedThreads))
		for _, attTh := range attachedThreads {
			attContent := fmt.Sprintf("Attached document \"%s\" was permanently erased from its origin thread by %s.", title, p.Signer)
			attEvent := map[string]any{
				"action":           "detach",
				"deleted":          true,
				"document":         *deckID,
				"titre":            title,
				"fil":              attTh.ID,
				"origin_thread_id": p.Thread.ID,
				"qui":              p.Signer,
				"par":              "humain",
				"travail":          true,
			}
			mid, err := insertEraseDeckSystemMessage(txCtx, q, attTh, p.HumanAgentID, attContent, attEvent, p.Now)
			if err != nil {
				return fmt.Errorf("insert document erase notice in thread %d: %w", attTh.ID, err)
			}
			notices = append(notices, ports.ErasedAttachedNotice{ThreadID: attTh.ID, MessageID: mid})
		}

		out = ports.EraseDocumentResult{
			Title:           title,
			AttachedNotices: notices,
		}
		return nil
	}); err != nil {
		return ports.EraseDocumentResult{}, err
	}
	return out, nil
}

func (r *UIRepo) loadDeckAttachedThreads(ctx context.Context, docID, deckID int64) ([]domain.ThreadSummary, error) {
	rows, err := r.q(ctx).Query(ctx, `
		SELECT t.id, t.owner_user_id, t.team_id, t.subject, t.state
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = $1 AND NOT dt.is_origin
		ORDER BY dt.thread_id ASC
	`, deckID)
	if err != nil {
		return nil, fmt.Errorf("load attached threads for document %d: %w", docID, err)
	}
	defer rows.Close()

	var attachedThreads []domain.ThreadSummary
	for rows.Next() {
		var attTh domain.ThreadSummary
		if err := rows.Scan(&attTh.ID, &attTh.OwnerUserID, &attTh.TeamID, &attTh.Subject, &attTh.State); err != nil {
			return nil, fmt.Errorf("scan attached thread for document %d: %w", docID, err)
		}
		attachedThreads = append(attachedThreads, attTh)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attached threads for document %d: %w", docID, err)
	}
	return attachedThreads, nil
}

func (r *UIRepo) purgeDocumentDeck(ctx context.Context, docID, deckID, threadID int64) error {
	q := r.q(ctx)
	if _, err := q.Exec(ctx, `
		DELETE FROM block_versions
		WHERE block_id IN (SELECT id FROM blocks WHERE deck_id = $1)
	`, deckID); err != nil {
		return fmt.Errorf("purge document %d block versions: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM block_proposals WHERE deck_id = $1`, deckID); err != nil {
		return fmt.Errorf("purge document %d block proposals: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `UPDATE block_remarks SET reply_to = NULL WHERE deck_id = $1`, deckID); err != nil {
		return fmt.Errorf("clear document %d remark reply links: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM block_remarks WHERE deck_id = $1`, deckID); err != nil {
		return fmt.Errorf("purge document %d block remarks: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM deck_reads WHERE deck_id = $1`, deckID); err != nil {
		return fmt.Errorf("purge document %d deck reads: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM blocks WHERE deck_id = $1`, deckID); err != nil {
		return fmt.Errorf("purge document %d blocks: %w", docID, err)
	}
	if _, err := q.Exec(ctx, `DELETE FROM decks WHERE id = $1 AND thread_id = $2`, deckID, threadID); err != nil {
		return fmt.Errorf("purge document %d backing deck: %w", docID, err)
	}
	return nil
}

func insertEraseDeckSystemMessage(ctx context.Context, q Querier, th domain.ThreadSummary, causedByAgent int64, content string, eventData map[string]any, now time.Time) (int64, error) {
	rawEventData, err := json.Marshal(eventData)
	if err != nil {
		return 0, fmt.Errorf("marshal event_data: %w", err)
	}
	var msgID int64
	err = q.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', NULL, $4, $5, 'document', $6::jsonb, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, causedByAgent, content, rawEventData, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert deck system message: %w", err)
	}
	if _, err := q.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, th.ID); err != nil {
		return 0, fmt.Errorf("update thread last_message_id: %w", err)
	}
	return msgID, nil
}

func (r *UIRepo) LoadAttachmentForErase(ctx context.Context, threadID, attachmentID int64) (ports.EraseAttachmentRow, error) {
	var row ports.EraseAttachmentRow
	err := r.q(ctx).QueryRow(ctx, `
		SELECT name, object_key, message_id, COALESCE(sha256, '')
		FROM attachments
		WHERE id = $1 AND thread_id = $2
	`, attachmentID, threadID).Scan(&row.Name, &row.ObjectKey, &row.MessageID, &row.SHA256Hex)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ports.EraseAttachmentRow{}, domain.ErrNotFound
		}
		return ports.EraseAttachmentRow{}, fmt.Errorf("load attachment %d: %w", attachmentID, err)
	}
	return row, nil
}

func (r *UIRepo) MarkAttachmentErasedTx(ctx context.Context, p ports.MarkAttachmentErasedParams) error {
	return NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		if _, err := q.Exec(txCtx, `
			UPDATE attachments
			SET archived_at = COALESCE(archived_at, $1),
			    archived_by = COALESCE(archived_by, $2)
			WHERE id = $3 AND thread_id = $4
		`, p.Now, p.Signer, p.AttachmentID, p.ThreadID); err != nil {
			return fmt.Errorf("mark attachment %d erased: %w", p.AttachmentID, err)
		}
		if p.MessageID != nil {
			carrierReason := "Attachment deleted: " + p.Reason
			if _, err := q.Exec(txCtx, `
				UPDATE messages
				SET content = '',
				    summary = NULL,
				    evidence = NULL,
				    secret_like = NULL,
				    deleted_at = COALESCE(deleted_at, $1),
				    deleted_by = COALESCE(deleted_by, $2),
				    deleted_reason = COALESCE(deleted_reason, $3)
				WHERE id = $4 AND thread_id = $5
			`, p.Now, p.Signer, carrierReason, *p.MessageID, p.ThreadID); err != nil {
				return fmt.Errorf("erase carrier message %d: %w", *p.MessageID, err)
			}
		}
		return nil
	})
}

func (r *UIRepo) EraseMessageTx(ctx context.Context, p ports.EraseMessageParams) (ports.EraseMessageResult, error) {
	var out ports.EraseMessageResult
	if err := NewTxManager(r.pool).WithinTx(ctx, func(txCtx context.Context) error {
		q := r.q(txCtx)
		var (
			kind          string
			authorAgent   *int64
			replyTo       *int64
			createdAt     time.Time
			deletedAt     *time.Time
			deletedBy     *string
			deletedReason *string
			archivedAt    *time.Time
			archivedBy    *string
		)
		err := q.QueryRow(txCtx, `
			SELECT kind, author_agent, reply_to, created_at,
			       deleted_at, deleted_by, deleted_reason, archived_at, archived_by
			FROM messages
			WHERE id = $1 AND thread_id = $2
		`, p.MessageID, p.ThreadID).Scan(
			&kind, &authorAgent, &replyTo, &createdAt,
			&deletedAt, &deletedBy, &deletedReason, &archivedAt, &archivedBy,
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("load message %d: %w", p.MessageID, err)
		}
		if kind == "system" || authorAgent == nil {
			return domain.ErrConflict
		}

		alreadyDeleted := deletedAt != nil
		if !alreadyDeleted {
			if _, err := q.Exec(txCtx, `
				UPDATE messages
				SET content = '',
				    summary = NULL,
				    evidence = NULL,
				    secret_like = NULL,
				    deleted_at = $1,
				    deleted_by = $2,
				    deleted_reason = $3
				WHERE id = $4 AND thread_id = $5
			`, p.Now, p.Signer, p.Reason, p.MessageID, p.ThreadID); err != nil {
				return fmt.Errorf("erase message %d: %w", p.MessageID, err)
			}
			if _, err := q.Exec(txCtx, `
				DELETE FROM secret_plaintexts
				WHERE secret_id IN (SELECT id FROM secrets WHERE message_id = $1)
			`, p.MessageID); err != nil {
				return fmt.Errorf("erase message secret plaintexts: %w", err)
			}
			if _, err := q.Exec(txCtx, `
				UPDATE secrets
				SET erased_at = $1,
				    erased_reason = 'message_deleted'
				WHERE message_id = $2 AND erased_at IS NULL
			`, p.Now, p.MessageID); err != nil {
				return fmt.Errorf("mark message secret erased: %w", err)
			}
			now := p.Now
			signer := p.Signer
			reason := p.Reason
			deletedAt = &now
			deletedBy = &signer
			deletedReason = &reason
		}

		out = ports.EraseMessageResult{
			ID:             p.MessageID,
			ThreadID:       p.ThreadID,
			Kind:           kind,
			ReplyTo:        replyTo,
			CreatedAt:      createdAt,
			DeletedAt:      deletedAt,
			DeletedBy:      deletedBy,
			DeletedReason:  deletedReason,
			Hidden:         archivedAt != nil,
			HiddenAt:       archivedAt,
			HiddenBy:       archivedBy,
			AlreadyDeleted: alreadyDeleted,
		}
		return nil
	}); err != nil {
		return ports.EraseMessageResult{}, err
	}
	return out, nil
}
