package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"github.com/jackc/pgx/v5"
)

// deckFileLineResponse is the thread message that reports the file.
type deckFileLineResponse struct {
	Grouped bool  `json:"grouped"`
	ID      int64 `json:"id"`
}

// deckFileResponse is the answer of a file deposit. Fields follow the sorted JSON
// names, the order the former map encoder used. line is left out when no message
// reported the file.
type deckFileResponse struct {
	Block blockResponse         `json:"block"`
	Line  *deckFileLineResponse `json:"line,omitempty"`
	Round int                   `json:"round"`
}

func deckFileToJSON(block blockResponse, round int, msgID int64, grouped bool) deckFileResponse {
	resp := deckFileResponse{Block: block, Round: round}
	if msgID > 0 {
		resp.Line = &deckFileLineResponse{Grouped: grouped, ID: msgID}
	}
	return resp
}

// loadDeckForFileDeposit loads the thread and the deck a file is deposited in,
// and checks the deck can take it.
func (rt *Router) loadDeckForFileDeposit(ctx context.Context, actor domain.Actor, threadID, deckID int64) (domain.ThreadSummary, domain.Deck, error) {
	th, err := rt.loadThreadForDeckAction(ctx, actor, threadID, true)
	if err != nil {
		return domain.ThreadSummary{}, domain.Deck{}, err
	}
	deck, err := rt.deps.Content.GetDeck(ctx, actor, threadID, deckID, false)
	if err != nil {
		return domain.ThreadSummary{}, domain.Deck{}, err
	}
	if deck.ArchivedAt != nil {
		return domain.ThreadSummary{}, domain.Deck{}, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first.")
	}
	if err := rt.deps.Content.CanEditDeckInThread(ctx, actor, deck); err != nil {
		return domain.ThreadSummary{}, domain.Deck{}, err
	}
	return th, deck, nil
}

func (rt *Router) handleDepositDeckFile(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Database unavailable.", "Retry later."))
		return
	}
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
	th, deck, err := rt.loadDeckForFileDeposit(r.Context(), actor, threadID, deckID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// Settled before the upload: a refused panel leaves no orphan file behind.
	req, err := parseDeckFileRequest(r, deck)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	uploadIn, err := extractAttachmentUpload(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	uploadIn.SkipCarrierMessage = true
	defer uploadIn.Close()
	att, err := rt.deps.Content.UploadAttachment(r.Context(), actor, threadID, uploadIn)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	caption, err := queryDeckFileCaption(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin deck file tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	placed, err := rt.insertDeckFileInTx(r.Context(), tx, deckFileDeposit{
		actor: actor, thread: th, threadID: threadID, deck: deck,
		agentID: actorAgentID, sessionID: actorSessionID, whoName: whoName,
		attachmentID: att.ID, request: req, caption: caption, now: rt.deps.Clock.Now().UTC(),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit deck file tx: %w", err))
		return
	}
	if err := rt.deps.Content.RefreshDeckNature(r.Context(), deck.ID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if placed.msgID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), threadID, placed.msgID, domain.MessageKindSystem)
	}

	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, placed.blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, deckFileToJSON(blkJSON, placed.round, placed.msgID, placed.grouped))
}

// deckFileDeposit is everything the transaction of a file deposit needs.
type deckFileDeposit struct {
	actor        domain.Actor
	thread       domain.ThreadSummary
	threadID     int64
	deck         domain.Deck
	agentID      int64
	sessionID    *int64
	whoName      string
	attachmentID int64
	request      deckFileRequest
	caption      *string
	now          time.Time
}

// deckFilePlaced is where the deposited file landed.
type deckFilePlaced struct {
	blockID int64
	round   int
	msgID   int64
	grouped bool
}

