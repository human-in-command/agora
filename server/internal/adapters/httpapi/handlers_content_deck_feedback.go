package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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
	var body struct {
		Action           string `json:"action"`
		SinceRemarkID    *int64 `json:"since_remark_id"`
		LegacySinceRemID *int64 `json:"depuis_remarque_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	switch action {
	case "send", "envoyer":
		action = "send"
	case "validate", "valider":
		action = "validate"
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid feedback action.",
			"Use \"send\" or \"validate\".",
			apiv3.FieldProblem{Name: "action", Problem: "must be 'send' or 'validate'"},
		))
		return
	}
	sinceRemID := body.SinceRemarkID
	if sinceRemID == nil {
		sinceRemID = body.LegacySinceRemID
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
		shortSummary, detail := buildFeedbackSummaries(deck, deck.Blocks, myRemarks)
		eventData := map[string]any{
			"par":      "humain",
			"qui":      whoName,
			"titre":    deck.Title,
			"document": deckID,
			"fil":      threadID,
			"travail":  true,
			"retours":  true,
			// the round the feedback closes: the round history dates it there (#136)
			"round": max(deck.Round, 1),
		}
		if shortSummary != "" {
			eventData["resume"] = shortSummary
		}
		if detail != "" {
			eventData["detail"] = detail
		}
		head := fmt.Sprintf("%s sent feedback on %q", whoName, deck.Title)
		if shortSummary != "" {
			head += fmt.Sprintf(" (%s)", shortSummary)
		}
		head += fmt.Sprintf(" — odea deck read %d %d", threadID, deckID)
		content := head
		if detail != "" {
			content = head + "\n" + detail
		}
		// Sending feedback keeps the deck open for the human: the agent revises it in a
		// new round, which shows in place; only "I'm done" files it (#123).
		if err := rt.upsertDeckReadSeen(r.Context(), tx, actor.UserID, deck.ID, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck read on send: %w", err))
			return
		}
		if deck.IsOrigin && effectiveMode != domain.DeckAccessModeRead {
			if _, err := tx.Exec(r.Context(), `
				UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
			`, now, deck.ID, threadID); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck reviewed on send: %w", err))
				return
			}
		}
		mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, humanAgentID, content, eventData, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		msgIDPtr = &mid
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
	// Targeted breadcrumbs for deck review validate/send.
	woken := []string{}
	if rt.deps.Content != nil {
		if action == "validate" {
			if names, werr := rt.deps.Content.WarnDeckEnd(r.Context(), actor, threadID, deckID); werr == nil {
				woken = append(woken, names...)
			}
		} else if msgIDPtr == nil {
			if names, werr := rt.deps.Content.WarnDeckFeedback(r.Context(), actor, threadID, deckID, false); werr == nil {
				woken = append(woken, names...)
			}
		} else if !deck.IsOrigin {
			if names, werr := rt.deps.Content.WarnDeckFeedback(r.Context(), actor, threadID, deckID, true); werr == nil {
				woken = append(woken, names...)
			}
		}
	}
	rt.wakeHibernatedThread(r.Context(), threadID)
	WriteJSON(w, http.StatusOK, deckFeedbackActionToJSON(action, deckID, threadID, msgIDPtr, comment, woken))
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
