package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// blockCorrectionState is the locked state a correction acts on.
type blockCorrectionState struct {
	blkType      string
	blkVer       int
	blkPos       int
	blkArchived  *time.Time
	deckArchived *time.Time
	blkContent   *string
	blkAttID     *int64
	blkCaption   *string
	blkStatus    *string
}

// correctionRun holds the identities and the instant of one correction.
type correctionRun struct {
	blockID      int64
	deckID       int64
	threadID     int64
	humanAgentID int64
	operation    string
	now          time.Time
}

// correctionWrite is what a correction writes: the payload of its accepted
// proposal, and the new state of the block.
type correctionWrite struct {
	content, caption       *string
	newContent, newCaption *string
	newStatus              *string
	newArchAt              *time.Time
	newArchBy              *int64
}

func (rt *Router) handleUICorrectBlock(
	w http.ResponseWriter,
	r *http.Request,
	actor domain.Actor,
	threadID, blockID int64,
	operation string,
	version int,
	content, caption, reason *string,
) {
	propID, err := rt.correctBlock(r.Context(), actor, threadID, blockID, operation, version, content, caption, reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
	WriteJSON(w, http.StatusCreated, blockCorrectedResponse{
		Proposal: propJSON,
		Block:    blkJSON,
		Woken: rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockCorrection(who, bid, threadID, subject)
		}),
	})
}

// correctBlock applies an edit or an archive to a block as an accepted proposal,
// in one transaction, and returns the proposal id.
func (rt *Router) correctBlock(ctx context.Context, actor domain.Actor, threadID, blockID int64, operation string, version int, content, caption, reason *string) (int64, error) {
	if _, err := rt.loadThreadForDeckAction(ctx, actor, threadID, true); err != nil {
		return 0, err
	}
	humanAgentID, _, _, err := rt.lookupDeckActor(ctx, actor)
	if err != nil {
		return 0, err
	}
	if operation != "edit" && operation != "archive" {
		return 0, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid proposal operation.", "Use 'edit' or 'archive'.")
	}
	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin correction tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	deckID, err := rt.lockCorrectionDeck(ctx, tx, actor, threadID, blockID)
	if err != nil {
		return 0, err
	}
	st, err := loadBlockCorrectionState(ctx, tx, blockID)
	if err != nil {
		return 0, err
	}
	if err := checkBlockCorrection(st, version); err != nil {
		return 0, err
	}
	run := correctionRun{blockID: blockID, deckID: deckID, threadID: threadID, humanAgentID: humanAgentID, operation: operation, now: now}
	plan, err := planCorrection(st, run, content, caption)
	if err != nil {
		return 0, err
	}
	propID, err := insertCorrectionProposal(ctx, tx, run, st, plan, reason)
	if err != nil {
		return 0, err
	}
	if err := applyCorrection(ctx, tx, run, st, plan); err != nil {
		return 0, err
	}
	if err := recordCorrectionVersion(ctx, tx, run, st, plan, propID); err != nil {
		return 0, err
	}
	if err := applyCorrectionToPanel(ctx, tx, run); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit correction tx: %w", err)
	}
	return propID, nil
}

// lockCorrectionDeck locks the deck link first (canonical lock order) and checks
// the deck is editable from this thread.
func (rt *Router) lockCorrectionDeck(ctx context.Context, tx contentTx, actor domain.Actor, threadID, blockID int64) (int64, error) {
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
		return 0, fmt.Errorf("lock deck attachment for correction: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		return 0, err
	}
	return deckID, nil
}

