package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// moveBlockRequest is the body of a block move.
type moveBlockRequest struct {
	Version    int    `json:"version"`
	After      *int64 `json:"after"`
	WithBlocks bool   `json:"with_blocks"`
}

// blockOrderRow is one block of a deck, in the order a move works on.
type blockOrderRow struct {
	id       int64
	panelID  int64 // the block that opens its panel: itself, unless filed in another
	blkType  string
	archived bool
}

// blockMoveTarget is the locked state of the block being moved.
type blockMoveTarget struct {
	deckID       int64
	blkType      string
	blkVer       int
	blkArchived  *time.Time
	deckArchived *time.Time
	blkContent   *string
	blkAttID     *int64
	blkCaption   *string
	blkStatus    *string
}

func (rt *Router) handleMoveBlock(w http.ResponseWriter, r *http.Request) {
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
	var body moveBlockRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.moveBlock(r.Context(), actor, threadID, blockID, body); err != nil {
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

// moveBlock runs the move in one transaction: lock the block, check the request
// against its state, plan the new order, then write positions and a version.
func (rt *Router) moveBlock(ctx context.Context, actor domain.Actor, threadID, blockID int64, body moveBlockRequest) error {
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
		return fmt.Errorf("begin move block tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	target, err := rt.lockMovedBlock(ctx, tx, actor, threadID, blockID)
	if err != nil {
		return err
	}
	if err := checkMoveTarget(target, body); err != nil {
		return err
	}
	ordered, err := loadBlockOrder(ctx, tx, target.deckID)
	if err != nil {
		return err
	}
	reordered, err := planBlockMove(ordered, blockID, body)
	if err != nil {
		return err
	}
	if err := persistBlockMove(ctx, tx, reordered, blockID, target, actorAgentID, actorSessionID, now); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit move block tx: %w", err)
	}
	return nil
}

// lockMovedBlock locks the deck links first, then the block row, in the
// canonical order (deck_threads, then decks and blocks).
func (rt *Router) lockMovedBlock(ctx context.Context, tx contentTx, actor domain.Actor, threadID, blockID int64) (blockMoveTarget, error) {
	var (
		target         blockMoveTarget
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
	`, blockID, threadID).Scan(&target.deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if isNoRows(err) {
			return target, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return target, fmt.Errorf("lock deck attachment for move: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, target.deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		return target, err
	}
	err = tx.QueryRow(ctx, `
		SELECT b.type, b.version, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&target.blkType, &target.blkVer, &target.blkArchived, &target.deckArchived, &target.blkContent, &target.blkAttID, &target.blkCaption, &target.blkStatus)
	if err != nil {
		if isNoRows(err) {
			return target, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return target, fmt.Errorf("load block for move: %w", err)
	}
	return target, nil
}

// checkMoveTarget rejects a move the locked block state does not allow.
func checkMoveTarget(target blockMoveTarget, body moveBlockRequest) error {
	if target.deckArchived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if target.blkArchived != nil {
		return domain.Conflict(apiv3.CodeBlockArchived, "Cannot move an archived block.", "Restore the block first.")
	}
	if body.WithBlocks && target.blkType != "section" {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"with_blocks is only valid for a section block.",
			"Move this block without with_blocks, or target a live section block.",
			apiv3.FieldProblem{Name: "with_blocks", Problem: "block is not a section"},
		)
	}
	if body.After != nil && *body.After < 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Block 'after' reference must be 0 or a positive block ID.",
			"Pass 0 to move to the top, or an existing block ID.",
			apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
		)
	}
	if body.Version > 0 && body.Version != target.blkVer {
		return domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", body.Version, target.blkVer), "Reload the deck and retry.")
	}
	return nil
}

