package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"github.com/jackc/pgx/v5"
)

func (rt *Router) handleAddDeckSection(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Database unavailable.", "Retry later."))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Content string `json:"content"`
		After   *int64 `json:"after"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	content, ref := domain.ValidateSectionContent(body.Content)
	if ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if err := rt.deps.Content.CanEditDeckInThread(r.Context(), actor, deck); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, _, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin section tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	blockID, err := rt.insertSectionInTx(r.Context(), tx, actor, deck, threadID, humanAgentID, content, body.After, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit section tx: %w", err))
		return
	}

	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, blk)
}

func computeInsertPosition(ctx context.Context, tx pgx.Tx, deckID int64, after *int64) (int, error) {
	if after == nil {
		var maxPos int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxPos); err != nil {
			return 0, fmt.Errorf("max block position: %w", err)
		}
		return maxPos + 1, nil
	}
	if *after == 0 {
		return 1, nil
	}
	var afterPos int
	// after the whole panel that holds this block
	err := tx.QueryRow(ctx, `
		SELECT (SELECT MAX(p.position) FROM blocks p
			WHERE p.deck_id = b.deck_id AND COALESCE(p.panel_id, p.id) = COALESCE(b.panel_id, b.id))
		FROM blocks b WHERE b.id = $1 AND b.deck_id = $2
	`, *after, deckID).Scan(&afterPos)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID.")
		}
		return 0, fmt.Errorf("lookup after block: %w", err)
	}
	return afterPos + 1, nil
}

// insertSectionInTx inserts the section block and its first version at the place
// the request names, under the lock of the deck attachment. It returns the block.
func (rt *Router) insertSectionInTx(ctx context.Context, tx pgx.Tx, actor domain.Actor, deck domain.Deck, threadID, humanAgentID int64, content string, after *int64, now time.Time) (int64, error) {
	var (
		lockedOriginID   int64
		lockedIsOrigin   bool
		lockedAccessMode string
		lockedOwnerAgent int64
	)
	if err := tx.QueryRow(ctx, `
		SELECT d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR SHARE OF dt
	`, deck.ID, threadID).Scan(&lockedOriginID, &lockedIsOrigin, &lockedAccessMode, &lockedOwnerAgent); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return 0, fmt.Errorf("lock deck attachment for section: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, deck.ID, lockedOriginID, lockedIsOrigin, lockedAccessMode, lockedOwnerAgent); err != nil {
		return 0, err
	}

	pos, err := computeInsertPosition(ctx, tx, deck.ID, after)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE blocks SET position = position + 1 WHERE deck_id = $1 AND position >= $2
	`, deck.ID, pos); err != nil {
		return 0, fmt.Errorf("shift blocks for section: %w", err)
	}

	originThreadID := deck.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = deck.ThreadID
	}
	var blockID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO blocks (deck_id, thread_id, position, type, content, status, version, created_by, created_at, owner_agent, updated_by, updated_at)
		VALUES ($1, $2, $3, 'section', $4, NULL, 1, $5, $6, $5, $5, $6)
		RETURNING id
	`, deck.ID, originThreadID, pos, content, humanAgentID, now).Scan(&blockID); err != nil {
		return 0, fmt.Errorf("insert section block: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, operation, content, position, archived, status, by_agent, at)
		VALUES ($1, 1, 'add', $2, $3, FALSE, NULL, $4, $5)
	`, blockID, content, pos, humanAgentID, now); err != nil {
		return 0, fmt.Errorf("insert section version: %w", err)
	}
	return blockID, nil
}
