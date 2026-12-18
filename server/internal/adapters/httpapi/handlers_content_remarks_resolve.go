package httpapi

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// resolveRemark checks the actor may act on the remark, then resolves or reopens it.
// already is true when the remark was already in the asked state.
func (rt *Router) resolveRemark(ctx context.Context, actor domain.Actor, threadID, remarkID int64, resolve bool) (domain.BlockRemark, bool, error) {
	if _, err := rt.loadThreadForDeckAction(ctx, actor, threadID, true); err != nil {
		return domain.BlockRemark{}, false, err
	}
	actorAgentID, _, whoName, err := rt.lookupDeckActor(ctx, actor)
	if err != nil {
		return domain.BlockRemark{}, false, err
	}
	rm, err := rt.loadRemarkForResolution(ctx, actor, actorAgentID, threadID, remarkID)
	if err != nil {
		return domain.BlockRemark{}, false, err
	}
	already := (resolve && rm.ResolvedAt != nil) || (!resolve && rm.ResolvedAt == nil)
	if already {
		return rm, true, nil
	}
	if err := rt.writeRemarkResolution(ctx, &rm, remarkID, whoName, resolve); err != nil {
		return domain.BlockRemark{}, false, err
	}
	return rm, false, nil
}

// loadRemarkForResolution reads the remark and refuses an archived deck or an actor
// that is neither the remark author, the block owner nor an operator.
func (rt *Router) loadRemarkForResolution(ctx context.Context, actor domain.Actor, actorAgentID, threadID, remarkID int64) (domain.BlockRemark, error) {
	var (
		rm           domain.BlockRemark
		authorName   string
		authorType   string
		deckArchived *time.Time
		deckOwner    int64
		blockOwner   *int64
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT r.id, r.block_id, r.deck_id, r.thread_id, r.body, r.by_agent, r.by_session, r.at,
		       r.anchor, r.anchor_version, r.resolved_at, COALESCE(r.resolved_by, ''),
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''),
		       d.archived_at, d.owner_agent, b.owner_agent
		FROM block_remarks r
		JOIN decks d ON d.id = r.deck_id
		JOIN deck_threads dt ON dt.deck_id = r.deck_id AND dt.thread_id = $2
		LEFT JOIN blocks b ON b.id = r.block_id
		LEFT JOIN agents a ON a.id = r.by_agent
		WHERE r.id = $1
	`, remarkID, threadID).Scan(
		&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Body, &rm.ByAgent, &rm.BySession, &rm.At,
		&rm.Anchor, &rm.AnchorVersion, &rm.ResolvedAt, &rm.ResolvedBy,
		&authorName, &authorType,
		&deckArchived, &deckOwner, &blockOwner,
	)
	if err != nil {
		if isNoRows(err) {
			return rm, domain.NotFound(apiv3.CodeNotFound, "Remark not found.", "Verify the remark ID.")
		}
		return rm, fmt.Errorf("load remark %d: %w", remarkID, err)
	}
	if deckArchived != nil {
		return rm, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if actor.Kind != domain.ActorOperator {
		owner := deckOwner
		if blockOwner != nil {
			owner = *blockOwner
		}
		if actorAgentID != rm.ByAgent && actorAgentID != owner {
			return rm, domain.Forbidden(apiv3.CodeNotAuthor, "Only the remark author or block owner can resolve or reopen this remark.", "Ask the author or an operator.")
		}
	}
	rm.Author = domain.ActorIdentity{AgentID: rm.ByAgent, Name: authorName, AgentType: authorType}
	return rm, nil
}

// writeRemarkResolution marks the remark resolved by whoName, or reopens it, and
// mirrors the new state on rm.
func (rt *Router) writeRemarkResolution(ctx context.Context, rm *domain.BlockRemark, remarkID int64, whoName string, resolve bool) error {
	if resolve {
		now := rt.deps.Clock.Now().UTC()
		if _, err := rt.deps.DB.Exec(ctx, `
			UPDATE block_remarks SET resolved_at = $1, resolved_by = $2 WHERE id = $3
		`, now, whoName, remarkID); err != nil {
			return fmt.Errorf("resolve remark %d: %w", remarkID, err)
		}
		rm.ResolvedAt = &now
		rm.ResolvedBy = whoName
		return nil
	}
	if _, err := rt.deps.DB.Exec(ctx, `
		UPDATE block_remarks SET resolved_at = NULL, resolved_by = NULL WHERE id = $1
	`, remarkID); err != nil {
		return fmt.Errorf("reopen remark %d: %w", remarkID, err)
	}
	rm.ResolvedAt = nil
	rm.ResolvedBy = ""
	return nil
}
