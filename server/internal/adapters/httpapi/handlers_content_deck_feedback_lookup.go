package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// deckFeedbackLookup is the last feedback round of a deck: when the human sent it,
// and the blocks an agent added or edited since. Fields follow the sorted JSON
// names, the order the former map encoder used.
type deckFeedbackLookup struct {
	At  string  `json:"at"`
	New []int64 `json:"new"`
}

// lookupDeckFeedback returns the last feedback round of a deck of nature
// "decide", or nil when there is none or the lookup fails.
func (rt *Router) lookupDeckFeedback(ctx context.Context, actor domain.Actor, threadID, deckID int64, nature string) *deckFeedbackLookup {
	if rt.deps.DB == nil || nature != "decide" {
		return nil
	}
	readableTIDs := []int64{threadID}
	if rt.deps.Content != nil {
		if links, err := rt.deps.Content.ListDeckThreads(ctx, actor, threadID, deckID); err == nil && len(links) > 0 {
			seen := map[int64]bool{threadID: true}
			for _, l := range links {
				if l.ThreadID > 0 && !seen[l.ThreadID] {
					seen[l.ThreadID] = true
					readableTIDs = append(readableTIDs, l.ThreadID)
				}
			}
		}
	}
	var feedbackAt time.Time
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT created_at
		FROM messages
		WHERE thread_id = ANY($2::bigint[])
		  AND event = 'document'
		  AND (event_data->>'document') ~ '^[0-9]+$'
		  AND (event_data->>'document')::bigint = $1
		  AND (COALESCE((event_data->>'travail')::boolean, false) OR COALESCE((event_data->>'deck')::boolean, false))
		  AND (
		        COALESCE((event_data->>'retours')::boolean, false)
		     OR COALESCE((event_data->>'feedback')::boolean, false)
		     OR COALESCE((event_data->>'fini')::boolean, false)
		     OR COALESCE((event_data->>'done')::boolean, false)
		  )
		ORDER BY id DESC
		LIMIT 1
	`, deckID, readableTIDs).Scan(&feedbackAt)
	if err != nil {
		return nil
	}
	newIDs := make([]int64, 0)
	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT b.id
		FROM blocks b
		JOIN block_versions v ON v.block_id = b.id
		JOIN agents a ON a.id = v.by_agent
		WHERE b.deck_id = $1
		  AND b.archived_at IS NULL
		  AND v.at > $2
		  AND v.operation IN ('add', 'edit', 'restore')
		  AND a.agent_type NOT IN ('human', 'humain')
		ORDER BY b.id
	`, deckID, feedbackAt)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var bid int64
			if rows.Scan(&bid) == nil {
				newIDs = append(newIDs, bid)
			}
		}
	}
	return &deckFeedbackLookup{At: feedbackAt.UTC().Format(time.RFC3339Nano), New: newIDs}
}
