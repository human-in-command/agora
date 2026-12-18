package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// uiPostMessageRequest is the body of a message posted from the interface.
type uiPostMessageRequest struct {
	ThreadID   int64   `json:"thread_id"`
	Content    string  `json:"content"`
	ViewingDoc *int64  `json:"viewing_doc"`
	For        *string `json:"for"`
	ReplyTo    *int64  `json:"reply_to"`
}

// postRecipient is the agent, and possibly the session, a message is for.
type postRecipient struct {
	agent   *int64
	session *int64
}

func (rt *Router) handleUIPostMessage(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body uiPostMessageRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.ThreadID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "thread_id must be a positive integer.", "Provide a valid thread_id."))
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Message content cannot be empty.", "Provide non-empty content."))
		return
	}
	t, err := rt.loadVisibleThread(r.Context(), actor.UserID, body.ThreadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if t.State != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeThreadClosed, "Cannot post to a closed or archived thread.", "Reopen the thread first."))
		return
	}
	humanAgentID, humanHandle, err := rt.ensureHumanAgent(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.checkPostReferences(r.Context(), t.ID, body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var recipient postRecipient
	if body.For != nil && strings.TrimSpace(*body.For) != "" {
		recipient, err = rt.resolvePostRecipient(r.Context(), actor, t, *body.For)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	now := rt.deps.Clock.Now().UTC()
	msgID, err := rt.insertUIMessage(r.Context(), t, humanAgentID, content, body, recipient, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishUIEvent(r.Context(), "message.created", t.ID, uiMessageCreatedEvent{ThreadID: t.ID, MessageID: msgID})
	rt.wakeHibernatedThread(r.Context(), t.ID)
	resp := uiPostMessageResponse{Message: rt.postedMessage(r.Context(), actor, humanHandle, msgID, t.ID, content, body, now)}
	if refs := rt.resolveTextRefs(r.Context(), actor, content); refs != nil {
		resp.Refs = refs
	}
	WriteJSON(w, http.StatusCreated, resp)
}

// checkPostReferences requires the viewed document and the replied message to
// belong to the thread.
func (rt *Router) checkPostReferences(ctx context.Context, threadID int64, body uiPostMessageRequest) error {
	if body.ViewingDoc != nil {
		var exists bool
		_ = rt.deps.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM documents WHERE id = $1 AND thread_id = $2)`, *body.ViewingDoc, threadID).Scan(&exists)
		if !exists {
			return domain.NotFound(apiv3.CodeNotFound, "Referenced document not found in this thread.", "Verify viewing_doc.")
		}
	}
	if body.ReplyTo != nil {
		var exists bool
		_ = rt.deps.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE id = $1 AND thread_id = $2)`, *body.ReplyTo, threadID).Scan(&exists)
		if !exists {
			return domain.NotFound(apiv3.CodeNotFound, "Referenced reply_to message not found in this thread.", "Verify reply_to.")
		}
	}
	return nil
}

func unknownRecipient(ref string) error {
	return domain.NotFound(apiv3.CodeUnknownAgent, fmt.Sprintf("Unknown agent %q.", ref), "Verify the 'for' recipient.")
}

// resolvePostRecipient reads the 'for' address: a public agent reference, a
// team availability ("dispo:<id>") or an agent or session address.
func (rt *Router) resolvePostRecipient(ctx context.Context, actor domain.Actor, t uiThreadMeta, forRef string) (postRecipient, error) {
	rawFor := strings.TrimSpace(forRef)
	if agID, ok := domain.ParsePublicAgentRef(rawFor); ok {
		return rt.threadParticipantRecipient(ctx, rawFor, "resolve 'for' agent ref", `
				SELECT tp.agent_id, tp.session_id
				FROM thread_participants tp
				WHERE tp.thread_id = $1 AND tp.agent_id = $2
				ORDER BY (tp.session_id IS NOT NULL) DESC, tp.id ASC
				LIMIT 1
			`, t.ID, agID)
	}
	if strings.HasPrefix(strings.ToLower(rawFor), "dispo:") && t.TeamID != nil && *t.TeamID > 0 {
		avID, parseErr := strconv.ParseInt(strings.TrimSpace(rawFor[len("dispo:"):]), 10, 64)
		if parseErr != nil || avID <= 0 {
			return postRecipient{}, unknownRecipient(rawFor)
		}
		return rt.threadParticipantRecipient(ctx, rawFor, "resolve 'for' dispo ref", `
				SELECT tp.agent_id, tp.session_id
				FROM availabilities av
				JOIN thread_participants tp ON tp.thread_id = $1 AND tp.agent_id = av.agent_id
				WHERE av.id = $2 AND av.team_id = $3 AND av.revoked_at IS NULL
				ORDER BY (tp.session_id IS NOT NULL) DESC, tp.id ASC
				LIMIT 1
			`, t.ID, avID, *t.TeamID)
	}
	parsed, ref := domain.ParseAgentTarget(rawFor)
	if ref != nil {
		return postRecipient{}, ref
	}
	if parsed.SessionCode != "" {
		return rt.sessionRecipient(ctx, actor, parsed.SessionCode)
	}
	return rt.agentRecipient(ctx, actor, parsed, forRef)
}

// threadParticipantRecipient runs a query that returns the agent and session of
// a participant of the thread.
func (rt *Router) threadParticipantRecipient(ctx context.Context, rawFor, what, query string, args ...any) (postRecipient, error) {
	var (
		agent   int64
		session *int64
	)
	if err := rt.deps.DB.QueryRow(ctx, query, args...).Scan(&agent, &session); err != nil {
		if isNoRows(err) {
			return postRecipient{}, unknownRecipient(rawFor)
		}
		return postRecipient{}, fmt.Errorf("%s: %w", what, err)
	}
	return postRecipient{agent: &agent, session: session}, nil
}

func (rt *Router) sessionRecipient(ctx context.Context, actor domain.Actor, code string) (postRecipient, error) {
	var agID, sessID int64
	err := rt.deps.DB.QueryRow(ctx, `
				SELECT s.agent_id, s.id
				FROM sessions s
				JOIN agents a ON a.id = s.agent_id
				JOIN machines m ON m.id = a.machine_id
				WHERE lower(s.code) = lower($1)
				  AND ($2::boolean OR m.owner_user_id = $3)
				LIMIT 1
			`, code, actor.PlatformAdmin, actor.UserID).Scan(&agID, &sessID)
	if isNoRows(err) {
		return postRecipient{}, domain.NotFound(apiv3.CodeUnknownSession, fmt.Sprintf("Unknown session code %q.", code), "Verify the 'for' recipient.")
	}
	if err != nil {
		return postRecipient{}, fmt.Errorf("resolve 'for' session: %w", err)
	}
	return postRecipient{agent: &agID, session: &sessID}, nil
}

func (rt *Router) agentRecipient(ctx context.Context, actor domain.Actor, target domain.AgentTarget, forRef string) (postRecipient, error) {
	var agID int64
	err := rt.deps.DB.QueryRow(ctx, `
				SELECT a.id
				FROM agents a
				JOIN machines m ON m.id = a.machine_id
				WHERE lower(a.name) = lower($1)
				  AND lower(m.name) = lower($2)
				  AND m.retired_at IS NULL
				  AND ($3::boolean OR m.owner_user_id = $4)
				ORDER BY a.last_seen_at DESC
				LIMIT 1
			`, target.AgentName, target.MachineName, actor.PlatformAdmin, actor.UserID).Scan(&agID)
	if isNoRows(err) {
		return postRecipient{}, unknownRecipient(forRef)
	}
	if err != nil {
		return postRecipient{}, fmt.Errorf("resolve 'for' agent: %w", err)
	}
	return postRecipient{agent: &agID}, nil
}

// insertUIMessage makes the human a participant, stores the message and marks
// the thread active.
func (rt *Router) insertUIMessage(ctx context.Context, t uiThreadMeta, humanAgentID int64, content string, body uiPostMessageRequest, to postRecipient, now time.Time) (int64, error) {
	_, _ = rt.deps.DB.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, reads_from)
		VALUES ($1, $2, NULL, 'member', 0)
		ON CONFLICT (thread_id, agent_id, COALESCE(session_id, 0)) DO NOTHING
	`, t.ID, humanAgentID)
	var msgID int64
	err := rt.deps.DB.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, content, reply_to, viewing_doc, for_agent, for_session, created_at)
		VALUES ($1, $2, $3, 'message', $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, t.ID, t.OwnerUserID, t.TeamID, humanAgentID, content, body.ReplyTo, body.ViewingDoc, to.agent, to.session, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert ui message: %w", err)
	}
	_, _ = rt.deps.DB.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, t.ID)
	return msgID, nil
}

// postedMessage is the message as the interface shows its own post.
func (rt *Router) postedMessage(ctx context.Context, actor domain.Actor, humanHandle string, msgID, threadID int64, content string, body uiPostMessageRequest, now time.Time) uiPostedMessage {
	authorLogin := strings.Split(humanHandle, "@")[0]
	authorDisplay := authorLogin
	if actor.UserID > 0 {
		var dn string
		if qErr := rt.deps.DB.QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name, ''), login) FROM users WHERE id = $1`, actor.UserID).Scan(&dn); qErr == nil && strings.TrimSpace(dn) != "" {
			authorDisplay = dn
		}
	}
	return uiPostedMessage{
		ID:       msgID,
		ThreadID: threadID,
		Kind:     "message",
		Author: uiPostedMessageAuthor{
			Handle:      authorLogin + "@agora",
			Name:        authorDisplay,
			DisplayName: authorDisplay,
			Machine:     "interface-" + authorLogin,
			AgentType:   "human",
			Repo:        "aucun",
		},
		Content:    content,
		ReplyTo:    body.ReplyTo,
		ViewingDoc: body.ViewingDoc,
		CreatedAt:  now.Format(time.RFC3339Nano),
	}
}
