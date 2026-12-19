package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"github.com/jackc/pgx/v5"
)

// decodeDeckFeedbackRequest reads the feedback body: the action ("send" or
// "validate", their French spellings accepted) and the remark the round starts at.
func decodeDeckFeedbackRequest(w http.ResponseWriter, r *http.Request) (string, *int64, error) {
	var body struct {
		Action           string `json:"action"`
		SinceRemarkID    *int64 `json:"since_remark_id"`
		LegacySinceRemID *int64 `json:"depuis_remarque_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		return "", nil, err
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	switch action {
	case "send", "envoyer":
		action = "send"
	case "validate", "valider":
		action = "validate"
	default:
		return "", nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid feedback action.",
			"Use \"send\" or \"validate\".",
			apiv3.FieldProblem{Name: "action", Problem: "must be 'send' or 'validate'"},
		)
	}
	sinceRemID := body.SinceRemarkID
	if sinceRemID == nil {
		sinceRemID = body.LegacySinceRemID
	}
	return action, sinceRemID, nil
}

func (rt *Router) handleUIDeckFeedback(w http.ResponseWriter, r *http.Request) {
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
	action, sinceRemID, err := decodeDeckFeedbackRequest(w, r)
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
	humanAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	humanIDs := rt.loadOperatorHumanAgentIDs(r.Context(), actor.UserID, humanAgentID)
	myRemarks, rErr := rt.loadOpenHumanDeckRemarks(r.Context(), deck.ID, threadID, humanIDs, sinceRemID)
	if rErr != nil {
		WriteError(w, r, rt.deps.Logger, rErr)
		return
	}
	effectiveMode := domain.EffectiveDeckAccessMode(deck.IsOrigin, deck.AccessMode, deck.OriginHasActiveGateway)

	now := rt.deps.Clock.Now().UTC()
	comment := "read"
	if deck.Nature == "decide" {
		comment = "decided"
	}

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin feedback tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var msgIDPtr *int64
	if action == "send" {
		msgIDPtr, err = rt.sendDeckFeedbackInTx(r.Context(), tx, actor, th, threadID, deck, humanAgentID, whoName, myRemarks, effectiveMode, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	} else {
		// Validate & file: keep open human remarks unresolved so the author sees them,
		// emit the feedback summary when remarks exist (read and decide), and file the deck.
		var exitErr error
		msgIDPtr, comment, exitErr = rt.finalizeDeckReviewExitInTx(
			r.Context(), tx, actor, th, deck, humanAgentID, whoName, myRemarks, effectiveMode, now,
		)
		if exitErr != nil {
			WriteError(w, r, rt.deps.Logger, exitErr)
			return
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit feedback tx: %w", err))
		return
	}

	if msgIDPtr != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *msgIDPtr, domain.MessageKindSystem)
	}
	woken := rt.warnDeckFeedbackReaders(r.Context(), actor, threadID, deck, action, msgIDPtr != nil)
	rt.wakeHibernatedThread(r.Context(), threadID)
	WriteJSON(w, http.StatusOK, deckFeedbackActionToJSON(action, deckID, threadID, msgIDPtr, comment, woken))
}

// deckFeedbackEvent is the event data of the thread message that reports a
// feedback send. Fields follow the sorted JSON names, the order the former map
// encoder used; resume and detail are left out when empty.
type deckFeedbackEvent struct {
	Detail   string `json:"detail,omitempty"`
	Document int64  `json:"document"`
	Fil      int64  `json:"fil"`
	Par      string `json:"par"`
	Qui      string `json:"qui"`
	Resume   string `json:"resume,omitempty"`
	Retours  bool   `json:"retours"`
	// Round is the round the feedback closes: the round history dates it there (#136).
	Round   int    `json:"round"`
	Titre   string `json:"titre"`
	Travail bool   `json:"travail"`
}

// buildDeckFeedbackMessage builds the thread system message of a human sending
// feedback on a deck, with the event data that carries its summary.
func buildDeckFeedbackMessage(threadID int64, deck domain.Deck, whoName string, remarks []domain.BlockRemark) (string, deckFeedbackEvent) {
	shortSummary, detail := buildFeedbackSummaries(deck, deck.Blocks, remarks)
	eventData := deckFeedbackEvent{
		Detail:   detail,
		Document: deck.ID,
		Fil:      threadID,
		Par:      "humain",
		Qui:      whoName,
		Resume:   shortSummary,
		Retours:  true,
		Round:    max(deck.Round, 1),
		Titre:    deck.Title,
		Travail:  true,
	}
	head := fmt.Sprintf("%s sent feedback on %q", whoName, deck.Title)
	if shortSummary != "" {
		head += fmt.Sprintf(" (%s)", shortSummary)
	}
	head += fmt.Sprintf(" — odea deck read %d %d", threadID, deck.ID)
	content := head
	if detail != "" {
		content = head + "\n" + detail
	}
	return content, eventData
}

// sendDeckFeedbackInTx records a feedback send: the deck stays open in the
// human's view, the origin deck is marked reviewed, and the summary is posted in
// the thread. It returns the posted message.
func (rt *Router) sendDeckFeedbackInTx(
	ctx context.Context,
	tx pgx.Tx,
	actor domain.Actor,
	th domain.ThreadSummary,
	threadID int64,
	deck domain.Deck,
	humanAgentID int64,
	whoName string,
	remarks []domain.BlockRemark,
	effectiveMode string,
	now time.Time,
) (*int64, error) {
	content, eventData := buildDeckFeedbackMessage(threadID, deck, whoName, remarks)
	// Sending feedback keeps the deck open for the human: the agent revises it in a
	// new round, which shows in place; only "I'm done" files it (#123).
	if err := rt.upsertDeckReadSeen(ctx, tx, actor.UserID, deck.ID, now); err != nil {
		return nil, fmt.Errorf("mark deck read on send: %w", err)
	}
	if deck.IsOrigin && effectiveMode != domain.DeckAccessModeRead {
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deck.ID, threadID); err != nil {
			return nil, fmt.Errorf("mark deck reviewed on send: %w", err)
		}
	}
	mid, err := rt.insertDeckSystemMessage(ctx, tx, th, humanAgentID, content, eventData, now)
	if err != nil {
		return nil, err
	}
	return &mid, nil
}

// warnDeckFeedbackReaders leaves the targeted breadcrumbs of a deck review
// validate or send, and returns who they woke.
func (rt *Router) warnDeckFeedbackReaders(ctx context.Context, actor domain.Actor, threadID int64, deck domain.Deck, action string, posted bool) []string {
	woken := []string{}
	if rt.deps.Content == nil {
		return woken
	}
	if action == "validate" {
		if names, err := rt.deps.Content.WarnDeckEnd(ctx, actor, threadID, deck.ID); err == nil {
			woken = append(woken, names...)
		}
	} else if !posted {
		if names, err := rt.deps.Content.WarnDeckFeedback(ctx, actor, threadID, deck.ID, false); err == nil {
			woken = append(woken, names...)
		}
	} else if !deck.IsOrigin {
		if names, err := rt.deps.Content.WarnDeckFeedback(ctx, actor, threadID, deck.ID, true); err == nil {
			woken = append(woken, names...)
		}
	}
	return woken
}

// deckFeedbackActionResponse is the answer of a feedback send or validate. Fields
// follow the sorted JSON names, the order the former map encoder used.
// message_id is null when the action posted no thread message.
type deckFeedbackActionResponse struct {
	Action     string   `json:"action"`
	Comment    string   `json:"comment"`
	DocumentID int64    `json:"document_id"`
	MessageID  *int64   `json:"message_id"`
	Resuming   bool     `json:"resuming"`
	State      string   `json:"state"`
	ThreadID   int64    `json:"thread_id"`
	Woken      []string `json:"woken"`
}

func deckFeedbackActionToJSON(action string, deckID, threadID int64, messageID *int64, comment string, woken []string) deckFeedbackActionResponse {
	state := "filed"
	if action == "send" {
		state = "open"
	}
	return deckFeedbackActionResponse{
		Action:     action,
		Comment:    comment,
		DocumentID: deckID,
		MessageID:  messageID,
		Resuming:   action == "send",
		State:      state,
		ThreadID:   threadID,
		Woken:      woken,
	}
}
