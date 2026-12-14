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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":        res.ID,
		"thread_id": res.ThreadID,
		"title":     res.Title,
		"deleted":   true,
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

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":           attID,
		"thread_id":    th.ID,
		"name":         prep.Name,
		"deleted":      true,
		"file_removed": fileRemoved,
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

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":              res.ID,
		"thread_id":       res.ThreadID,
		"kind":            res.Kind,
		"content":         "",
		"summary":         nil,
		"reply_to":        res.ReplyTo,
		"created_at":      res.CreatedAt.UTC().Format(time.RFC3339Nano),
		"deleted":         true,
		"deleted_at":      formatTimePtr(res.DeletedAt),
		"deleted_by":      nullableStringPtr(res.DeletedBy),
		"deleted_reason":  nullableStringPtr(res.DeletedReason),
		"hidden":          res.Hidden,
		"hidden_at":       formatTimePtr(res.HiddenAt),
		"hidden_by":       nullableStringPtr(res.HiddenBy),
		"already_deleted": res.AlreadyDeleted,
	})
}
