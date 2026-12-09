package postgres

import (
	"context"
	"errors"
	"fmt"

	"agora/server/internal/ports"

	"github.com/jackc/pgx/v5"
)

var _ ports.AgentNewsRepository = (*SessionRepo)(nil)

// ClaimAgentNews: the row is locked only when something is pending; of two
// concurrent calls, the second finds the condition false once it gets the lock.
func (r *SessionRepo) ClaimAgentNews(ctx context.Context, sessionID int64, latest int) (int, bool, error) {
	var through int
	err := QuerierFromContext(ctx, r.pool).QueryRow(ctx, `
		UPDATE sessions s
		SET news_through = $2
		FROM (
			SELECT id, news_through FROM sessions
			WHERE id = $1 AND news_through < $2
			FOR UPDATE
		) old
		WHERE s.id = old.id
		RETURNING old.news_through
	`, sessionID, latest).Scan(&through)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("claim agent news for session %d: %w", sessionID, err)
	}
	return through, true, nil
}
