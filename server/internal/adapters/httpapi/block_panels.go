package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

// askPanelAgain asks the decision of a panel again once one of its contents changed, when
// `reopens` says the verdict it received no longer holds. The former verdict stays in
// block_versions. Nothing happens for a block that opens its own panel.
func askPanelAgain(ctx context.Context, tx pgx.Tx, contentID, agentID int64, sessionID *int64, now time.Time, reopens func(status string, choices []domain.DeckChoice) bool) error {
	var (
		panelID   int64
		status    *string
		choiceRaw []byte
	)
	err := tx.QueryRow(ctx, `
		SELECT p.id, p.status, p.choices
		FROM blocks c
		JOIN blocks p ON p.id = c.panel_id
		WHERE c.id = $1
		FOR UPDATE OF p
	`, contentID).Scan(&panelID, &status, &choiceRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the panel of block %d: %w", contentID, err)
	}
	choices := domain.ParseDeckChoices(choiceRaw)
	if !domain.IsBlockDecided(status) || !reopens(*status, choices) {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		WITH panel AS (
			UPDATE blocks
			SET status = $2, version = version + 1, updated_by = $3, updated_session = $4, updated_at = $5
			WHERE id = $1
			RETURNING *
		)
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		SELECT panel.id, panel.version, d.round, 'status', panel.content, panel.attachment_id, panel.caption, panel.position, FALSE, panel.status, $3, $4, $5
		FROM panel JOIN decks d ON d.id = panel.deck_id
	`, panelID, domain.UndecidedBlockStatus(choices), agentID, sessionID, now); err != nil {
		return fmt.Errorf("ask the decision of panel %d again: %w", panelID, err)
	}
	return nil
}

// sentBack: a verdict that sent the panel back to its author.
func sentBack(status string, choices []domain.DeckChoice) bool {
	return domain.ChoiceResumes(status, choices)
}

// archivePanelContents archives the contents of a panel along with the block that opens it.
func archivePanelContents(ctx context.Context, tx pgx.Tx, panelID, agentID int64, sessionID *int64, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		WITH content AS (
			UPDATE blocks
			SET archived_at = $4, archived_by = $2, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
			WHERE panel_id = $1 AND archived_at IS NULL
			RETURNING *
		)
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		SELECT c.id, c.version, d.round, 'archive', c.content, c.attachment_id, c.caption, c.position, TRUE, c.status, $2, $3, $4
		FROM content c JOIN decks d ON d.id = c.deck_id
	`, panelID, agentID, sessionID, now); err != nil {
		return fmt.Errorf("archive the contents of panel %d: %w", panelID, err)
	}
	return nil
}

// restorePanelContents restores the contents archived along with the block that opens
// their panel; one archived on its own before stays archived.
func restorePanelContents(ctx context.Context, tx pgx.Tx, panelID, agentID int64, sessionID *int64, archivedAt, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		WITH content AS (
			UPDATE blocks
			SET archived_at = NULL, archived_by = NULL, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
			WHERE panel_id = $1 AND archived_at = $5
			RETURNING *
		)
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		SELECT c.id, c.version, d.round, 'restore', c.content, c.attachment_id, c.caption, c.position, FALSE, c.status, $2, $3, $4
		FROM content c JOIN decks d ON d.id = c.deck_id
	`, panelID, agentID, sessionID, now, archivedAt); err != nil {
		return fmt.Errorf("restore the contents of panel %d: %w", panelID, err)
	}
	return nil
}

// isNoRows reports whether err is the pgx "no rows" sentinel. It lives in this
// file, one of the httpapi files allowed to import pgx, so the block and remark
// files stay free of the driver import.
func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

// contentTx is the transaction the content handlers run in. It is named here so
// the block and remark files can pass it to their helpers without importing pgx.
type contentTx = pgx.Tx
