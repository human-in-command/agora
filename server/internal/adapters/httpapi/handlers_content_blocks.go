package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleListBlockVersions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	// Verify thread readability via ListDecks/GetDeck-equivalent check.
	if _, err := rt.deps.Content.ListDecks(r.Context(), actor, threadID, true, 1); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"block":    nil,
			"versions": []any{},
			"items":    []any{},
			"total":    0,
		})
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		if isNoRows(err) || errors.Is(err, domain.ErrNotFound) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID and thread ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block %d: %w", blockID, err))
		return
	}
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT
			bv.version, bv.operation, bv.content, bv.attachment_id, bv.caption,
			bv.position, bv.archived, bv.status, bv.proposal_id, bv.at,
			a.id, a.name, m.name, a.agent_type, a.repo,
			bv.by_session, s.code, s.role
		FROM block_versions bv
		JOIN agents a ON a.id = bv.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = bv.by_session
		WHERE bv.block_id = $1
		ORDER BY bv.version DESC
	`, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list block versions %d: %w", blockID, err))
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var (
			version     int
			operation   string
			content     *string
			attID       *int64
			caption     *string
			position    int
			archived    bool
			status      *string
			proposalID  *int64
			at          time.Time
			author      domain.ActorIdentity
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&version, &operation, &content, &attID, &caption,
			&position, &archived, &status, &proposalID, &at,
			&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo,
			&author.SessionID, &sessionCode, &sessionRole,
		); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan block version: %w", err))
			return
		}
		if sessionCode != nil {
			author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			author.SessionRole = *sessionRole
		}
		items = append(items, map[string]any{
			"version":    version,
			"operation":  operation,
			"content":    content,
			"attachment": attID,
			"piece_id":   attID,
			"caption":    caption,
			"position":   position,
			"archived":   archived,
			"status":     status,
			"proposal":   proposalID,
			"by":         actorIdentityToJSON(author),
			"at":         at.UTC().Format(time.RFC3339Nano),
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate block versions: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"block":    blk,
		"versions": items,
		"items":    items,
		"total":    len(items),
	})
}

func (rt *Router) handleAddBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Type       string            `json:"type"`
		Content    string            `json:"content"`
		Attachment *int64            `json:"attachment"`
		Caption    string            `json:"caption"`
		Choices    []json.RawMessage `json:"choices"`
		Beside     bool              `json:"beside"`
		Panel      *int64            `json:"panel"` // the block that opens the panel this one joins
		After      *int64            `json:"after"`
		Confirm    bool              `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	choices, err := decodeDeckChoices(body.Choices)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.deps.Content.AddBlock(r.Context(), actor, threadID, deckID, app.AddBlockInput{
		Type:         body.Type,
		Content:      body.Content,
		AttachmentID: body.Attachment,
		Caption:      body.Caption,
		Choices:      choices,
		Beside:       body.Beside,
		Panel:        body.Panel,
		After:        body.After,
		Confirm:      body.Confirm,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blocks := []blockResponse{blockToJSON(blk)}
	rt.enrichBlocksWithPreviousVerdicts(r.Context(), blocks)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":          blk.ID,
		"document_id": blk.DeckID,
		"type":        blk.Type,
		"position":    blk.Position,
		"round":       blk.Round,
		"version":     blk.Version,
		"block":       blocks[0],
	})
}

func (rt *Router) handleSetBlockStatus(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Status  *string `json:"status"`
		Version int     `json:"version"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.deps.Content.SetBlockStatus(r.Context(), actor, threadID, blockID, app.SetBlockStatusInput{
		Status:  body.Status,
		Version: body.Version,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	statusLabel := ""
	if blk.Status != nil {
		statusLabel = domain.BlockStatusLabel(*blk.Status, blk.Choices)
	}
	woken := []string{}
	if !rt.isHumanReviewingHumanDeck(r.Context(), actor, threadID, blockID) {
		woken = rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockStatus(who, bid, statusLabel, threadID, subject)
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"block": blockToJSON(blk),
		"woken": woken,
	})
}

func (rt *Router) loadBlockJSON(ctx context.Context, actor domain.Actor, threadID, blockID int64) (blockResponse, error) {
	var (
		b         domain.Block
		ownerName string
		updName   string
		attID     *int64
		attName   *string
		attType   *string
		attSize   *int64
		attDelAt  *time.Time
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT b.id, b.deck_id, b.thread_id, b.position, b.round, b.type, b.content, b.attachment_id,
		       b.caption, b.status, b.version, b.created_by, b.created_session, b.created_at,
		       b.owner_agent, b.updated_by, b.updated_session, b.updated_at, b.archived_at,
		       COALESCE(ao.name, ''), COALESCE(au.name, ''),
		       att.id, att.name, att.content_type, att.size_bytes, att.archived_at
		FROM blocks b
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		LEFT JOIN agents ao ON ao.id = b.owner_agent
		LEFT JOIN agents au ON au.id = b.updated_by
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.id = $1
	`, blockID, threadID).Scan(
		&b.ID, &b.DeckID, &b.ThreadID, &b.Position, &b.Round, &b.Type, &b.Content, &b.AttachmentID,
		&b.Caption, &b.Status, &b.Version, &b.CreatedBy, &b.CreatedSession, &b.CreatedAt,
		&b.OwnerAgent, &b.UpdatedBy, &b.UpdatedSession, &b.UpdatedAt, &b.ArchivedAt,
		&ownerName, &updName,
		&attID, &attName, &attType, &attSize, &attDelAt,
	)
	if err != nil {
		if isNoRows(err) {
			return blockResponse{}, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return blockResponse{}, fmt.Errorf("load block %d: %w", blockID, err)
	}
	b.Owner = domain.ActorIdentity{AgentID: b.OwnerAgent, Name: ownerName}
	b.UpdatedByActor = domain.ActorIdentity{AgentID: b.UpdatedBy, Name: updName}
	if attID != nil {
		b.Attachment = &domain.BlockAttachment{
			ID:          *attID,
			Name:        derefStr(attName),
			ContentType: derefStr(attType),
			SizeBytes:   derefInt64(attSize),
			Deleted:     attDelAt != nil,
		}
	}
	if rt.deps.Content != nil {
		detail, derr := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID)
		if derr != nil {
			return blockResponse{}, derr
		}
		b.Author = detail.Author
		b.Choices = detail.Choices
		b.Beside = detail.Beside
		b.PanelID = detail.PanelID
		b.HasContents = detail.HasContents
		b.SectionID = detail.SectionID
		b.Remarks = detail.Remarks
		b.OpenProposals = detail.OpenProposals
	}
	blocks := []blockResponse{blockToJSON(b)}
	rt.enrichBlocksWithPreviousVerdicts(ctx, blocks)
	return blocks[0], nil
}
