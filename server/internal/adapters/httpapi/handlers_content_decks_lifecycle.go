package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleArchiveDeck(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Done       bool `json:"done"`
		LegacyDone bool `json:"fini"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	done := body.Done || body.LegacyDone

	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	effectiveMode, myRemarks, err := rt.deckArchivePrecheck(r.Context(), actor, threadID, deck, actorAgentID, done)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	msgIDPtr, err := rt.applyDeckArchive(r.Context(), deckArchiveParams{
		Actor:         actor,
		Thread:        th,
		Deck:          deck,
		ThreadID:      threadID,
		DeckID:        deckID,
		ActorAgentID:  actorAgentID,
		WhoName:       whoName,
		MyRemarks:     myRemarks,
		EffectiveMode: effectiveMode,
		Done:          done,
		Now:           now,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if msgIDPtr != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *msgIDPtr, domain.MessageKindSystem)
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	woken := []string{}
	if done && actor.Kind == domain.ActorOperator {
		if names, werr := rt.deps.Content.WarnDeckEnd(r.Context(), actor, threadID, deckID); werr == nil {
			woken = append(woken, names...)
		}
		rt.wakeHibernatedThread(r.Context(), threadID)
	}
	WriteJSON(w, http.StatusOK, deckLifecycleResponse{deckResponse: out, Woken: woken})
}

func (rt *Router) handleRestoreDeck(w http.ResponseWriter, r *http.Request) {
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
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if ref := domain.CanArchiveDeckInThread(deck.IsOrigin, deck.OriginThreadID); ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin restore deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if _, err := tx.Exec(r.Context(), `
		UPDATE decks SET archived_at = NULL, archived_by = NULL WHERE id = $1
	`, deckID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("restore deck %d: %w", deckID, err))
		return
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deckID,
		"fil":         threadID,
		"travail":     true,
		"archive_doc": "restaurer",
	}
	mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, fmt.Sprintf("%s restored %q", whoName, deck.Title), eventData, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit restore deck tx: %w", err))
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, mid, domain.MessageKindSystem)

	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deckToJSON(updated, true))
}

func (rt *Router) handlePinDeck(w http.ResponseWriter, r *http.Request) {
	rt.handleDeckPinToggle(w, r, true)
}

func (rt *Router) handleUnpinDeck(w http.ResponseWriter, r *http.Request) {
	rt.handleDeckPinToggle(w, r, false)
}

func (rt *Router) handleDeckPinToggle(w http.ResponseWriter, r *http.Request, pin bool) {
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
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin pin deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var pinAt *time.Time
	var pinBy *string
	epingleVal := "desepingler"
	msgText := fmt.Sprintf("%s unpinned %q", whoName, deck.Title)
	if pin {
		pinAt = &now
		pinBy = &whoName
		epingleVal = "epingler"
		msgText = fmt.Sprintf("%s pinned %q", whoName, deck.Title)
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4
	`, pinAt, pinBy, deckID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("toggle pin deck %d in thread %d: %w", deckID, threadID, err))
		return
	}
	if deck.IsOrigin {
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3
		`, pinAt, pinBy, deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("sync origin pin deck %d: %w", deckID, err))
			return
		}
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deckID,
		"fil":         threadID,
		"travail":     true,
		"epingle_doc": epingleVal,
	}
	mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, msgText, eventData, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit pin deck tx: %w", err))
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, mid, domain.MessageKindSystem)

	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deckToJSON(updated, true))
}

func (rt *Router) handleSetDeckAudience(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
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
	var body struct {
		Audience       string `json:"audience"`
		LegacyAudience string `json:"destinataire"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aud := strings.ToLower(strings.TrimSpace(body.Audience))
	if aud == "" {
		aud = strings.ToLower(strings.TrimSpace(body.LegacyAudience))
	}
	switch aud {
	case "human":
		aud = "human"
	case "agents":
		aud = "agents"
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid audience value.", "Use 'human' or 'agents'."))
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if deck.Nature == "decide" && aud == "agents" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A review deck to decide always targets the human.", "Keep audience as 'human'."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE decks SET audience = $1 WHERE id = $2
	`, aud, deck.ID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck audience: %w", err))
		return
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	woken := []string{}
	if deck.Audience != aud {
		toAgents := aud == "agents"
		title := deck.Title
		if name, werr := rt.deps.Content.WarnAgent(r.Context(), actor, threadID, deck.OwnerAgent, deck.CreatedSession, func(who, subject string) string {
			return domain.LineDeckReclassified(who, title, toAgents, deckID, threadID, subject)
		}); werr == nil && name != "" {
			woken = append(woken, name)
		}
	}
	WriteJSON(w, http.StatusOK, deckLifecycleResponse{deckResponse: out, Woken: woken})
}

// deckArchiveParams carries everything the archive gesture records: the actor, the
// deck, and the remarks a human leaves when closing a review.
type deckArchiveParams struct {
	Actor         domain.Actor
	Thread        domain.ThreadSummary
	Deck          domain.Deck
	ThreadID      int64
	DeckID        int64
	ActorAgentID  int64
	WhoName       string
	MyRemarks     []domain.BlockRemark
	EffectiveMode string
	Done          bool
	Now           time.Time
}

// applyDeckArchive records the archive in one transaction: the whole review exit
// when a human closes the deck, the archive markers and their system message
// otherwise. It returns the message id to publish, if any.
func (rt *Router) applyDeckArchive(ctx context.Context, p deckArchiveParams) (*int64, error) {
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin archive deck tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var msgIDPtr *int64
	if p.Done && p.Actor.Kind == domain.ActorOperator {
		msgID, _, exitErr := rt.finalizeDeckReviewExitInTx(
			ctx, tx, p.Actor, p.Thread, p.Deck, p.ActorAgentID, p.WhoName, p.MyRemarks, p.EffectiveMode, p.Now,
		)
		if exitErr != nil {
			return nil, exitErr
		}
		msgIDPtr = msgID
	} else {
		if err := rt.deps.Content.CanEditDeck(ctx, p.Actor, p.Deck.OwnerAgent); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET archived_at = $1, archived_by = $2 WHERE id = $3
		`, p.Now, p.WhoName, p.DeckID); err != nil {
			return nil, fmt.Errorf("archive deck %d: %w", p.DeckID, err)
		}
		eventData := map[string]any{
			"par":         "humain",
			"qui":         p.WhoName,
			"titre":       p.Deck.Title,
			"document":    p.DeckID,
			"fil":         p.ThreadID,
			"travail":     true,
			"archive_doc": "archiver",
		}
		mid, err := rt.insertDeckSystemMessage(ctx, tx, p.Thread, p.ActorAgentID, fmt.Sprintf("%s archived %q", p.WhoName, p.Deck.Title), eventData, p.Now)
		if err != nil {
			return nil, err
		}
		msgIDPtr = &mid
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit archive deck tx: %w", err)
	}
	return msgIDPtr, nil
}

