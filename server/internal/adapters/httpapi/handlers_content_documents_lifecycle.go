package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleArchiveDocument(w http.ResponseWriter, r *http.Request) {
	rt.handleDocumentArchiveToggle(w, r, true)
}

func (rt *Router) handleRestoreDocument(w http.ResponseWriter, r *http.Request) {
	rt.handleDocumentArchiveToggle(w, r, false)
}

func (rt *Router) handleDocumentArchiveToggle(w http.ResponseWriter, r *http.Request, archive bool) {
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
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.GetDocument(r.Context(), actor, threadID, docID)
	if err != nil {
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin document archive tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var archAt *time.Time
	var archBy *string
	opVal := "restaurer"
	msgText := fmt.Sprintf("%s restored %q", whoName, doc.Title)
	if archive {
		archAt = &now
		archBy = &whoName
		opVal = "archiver"
		msgText = fmt.Sprintf("%s archived %q", whoName, doc.Title)
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE documents SET archived_at = $1, archived_by = $2 WHERE id = $3 AND thread_id = $4
	`, archAt, archBy, docID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("toggle document archive %d: %w", docID, err))
		return
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       doc.Title,
		"document":    docID,
		"fil":         threadID,
		"archive_doc": opVal,
	}
	mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, msgText, eventData, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit document archive tx: %w", err))
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, mid, domain.MessageKindSystem)

	updated, err := rt.deps.Content.GetDocument(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, documentToJSON(updated, true))
}

func (rt *Router) handlePinDocument(w http.ResponseWriter, r *http.Request) {
	rt.handleDocumentPinToggle(w, r, true)
}

func (rt *Router) handleUnpinDocument(w http.ResponseWriter, r *http.Request) {
	rt.handleDocumentPinToggle(w, r, false)
}

func (rt *Router) handleDocumentPinToggle(w http.ResponseWriter, r *http.Request, pin bool) {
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
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.GetDocument(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var pinAt *time.Time
	var pinBy *string
	if pin {
		pinAt = &now
		pinBy = &whoName
	}
	if doc.DeckID != nil {
		_, _ = rt.deps.DB.Exec(r.Context(), `
			UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4
		`, pinAt, pinBy, *doc.DeckID, threadID)
		_, _ = rt.deps.DB.Exec(r.Context(), `
			UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3 AND thread_id = $4
		`, pinAt, pinBy, *doc.DeckID, threadID)
	}
	rt.maskDocumentForViewer(r.Context(), actor.UserID, &doc)
	out := documentToJSON(doc, true)
	out.PinnedAt = optionalTimeString(pinAt)
	out.PinnedBy = pinBy
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) maskDocumentForViewer(ctx context.Context, viewerUserID int64, d *domain.Document) {
	if d == nil {
		return
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, &d.Author)
}

func (rt *Router) maskDocumentsForViewer(ctx context.Context, viewerUserID int64, list []domain.Document) {
	if len(list) == 0 {
		return
	}
	ptrs := make([]*domain.ActorIdentity, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i].Author)
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}
