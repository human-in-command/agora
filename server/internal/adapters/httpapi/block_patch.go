package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// blockPatchRequest is the body of a block edit call.
type blockPatchRequest struct {
	Version    int                `json:"version"`
	Content    *string            `json:"content"`
	Caption    *string            `json:"caption"`
	Attachment *int64             `json:"attachment"`
	Choices    *[]json.RawMessage `json:"choices"` // an empty array removes them
	Beside     *bool              `json:"beside"`
}

// onlyPlaces tells that the call changes nothing but the block's place.
func (b blockPatchRequest) onlyPlaces() bool {
	return b.Content == nil && b.Caption == nil && b.Attachment == nil && b.Choices == nil
}

// blockDeckLock is the deck attachment locked for a block edit.
type blockDeckLock struct {
	deckID      int64
	originID    int64
	isOrigin    bool
	accessMode  string
	ownerAgent  int64
	hasActiveGW bool
}

// blockEditRow is the locked block and the deck around it.
type blockEditRow struct {
	deckState     string
	deckRound     int
	deckNature    string
	deckChoiceRaw []byte
	deckAudience  string
	deckArchived  *time.Time
	blockType     string
	version       int
	position      int
	archived      *time.Time
	content       *string
	attachmentID  *int64
	caption       *string
	status        *string
	updatedAt     time.Time
	updatedBy     string
	updatedOn     string
	choicesRaw    []byte
	panelID       *int64
}

// blockFields are the values an edit writes.
type blockFields struct {
	content      *string
	caption      *string
	attachmentID *int64
}

func (rt *Router) handlePatchBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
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
	var body blockPatchRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.onlyPlaces() && body.Beside == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Provide 'content', 'caption', 'attachment', 'choices' or 'beside' to edit a block.",
			"Supply the updated text content, caption, attachment ID, choices or place.",
		))
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.editBlock(r.Context(), actor, threadID, blockID, body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}

// editBlock applies one block edit in a transaction.
func (rt *Router) editBlock(ctx context.Context, actor domain.Actor, threadID, blockID int64, body blockPatchRequest) error {
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(ctx, actor)
	if err != nil {
		return err
	}
	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin edit block tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lock, err := rt.lockBlockDeck(ctx, tx, actor, threadID, blockID)
	if err != nil {
		return err
	}
	row, err := loadBlockEditRow(ctx, tx, blockID)
	if err != nil {
		return err
	}
	if err := checkBlockEditable(row, body); err != nil {
		return err
	}
	if row.panelID != nil {
		if ref := domain.CheckPanelContent(row.blockType, body.Choices != nil, body.Beside != nil, false); ref != nil {
			return ref
		}
	}
	if body.Beside != nil {
		if err := rt.placeBlock(ctx, tx, actor, threadID, lock.deckID, blockID, row.blockType, *body.Beside); err != nil {
			return err
		}
	}
	if body.onlyPlaces() {
		// Only its place changes: neither its version, nor the verdict it received.
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit block place tx: %w", err)
		}
		return nil
	}
	fields, err := editedBlockFields(ctx, tx, row, body, threadID)
	if err != nil {
		return err
	}
	choices, err := editedBlockChoices(&row, body)
	if err != nil {
		return err
	}
	if err := rt.writeBlockEdit(ctx, tx, blockEditWrite{
		row: row, lock: lock, fields: fields, choices: choices, body: body,
		blockID: blockID, agentID: actorAgentID, sessionID: actorSessionID, now: now,
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit block edit tx: %w", err)
	}
	return rt.deps.Content.RefreshDeckNature(ctx, lock.deckID)
}

func blockNotFound() error {
	return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
}

