package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"agora/server/internal/domain"
)

func threadSummaryFromUIMeta(th uiThreadMeta) domain.ThreadSummary {
	return domain.ThreadSummary{
		ID:          th.ID,
		OwnerUserID: th.OwnerUserID,
		TeamID:      th.TeamID,
		Subject:     th.Subject,
		State:       th.State,
	}
}

func (rt *Router) parseUIEraseRequest(w http.ResponseWriter, r *http.Request, idParam string) (domain.Actor, domain.ThreadSummary, int64, string, bool) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	if !rt.ensureUIService(w, r) {
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	targetID, err := parsePositiveID(r.PathValue(idParam), idParam)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	if _, err := rt.deps.UI.ValidateEraseReason(body.Reason); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	th, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return domain.Actor{}, domain.ThreadSummary{}, 0, "", false
	}
	return actor, threadSummaryFromUIMeta(th), targetID, body.Reason, true
}

// --- 1. UI Erase handlers (documents, attachments, messages) ---

type eraseDocumentJSON struct {
	ID       int64  `json:"id"`
	ThreadID int64  `json:"thread_id"`
	Title    string `json:"title"`
	Deleted  bool   `json:"deleted"`
}

type eraseAttachmentJSON struct {
	ID          int64  `json:"id"`
	ThreadID    int64  `json:"thread_id"`
	Name        string `json:"name"`
	Deleted     bool   `json:"deleted"`
	FileRemoved bool   `json:"file_removed"`
}

type eraseMessageJSON struct {
	ID             int64  `json:"id"`
	ThreadID       int64  `json:"thread_id"`
	Kind           string `json:"kind"`
	Content        string `json:"content"`
	Summary        any    `json:"summary"`
	ReplyTo        any    `json:"reply_to"`
	CreatedAt      string `json:"created_at"`
	Deleted        bool   `json:"deleted"`
	DeletedAt      any    `json:"deleted_at"`
	DeletedBy      any    `json:"deleted_by"`
	DeletedReason  any    `json:"deleted_reason"`
	Hidden         bool   `json:"hidden"`
	HiddenAt       any    `json:"hidden_at"`
	HiddenBy       any    `json:"hidden_by"`
	AlreadyDeleted bool   `json:"already_deleted"`
}

func (rt *Router) handleUIEraseDocument(w http.ResponseWriter, r *http.Request) {
	actor, th, docID, rawReason, ok := rt.parseUIEraseRequest(w, r, "document_id")
	if !ok {
		return
	}
	res, err := rt.deps.UI.EraseDocument(r.Context(), actor, th, docID, rawReason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	for _, n := range res.AttachedNotices {
		rt.publishThreadMessageWakeup(r.Context(), n.ThreadID, n.MessageID, domain.MessageKindSystem)
	}
	WriteJSON(w, http.StatusOK, eraseDocumentJSON{
		ID:       res.ID,
		ThreadID: res.ThreadID,
		Title:    res.Title,
		Deleted:  true,
	})
}

func (rt *Router) handleUIEraseAttachment(w http.ResponseWriter, r *http.Request) {
	actor, th, attID, rawReason, ok := rt.parseUIEraseRequest(w, r, "attachment_id")
	if !ok {
		return
	}
	prep, err := rt.deps.UI.PrepareAttachmentErase(r.Context(), actor, th, attID, rawReason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// Remove the stored blob before mutating database state so a storage
	// failure never leaves an orphan blob behind.
	fileRemoved := false
	if prep.ObjectKey != "" && rt.deps.Content != nil {
		if err := rt.deps.Content.DeleteObject(r.Context(), prep.ObjectKey); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete attachment %d object %q: %w", attID, prep.ObjectKey, err))
			return
		}
		fileRemoved = true
	}

	if err := rt.deps.UI.CompleteAttachmentErase(r.Context(), prep); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if prep.SHA256Hex != "" && rt.thumbCache != nil {
		rt.thumbCache.PurgePrefix(prep.SHA256Hex + ":")
	}

	WriteJSON(w, http.StatusOK, eraseAttachmentJSON{
		ID:          attID,
		ThreadID:    th.ID,
		Name:        prep.Name,
		Deleted:     true,
		FileRemoved: fileRemoved,
	})
}

func (rt *Router) handleUIEraseMessage(w http.ResponseWriter, r *http.Request) {
	actor, th, messageID, rawReason, ok := rt.parseUIEraseRequest(w, r, "message_id")
	if !ok {
		return
	}
	res, err := rt.deps.UI.EraseMessage(r.Context(), actor, th, messageID, rawReason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	WriteJSON(w, http.StatusOK, eraseMessageJSON{
		ID:             res.ID,
		ThreadID:       res.ThreadID,
		Kind:           res.Kind,
		Content:        "",
		Summary:        nil,
		ReplyTo:        res.ReplyTo,
		CreatedAt:      res.CreatedAt.UTC().Format(time.RFC3339Nano),
		Deleted:        true,
		DeletedAt:      formatTimePtr(res.DeletedAt),
		DeletedBy:      nullableStringPtr(res.DeletedBy),
		DeletedReason:  nullableStringPtr(res.DeletedReason),
		Hidden:         res.Hidden,
		HiddenAt:       formatTimePtr(res.HiddenAt),
		HiddenBy:       nullableStringPtr(res.HiddenBy),
		AlreadyDeleted: res.AlreadyDeleted,
	})
}