// deckArchivePrecheck applies the domain refusals of the archive gesture and loads
// the open human remarks a review exit must carry.
func (rt *Router) deckArchivePrecheck(ctx context.Context, actor domain.Actor, threadID int64, deck domain.Deck, actorAgentID int64, done bool) (string, []domain.BlockRemark, error) {
	if done && actor.Kind == domain.ActorOperator {
		if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
			IsOrigin:               deck.IsOrigin,
			AccessMode:             deck.AccessMode,
			OriginHasActiveGateway: deck.OriginHasActiveGateway,
			OriginThreadID:         deck.OriginThreadID,
		}); ref != nil {
			return "", nil, ref
		}
	} else {
		if ref := domain.CanArchiveDeckInThread(deck.IsOrigin, deck.OriginThreadID); ref != nil {
			return "", nil, ref
		}
	}
	if err := rt.deps.Content.CanEditDeck(ctx, actor, deck.OwnerAgent); err != nil {
		return "", nil, err
	}
	effectiveMode := domain.EffectiveDeckAccessMode(deck.IsOrigin, deck.AccessMode, deck.OriginHasActiveGateway)
	if !done || actor.Kind != domain.ActorOperator {
		return effectiveMode, nil, nil
	}
	humanIDs := rt.loadOperatorHumanAgentIDs(ctx, actor.UserID, actorAgentID)
	myRemarks, err := rt.loadOpenHumanDeckRemarks(ctx, deck.ID, threadID, humanIDs, nil)
	if err != nil {
		return "", nil, err
	}
	return effectiveMode, myRemarks, nil
}
