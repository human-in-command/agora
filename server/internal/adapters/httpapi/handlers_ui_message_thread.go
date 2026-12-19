package httpapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// uiMessageThreadResponse is the thread that owns a message.
type uiMessageThreadResponse struct {
	MessageID int64 `json:"message_id"`
	ThreadID  int64 `json:"thread_id"`
}

// uiDeckThreadResponse is the visible thread chosen for a unified document.
type uiDeckThreadResponse struct {
	DeckID   int64 `json:"deck_id"`
	ThreadID int64 `json:"thread_id"`
}

// handleUIMessageThread resolves a message number to its thread, for the clickable
// references of the web UI (`msg 5913`, `[[card:5913]]`). A message in a thread the caller
// cannot see answers exactly like a message that does not exist: no existence leak.
func (rt *Router) handleUIMessageThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	notFound := domain.NotFound(apiv3.CodeNotFound, "Message not found.", "Verify the message ID.")
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var threadID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.thread_id
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		WHERE m.id = $1
		  AND `+userSeesThreadSQL("t", "$2")+`
	`, messageID, actor.UserID).Scan(&threadID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, notFound)
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve message %d thread: %w", messageID, err))
		return
	}
	WriteJSON(w, http.StatusOK, uiMessageThreadResponse{MessageID: messageID, ThreadID: threadID})
}

// deckThreadCandidateOrderSQL orders candidate deck_threads rows by:
// 1) open threads first,
// 2) threads where userParam actively participates as a human,
// 3) the origin thread,
// 4) earliest attachment (with thread_id as deterministic tie-breaker).
func deckThreadCandidateOrderSQL(userParam string) string {
	return `(t.state = 'open') DESC, EXISTS (
		SELECT 1 FROM thread_participants tp
		JOIN agents pa ON pa.id = tp.agent_id
		WHERE tp.thread_id = t.id
		  AND pa.agent_type IN ('human', 'humain')
		  AND pa.user_id = ` + userParam + `
	) DESC, dt.is_origin DESC, dt.attached_at ASC, dt.thread_id ASC`
}

// handleUIDeckThread resolves a unified document (deck) ID to a visible thread,
// for unchecked clickable `[[doc:N]]` / `doc #N` references of the web UI.
// Prefers open threads, then threads where the operator actively participates,
// then the origin thread, then earliest attachment; a deck in invisible threads
// answers identically to a non-existent deck (no existence leak).
func (rt *Router) handleUIDeckThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID, err := parsePositiveID(r.PathValue("deck_id"), "deck_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	notFound := domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var threadID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT dt.thread_id
		FROM deck_threads dt
		JOIN threads t ON t.id = dt.thread_id
		WHERE dt.deck_id = $1
		  AND `+userSeesThreadSQL("t", "$2")+`
		ORDER BY `+deckThreadCandidateOrderSQL("$2")+`
		LIMIT 1
	`, deckID, actor.UserID).Scan(&threadID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, notFound)
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve deck %d thread: %w", deckID, err))
		return
	}
	WriteJSON(w, http.StatusOK, uiDeckThreadResponse{DeckID: deckID, ThreadID: threadID})
}
