package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// decisionCreatedResponse is a decision just recorded. Fields follow the
// sorted JSON names, the order the former map encoder used.
type decisionCreatedResponse struct {
	Author      string                `json:"author"`
	CreatedAt   string                `json:"created_at"`
	ID          int64                 `json:"id"`
	Kind        string                `json:"kind"`
	MessageID   *int64                `json:"message_id"`
	SaidBy      *decisionHumanSpeaker `json:"said_by"`
	SaidByHuman bool                  `json:"said_by_human"`
	Text        string                `json:"text"`
	ThreadID    int64                 `json:"thread_id"`
}

// decisionHumanSpeaker is the human a decision is attributed to.
type decisionHumanSpeaker struct {
	Handle string `json:"handle"`
	ID     int64  `json:"id"`
	Name   string `json:"name"`
}

// decisionRequest is the body of a decision creation call.
type decisionRequest struct {
	Text        string `json:"text"`
	SaidByHuman bool   `json:"said_by_human"`
	SaidBy      string `json:"said_by"`
	MessageID   *int64 `json:"message_id"`
}

func (rt *Router) handleCreateDecision(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body decisionRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || utf8.RuneCountInString(text) > 500 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Decision text must be between 1 and 500 characters.",
			"Provide a concise decision text.",
			apiv3.FieldProblem{Name: "text", Problem: "must be 1..500 characters"},
		))
		return
	}
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := checkDecisionThreadState(th, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, authorName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawSaidBy := strings.TrimSpace(body.SaidBy)
	saidByHuman := body.SaidByHuman || rawSaidBy != ""
	var speaker *decisionHumanSpeaker
	if saidByHuman {
		speaker, err = rt.resolveDecisionSpeaker(r.Context(), actor, threadID, actorAgentID, actorSessionID, rawSaidBy)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if body.MessageID != nil {
		if err := rt.checkDecisionMessage(r.Context(), actor, threadID, *body.MessageID); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	var saidByAgent *int64
	if speaker != nil {
		saidByAgent = &speaker.ID
	}
	now := rt.deps.Clock.Now().UTC()
	var decID int64
	if err := rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO decisions (
			thread_id, kind, text, said_by_human, author_agent, session_id,
			message_id, said_by_agent, created_at
		)
		VALUES ($1, 'decision', $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, threadID, text, saidByHuman, actorAgentID, actorSessionID, body.MessageID, saidByAgent, now).Scan(&decID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create decision: %w", err))
		return
	}
	WriteJSON(w, http.StatusCreated, decisionCreatedResponse{
		Author:      authorName,
		CreatedAt:   now.Format(time.RFC3339Nano),
		ID:          decID,
		Kind:        "decision",
		MessageID:   body.MessageID,
		SaidBy:      speaker,
		SaidByHuman: saidByHuman,
		Text:        text,
		ThreadID:    threadID,
	})
}

func checkDecisionThreadState(th domain.ThreadSummary, threadID int64) error {
	if th.State == domain.ThreadStateArchived {
		return domain.Conflict(
			apiv3.CodeThreadArchived,
			fmt.Sprintf("Thread %d is archived: it is read only.", threadID),
			fmt.Sprintf("Open a new thread that refers to it (refers_to: %d).", threadID),
		)
	}
	if th.State == domain.ThreadStateClosed {
		return domain.Conflict(
			apiv3.CodeThreadClosed,
			fmt.Sprintf("Thread %d is closed.", threadID),
			"Reopen the thread before recording new decisions.",
		)
	}
	return nil
}

// checkDecisionMessage requires the decision's message to be one of the
// thread the caller can read.
func (rt *Router) checkDecisionMessage(ctx context.Context, actor domain.Actor, threadID, messageID int64) error {
	unreadable := domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Message %d is not a message of thread %d that you can read.", messageID, threadID),
		"Omit `message_id`, or provide a readable message from this thread.",
	)
	if messageID <= 0 {
		return unreadable
	}
	var msgThreadID int64
	err := rt.deps.DB.QueryRow(ctx, `SELECT thread_id FROM messages WHERE id = $1`, messageID).Scan(&msgThreadID)
	if err != nil || msgThreadID != threadID {
		return unreadable
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var readsFrom int64
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COALESCE(MIN(reads_from), 0)
			FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
			  AND (session_id IS NULL OR session_id = $3)
		`, threadID, actor.AgentID, actor.SessionID).Scan(&readsFrom)
		if messageID < readsFrom {
			return unreadable
		}
	}
	return nil
}
