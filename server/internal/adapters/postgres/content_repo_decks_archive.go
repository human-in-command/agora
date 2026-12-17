package postgres

import (
	"context"
	"fmt"
	"time"
)

// ContentRepo deck lifecycle: archive markers, written by the archive gesture and
// cleared by the restore one.

func (r *ContentRepo) SetDeckArchived(ctx context.Context, deckID int64, archivedAt *time.Time, archivedBy *string) error {
	q := QuerierFromContext(ctx, r.pool)
	if _, err := q.Exec(ctx, `
		UPDATE decks SET archived_at = $1, archived_by = $2 WHERE id = $3
	`, archivedAt, archivedBy, deckID); err != nil {
		return fmt.Errorf("archive deck %d: %w", deckID, err)
	}
	return nil
}
