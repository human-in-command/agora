package postgres

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// loadThreadOpenHumanCards returns the open decision cards (ask requests)
// still awaiting a human answer on the thread, most recent first. It keeps
// RequestsForMe/RequestsFromMe untouched: cards are a human-side summary.
func loadThreadOpenHumanCards(ctx context.Context, q Querier, threadID, readsFrom int64) []domain.HandoffCardSummary {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (m.id)
		       m.id, m.content, m.created_at,
		       ta.name, COALESCE(tm.name, '')
		FROM messages m
		JOIN request_statuses rs ON rs.message_id = m.id AND rs.done_at IS NULL
		JOIN agents ta ON ta.id = rs.agent_id AND ta.agent_type IN ('human', 'humain')
		LEFT JOIN machines tm ON tm.id = ta.machine_id
		WHERE m.thread_id = $1
		  AND m.id >= $2
		  AND m.kind = 'request'
		  AND m.deleted_at IS NULL
		  AND m.withdrawn_at IS NULL
		  AND m.answered_at IS NULL
		ORDER BY m.id DESC
		LIMIT 10
	`, threadID, readsFrom)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var cards []domain.HandoffCardSummary
	seen := make(map[int64]bool, 10)
	for rows.Next() {
		var (
			msgID     int64
			content   string
			createdAt time.Time
			toName    string
			machName  string
		)
		if err := rows.Scan(&msgID, &content, &createdAt, &toName, &machName); err != nil {
			continue
		}
		if seen[msgID] {
			continue
		}
		seen[msgID] = true
		to := toName
		if machName != "" {
			to = toName + "@" + machName
		}
		cards = append(cards, domain.HandoffCardSummary{
			MessageID:     msgID,
			To:            to,
			DateLabel:     createdAt.UTC().Format("02/01 15:04"),
			PromptExcerpt: content,
		})
	}
	return cards
}
