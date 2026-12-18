package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// blockArchiveState is the locked state of the block an archive or a restore acts on.
type blockArchiveState struct {
	blkVer        int
	blkPos        int
	blkArchived   *time.Time
	panelArchived bool
	deckArchived  *time.Time
	deckRound     int
	blkContent    *string
	blkAttID      *int64
	blkCaption    *string
	blkStatus     *string
}

func (rt *Router) handleArchiveBlock(w http.ResponseWriter, r *http.Request) {
	rt.handleBlockArchiveToggle(w, r, true)
}

func (rt *Router) handleRestoreBlock(w http.ResponseWriter, r *http.Request) {
	rt.handleBlockArchiveToggle(w, r, false)
}

func (rt *Router) handleBlockArchiveToggle(w http.ResponseWriter, r *http.Request, archive bool) {
	actor, _ := ActorFromContext(r.Context())
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Database unavailable.", "Retry later."))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if err := rt.toggleBlockArchive(r.Context(), actor, threadID, blockID, archive, body.Version); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}

// toggleBlockArchive archives or restores a block in one transaction, then
// refreshes the nature of its deck.
func (rt *Router) toggleBlockArchive(ctx context.Context, actor domain.Actor, threadID, blockID int64, archive bool, version int) error {
	if _, err := rt.loadThreadForDeckAction(ctx, actor, threadID, true); err != nil {
		return err
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(ctx, actor)
	if err != nil {
		return err
	}
	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin block archive tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	deckID, err := rt.lockArchivedBlockDeck(ctx, tx, actor, threadID, blockID)
	if err != nil {
		return err
	}
	st, err := loadBlockArchiveState(ctx, tx, blockID)
	if err != nil {
		return err
	}
	if err := checkBlockArchive(st, archive, version); err != nil {
		return err
	}
	if err := writeBlockArchive(ctx, tx, st, archive, blockID, actorAgentID, actorSessionID, now); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit block archive tx: %w", err)
	}
	return rt.deps.Content.RefreshDeckNature(ctx, deckID)
}

// lockArchivedBlockDeck locks the deck link first (canonical lock order:
// deck_threads, then decks and blocks) and checks the deck is editable here.
func (rt *Router) lockArchivedBlockDeck(ctx context.Context, tx contentTx, actor domain.Actor, threadID, blockID int64) (int64, error) {
	var (
		deckID         int64
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
	)
	err := tx.QueryRow(ctx, `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if isNoRows(err) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return 0, fmt.Errorf("lock deck attachment for archive: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		return 0, err
	}
	return deckID, nil
}

// loadBlockArchiveState reads the block row for update, with its deck and panel state.
func loadBlockArchiveState(ctx context.Context, tx contentTx, blockID int64) (blockArchiveState, error) {
	var st blockArchiveState
	err := tx.QueryRow(ctx, `
		SELECT b.version, b.position, b.archived_at, d.archived_at,
		       EXISTS (SELECT 1 FROM blocks p WHERE p.id = b.panel_id AND p.archived_at IS NOT NULL),
		       d.round,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&st.blkVer, &st.blkPos, &st.blkArchived, &st.deckArchived, &st.panelArchived, &st.deckRound, &st.blkContent, &st.blkAttID, &st.blkCaption, &st.blkStatus)
	if err != nil {
		if isNoRows(err) {
			return st, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return st, fmt.Errorf("load block for archive: %w", err)
	}
	if st.deckRound <= 0 {
		st.deckRound = 1
	}
	return st, nil
}

// checkBlockArchive refuses an archive or restore the locked state does not allow.
func checkBlockArchive(st blockArchiveState, archive bool, version int) error {
	if st.deckArchived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if version > 0 && version != st.blkVer {
		return domain.Conflict(apiv3.CodeStaleVersion, "Block version mismatch.", "Reload the deck and retry.")
	}
	if !archive && st.panelArchived {
		return domain.Conflict(apiv3.CodeBlockArchived, "The panel of this block is archived.", "Restore the block that opens the panel: its contents come back with it.")
	}
	return nil
}

// writeBlockArchive sets the archive state, records the version, and moves the
// contents of the panel the block opens along with it.
func writeBlockArchive(ctx context.Context, tx contentTx, st blockArchiveState, archive bool, blockID, actorAgentID int64, actorSessionID *int64, now time.Time) error {
	newVer := st.blkVer + 1
	op := "archive"
	var archAt *time.Time
	var archBy *int64
	if archive {
		archAt = &now
		archBy = &actorAgentID
	} else {
		op = "restore"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE blocks
		SET archived_at = $1, archived_by = $2, version = $3, updated_by = $4, updated_session = $5, updated_at = $6
		WHERE id = $7
	`, archAt, archBy, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		return fmt.Errorf("update block archive state: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, blockID, newVer, st.deckRound, op, st.blkContent, st.blkAttID, st.blkCaption, st.blkPos, archive, st.blkStatus, actorAgentID, actorSessionID, now); err != nil {
		return fmt.Errorf("insert block archive version: %w", err)
	}
	// the contents of a panel leave and come back with the block that opens it
	if archive {
		return archivePanelContents(ctx, tx, blockID, actorAgentID, actorSessionID, now)
	}
	if st.blkArchived != nil {
		return restorePanelContents(ctx, tx, blockID, actorAgentID, actorSessionID, *st.blkArchived, now)
	}
	return nil
}