// loadBlockOrder lists the blocks of a deck in position order.
func loadBlockOrder(ctx context.Context, tx contentTx, deckID int64) ([]blockOrderRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, COALESCE(panel_id, id), type, archived_at IS NOT NULL
		FROM blocks
		WHERE deck_id = $1
		ORDER BY position ASC, id ASC
	`, deckID)
	if err != nil {
		return nil, fmt.Errorf("list blocks for move: %w", err)
	}
	defer rows.Close()
	ordered := make([]blockOrderRow, 0)
	for rows.Next() {
		var row blockOrderRow
		if rows.Scan(&row.id, &row.panelID, &row.blkType, &row.archived) == nil {
			ordered = append(ordered, row)
		}
	}
	return ordered, nil
}

// planBlockMove returns the deck order once the block moves. It has no side
// effect: every refusal is decided here, before any position is written.
func planBlockMove(ordered []blockOrderRow, blockID int64, body moveBlockRequest) ([]blockOrderRow, error) {
	startIdx := -1
	for i, row := range ordered {
		if row.id == blockID {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		return nil, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
	}
	moving, err := collectMovingBlocks(ordered, startIdx, blockID, body)
	if err != nil {
		return nil, err
	}
	movingSet := make(map[int64]bool, len(moving))
	for _, m := range moving {
		movingSet[m.id] = true
	}
	if err := checkMoveNotInsideItself(movingSet, body); err != nil {
		return nil, err
	}
	remaining := make([]blockOrderRow, 0, len(ordered)-len(moving))
	for _, row := range ordered {
		if !movingSet[row.id] {
			remaining = append(remaining, row)
		}
	}
	insertAt, err := insertPosition(ordered, remaining, startIdx, blockID, body)
	if err != nil {
		return nil, err
	}
	reordered := make([]blockOrderRow, 0, len(ordered))
	reordered = append(reordered, remaining[:insertAt]...)
	reordered = append(reordered, moving...)
	reordered = append(reordered, remaining[insertAt:]...)
	return reordered, nil
}

// collectMovingBlocks returns the blocks that travel with the moved one: a live
// section with the blocks up to the next live section (with_blocks), a block
// with the contents of the panel it opens, or the block itself.
func collectMovingBlocks(ordered []blockOrderRow, startIdx int, blockID int64, body moveBlockRequest) ([]blockOrderRow, error) {
	endIdx := startIdx + 1
	if body.WithBlocks {
		for endIdx < len(ordered) && !isLiveSection(ordered[endIdx]) {
			endIdx++
		}
	}
	moving := make([]blockOrderRow, endIdx-startIdx)
	copy(moving, ordered[startIdx:endIdx])
	panelID := ordered[startIdx].panelID
	if panelID != blockID {
		var target int64
		for _, row := range ordered {
			if body.After != nil && row.id == *body.After {
				target = row.panelID
			}
		}
		if ref := domain.CheckMoveInPanel(panelID, target); ref != nil {
			return nil, ref
		}
		return moving, nil
	}
	if !body.WithBlocks {
		for _, row := range ordered {
			if row.panelID == blockID && row.id != blockID {
				moving = append(moving, row)
			}
		}
	}
	return moving, nil
}

// checkMoveNotInsideItself refuses a target that is one of the moving blocks.
func checkMoveNotInsideItself(movingSet map[int64]bool, body moveBlockRequest) error {
	if body.After == nil || *body.After <= 0 || !movingSet[*body.After] {
		return nil
	}
	msg := "Cannot move a block after itself."
	if body.WithBlocks {
		msg = "A section cannot be placed inside itself."
	}
	return domain.InvalidInput(apiv3.CodeInvalidField, msg, "Choose another target position.", apiv3.FieldProblem{Name: "after", Problem: "invalid target"})
}

// insertPosition returns where the moving blocks go in the remaining blocks.
func insertPosition(ordered, remaining []blockOrderRow, startIdx int, blockID int64, body moveBlockRequest) (int, error) {
	if body.WithBlocks {
		return insertPositionForSection(remaining, body)
	}
	return insertPositionForBlock(ordered, remaining, startIdx, blockID, body)
}

// insertPositionForSection places a section with its blocks: before the first
// live section for 0, or after the whole section named by after.
func insertPositionForSection(remaining []blockOrderRow, body moveBlockRequest) (int, error) {
	if body.After == nil {
		return len(remaining), nil
	}
	if *body.After == 0 {
		// Place before the first live section; blocks outside any section stay in front.
		for i, row := range remaining {
			if isLiveSection(row) {
				return i, nil
			}
		}
		return len(remaining), nil
	}
	// Target must be another live section; insert after that section and all its blocks.
	targetIdx := -1
	for i, row := range remaining {
		if row.id == *body.After {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 || !isLiveSection(remaining[targetIdx]) {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"When moving a section with its blocks, 'after' must be another live section or 0.",
			"Pass the ID of another live section in this deck, or 0 to move before the first section.",
			apiv3.FieldProblem{Name: "after", Problem: "must be another live section or 0"},
		)
	}
	for j := targetIdx + 1; j < len(remaining); j++ {
		if isLiveSection(remaining[j]) {
			return j, nil
		}
	}
	return len(remaining), nil
}

// insertPositionForBlock places a single block (or a panel) after the block named
// by after; a panel goes after the whole panel that holds the target.
func insertPositionForBlock(ordered, remaining []blockOrderRow, startIdx int, blockID int64, body moveBlockRequest) (int, error) {
	if body.After == nil {
		return len(remaining), nil
	}
	if *body.After == 0 {
		return 0, nil
	}
	insertAt := 0
	found := false
	var target blockOrderRow
	for i, row := range remaining {
		if row.id == *body.After {
			insertAt = i + 1
			target = row
			found = true
		} else if found && ordered[startIdx].panelID == blockID && row.panelID == target.panelID {
			insertAt = i + 1
		}
	}
	if !found {
		return 0, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID.")
	}
	return insertAt, nil
}

// persistBlockMove writes the new position of every block, then bumps the moved
// block's version and records the move in its history.
func persistBlockMove(ctx context.Context, tx contentTx, reordered []blockOrderRow, blockID int64, target blockMoveTarget, actorAgentID int64, actorSessionID *int64, now time.Time) error {
	newPos := 1
	for i, row := range reordered {
		pos := i + 1
		if row.id == blockID {
			newPos = pos
		}
		if _, err := tx.Exec(ctx, `UPDATE blocks SET position = $1 WHERE id = $2`, pos, row.id); err != nil {
			return fmt.Errorf("update block position: %w", err)
		}
	}
	newVer := target.blkVer + 1
	if _, err := tx.Exec(ctx, `
		UPDATE blocks
		SET version = $1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = $5
	`, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		return fmt.Errorf("bump moved block version: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, 'move', $3, $4, $5, $6, FALSE, $7, $8, $9, $10)
	`, blockID, newVer, target.blkContent, target.blkAttID, target.blkCaption, newPos, target.blkStatus, actorAgentID, actorSessionID, now); err != nil {
		return fmt.Errorf("insert move block version: %w", err)
	}
	return nil
}

func isLiveSection(row blockOrderRow) bool {
	return row.blkType == "section" && !row.archived
}
