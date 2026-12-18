package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin block archive tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID         int64
		blkVer         int
		blkPos         int
		blkArchived    *time.Time
		panelArchived  bool
		deckArchived   *time.Time
		deckOwnerAgent int64
		deckRound      int
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	var (
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks).
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for archive: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.version, b.position, b.archived_at, d.archived_at,
		       EXISTS (SELECT 1 FROM blocks p WHERE p.id = b.panel_id AND p.archived_at IS NOT NULL),
		       d.round,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkVer, &blkPos, &blkArchived, &deckArchived, &panelArchived, &deckRound, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for archive: %w", err))
		return
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if body.Version > 0 && body.Version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, "Block version mismatch.", "Reload the deck and retry."))
		return
	}
	if !archive && panelArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "The panel of this block is archived.", "Restore the block that opens the panel: its contents come back with it."))
		return
	}

	newVer := blkVer + 1
	op := "archive"
	var archAt *time.Time
	var archBy *int64
	if archive {
		archAt = &now
		archBy = &actorAgentID
	} else {
		op = "restore"
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET archived_at = $1, archived_by = $2, version = $3, updated_by = $4, updated_session = $5, updated_at = $6
		WHERE id = $7
	`, archAt, archBy, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update block archive state: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, blockID, newVer, deckRound, op, blkContent, blkAttID, blkCaption, blkPos, archive, blkStatus, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert block archive version: %w", err))
		return
	}
	// the contents of a panel leave and come back with the block that opens it
	if archive {
		err = archivePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, now)
	} else if blkArchived != nil {
		err = restorePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, *blkArchived, now)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit block archive tx: %w", err))
		return
	}
	if err := rt.deps.Content.RefreshDeckNature(r.Context(), deckID); err != nil {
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
