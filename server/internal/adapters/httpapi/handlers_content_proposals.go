package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleCreateBlockProposal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
		Operation   string  `json:"operation"`
		Content     *string `json:"content"`
		Caption     *string `json:"caption"`
		Archive     bool    `json:"archive"`
		Reason      *string `json:"reason"`
		VersionBase int     `json:"version_base"`
		Version     int     `json:"version"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	versionBase := body.VersionBase
	if versionBase <= 0 && body.Version > 0 {
		versionBase = body.Version
	}
	op := strings.TrimSpace(body.Operation)
	if op == "" {
		if body.Archive {
			op = "archive"
		} else {
			op = "edit"
		}
	}

	// Operator UI corrections apply immediately as an accepted proposal.
	if actor.Kind == domain.ActorOperator && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && rt.deps.DB != nil {
		rt.handleUICorrectBlock(w, r, actor, threadID, blockID, op, versionBase, body.Content, body.Caption, body.Reason)
		return
	}

	prop, err := rt.deps.Content.CreateBlockProposal(r.Context(), actor, threadID, blockID, app.CreateBlockProposalInput{
		Operation:   op,
		Content:     body.Content,
		Caption:     body.Caption,
		Reason:      body.Reason,
		VersionBase: versionBase,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"proposal": proposalToJSON(prop),
		"woken": rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockProposal(who, prop.ID, bid, threadID, subject)
		}),
	})
}

func (rt *Router) handleListBlockProposals(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	list, err := rt.deps.Content.ListBlockProposals(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskProposalsForViewer(r.Context(), actor.UserID, list)
	items := make([]map[string]any, 0, len(list))
	for _, p := range list {
		items = append(items, proposalToJSON(p))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) maskProposalsForViewer(ctx context.Context, viewerUserID int64, list []domain.BlockProposal) {
	if len(list) == 0 {
		return
	}
	ptrs := make([]*domain.ActorIdentity, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i].Author)
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

func (rt *Router) loadProposalJSON(ctx context.Context, actor domain.Actor, threadID, proposalID int64) (map[string]any, error) {
	var (
		p           domain.BlockProposal
		authorName  string
		authorType  string
		deciderName *string
		blockVer    int
		blockType   string
		baseContent *string
		baseCaption *string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT p.id, p.block_id, p.deck_id, p.thread_id, p.operation, p.content, p.caption, p.reason,
		       p.version_base, p.state, p.by_agent, p.by_session, p.at,
		       p.decided_by, p.decided_at, p.decision_reason, p.result_version,
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''), ad.name,
		       b.version, b.type, bv.content, bv.caption
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		LEFT JOIN agents a ON a.id = p.by_agent
		LEFT JOIN agents ad ON ad.id = p.decided_by
		LEFT JOIN block_versions bv ON bv.block_id = p.block_id AND bv.version = p.version_base
		WHERE p.id = $1
	`, proposalID, threadID).Scan(
		&p.ID, &p.BlockID, &p.DeckID, &p.ThreadID, &p.Operation, &p.Content, &p.Caption, &p.Reason,
		&p.VersionBase, &p.State, &p.ByAgent, &p.BySession, &p.At,
		&p.DecidedBy, &p.DecidedAt, &p.DecisionReason, &p.ResultVersion,
		&authorName, &authorType, &deciderName,
		&blockVer, &blockType, &baseContent, &baseCaption,
	)
	if err != nil {
		if isNoRows(err) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
		return nil, fmt.Errorf("load proposal %d: %w", proposalID, err)
	}
	if rt.deps.Content != nil {
		readable, rErr := rt.deps.Content.FilterReadableThreadIDs(ctx, actor, threadID, []int64{p.ThreadID})
		if rErr != nil {
			return nil, rErr
		}
		if !readable[p.ThreadID] {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
	}
	p.Author = domain.ActorIdentity{AgentID: p.ByAgent, Name: authorName, AgentType: authorType}
	out := proposalToJSON(p)
	out["block_version"] = blockVer
	out["stale"] = p.State == "open" && blockVer != p.VersionBase
	if deciderName != nil {
		out["decided_by"] = *deciderName
	}
	if p.Operation == "archive" {
		out["diff"] = nil
	} else if blockType == "attachment" {
		out["diff"] = buildSimpleUnifiedDiff(derefStr(baseCaption), derefStr(p.Caption))
	} else {
		out["diff"] = buildSimpleUnifiedDiff(derefStr(baseContent), derefStr(p.Content))
	}
	return out, nil
}