// lockBlockDeck locks the deck attachment first (canonical lock order:
// deck_threads, then decks and blocks) and checks the caller may edit the deck
// from this thread.
func (rt *Router) lockBlockDeck(ctx context.Context, tx contentTx, actor domain.Actor, threadID, blockID int64) (blockDeckLock, error) {
	var l blockDeckLock
	err := tx.QueryRow(ctx, `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&l.deckID, &l.originID, &l.isOrigin, &l.accessMode, &l.ownerAgent)
	if isNoRows(err) {
		return l, blockNotFound()
	}
	if err != nil {
		return l, fmt.Errorf("lock deck attachment for edit: %w", err)
	}
	if !l.isOrigin && rt.deps.Content != nil {
		gw, gwErr := rt.deps.Content.ThreadHasActiveGateway(ctx, l.originID)
		if gwErr != nil {
			return l, gwErr
		}
		l.hasActiveGW = gw
	}
	return l, rt.deps.Content.CanEditDeckInThread(ctx, actor, domain.Deck{
		ID:                     l.deckID,
		ThreadID:               l.originID,
		OriginThreadID:         l.originID,
		IsOrigin:               l.isOrigin,
		AccessMode:             l.accessMode,
		OriginHasActiveGateway: l.hasActiveGW,
		OwnerAgent:             l.ownerAgent,
	})
}

func loadBlockEditRow(ctx context.Context, tx contentTx, blockID int64) (blockEditRow, error) {
	var q blockEditRow
	err := tx.QueryRow(ctx, `
		SELECT d.state, d.round, d.nature,
		       b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status,
		       b.updated_at, COALESCE(ua.name, ''), COALESCE(um.name, ''),
		       d.choice, d.audience, b.choices, b.panel_id
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		LEFT JOIN agents ua ON ua.id = b.updated_by
		LEFT JOIN machines um ON um.id = ua.machine_id
		WHERE b.id = $1
		FOR UPDATE OF b, d
	`, blockID).Scan(
		&q.deckState, &q.deckRound, &q.deckNature,
		&q.blockType, &q.version, &q.position, &q.archived, &q.deckArchived,
		&q.content, &q.attachmentID, &q.caption, &q.status,
		&q.updatedAt, &q.updatedBy, &q.updatedOn,
		&q.deckChoiceRaw, &q.deckAudience, &q.choicesRaw, &q.panelID,
	)
	if isNoRows(err) {
		return q, blockNotFound()
	}
	if err != nil {
		return q, fmt.Errorf("load block for edit: %w", err)
	}
	return q, nil
}

// checkBlockEditable refuses archived decks and blocks, and a stale version.
func checkBlockEditable(row blockEditRow, body blockPatchRequest) error {
	if row.deckArchived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if row.archived != nil {
		return domain.Conflict(apiv3.CodeDocumentArchived, "This block is archived.", "Restore the block before editing it.")
	}
	if body.Version <= 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'version' is required to edit a block.",
			"Provide the current block version to prevent conflicting edits.",
			apiv3.FieldProblem{Name: "version", Problem: "must be a positive integer"},
		)
	}
	if body.Version != row.version {
		currentBy := row.updatedBy
		if row.updatedBy != "" && row.updatedOn != "" {
			currentBy = row.updatedBy + "@" + row.updatedOn
		}
		return domain.Conflict(
			apiv3.CodeStaleVersion,
			"Block version mismatch.",
			"Reload the block and retry with its current version.",
		).WithDetails(map[string]any{
			"current_version": row.version,
			"current_by":      currentBy,
			"current_at":      row.updatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return nil
}

// editedBlockFields validates the attachment, content and caption of an edit
// and returns the values the block takes.
func editedBlockFields(ctx context.Context, tx contentTx, row blockEditRow, body blockPatchRequest, threadID int64) (blockFields, error) {
	f := blockFields{content: row.content, caption: row.caption, attachmentID: row.attachmentID}
	if body.Attachment != nil {
		if err := checkBlockAttachment(ctx, tx, row.blockType, *body.Attachment, threadID); err != nil {
			return f, err
		}
		attID := *body.Attachment
		f.attachmentID = &attID
	}
	if body.Content != nil {
		c, err := validBlockContent(row.blockType, *body.Content)
		if err != nil {
			return f, err
		}
		f.content = &c
	}
	if body.Caption != nil {
		caption, err := validBlockCaption(row.blockType, *body.Caption)
		if err != nil {
			return f, err
		}
		f.caption = caption
	}
	return f, nil
}

func checkBlockAttachment(ctx context.Context, tx contentTx, blockType string, attachmentID, threadID int64) error {
	if blockType == "text" {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Text blocks do not have an attachment; edit 'content' instead.",
			"Provide 'content' for text blocks.",
			apiv3.FieldProblem{Name: "attachment", Problem: "not supported on text blocks"},
		)
	}
	if attachmentID <= 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment ID must be a positive integer.",
			"Provide a valid attachment identifier.",
			apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
		)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM attachments att
			WHERE att.id = $1
			  AND (
				att.thread_id = $2
				OR EXISTS (
					SELECT 1 FROM blocks b2
					JOIN deck_threads dt2 ON dt2.deck_id = b2.deck_id
					WHERE b2.attachment_id = att.id AND dt2.thread_id = $2
				)
			  )
		)
	`, attachmentID, threadID).Scan(&exists); err != nil {
		return fmt.Errorf("check attachment %d: %w", attachmentID, err)
	}
	if !exists {
		return domain.NotFound(
			apiv3.CodeAttachmentMissing,
			"Attachment not found in this thread.",
			"Verify the attachment ID.",
		)
	}
	return nil
}

func validBlockContent(blockType, content string) (string, error) {
	if blockType == "attachment" {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment blocks do not have text content; edit 'caption' instead.",
			"Provide 'caption' for attachment blocks.",
		)
	}
	var (
		c   string
		ref *domain.Refusal
	)
	if blockType == "section" {
		c, ref = domain.ValidateSectionContent(content)
	} else {
		c, ref = domain.ValidateDocumentContent(content)
	}
	if ref != nil {
		return "", ref
	}
	return c, nil
}

