package postgres

// ContentRepo decks: creation, reads with rounds, round advancement and readiness.

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"time"
)

func (r *ContentRepo) CreateDeck(ctx context.Context, deck domain.Deck, pinned bool, actorLabel string, now time.Time) (domain.Deck, error) {
	q := QuerierFromContext(ctx, r.pool)
	nature := deck.Nature
	if nature == "" {
		nature = "read"
	}
	audience := deck.Audience
	if audience == "" {
		audience = "human"
	}
	choices := deck.Choices
	if len(choices) == 0 && nature == "decide" {
		choices = domain.DefaultDeckChoices()
	}
	var choiceJSON []byte
	if len(choices) > 0 {
		var err error
		choiceJSON, err = json.Marshal(choices)
		if err != nil {
			return domain.Deck{}, fmt.Errorf("marshal deck choices: %w", err)
		}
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

	state := deck.State
	if state == "" {
		state = "ready"
	}
	round := deck.Round
	if round <= 0 {
		round = 1
	}
	readyAt := deck.ReadyAt
	readyBy := deck.ReadyBy
	readySession := deck.ReadySession
	if state == "ready" && readyAt == nil {
		t := now
		readyAt = &t
		if readyBy == nil {
			owner := deck.OwnerAgent
			readyBy = &owner
		}
		if readySession == nil {
			readySession = deck.CreatedSession
		}
	}

	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO decks (
			thread_id, title, owner_agent, created_session, created_at,
			nature, choice, audience, pinned_at, pinned_by,
			state, round, ready_at, ready_by, ready_session, reviewed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id
	`, deck.ThreadID, deck.Title, deck.OwnerAgent, deck.CreatedSession, now,
		nature, choiceJSON, audience, pinnedAt, pinnedBy,
		state, round, readyAt, readyBy, readySession, deck.ReviewedAt,
	).Scan(&id)
	if err != nil {
		return domain.Deck{}, fmt.Errorf("insert deck: %w", err)
	}
	return r.GetDeck(ctx, deck.ThreadID, id, false)
}

func (r *ContentRepo) GetDeck(ctx context.Context, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		out         domain.Deck
		choiceJSON  []byte
		archivedBy  *string
		pinnedBy    *string
		sessionCode *string
		sessionRole *string
	)
	err := q.QueryRow(ctx, `
		SELECT
			dk.id, dk.thread_id, ot.subject, dt.is_origin, dt.access_mode,
			dk.title, dk.owner_agent, dk.created_session,
			dk.created_at, dk.archived_at, dk.archived_by,
			dk.nature, dk.choice, dk.audience,
			COALESCE(dt.pinned_at, CASE WHEN dt.is_origin THEN dk.pinned_at END),
			COALESCE(dt.pinned_by, CASE WHEN dt.is_origin THEN dk.pinned_by END),
			dk.state, dk.round, dk.ready_at, dk.ready_by, dk.ready_session, dk.reviewed_at,
			(SELECT d.id FROM documents d WHERE d.thread_id = dk.thread_id AND d.deck_id = dk.id ORDER BY d.id ASC LIMIT 1) AS legacy_document_id,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM decks dk
		JOIN deck_threads dt ON dt.deck_id = dk.id AND dt.thread_id = $1
		JOIN threads ot ON ot.id = dk.thread_id
		JOIN agents a ON a.id = dk.owner_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = dk.created_session
		WHERE dk.id = $2
	`, threadID, deckID).Scan(
		&out.ID, &out.ThreadID, &out.OriginThreadSubject, &out.IsOrigin, &out.AccessMode,
		&out.Title, &out.OwnerAgent, &out.CreatedSession,
		&out.CreatedAt, &out.ArchivedAt, &archivedBy,
		&out.Nature, &choiceJSON, &out.Audience, &out.PinnedAt, &pinnedBy,
		&out.State, &out.Round, &out.ReadyAt, &out.ReadyBy, &out.ReadySession, &out.ReviewedAt,
		&out.LegacyDocumentID,
		&out.Owner.Name, &out.Owner.Machine, &out.Owner.AgentType, &out.Owner.Repo,
		&sessionCode, &sessionRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, domain.ErrNotFound
		}
		return domain.Deck{}, fmt.Errorf("get deck (%d, %d): %w", threadID, deckID, err)
	}
	out.OriginThreadID = out.ThreadID
	out.Owner.AgentID = out.OwnerAgent
	out.Owner.SessionID = out.CreatedSession
	if sessionCode != nil {
		out.Owner.SessionCode = *sessionCode
	}
	if sessionRole != nil {
		out.Owner.SessionRole = *sessionRole
	}
	if archivedBy != nil {
		out.ArchivedBy = *archivedBy
	}
	if pinnedBy != nil {
		out.PinnedBy = *pinnedBy
	}
	if len(choiceJSON) > 0 {
		_ = json.Unmarshal(choiceJSON, &out.Choices)
	}
	if len(out.Choices) == 0 && out.Nature == "decide" {
		out.Choices = domain.DefaultDeckChoices()
	}

	blocks, err := r.listDeckBlocks(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, err
	}
	out.Blocks = blocks
	globalRemarks, err := r.listDeckGlobalRemarks(ctx, deckID)
	if err != nil {
		return domain.Deck{}, err
	}
	out.GlobalRemarks = globalRemarks
	attachedThreads, err := r.ListDeckThreads(ctx, deckID)
	if err != nil {
		return domain.Deck{}, err
	}
	out.AttachedThreads = attachedThreads
	return out, nil
}

// deckRoundSummaries builds one summary per round of the deck, dating each round's
// readiness and review from the deck's system messages.
func deckRoundSummaries(ctx context.Context, q Querier, deck domain.Deck, deckID int64) []domain.DeckRoundSummary {
	readyByRound := make(map[int]*time.Time)
	reviewedByRound := make(map[int]*time.Time)
	if rows, err := q.Query(ctx, `
		SELECT
			COALESCE((event_data->>'round')::int, 1) AS rnd,
			event_data->>'action' AS act,
			COALESCE((event_data->>'retours')::boolean, FALSE) OR COALESCE((event_data->>'fini')::boolean, FALSE) AS is_review,
			created_at
		FROM messages
		WHERE thread_id IN (SELECT thread_id FROM deck_threads WHERE deck_id = $1)
		  AND kind = 'system'
		  AND event = 'document'
		  AND deleted_at IS NULL
		  AND event_data->>'document' = $2
		ORDER BY id ASC
	`, deckID, fmt.Sprintf("%d", deckID)); err == nil {
		for rows.Next() {
			var rnd int
			var act *string
			var isReview bool
			var at time.Time
			if rows.Scan(&rnd, &act, &isReview, &at) == nil && rnd >= 1 {
				t := at.UTC()
				if act != nil && *act == "ready" {
					readyByRound[rnd] = &t
				}
				if isReview {
					reviewedByRound[rnd] = &t
				}
			}
		}
		rows.Close()
	}
	rounds := make([]domain.DeckRoundSummary, 0, deck.Round)
	for n := 1; n <= deck.Round; n++ {
		s := domain.DeckRoundSummary{
			N:          n,
			ReadyAt:    readyByRound[n],
			ReviewedAt: reviewedByRound[n],
		}
		if n == deck.Round {
			if deck.ReadyAt != nil {
				s.ReadyAt = deck.ReadyAt
			}
			// the deck's last review dates the current round only if it came after
			// this round was delivered (#136)
			if reviewed := domain.ReviewOfRound(s.ReadyAt, deck.ReviewedAt); reviewed != nil {
				s.ReviewedAt = reviewed
			}
		}
		rounds = append(rounds, s)
	}
	return rounds
}

// rewriteBlockForRound replaces a block's content with its latest version at or
// before targetRound; without a stored version the block is left untouched.
func rewriteBlockForRound(ctx context.Context, q Querier, b *domain.Block, targetRound int) {
	var (
		vVer     int
		vContent *string
		vAttID   *int64
		vCaption *string
		vPos     int
		vArch    bool
		vStatus  *string
		vAt      time.Time
	)
	vErr := q.QueryRow(ctx, `
		SELECT version, content, attachment_id, caption, position, archived, status, at
		FROM block_versions
		WHERE block_id = $1 AND round <= $2
		ORDER BY version DESC
		LIMIT 1
	`, b.ID, targetRound).Scan(&vVer, &vContent, &vAttID, &vCaption, &vPos, &vArch, &vStatus, &vAt)
	if vErr != nil {
		return
	}
	b.Version = vVer
	b.Content = vContent
	b.AttachmentID = vAttID
	b.Caption = vCaption
	b.Position = vPos
	b.Status = vStatus
	b.UpdatedAt = vAt
	if vArch {
		t := vAt
		b.ArchivedAt = &t
	} else {
		b.ArchivedAt = nil
	}
}

func (r *ContentRepo) GetDeckForRound(ctx context.Context, threadID, deckID int64, includeArchived bool, requestedRound int) (domain.Deck, []domain.DeckRoundSummary, error) {
	deck, err := r.GetDeck(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, nil, err
	}
	if deck.Round <= 0 {
		deck.Round = 1
	}
	targetRound := requestedRound
	if targetRound <= 0 {
		targetRound = deck.Round
	}

	q := QuerierFromContext(ctx, r.pool)
	rounds := deckRoundSummaries(ctx, q, deck, deckID)

	filteredBlocks := make([]domain.Block, 0, len(deck.Blocks))
	for _, b := range deck.Blocks {
		blkRound := b.Round
		if blkRound <= 0 {
			blkRound = 1
		}
		if blkRound > targetRound {
			continue
		}
		if targetRound < deck.Round {
			rewriteBlockForRound(ctx, q, &b, targetRound)
		}
		remFiltered := make([]domain.BlockRemark, 0, len(b.Remarks))
		for _, rm := range b.Remarks {
			rRnd := rm.Round
			if rRnd <= 0 {
				rRnd = 1
			}
			if rRnd == targetRound {
				remFiltered = append(remFiltered, rm)
			}
		}
		b.Remarks = remFiltered
		filteredBlocks = append(filteredBlocks, b)
	}
	deck.Blocks = filteredBlocks

	globalFiltered := make([]domain.BlockRemark, 0, len(deck.GlobalRemarks))
	for _, rm := range deck.GlobalRemarks {
		if domain.GlobalRemarkInRound(rm.Round, rm.ResolvedAt != nil, targetRound) {
			globalFiltered = append(globalFiltered, rm)
		}
	}
	deck.GlobalRemarks = globalFiltered
	return deck, rounds, nil
}

func (r *ContentRepo) AdvanceDeckToNextRound(ctx context.Context, deckID int64) (int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var newRound int
	if err := q.QueryRow(ctx, `
		UPDATE decks
		SET round = round + 1, state = 'draft'
		WHERE id = $1
		RETURNING round
	`, deckID).Scan(&newRound); err != nil {
		return 0, fmt.Errorf("advance deck %d round: %w", deckID, err)
	}
	return newRound, nil
}

func (r *ContentRepo) MarkDeckReady(ctx context.Context, threadID, deckID int64, byAgent int64, bySession *int64, now time.Time) (domain.Deck, int, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		state      string
		round      int
		archivedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT d.state, d.round, d.archived_at
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR UPDATE OF d
	`, deckID, threadID).Scan(&state, &round, &archivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, 0, 0, domain.ErrNotFound
		}
		return domain.Deck{}, 0, 0, fmt.Errorf("lock deck %d for ready: %w", deckID, err)
	}
	if archivedAt != nil {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot mark an archived document ready.",
			"Restore the document first.",
		)
	}
	if round <= 0 {
		round = 1
	}

	var roundBlockCount int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM blocks b
		WHERE b.deck_id = $1
		  AND b.archived_at IS NULL
		  AND (
			b.round = $2
			OR EXISTS (
				SELECT 1 FROM block_versions bv
				WHERE bv.block_id = b.id AND bv.round = $2
			)
		  )
	`, deckID, round).Scan(&roundBlockCount); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count current round blocks for deck %d: %w", deckID, err)
	}
	if roundBlockCount == 0 {
		return domain.Deck{}, 0, 0, domain.InvalidInput(
			apiv3.CodeEmptyRound,
			"This round has no active blocks to submit for review.",
			"Add or edit at least one block before marking the document ready.",
		)
	}

	if _, err := q.Exec(ctx, `
		UPDATE decks
		SET state = 'ready', ready_at = $1, ready_by = $2, ready_session = $3
		WHERE id = $4
	`, now, byAgent, bySession, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("mark deck %d ready: %w", deckID, err)
	}

	// Clear any prior filed or dismissed read state so every human reader sees
	// the newly delivered round back in their inbox.
	if _, err := q.Exec(ctx, `
		UPDATE deck_reads
		SET filed_at = NULL, filed_comment = NULL, dismissed_at = NULL
		WHERE deck_id = $1
	`, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("clear deck_reads filed state for deck %d: %w", deckID, err)
	}

	var totalBlocks, totalFiles int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE type = 'attachment')
		FROM blocks
		WHERE deck_id = $1 AND archived_at IS NULL
	`, deckID).Scan(&totalBlocks, &totalFiles); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count deck %d blocks/files: %w", deckID, err)
	}

	updated, err := r.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return domain.Deck{}, 0, 0, err
	}
	return updated, totalBlocks, totalFiles, nil
}

