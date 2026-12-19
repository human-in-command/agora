package httpapi

import (
	"context"
	"strings"

	"agora/server/internal/domain"
)

// isHumanReviewingHumanDeck returns true when the human operator is performing
// a mid-review action (verdict or remark) on a deck targeting the human. Such
// intermediate gestures must not wake agents before the final feedback gesture.
func (rt *Router) isHumanReviewingHumanDeck(ctx context.Context, actor domain.Actor, threadID, blockID int64) bool {
	if actor.Kind != domain.ActorOperator {
		return false
	}
	if rt.deps.DB != nil {
		var audience string
		if err := rt.deps.DB.QueryRow(ctx, `
			SELECT d.audience
			FROM blocks b
			JOIN decks d ON d.id = b.deck_id
			JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
			WHERE b.id = $1
		`, blockID, threadID).Scan(&audience); err == nil {
			return strings.EqualFold(strings.TrimSpace(audience), "human")
		}
	}
	if rt.deps.Content != nil {
		if blk, err := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID); err == nil {
			if deck, derr := rt.deps.Content.GetDeck(ctx, actor, threadID, blk.DeckID, false); derr == nil {
				return strings.EqualFold(strings.TrimSpace(deck.Audience), "human")
			}
		}
	}
	return false
}

// warnBlockAuthor leaves a targeted breadcrumb for the author of a block after a
// mutation by someone else. It is best effort and returns the notified names.
func (rt *Router) warnBlockAuthor(ctx context.Context, actor domain.Actor, threadID, blockID int64, line func(who string, blockID int64, subject string) string) []string {
	woken := []string{}
	if rt.deps.Content == nil {
		return woken
	}
	blk, err := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID)
	if err != nil {
		return woken
	}
	name, err := rt.deps.Content.WarnAgent(ctx, actor, threadID, blk.CreatedBy, blk.CreatedSession, func(who, subject string) string {
		return line(who, blk.ID, subject)
	})
	if err == nil && name != "" {
		woken = append(woken, name)
	}
	return woken
}

// warnProposer leaves a breadcrumb for the author of a proposal that was just
// accepted or rejected.
func (rt *Router) warnProposer(ctx context.Context, actor domain.Actor, threadID, proposalID int64, accepted bool) []string {
	woken := []string{}
	if rt.deps.Content == nil || rt.deps.DB == nil {
		return woken
	}
	var byAgent, blockID int64
	var bySession *int64
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT p.by_agent, p.by_session, p.block_id
		FROM block_proposals p
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&byAgent, &bySession, &blockID); err != nil {
		return woken
	}
	name, err := rt.deps.Content.WarnAgent(ctx, actor, threadID, byAgent, bySession, func(who, subject string) string {
		return domain.LineProposalDecision(who, proposalID, blockID, accepted, threadID, subject)
	})
	if err == nil && name != "" {
		woken = append(woken, name)
	}
	return woken
}
