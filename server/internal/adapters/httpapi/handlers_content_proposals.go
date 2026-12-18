package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"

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
	WriteJSON(w, http.StatusCreated, proposalCreateResponse{
		Proposal: proposalToJSON(prop),
		Woken: rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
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
	items := make([]proposalResponse, 0, len(list))
	for _, p := range list {
		items = append(items, proposalToJSON(p))
	}
	WriteJSON(w, http.StatusOK, proposalListResponse{Items: items, Total: len(items)})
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

func (rt *Router) loadProposalJSON(ctx context.Context, actor domain.Actor, threadID, proposalID int64) (proposalDetailResponse, error) {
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
			return proposalDetailResponse{}, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
		return proposalDetailResponse{}, fmt.Errorf("load proposal %d: %w", proposalID, err)
	}
	if rt.deps.Content != nil {
		readable, rErr := rt.deps.Content.FilterReadableThreadIDs(ctx, actor, threadID, []int64{p.ThreadID})
		if rErr != nil {
			return proposalDetailResponse{}, rErr
		}
		if !readable[p.ThreadID] {
			return proposalDetailResponse{}, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
	}
	p.Author = domain.ActorIdentity{AgentID: p.ByAgent, Name: authorName, AgentType: authorType}
	return proposalDetailToJSON(p, blockVer, deciderName, proposalDiff(p, blockType, baseContent, baseCaption)), nil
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
	WriteJSON(w, http.StatusOK, proposalDecisionResponse{
		Proposal: propJSON,
		Woken:    rt.warnProposer(r.Context(), actor, threadID, proposalID, false),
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
	WriteJSON(w, http.StatusOK, proposalWithdrawResponse{Proposal: propJSON})
}
