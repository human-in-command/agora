package postgres

// ContentRepo blocks: creation, detail reads, status updates, remarks and
// proposals.

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"time"
)

func (r *ContentRepo) CreateBlock(ctx context.Context, block domain.Block, now time.Time) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	pos := block.Position
	if pos <= 0 {
		err := q.QueryRow(ctx, `SELECT COALESCE(MAX(position), 0) + 1 FROM blocks WHERE deck_id = $1`, block.DeckID).Scan(&pos)
		if err != nil {
			return domain.Block{}, fmt.Errorf("compute next block position: %w", err)
		}
	} else {
		if _, err := q.Exec(ctx, `
			UPDATE blocks
			SET position = position + 1
			WHERE deck_id = $1 AND position >= $2
		`, block.DeckID, pos); err != nil {
			return domain.Block{}, fmt.Errorf("shift blocks for insertion at position %d: %w", pos, err)
		}
	}
	round := block.Round
	if round <= 0 {
		round = 1
	}
	choices, err := domain.EncodeBlockChoices(block.Choices)
	if err != nil {
		return domain.Block{}, fmt.Errorf("encode block choices: %w", err)
	}
	var id int64
	err = q.QueryRow(ctx, `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, content, attachment_id, caption, status,
			version, created_by, created_session, created_at,
			owner_agent, updated_by, updated_session, updated_at, choices, beside, panel_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1, $10, $11, $12, $13, $10, $11, $12, $14, $15, $16)
		RETURNING id
	`, block.DeckID, block.ThreadID, pos, round, block.Type, block.Content, block.AttachmentID, block.Caption, block.Status,
		block.CreatedBy, block.CreatedSession, now, block.OwnerAgent, choices, block.Beside, block.PanelID,
	).Scan(&id)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert block: %w", err)
	}

	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		) VALUES ($1, 1, $2, 'add', $3, $4, $5, $6, FALSE, $7, $8, $9, $10)
	`, id, round, block.Content, block.AttachmentID, block.Caption, pos, block.Status, block.CreatedBy, block.CreatedSession, now)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert initial block version: %w", err)
	}

	return r.GetBlock(ctx, block.ThreadID, id)
}

// GetBlockDetail returns a block hydrated like the deck listing: author, enclosing
// section, remarks and open proposals.
func (r *ContentRepo) GetBlockDetail(ctx context.Context, threadID, blockID int64) (domain.Block, error) {
	b, err := r.GetBlock(ctx, threadID, blockID)
	if err != nil {
		return domain.Block{}, err
	}
	if b.Type != "section" {
		q := QuerierFromContext(ctx, r.pool)
		var secID int64
		err := q.QueryRow(ctx, `
			SELECT id FROM blocks
			WHERE deck_id = $1 AND type = 'section' AND archived_at IS NULL AND position <= $2 AND id <> $3
			ORDER BY position DESC, id DESC
			LIMIT 1
		`, b.DeckID, b.Position, b.ID).Scan(&secID)
		if err == nil {
			b.SectionID = &secID
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, fmt.Errorf("lookup block section: %w", err)
		}
	}
	remarks, err := r.listBlockRemarks(ctx, b.ID)
	if err != nil {
		return domain.Block{}, err
	}
	b.Remarks = remarks
	proposals, err := r.ListBlockProposals(ctx, threadID, b.ID)
	if err != nil {
		return domain.Block{}, err
	}
	for _, p := range proposals {
		if p.State == "open" {
			b.OpenProposals = append(b.OpenProposals, p)
		}
	}
	return b, nil
}

func (r *ContentRepo) GetBlock(ctx context.Context, threadID, blockID int64) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	var (
		b   domain.Block
		c   blockNullableColumns
		own blockChoiceColumns
	)
	err := scanBlockRow(q.QueryRow(ctx, `
		SELECT
			b.id, b.deck_id, b.thread_id, b.position, b.round, b.type,
			b.content, b.attachment_id, b.caption, b.status, b.version,
			b.created_by, b.created_session, b.owner_agent, b.updated_by, b.updated_session,
			b.created_at, b.updated_at, b.archived_at, b.archived_by,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role,
			oa.name, om.name, oa.agent_type, oa.repo,
			ua.name, um.name, ua.agent_type, ua.repo,
			us.code, us.role,
			att.id, att.name, att.content_type, att.size_bytes,
			b.panel_id, EXISTS (SELECT 1 FROM blocks c WHERE c.panel_id = b.id AND c.archived_at IS NULL),
			b.beside, b.choices, dk.nature, dk.choice
		FROM blocks b
		JOIN decks dk ON dk.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = b.created_by
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = b.created_session
		LEFT JOIN agents oa ON oa.id = b.owner_agent
		LEFT JOIN machines om ON om.id = oa.machine_id
		LEFT JOIN agents ua ON ua.id = b.updated_by
		LEFT JOIN machines um ON um.id = ua.machine_id
		LEFT JOIN sessions us ON us.id = b.updated_session
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.id = $2
	`, threadID, blockID), &b, &c, &own)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, domain.ErrNotFound
		}
		return domain.Block{}, fmt.Errorf("get block (%d, %d): %w", threadID, blockID, err)
	}
	b.Choices = own.resolve(b)
	hydrateBlockActors(&b, c)
	return b, nil
}

func (r *ContentRepo) UpdateBlockStatus(
	ctx context.Context,
	threadID, blockID int64,
	status *string,
	expectedVersion int,
	byAgent int64,
	bySession *int64,
	now time.Time,
) (domain.Block, error) {
	q := QuerierFromContext(ctx, r.pool)
	cur, err := r.GetBlock(ctx, threadID, blockID)
	if err != nil {
		return domain.Block{}, err
	}
	if cur.ArchivedAt != nil {
		return domain.Block{}, domain.Conflict(
			apiv3.CodeBlockArchived,
			"Cannot set verdict on an archived block.",
			"Restore the block first.",
		)
	}
	if cur.Type == "section" {
		return domain.Block{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Section blocks do not have a verdict status.",
			"Set verdicts on text or attachment blocks instead.",
			apiv3.FieldProblem{Name: "block_id", Problem: "section blocks do not have a status"},
		)
	}
	if expectedVersion > 0 && cur.Version != expectedVersion {
		return domain.Block{}, domain.Conflict(
			apiv3.CodeStaleVersion,
			fmt.Sprintf("Block version mismatch: expected %d, current is %d.", expectedVersion, cur.Version),
			"Reload the deck and retry with the current block version.",
		)
	}

	var newVersion int
	err = q.QueryRow(ctx, `
		UPDATE blocks
		SET status = $1, version = version + 1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = $5 AND deck_id = $6 AND version = $7
		RETURNING version
	`, status, byAgent, bySession, now, blockID, cur.DeckID, cur.Version).Scan(&newVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Block{}, domain.Conflict(
				apiv3.CodeStaleVersion,
				"Block was modified concurrently.",
				"Reload the deck and retry.",
			)
		}
		return domain.Block{}, fmt.Errorf("update block status %d: %w", blockID, err)
	}

	var deckRound int
	if err := q.QueryRow(ctx, `SELECT round FROM decks WHERE id = $1`, cur.DeckID).Scan(&deckRound); err != nil || deckRound <= 0 {
		deckRound = cur.Round
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	_, err = q.Exec(ctx, `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		) VALUES ($1, $2, $3, 'status', $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, blockID, newVersion, deckRound, cur.Content, cur.AttachmentID, cur.Caption, cur.Position, cur.ArchivedAt != nil, status, byAgent, bySession, now)
	if err != nil {
		return domain.Block{}, fmt.Errorf("insert block status version: %w", err)
	}

	return r.GetBlock(ctx, threadID, blockID)
}