func (rt *Router) handleGetProposal(w http.ResponseWriter, r *http.Request) {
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
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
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
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin accept proposal tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID       int64
		blockID      int64
		propOp       string
		propContent  *string
		propCaption  *string
		propVerBase  int
		propState    string
		blkOwner     int64
		blkType      string
		blkVer       int
		blkPos       int
		blkContent   *string
		blkAttID     *int64
		blkCaption   *string
		blkStatus    *string
		blkArchived  *time.Time
		deckArchived *time.Time
	)
	var (
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks/proposals).
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM block_proposals p
		JOIN decks d ON d.id = p.deck_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
		FOR SHARE OF dt
	`, proposalID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for accept: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT p.block_id, p.operation, p.content, p.caption, p.version_base, p.state,
		       b.owner_agent, b.type, b.version, b.position, b.content, b.attachment_id,
		       b.caption, b.status, b.archived_at, d.archived_at
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN decks d ON d.id = p.deck_id
		WHERE p.id = $1
		FOR UPDATE OF p, b
	`, proposalID).Scan(
		&blockID, &propOp, &propContent, &propCaption, &propVerBase, &propState,
		&blkOwner, &blkType, &blkVer, &blkPos, &blkContent, &blkAttID,
		&blkCaption, &blkStatus, &blkArchived, &deckArchived,
	)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for accept: %w", err))
		return
	}
	if actor.Kind != domain.ActorOperator && actorAgentID != blkOwner {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.RefusalCode("not_owner"), "Only the block owner or a human operator can accept this proposal.", "Ask the block owner."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "This block is archived.", "Restore the block first."))
		return
	}
	if blkVer != propVerBase {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_stale"), fmt.Sprintf("Block has changed since proposal (v%d vs v%d).", blkVer, propVerBase), "Review the latest block version before deciding."))
		return
	}

	newVer := blkVer + 1
	newContent := blkContent
	newCaption := blkCaption
	newStatus := blkStatus
	var newArchAt *time.Time
	var newArchBy *int64
	if propOp == "archive" {
		newArchAt = &now
		newArchBy = &actorAgentID
	} else {
		if blkType == "attachment" {
			newCaption = propCaption
		} else if propContent != nil {
			newContent = propContent
		}
		if newStatus != nil && (*newStatus == "to_redo" || *newStatus == "a_refaire") {
			st := "to_review"
			newStatus = &st
		}
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = $8, updated_at = $9
		WHERE id = $10
	`, newContent, newCaption, newStatus, newArchAt, newArchBy, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("apply accepted proposal: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, blockID, newVer, propOp, newContent, blkAttID, newCaption, blkPos, propOp == "archive", newStatus, proposalID, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert accepted proposal version: %w", err))
		return
	}
	if propOp == "archive" {
		err = archivePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, now)
	} else {
		err = askPanelAgain(r.Context(), tx, blockID, actorAgentID, actorSessionID, now, sentBack)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'accepted', decided_by = $1, decided_session = $2, decided_at = $3, result_version = $4
		WHERE id = $5
	`, actorAgentID, actorSessionID, now, newVer, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark proposal accepted: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit accept proposal tx: %w", err))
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken":    rt.warnProposer(r.Context(), actor, threadID, proposalID, true),
	})
}

func (rt *Router) handleRejectProposal(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Reason *string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	var reasonPtr *string
	if body.Reason != nil {
		s := strings.TrimSpace(*body.Reason)
		if len(s) > 500 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Rejection reason cannot exceed 500 characters.", "Shorten the reason."))
			return
		}
		if s != "" {
			reasonPtr = &s
		}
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

	var (
		propState string
		blkOwner  int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT p.state, b.owner_agent
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&propState, &blkOwner)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for reject: %w", err))
		return
	}
	if actor.Kind != domain.ActorOperator && actorAgentID != blkOwner {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.RefusalCode("not_owner"), "Only the block owner or a human operator can reject this proposal.", "Ask the block owner."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'rejected', decided_by = $1, decided_session = $2, decided_at = $3, decision_reason = $4
		WHERE id = $5
	`, actorAgentID, actorSessionID, now, reasonPtr, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("reject proposal %d: %w", proposalID, err))
		return
	}
	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"woken":    rt.warnProposer(r.Context(), actor, threadID, proposalID, false),
	})
}

func (rt *Router) handleWithdrawProposal(w http.ResponseWriter, r *http.Request) {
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
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		propState string
		byAgent   int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT p.state, p.by_agent
		FROM block_proposals p
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&propState, &byAgent)
	if err != nil {
		if isNoRows(err) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for withdraw: %w", err))
		return
	}
	if actorAgentID != byAgent {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeNotAuthor, "Only the proposal author can withdraw it.", "Ask the author to withdraw it."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'withdrawn', decided_by = $1, decided_session = $2, decided_at = $3
		WHERE id = $4
	`, actorAgentID, actorSessionID, now, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("withdraw proposal %d: %w", proposalID, err))
		return
	}
	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
	})
}
