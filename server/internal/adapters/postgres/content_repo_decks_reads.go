package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/ports"
)

// ContentRepo decks: the human reading state and the aggregates a deck row shows.

func (r *ContentRepo) GetDeckReadState(ctx context.Context, userID, deckID int64) (ports.DeckReadState, bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var state ports.DeckReadState
	err := q.QueryRow(ctx, `
		SELECT opened_at, filed_at, filed_comment
		FROM deck_reads
		WHERE user_id = $1 AND deck_id = $2
	`, userID, deckID).Scan(&state.OpenedAt, &state.FiledAt, &state.Comment)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.DeckReadState{}, false, nil
	}
	if err != nil {
		return ports.DeckReadState{}, false, fmt.Errorf("read deck %d state: %w", deckID, err)
	}
	return state, true, nil
}

func (r *ContentRepo) ListDeckReadStates(ctx context.Context, userID int64, deckIDs []int64) (map[int64]ports.DeckReadState, error) {
	out := make(map[int64]ports.DeckReadState, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT deck_id, opened_at, filed_at, filed_comment
		FROM deck_reads
		WHERE user_id = $1 AND deck_id = ANY($2::bigint[])
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck human states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID int64
			state  ports.DeckReadState
		)
		if err := rows.Scan(&deckID, &state.OpenedAt, &state.FiledAt, &state.Comment); err != nil {
			return nil, fmt.Errorf("scan deck human state: %w", err)
		}
		out[deckID] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck human states: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) RecordDeckVisit(ctx context.Context, userID, deckID, threadID int64, now time.Time) (bool, error) {
	q := QuerierFromContext(ctx, r.pool)
	var exists bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM deck_threads WHERE deck_id = $1 AND thread_id = $2)
	`, deckID, threadID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check deck %d: %w", deckID, err)
	}
	if !exists {
		return false, nil
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at)
		VALUES ($1, $2, $3, $3)
		ON CONFLICT (user_id, deck_id) DO UPDATE
		SET seen_at = EXCLUDED.seen_at,
		    opened_at = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at)
	`, userID, deckID, now); err != nil {
		return true, fmt.Errorf("record deck visit %d: %w", deckID, err)
	}
	return true, nil
}

func (r *ContentRepo) LoadDeckBlockStats(ctx context.Context, deckIDs []int64) (map[int64]ports.DeckBlockStats, error) {
	out := make(map[int64]ports.DeckBlockStats, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			deck_id,
			COUNT(*) FILTER (WHERE panel_id IS NULL),
			COALESCE(MAX(version), 1),
			MAX(updated_at)
		FROM blocks
		WHERE deck_id = ANY($1::bigint[]) AND archived_at IS NULL
		GROUP BY deck_id
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck block stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID int64
			st     ports.DeckBlockStats
		)
		if err := rows.Scan(&deckID, &st.BlockCount, &st.VersionMax, &st.MaxUpdated); err != nil {
			return nil, fmt.Errorf("scan deck block stats: %w", err)
		}
		out[deckID] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck block stats: %w", err)
	}
	return out, nil
}

func (r *ContentRepo) CountDeckRemarks(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(deckIDs))
	if len(deckIDs) == 0 {
		return out, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT deck_id, COUNT(*)
		FROM block_remarks
		WHERE deck_id = ANY($1::bigint[])
		GROUP BY deck_id
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck remark counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID int64
			count  int
		)
		if err := rows.Scan(&deckID, &count); err != nil {
			return nil, fmt.Errorf("scan deck remark count: %w", err)
		}
		out[deckID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck remark counts: %w", err)
	}
	return out, nil
}
