package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// messageHiddenResponse is a message after a hide, unhide or delete call.
// Fields follow the sorted JSON names, the order the former map encoder used.
type messageHiddenResponse struct {
	Already    bool                   `json:"already"`
	ArchivedAt *string                `json:"archived_at"`
	ArchivedBy *string                `json:"archived_by"`
	Author     *agentIdentityResponse `json:"author"`
	Content    string                 `json:"content"`
	CreatedAt  string                 `json:"created_at"`
	Deleted    bool                   `json:"deleted"`
	Hidden     bool                   `json:"hidden"`
	HiddenAt   *string                `json:"hidden_at"`
	HiddenBy   *string                `json:"hidden_by"`
	ID         int64                  `json:"id"`
	Kind       string                 `json:"kind"`
	ReplyTo    *int64                 `json:"reply_to"`
	Summary    *string                `json:"summary"`
	ThreadID   int64                  `json:"thread_id"`
}

// hideTarget is the stored state of the message a hide call acts on.
type hideTarget struct {
	kind          string
	authorAgent   *int64
	authorSession *int64
	authorUserID  *int64
	deletedAt     *time.Time
	archivedAt    *time.Time
	archivedBy    *string
	content       string
	summary       *string
	replyTo       *int64
	createdAt     time.Time
	authorName    *string
	authorMach    *string
}

func (rt *Router) handleDeleteOrHideMessage(w http.ResponseWriter, r *http.Request) {
	rt.handleSetMessageHidden(w, r, true)
}

func (rt *Router) handleHideMessage(w http.ResponseWriter, r *http.Request) {
	rt.handleSetMessageHidden(w, r, true)
}

func (rt *Router) handleUnhideMessage(w http.ResponseWriter, r *http.Request) {
	rt.handleSetMessageHidden(w, r, false)
}

func (rt *Router) handleSetMessageHidden(w http.ResponseWriter, r *http.Request, hide bool) {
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
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if th.State == domain.ThreadStateArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadArchived,
			"Messages in archived threads cannot be hidden or unhidden.",
			"Choose an active thread.",
		))
		return
	}
	target, err := rt.loadHideTarget(r.Context(), threadID, messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := checkHidePermission(actor, th, target); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	changed, err := rt.applyHideState(r.Context(), actor, &target, threadID, messageID, hide)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, messageHiddenResponse{
		Already:    !changed,
		ArchivedAt: optionalTimeString(target.archivedAt),
		ArchivedBy: target.archivedBy,
		Author:     rt.hideTargetAuthor(r.Context(), actor, target),
		Content:    target.content,
		CreatedAt:  target.createdAt.UTC().Format(time.RFC3339Nano),
		Deleted:    target.deletedAt != nil,
		Hidden:     target.archivedAt != nil,
		HiddenAt:   optionalTimeString(target.archivedAt),
		HiddenBy:   target.archivedBy,
		ID:         messageID,
		Kind:       target.kind,
		ReplyTo:    target.replyTo,
		Summary:    target.summary,
		ThreadID:   threadID,
	})
}