func (r *ContentRepo) WithdrawDeckReady(ctx context.Context, threadID, deckID int64) (domain.Deck, int, int, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		state      string
		round      int
		readyAt    *time.Time
		archivedAt *time.Time
	)
	err := q.QueryRow(ctx, `
		SELECT d.state, d.round, d.ready_at, d.archived_at
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR UPDATE OF d
	`, deckID, threadID).Scan(&state, &round, &readyAt, &archivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Deck{}, 0, 0, domain.ErrNotFound
		}
		return domain.Deck{}, 0, 0, fmt.Errorf("lock deck %d for withdraw: %w", deckID, err)
	}
	if archivedAt != nil {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"Cannot withdraw an archived document.",
			"Restore the document first.",
		)
	}
	if round <= 0 {
		round = 1
	}

	if readyAt != nil {
		var opened bool
		if err := q.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM deck_reads
				WHERE deck_id = $1 AND opened_at IS NOT NULL AND opened_at > $2
			)
		`, deckID, *readyAt).Scan(&opened); err != nil {
			return domain.Deck{}, 0, 0, fmt.Errorf("check deck_reads for withdraw: %w", err)
		}
		if opened {
			return domain.Deck{}, 0, 0, domain.Conflict(
				apiv3.CodeReviewStarted,
				"Review has already started: a human has opened this document.",
				"Wait for the review to complete, then open the next round with your updates.",
			)
		}
	}

	var hasVerdict bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM block_versions bv
			JOIN blocks b ON b.id = bv.block_id
			WHERE b.deck_id = $1
			  AND bv.round = $2
			  AND bv.operation = 'status'
			  AND COALESCE(bv.status, '') NOT IN ('', 'to_review', 'a_voir')
		) OR EXISTS (
			SELECT 1
			FROM blocks b
			WHERE b.deck_id = $1
			  AND b.round = $2
			  AND b.archived_at IS NULL
			  AND COALESCE(b.status, '') NOT IN ('', 'to_review', 'a_voir')
		)
	`, deckID, round).Scan(&hasVerdict); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("check verdicts for withdraw: %w", err)
	}
	if hasVerdict {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeReviewStarted,
			"Review has already started: at least one block has a verdict in this round.",
			"Wait for the review to complete, then open the next round with your updates.",
		)
	}

	var hasHumanRemark bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM block_remarks br
			JOIN agents a ON a.id = br.by_agent
			WHERE br.deck_id = $1
			  AND br.round = $2
			  AND a.agent_type IN ('human', 'humain')
		)
	`, deckID, round).Scan(&hasHumanRemark); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("check human remarks for withdraw: %w", err)
	}
	if hasHumanRemark {
		return domain.Deck{}, 0, 0, domain.Conflict(
			apiv3.CodeReviewStarted,
			"Review has already started: a human has commented on this round.",
			"Wait for the review to complete, then open the next round with your updates.",
		)
	}

	if _, err := q.Exec(ctx, `
		UPDATE decks SET state = 'draft' WHERE id = $1
	`, deckID); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("withdraw deck %d ready state: %w", deckID, err)
	}

	var totalBlocks, totalFiles int
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(*) FILTER (WHERE type = 'attachment')
		FROM blocks
		WHERE deck_id = $1 AND archived_at IS NULL
	`, deckID).Scan(&totalBlocks, &totalFiles); err != nil {
		return domain.Deck{}, 0, 0, fmt.Errorf("count deck %d blocks/files: %w", deckID, err)
	}

	updated, err := r.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return domain.Deck{}, 0, 0, err
	}
	return updated, totalBlocks, totalFiles, nil
}