// loadBlockCorrectionState reads the block row for update, with its deck state.
func loadBlockCorrectionState(ctx context.Context, tx contentTx, blockID int64) (blockCorrectionState, error) {
	var st blockCorrectionState
	err := tx.QueryRow(ctx, `
		SELECT b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&st.blkType, &st.blkVer, &st.blkPos, &st.blkArchived, &st.deckArchived, &st.blkContent, &st.blkAttID, &st.blkCaption, &st.blkStatus)
	if err != nil {
		if isNoRows(err) {
			return st, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return st, fmt.Errorf("load block for correction: %w", err)
	}
	return st, nil
}

// checkBlockCorrection refuses a correction the locked block state does not allow.
func checkBlockCorrection(st blockCorrectionState, version int) error {
	if st.deckArchived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if st.blkArchived != nil {
		return domain.Conflict(apiv3.CodeBlockArchived, "Cannot edit an archived block.", "Restore the block first.")
	}
	if version > 0 && version != st.blkVer {
		return domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", version, st.blkVer), "Reload the block and retry.")
	}
	return nil
}

// planCorrection decides what the correction writes. It has no side effect.
// An archive clears the payload; an edit trims an attachment caption, or
// validates and normalizes the content of a text, section or list block.
func planCorrection(st blockCorrectionState, run correctionRun, content, caption *string) (correctionWrite, error) {
	plan := correctionWrite{
		content:    content,
		caption:    caption,
		newContent: st.blkContent,
		newCaption: st.blkCaption,
		newStatus:  st.blkStatus,
	}
	if run.operation == "archive" {
		plan.content = nil
		plan.caption = nil
		plan.newArchAt = &run.now
		plan.newArchBy = &run.humanAgentID
		return plan, nil
	}
	if st.blkType == "attachment" {
		if caption != nil {
			c := strings.TrimSpace(*caption)
			if c == "" {
				plan.newCaption = nil
				plan.caption = nil
			} else {
				plan.newCaption = &c
				plan.caption = &c
			}
		}
		plan.content = nil
	} else {
		if content == nil || strings.TrimSpace(*content) == "" {
			return correctionWrite{}, domain.InvalidInput(apiv3.CodeInvalidField, "Block content cannot be empty.", "Provide updated content.")
		}
		if st.blkType == "section" {
			if _, ref := domain.ValidateSectionContent(*content); ref != nil {
				return correctionWrite{}, ref
			}
		}
		c := strings.ReplaceAll(*content, "\r\n", "\n")
		plan.newContent = &c
		plan.content = &c
		plan.caption = nil
	}
	if plan.newStatus != nil && (*plan.newStatus == "to_redo" || *plan.newStatus == "a_refaire") {
		status := "to_review"
		plan.newStatus = &status
	}
	return plan, nil
}

// insertCorrectionProposal records the correction as an accepted proposal.
func insertCorrectionProposal(ctx context.Context, tx contentTx, run correctionRun, st blockCorrectionState, plan correctionWrite, reason *string) (int64, error) {
	var propID int64
	err := tx.QueryRow(ctx, `
		INSERT INTO block_proposals (
			block_id, deck_id, thread_id, operation, content, caption, reason,
			version_base, state, by_agent, at, decided_by, decided_at, result_version
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'accepted', $9, $10, $9, $10, $11)
		RETURNING id
	`, run.blockID, run.deckID, run.threadID, run.operation, plan.content, plan.caption, reason, st.blkVer, run.humanAgentID, run.now, st.blkVer+1).Scan(&propID)
	if err != nil {
		return 0, fmt.Errorf("insert accepted correction proposal: %w", err)
	}
	return propID, nil
}

// applyCorrection writes the new state of the block.
func applyCorrection(ctx context.Context, tx contentTx, run correctionRun, st blockCorrectionState, plan correctionWrite) error {
	if _, err := tx.Exec(ctx, `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = NULL, updated_at = $8
		WHERE id = $9
	`, plan.newContent, plan.newCaption, plan.newStatus, plan.newArchAt, plan.newArchBy, st.blkVer+1, run.humanAgentID, run.now, run.blockID); err != nil {
		return fmt.Errorf("apply correction to block: %w", err)
	}
	return nil
}

// recordCorrectionVersion keeps the corrected state in the block's history.
func recordCorrectionVersion(ctx context.Context, tx contentTx, run correctionRun, st blockCorrectionState, plan correctionWrite, propID int64) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, run.blockID, st.blkVer+1, run.operation, plan.newContent, st.blkAttID, plan.newCaption, st.blkPos, run.operation == "archive", plan.newStatus, propID, run.humanAgentID, run.now); err != nil {
		return fmt.Errorf("insert correction block version: %w", err)
	}
	return nil
}

// applyCorrectionToPanel archives the contents of the panel the block opens, or
// asks the panel to be looked at again when the block is edited.
func applyCorrectionToPanel(ctx context.Context, tx contentTx, run correctionRun) error {
	if run.operation == "archive" {
		return archivePanelContents(ctx, tx, run.blockID, run.humanAgentID, nil, run.now)
	}
	return askPanelAgain(ctx, tx, run.blockID, run.humanAgentID, nil, run.now, sentBack)
}