func (r *ContentRepo) CreateBlockRemark(ctx context.Context, remark domain.BlockRemark, now time.Time) (domain.BlockRemark, error) {
	q := QuerierFromContext(ctx, r.pool)
	round := remark.Round
	if round <= 0 {
		round = 1
	}
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO block_remarks (
			block_id, deck_id, thread_id, round, reply_to, body, by_agent, by_session, at, anchor, anchor_version
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id
	`, remark.BlockID, remark.DeckID, remark.ThreadID, round, remark.ReplyTo, remark.Body,
		remark.ByAgent, remark.BySession, now, remark.Anchor, remark.AnchorVersion,
	).Scan(&id)
	if err != nil {
		return domain.BlockRemark{}, fmt.Errorf("insert block remark: %w", err)
	}
	remark.ID = id
	remark.Round = round
	remark.At = now
	return remark, nil
}

func (r *ContentRepo) CreateBlockProposal(ctx context.Context, prop domain.BlockProposal, now time.Time) (domain.BlockProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO block_proposals (
			block_id, deck_id, thread_id, operation, content, caption, reason,
			version_base, state, by_agent, by_session, at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'open', $9, $10, $11)
		RETURNING id
	`, prop.BlockID, prop.DeckID, prop.ThreadID, prop.Operation, prop.Content, prop.Caption, prop.Reason,
		prop.VersionBase, prop.ByAgent, prop.BySession, now,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.BlockProposal{}, domain.Conflict(
				apiv3.CodeAlreadyOpen,
				"You already have an open proposal on this block.",
				"Withdraw or wait for the existing proposal to be decided before opening another.",
			)
		}
		return domain.BlockProposal{}, fmt.Errorf("insert block proposal: %w", err)
	}
	prop.ID = id
	prop.State = "open"
	prop.At = now
	return prop, nil
}