// validBlockCaption returns the trimmed caption, nil when it is empty.
func validBlockCaption(blockType, caption string) (*string, error) {
	if blockType == "text" {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Text blocks do not have a caption; edit 'content' instead.",
			"Provide 'content' for text blocks.",
		)
	}
	capStr := strings.TrimSpace(caption)
	if capStr == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(capStr) > domain.BlockCaptionMaxLen {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Caption exceeds 500 characters.",
			"Shorten the caption.",
		)
	}
	return &capStr, nil
}

// editedBlockChoices returns the choices after the edit, and stores the new
// encoded choices on the row when the call replaces them.
func editedBlockChoices(row *blockEditRow, body blockPatchRequest) ([]domain.DeckChoice, error) {
	choices := domain.BlockChoices(row.blockType, row.content, row.choicesRaw, row.deckNature, domain.ParseDeckChoices(row.deckChoiceRaw))
	if body.Choices == nil {
		return choices, nil
	}
	choices, err := checkedBlockChoices(*body.Choices, row.blockType, row.deckAudience)
	if err != nil {
		return nil, err
	}
	if row.choicesRaw, err = domain.EncodeBlockChoices(choices); err != nil {
		return nil, fmt.Errorf("encode block choices: %w", err)
	}
	return choices, nil
}

// blockEditWrite gathers what writeBlockEdit stores.
type blockEditWrite struct {
	row       blockEditRow
	lock      blockDeckLock
	fields    blockFields
	choices   []domain.DeckChoice
	body      blockPatchRequest
	blockID   int64
	agentID   int64
	sessionID *int64
	now       time.Time
}

// nextBlockStatus is the verdict a block holds after an edit: a changed
// question, a reviewed or delivered deck or a resumed choice asks it again.
func nextBlockStatus(row blockEditRow, choices []domain.DeckChoice, replacesChoices bool) *string {
	status := row.status
	if replacesChoices {
		// other choices ask another question: the former verdict stays in block_versions
		status = domain.UndecidedBlockStatus(choices)
	}
	switch {
	case row.deckState == "reviewed":
		return domain.UndecidedBlockStatus(choices)
	case row.deckState == "ready" && domain.IsBlockDecided(row.status):
		// In-place versioning: keep the old verdict in block_versions at the
		// current version and reset the block status to to_review so the
		// reviewer sees the updated version with its previous verdict and diff.
		return domain.UndecidedBlockStatus(choices)
	case row.status != nil && domain.ChoiceResumes(*row.status, choices):
		return domain.UndecidedBlockStatus(choices)
	}
	return status
}

func (rt *Router) writeBlockEdit(ctx context.Context, tx contentTx, w blockEditWrite) error {
	round := w.row.deckRound
	if round <= 0 {
		round = 1
	}
	if w.row.deckState == "reviewed" {
		round++
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET round = $1, state = 'draft' WHERE id = $2
		`, round, w.lock.deckID); err != nil {
			return fmt.Errorf("advance deck round on block edit: %w", err)
		}
	}
	status := nextBlockStatus(w.row, w.choices, w.body.Choices != nil)
	newVer := w.row.version + 1
	if _, err := tx.Exec(ctx, `
		UPDATE blocks
		SET content = $1, attachment_id = $2, caption = $3, version = $4, status = $5,
		    updated_by = $6, updated_session = $7, updated_at = $8, choices = $10
		WHERE id = $9
	`, w.fields.content, w.fields.attachmentID, w.fields.caption, newVer, status, w.agentID, w.sessionID, w.now, w.blockID, w.row.choicesRaw); err != nil {
		return fmt.Errorf("update block %d: %w", w.blockID, err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		)
		VALUES ($1, $2, $3, 'edit', $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, w.blockID, newVer, round, w.fields.content, w.fields.attachmentID, w.fields.caption, w.row.position, w.row.archived != nil, status, w.agentID, w.sessionID, w.now); err != nil {
		return fmt.Errorf("insert block edit version: %w", err)
	}
	// an edited content asks the decision of its panel again, as an edited panel does
	delivered := w.row.deckState == "reviewed" || w.row.deckState == "ready"
	return askPanelAgain(ctx, tx, w.blockID, w.agentID, w.sessionID, w.now,
		func(status string, choices []domain.DeckChoice) bool { return delivered || sentBack(status, choices) })
}

// placeBlock puts a block beside the panel before it, or below it.
func (rt *Router) placeBlock(ctx context.Context, tx contentTx, actor domain.Actor, threadID, deckID, blockID int64, blockType string, beside bool) error {
	if beside {
		if ref := domain.CheckBesideType(blockType); ref != nil {
			return ref
		}
		deck, err := rt.deps.Content.GetDeck(ctx, actor, threadID, deckID, false)
		if err != nil {
			return err
		}
		if ref := domain.CheckBeside(domain.BlocksBefore(deck.Blocks, blockID)); ref != nil {
			return ref
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE blocks SET beside = $1 WHERE id = $2`, beside, blockID); err != nil {
		return fmt.Errorf("place block %d: %w", blockID, err)
	}
	return nil
}
