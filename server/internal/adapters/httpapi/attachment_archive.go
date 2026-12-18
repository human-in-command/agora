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

// attachmentArchiveResponse is an attachment after an archive or restore call.
// Fields follow the sorted JSON names, the order the former map encoder used.
type attachmentArchiveResponse struct {
	Already    bool    `json:"already"`
	Archived   bool    `json:"archived"`
	ArchivedAt *string `json:"archived_at"`
	ArchivedBy *string `json:"archived_by"`
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	ThreadID   int64   `json:"thread_id"`
}

// archiveTarget is the stored state of the attachment an archive call acts on.
type archiveTarget struct {
	name       string
	createdBy  int64
	archivedAt *time.Time
	archivedBy *string
}

func (rt *Router) handleArchiveAttachment(w http.ResponseWriter, r *http.Request) {
	rt.handleAttachmentArchiveToggle(w, r, true)
}

func (rt *Router) handleRestoreAttachment(w http.ResponseWriter, r *http.Request) {
	rt.handleAttachmentArchiveToggle(w, r, false)
}

func (rt *Router) handleAttachmentArchiveToggle(w http.ResponseWriter, r *http.Request, archive bool) {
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
	attID, err := parsePositiveID(r.PathValue("attachment_id"), "attachment_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	target, err := rt.loadArchiveTarget(r.Context(), threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if actor.Kind == domain.ActorSession && target.createdBy != actorAgentID {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.RefusalCode("not_uploader"),
			"Only the uploader or workspace operator can archive or restore this attachment.",
			"Ask the uploader to archive or restore the attachment.",
		))
		return
	}
	already := (target.archivedAt != nil) == archive
	if !already {
		by := whoName
		if by == "" {
			by = actor.Handle()
		}
		if err := rt.writeArchiveState(r.Context(), &target, threadID, attID, archive, by); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	WriteJSON(w, http.StatusOK, attachmentArchiveResponse{
		Already:    already,
		Archived:   target.archivedAt != nil,
		ArchivedAt: optionalTimeString(target.archivedAt),
		ArchivedBy: target.archivedBy,
		ID:         attID,
		Name:       target.name,
		ThreadID:   threadID,
	})
}

func (rt *Router) loadArchiveTarget(ctx context.Context, threadID, attID int64) (archiveTarget, error) {
	var t archiveTarget
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT name, created_by, archived_at, archived_by
		FROM attachments
		WHERE id = $1 AND thread_id = $2
	`, attID, threadID).Scan(&t.name, &t.createdBy, &t.archivedAt, &t.archivedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, domain.NotFound(
			apiv3.CodeAttachmentMissing,
			fmt.Sprintf("Attachment %d was not found in thread %d.", attID, threadID),
			"Verify the attachment identifier.",
		)
	}
	if err != nil {
		return t, fmt.Errorf("load attachment %d: %w", attID, err)
	}
	return t, nil
}

// writeArchiveState stores the new archive state and mirrors it on the target.
func (rt *Router) writeArchiveState(ctx context.Context, t *archiveTarget, threadID, attID int64, archive bool, by string) error {
	var newAt *time.Time
	var newBy *string
	if archive {
		now := rt.deps.Clock.Now().UTC()
		newAt = &now
		newBy = &by
	}
	if _, err := rt.deps.DB.Exec(ctx, `
		UPDATE attachments
		SET archived_at = $1, archived_by = $2
		WHERE id = $3 AND thread_id = $4
	`, newAt, newBy, attID, threadID); err != nil {
		return fmt.Errorf("update attachment %d archive state: %w", attID, err)
	}
	t.archivedAt = newAt
	t.archivedBy = newBy
	return nil
}
