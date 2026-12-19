package httpapi

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

func (rt *Router) upsertDeckReadFiled(ctx context.Context, tx pgx.Tx, userID, deckID int64, comment string, signalled bool, now time.Time) error {
	var maxBlk, maxRem, maxVer int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxBlk)
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM block_remarks WHERE deck_id = $1`, deckID).Scan(&maxRem)
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(v.id), 0)
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		WHERE b.deck_id = $1
	`, deckID).Scan(&maxVer)
	var sigAt *time.Time
	if signalled {
		sigAt = &now
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at, filed_at, filed_comment, signalled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $3, $3, $7, $8)
		ON CONFLICT (user_id, deck_id) DO UPDATE
		SET seen_at        = EXCLUDED.seen_at,
		    max_block_id   = GREATEST(deck_reads.max_block_id, EXCLUDED.max_block_id),
		    max_remark_id  = GREATEST(deck_reads.max_remark_id, EXCLUDED.max_remark_id),
		    max_version_id = GREATEST(deck_reads.max_version_id, EXCLUDED.max_version_id),
		    opened_at      = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at),
		    filed_at       = EXCLUDED.filed_at,
		    filed_comment  = EXCLUDED.filed_comment,
		    signalled_at   = EXCLUDED.signalled_at
	`, userID, deckID, now, maxBlk, maxRem, maxVer, comment, sigAt)
	return err
}

// upsertDeckReadSeen records that the human has read the deck up to now without
// filing it: sending feedback keeps the deck open in the human's view, and only
// "I'm done" files it (#123). A deck filed earlier comes back as open.
func (rt *Router) upsertDeckReadSeen(ctx context.Context, tx pgx.Tx, userID, deckID int64, now time.Time) error {
	var maxBlk, maxRem, maxVer int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxBlk)
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM block_remarks WHERE deck_id = $1`, deckID).Scan(&maxRem)
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(v.id), 0)
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		WHERE b.deck_id = $1
	`, deckID).Scan(&maxVer)
	_, err := tx.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at)
		VALUES ($1, $2, $3, $4, $5, $6, $3)
		ON CONFLICT (user_id, deck_id) DO UPDATE
		SET seen_at        = EXCLUDED.seen_at,
		    max_block_id   = GREATEST(deck_reads.max_block_id, EXCLUDED.max_block_id),
		    max_remark_id  = GREATEST(deck_reads.max_remark_id, EXCLUDED.max_remark_id),
		    max_version_id = GREATEST(deck_reads.max_version_id, EXCLUDED.max_version_id),
		    opened_at      = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at),
		    filed_at       = NULL,
		    filed_comment  = NULL,
		    signalled_at   = NULL,
		    dismissed_at   = NULL
	`, userID, deckID, now, maxBlk, maxRem, maxVer)
	return err
}