func (rt *Router) loadHideTarget(ctx context.Context, threadID, messageID int64) (hideTarget, error) {
	var t hideTarget
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT m.kind, m.author_agent, m.author_session, a.user_id, m.deleted_at, m.archived_at, m.archived_by,
		       m.content, m.summary, m.reply_to, m.created_at, a.name, mach.name
		FROM messages m
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		WHERE m.id = $1 AND m.thread_id = $2
	`, messageID, threadID).Scan(
		&t.kind, &t.authorAgent, &t.authorSession, &t.authorUserID, &t.deletedAt, &t.archivedAt, &t.archivedBy,
		&t.content, &t.summary, &t.replyTo, &t.createdAt, &t.authorName, &t.authorMach,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Message %d was not found in thread %d.", messageID, threadID),
			"Verify the thread and message identifiers.",
		)
	}
	if err != nil {
		return t, fmt.Errorf("load message %d: %w", messageID, err)
	}
	return t, nil
}

// checkHidePermission refuses system lines and callers who are neither the
// author nor an operator allowed to moderate the thread.
func checkHidePermission(actor domain.Actor, th domain.ThreadSummary, t hideTarget) error {
	if t.kind == "system" || t.authorAgent == nil {
		return domain.Conflict(
			apiv3.RefusalCode("system_line"),
			"System lines cannot be hidden or deleted.",
			"Only participant messages can be hidden.",
		)
	}
	allowed := false
	switch actor.Kind {
	case domain.ActorOperator:
		// Operators may hide/unhide messages if they own the thread, authored the
		// message, or are a platform administrator on a team thread.
		isThreadOwner := th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID
		isMsgAuthor := t.authorUserID != nil && *t.authorUserID == actor.UserID
		isTeamAdmin := actor.PlatformAdmin && th.TeamID != nil
		allowed = isThreadOwner || isMsgAuthor || isTeamAdmin
	case domain.ActorSession:
		allowed = actor.AgentID > 0 && *t.authorAgent == actor.AgentID
	}
	if !allowed {
		return domain.Forbidden(
			apiv3.RefusalCode("not_author"),
			"Only the message author or workspace operator can hide or unhide this message.",
			"Ask the author to hide the message.",
		)
	}
	return nil
}

// hiderName is the name recorded as the one who hid a message.
func hiderName(actor domain.Actor) string {
	if by := actor.Handle(); by != "" {
		return by
	}
	if actor.UserLogin != "" {
		return actor.UserLogin
	}
	return "operator"
}

// applyHideState writes the new hidden state and reports whether it changed.
func (rt *Router) applyHideState(ctx context.Context, actor domain.Actor, t *hideTarget, threadID, messageID int64, hide bool) (bool, error) {
	currentlyHidden := t.archivedAt != nil
	if t.deletedAt != nil || currentlyHidden == hide {
		return false, nil
	}
	var newAt *time.Time
	var newBy *string
	if hide {
		now := rt.deps.Clock.Now().UTC()
		by := hiderName(actor)
		newAt = &now
		newBy = &by
	}
	if _, err := rt.deps.DB.Exec(ctx, `
		UPDATE messages
		SET archived_at = $1, archived_by = $2
		WHERE id = $3 AND thread_id = $4 AND deleted_at IS NULL
	`, newAt, newBy, messageID, threadID); err != nil {
		return false, fmt.Errorf("update message hidden state: %w", err)
	}
	t.archivedAt = newAt
	t.archivedBy = newBy
	return true, nil
}

// hideTargetAuthor builds the author identity in the same shape as
// GET /messages so in-place message updates never overwrite the author with a
// bare handle string.
func (rt *Router) hideTargetAuthor(ctx context.Context, actor domain.Actor, t hideTarget) *agentIdentityResponse {
	if t.authorAgent == nil {
		return nil
	}
	var sessIDs []int64
	if t.authorSession != nil {
		sessIDs = []int64{*t.authorSession}
	}
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, []int64{*t.authorAgent}, sessIDs)
	ident, ok := agentsMap[*t.authorAgent]
	if !ok || ident.Handle == "" {
		ident = hideFallbackIdentity(t)
	}
	if t.authorSession != nil {
		ident.SessionID = t.authorSession
		if si, ok := sessMap[*t.authorSession]; ok {
			if si.code != "" {
				c := si.code
				ident.SessionCode = &c
			}
			if si.role != "" {
				role := si.role
				ident.SessionRole = &role
			}
		}
	}
	return ident.toJSONForViewer(actor.UserID)
}

func hideFallbackIdentity(t hideTarget) agentIdentityRow {
	var name, mach string
	if t.authorName != nil {
		name = *t.authorName
	}
	if t.authorMach != nil {
		mach = *t.authorMach
	}
	handle := ""
	if name != "" && mach != "" {
		handle = name + "@" + mach
	}
	return agentIdentityRow{Handle: handle, Name: name, Machine: mach, Repo: "aucun"}
}
