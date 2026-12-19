package httpapi

import (
	"context"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"github.com/jackc/pgx/v5"
)

func (rt *Router) loadOperatorHumanAgentIDs(ctx context.Context, userID, primaryAgentID int64) []int64 {
	humanIDs := make([]int64, 0, 4)
	if primaryAgentID > 0 {
		humanIDs = append(humanIDs, primaryAgentID)
	}
	if rt.deps.DB == nil || userID <= 0 {
		return humanIDs
	}
	hRows, hErr := rt.deps.DB.Query(ctx, `
		SELECT a.id
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1 AND a.agent_type IN ('human', 'humain')
	`, userID)
	if hErr != nil {
		return humanIDs
	}
	defer hRows.Close()
	for hRows.Next() {
		var id int64
		if hRows.Scan(&id) == nil && id > 0 && id != primaryAgentID {
			humanIDs = append(humanIDs, id)
		}
	}
	return humanIDs
}

// buildDeckReviewExitMessage builds the thread system message for a human
// finishing a deck review (validate, archive done=true, or filing with open
// remarks). Open remarks are never auto-resolved so the author can still read
// and resolve them after seeing the summary.
func buildDeckReviewExitMessage(threadID int64, deck domain.Deck, whoName string, remarks []domain.BlockRemark) (string, map[string]any, bool) {
	if len(remarks) == 0 && deck.Nature != "decide" {
		return "", nil, false
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deck.ID,
		"fil":         threadID,
		"travail":     true,
		"archive_doc": "archiver",
		"fini":        true,
		"range":       true,
		// the round "I'm done" closes: the round history dates it there (#136)
		"round": max(deck.Round, 1),
	}
	if len(remarks) == 0 {
		return fmt.Sprintf("%s finished with %q", whoName, deck.Title), eventData, true
	}
	shortSummary, detail := buildFeedbackSummaries(deck, deck.Blocks, remarks)
	eventData["retours"] = true
	if shortSummary != "" {
		eventData["resume"] = shortSummary
	}
	if detail != "" {
		eventData["detail"] = detail
	}
	head := fmt.Sprintf("%s finished with %q", whoName, deck.Title)
	if shortSummary != "" {
		head += fmt.Sprintf(" (%s)", shortSummary)
	}
	head += fmt.Sprintf(" — odea deck read %d %d", threadID, deck.ID)
	content := head
	if detail != "" {
		content = head + "\n" + detail
	}
	return content, eventData, true
}

func (rt *Router) finalizeDeckReviewExitInTx(
	ctx context.Context,
	tx pgx.Tx,
	actor domain.Actor,
	th domain.ThreadSummary,
	deck domain.Deck,
	humanAgentID int64,
	whoName string,
	remarks []domain.BlockRemark,
	effectiveMode string,
	now time.Time,
) (*int64, string, error) {
	comment := "read"
	if deck.Nature == "decide" {
		comment = "decided"
	}
	if err := rt.upsertDeckReadFiled(ctx, tx, actor.UserID, deck.ID, comment, true, now); err != nil {
		return nil, comment, fmt.Errorf("file deck read on review exit: %w", err)
	}
	if deck.IsOrigin && effectiveMode != domain.DeckAccessModeRead {
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deck.ID, th.ID); err != nil {
			return nil, comment, fmt.Errorf("mark deck reviewed on review exit: %w", err)
		}
	}
	content, eventData, emit := buildDeckReviewExitMessage(th.ID, deck, whoName, remarks)
	if !emit {
		return nil, comment, nil
	}
	mid, err := rt.insertDeckSystemMessage(ctx, tx, th, humanAgentID, content, eventData, now)
	if err != nil {
		return nil, comment, err
	}
	return &mid, comment, nil
}
