package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUICorrectBlock(
	w http.ResponseWriter,
	r *http.Request,
	actor domain.Actor,
	threadID, blockID int64,
	operation string,
	version int,
	content, caption, reason *string,
) {
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, _, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if operation != "edit" && operation != "archive" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid proposal operation.", "Use 'edit' or 'archive'."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin correction tx: %w", err))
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
		blkPos         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for correction: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkType, &blkVer, &blkPos, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for correction: %w", err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "Cannot edit an archived block.", "Restore the block first."))
		return
	}
	if version > 0 && version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", version, blkVer), "Reload the block and retry."))
		return
	}

	newVer := blkVer + 1
	newContent := blkContent
	newCaption := blkCaption
	newStatus := blkStatus
	var newArchAt *time.Time
	var newArchBy *int64
	if operation == "archive" {
		content = nil
		caption = nil
		newArchAt = &now
		newArchBy = &humanAgentID
	} else {
		if blkType == "attachment" {
			if caption != nil {
				c := strings.TrimSpace(*caption)
				if c == "" {
					newCaption = nil
					caption = nil
				} else {
					newCaption = &c
					caption = &c
				}
			}
			content = nil
		} else {
			if content == nil || strings.TrimSpace(*content) == "" {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Block content cannot be empty.", "Provide updated content."))
				return
			}
			if blkType == "section" {
				if _, ref := domain.ValidateSectionContent(*content); ref != nil {
					WriteError(w, r, rt.deps.Logger, ref)
					return
				}
			}
			c := strings.ReplaceAll(*content, "\r\n", "\n")
			newContent = &c
			content = &c
			caption = nil
		}
		if newStatus != nil && (*newStatus == "to_redo" || *newStatus == "a_refaire") {
			st := "to_review"
			newStatus = &st
		}
	}

	var propID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO block_proposals (
			block_id, deck_id, thread_id, operation, content, caption, reason,
			version_base, state, by_agent, at, decided_by, decided_at, result_version
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'accepted', $9, $10, $9, $10, $11)
		RETURNING id
	`, blockID, deckID, threadID, operation, content, caption, reason, blkVer, humanAgentID, now, newVer).Scan(&propID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert accepted correction proposal: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = NULL, updated_at = $8
		WHERE id = $9
	`, newContent, newCaption, newStatus, newArchAt, newArchBy, newVer, humanAgentID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("apply correction to block: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, blockID, newVer, operation, newContent, blkAttID, newCaption, blkPos, operation == "archive", newStatus, propID, humanAgentID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert correction block version: %w", err))
		return
	}
	if operation == "archive" {
		err = archivePanelContents(r.Context(), tx, blockID, humanAgentID, nil, now)
	} else {
		err = askPanelAgain(r.Context(), tx, blockID, humanAgentID, nil, now, sentBack)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit correction tx: %w", err))
		return
	}

	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, propID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken": rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockCorrection(who, bid, threadID, subject)
		}),
	})
}