func (r *ContentRepo) ListBlockProposals(ctx context.Context, threadID, blockID int64) ([]domain.BlockProposal, error) {
	q := QuerierFromContext(ctx, r.pool)
	rows, err := q.Query(ctx, `
		SELECT
			bp.id, bp.block_id, bp.deck_id, bp.thread_id, bp.operation,
			bp.content, bp.caption, bp.reason, bp.version_base, bp.state,
			bp.by_agent, bp.by_session, bp.at,
			bp.decided_by, bp.decided_session, bp.decided_at, bp.decision_reason, bp.result_version,
			a.name, m.name, a.agent_type, a.repo,
			s.code, s.role
		FROM block_proposals bp
		JOIN deck_threads dt ON dt.deck_id = bp.deck_id AND dt.thread_id = $1
		JOIN agents a ON a.id = bp.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = bp.by_session
		WHERE bp.block_id = $2
		ORDER BY bp.id ASC
	`, threadID, blockID)
	if err != nil {
		return nil, fmt.Errorf("list block proposals for block %d: %w", blockID, err)
	}
	defer rows.Close()

	var out []domain.BlockProposal
	for rows.Next() {
		var (
			p           domain.BlockProposal
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&p.ID, &p.BlockID, &p.DeckID, &p.ThreadID, &p.Operation,
			&p.Content, &p.Caption, &p.Reason, &p.VersionBase, &p.State,
			&p.ByAgent, &p.BySession, &p.At,
			&p.DecidedBy, &p.DecidedSession, &p.DecidedAt, &p.DecisionReason, &p.ResultVersion,
			&p.Author.Name, &p.Author.Machine, &p.Author.AgentType, &p.Author.Repo,
			&sessionCode, &sessionRole,
		); err != nil {
			return nil, fmt.Errorf("scan block proposal: %w", err)
		}
		p.Author.AgentID = p.ByAgent
		p.Author.SessionID = p.BySession
		if sessionCode != nil {
			p.Author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			p.Author.SessionRole = *sessionRole
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- Gateways ---
