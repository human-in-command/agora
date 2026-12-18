package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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
	var body struct {
		Version    int    `json:"version"`
		After      *int64 `json:"after"`
		WithBlocks bool   `json:"with_blocks"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin move block tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID         int64
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
		blkType        string
		blkVer         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks)
	// before locking blocks/decks for update.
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for move: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.type, b.version, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkType, &blkVer, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for move: %w", err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "Cannot move an archived block.", "Restore the block first."))
		return
	}
	if body.WithBlocks && blkType != "section" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"with_blocks is only valid for a section block.",
			"Move this block without with_blocks, or target a live section block.",
			apiv3.FieldProblem{Name: "with_blocks", Problem: "block is not a section"},
		))
		return
	}
	if body.After != nil && *body.After < 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Block 'after' reference must be 0 or a positive block ID.",
			"Pass 0 to move to the top, or an existing block ID.",
			apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
		))
		return
	}
	if body.Version > 0 && body.Version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", body.Version, blkVer), "Reload the deck and retry."))
		return
	}

	type blockOrderRow struct {
		id       int64
		panelID  int64 // the block that opens its panel: itself, unless filed in another
		blkType  string
		archived bool
	}
	isLiveSection := func(row blockOrderRow) bool {
		return row.blkType == "section" && !row.archived
	}
	rows, err := tx.Query(r.Context(), `
		SELECT id, COALESCE(panel_id, id), type, archived_at IS NOT NULL
		FROM blocks
		WHERE deck_id = $1
		ORDER BY position ASC, id ASC
	`, deckID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list blocks for move: %w", err))
		return
	}
	ordered := make([]blockOrderRow, 0)
	for rows.Next() {
		var row blockOrderRow
		if rows.Scan(&row.id, &row.panelID, &row.blkType, &row.archived) == nil {
			ordered = append(ordered, row)
		}
	}
	rows.Close()

	// Find the moving blocks: blockID with the contents of the panel it opens, or the
	// live section plus all blocks belonging to it until the next live section.
	startIdx := -1
	for i, row := range ordered {
		if row.id == blockID {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
		return
	}
	endIdx := startIdx + 1
	if body.WithBlocks {
		for endIdx < len(ordered) && !isLiveSection(ordered[endIdx]) {
			endIdx++
		}
	}
	moving := make([]blockOrderRow, endIdx-startIdx)
	copy(moving, ordered[startIdx:endIdx])
	if panelID := ordered[startIdx].panelID; panelID != blockID {
		var target int64
		for _, row := range ordered {
			if body.After != nil && row.id == *body.After {
				target = row.panelID
			}
		}
		if ref := domain.CheckMoveInPanel(panelID, target); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	} else if !body.WithBlocks {
		for _, row := range ordered {
			if row.panelID == blockID && row.id != blockID {
				moving = append(moving, row)
			}
		}
	}
	movingSet := make(map[int64]bool, len(moving))
	for _, m := range moving {
		movingSet[m.id] = true
	}
	if body.After != nil && *body.After > 0 && movingSet[*body.After] {
		msg := "Cannot move a block after itself."
		if body.WithBlocks {
			msg = "A section cannot be placed inside itself."
		}
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, msg, "Choose another target position.", apiv3.FieldProblem{Name: "after", Problem: "invalid target"}))
		return
	}

	remaining := make([]blockOrderRow, 0, len(ordered)-len(moving))
	for _, row := range ordered {
		if !movingSet[row.id] {
			remaining = append(remaining, row)
		}
	}

	insertAt := len(remaining)
	if body.WithBlocks {
		if body.After != nil {
			if *body.After == 0 {
				// Place before the first live section; blocks outside any section stay in front.
				insertAt = len(remaining)
				for i, row := range remaining {
					if isLiveSection(row) {
						insertAt = i
						break
					}
				}
			} else {
				// Target must be another live section; insert after that section and all its blocks.
				targetIdx := -1
				for i, row := range remaining {
					if row.id == *body.After {
						targetIdx = i
						break
					}
				}
				if targetIdx < 0 || !isLiveSection(remaining[targetIdx]) {
					WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
						apiv3.CodeInvalidField,
						"When moving a section with its blocks, 'after' must be another live section or 0.",
						"Pass the ID of another live section in this deck, or 0 to move before the first section.",
						apiv3.FieldProblem{Name: "after", Problem: "must be another live section or 0"},
					))
					return
				}
				insertAt = len(remaining)
				for j := targetIdx + 1; j < len(remaining); j++ {
					if isLiveSection(remaining[j]) {
						insertAt = j
						break
					}
				}
			}
		}
	} else if body.After != nil {
		if *body.After == 0 {
			insertAt = 0
		} else {
			found := false
			var target blockOrderRow
			for i, row := range remaining {
				if row.id == *body.After {
					insertAt = i + 1
					target = row
					found = true
				} else if found && ordered[startIdx].panelID == blockID && row.panelID == target.panelID {
					insertAt = i + 1 // a panel goes after the whole panel that holds the target
				}
			}
			if !found {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID."))
				return
			}
		}
	}

	reordered := make([]blockOrderRow, 0, len(ordered))
	reordered = append(reordered, remaining[:insertAt]...)
	reordered = append(reordered, moving...)
	reordered = append(reordered, remaining[insertAt:]...)

	newPos := 1
	for i, row := range reordered {
		pos := i + 1
		if row.id == blockID {
			newPos = pos
		}
		if _, err := tx.Exec(r.Context(), `UPDATE blocks SET position = $1 WHERE id = $2`, pos, row.id); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update block position: %w", err))
			return
		}
	}
	newVer := blkVer + 1
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET version = $1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = $5
	`, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("bump moved block version: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, 'move', $3, $4, $5, $6, FALSE, $7, $8, $9, $10)
	`, blockID, newVer, blkContent, blkAttID, blkCaption, newPos, blkStatus, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert move block version: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit move block tx: %w", err))
		return
	}

	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}