// lockDeckForFile locks the deck attachment and then the deck, checks the actor
// may still edit it, and opens the next round when the deck was reviewed. It
// returns the deck state and round the file joins.
func (rt *Router) lockDeckForFile(ctx context.Context, tx pgx.Tx, actor domain.Actor, deckID, threadID int64) (string, int, error) {
	var (
		deckState        string
		deckRound        int
		lockedOriginID   int64
		lockedIsOrigin   bool
		lockedAccessMode string
		lockedOwnerAgent int64
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks).
	if err := tx.QueryRow(ctx, `
		SELECT d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		WHERE dt.deck_id = $1 AND dt.thread_id = $2
		FOR SHARE OF dt
	`, deckID, threadID).Scan(&lockedOriginID, &lockedIsOrigin, &lockedAccessMode, &lockedOwnerAgent); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", 0, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return "", 0, fmt.Errorf("lock deck attachment for file: %w", err)
	}
	if err := rt.checkLockedDeckEditableInThread(ctx, actor, deckID, lockedOriginID, lockedIsOrigin, lockedAccessMode, lockedOwnerAgent); err != nil {
		return "", 0, err
	}
	if err := tx.QueryRow(ctx, `
		SELECT state, round
		FROM decks
		WHERE id = $1
		FOR UPDATE
	`, deckID).Scan(&deckState, &deckRound); err != nil {
		return "", 0, fmt.Errorf("lock deck for file: %w", err)
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	if deckState == "reviewed" {
		deckRound++
		deckState = "draft"
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET round = $1, state = 'draft' WHERE id = $2
		`, deckRound, deckID); err != nil {
			return "", 0, fmt.Errorf("advance deck round for file: %w", err)
		}
	}
	return deckState, deckRound, nil
}

// insertDeckFileInTx places the file in the deck: it locks the deck, shifts the
// blocks below, inserts the attachment block and its first version, and reports
// the addition in the thread unless the deck is still a draft.
func (rt *Router) insertDeckFileInTx(ctx context.Context, tx pgx.Tx, dep deckFileDeposit) (deckFilePlaced, error) {
	deckID := dep.deck.ID
	deckState, deckRound, err := rt.lockDeckForFile(ctx, tx, dep.actor, deckID, dep.threadID)
	if err != nil {
		return deckFilePlaced{}, err
	}
	pos, err := computeInsertPosition(ctx, tx, deckID, dep.request.after)
	if err != nil {
		return deckFilePlaced{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE blocks SET position = position + 1 WHERE deck_id = $1 AND position >= $2
	`, deckID, pos); err != nil {
		return deckFilePlaced{}, fmt.Errorf("shift blocks for file: %w", err)
	}
	originThreadID := dep.deck.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = dep.deck.ThreadID
	}
	status := domain.UndecidedBlockStatus(dep.request.choices)
	var blockID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, attachment_id, caption, status, version,
			created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at, choices, beside, panel_id
		)
		VALUES ($1, $2, $3, $4, 'attachment', $5, $6, $7, 1, $8, $9, $10, $8, $8, $9, $10, $11, $12, $13)
		RETURNING id
	`, deckID, originThreadID, pos, deckRound, dep.attachmentID, dep.caption, status, dep.agentID, dep.sessionID, dep.now, dep.request.storedChoices, dep.request.beside, dep.request.panelID).Scan(&blockID); err != nil {
		return deckFilePlaced{}, fmt.Errorf("insert attachment block: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, round, operation, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, 1, $2, 'add', $3, $4, $5, FALSE, $6, $7, $8, $9)
	`, blockID, deckRound, dep.attachmentID, dep.caption, pos, status, dep.agentID, dep.sessionID, dep.now); err != nil {
		return deckFilePlaced{}, fmt.Errorf("insert attachment block version: %w", err)
	}
	placed := deckFilePlaced{blockID: blockID, round: deckRound}
	if deckState != "draft" {
		by := "agent"
		if dep.actor.Kind == domain.ActorOperator {
			by = "humain"
		}
		placed.msgID, placed.grouped, err = rt.upsertDeckFileAdditionMessage(
			ctx, tx, dep.thread, deckID, dep.deck.Title, blockID, dep.agentID, by, dep.whoName, dep.now,
		)
		if err != nil {
			return deckFilePlaced{}, err
		}
	}
	return placed, nil
}
