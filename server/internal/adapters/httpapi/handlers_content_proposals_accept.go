package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// acceptTarget is what accepting a proposal reads under lock: the proposal and
// the block it targets, with the deck's and the block's archive marks.
type acceptTarget struct {
	deckID       int64
	blockID      int64
	op           string
	content      *string
	caption      *string
	versionBase  int
	state        string
	blockOwner   int64
	blockType    string
	blockVersion int
	blockPos     int
	blockContent *string
	blockAttach  *int64
	blockCaption *string
	blockStatus  *string
	blockArchive *time.Time
	deckArchived *time.Time
}

// acceptedBlock is the block row once the proposal is applied.
type acceptedBlock struct {
	version    int
	content    *string
	caption    *string
	status     *string
	archivedAt *time.Time
	archivedBy *int64
}

func (rt *Router) handleAcceptProposal(w http.ResponseWriter, r *http.Request) {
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
	proposalID, err := parsePositiveID(r.PathValue("proposal_id"), "proposal_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := rt.acceptProposal(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, proposalAcceptResponse{
		Proposal: propJSON,
		Block:    blkJSON,
		Woken:    rt.warnProposer(r.Context(), actor, threadID, proposalID, true),
	})
}

// acceptProposal applies an open proposal to its block in one transaction and
// returns the block ID.
func (rt *Router) acceptProposal(ctx context.Context, actor domain.Actor, threadID, proposalID int64) (int64, error) {
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(ctx, actor)
	if err != nil {
		return 0, err
	}
	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin accept proposal tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	target, err := rt.lockProposalTarget(ctx, tx, actor, threadID, proposalID)
	if err != nil {
		return 0, err
	}
	if err := checkProposalAcceptable(actor, actorAgentID, target); err != nil {
		return 0, err
	}
	applied := planAcceptedBlock(target, now, actorAgentID)
	if err := writeAcceptedProposal(ctx, tx, proposalID, target, applied, actorAgentID, actorSessionID, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit accept proposal tx: %w", err)
	}
	return target.blockID, nil
}

// lockProposalTarget locks the deck attachment, then the proposal and its
// block, in the canonical order (deck_threads, then decks/blocks/proposals).
func (rt *Router) lockProposalTarget(ctx context.Context, tx contentTx, actor domain.Actor, threadID, proposalID int64) (acceptTarget, error) {
	var (
		t              acceptTarget
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
	)
	err := tx.QueryRow(ctx, `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM block_proposals p
		JOIN decks d ON d.id = p.deck_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
		FOR SHARE OF dt
	`, proposalID, threadID).Scan(&t.deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if isNoRows(err) {
			return t, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
		return t, fmt.Errorf("lock deck attachment for accept: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, t.deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		return t, err
	}
	err = tx.QueryRow(ctx, `
		SELECT p.block_id, p.operation, p.content, p.caption, p.version_base, p.state,
		       b.owner_agent, b.type, b.version, b.position, b.content, b.attachment_id,
		       b.caption, b.status, b.archived_at, d.archived_at
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN decks d ON d.id = p.deck_id
		WHERE p.id = $1
		FOR UPDATE OF p, b
	`, proposalID).Scan(
		&t.blockID, &t.op, &t.content, &t.caption, &t.versionBase, &t.state,
		&t.blockOwner, &t.blockType, &t.blockVersion, &t.blockPos, &t.blockContent, &t.blockAttach,
		&t.blockCaption, &t.blockStatus, &t.blockArchive, &t.deckArchived,
	)
	if err != nil {
		if isNoRows(err) {
			return t, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
		return t, fmt.Errorf("load proposal for accept: %w", err)
	}
	return t, nil
}

// checkProposalAcceptable refuses, in order: a caller who is neither the block
// owner nor an operator, a closed proposal, an archived deck or block, and a
// block that moved past the version the proposal targets.
func checkProposalAcceptable(actor domain.Actor, actorAgentID int64, t acceptTarget) error {
	if actor.Kind != domain.ActorOperator && actorAgentID != t.blockOwner {
		return domain.Forbidden(apiv3.RefusalCode("not_owner"), "Only the block owner or a human operator can accept this proposal.", "Ask the block owner.")
	}
	if t.state != "open" {
		return domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list.")
	}
	if t.deckArchived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if t.blockArchive != nil {
		return domain.Conflict(apiv3.CodeBlockArchived, "This block is archived.", "Restore the block first.")
	}
	if t.blockVersion != t.versionBase {
		return domain.Conflict(apiv3.RefusalCode("proposal_stale"), fmt.Sprintf("Block has changed since proposal (v%d vs v%d).", t.blockVersion, t.versionBase), "Review the latest block version before deciding.")
	}
	return nil
}

// planAcceptedBlock computes the block row once the proposal is applied: an
// archive marks it archived, an edit replaces the caption of an attachment or
// the content of any other block and reopens a block sent back for rework.
func planAcceptedBlock(t acceptTarget, now time.Time, actorAgentID int64) acceptedBlock {
	next := acceptedBlock{version: t.blockVersion + 1, content: t.blockContent, caption: t.blockCaption, status: t.blockStatus}
	if t.op == "archive" {
		next.archivedAt = &now
		next.archivedBy = &actorAgentID
		return next
	}
	if t.blockType == "attachment" {
		next.caption = t.caption
	} else if t.content != nil {
		next.content = t.content
	}
	if next.status != nil && (*next.status == "to_redo" || *next.status == "a_refaire") {
		reviewed := "to_review"
		next.status = &reviewed
	}
	return next
}

// writeAcceptedProposal updates the block, records its new version, settles
// its panel and marks the proposal accepted.
func writeAcceptedProposal(ctx context.Context, tx contentTx, proposalID int64, t acceptTarget, next acceptedBlock, actorAgentID int64, actorSessionID *int64, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = $8, updated_at = $9
		WHERE id = $10
	`, next.content, next.caption, next.status, next.archivedAt, next.archivedBy, next.version, actorAgentID, actorSessionID, now, t.blockID); err != nil {
		return fmt.Errorf("apply accepted proposal: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, t.blockID, next.version, t.op, next.content, t.blockAttach, next.caption, t.blockPos, t.op == "archive", next.status, proposalID, actorAgentID, actorSessionID, now); err != nil {
		return fmt.Errorf("insert accepted proposal version: %w", err)
	}
	var err error
	if t.op == "archive" {
		err = archivePanelContents(ctx, tx, t.blockID, actorAgentID, actorSessionID, now)
	} else {
		err = askPanelAgain(ctx, tx, t.blockID, actorAgentID, actorSessionID, now, sentBack)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE block_proposals
		SET state = 'accepted', decided_by = $1, decided_session = $2, decided_at = $3, result_version = $4
		WHERE id = $5
	`, actorAgentID, actorSessionID, now, next.version, proposalID); err != nil {
		return fmt.Errorf("mark proposal accepted: %w", err)
	}
	return nil
}
