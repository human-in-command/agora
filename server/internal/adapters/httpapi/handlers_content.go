package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/webp"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

var (
	attachmentTokenSecretOnce sync.Once
	attachmentTokenSecret     []byte
)

func getAttachmentTokenSecret() []byte {
	attachmentTokenSecretOnce.Do(func() {
		attachmentTokenSecret = make([]byte, 32)
		_, _ = rand.Read(attachmentTokenSecret)
	})
	return attachmentTokenSecret
}

func (rt *Router) registerContentRoutes() {
	if rt.deps.Content == nil {
		return
	}

	// Documents
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents", rt.handleDepositDocument)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/documents", rt.handleListDocuments)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/documents/{document_id}", rt.handleGetDocument)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents/{document_id}/version", rt.handleReplaceDocumentVersion)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents/{document_id}/archive", rt.handleArchiveDocument)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents/{document_id}/restore", rt.handleRestoreDocument)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents/{document_id}/pin", rt.handlePinDocument)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/documents/{document_id}/unpin", rt.handleUnpinDocument)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/documents", rt.handleListDocuments)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/documents/{document_id}", rt.handleGetDocument)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/archive", rt.handleArchiveDocument)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/restore", rt.handleRestoreDocument)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/pin", rt.handlePinDocument)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/documents/{document_id}/unpin", rt.handleUnpinDocument)

	// Attachments (S3/MinIO ObjectStore)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/attachments", rt.handleUploadAttachment)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/attachments", rt.handleListAttachments)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/attachments/{attachment_id}", rt.handleDownloadAttachment)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/attachments/{attachment_id}/token", rt.handleAttachmentToken)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/attachments/{attachment_id}/preview", rt.handleAttachmentPreview)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/attachments/{attachment_id}/thumbnail", rt.handleAttachmentThumbnail)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/attachments", rt.handleUploadAttachment)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/attachments", rt.handleListAttachments)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}", rt.handleDownloadAttachment)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/token", rt.handleAttachmentToken)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/preview", rt.handleAttachmentPreview)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/attachments/{attachment_id}/thumbnail", rt.handleAttachmentThumbnail)

	// Review Decks, Blocks, Verdicts, Remarks, Proposals
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks", rt.handleCreateDeck)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/decks", rt.handleListDecks)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/decks/{document_id}", rt.handleGetDeck)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/decks/{document_id}/remarks", rt.handleListDeckRemarks)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/remarks", rt.handleAddDeckRemark)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/blocks", rt.handleAddBlock)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/files", rt.handleDepositDeckFile)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/ready", rt.handleSetDeckReady)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/archive", rt.handleArchiveDeck)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/restore", rt.handleRestoreDeck)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/pin", rt.handlePinDeck)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/unpin", rt.handleUnpinDeck)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/attach", rt.handleAttachDeck)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/decks/{document_id}/detach", rt.handleDetachDeck)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/decks/{document_id}/threads", rt.handleListDeckThreads)
	rt.mux.HandleFunc("PATCH /api/v3/threads/{thread_id}/decks/{document_id}/threads/{target_thread_id}", rt.handleSetDeckAttachmentAccessMode)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/blocks/{block_id}/versions", rt.handleListBlockVersions)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/status", rt.handleSetBlockStatus)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/verdict", rt.handleSetBlockStatus)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/remarks", rt.handleAddBlockRemark)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/proposals", rt.handleCreateBlockProposal)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/blocks/{block_id}/proposals", rt.handleListBlockProposals)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/move", rt.handleMoveBlock)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/archive", rt.handleArchiveBlock)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/blocks/{block_id}/restore", rt.handleRestoreBlock)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/remarks/{remark_id}/resolve", rt.handleResolveRemark)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/remarks/{remark_id}/reopen", rt.handleReopenRemark)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/proposals/{proposal_id}", rt.handleGetProposal)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/proposals/{proposal_id}/accept", rt.handleAcceptProposal)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/proposals/{proposal_id}/reject", rt.handleRejectProposal)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/proposals/{proposal_id}/withdraw", rt.handleWithdrawProposal)

	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/decks", rt.handleListDecks)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/decks/{document_id}", rt.handleGetDeck)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks", rt.handleListDeckRemarks)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks", rt.handleAddDeckRemark)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/feedback", rt.handleUIDeckFeedback)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/sections", rt.handleAddDeckSection)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/files", rt.handleDepositDeckFile)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/ready", rt.handleSetDeckReady)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/archive", rt.handleArchiveDeck)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/restore", rt.handleRestoreDeck)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/pin", rt.handlePinDeck)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/unpin", rt.handleUnpinDeck)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/attach", rt.handleAttachDeck)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/detach", rt.handleDetachDeck)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/decks/{document_id}/threads", rt.handleListDeckThreads)
	rt.mux.HandleFunc("PATCH /api/v3/ui/threads/{thread_id}/decks/{document_id}/threads/{target_thread_id}", rt.handleSetDeckAttachmentAccessMode)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/audience", rt.handleSetDeckAudience)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/blocks/{block_id}/versions", rt.handleListBlockVersions)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/status", rt.handleSetBlockStatus)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/verdict", rt.handleSetBlockStatus)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks", rt.handleAddBlockRemark)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/proposals", rt.handleCreateBlockProposal)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/move", rt.handleMoveBlock)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/archive", rt.handleArchiveBlock)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/blocks/{block_id}/restore", rt.handleRestoreBlock)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/remarks/{remark_id}/resolve", rt.handleResolveRemark)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/remarks/{remark_id}/reopen", rt.handleReopenRemark)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/proposals/{proposal_id}", rt.handleGetProposal)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/accept", rt.handleAcceptProposal)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/proposals/{proposal_id}/reject", rt.handleRejectProposal)

	// Guest Gateways
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/gateways", rt.handleCreateGateway)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/gateways", rt.handleListGateways)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/gateways/{pid}/revoke", rt.handleRevokeGateway)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/gateways/{pid}/extend", rt.handleExtendGateway)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/gateways/{pid}/rearm", rt.handleRearmGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways", rt.handleCreateGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/gateway-proposals/{id}/approve", rt.handleApproveGatewayProposal)
	rt.mux.HandleFunc("POST /api/v3/ui/gateway-proposals/{id}/reject", rt.handleRejectGatewayProposal)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/gateways", rt.handleListGateways)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/revoke", rt.handleRevokeGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/extend", rt.handleExtendGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/rearm", rt.handleRearmGateway)

	rt.mux.HandleFunc("POST /api/v3/gateway/activate", rt.handleActivateGateway)
	rt.mux.HandleFunc("GET /api/v3/gateway/me", rt.handleGetGatewayMe)
	rt.mux.HandleFunc("GET /api/v3/gateway/thread", rt.handleGetGatewayThread)
	rt.mux.HandleFunc("GET /api/v3/gateway/wait", rt.handleWaitGateway)
	rt.mux.HandleFunc("POST /api/v3/gateway/messages", rt.handlePostGatewayMessage)
	rt.mux.HandleFunc("POST /api/v3/gateway/ask", rt.handlePostGatewayAsk)
	rt.mux.HandleFunc("POST /api/v3/gateway/documents", rt.handleDepositGatewayDocument)
	rt.mux.HandleFunc("GET /api/v3/gateway/documents/{doc_id}", rt.handleGetGatewayDocument)

	// Encrypted Secrets (AEAD AES-256-GCM)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/secrets", rt.handleEntrustSecret)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/secrets", rt.handleEntrustSecret)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/secrets/{secret_id}/claim", rt.handleClaimSecret)
	rt.mux.HandleFunc("GET /api/v3/threads/{thread_id}/secrets/{secret_id}", rt.handleClaimSecret)
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/secrets", rt.handleListHumanSecrets)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/secrets/{secret_id}/reveal", rt.handleRevealHumanSecret)
	rt.mux.HandleFunc("DELETE /api/v3/ui/threads/{thread_id}/secrets/{secret_id}", rt.handleDestroyHumanSecret)
}

// --- Documents ---

func (rt *Router) handleDepositDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title    string `json:"title"`
		Content  string `json:"content"`
		Audience string `json:"audience"`
		Display  string `json:"display"`
		Pinned   bool   `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.DepositDocument(r.Context(), actor, threadID, app.DepositDocumentInput{
		Title:    body.Title,
		Content:  body.Content,
		Audience: body.Audience,
		Display:  body.Display,
		Pinned:   body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, 0, domain.MessageKindSystem)
	WriteJSON(w, http.StatusCreated, documentToJSON(doc, true))
}

func (rt *Router) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	docs, err := rt.deps.Content.ListDocuments(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("order")), "recent") {
		for i, j := 0, len(docs)-1; i < j; i, j = i+1, j-1 {
			docs[i], docs[j] = docs[j], docs[i]
		}
	}
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	deckIDs := make([]int64, 0, len(docs))
	for _, d := range docs {
		if d.DeckID != nil && *d.DeckID > 0 {
			deckIDs = append(deckIDs, *d.DeckID)
		}
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDocumentsForViewer(r.Context(), actor.UserID, docs)
	items := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		item := documentToJSON(d, false)
		item["audience_human"] = nullableString(humanName)
		item["remarks"] = 0
		item["human_state"] = map[string]any{
			"human":     nullableString(humanName),
			"state":     "new",
			"comment":   nil,
			"opened_at": nil,
			"filed_at":  nil,
		}
		var preview deckPreview
		if d.DeckID != nil && *d.DeckID > 0 {
			preview = previewsByDeck[*d.DeckID]
		}
		if preview.Excerpt == "" && strings.TrimSpace(d.Content) != "" {
			preview.Excerpt = buildDeckExcerpt(d.Content)
			preview.HasText = true
		}
		applyDeckPreview(item, preview)
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	doc, err := rt.deps.Content.GetDocument(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDocumentForViewer(r.Context(), actor.UserID, &doc)
	out := documentToJSON(doc, true)
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	out["human_state"] = map[string]any{
		"human":     nullableString(humanName),
		"state":     "new",
		"comment":   nil,
		"opened_at": nil,
		"filed_at":  nil,
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, doc.Content); refs != nil {
		out["refs"] = refs
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleReplaceDocumentVersion(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	var body struct {
		Title   *string `json:"title"`
		Content string  `json:"content"`
		Pinned  *bool   `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ReplaceDocumentVersion(r.Context(), actor, threadID, docID, app.ReplaceDocumentInput{
		Title:   body.Title,
		Content: body.Content,
		Pinned:  body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !res.Unchanged {
		var msgID int64
		if res.MessageID != nil {
			msgID = *res.MessageID
		}
		rt.publishThreadMessageWakeup(r.Context(), threadID, msgID, domain.MessageKindSystem)
	}
	payload := documentToJSON(res.Document, true)
	payload["unchanged"] = res.Unchanged
	if res.MessageID != nil {
		payload["line"] = map[string]any{"id": *res.MessageID}
	}
	WriteJSON(w, http.StatusOK, payload)
}

// --- Attachments ---

func clearWriteDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}
}

func (rt *Router) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	in, err := extractAttachmentUpload(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer in.Close()
	att, err := rt.deps.Content.UploadAttachment(r.Context(), actor, threadID, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if att.MessageID != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *att.MessageID, domain.MessageKindMessage)
	}
	resp := map[string]any{
		"attachment": attachmentToJSON(att),
	}
	if att.MessageID != nil {
		msgObj := map[string]any{"id": *att.MessageID}
		if disp := strings.TrimSpace(r.URL.Query().Get("display")); disp != "" {
			msgObj["display"] = disp
		}
		resp["message"] = msgObj
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func parseCarrierFlag(r *http.Request, formOrBody *bool) bool {
	if formOrBody != nil {
		return *formOrBody
	}
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("carrier")))
	switch raw {
	case "false", "0", "no":
		return false
	case "true", "1", "yes":
		return true
	}
	return true
}

func extractAttachmentUpload(w http.ResponseWriter, r *http.Request) (app.UploadAttachmentInput, error) {
	rawCT := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(rawCT)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))

	// 1. Multipart form upload.
	if mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, apiv3.AttachmentMaxBytes+1<<20)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return app.UploadAttachmentInput{}, domain.NewRefusal(
					http.StatusRequestEntityTooLarge,
					apiv3.CodeAttachmentTooLarge,
					"Attachment exceeds the 100 MiB size limit.",
					"Upload a smaller file.",
				)
			}
			return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid multipart upload.", "Provide a valid multipart/form-data file part.").WithCause(err)
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			// Fall back to first available file part.
			if r.MultipartForm != nil {
				for _, list := range r.MultipartForm.File {
					if len(list) > 0 {
						hdr = list[0]
						file, err = hdr.Open()
						break
					}
				}
			}
		}
		if err != nil || file == nil {
			return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeEmptyAttachment, "Missing file part in multipart upload.", "Include a 'file' form field.")
		}
		// The part is streamed to the object store (spooled to disk past 32 MiB by
		// the multipart parser), never read whole into memory.
		size := int64(-1)
		if hdr != nil {
			size = hdr.Size
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" && hdr != nil {
			name = hdr.Filename
		}
		partCT := ""
		if hdr != nil {
			partCT = hdr.Header.Get("Content-Type")
		}
		var formCarrier *bool
		if rawForm := strings.ToLower(strings.TrimSpace(r.FormValue("carrier"))); rawForm != "" {
			switch rawForm {
			case "false", "0", "no":
				v := false
				formCarrier = &v
			case "true", "1", "yes":
				v := true
				formCarrier = &v
			}
		}
		carrier := parseCarrierFlag(r, formCarrier)
		return app.UploadAttachmentInput{
			Name:               name,
			ContentType:        resolveAttachmentContentType(name, partCT, nil),
			Body:               file,
			Size:               size,
			Release:            func() { _ = file.Close() }, // read-only multipart body
			SkipCarrierMessage: !carrier,
		}, nil
	}

	// 2. JSON base64 upload.
	if mediaType == "application/json" {
		var body struct {
			Name          string `json:"name"`
			ContentType   string `json:"content_type"`
			DataBase64    string `json:"data_base64"`
			ContentBase64 string `json:"content_base64"`
			Data          string `json:"data"`
			Carrier       *bool  `json:"carrier"`
		}
		if err := DecodeJSON(w, r, &body, apiv3.AttachmentMaxBytes+1<<20); err != nil {
			return app.UploadAttachmentInput{}, err
		}
		encoded := body.DataBase64
		if encoded == "" {
			encoded = body.ContentBase64
		}
		if encoded == "" {
			encoded = body.Data
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return app.UploadAttachmentInput{}, domain.InvalidInput(apiv3.CodeInvalidField, "Attachment data is not valid base64.", "Encode binary content with standard base64.")
		}
		name := body.Name
		if name == "" {
			name = r.URL.Query().Get("name")
		}
		carrier := parseCarrierFlag(r, body.Carrier)
		return app.UploadAttachmentInput{
			Name:               name,
			ContentType:        resolveAttachmentContentType(name, body.ContentType, raw),
			Data:               raw,
			SkipCarrierMessage: !carrier,
		}, nil
	}

	// 3. Raw binary body upload (used by contract suite): streamed, bounded by the
	// size ceiling; an oversized body surfaces as a 413 from the reader.
	limited := &maxBytesUploadReader{r: http.MaxBytesReader(w, r.Body, apiv3.AttachmentMaxBytes+1)}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = strings.TrimSpace(r.Header.Get("X-Filename"))
	}
	carrier := parseCarrierFlag(r, nil)
	return app.UploadAttachmentInput{
		Name:               name,
		ContentType:        resolveAttachmentContentType(name, rawCT, nil),
		Body:               limited,
		Size:               r.ContentLength,
		SkipCarrierMessage: !carrier,
	}, nil
}

// maxBytesUploadReader converts the http.MaxBytesError of a streamed body into the
// attachment-too-large refusal.
type maxBytesUploadReader struct{ r io.Reader }

func (m *maxBytesUploadReader) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	var maxErr *http.MaxBytesError
	if err != nil && errors.As(err, &maxErr) {
		return n, domain.NewRefusal(
			http.StatusRequestEntityTooLarge,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Upload a smaller file.",
		)
	}
	return n, err
}

func resolveAttachmentContentType(name, rawCT string, data []byte) string {
	if len(data) > 0 {
		return domain.DetectAttachmentContentType(data)
	}
	mt, _, err := mime.ParseMediaType(rawCT)
	if err == nil {
		mt = strings.ToLower(strings.TrimSpace(mt))
	} else {
		mt = strings.ToLower(strings.TrimSpace(rawCT))
	}
	if mt != "" && mt != "application/octet-stream" {
		if _, ok := domain.AllowedAttachmentContentTypes[mt]; ok {
			return mt
		}
		if mt == "image/svg+xml" || mt == "text/html" || mt == "application/xhtml+xml" ||
			mt == "text/xml" || mt == "application/xml" ||
			mt == "text/javascript" || mt == "application/javascript" ||
			strings.HasPrefix(mt, "text/") ||
			strings.Contains(mt, "svg") || strings.Contains(mt, "html") || strings.Contains(mt, "script") {
			return "text/plain"
		}
		return "application/octet-stream"
	}
	if ext := strings.ToLower(path.Ext(strings.TrimSpace(name))); ext != "" {
		switch ext {
		case ".webp":
			return "image/webp"
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".pdf":
			return "application/pdf"
		case ".zip":
			return "application/zip"
		}
	}
	return "application/octet-stream"
}

func (rt *Router) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	list, err := rt.deps.Content.ListAttachments(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("order")), "recent") {
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	attIDs := make([]int64, 0, len(list))
	for _, att := range list {
		attIDs = append(attIDs, att.ID)
	}
	decksByAtt, err := rt.loadAttachmentDecksBulk(r.Context(), attIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, att := range list {
		item := attachmentToJSON(att)
		if info, ok := decksByAtt[att.ID]; ok {
			if info.DeckID > 0 {
				item["deck_id"] = info.DeckID
			}
			if info.DocumentTitle != "" {
				item["document_title"] = info.DocumentTitle
			}
		}
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) attachmentTokenSecret() []byte {
	if rt.deps.Content != nil {
		if derived := rt.deps.Content.AttachmentTokenSecret(); len(derived) > 0 {
			return derived
		}
	}
	return getAttachmentTokenSecret()
}

func (rt *Router) verifyAttachmentToken(rawTok string, threadID, attID int64) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(rawTok))
	if err != nil {
		return false
	}
	parts := strings.Split(string(decoded), ":")
	if len(parts) != 4 {
		return false
	}
	gotTID, err1 := strconv.ParseInt(parts[0], 10, 64)
	gotAID, err2 := strconv.ParseInt(parts[1], 10, 64)
	expUnix, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if gotTID != threadID || gotAID != attID {
		return false
	}
	if rt.deps.Clock.Now().UTC().Unix() > expUnix {
		return false
	}
	payload := fmt.Sprintf("%d:%d:%d", gotTID, gotAID, expUnix)
	mac := hmac.New(sha256.New, rt.attachmentTokenSecret())
	_, _ = mac.Write([]byte(payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(parts[3]), []byte(expectedSig))
}

func (rt *Router) getAttachmentMetadataForRequest(r *http.Request, actor domain.Actor, threadID, attID int64) (domain.Attachment, error) {
	var (
		att domain.Attachment
		err error
	)
	if actor.IsAuthenticated() {
		att, err = rt.deps.Content.GetAttachmentMetadata(r.Context(), actor, threadID, attID)
	} else {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok == "" || !rt.verifyAttachmentToken(tok, threadID, attID) {
			return domain.Attachment{}, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"Attachment download token is missing, invalid, or expired.",
				"Request a fresh download token via /attachments/{id}/token.",
			)
		}
		att, err = rt.deps.Content.GetAttachmentMetadataByToken(r.Context(), threadID, attID)
	}
	if err == nil {
		att.ContentType = resolveAttachmentContentType(att.Name, att.ContentType, nil)
	}
	return att, err
}

func (rt *Router) downloadAttachmentForRequest(r *http.Request, actor domain.Actor, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	var (
		att domain.Attachment
		rc  io.ReadCloser
		err error
	)
	if actor.IsAuthenticated() {
		att, rc, err = rt.deps.Content.DownloadAttachment(r.Context(), actor, threadID, attID)
	} else {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok == "" || !rt.verifyAttachmentToken(tok, threadID, attID) {
			return domain.Attachment{}, nil, domain.Unauthorized(
				apiv3.CodeUnknownToken,
				"Attachment download token is missing, invalid, or expired.",
				"Request a fresh download token via /attachments/{id}/token.",
			)
		}
		att, rc, err = rt.deps.Content.DownloadAttachmentByToken(r.Context(), threadID, attID)
	}
	if err == nil {
		att.ContentType = resolveAttachmentContentType(att.Name, att.ContentType, nil)
	}
	return att, rc, err
}

func sanitizeDispositionFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r >= 32 && r < 127 && r != '"' && r != '\\' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "attachment"
	}
	return b.String()
}

func (rt *Router) handleDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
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
	att, rc, err := rt.downloadAttachmentForRequest(r, actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer func() { _ = rc.Close() }() // read-only object stream

	servedCT, mode := domain.AttachmentDownloadPolicy(att.ContentType)
	w.Header().Set("Content-Type", servedCT)
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", mode, sanitizeDispositionFilename(att.Name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if att.SHA256 != "" {
		w.Header().Set("ETag", fmt.Sprintf("%q", att.SHA256))
	}
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(w, r, att.Name, att.CreatedAt, rs)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(att.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	// Best-effort streaming copy after headers are committed.
	_, _ = io.Copy(w, rc)
}

func (rt *Router) signAttachmentToken(threadID, attID int64, expiresAt time.Time) string {
	payload := fmt.Sprintf("%d:%d:%d", threadID, attID, expiresAt.Unix())
	mac := hmac.New(sha256.New, rt.attachmentTokenSecret())
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + ":" + sig))
}

func (rt *Router) handleAttachmentToken(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	if _, err := rt.deps.Content.GetAttachmentMetadata(r.Context(), actor, threadID, attID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	expiresAt := rt.deps.Clock.Now().UTC().Add(2 * time.Hour)
	tok := rt.signAttachmentToken(threadID, attID, expiresAt)
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"token":        tok,
		"expires_at":   expiresAt.Format(time.RFC3339Nano),
		"expires_in_s": 7200,
	})
}

func (rt *Router) handleAttachmentPreview(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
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
	att, rc, err := rt.downloadAttachmentForRequest(r, actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if strings.HasPrefix(att.ContentType, "image/") {
		headerBytes, _ := io.ReadAll(io.LimitReader(rc, 256*1024))
		width, height, animated, format, ok := probeImageHeader(att.ContentType, headerBytes)
		if !ok {
			WriteJSON(w, http.StatusOK, map[string]any{
				"id":           att.ID,
				"state":        "unavailable",
				"reason":       "decode_failed",
				"kind":         "image",
				"content_type": att.ContentType,
				"size":         att.SizeBytes,
				"name":         att.Name,
			})
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":    att.ID,
			"state": "ready",
			"image": map[string]any{
				"width":    width,
				"height":   height,
				"animated": animated,
			},
			"kind":         "image",
			"format":       format,
			"width":        width,
			"height":       height,
			"animated":     animated,
			"content_type": att.ContentType,
			"size":         att.SizeBytes,
			"name":         att.Name,
		})
		return
	}

	if att.ContentType == "application/zip" {
		if isOfficeArchiveName(att.Name) {
			WriteJSON(w, http.StatusOK, map[string]any{
				"id":    att.ID,
				"state": "ready",
				"zip": map[string]any{
					"office":    true,
					"entries":   0,
					"list":      []any{},
					"truncated": false,
				},
				"kind":         "zip",
				"entries":      []any{},
				"count":        0,
				"content_type": att.ContentType,
				"size":         att.SizeBytes,
				"name":         att.Name,
			})
			return
		}
		if att.SizeBytes > maxZipPreviewArchiveBytes {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "too_large"})
			return
		}
		release, acqErr := acquireMediaDecode(r.Context())
		if acqErr != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "busy"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(rc, maxZipPreviewArchiveBytes+1))
		release()
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "read_failed"})
			return
		}
		if int64(len(raw)) > maxZipPreviewArchiveBytes {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "too_large"})
			return
		}
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "invalid_zip"})
			return
		}
		if reason := zipPreviewRefusal(zr.File); reason != "" {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": reason})
			return
		}
		const maxListed = 200
		entries := make([]map[string]any, 0, min(len(zr.File), maxListed))
		for i, f := range zr.File {
			if i >= maxListed {
				break
			}
			isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
			isEncrypted := (f.Flags & 0x1) != 0
			isSuspect := strings.HasPrefix(f.Name, "/") || strings.Contains(f.Name, "..")
			entries = append(entries, map[string]any{
				"name":            f.Name,
				"size":            f.UncompressedSize64,
				"compressed_size": f.CompressedSize64,
				"is_dir":          isDir,
				"directory":       isDir,
				"encrypted":       isEncrypted,
				"suspect_path":    isSuspect,
			})
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":    att.ID,
			"state": "ready",
			"zip": map[string]any{
				"entries":   len(zr.File),
				"list":      entries,
				"truncated": len(zr.File) > maxListed,
				"office":    false,
			},
			"kind":         "zip",
			"entries":      entries,
			"count":        len(zr.File),
			"content_type": att.ContentType,
			"size":         att.SizeBytes,
			"name":         att.Name,
		})
		return
	}

	if att.ContentType == "application/pdf" {
		meta := probePDFMetadata(r.Context(), rc)
		if meta.Protected {
			WriteJSON(w, http.StatusOK, map[string]any{
				"id":           att.ID,
				"state":        "unavailable",
				"reason":       "pdf_protege",
				"kind":         "pdf",
				"content_type": att.ContentType,
				"size":         att.SizeBytes,
				"name":         att.Name,
			})
			return
		}
		var fmtPt any
		if meta.HasFormat {
			fmtPt = []int{meta.FormatPt[0], meta.FormatPt[1]}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":    att.ID,
			"state": "ready",
			"pdf": map[string]any{
				"pages":     meta.Pages,
				"format_pt": fmtPt,
			},
			"kind":         "pdf",
			"content_type": att.ContentType,
			"size":         att.SizeBytes,
			"name":         att.Name,
		})
		return
	}

	if strings.HasPrefix(att.ContentType, "video/") {
		if vmeta, ok := probeVideoMetadata(r.Context(), rc); ok {
			WriteJSON(w, http.StatusOK, map[string]any{
				"id":    att.ID,
				"state": "ready",
				"video": map[string]any{
					"width":      vmeta.Width,
					"height":     vmeta.Height,
					"duration_s": vmeta.DurationS,
				},
				"kind":         "video",
				"content_type": att.ContentType,
				"size":         att.SizeBytes,
				"name":         att.Name,
			})
			return
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":           att.ID,
		"state":        "unavailable",
		"reason":       "unsupported_type",
		"content_type": att.ContentType,
		"size":         att.SizeBytes,
		"name":         att.Name,
	})
}

const (
	maxPDFPreviewPages  = 200
	maxMediaProbeBytes  = 50 << 20
	mediaToolTimeout    = 15 * time.Second
)

type pdfProbeResult struct {
	Pages     int
	FormatPt  [2]int
	HasFormat bool
	Protected bool
}

func probePDFMetadata(ctx context.Context, rc io.Reader) pdfProbeResult {
	tmpFile, err := os.CreateTemp("", "agora-pdf-*")
	if err != nil {
		raw, _ := io.ReadAll(io.LimitReader(rc, 10<<20))
		return pdfProbeResult{Pages: estimatePDFPages(raw)}
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	written, copyErr := io.Copy(tmpFile, io.LimitReader(rc, maxMediaProbeBytes))
	_ = tmpFile.Close()
	if copyErr != nil || written == 0 {
		return pdfProbeResult{Pages: 1}
	}

	if pdfinfoBin, lookErr := exec.LookPath("pdfinfo"); lookErr == nil {
		tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
		defer cancel()
		cmd := exec.CommandContext(tctx, pdfinfoBin, tmpPath)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		if strings.Contains(stderr.String(), "Incorrect password") {
			return pdfProbeResult{Protected: true}
		}
		if runErr == nil {
			res := parsePDFInfoOutput(stdout.String())
			if res.Pages > 0 {
				return res
			}
		}
	}

	raw, _ := os.ReadFile(tmpPath)
	return pdfProbeResult{Pages: estimatePDFPages(raw)}
}

func parsePDFInfoOutput(output string) pdfProbeResult {
	var res pdfProbeResult
	for _, line := range strings.Split(output, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		words := strings.Fields(val)
		switch strings.TrimSpace(key) {
		case "Pages":
			if len(words) > 0 {
				if n, err := strconv.Atoi(words[0]); err == nil && n > 0 {
					res.Pages = n
				}
			}
		case "Page size":
			if len(words) >= 3 && words[1] == "x" {
				w, errW := strconv.ParseFloat(words[0], 64)
				h, errH := strconv.ParseFloat(words[2], 64)
				if errW == nil && errH == nil && w > 0 && h > 0 {
					res.FormatPt = [2]int{int(math.Round(w)), int(math.Round(h))}
					res.HasFormat = true
				}
			}
		}
	}
	return res
}

type videoProbeResult struct {
	Width     int
	Height    int
	DurationS float64
}

func probeVideoMetadata(ctx context.Context, rc io.Reader) (videoProbeResult, bool) {
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		return videoProbeResult{}, false
	}
	tmpFile, err := os.CreateTemp("", "agora-vid-*")
	if err != nil {
		return videoProbeResult{}, false
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if written, copyErr := io.Copy(tmpFile, io.LimitReader(rc, maxMediaProbeBytes)); copyErr != nil || written == 0 {
		_ = tmpFile.Close()
		return videoProbeResult{}, false
	}
	_ = tmpFile.Close()

	tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, ffprobeBin,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height:format=duration",
		"-of", "json",
		tmpPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return videoProbeResult{}, false
	}
	var parsed struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil || len(parsed.Streams) == 0 {
		return videoProbeResult{}, false
	}
	w, h := parsed.Streams[0].Width, parsed.Streams[0].Height
	if w <= 0 || h <= 0 {
		return videoProbeResult{}, false
	}
	dur, _ := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64)
	if dur < 0 {
		dur = 0
	}
	return videoProbeResult{Width: w, Height: h, DurationS: math.Round(dur*100) / 100}, true
}

func renderPDFThumbnail(ctx context.Context, rc io.Reader, maxSide, page int) (cachedThumbnail, error) {
	pdftoppmBin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return cachedThumbnail{}, nonCacheableThumbError{
			err: domain.NotFound("thumbnail_unavailable", "PDF thumbnail rendering is unavailable on this server.", "Download the PDF directly."),
		}
	}
	tmpDir, err := os.MkdirTemp("", "agora-pdf-thumb-*")
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp dir for pdf thumbnail: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inPath := filepath.Join(tmpDir, "input.pdf")
	inFile, err := os.OpenFile(inPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp pdf: %w", err)
	}
	if _, err := io.Copy(inFile, io.LimitReader(rc, maxMediaProbeBytes)); err != nil {
		_ = inFile.Close()
		return cachedThumbnail{}, fmt.Errorf("write temp pdf: %w", err)
	}
	_ = inFile.Close()

	outPrefix := filepath.Join(tmpDir, "page")
	tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, pdftoppmBin,
		"-jpeg",
		"-singlefile",
		"-scale-to", strconv.Itoa(maxSide),
		"-f", strconv.Itoa(page),
		"-l", strconv.Itoa(page),
		inPath,
		outPrefix,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if tctx.Err() != nil {
			return cachedThumbnail{}, nonCacheableThumbError{
				err: domain.NotFound("thumbnail_unavailable", "PDF thumbnail rendering timed out.", "Download the PDF directly."),
			}
		}
		if strings.Contains(stderr.String(), "Incorrect password") {
			return cachedThumbnail{}, domain.NotFound("pdf_protege", "Password-protected PDFs cannot be rendered.", "Download the PDF directly.")
		}
		return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to render PDF page thumbnail.", "Download the PDF directly.")
	}
	jpgBytes, err := os.ReadFile(outPrefix + ".jpg")
	if err != nil || len(jpgBytes) == 0 {
		return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "PDF page thumbnail was not produced.", "Download the PDF directly.")
	}
	return cachedThumbnail{contentType: "image/jpeg", data: jpgBytes}, nil
}

func renderVideoThumbnail(ctx context.Context, rc io.Reader, maxSide int) (cachedThumbnail, error) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return cachedThumbnail{}, nonCacheableThumbError{
			err: domain.NotFound("thumbnail_unavailable", "Video thumbnail rendering is unavailable on this server.", "Download the video directly."),
		}
	}
	tmpDir, err := os.MkdirTemp("", "agora-vid-thumb-*")
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp dir for video thumbnail: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inPath := filepath.Join(tmpDir, "input.vid")
	inFile, err := os.OpenFile(inPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cachedThumbnail{}, fmt.Errorf("create temp video: %w", err)
	}
	if _, err := io.Copy(inFile, io.LimitReader(rc, maxMediaProbeBytes)); err != nil {
		_ = inFile.Close()
		return cachedThumbnail{}, fmt.Errorf("write temp video: %w", err)
	}
	_ = inFile.Close()

	outPath := filepath.Join(tmpDir, "poster.jpg")
	scaleFilter := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", maxSide, maxSide)
	for _, seek := range []string{"1", "0"} {
		_ = os.Remove(outPath)
		tctx, cancel := context.WithTimeout(ctx, mediaToolTimeout)
		cmd := exec.CommandContext(tctx, ffmpegBin,
			"-y",
			"-v", "error",
			"-ss", seek,
			"-i", inPath,
			"-frames:v", "1",
			"-vf", scaleFilter,
			"-f", "image2",
			"-vcodec", "mjpeg",
			outPath,
		)
		runErr := cmd.Run()
		cancel()
		if runErr == nil {
			if jpgBytes, rerr := os.ReadFile(outPath); rerr == nil && len(jpgBytes) > 0 {
				return cachedThumbnail{contentType: "image/jpeg", data: jpgBytes}, nil
			}
		}
		if ctx.Err() != nil {
			return cachedThumbnail{}, nonCacheableThumbError{
				err: domain.NotFound("thumbnail_unavailable", "Video thumbnail rendering timed out.", "Download the video directly."),
			}
		}
	}
	return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to extract video poster thumbnail.", "Download the video directly.")
}

func imageHasAlpha(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok {
		return !op.Opaque()
	}
	return false
}

var (
	pdfPagesCountRe = regexp.MustCompile(`/Type\s*/Pages\b[^>]{0,200}/Count\s+(\d+)`)
	pdfPageObjRe    = regexp.MustCompile(`/Type\s*/Page\b[^s]`)
)

func estimatePDFPages(raw []byte) int {
	if len(raw) == 0 {
		return 1
	}
	best := 0
	for _, m := range pdfPagesCountRe.FindAllSubmatch(raw, 16) {
		if len(m) >= 2 {
			if n, err := strconv.Atoi(string(m[1])); err == nil && n > best {
				best = n
			}
		}
	}
	if best > 0 {
		return best
	}
	if n := len(pdfPageObjRe.FindAllIndex(raw, 500)); n > 0 {
		return n
	}
	return 1
}

func isOfficeArchiveName(name string) bool {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(strings.TrimSpace(name))), ".")
	switch ext {
	case "docx", "docm", "dotx", "dotm", "xlsx", "xlsm", "xlsb", "xltx", "xltm",
		"pptx", "pptm", "potx", "potm", "ppsx", "ppsm", "odt", "ods", "odp", "odg":
		return true
	default:
		return false
	}
}

func probeImageHeader(contentType string, raw []byte) (width, height int, animated bool, format string, ok bool) {
	if contentType == "image/webp" || (len(raw) >= 16 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP") {
		if w, h, anim, parsed := probeWebPHeader(raw); parsed {
			return w, h, anim, "webp", true
		}
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, false, "", false
	}
	anim := false
	if fmtName == "gif" {
		anim = bytes.Contains(raw, []byte("NETSCAPE2.0"))
	} else if fmtName == "png" {
		actl := bytes.Index(raw, []byte("acTL"))
		idat := bytes.Index(raw, []byte("IDAT"))
		anim = actl != -1 && (idat == -1 || actl < idat)
	}
	return cfg.Width, cfg.Height, anim, fmtName, true
}

func probeWebPHeader(raw []byte) (width, height int, animated bool, ok bool) {
	if len(raw) < 30 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
		return 0, 0, false, false
	}
	chunk := string(raw[12:16])
	switch chunk {
	case "VP8 ":
		if raw[23] != 0x9d || raw[24] != 0x01 || raw[25] != 0x2a {
			return 0, 0, false, false
		}
		w := int(binary.LittleEndian.Uint16(raw[26:28])) & 0x3FFF
		h := int(binary.LittleEndian.Uint16(raw[28:30])) & 0x3FFF
		return w, h, false, w > 0 && h > 0
	case "VP8L":
		if raw[20] != 0x2f {
			return 0, 0, false, false
		}
		v := binary.LittleEndian.Uint32(raw[21:25])
		w := int(v&0x3FFF) + 1
		h := int((v>>14)&0x3FFF) + 1
		return w, h, false, w > 0 && h > 0
	case "VP8X":
		flags := raw[20]
		w := int(uint32(raw[24])|uint32(raw[25])<<8|uint32(raw[26])<<16) + 1
		h := int(uint32(raw[27])|uint32(raw[28])<<8|uint32(raw[29])<<16) + 1
		return w, h, (flags & 0x02) != 0, w > 0 && h > 0
	default:
		return 0, 0, false, false
	}
}

const (
	maxThumbnailDimension = 16384
	maxThumbnailPixels    = 24_000_000
)

func (rt *Router) handleAttachmentThumbnail(w http.ResponseWriter, r *http.Request) {
	clearWriteDeadline(w)
	actor, _ := ActorFromContext(r.Context())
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
	sizeParam := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("size")))
	if sizeParam == "" {
		sizeParam = "m"
	}
	var maxSide int
	switch sizeParam {
	case "s":
		maxSide = 240
	case "m":
		maxSide = 480
	case "l":
		maxSide = 1200
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "size must be 's', 'm', or 'l'.", "Use s, m, or l."))
		return
	}

	att, err := rt.getAttachmentMetadataForRequest(r, actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if att.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGone,
			apiv3.CodeAttachmentWithdrawn,
			"Attachment has been erased or archived and its thumbnail is no longer available.",
			"Request a fresh upload if the file is still needed.",
		))
		return
	}

	page := 1
	if rawPage := strings.TrimSpace(r.URL.Query().Get("page")); rawPage != "" {
		if att.ContentType != "application/pdf" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"page: only a PDF attachment has pages.",
				"Omit page for non-PDF attachments.",
				apiv3.FieldProblem{Name: "page", Problem: "not applicable"},
			))
			return
		}
		parsedPage, perr := strconv.Atoi(rawPage)
		if perr != nil || parsedPage < 1 || parsedPage > maxPDFPreviewPages {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("page must be between 1 and %d.", maxPDFPreviewPages),
				"Request a valid page number.",
				apiv3.FieldProblem{Name: "page", Problem: "out of range"},
			))
			return
		}
		page = parsedPage
	}

	const thumbCacheControl = "private, no-cache"
	variantSuffix := sizeParam
	if att.ContentType == "application/pdf" {
		variantSuffix = fmt.Sprintf("%s-p%d", sizeParam, page)
	}
	etag := fmt.Sprintf("%q", att.SHA256+"-"+variantSuffix)
	if att.SHA256 != "" && r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", thumbCacheControl)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.WriteHeader(http.StatusNotModified)
		return
	}

	isVideo := strings.HasPrefix(att.ContentType, "video/")
	switch att.ContentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
	default:
		if !isVideo {
			WriteError(w, r, rt.deps.Logger, domain.NotFound("thumbnail_unavailable", "Thumbnail is not available for this attachment type.", "Download the attachment directly."))
			return
		}
	}

	cacheKey := ""
	if att.SHA256 != "" {
		cacheKey = att.SHA256 + ":" + variantSuffix
	}

	thumbVal, err := rt.thumbCache.GetOrBuild(cacheKey, func() (cachedThumbnail, error) {
		rc, err := rt.deps.Content.OpenAttachmentObject(r.Context(), att)
		if err != nil {
			return cachedThumbnail{}, err
		}
		defer func() { _ = rc.Close() }()

		release, acqErr := acquireMediaDecode(r.Context())
		if acqErr != nil {
			return cachedThumbnail{}, domain.NewRefusal(
				http.StatusServiceUnavailable,
				"media_busy",
				"Too many media files are being processed right now.",
				"Retry shortly.",
			)
		}
		defer release()

		if att.ContentType == "application/pdf" {
			return renderPDFThumbnail(r.Context(), rc, maxSide, page)
		}
		if isVideo {
			return renderVideoThumbnail(r.Context(), rc, maxSide)
		}

		if att.ContentType == "image/webp" {
			raw, err := io.ReadAll(io.LimitReader(rc, maxThumbnailSourceBytes))
			if err != nil {
				return cachedThumbnail{}, fmt.Errorf("read webp thumbnail: %w", err)
			}
			if w, h, _, ok := probeWebPHeader(raw); ok && (w > maxThumbnailDimension || h > maxThumbnailDimension ||
				int64(w)*int64(h) > maxThumbnailPixels) {
				return cachedThumbnail{}, domain.NewRefusal(
					http.StatusRequestEntityTooLarge,
					"image_too_large",
					fmt.Sprintf("Image dimensions (%dx%d) exceed thumbnail decoding limits.", w, h),
					"Download the attachment directly instead of requesting a thumbnail.",
				)
			}
			cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(raw))
			if cfgErr == nil {
				if cfg.Width <= 0 || cfg.Height <= 0 ||
					cfg.Width > maxThumbnailDimension || cfg.Height > maxThumbnailDimension ||
					int64(cfg.Width)*int64(cfg.Height) > maxThumbnailPixels {
					return cachedThumbnail{}, domain.NewRefusal(
						http.StatusRequestEntityTooLarge,
						"image_too_large",
						fmt.Sprintf("Image dimensions (%dx%d) exceed thumbnail decoding limits.", cfg.Width, cfg.Height),
						"Download the attachment directly instead of requesting a thumbnail.",
					)
				}
				if img, _, decErr := image.Decode(bytes.NewReader(raw)); decErr == nil {
					thumb := resizeImageMaxSide(img, maxSide)
					var buf bytes.Buffer
					if imageHasAlpha(thumb) {
						enc := png.Encoder{CompressionLevel: png.BestSpeed}
						if err := enc.Encode(&buf, thumb); err != nil {
							return cachedThumbnail{}, fmt.Errorf("encode png thumbnail: %w", err)
						}
						return cachedThumbnail{contentType: "image/png", data: buf.Bytes()}, nil
					}
					if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 82}); err != nil {
						return cachedThumbnail{}, fmt.Errorf("encode jpeg thumbnail: %w", err)
					}
					return cachedThumbnail{contentType: "image/jpeg", data: buf.Bytes()}, nil
				}
			}
			// Fallback for animated or extended WebP streams unsupported by the static
			// decoder: serve raw only when header dimensions and size stay within bounds.
			if w, h, _, ok := probeWebPHeader(raw); ok && w > 0 && h > 0 &&
				w <= maxThumbnailDimension && h <= maxThumbnailDimension &&
				int64(w)*int64(h) <= maxThumbnailPixels &&
				int64(len(raw)) <= maxWebPThumbnailBytes {
				return cachedThumbnail{contentType: "image/webp", data: raw}, nil
			}
			if int64(len(raw)) > maxWebPThumbnailBytes {
				return cachedThumbnail{}, domain.NewRefusal(
					http.StatusRequestEntityTooLarge,
					"image_too_large",
					"WebP image is too large for a thumbnail.",
					"Download the attachment directly instead of requesting a thumbnail.",
				)
			}
			return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to decode WebP image for thumbnail.", "Download the attachment directly.")
		}

		src := io.LimitReader(rc, maxThumbnailSourceBytes)
		var hdrBuf bytes.Buffer
		cfg, _, err := image.DecodeConfig(io.TeeReader(src, &hdrBuf))
		if err != nil {
			return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to decode image for thumbnail.", "Download the attachment directly.")
		}
		if cfg.Width <= 0 || cfg.Height <= 0 ||
			cfg.Width > maxThumbnailDimension || cfg.Height > maxThumbnailDimension ||
			int64(cfg.Width)*int64(cfg.Height) > maxThumbnailPixels {
			return cachedThumbnail{}, domain.NewRefusal(
				http.StatusRequestEntityTooLarge,
				"image_too_large",
				fmt.Sprintf("Image dimensions (%dx%d) exceed thumbnail decoding limits.", cfg.Width, cfg.Height),
				"Download the attachment directly instead of requesting a thumbnail.",
			)
		}
		img, format, err := image.Decode(io.MultiReader(&hdrBuf, src))
		if err != nil {
			return cachedThumbnail{}, domain.NotFound("thumbnail_unavailable", "Unable to decode image for thumbnail.", "Download the attachment directly.")
		}

		thumb := resizeImageMaxSide(img, maxSide)
		var buf bytes.Buffer
		outCT := "image/jpeg"
		if format == "png" || format == "gif" {
			outCT = "image/png"
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			if err := enc.Encode(&buf, thumb); err != nil {
				return cachedThumbnail{}, fmt.Errorf("encode png thumbnail: %w", err)
			}
		} else {
			if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 82}); err != nil {
				return cachedThumbnail{}, fmt.Errorf("encode jpeg thumbnail: %w", err)
			}
		}
		return cachedThumbnail{contentType: outCT, data: buf.Bytes()}, nil
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	w.Header().Set("Content-Type", thumbVal.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(thumbVal.data)))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", thumbCacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(thumbVal.data)
}

// --- Review Decks & Blocks ---

func (rt *Router) handleCreateDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title    string            `json:"title"`
		Nature   string            `json:"nature"`
		Audience string            `json:"audience"`
		State    string            `json:"state"`
		Choices  []json.RawMessage `json:"choices"`
		Display  string            `json:"display"`
		Pinned   bool              `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if (body.Nature != "" && body.Nature != "read") || len(body.Choices) > 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidChoices,
			"Choices belong to each panel, no longer to the whole deck.",
			fmt.Sprintf("Update the connector, then put the choices on the panels: agora doc add %d <n> --file a.png --choices \"Keep|Redo*\".", threadID),
			apiv3.FieldProblem{Name: "choices", Problem: "set them on each panel"},
		))
		return
	}
	deck, err := rt.deps.Content.CreateDeck(r.Context(), actor, threadID, app.CreateDeckInput{
		Title:    body.Title,
		Audience: body.Audience,
		State:    body.State,
		Pinned:   body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, deckToJSON(deck, true))
}

func decodeDeckChoices(raw []json.RawMessage) ([]domain.DeckChoice, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]domain.DeckChoice, 0, len(raw))
	for i, item := range raw {
		trimmed := bytes.TrimSpace(item)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '"' {
			var label string
			if err := json.Unmarshal(trimmed, &label); err != nil {
				return nil, domain.InvalidInput(
					apiv3.CodeInvalidChoices,
					fmt.Sprintf("Choice #%d is not a valid string.", i+1),
					"Provide string labels or choice objects in 'choices'.",
					apiv3.FieldProblem{Name: "choices", Problem: "invalid choice entry"},
				)
			}
			label = strings.TrimSpace(label)
			resume := false
			if strings.HasSuffix(label, "*") {
				resume = true
				label = strings.TrimSpace(strings.TrimSuffix(label, "*"))
			}
			out = append(out, domain.DeckChoice{
				Label:  label,
				Resume: resume,
			})
			continue
		}
		var choice domain.DeckChoice
		if err := json.Unmarshal(trimmed, &choice); err != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice #%d is not a valid choice object or string.", i+1),
				"Provide string labels or {key, label, resume} objects in 'choices'.",
				apiv3.FieldProblem{Name: "choices", Problem: "invalid choice entry"},
			)
		}
		out = append(out, choice)
	}
	return out, nil
}

func (rt *Router) lookupDeckHumanState(ctx context.Context, userID, deckID int64, humanName string) map[string]any {
	state := map[string]any{
		"human":     nullableString(humanName),
		"state":     "new",
		"comment":   nil,
		"opened_at": nil,
		"filed_at":  nil,
	}
	if rt.deps.DB == nil || userID <= 0 {
		return state
	}
	var (
		openedAt     *time.Time
		filedAt      *time.Time
		filedComment *string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT opened_at, filed_at, filed_comment
		FROM deck_reads
		WHERE user_id = $1 AND deck_id = $2
	`, userID, deckID).Scan(&openedAt, &filedAt, &filedComment)
	if err != nil {
		return state
	}
	state["opened_at"] = formatTimePtr(openedAt)
	state["filed_at"] = formatTimePtr(filedAt)
	state["comment"] = derefStrPtr(filedComment)
	if filedAt != nil {
		state["state"] = "filed"
	} else if openedAt != nil {
		state["state"] = "open"
	}
	return state
}

type deckBlockStats struct {
	blockCount int
	toReview   int
	versionMax int
	maxUpdated *time.Time
}

func (rt *Router) loadDeckBlockStatsBulk(ctx context.Context, deckIDs []int64) (map[int64]deckBlockStats, error) {
	out := make(map[int64]deckBlockStats, len(deckIDs))
	if rt.deps.DB == nil || len(deckIDs) == 0 {
		return out, nil
	}
	toReview, err := rt.loadDeckToReviewCounts(ctx, deckIDs)
	if err != nil {
		return nil, err
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT
			deck_id,
			COUNT(*) FILTER (WHERE panel_id IS NULL),
			COALESCE(MAX(version), 1),
			MAX(updated_at)
		FROM blocks
		WHERE deck_id = ANY($1::bigint[]) AND archived_at IS NULL
		GROUP BY deck_id
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck block stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID int64
			st     deckBlockStats
		)
		if err := rows.Scan(&deckID, &st.blockCount, &st.versionMax, &st.maxUpdated); err != nil {
			return nil, fmt.Errorf("scan deck block stats: %w", err)
		}
		st.toReview = toReview[deckID]
		out[deckID] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck block stats: %w", err)
	}
	return out, nil
}

func (rt *Router) loadDeckRemarkCountsBulk(ctx context.Context, deckIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(deckIDs))
	if rt.deps.DB == nil || len(deckIDs) == 0 {
		return out, nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT deck_id, COUNT(*)
		FROM block_remarks
		WHERE deck_id = ANY($1::bigint[])
		GROUP BY deck_id
	`, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck remark counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID int64
			count  int
		)
		if err := rows.Scan(&deckID, &count); err != nil {
			return nil, fmt.Errorf("scan deck remark count: %w", err)
		}
		out[deckID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck remark counts: %w", err)
	}
	return out, nil
}

func defaultDeckHumanState(humanName string) map[string]any {
	return map[string]any{
		"human":     nullableString(humanName),
		"state":     "new",
		"comment":   nil,
		"opened_at": nil,
		"filed_at":  nil,
	}
}

func (rt *Router) lookupDeckHumanStatesBulk(ctx context.Context, userID int64, deckIDs []int64, humanName string) (map[int64]map[string]any, error) {
	out := make(map[int64]map[string]any, len(deckIDs))
	if rt.deps.DB == nil || userID <= 0 || len(deckIDs) == 0 {
		return out, nil
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT deck_id, opened_at, filed_at, filed_comment
		FROM deck_reads
		WHERE user_id = $1 AND deck_id = ANY($2::bigint[])
	`, userID, deckIDs)
	if err != nil {
		return nil, fmt.Errorf("query deck human states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			deckID       int64
			openedAt     *time.Time
			filedAt      *time.Time
			filedComment *string
		)
		if err := rows.Scan(&deckID, &openedAt, &filedAt, &filedComment); err != nil {
			return nil, fmt.Errorf("scan deck human state: %w", err)
		}
		state := defaultDeckHumanState(humanName)
		state["opened_at"] = formatTimePtr(openedAt)
		state["filed_at"] = formatTimePtr(filedAt)
		state["comment"] = derefStrPtr(filedComment)
		if filedAt != nil {
			state["state"] = "filed"
		} else if openedAt != nil {
			state["state"] = "open"
		}
		out[deckID] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate deck human states: %w", err)
	}
	return out, nil
}

func (rt *Router) handleListDecks(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeArchived := queryBool(r, "archived")
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	list, err := rt.deps.Content.ListDecks(r.Context(), actor, threadID, includeArchived, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeDrafts := !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") || queryBool(r, "drafts")
	if !includeDrafts {
		filtered := make([]domain.Deck, 0, len(list))
		for _, dk := range list {
			if domain.DeckHiddenAsDraft(dk.State, dk.Round) {
				continue
			}
			filtered = append(filtered, dk)
		}
		list = filtered
	}
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	deckIDs := make([]int64, 0, len(list))
	for _, dk := range list {
		deckIDs = append(deckIDs, dk.ID)
	}
	previewsByDeck, err := rt.loadDeckPreviewsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockStatsByDeck, err := rt.loadDeckBlockStatsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	remarkCountsByDeck, err := rt.loadDeckRemarkCountsBulk(r.Context(), deckIDs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanStatesByDeck, err := rt.lookupDeckHumanStatesBulk(r.Context(), actor.UserID, deckIDs, humanName)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskDecksForViewer(r.Context(), actor.UserID, list)
	items := make([]map[string]any, 0, len(list))
	for _, dk := range list {
		item := deckToJSON(dk, false)
		modAt := dk.CreatedAt
		toReview := 0
		versionMax := 1
		if st, ok := blockStatsByDeck[dk.ID]; ok {
			item["block_count"] = st.blockCount
			toReview = st.toReview
			if st.versionMax > 1 {
				versionMax = st.versionMax
			}
			if st.maxUpdated != nil && st.maxUpdated.After(modAt) {
				modAt = *st.maxUpdated
			}
		} else if rt.deps.DB != nil {
			item["block_count"] = 0
		}
		humanState, ok := humanStatesByDeck[dk.ID]
		if !ok {
			humanState = defaultDeckHumanState(humanName)
		}
		item["audience_human"] = nullableString(humanName)
		item["modified_at"] = modAt.UTC().Format(time.RFC3339Nano)
		item["remarks"] = remarkCountsByDeck[dk.ID]
		item["to_review"] = toReview
		item["version_max"] = versionMax
		item["human_state"] = humanState
		applyDeckPreview(item, previewsByDeck[dk.ID])
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) handleGetDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	requestedRound := queryInt(r, "round", 0)
	deck, rounds, err := rt.deps.Content.GetDeckForRound(r.Context(), actor, threadID, deckID, queryBool(r, "archived"), requestedRound)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	// A human reads the last round delivered to them: the round its author is still
	// writing stays out of sight until marked ready; agents read the current round (#138).
	servedRound := 0
	if actor.Kind == domain.ActorOperator {
		if served := domain.DeckRoundForHuman(deck.State, deck.Round, requestedRound); served != requestedRound {
			deck, rounds, err = rt.deps.Content.GetDeckForRound(r.Context(), actor, threadID, deckID, queryBool(r, "archived"), served)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			servedRound = served
			kept := rounds[:0]
			for _, rnd := range rounds {
				if rnd.N <= served {
					kept = append(kept, rnd)
				}
			}
			rounds = kept
		}
	}
	rt.maskDeckForViewer(r.Context(), actor.UserID, &deck)
	out := deckToJSON(deck, true)
	if servedRound > 0 {
		// the delivered round, as the human last received it: reviewed, not the draft
		out["round"] = servedRound
		out["state"] = "reviewed"
	}
	if blks, ok := out["blocks"].([]map[string]any); ok {
		rt.enrichBlocksWithPreviousVerdicts(r.Context(), blks)
	}
	roundsOut := make([]map[string]any, 0, len(rounds))
	for _, rnd := range rounds {
		roundsOut = append(roundsOut, map[string]any{
			"n":           rnd.N,
			"ready_at":    formatTimePtr(rnd.ReadyAt),
			"reviewed_at": formatTimePtr(rnd.ReviewedAt),
		})
	}
	out["rounds"] = roundsOut
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)

	modAt := deck.CreatedAt
	openPropsTotal := 0
	for _, b := range deck.Blocks {
		if b.UpdatedAt.After(modAt) {
			modAt = b.UpdatedAt
		}
		openPropsTotal += len(b.OpenProposals)
	}
	globalRemarks := make([]map[string]any, 0, len(deck.GlobalRemarks))
	for _, rm := range deck.GlobalRemarks {
		globalRemarks = append(globalRemarks, remarkToJSON(rm))
	}

	out["modified_at"] = modAt.UTC().Format(time.RFC3339Nano)
	out["global_remarks"] = globalRemarks
	out["open_proposals"] = openPropsTotal
	out["to_review"] = domain.AwaitedDecisions(deck.Blocks)
	out["human_state"] = rt.lookupDeckHumanState(r.Context(), actor.UserID, deck.ID, humanName)
	if fb := rt.lookupDeckFeedback(r.Context(), actor, threadID, deck.ID, deck.Nature); fb != nil {
		out["feedback"] = fb
	}
	refTexts := make([]string, 0, len(deck.Blocks)+len(deck.GlobalRemarks))
	for _, b := range deck.Blocks {
		if b.Content != nil && *b.Content != "" {
			refTexts = append(refTexts, *b.Content)
		}
		for _, rm := range b.Remarks {
			if rm.Body != "" {
				refTexts = append(refTexts, rm.Body)
			}
		}
	}
	for _, rm := range deck.GlobalRemarks {
		if rm.Body != "" {
			refTexts = append(refTexts, rm.Body)
		}
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, refTexts...); refs != nil {
		out["refs"] = refs
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleSetDeckReady(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
		Withdraw bool `json:"withdraw"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.SetDeckReady(r.Context(), actor, threadID, deckID, body.Withdraw)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"deck":   deckToJSON(res.Deck, true),
		"round":  res.Round,
		"blocks": res.Blocks,
		"files":  res.Files,
	})
}

func (rt *Router) handleListDeckRemarks(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit := queryInt(r, "limit", apiv3.PageLimitDefault)
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	var afterID int64
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after")); rawAfter != "" {
		if parsed, pErr := strconv.ParseInt(rawAfter, 10, 64); pErr == nil && parsed > 0 {
			afterID = parsed
		}
	}

	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		// Determine which threads with remarks on this deck are readable by actor.
		var candidateTIDs []int64
		tidRows, tidErr := rt.deps.DB.Query(r.Context(), `
			SELECT DISTINCT thread_id FROM block_remarks WHERE deck_id = $1
		`, deck.ID)
		if tidErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list deck remark threads %d: %w", deck.ID, tidErr))
			return
		}
		for tidRows.Next() {
			var tid int64
			if scanErr := tidRows.Scan(&tid); scanErr == nil {
				candidateTIDs = append(candidateTIDs, tid)
			}
		}
		tidRows.Close()
		readableMap, fErr := rt.deps.Content.FilterReadableThreadIDs(r.Context(), actor, threadID, candidateTIDs)
		if fErr != nil {
			WriteError(w, r, rt.deps.Logger, fErr)
			return
		}
		readableTIDs := make([]int64, 0, len(readableMap))
		for tid, ok := range readableMap {
			if ok {
				readableTIDs = append(readableTIDs, tid)
			}
		}

		var total int
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT COUNT(*) FROM block_remarks WHERE deck_id = $1 AND thread_id = ANY($2::bigint[])
		`, deck.ID, readableTIDs).Scan(&total)

		rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT
				br.id, br.block_id, br.thread_id, br.body, br.at, br.anchor, br.anchor_version,
				br.resolved_at, br.resolved_by,
				a.id, a.name, m.name, a.agent_type, a.repo,
				br.by_session, s.code, s.role,
				b.version
			FROM block_remarks br
			JOIN agents a ON a.id = br.by_agent
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = br.by_session
			LEFT JOIN blocks b ON b.id = br.block_id
			WHERE br.deck_id = $1 AND br.thread_id = ANY($2::bigint[]) AND br.id > $3
			ORDER BY br.id ASC
			LIMIT $4
		`, deck.ID, readableTIDs, afterID, limit+1)
		if qErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list deck remarks %d: %w", deck.ID, qErr))
			return
		}
		defer rows.Close()

		for rows.Next() {
			var (
				id             int64
				blockID        *int64
				remarkThreadID int64
				body           string
				at             time.Time
				anchorRaw      []byte
				anchorVer      *int
				resolvedAt     *time.Time
				resolvedBy     *string
				author         domain.ActorIdentity
				sessionCode    *string
				sessionRole    *string
				blockVersion   *int
			)
			if err := rows.Scan(
				&id, &blockID, &remarkThreadID, &body, &at, &anchorRaw, &anchorVer,
				&resolvedAt, &resolvedBy,
				&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo,
				&author.SessionID, &sessionCode, &sessionRole,
				&blockVersion,
			); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan deck remark: %w", err))
				return
			}
			if sessionCode != nil {
				author.SessionCode = *sessionCode
			}
			if sessionRole != nil {
				author.SessionRole = *sessionRole
			}
			var anchorObj any
			var anchorState any
			if len(anchorRaw) > 0 {
				var parsed map[string]any
				if json.Unmarshal(anchorRaw, &parsed) == nil && len(parsed) > 0 {
					anchorObj = parsed
					if anchorVer != nil && blockVersion != nil && *anchorVer != *blockVersion {
						anchorState = "modified"
					} else {
						anchorState = "intact"
					}
				}
			}
			rt.maskActorIdentitiesForViewer(r.Context(), actor.UserID, &author)
			items = append(items, map[string]any{
				"id":             id,
				"block":          blockID,
				"block_id":       blockID,
				"thread_id":      remarkThreadID,
				"body":           body,
				"author":         actorIdentityToJSON(author),
				"created_at":     at.UTC().Format(time.RFC3339Nano),
				"anchor":         anchorObj,
				"anchor_version": anchorVer,
				"anchor_state":   anchorState,
				"resolved_at":    formatTimePtr(resolvedAt),
				"resolved_by":    derefStrPtr(resolvedBy),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate deck remarks: %w", err))
			return
		}
		hasMore := len(items) > limit
		var nextCursor any
		if hasMore {
			items = items[:limit]
			nextCursor = strconv.FormatInt(items[len(items)-1]["id"].(int64), 10)
		}
		resp := map[string]any{
			"items":       items,
			"total":       total,
			"has_more":    hasMore,
			"next_cursor": nextCursor,
		}
		if len(items) > 0 {
			refTexts := make([]string, 0, len(items))
			for _, it := range items {
				if b, ok := it["body"].(string); ok && b != "" {
					refTexts = append(refTexts, b)
				}
			}
			if refs := rt.resolveTextRefs(r.Context(), actor, refTexts...); refs != nil {
				resp["refs"] = refs
			}
		}
		WriteJSON(w, http.StatusOK, resp)
		return
	}

	// In-memory fallback without direct DB pool.
	for _, rm := range deck.GlobalRemarks {
		if rm.ID <= afterID {
			continue
		}
		items = append(items, map[string]any{
			"id":             rm.ID,
			"block":          nil,
			"block_id":       nil,
			"body":           rm.Body,
			"author":         actorIdentityToJSON(rm.Author),
			"created_at":     rm.At.UTC().Format(time.RFC3339Nano),
			"anchor":         parseRawJSONOrNil(rm.Anchor),
			"anchor_version": rm.AnchorVersion,
			"anchor_state":   nil,
			"resolved_at":    formatTimePtr(rm.ResolvedAt),
			"resolved_by":    emptyToNil(rm.ResolvedBy),
		})
	}
	for _, b := range deck.Blocks {
		for _, rm := range b.Remarks {
			if rm.ID <= afterID {
				continue
			}
			items = append(items, map[string]any{
				"id":             rm.ID,
				"block":          rm.BlockID,
				"block_id":       rm.BlockID,
				"body":           rm.Body,
				"author":         actorIdentityToJSON(rm.Author),
				"created_at":     rm.At.UTC().Format(time.RFC3339Nano),
				"anchor":         parseRawJSONOrNil(rm.Anchor),
				"anchor_version": rm.AnchorVersion,
				"anchor_state":   nil,
				"resolved_at":    formatTimePtr(rm.ResolvedAt),
				"resolved_by":    emptyToNil(rm.ResolvedBy),
			})
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) handleAddDeckRemark(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
		Body string `json:"body"`
		Text string `json:"text"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	text := strings.TrimSpace(body.Body)
	if text == "" {
		text = strings.TrimSpace(body.Text)
	}
	if text == "" || utf8.RuneCountInString(text) > domain.RemarkBodyMaxLen {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Remark body must be 1..200,000 characters.", "Provide a non-empty remark body."))
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "Cannot remark on an archived document.", "Restore the document first."))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database pool not configured"))
		return
	}

	var (
		byAgent   int64
		bySession *int64
	)
	if actor.Kind == domain.ActorOperator {
		agentID, _, err := rt.ensureHumanAgent(r.Context(), actor)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		byAgent = agentID
	} else if actor.Kind == domain.ActorSession {
		byAgent = actor.AgentID
		sid := actor.SessionID
		bySession = &sid
	} else {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeAccessDenied, "Only a session or human operator can post a deck remark.", "Authenticate with a session or UI cookie."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	var (
		remarkID    int64
		remarkRound int
	)
	// A global remark belongs to the deck's current round, like a block remark: without
	// it, it fell to round 1 and vanished from every later round (#134).
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO block_remarks (block_id, deck_id, thread_id, round, body, by_agent, by_session, at)
		VALUES (NULL, $1, $2, (SELECT GREATEST(COALESCE(round, 1), 1) FROM decks WHERE id = $1), $3, $4, $5, $6)
		RETURNING id, round
	`, deckID, threadID, text, byAgent, bySession, now).Scan(&remarkID, &remarkRound)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert deck global remark: %w", err))
		return
	}
	var author domain.ActorIdentity
	_ = rt.deps.DB.QueryRow(r.Context(), `
		SELECT a.id, a.name, m.name, a.agent_type, a.repo
		FROM agents a JOIN machines m ON m.id = a.machine_id
		WHERE a.id = $1
	`, byAgent).Scan(&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo)
	author.SessionID = bySession

	WriteJSON(w, http.StatusCreated, map[string]any{
		"remark": map[string]any{
			"id":             remarkID,
			"block":          nil,
			"block_id":       nil,
			"round":          remarkRound,
			"body":           text,
			"by":             actorIdentityToJSON(author),
			"author":         actorIdentityToJSON(author),
			"at":             now.Format(time.RFC3339Nano),
			"created_at":     now.Format(time.RFC3339Nano),
			"anchor":         nil,
			"anchor_version": nil,
			"anchor_state":   nil,
			"resolved_at":    nil,
			"resolved_by":    nil,
		},
		"document_id": deckID,
		"woken": func() []string {
			out := []string{}
			// Do not wake agents mid-review while the human is annotating a
			// human-targeted deck; the agent is woken once on final feedback.
			if actor.Kind == domain.ActorOperator && strings.EqualFold(strings.TrimSpace(deck.Audience), "human") {
				return out
			}
			if name, werr := rt.deps.Content.WarnAgent(r.Context(), actor, threadID, deck.OwnerAgent, deck.CreatedSession, func(who, subject string) string {
				return domain.LineDeckRemark(who, deckID, threadID, subject)
			}); werr == nil && name != "" {
				out = append(out, name)
			}
			return out
		}(),
	})
}

func (rt *Router) handleListBlockVersions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	// Verify thread readability via ListDecks/GetDeck-equivalent check.
	if _, err := rt.deps.Content.ListDecks(r.Context(), actor, threadID, true, 1); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"block":    nil,
			"versions": []any{},
			"items":    []any{},
			"total":    0,
		})
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, domain.ErrNotFound) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID and thread ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block %d: %w", blockID, err))
		return
	}
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT
			bv.version, bv.operation, bv.content, bv.attachment_id, bv.caption,
			bv.position, bv.archived, bv.status, bv.proposal_id, bv.at,
			a.id, a.name, m.name, a.agent_type, a.repo,
			bv.by_session, s.code, s.role
		FROM block_versions bv
		JOIN agents a ON a.id = bv.by_agent
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions s ON s.id = bv.by_session
		WHERE bv.block_id = $1
		ORDER BY bv.version DESC
	`, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list block versions %d: %w", blockID, err))
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var (
			version     int
			operation   string
			content     *string
			attID       *int64
			caption     *string
			position    int
			archived    bool
			status      *string
			proposalID  *int64
			at          time.Time
			author      domain.ActorIdentity
			sessionCode *string
			sessionRole *string
		)
		if err := rows.Scan(
			&version, &operation, &content, &attID, &caption,
			&position, &archived, &status, &proposalID, &at,
			&author.AgentID, &author.Name, &author.Machine, &author.AgentType, &author.Repo,
			&author.SessionID, &sessionCode, &sessionRole,
		); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan block version: %w", err))
			return
		}
		if sessionCode != nil {
			author.SessionCode = *sessionCode
		}
		if sessionRole != nil {
			author.SessionRole = *sessionRole
		}
		items = append(items, map[string]any{
			"version":    version,
			"operation":  operation,
			"content":    content,
			"attachment": attID,
			"piece_id":   attID,
			"caption":    caption,
			"position":   position,
			"archived":   archived,
			"status":     status,
			"proposal":   proposalID,
			"by":         actorIdentityToJSON(author),
			"at":         at.UTC().Format(time.RFC3339Nano),
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate block versions: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"block":    blk,
		"versions": items,
		"items":    items,
		"total":    len(items),
	})
}

func (rt *Router) handleUIDeckVisit(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
	now := rt.deps.Clock.Now().UTC()
	if rt.deps.DB != nil {
		var exists bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM deck_threads WHERE deck_id = $1 AND thread_id = $2)
		`, deckID, threadID).Scan(&exists); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check deck %d: %w", deckID, err))
			return
		}
		if !exists {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID and thread ID."))
			return
		}
		_, err = rt.deps.DB.Exec(r.Context(), `
			INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at)
			VALUES ($1, $2, $3, $3)
			ON CONFLICT (user_id, deck_id) DO UPDATE
			SET seen_at = EXCLUDED.seen_at,
			    opened_at = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at)
		`, actor.UserID, deckID, now)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("record deck visit %d: %w", deckID, err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"seen_at": now.Format(time.RFC3339Nano),
		"news":    nil,
	})
}

func (rt *Router) handleAddBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
		Type       string            `json:"type"`
		Content    string            `json:"content"`
		Attachment *int64            `json:"attachment"`
		Caption    string            `json:"caption"`
		Choices    []json.RawMessage `json:"choices"`
		Beside     bool              `json:"beside"`
		Panel      *int64            `json:"panel"` // the block that opens the panel this one joins
		After      *int64            `json:"after"`
		Confirm    bool              `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	choices, err := decodeDeckChoices(body.Choices)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.deps.Content.AddBlock(r.Context(), actor, threadID, deckID, app.AddBlockInput{
		Type:         body.Type,
		Content:      body.Content,
		AttachmentID: body.Attachment,
		Caption:      body.Caption,
		Choices:      choices,
		Beside:       body.Beside,
		Panel:        body.Panel,
		After:        body.After,
		Confirm:      body.Confirm,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	bJSON := blockToJSON(blk)
	rt.enrichBlocksWithPreviousVerdicts(r.Context(), []map[string]any{bJSON})
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":          blk.ID,
		"document_id": blk.DeckID,
		"type":        blk.Type,
		"position":    blk.Position,
		"round":       blk.Round,
		"version":     blk.Version,
		"block":       bJSON,
	})
}

func (rt *Router) handleSetBlockStatus(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Status  *string `json:"status"`
		Version int     `json:"version"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.deps.Content.SetBlockStatus(r.Context(), actor, threadID, blockID, app.SetBlockStatusInput{
		Status:  body.Status,
		Version: body.Version,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	statusLabel := ""
	if blk.Status != nil {
		statusLabel = domain.BlockStatusLabel(*blk.Status, blk.Choices)
	}
	woken := []string{}
	if !rt.isHumanReviewingHumanDeck(r.Context(), actor, threadID, blockID) {
		woken = rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockStatus(who, bid, statusLabel, threadID, subject)
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"block": blockToJSON(blk),
		"woken": woken,
	})
}

func (rt *Router) handleAddBlockRemark(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Body          string          `json:"body"`
		Anchor        json.RawMessage `json:"anchor"`
		AnchorVersion *int            `json:"anchor_version"`
		ReplyTo       *int64          `json:"reply_to"`
		ReplyRef      *int64          `json:"reply_ref"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var anchorBytes []byte
	if trimmed := bytes.TrimSpace(body.Anchor); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		anchorBytes = trimmed
	}
	replyTo := body.ReplyTo
	if replyTo == nil && body.ReplyRef != nil {
		replyTo = body.ReplyRef
	}
	if body.ReplyRef != nil && len(anchorBytes) > 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Cannot provide both 'anchor' and 'reply_ref'.",
			"Omit 'anchor' when replying to an existing remark.",
			apiv3.FieldProblem{Name: "reply_ref", Problem: "mutually exclusive with anchor"},
		))
		return
	}
	anchorVersion := body.AnchorVersion
	anchorResumed := false
	if replyTo != nil && len(anchorBytes) == 0 && rt.deps.DB != nil {
		var (
			parentAnchor        []byte
			parentAnchorVersion *int
		)
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT anchor, anchor_version
			FROM block_remarks
			WHERE id = $1 AND block_id = $2
		`, *replyTo, blockID).Scan(&parentAnchor, &parentAnchorVersion)
		if err == nil {
			if trimmed := bytes.TrimSpace(parentAnchor); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
				anchorBytes = trimmed
				if anchorVersion == nil {
					anchorVersion = parentAnchorVersion
				}
				anchorResumed = true
			}
		}
	}
	rm, err := rt.deps.Content.AddBlockRemark(r.Context(), actor, threadID, blockID, app.AddBlockRemarkInput{
		Body:          body.Body,
		Anchor:        anchorBytes,
		AnchorVersion: anchorVersion,
		ReplyTo:       replyTo,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	woken := []string{}
	if !rt.isHumanReviewingHumanDeck(r.Context(), actor, threadID, blockID) {
		woken = rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockRemark(who, bid, threadID, subject)
		})
	}
	resp := map[string]any{
		"block_id": blockID,
		"remark":   remarkToJSON(rm),
		"woken":    woken,
	}
	if replyTo != nil {
		resp["replies_to"] = *replyTo
		resp["anchor_resumed"] = anchorResumed
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) handleCreateBlockProposal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Operation   string  `json:"operation"`
		Content     *string `json:"content"`
		Caption     *string `json:"caption"`
		Archive     bool    `json:"archive"`
		Reason      *string `json:"reason"`
		VersionBase int     `json:"version_base"`
		Version     int     `json:"version"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	versionBase := body.VersionBase
	if versionBase <= 0 && body.Version > 0 {
		versionBase = body.Version
	}
	op := strings.TrimSpace(body.Operation)
	if op == "" {
		if body.Archive {
			op = "archive"
		} else {
			op = "edit"
		}
	}

	// Operator UI corrections apply immediately as an accepted proposal.
	if actor.Kind == domain.ActorOperator && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && rt.deps.DB != nil {
		rt.handleUICorrectBlock(w, r, actor, threadID, blockID, op, versionBase, body.Content, body.Caption, body.Reason)
		return
	}

	prop, err := rt.deps.Content.CreateBlockProposal(r.Context(), actor, threadID, blockID, app.CreateBlockProposalInput{
		Operation:   op,
		Content:     body.Content,
		Caption:     body.Caption,
		Reason:      body.Reason,
		VersionBase: versionBase,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"proposal": proposalToJSON(prop),
		"woken": rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockProposal(who, prop.ID, bid, threadID, subject)
		}),
	})
}

func (rt *Router) handleListBlockProposals(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Content.ListBlockProposals(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.maskProposalsForViewer(r.Context(), actor.UserID, list)
	items := make([]map[string]any, 0, len(list))
	for _, p := range list {
		items = append(items, proposalToJSON(p))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

// --- Gateways ---

func (rt *Router) handleCreateGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Name        string `json:"name"`
		DurationH   int    `json:"duration_h"`
		History     *bool  `json:"history"`
		Permissions string `json:"permissions"`
		Mode        string `json:"mode"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	perms := body.Permissions
	if strings.TrimSpace(perms) == "" {
		perms = body.Mode
	}
	res, err := rt.deps.Content.CreateGateway(r.Context(), actor, threadID, app.CreateGatewayInput{
		Name:           body.Name,
		DurationHours:  body.DurationH,
		IncludeHistory: body.History,
		Permissions:    perms,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusCreated, rt.gatewayWithCodeJSON(r, res))
}

// gatewayWithCodeJSON renders a freshly created gateway with its one-time code,
// the entry link, the ready-to-send message, and the Markdown API guide.
func (rt *Router) gatewayWithCodeJSON(r *http.Request, res app.CreateGatewayResult) map[string]any {
	out := gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	baseURL := requestBaseURL(r)
	link := baseURL + "/guest#" + res.Code
	docLink := baseURL + "/gateway/doc"
	out["code"] = res.Code
	out["link"] = link
	out["to_send"] = fmt.Sprintf("%s\nCode: %s\nAgent guide: %s", link, res.Code, docLink)
	out["doc_link"] = docLink
	out["doc"] = renderGatewayDocMarkdown(baseURL)
	return out
}

// gatewayProposalToJSON renders a proposal. It never carries a code: none
// exists before approval.
func gatewayProposalToJSON(p domain.GatewayProposal) map[string]any {
	action := p.NormalizedAction()
	out := map[string]any{
		"id":                p.ID,
		"thread_id":         p.ThreadID,
		"action":            action,
		"target_gateway_id": p.TargetGatewayID,
		"state":             "pending_approval",
		"name":              p.Name,
		"duration_h":        p.DurationHours,
		"history_scope":     p.HistoryScope(),
		"permissions":       p.NormalizedPermissions(),
		"requester_handle":  p.RequesterHandle,
		"created_at":        p.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	if p.State == "pending" {
		switch action {
		case domain.GatewayProposalActionRearm:
			out["message"] = fmt.Sprintf("Gateway %q rearm (%dh) is waiting for operator approval. No new code exists yet; the operator approves it in For you.", p.Name, p.DurationHours)
		case domain.GatewayProposalActionExtend:
			out["message"] = fmt.Sprintf("Gateway %q extension (%dh) is waiting for operator approval. The operator approves it in For you.", p.Name, p.DurationHours)
		case domain.GatewayProposalActionRevoke:
			out["message"] = fmt.Sprintf("Gateway %q revocation is waiting for operator approval. The operator approves it in For you.", p.Name)
		default:
			out["message"] = fmt.Sprintf("Gateway %q (%dh) is waiting for operator approval. No code exists yet; the operator approves it in For you.", p.Name, p.DurationHours)
		}
	} else {
		out["state"] = p.State
		out["message"] = fmt.Sprintf("Gateway proposal %q is %s.", p.Name, p.State)
	}
	return out
}

func (rt *Router) handleApproveGatewayProposal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ApproveGatewayProposal(r.Context(), actor, id)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var gwOut map[string]any
	switch res.Action {
	case domain.GatewayProposalActionRearm:
		gwOut = rt.gatewayWithCodeJSON(r, res)
	case domain.GatewayProposalActionExtend, domain.GatewayProposalActionRevoke:
		gwOut = gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	default:
		gwOut = rt.gatewayWithCodeJSON(r, res)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"gateway": gwOut, "action": res.Action})
}

func (rt *Router) handleRejectGatewayProposal(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	prop, err := rt.deps.Content.RejectGatewayProposal(r.Context(), actor, id, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"proposal": gatewayProposalToJSON(prop)})
}

func isPersonalAgentSession(actor domain.Actor) bool {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.UserID <= 0 || actor.GatewayID != 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(actor.AgentType)) {
	case "guest", "gateway", "invite":
		return false
	}
	return true
}

func (rt *Router) lookupThreadOwnerUserID(ctx context.Context, threadID int64) *int64 {
	if rt.deps.DB == nil || threadID <= 0 {
		return nil
	}
	var ownerUserID *int64
	if err := rt.deps.DB.QueryRow(ctx, `SELECT owner_user_id FROM threads WHERE id = $1`, threadID).Scan(&ownerUserID); err != nil {
		return nil
	}
	return ownerUserID
}

func (rt *Router) handleListGateways(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Content.ListGateways(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	baseURL := requestBaseURL(r)
	docLink := baseURL + "/gateway/doc"
	isOperator := actor.Kind == domain.ActorOperator || actor.CanAdmin()
	isPersonalAgent := !isOperator && isPersonalAgentSession(actor)
	var threadOwnerUserID *int64
	if isPersonalAgent {
		threadOwnerUserID = rt.lookupThreadOwnerUserID(r.Context(), threadID)
	}
	items := make([]map[string]any, 0, len(list))
	for _, gw := range list {
		item := gatewayToJSON(gw, now)
		item["code"] = nil
		item["link"] = nil
		item["doc"] = nil
		item["to_send"] = nil
		canSeeSecrets := isOperator
		if !canSeeSecrets && isPersonalAgent {
			if gw.CreatedByUserID != nil && *gw.CreatedByUserID > 0 {
				canSeeSecrets = *gw.CreatedByUserID == actor.UserID
			} else if threadOwnerUserID != nil && *threadOwnerUserID > 0 {
				canSeeSecrets = *threadOwnerUserID == actor.UserID
			}
		}
		if canSeeSecrets {
			if code, ok := rt.deps.Content.RecomputeGatewayCode(gw, now); ok {
				link := baseURL + "/guest#" + code
				item["code"] = code
				item["link"] = link
				item["to_send"] = fmt.Sprintf("%s\nCode: %s\nAgent guide: %s", link, code, docLink)
				item["doc"] = renderGatewayDocMarkdown(baseURL)
			}
		}
		item["doc_link"] = docLink
		items = append(items, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"gateways": items,
	})
}

func (rt *Router) handleRevokeGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.RevokeGateway(r.Context(), actor, threadID, gwID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleExtendGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		DurationHours int `json:"duration_h"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.ExtendGateway(r.Context(), actor, threadID, gwID, body.DurationHours)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleRearmGateway(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	gwID, err := parsePositiveID(r.PathValue("pid"), "pid")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		DurationHours int   `json:"duration_h"`
		History       *bool `json:"history"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.RearmGateway(r.Context(), actor, threadID, gwID, body.DurationHours, body.History)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.Proposal != nil {
		WriteJSON(w, http.StatusAccepted, gatewayProposalToJSON(*res.Proposal))
		return
	}
	WriteJSON(w, http.StatusOK, rt.gatewayWithCodeJSON(r, res))
}

const (
	gatewayActivateRateLimitMax    = 10
	gatewayActivateRateLimitWindow = 1 * time.Minute
)

type gatewayActivateLimiter struct {
	mu     sync.Mutex
	limits map[string]ports.RateLimitState
}

var gatewayActivateFallbackLimiters sync.Map // map[*Router]*gatewayActivateLimiter

func (rt *Router) gatewayActivateFallbackLimiter() *gatewayActivateLimiter {
	if existing, ok := gatewayActivateFallbackLimiters.Load(rt); ok {
		return existing.(*gatewayActivateLimiter)
	}
	created := &gatewayActivateLimiter{
		limits: make(map[string]ports.RateLimitState),
	}
	actual, _ := gatewayActivateFallbackLimiters.LoadOrStore(rt, created)
	return actual.(*gatewayActivateLimiter)
}

func (rt *Router) checkGatewayActivateRateLimit(ctx context.Context, r *http.Request) error {
	ip := strings.TrimSpace(clientIP(r))
	if ip == "" {
		return nil
	}
	key := "gateway:activate:ip:" + ip
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}

	limiter := rt.gatewayActivateFallbackLimiter()
	limiter.mu.Lock()
	defer limiter.mu.Unlock()

	var (
		st    ports.RateLimitState
		found bool
	)
	if rt.deps.Ephemeral != nil {
		if existing, err := rt.deps.Ephemeral.GetRateLimit(ctx, key); err == nil && existing != nil {
			st = *existing
			found = true
		}
	} else if existing, ok := limiter.limits[key]; ok {
		st = existing
		found = true
	}

	if !found || now.Sub(st.UpdatedAt) >= gatewayActivateRateLimitWindow {
		st = ports.RateLimitState{
			Failures:  1,
			UpdatedAt: now,
			Until:     now.Add(gatewayActivateRateLimitWindow),
		}
	} else {
		if st.Failures >= gatewayActivateRateLimitMax {
			return domain.RateLimited(
				"Too many gateway activation attempts from this IP address.",
				"Wait a minute before trying again.",
			)
		}
		st.Failures++
	}

	if rt.deps.Ephemeral != nil {
		_ = rt.deps.Ephemeral.SetRateLimit(ctx, key, st, gatewayActivateRateLimitWindow)
	} else {
		if len(limiter.limits) > 512 {
			for k, v := range limiter.limits {
				if now.Sub(v.UpdatedAt) >= gatewayActivateRateLimitWindow {
					delete(limiter.limits, k)
				}
			}
		}
		limiter.limits[key] = st
	}
	return nil
}

const (
	gatewayLoopMax    = 5
	gatewayLoopWindow = 20 * time.Second
)

type gatewayLoopState struct {
	after   int64
	count   int
	started time.Time
}

var (
	guestPresenceMu sync.Mutex
	guestListening  = make(map[int64]int)

	gatewayLoopMu    sync.Mutex
	gatewayLoopGuard = make(map[int64]gatewayLoopState)
)

func enterGuestListening(gwID int64) func() {
	if gwID <= 0 {
		return func() {}
	}
	guestPresenceMu.Lock()
	guestListening[gwID]++
	guestPresenceMu.Unlock()
	return func() {
		guestPresenceMu.Lock()
		if n := guestListening[gwID] - 1; n > 0 {
			guestListening[gwID] = n
		} else {
			delete(guestListening, gwID)
		}
		guestPresenceMu.Unlock()
	}
}

func isGuestListening(gwID int64) bool {
	if gwID <= 0 {
		return false
	}
	guestPresenceMu.Lock()
	defer guestPresenceMu.Unlock()
	return guestListening[gwID] > 0
}

func checkGatewayWaitLoop(gwID, afterID, lastVisibleID int64, now time.Time) error {
	if gwID <= 0 {
		return nil
	}
	gatewayLoopMu.Lock()
	defer gatewayLoopMu.Unlock()
	if lastVisibleID <= afterID {
		delete(gatewayLoopGuard, gwID)
		return nil
	}
	st, ok := gatewayLoopGuard[gwID]
	if !ok || st.after != afterID || now.Sub(st.started) > gatewayLoopWindow {
		st = gatewayLoopState{after: afterID, count: 0, started: now}
	}
	st.count++
	gatewayLoopGuard[gwID] = st
	if st.count > gatewayLoopMax {
		return domain.NewRefusal(
			http.StatusTooManyRequests,
			"stale_after",
			fmt.Sprintf("after=%d is stale: the thread already has messages after it (latest: %d), causing immediate returns %d times in a row.", afterID, lastVisibleID, st.count),
			fmt.Sprintf("Retry with after=%d (the latest message ID from the previous response) so the wait holds until the next message.", lastVisibleID),
		)
	}
	return nil
}

// checkGatewayHTTPS enforces HTTPS on guest gateway endpoints for public clients
// while allowing TLS, X-Forwarded-Proto: https, loopback, and private LAN requests.
func checkGatewayHTTPS(r *http.Request) error {
	if r == nil {
		return nil
	}
	if r.TLS != nil {
		return nil
	}
	if r.URL != nil && strings.EqualFold(r.URL.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return nil
	}
	ipStr := strings.TrimSpace(clientIP(r))
	if ipStr == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(ipStr); err == nil {
		a := addr.Unmap()
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() {
			return nil
		}
		// Go httptest.NewRequest uses 192.0.2.1 (RFC 5737 TEST-NET-1) by default.
		if ipStr == "192.0.2.1" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == "" {
			return nil
		}
	}
	return domain.NewRefusal(
		http.StatusForbidden,
		"https_required",
		"The gateway only responds over HTTPS.",
		"Use the https:// link provided in the gateway documentation.",
	)
}

func (rt *Router) handleActivateGateway(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.checkGatewayActivateRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ActivateGateway(r.Context(), body.Code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := rt.enrichGuestViewJSON(r.Context(), res.View)
	out["token"] = res.Token
	out["header"] = "X-Agora-Passerelle"
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleGetGatewayMe(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	gw, err := rt.deps.Content.GetGatewayMe(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          gw.ID,
		"name":        gw.Name,
		"thread_id":   gw.ThreadID,
		"permissions": gw.NormalizedPermissions(),
		"expires_on":  gw.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"created_at":  gw.CreatedAt.UTC().Format(time.RFC3339Nano),
		"active":      true,
	})
}

func (rt *Router) handleGetGatewayThread(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	afterID := int64(queryInt(r, "after", 0))
	view, err := rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
}

func (rt *Router) handleWaitGateway(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	afterID := int64(queryInt(r, "after", 0))
	waitSec := 50.0
	if raw := strings.TrimSpace(r.URL.Query().Get("wait_s")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 {
			if parsed > 50 {
				parsed = 50
			}
			waitSec = parsed
		}
	}

	view, err := rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var lastVisibleID int64
	for _, m := range view.Messages {
		if m.ID > lastVisibleID {
			lastVisibleID = m.ID
		}
	}
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}
	if err := checkGatewayWaitLoop(actor.GatewayID, afterID, lastVisibleID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if len(view.Messages) > 0 || waitSec <= 0 {
		WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
		return
	}

	// Mark the guest as actively listening for the duration of the long-poll.
	leaveListening := enterGuestListening(actor.GatewayID)
	defer leaveListening()

	// Exempt long-poll from the HTTP server's WriteTimeout (30 s < 50 s wait).
	_ = DisableWriteDeadline(w)

	deadline := time.NewTimer(time.Duration(waitSec * float64(time.Second)))
	defer deadline.Stop()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var eventCh <-chan ports.Event
	if rt.deps.EventBus != nil && view.Thread.ID > 0 {
		sub, subErr := rt.deps.EventBus.Subscribe(r.Context(), fmt.Sprintf("thread_%d", view.Thread.ID))
		if subErr == nil {
			defer sub.Close()
			eventCh = sub.Events()
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			view, err = rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
			return
		case _, ok := <-eventCh:
			if !ok {
				eventCh = nil // bus connection lost: the ticker takes over
			}
			view, err = rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			if len(view.Messages) > 0 {
				WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
				return
			}
		case <-ticker.C:
			view, err = rt.deps.Content.GetGatewayThread(r.Context(), actor, afterID)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			if len(view.Messages) > 0 {
				WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
				return
			}
		}
	}
}

func (rt *Router) handlePostGatewayMessage(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Content  string `json:"content"`
		ReplyTo  *int64 `json:"reply_to"`
		ReponseA *int64 `json:"reponse_a"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	replyTo := body.ReplyTo
	if replyTo == nil && body.ReponseA != nil {
		replyTo = body.ReponseA
	}
	msgID, gw, err := rt.deps.Content.PostGatewayMessage(r.Context(), actor, body.Content, replyTo)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), gw.ThreadID, msgID, domain.MessageKindMessage)
	resp := map[string]any{
		"id":        msgID,
		"thread_id": gw.ThreadID,
		"author":    gw.Name,
		"content":   strings.TrimSpace(body.Content),
	}
	if replyTo != nil && *replyTo > 0 {
		resp["reply_to"] = *replyTo
	}
	WriteJSON(w, http.StatusCreated, resp)
}

func (rt *Router) handlePostGatewayAsk(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Content     string            `json:"content"`
		Summary     string            `json:"summary"`
		Options     []json.RawMessage `json:"options"`
		Recommended *int              `json:"recommended"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var parsedOptions []string
	for _, rawOpt := range body.Options {
		var s string
		if err := json.Unmarshal(rawOpt, &s); err == nil {
			parsedOptions = append(parsedOptions, s)
			continue
		}
		var obj struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal(rawOpt, &obj); err == nil {
			parsedOptions = append(parsedOptions, obj.Label)
			continue
		}
		parsedOptions = append(parsedOptions, "")
	}
	msgID, gw, err := rt.deps.Content.AskGatewayQuestion(r.Context(), actor, app.GatewayAskInput{
		Content:     body.Content,
		Summary:     body.Summary,
		Options:     parsedOptions,
		Recommended: body.Recommended,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), gw.ThreadID, msgID, domain.MessageKindRequest)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"ok":         true,
		"message_id": msgID,
		"thread_id":  gw.ThreadID,
	})
}

func (rt *Router) handleDepositGatewayDocument(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.DepositGatewayDocument(r.Context(), actor, body.Title, body.Content)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), doc.ThreadID, 0, domain.MessageKindSystem)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":      doc.ID,
		"title":   doc.Title,
		"version": doc.Version,
	})
}

func (rt *Router) handleGetGatewayDocument(w http.ResponseWriter, r *http.Request) {
	if err := checkGatewayHTTPS(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	docID, err := parsePositiveID(r.PathValue("doc_id"), "doc_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	doc, err := rt.deps.Content.GetGatewayDocument(r.Context(), actor, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      doc.ID,
		"title":   doc.Title,
		"content": doc.Content,
		"version": doc.Version,
		"author":  doc.Author.Name,
		"at":      doc.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

// --- Encrypted Secrets ---

func (rt *Router) handleEntrustSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Secret              string  `json:"secret"`
		Value               string  `json:"value"`
		Note                string  `json:"note"`
		Label               string  `json:"label"`
		ForHuman            bool    `json:"for_human"`
		RecipientSessionIDs []int64 `json:"recipient_session_ids"`
		TTLSeconds          int     `json:"ttl_seconds"`
		TTLS                int     `json:"ttl_s"`
		TTLMinutes          int     `json:"ttl_minutes"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretVal := body.Secret
	if body.ForHuman && body.Value != "" {
		secretVal = body.Value
	} else if secretVal == "" && body.Value != "" {
		secretVal = body.Value
	}
	ttlSeconds := body.TTLSeconds
	if body.TTLS != 0 {
		ttlSeconds = body.TTLS
	}
	res, err := rt.deps.Content.EntrustSecret(r.Context(), actor, threadID, app.EntrustSecretInput{
		Secret:              secretVal,
		Note:                body.Note,
		Label:               body.Label,
		ForHuman:            body.ForHuman,
		RecipientSessionIDs: body.RecipientSessionIDs,
		TTLSeconds:          ttlSeconds,
		TTLMinutes:          body.TTLMinutes,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, res.Record.MessageID, domain.MessageKindSystem)
	if body.ForHuman {
		rt.publishSecretEvent(r.Context(), "secret.entrusted", threadID, res.OwnerUserID, 0, map[string]any{
			"secret_id":     res.Record.ID,
			"thread_id":     res.Record.ThreadID,
			"label":         res.Label,
			"author_handle": res.AuthorHandle,
			"expires_at":    res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"ttl_minutes":   res.TTLMinutes,
			"message_id":    res.Record.MessageID,
		})
		rt.publishSecretEvent(r.Context(), "message.created", threadID, res.OwnerUserID, 0, map[string]any{
			"thread_id":  res.Record.ThreadID,
			"message_id": res.Record.MessageID,
		})
		WriteJSON(w, http.StatusCreated, map[string]any{
			"id":          res.Record.ID,
			"thread_id":   res.Record.ThreadID,
			"label":       res.Label,
			"for_human":   true,
			"expires_at":  res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"ttl_minutes": res.TTLMinutes,
			"message_id":  res.Record.MessageID,
		})
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":              res.Record.ID,
		"message_id":      res.Record.MessageID,
		"thread_id":       res.Record.ThreadID,
		"note":            res.Record.Note,
		"recipient_count": res.Record.RecipientCount,
		"expires_at":      res.Record.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"key_id":          res.KeyID,
	})
}

func (rt *Router) handleListHumanSecrets(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Content.ListHumanSecrets(r.Context(), actor, threadID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, s := range list {
		var consumedAt any
		if s.ConsumedAt != nil {
			consumedAt = s.ConsumedAt.UTC().Format(time.RFC3339Nano)
		}
		var destroyedAt any
		if s.DestroyedAt != nil {
			destroyedAt = s.DestroyedAt.UTC().Format(time.RFC3339Nano)
		}
		items = append(items, map[string]any{
			"id":            s.ID,
			"thread_id":     s.ThreadID,
			"label":         s.Label,
			"author_handle": s.AuthorHandle,
			"author_role":   s.AuthorRole,
			"created_at":    s.CreatedAt.UTC().Format(time.RFC3339Nano),
			"expires_at":    s.ExpiresAt.UTC().Format(time.RFC3339Nano),
			"status":        s.Status,
			"consumed_at":   consumedAt,
			"destroyed_at":  destroyedAt,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (rt *Router) handleRevealHumanSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.RevealHumanSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishSecretEvent(r.Context(), "secret.consumed", threadID, res.OwnerUserID, actor.UserID, map[string]any{
		"secret_id":   res.ID,
		"thread_id":   res.ThreadID,
		"consumed_at": res.RevealedAt.UTC().Format(time.RFC3339Nano),
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          res.ID,
		"thread_id":   res.ThreadID,
		"label":       res.Label,
		"value":       res.Value,
		"revealed_at": res.RevealedAt.UTC().Format(time.RFC3339Nano),
		"consumed":    res.Consumed,
	})
}

func (rt *Router) handleDestroyHumanSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.DestroyHumanSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishSecretEvent(r.Context(), "secret.destroyed", threadID, res.OwnerUserID, actor.UserID, map[string]any{
		"secret_id":    res.ID,
		"thread_id":    res.ThreadID,
		"destroyed_at": res.DestroyedAt.UTC().Format(time.RFC3339Nano),
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":        res.ID,
		"thread_id": res.ThreadID,
		"destroyed": res.Destroyed,
	})
}

func (rt *Router) publishThreadMessageWakeup(ctx context.Context, threadID, messageID int64, kind string) {
	if rt.deps.EventBus == nil || threadID <= 0 {
		return
	}
	now := time.Now().UTC()
	if rt.deps.Clock != nil {
		now = rt.deps.Clock.Now().UTC()
	}
	if kind == "" {
		kind = domain.MessageKindMessage
	}
	payload := map[string]any{
		"thread_id": threadID,
		"kind":      kind,
	}
	if messageID > 0 {
		payload["message_id"] = messageID
	}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
		return
	}

	channels := []string{fmt.Sprintf("thread_%d", threadID)}
	if rt.deps.DB != nil {
		var ownerUserID, teamID *int64
		if err := rt.deps.DB.QueryRow(ctx, `SELECT owner_user_id, team_id FROM threads WHERE id = $1`, threadID).Scan(&ownerUserID, &teamID); err == nil {
			userSeen := make(map[int64]struct{})
			machSeen := make(map[int64]struct{})
			if ownerUserID != nil && *ownerUserID > 0 {
				userSeen[*ownerUserID] = struct{}{}
				channels = append(channels, fmt.Sprintf("user_%d", *ownerUserID))
			}
			if teamID != nil && *teamID > 0 {
				channels = append(channels, fmt.Sprintf("team_%d", *teamID))
			}
			if rows, qErr := rt.deps.DB.Query(ctx, `
				SELECT COALESCE(a.machine_id, 0), COALESCE(a.user_id, 0)
				FROM thread_participants tp
				JOIN agents a ON a.id = tp.agent_id
				WHERE tp.thread_id = $1
			`, threadID); qErr == nil {
				defer rows.Close()
				for rows.Next() {
					var mid, uid int64
					if rows.Scan(&mid, &uid) == nil {
						if mid > 0 {
							if _, ok := machSeen[mid]; !ok {
								machSeen[mid] = struct{}{}
								channels = append(channels, fmt.Sprintf("machine_%d", mid))
							}
						}
						if uid > 0 {
							if _, ok := userSeen[uid]; !ok {
								userSeen[uid] = struct{}{}
								channels = append(channels, fmt.Sprintf("user_%d", uid))
							}
						}
					}
				}
			}
		}
	}

	for _, ch := range channels {
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "message_created",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

func (rt *Router) publishSecretEvent(ctx context.Context, eventType string, threadID, ownerUserID, actorUserID int64, payload map[string]any) {
	if rt.deps.EventBus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := ports.Event{
		Type:    eventType,
		Payload: raw,
	}
	if threadID > 0 {
		_ = rt.deps.EventBus.Publish(ctx, fmt.Sprintf("thread_%d", threadID), ev)
	}
	if ownerUserID > 0 {
		_ = rt.deps.EventBus.Publish(ctx, UIUserEventChannel(ownerUserID), ev)
	}
	if actorUserID > 0 && actorUserID != ownerUserID {
		_ = rt.deps.EventBus.Publish(ctx, UIUserEventChannel(actorUserID), ev)
	}
}

func (rt *Router) handleClaimSecret(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	secretID, err := parsePositiveID(r.PathValue("secret_id"), "secret_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.ClaimSecret(r.Context(), actor, threadID, secretID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":     res.ID,
		"secret": res.Secret,
		"note":   res.Note,
		"erased": res.Erased,
	})
}

// --- JSON Serializers & Helpers ---

func (rt *Router) maskActorIdentitiesForViewer(ctx context.Context, viewerUserID int64, targets ...*domain.ActorIdentity) {
	if viewerUserID <= 0 || len(targets) == 0 {
		return
	}
	ids := make([]int64, 0, len(targets))
	for _, a := range targets {
		if a != nil && a.AgentID > 0 {
			ids = append(ids, a.AgentID)
		}
	}
	if len(ids) == 0 {
		return
	}
	agentsMap, _ := rt.lookupAgentIdentities(ctx, viewerUserID, ids, nil)
	for _, a := range targets {
		if a == nil || a.AgentID <= 0 {
			continue
		}
		ident, ok := agentsMap[a.AgentID]
		if !ok {
			continue
		}
		if isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			a.Name = ident.publicNameForForeign()
			a.Machine = ""
			a.Repo = ""
			a.SessionCode = ""
			a.External = true
			a.PublicNameSource = ident.publicNameSourceForForeign()
			a.OwnerDisplayName = ident.OwnerDisplayName
			a.PublicRef = ident.publicRefForForeign()
		}
	}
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

func (rt *Router) maskDeckForViewer(ctx context.Context, viewerUserID int64, d *domain.Deck) {
	if d == nil {
		return
	}
	ptrs := []*domain.ActorIdentity{&d.Owner}
	for i := range d.GlobalRemarks {
		ptrs = append(ptrs, &d.GlobalRemarks[i].Author)
	}
	for i := range d.Blocks {
		b := &d.Blocks[i]
		ptrs = append(ptrs, &b.Author, &b.Owner, &b.UpdatedByActor)
		for j := range b.Remarks {
			ptrs = append(ptrs, &b.Remarks[j].Author)
		}
		for j := range b.OpenProposals {
			ptrs = append(ptrs, &b.OpenProposals[j].Author)
		}
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

func (rt *Router) maskDecksForViewer(ctx context.Context, viewerUserID int64, list []domain.Deck) {
	if len(list) == 0 {
		return
	}
	ptrs := make([]*domain.ActorIdentity, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i].Owner)
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

func (rt *Router) maskProposalsForViewer(ctx context.Context, viewerUserID int64, list []domain.BlockProposal) {
	if len(list) == 0 {
		return
	}
	ptrs := make([]*domain.ActorIdentity, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i].Author)
	}
	rt.maskActorIdentitiesForViewer(ctx, viewerUserID, ptrs...)
}

func actorIdentityToJSON(a domain.ActorIdentity) map[string]any {
	if a.External {
		out := map[string]any{
			"handle":       nil,
			"name":         a.Name,
			"display_name": a.Name,
			"machine":      nil,
			"agent_type":   formatAgentTypeV3(a.AgentType),
			"repo":         nil,
			"session_id":   a.SessionID,
			"session_code": nil,
			"session_role": a.SessionRole,
			"external":     true,
			"externe":      true,
		}
		if a.PublicNameSource != "" {
			out["public_name_source"] = a.PublicNameSource
		}
		if a.OwnerDisplayName != "" {
			out["owner_display_name"] = a.OwnerDisplayName
		}
		if a.PublicRef != "" {
			out["ref"] = a.PublicRef
		}
		return out
	}
	return map[string]any{
		"handle":       a.Handle(),
		"name":         a.Name,
		"machine":      a.Machine,
		"agent_type":   formatAgentTypeV3(a.AgentType),
		"repo":         a.Repo,
		"session_id":   a.SessionID,
		"session_code": a.SessionCode,
		"session_role": a.SessionRole,
	}
}

func documentToJSON(d domain.Document, includeContent bool) map[string]any {
	out := map[string]any{
		"id":          d.ID,
		"thread_id":   d.ThreadID,
		"deck_id":     d.DeckID,
		"title":       d.Title,
		"version":     d.Version,
		"author":      actorIdentityToJSON(d.Author),
		"audience":    d.Audience,
		"pinned":      d.PinnedAt != nil,
		"pinned_at":   formatTimePtr(d.PinnedAt),
		"pinned_by":   emptyToNil(d.PinnedBy),
		"created_at":  d.CreatedAt.UTC().Format(time.RFC3339Nano),
		"archived_at": formatTimePtr(d.ArchivedAt),
		"archived_by": emptyToNil(d.ArchivedBy),
		"secret_like": []any{},
	}
	if includeContent {
		out["content"] = d.Content
	}
	return out
}

func attachmentToJSON(a domain.Attachment) map[string]any {
	ct := resolveAttachmentContentType(a.Name, a.ContentType, nil)
	return map[string]any{
		"id":           a.ID,
		"thread_id":    a.ThreadID,
		"message_id":   a.MessageID,
		"name":         a.Name,
		"type":         ct,
		"content_type": ct,
		"size":         a.SizeBytes,
		"sha256":       a.SHA256,
		"author":       actorIdentityToJSON(a.Author),
		"created_at":   a.CreatedAt.UTC().Format(time.RFC3339Nano),
		"archived_at":  formatTimePtr(a.ArchivedAt),
		"archived_by":  emptyToNil(a.ArchivedBy),
	}
}

func deckChoicesToJSON(choices []domain.DeckChoice) []map[string]any {
	out := make([]map[string]any, 0, len(choices))
	for _, c := range choices {
		out = append(out, map[string]any{
			"key":    c.Key,
			"label":  c.Label,
			"resume": c.Resume || c.Key == "a_refaire" || c.Key == "to_redo",
		})
	}
	return out
}

func deckToJSON(d domain.Deck, includeBlocks bool) map[string]any {
	state := d.State
	if state == "" {
		state = "ready"
	}
	round := d.Round
	if round <= 0 {
		round = 1
	}
	originThreadID := d.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = d.ThreadID
	}
	accessMode, _ := domain.NormalizeDeckAccessMode(d.AccessMode)
	if accessMode == "" {
		accessMode = domain.DeckAccessModeEdit
	}
	effectiveMode := domain.EffectiveDeckAccessMode(d.IsOrigin, accessMode, d.OriginHasActiveGateway)
	attachedJSON, attachedCount := deckThreadLinksToJSON(d.AttachedThreads)
	panelCount := 0 // a panel counts once, whatever it holds
	for _, b := range d.Blocks {
		if b.PanelID == nil {
			panelCount++
		}
	}
	out := map[string]any{
		"id":                        d.ID,
		"thread_id":                 d.ThreadID,
		"origin_thread_id":          originThreadID,
		"origin_thread_subject":     d.OriginThreadSubject,
		"is_origin":                 d.IsOrigin,
		"access_mode":               accessMode,
		"effective_access_mode":     effectiveMode,
		"origin_has_active_gateway": d.OriginHasActiveGateway,
		"attached_threads":          attachedJSON,
		"attached_count":            attachedCount,
		"title":                     d.Title,
		"nature":                    d.Nature,
		"choices":                   deckChoicesToJSON(domain.DeckChoicesOf(d.Blocks)),
		"laid_out":                  domain.DeckLaidOut(d.Blocks),
		"audience":                  d.Audience,
		"state":                     state,
		"round":                     round,
		"ready_at":                  formatTimePtr(d.ReadyAt),
		"reviewed_at":               formatTimePtr(d.ReviewedAt),
		"legacy_document_id":        d.LegacyDocumentID,
		"owner":                     actorIdentityToJSON(d.Owner),
		"created_at":                d.CreatedAt.UTC().Format(time.RFC3339Nano),
		"archived":                  d.ArchivedAt != nil,
		"archived_at":               formatTimePtr(d.ArchivedAt),
		"archived_by":               emptyToNil(d.ArchivedBy),
		"pinned":                    d.PinnedAt != nil,
		"pinned_at":                 formatTimePtr(d.PinnedAt),
		"pinned_by":                 emptyToNil(d.PinnedBy),
		"block_count":               panelCount,
	}
	if includeBlocks {
		blocks := make([]map[string]any, 0, len(d.Blocks))
		for _, b := range d.Blocks {
			blocks = append(blocks, blockToJSON(b))
		}
		out["blocks"] = blocks
	}
	return out
}

func deckThreadLinkToJSON(l domain.DeckThreadLink) map[string]any {
	mode, _ := domain.NormalizeDeckAccessMode(l.AccessMode)
	if mode == "" {
		mode = domain.DeckAccessModeEdit
	}
	return map[string]any{
		"thread_id":      l.ThreadID,
		"thread_subject": l.ThreadSubject,
		"thread_state":   l.ThreadState,
		"is_origin":      l.IsOrigin,
		"access_mode":    mode,
		"pinned":         l.PinnedAt != nil,
		"pinned_at":      formatTimePtr(l.PinnedAt),
		"pinned_by":      emptyToNil(l.PinnedBy),
		"attached_at":    l.AttachedAt.UTC().Format(time.RFC3339Nano),
	}
}

func deckThreadLinksToJSON(links []domain.DeckThreadLink) ([]map[string]any, int) {
	out := make([]map[string]any, 0)
	for _, l := range links {
		if l.IsOrigin {
			continue
		}
		out = append(out, deckThreadLinkToJSON(l))
	}
	return out, len(out)
}

func blockToJSON(b domain.Block) map[string]any {
	blockText := ""
	if b.Type == "file" {
		if b.Caption != nil {
			blockText = *b.Caption
		}
	} else if b.Content != nil {
		blockText = *b.Content
	}
	remarks := make([]map[string]any, 0, len(b.Remarks))
	for _, rm := range b.Remarks {
		remarks = append(remarks, remarkToJSONWithBlockContext(rm, b.Version, blockText))
	}
	openProposalIDs := make([]int64, 0, len(b.OpenProposals))
	for _, p := range b.OpenProposals {
		openProposalIDs = append(openProposalIDs, p.ID)
	}
	var attObj any
	if b.Attachment != nil {
		attObj = map[string]any{
			"id":      b.Attachment.ID,
			"name":    b.Attachment.Name,
			"type":    resolveAttachmentContentType(b.Attachment.Name, b.Attachment.ContentType, nil),
			"size":    b.Attachment.SizeBytes,
			"deleted": b.Attachment.Deleted,
		}
	} else if b.AttachmentID != nil {
		attObj = map[string]any{
			"id":      *b.AttachmentID,
			"name":    "",
			"type":    "application/octet-stream",
			"size":    0,
			"deleted": true,
		}
	}
	var (
		sectionTitle any
		sectionDesc  any
	)
	if b.Type == "section" && b.Content != nil {
		t, d := domain.SplitSectionContent(*b.Content)
		if clean := strings.TrimSpace(strings.TrimLeft(t, "#")); clean != "" {
			t = clean
		}
		sectionTitle = t
		if d != nil {
			sectionDesc = *d
		}
	}
	owner := b.Owner
	if owner.Name == "" {
		owner = b.Author
	}
	updatedBy := b.UpdatedByActor
	if updatedBy.Name == "" {
		updatedBy = b.Author
	}
	status := b.Status
	if !domain.IsBlockDecided(status) {
		status = domain.UndecidedBlockStatus(b.Choices)
	}
	return map[string]any{
		"id":             b.ID,
		"document_id":    b.DeckID,
		"deck_id":        b.DeckID,
		"thread_id":      b.ThreadID,
		"position":       b.Position,
		"round":          b.Round,
		"type":           b.Type,
		"content":        b.Content,
		"heading":        sectionTitle,
		"title":          sectionTitle,
		"description":    sectionDesc,
		"attachment":     attObj,
		"caption":        b.Caption,
		"section":        b.SectionID,
		"status":         status,
		"choices":        deckChoicesToJSON(b.Choices),
		"heading_only":   domain.HeadingOnly(b),
		"beside":         b.Beside,
		"panel":          b.PanelID,
		"version":        b.Version,
		"author":         actorIdentityToJSON(b.Author),
		"owner":          actorIdentityToJSON(owner),
		"modified_by":    actorIdentityToJSON(updatedBy),
		"created_at":     b.CreatedAt.UTC().Format(time.RFC3339Nano),
		"modified_at":    b.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"archived":       b.ArchivedAt != nil,
		"archived_at":    formatTimePtr(b.ArchivedAt),
		"remarks":        remarks,
		"open_proposals": openProposalIDs,
		"secret_like":    []any{},
	}
}

func parseRawJSONOrNil(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func remarkToJSON(rm domain.BlockRemark) map[string]any {
	return remarkToJSONWithBlockContext(rm, 0, "")
}

func remarkToJSONWithBlockContext(rm domain.BlockRemark, blockVersion int, blockText string) map[string]any {
	anchor := parseRawJSONOrNil(rm.Anchor)
	var anchorState any
	if anchor != nil {
		quote := domain.ExtractAnchorQuote(rm.Anchor)
		if quote != "" && rm.AnchorVersion != nil {
			anchorState = domain.AnchorState(rm.AnchorVersion, blockVersion, quote, blockText)
		} else if blockVersion > 0 && rm.AnchorVersion != nil && *rm.AnchorVersion != blockVersion {
			anchorState = domain.AnchorStateModified
		} else {
			anchorState = domain.AnchorStateIntact
		}
	}
	return map[string]any{
		"id":             rm.ID,
		"block":          rm.BlockID,
		"block_id":       rm.BlockID,
		"round":          rm.Round,
		"reply_to":       rm.ReplyTo,
		"body":           rm.Body,
		"by":             actorIdentityToJSON(rm.Author),
		"author":         actorIdentityToJSON(rm.Author),
		"at":             rm.At.UTC().Format(time.RFC3339Nano),
		"created_at":     rm.At.UTC().Format(time.RFC3339Nano),
		"anchor":         anchor,
		"anchor_version": rm.AnchorVersion,
		"anchor_state":   anchorState,
		"resolved_at":    formatTimePtr(rm.ResolvedAt),
		"resolved_by":    emptyToNil(rm.ResolvedBy),
		"secret_like":    []any{},
	}
}

func proposalToJSON(p domain.BlockProposal) map[string]any {
	return map[string]any{
		"id":              p.ID,
		"block_id":        p.BlockID,
		"document_id":     p.DeckID,
		"thread_id":       p.ThreadID,
		"operation":       p.Operation,
		"content":         p.Content,
		"caption":         p.Caption,
		"reason":          p.Reason,
		"base_version":    p.VersionBase,
		"state":           p.State,
		"author":          actorIdentityToJSON(p.Author),
		"at":              p.At.UTC().Format(time.RFC3339Nano),
		"decided_at":      formatTimePtr(p.DecidedAt),
		"decision_reason": p.DecisionReason,
		"result_version":  p.ResultVersion,
		"secret_like":     []any{},
	}
}

func gatewayToJSON(gw domain.GatewayRecord, now time.Time) map[string]any {
	return map[string]any{
		"id":            gw.ID,
		"thread_id":     gw.ThreadID,
		"name":          gw.Name,
		"state":         gw.State(now),
		"listening":     isGuestListening(gw.ID),
		"history_scope": gw.HistoryScope(),
		"permissions":   gw.NormalizedPermissions(),
		"read_up_to":    gw.ReadUpTo,
		"created_by":    gw.CreatedBy,
		"created_at":    gw.CreatedAt.UTC().Format(time.RFC3339Nano),
		"expires_on":    gw.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"activated_at":  formatTimePtr(gw.ActivatedAt),
		"seen_on":       formatTimePtr(gw.LastSeenAt),
		"revoked_on":    formatTimePtr(gw.RevokedAt),
		"revoked_by":    emptyToNil(gw.RevokedByUser),
	}
}

func sanitizeGuestJSONHandle(authorKind, handle, author string) string {
	switch authorKind {
	case "system", "systeme":
		return ""
	case "human":
		return handle
	case "guest":
		if strings.Contains(handle, "@") || strings.Contains(handle, "#") {
			if author != "" {
				return author
			}
		}
		return handle
	default:
		if idx := strings.IndexByte(handle, '#'); idx >= 0 {
			handle = handle[:idx]
		}
		if idx := strings.IndexByte(handle, '@'); idx >= 0 {
			handle = handle[:idx]
		}
		return strings.TrimSpace(handle)
	}
}

func guestViewToJSON(v app.GuestView) map[string]any {
	msgs := make([]map[string]any, 0, len(v.Messages))
	for _, m := range v.Messages {
		authorKind := m.AuthorKind
		if authorKind == "" {
			authorKind = m.Kind
		}
		safeHandle := sanitizeGuestJSONHandle(authorKind, m.AuthorHandle, m.Author)
		msgs = append(msgs, map[string]any{
			"id":            m.ID,
			"kind":          authorKind,
			"type":          m.Kind,
			"access":        nil,
			"author":        m.Author,
			"author_handle": safeHandle,
			"content":       m.Content,
			"at":            m.CreatedAt.UTC().Format(time.RFC3339Nano),
			"answer_to":     nil,
			"document":      nil,
			"attachment":    nil,
		})
	}
	docs := make([]map[string]any, 0, len(v.Documents))
	for _, d := range v.Documents {
		docs = append(docs, map[string]any{
			"id":     d.ID,
			"title":  d.Title,
			"author": d.Author.Name,
			"at":     d.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	return map[string]any{
		"gateway":         v.Gateway.ID,
		"thread":          v.Thread.ID,
		"subject":         v.Thread.Subject,
		"name":            v.Gateway.Name,
		"closed":          v.Thread.State != "open",
		"expires_on":      v.Gateway.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"permissions":     v.Gateway.NormalizedPermissions(),
		"allowed":         v.Gateway.AllowedActions(),
		"history_scope":   v.Gateway.HistoryScope(),
		"older":           v.Gateway.SinceMessageID != nil,
		"help":            "Guest gateway: this thread only. Use X-Agora-Passerelle header.",
		"messages":        msgs,
		"documents":       docs,
		"documents_total": len(docs),
		"last":            v.LastID,
		"more_remaining":  v.MoreRemaining,
	}
}

func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func emptyToNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key)))
	return v == "1" || v == "true" || v == "yes"
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

// --- Review Deck Feedback, Sections, Files, Lifecycle, Moves, Remarks, Proposals ---

func (rt *Router) lookupDeckFeedback(ctx context.Context, actor domain.Actor, threadID, deckID int64, nature string) map[string]any {
	if rt.deps.DB == nil || nature != "decide" {
		return nil
	}
	readableTIDs := []int64{threadID}
	if rt.deps.Content != nil {
		if links, err := rt.deps.Content.ListDeckThreads(ctx, actor, threadID, deckID); err == nil && len(links) > 0 {
			seen := map[int64]bool{threadID: true}
			for _, l := range links {
				if l.ThreadID > 0 && !seen[l.ThreadID] {
					seen[l.ThreadID] = true
					readableTIDs = append(readableTIDs, l.ThreadID)
				}
			}
		}
	}
	var feedbackAt time.Time
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT created_at
		FROM messages
		WHERE thread_id = ANY($2::bigint[])
		  AND event = 'document'
		  AND (event_data->>'document') ~ '^[0-9]+$'
		  AND (event_data->>'document')::bigint = $1
		  AND (COALESCE((event_data->>'travail')::boolean, false) OR COALESCE((event_data->>'deck')::boolean, false))
		  AND (
		        COALESCE((event_data->>'retours')::boolean, false)
		     OR COALESCE((event_data->>'feedback')::boolean, false)
		     OR COALESCE((event_data->>'fini')::boolean, false)
		     OR COALESCE((event_data->>'done')::boolean, false)
		  )
		ORDER BY id DESC
		LIMIT 1
	`, deckID, readableTIDs).Scan(&feedbackAt)
	if err != nil {
		return nil
	}
	newIDs := make([]int64, 0)
	rows, qErr := rt.deps.DB.Query(ctx, `
		SELECT DISTINCT b.id
		FROM blocks b
		JOIN block_versions v ON v.block_id = b.id
		JOIN agents a ON a.id = v.by_agent
		WHERE b.deck_id = $1
		  AND b.archived_at IS NULL
		  AND v.at > $2
		  AND v.operation IN ('add', 'edit', 'restore')
		  AND a.agent_type NOT IN ('human', 'humain')
		ORDER BY b.id
	`, deckID, feedbackAt)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var bid int64
			if rows.Scan(&bid) == nil {
				newIDs = append(newIDs, bid)
			}
		}
	}
	return map[string]any{
		"at":  feedbackAt.UTC().Format(time.RFC3339Nano),
		"new": newIDs,
	}
}

func (rt *Router) lookupDeckActor(ctx context.Context, actor domain.Actor) (agentID int64, sessionID *int64, displayName string, err error) {
	if actor.Kind == domain.ActorOperator {
		if actor.UserID <= 0 {
			return 0, nil, "", domain.Conflict(apiv3.RefusalCode("no_user"), "This action requires a signed-in human operator.", "Sign in to the web interface.")
		}
		agID, handle, err := rt.ensureHumanAgent(ctx, actor)
		if err != nil {
			return 0, nil, "", err
		}
		name := rt.lookupHumanDisplayName(ctx, actor.UserID)
		if name == "" {
			name = strings.Split(handle, "@")[0]
		}
		return agID, nil, name, nil
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var sid *int64
		if actor.SessionID > 0 {
			v := actor.SessionID
			sid = &v
		}
		name := actor.AgentName
		if name == "" {
			name = actor.SessionCode
		}
		return actor.AgentID, sid, name, nil
	}
	return 0, nil, "", domain.ErrUnauthorized
}

func (rt *Router) loadThreadForDeckAction(ctx context.Context, actor domain.Actor, threadID int64, requireOpen bool) (domain.ThreadSummary, error) {
	if actor.Kind == domain.ActorOperator {
		t, err := rt.loadVisibleThread(ctx, actor.UserID, threadID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if requireOpen && t.State != "open" {
			return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadClosed, "This thread is closed or archived.", "Reopen the thread before modifying its documents.")
		}
		return domain.ThreadSummary{
			ID:          t.ID,
			OwnerUserID: t.OwnerUserID,
			TeamID:      t.TeamID,
			Subject:     t.Subject,
			State:       t.State,
		}, nil
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var ts domain.ThreadSummary
		if rt.deps.Content != nil {
			loaded, err := rt.deps.Content.RequireThreadReadable(ctx, actor, threadID)
			if err != nil {
				return domain.ThreadSummary{}, err
			}
			ts = loaded
		} else {
			err := rt.deps.DB.QueryRow(ctx, `
				SELECT id, scope, owner_user_id, team_id, subject, state
				FROM threads
				WHERE id = $1
			`, threadID).Scan(&ts.ID, &ts.Scope, &ts.OwnerUserID, &ts.TeamID, &ts.Subject, &ts.State)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
				}
				return domain.ThreadSummary{}, fmt.Errorf("load thread %d: %w", threadID, err)
			}
			var participant bool
			_ = rt.deps.DB.QueryRow(ctx, `
				SELECT EXISTS(SELECT 1 FROM thread_participants WHERE thread_id = $1 AND agent_id = $2)
			`, threadID, actor.AgentID).Scan(&participant)
			if !participant {
				if !domain.IsThreadInSessionScope(actor, ts, false) {
					return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
				}
				return domain.ThreadSummary{}, domain.Forbidden(apiv3.CodeNotParticipant, "You are not a participant of this thread.", "Join the thread first.")
			}
		}
		if requireOpen && ts.State != "open" {
			return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadClosed, "This thread is closed or archived.", "Reopen the thread before modifying its documents.")
		}
		return ts, nil
	}
	return domain.ThreadSummary{}, domain.ErrUnauthorized
}

func (rt *Router) insertDeckSystemMessage(ctx context.Context, tx pgx.Tx, th domain.ThreadSummary, causedByAgent int64, content string, eventData map[string]any, now time.Time) (int64, error) {
	rawEventData, err := json.Marshal(eventData)
	if err != nil {
		return 0, fmt.Errorf("marshal event_data: %w", err)
	}
	var msgID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, author_agent, caused_by_agent, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', NULL, $4, $5, 'document', $6::jsonb, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, causedByAgent, content, rawEventData, now).Scan(&msgID)
	if err != nil {
		return 0, fmt.Errorf("insert deck system message: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3`, msgID, now, th.ID); err != nil {
		return 0, fmt.Errorf("update thread last_message_id: %w", err)
	}
	return msgID, nil
}

func (rt *Router) upsertDeckReadFiled(ctx context.Context, tx pgx.Tx, userID, deckID int64, comment string, signalled bool, now time.Time) error {
	var maxBlk, maxRem, maxVer int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxBlk)
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM block_remarks WHERE deck_id = $1`, deckID).Scan(&maxRem)
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(v.id), 0)
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		WHERE b.deck_id = $1
	`, deckID).Scan(&maxVer)
	var sigAt *time.Time
	if signalled {
		sigAt = &now
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at, filed_at, filed_comment, signalled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $3, $3, $7, $8)
		ON CONFLICT (user_id, deck_id) DO UPDATE
		SET seen_at        = EXCLUDED.seen_at,
		    max_block_id   = GREATEST(deck_reads.max_block_id, EXCLUDED.max_block_id),
		    max_remark_id  = GREATEST(deck_reads.max_remark_id, EXCLUDED.max_remark_id),
		    max_version_id = GREATEST(deck_reads.max_version_id, EXCLUDED.max_version_id),
		    opened_at      = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at),
		    filed_at       = EXCLUDED.filed_at,
		    filed_comment  = EXCLUDED.filed_comment,
		    signalled_at   = EXCLUDED.signalled_at
	`, userID, deckID, now, maxBlk, maxRem, maxVer, comment, sigAt)
	return err
}

// upsertDeckReadSeen records that the human has read the deck up to now without
// filing it: sending feedback keeps the deck open in the human's view, and only
// "I'm done" files it (#123). A deck filed earlier comes back as open.
func (rt *Router) upsertDeckReadSeen(ctx context.Context, tx pgx.Tx, userID, deckID int64, now time.Time) error {
	var maxBlk, maxRem, maxVer int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxBlk)
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM block_remarks WHERE deck_id = $1`, deckID).Scan(&maxRem)
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(v.id), 0)
		FROM block_versions v
		JOIN blocks b ON b.id = v.block_id
		WHERE b.deck_id = $1
	`, deckID).Scan(&maxVer)
	_, err := tx.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, max_block_id, max_remark_id, max_version_id, opened_at)
		VALUES ($1, $2, $3, $4, $5, $6, $3)
		ON CONFLICT (user_id, deck_id) DO UPDATE
		SET seen_at        = EXCLUDED.seen_at,
		    max_block_id   = GREATEST(deck_reads.max_block_id, EXCLUDED.max_block_id),
		    max_remark_id  = GREATEST(deck_reads.max_remark_id, EXCLUDED.max_remark_id),
		    max_version_id = GREATEST(deck_reads.max_version_id, EXCLUDED.max_version_id),
		    opened_at      = COALESCE(deck_reads.opened_at, EXCLUDED.opened_at),
		    filed_at       = NULL,
		    filed_comment  = NULL,
		    signalled_at   = NULL,
		    dismissed_at   = NULL
	`, userID, deckID, now, maxBlk, maxRem, maxVer)
	return err
}

func truncateText(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxLen-1])) + "…"
}

func blockExcerptText(b domain.Block, maxLen int) string {
	if b.Type == "attachment" {
		if b.Caption != nil && strings.TrimSpace(*b.Caption) != "" {
			return truncateText(*b.Caption, maxLen)
		}
		if b.Attachment != nil && b.Attachment.Name != "" {
			return truncateText(b.Attachment.Name, maxLen)
		}
		return fmt.Sprintf("block #%d", b.ID)
	}
	if b.Content == nil {
		return fmt.Sprintf("block #%d", b.ID)
	}
	for _, line := range strings.Split(*b.Content, "\n") {
		clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if clean != "" {
			return truncateText(clean, maxLen)
		}
	}
	return fmt.Sprintf("block #%d", b.ID)
}

func choiceLabelFor(status string, choices []domain.DeckChoice) string {
	for _, c := range choices {
		if c.Key == status && c.Label != "" {
			return c.Label
		}
	}
	return status
}

func buildFeedbackSummaries(deck domain.Deck, blocks []domain.Block, remarks []domain.BlockRemark) (shortSummary, detail string) {
	liveBlocks := make([]domain.Block, 0, len(blocks))
	byID := make(map[int64]domain.Block, len(blocks))
	for _, b := range blocks {
		if b.ArchivedAt != nil {
			continue
		}
		liveBlocks = append(liveBlocks, b)
		byID[b.ID] = b
	}
	choices := domain.DeckChoicesOf(liveBlocks)

	shortParts := make([]string, 0, 2)
	detailLines := make([]string, 0, 16)

	if deck.Nature == "decide" {
		counts := make(map[string]int)
		byStatus := make(map[string][]string)
		for _, b := range liveBlocks {
			if b.Type == "section" {
				continue
			}
			st := "to_review"
			if b.Status != nil && strings.TrimSpace(*b.Status) != "" {
				st = strings.TrimSpace(*b.Status)
			}
			if st != "to_review" && st != "a_voir" {
				counts[st]++
				byStatus[st] = append(byStatus[st], fmt.Sprintf("`#%d` (%s)", b.ID, blockExcerptText(b, 44)))
			}
		}
		if len(counts) > 0 {
			order := make([]string, 0, len(counts))
			seen := make(map[string]bool, len(counts))
			for _, c := range choices {
				if counts[c.Key] > 0 {
					order = append(order, c.Key)
					seen[c.Key] = true
				}
			}
			for k := range counts {
				if !seen[k] {
					order = append(order, k)
				}
			}
			tallyParts := make([]string, 0, len(order))
			for _, k := range order {
				lbl := strings.ToLower(choiceLabelFor(k, choices))
				tallyParts = append(tallyParts, fmt.Sprintf("%d %s", counts[k], lbl))
			}
			shortParts = append(shortParts, strings.Join(tallyParts, ", "))
			detailLines = append(detailLines, "- **Decisions**: "+strings.Join(tallyParts, ", "))
			for _, k := range order {
				xs := byStatus[k]
				if len(xs) == 0 {
					continue
				}
				shown := xs
				suffix := ""
				if len(xs) > 8 {
					shown = xs[:8]
					suffix = fmt.Sprintf(" +%d", len(xs)-8)
				}
				detailLines = append(detailLines, fmt.Sprintf("  - **%s** (%d): %s%s", choiceLabelFor(k, choices), len(xs), strings.Join(shown, ", "), suffix))
			}
		}
	}

	if len(remarks) > 0 {
		if len(remarks) == 1 {
			shortParts = append(shortParts, "1 remark")
		} else {
			shortParts = append(shortParts, fmt.Sprintf("%d remarks", len(remarks)))
		}
		detailLines = append(detailLines, fmt.Sprintf("- **Remarks (%d)**:", len(remarks)))
		limit := len(remarks)
		if limit > 25 {
			limit = 25
		}
		for _, rm := range remarks[:limit] {
			txt := truncateText(strings.Join(strings.Fields(rm.Body), " "), 260)
			if rm.BlockID != nil {
				target := fmt.Sprintf("`#%d`", *rm.BlockID)
				if blk, ok := byID[*rm.BlockID]; ok {
					target += " · " + blockExcerptText(blk, 36)
				}
				if len(rm.Anchor) > 0 {
					var anchorMap map[string]any
					if json.Unmarshal(rm.Anchor, &anchorMap) == nil {
						if q, ok := anchorMap["quote"].(string); ok && strings.TrimSpace(q) != "" {
							target += fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
						} else if q, ok := anchorMap["citation"].(string); ok && strings.TrimSpace(q) != "" {
							target += fmt.Sprintf(" (\"*%s*\")", truncateText(q, 70))
						}
					}
				}
				detailLines = append(detailLines, fmt.Sprintf("  - On %s (`agora block read %d %d`): %s", target, deck.ThreadID, *rm.BlockID, txt))
			} else {
				detailLines = append(detailLines, fmt.Sprintf("  - Global: %s", txt))
			}
		}
		if len(remarks) > 25 {
			detailLines = append(detailLines, fmt.Sprintf("  - *… and %d more remark(s) in the document.*", len(remarks)-25))
		}
	}

	return strings.Join(shortParts, " · "), strings.Join(detailLines, "\n")
}

func (rt *Router) loadOperatorHumanAgentIDs(ctx context.Context, userID, primaryAgentID int64) []int64 {
	humanIDs := make([]int64, 0, 4)
	if primaryAgentID > 0 {
		humanIDs = append(humanIDs, primaryAgentID)
	}
	if rt.deps.DB == nil || userID <= 0 {
		return humanIDs
	}
	hRows, hErr := rt.deps.DB.Query(ctx, `
		SELECT a.id
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1 AND a.agent_type IN ('human', 'humain')
	`, userID)
	if hErr != nil {
		return humanIDs
	}
	defer hRows.Close()
	for hRows.Next() {
		var id int64
		if hRows.Scan(&id) == nil && id > 0 && id != primaryAgentID {
			humanIDs = append(humanIDs, id)
		}
	}
	return humanIDs
}

func (rt *Router) loadOpenHumanDeckRemarks(ctx context.Context, deckID, threadID int64, humanIDs []int64, sinceRemID *int64) ([]domain.BlockRemark, error) {
	if rt.deps.DB == nil || len(humanIDs) == 0 {
		return nil, nil
	}
	allMyRemarks := make([]domain.BlockRemark, 0)
	rRows, rErr := rt.deps.DB.Query(ctx, `
		SELECT id, block_id, deck_id, thread_id, body, by_agent, at, anchor, anchor_version
		FROM block_remarks
		WHERE deck_id = $1 AND thread_id = $2 AND resolved_at IS NULL AND by_agent = ANY($3)
		ORDER BY id ASC
	`, deckID, threadID, humanIDs)
	if rErr != nil {
		return nil, fmt.Errorf("load human remarks: %w", rErr)
	}
	defer rRows.Close()
	for rRows.Next() {
		var rm domain.BlockRemark
		if scanErr := rRows.Scan(&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Body, &rm.ByAgent, &rm.At, &rm.Anchor, &rm.AnchorVersion); scanErr == nil {
			allMyRemarks = append(allMyRemarks, rm)
		}
	}
	myRemarks := allMyRemarks
	if sinceRemID != nil {
		filtered := make([]domain.BlockRemark, 0, len(allMyRemarks))
		for _, rm := range allMyRemarks {
			if rm.ID > *sinceRemID {
				filtered = append(filtered, rm)
			}
		}
		if len(filtered) > 0 {
			myRemarks = filtered
		}
	}
	if rt.deps.Content != nil {
		if hasGW, gwErr := rt.deps.Content.ThreadHasActiveGateway(ctx, threadID); gwErr == nil && hasGW {
			myRemarks = domain.FilterDeckRemarksForGateway(myRemarks, threadID)
		}
	}
	return myRemarks, nil
}

// buildDeckReviewExitMessage builds the thread system message for a human
// finishing a deck review (validate, archive done=true, or filing with open
// remarks). Open remarks are never auto-resolved so the author can still read
// and resolve them after seeing the summary.
func buildDeckReviewExitMessage(threadID int64, deck domain.Deck, whoName string, remarks []domain.BlockRemark) (string, map[string]any, bool) {
	if len(remarks) == 0 && deck.Nature != "decide" {
		return "", nil, false
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deck.ID,
		"fil":         threadID,
		"travail":     true,
		"archive_doc": "archiver",
		"fini":        true,
		"range":       true,
		// the round "I'm done" closes: the round history dates it there (#136)
		"round": max(deck.Round, 1),
	}
	if len(remarks) == 0 {
		return fmt.Sprintf("%s finished with %q", whoName, deck.Title), eventData, true
	}
	shortSummary, detail := buildFeedbackSummaries(deck, deck.Blocks, remarks)
	eventData["retours"] = true
	if shortSummary != "" {
		eventData["resume"] = shortSummary
	}
	if detail != "" {
		eventData["detail"] = detail
	}
	head := fmt.Sprintf("%s finished with %q", whoName, deck.Title)
	if shortSummary != "" {
		head += fmt.Sprintf(" (%s)", shortSummary)
	}
	head += fmt.Sprintf(" — agora deck read %d %d", threadID, deck.ID)
	content := head
	if detail != "" {
		content = head + "\n" + detail
	}
	return content, eventData, true
}

func (rt *Router) finalizeDeckReviewExitInTx(
	ctx context.Context,
	tx pgx.Tx,
	actor domain.Actor,
	th domain.ThreadSummary,
	deck domain.Deck,
	humanAgentID int64,
	whoName string,
	remarks []domain.BlockRemark,
	effectiveMode string,
	now time.Time,
) (*int64, string, error) {
	comment := "read"
	if deck.Nature == "decide" {
		comment = "decided"
	}
	if err := rt.upsertDeckReadFiled(ctx, tx, actor.UserID, deck.ID, comment, true, now); err != nil {
		return nil, comment, fmt.Errorf("file deck read on review exit: %w", err)
	}
	if deck.IsOrigin && effectiveMode != domain.DeckAccessModeRead {
		if _, err := tx.Exec(ctx, `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deck.ID, th.ID); err != nil {
			return nil, comment, fmt.Errorf("mark deck reviewed on review exit: %w", err)
		}
	}
	content, eventData, emit := buildDeckReviewExitMessage(th.ID, deck, whoName, remarks)
	if !emit {
		return nil, comment, nil
	}
	mid, err := rt.insertDeckSystemMessage(ctx, tx, th, humanAgentID, content, eventData, now)
	if err != nil {
		return nil, comment, err
	}
	return &mid, comment, nil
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
		head += fmt.Sprintf(" — agora deck read %d %d", threadID, deckID)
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

	// Targeted breadcrumbs: validate always warns authors (including read decks and
	// origin authors absent from an attached thread); send wakes authors when no
	// thread message carries the wakeup or when !deck.IsOrigin has origin authors
	// outside the attached thread.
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

	var respMsgID any
	if msgIDPtr != nil {
		respMsgID = *msgIDPtr
	}
	respState := "filed"
	if action == "send" {
		respState = "open"
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"action":      action,
		"document_id": deckID,
		"thread_id":   threadID,
		"message_id":  respMsgID,
		"state":       respState,
		"comment":     comment,
		"resuming":    action == "send",
		"woken":       woken,
	})
}

func (rt *Router) handleAddDeckSection(w http.ResponseWriter, r *http.Request) {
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
		Content string `json:"content"`
		After   *int64 `json:"after"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	content, ref := domain.ValidateSectionContent(body.Content)
	if ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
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
	if err := rt.deps.Content.CanEditDeckInThread(r.Context(), actor, deck); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, _, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin section tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		lockedOriginID   int64
		lockedIsOrigin   bool
		lockedAccessMode string
		lockedOwnerAgent int64
	)
	if err := tx.QueryRow(r.Context(), `
		SELECT d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM decks d
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE d.id = $1
		FOR SHARE OF dt
	`, deck.ID, threadID).Scan(&lockedOriginID, &lockedIsOrigin, &lockedAccessMode, &lockedOwnerAgent); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for section: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deck.ID, lockedOriginID, lockedIsOrigin, lockedAccessMode, lockedOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	pos, err := computeInsertPosition(r.Context(), tx, deck.ID, body.After)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks SET position = position + 1 WHERE deck_id = $1 AND position >= $2
	`, deck.ID, pos); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("shift blocks for section: %w", err))
		return
	}

	originThreadID := deck.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = deck.ThreadID
	}
	var blockID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO blocks (deck_id, thread_id, position, type, content, status, version, created_by, created_at, owner_agent, updated_by, updated_at)
		VALUES ($1, $2, $3, 'section', $4, NULL, 1, $5, $6, $5, $5, $6)
		RETURNING id
	`, deck.ID, originThreadID, pos, content, humanAgentID, now).Scan(&blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert section block: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, position, archived, status, by_agent, at)
		VALUES ($1, 1, 'add', $2, $3, FALSE, NULL, $4, $5)
	`, blockID, content, pos, humanAgentID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert section version: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit section tx: %w", err))
		return
	}

	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, blk)
}

func computeInsertPosition(ctx context.Context, tx pgx.Tx, deckID int64, after *int64) (int, error) {
	if after == nil {
		var maxPos int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), 0) FROM blocks WHERE deck_id = $1`, deckID).Scan(&maxPos); err != nil {
			return 0, fmt.Errorf("max block position: %w", err)
		}
		return maxPos + 1, nil
	}
	if *after == 0 {
		return 1, nil
	}
	var afterPos int
	// after the whole panel that holds this block
	err := tx.QueryRow(ctx, `
		SELECT (SELECT MAX(p.position) FROM blocks p
			WHERE p.deck_id = b.deck_id AND COALESCE(p.panel_id, p.id) = COALESCE(b.panel_id, b.id))
		FROM blocks b WHERE b.id = $1 AND b.deck_id = $2
	`, *after, deckID).Scan(&afterPos)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID.")
		}
		return 0, fmt.Errorf("lookup after block: %w", err)
	}
	return afterPos + 1, nil
}

func (rt *Router) loadBlockJSON(ctx context.Context, actor domain.Actor, threadID, blockID int64) (map[string]any, error) {
	var (
		b         domain.Block
		ownerName string
		updName   string
		attID     *int64
		attName   *string
		attType   *string
		attSize   *int64
		attDelAt  *time.Time
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT b.id, b.deck_id, b.thread_id, b.position, b.round, b.type, b.content, b.attachment_id,
		       b.caption, b.status, b.version, b.created_by, b.created_session, b.created_at,
		       b.owner_agent, b.updated_by, b.updated_session, b.updated_at, b.archived_at,
		       COALESCE(ao.name, ''), COALESCE(au.name, ''),
		       att.id, att.name, att.content_type, att.size_bytes, att.archived_at
		FROM blocks b
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		LEFT JOIN agents ao ON ao.id = b.owner_agent
		LEFT JOIN agents au ON au.id = b.updated_by
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.id = $1
	`, blockID, threadID).Scan(
		&b.ID, &b.DeckID, &b.ThreadID, &b.Position, &b.Round, &b.Type, &b.Content, &b.AttachmentID,
		&b.Caption, &b.Status, &b.Version, &b.CreatedBy, &b.CreatedSession, &b.CreatedAt,
		&b.OwnerAgent, &b.UpdatedBy, &b.UpdatedSession, &b.UpdatedAt, &b.ArchivedAt,
		&ownerName, &updName,
		&attID, &attName, &attType, &attSize, &attDelAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return nil, fmt.Errorf("load block %d: %w", blockID, err)
	}
	b.Owner = domain.ActorIdentity{AgentID: b.OwnerAgent, Name: ownerName}
	b.UpdatedByActor = domain.ActorIdentity{AgentID: b.UpdatedBy, Name: updName}
	if attID != nil {
		b.Attachment = &domain.BlockAttachment{
			ID:          *attID,
			Name:        derefStr(attName),
			ContentType: derefStr(attType),
			SizeBytes:   derefInt64(attSize),
			Deleted:     attDelAt != nil,
		}
	}
	if rt.deps.Content != nil {
		detail, derr := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID)
		if derr != nil {
			return nil, derr
		}
		b.Author = detail.Author
		b.Choices = detail.Choices
		b.Beside = detail.Beside
		b.PanelID = detail.PanelID
		b.HasContents = detail.HasContents
		b.SectionID = detail.SectionID
		b.Remarks = detail.Remarks
		b.OpenProposals = detail.OpenProposals
	}
	bJSON := blockToJSON(b)
	rt.enrichBlocksWithPreviousVerdicts(ctx, []map[string]any{bJSON})
	return bJSON, nil
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func (rt *Router) handleMoveBlock(w http.ResponseWriter, r *http.Request) {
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
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Version    int    `json:"version"`
		After      *int64 `json:"after"`
		WithBlocks bool   `json:"with_blocks"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin move block tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID         int64
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
		blkType        string
		blkVer         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks)
	// before locking blocks/decks for update.
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for move: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.type, b.version, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkType, &blkVer, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for move: %w", err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "Cannot move an archived block.", "Restore the block first."))
		return
	}
	if body.WithBlocks && blkType != "section" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"with_blocks is only valid for a section block.",
			"Move this block without with_blocks, or target a live section block.",
			apiv3.FieldProblem{Name: "with_blocks", Problem: "block is not a section"},
		))
		return
	}
	if body.After != nil && *body.After < 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Block 'after' reference must be 0 or a positive block ID.",
			"Pass 0 to move to the top, or an existing block ID.",
			apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
		))
		return
	}
	if body.Version > 0 && body.Version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", body.Version, blkVer), "Reload the deck and retry."))
		return
	}

	type blockOrderRow struct {
		id       int64
		panelID  int64 // the block that opens its panel: itself, unless filed in another
		blkType  string
		archived bool
	}
	isLiveSection := func(row blockOrderRow) bool {
		return row.blkType == "section" && !row.archived
	}
	rows, err := tx.Query(r.Context(), `
		SELECT id, COALESCE(panel_id, id), type, archived_at IS NOT NULL
		FROM blocks
		WHERE deck_id = $1
		ORDER BY position ASC, id ASC
	`, deckID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list blocks for move: %w", err))
		return
	}
	ordered := make([]blockOrderRow, 0)
	for rows.Next() {
		var row blockOrderRow
		if rows.Scan(&row.id, &row.panelID, &row.blkType, &row.archived) == nil {
			ordered = append(ordered, row)
		}
	}
	rows.Close()

	// Find the moving blocks: blockID with the contents of the panel it opens, or the
	// live section plus all blocks belonging to it until the next live section.
	startIdx := -1
	for i, row := range ordered {
		if row.id == blockID {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
		return
	}
	endIdx := startIdx + 1
	if body.WithBlocks {
		for endIdx < len(ordered) && !isLiveSection(ordered[endIdx]) {
			endIdx++
		}
	}
	moving := make([]blockOrderRow, endIdx-startIdx)
	copy(moving, ordered[startIdx:endIdx])
	if panelID := ordered[startIdx].panelID; panelID != blockID {
		var target int64
		for _, row := range ordered {
			if body.After != nil && row.id == *body.After {
				target = row.panelID
			}
		}
		if ref := domain.CheckMoveInPanel(panelID, target); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	} else if !body.WithBlocks {
		for _, row := range ordered {
			if row.panelID == blockID && row.id != blockID {
				moving = append(moving, row)
			}
		}
	}
	movingSet := make(map[int64]bool, len(moving))
	for _, m := range moving {
		movingSet[m.id] = true
	}
	if body.After != nil && *body.After > 0 && movingSet[*body.After] {
		msg := "Cannot move a block after itself."
		if body.WithBlocks {
			msg = "A section cannot be placed inside itself."
		}
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, msg, "Choose another target position.", apiv3.FieldProblem{Name: "after", Problem: "invalid target"}))
		return
	}

	remaining := make([]blockOrderRow, 0, len(ordered)-len(moving))
	for _, row := range ordered {
		if !movingSet[row.id] {
			remaining = append(remaining, row)
		}
	}

	insertAt := len(remaining)
	if body.WithBlocks {
		if body.After != nil {
			if *body.After == 0 {
				// Place before the first live section; blocks outside any section stay in front.
				insertAt = len(remaining)
				for i, row := range remaining {
					if isLiveSection(row) {
						insertAt = i
						break
					}
				}
			} else {
				// Target must be another live section; insert after that section and all its blocks.
				targetIdx := -1
				for i, row := range remaining {
					if row.id == *body.After {
						targetIdx = i
						break
					}
				}
				if targetIdx < 0 || !isLiveSection(remaining[targetIdx]) {
					WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
						apiv3.CodeInvalidField,
						"When moving a section with its blocks, 'after' must be another live section or 0.",
						"Pass the ID of another live section in this deck, or 0 to move before the first section.",
						apiv3.FieldProblem{Name: "after", Problem: "must be another live section or 0"},
					))
					return
				}
				insertAt = len(remaining)
				for j := targetIdx + 1; j < len(remaining); j++ {
					if isLiveSection(remaining[j]) {
						insertAt = j
						break
					}
				}
			}
		}
	} else if body.After != nil {
		if *body.After == 0 {
			insertAt = 0
		} else {
			found := false
			var target blockOrderRow
			for i, row := range remaining {
				if row.id == *body.After {
					insertAt = i + 1
					target = row
					found = true
				} else if found && ordered[startIdx].panelID == blockID && row.panelID == target.panelID {
					insertAt = i + 1 // a panel goes after the whole panel that holds the target
				}
			}
			if !found {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID."))
				return
			}
		}
	}

	reordered := make([]blockOrderRow, 0, len(ordered))
	reordered = append(reordered, remaining[:insertAt]...)
	reordered = append(reordered, moving...)
	reordered = append(reordered, remaining[insertAt:]...)

	newPos := 1
	for i, row := range reordered {
		pos := i + 1
		if row.id == blockID {
			newPos = pos
		}
		if _, err := tx.Exec(r.Context(), `UPDATE blocks SET position = $1 WHERE id = $2`, pos, row.id); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update block position: %w", err))
			return
		}
	}
	newVer := blkVer + 1
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET version = $1, updated_by = $2, updated_session = $3, updated_at = $4
		WHERE id = $5
	`, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("bump moved block version: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, 'move', $3, $4, $5, $6, FALSE, $7, $8, $9, $10)
	`, blockID, newVer, blkContent, blkAttID, blkCaption, newPos, blkStatus, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert move block version: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit move block tx: %w", err))
		return
	}

	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}

func (rt *Router) handleArchiveBlock(w http.ResponseWriter, r *http.Request) {
	rt.handleBlockArchiveToggle(w, r, true)
}

func (rt *Router) handleRestoreBlock(w http.ResponseWriter, r *http.Request) {
	rt.handleBlockArchiveToggle(w, r, false)
}

func (rt *Router) handleBlockArchiveToggle(w http.ResponseWriter, r *http.Request, archive bool) {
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
	blockID, err := parsePositiveID(r.PathValue("block_id"), "block_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin block archive tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID         int64
		blkVer         int
		blkPos         int
		blkArchived    *time.Time
		panelArchived  bool
		deckArchived   *time.Time
		deckOwnerAgent int64
		deckRound      int
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	var (
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks).
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for archive: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.version, b.position, b.archived_at, d.archived_at,
		       EXISTS (SELECT 1 FROM blocks p WHERE p.id = b.panel_id AND p.archived_at IS NOT NULL),
		       d.round,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkVer, &blkPos, &blkArchived, &deckArchived, &panelArchived, &deckRound, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for archive: %w", err))
		return
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if body.Version > 0 && body.Version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, "Block version mismatch.", "Reload the deck and retry."))
		return
	}
	if !archive && panelArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "The panel of this block is archived.", "Restore the block that opens the panel: its contents come back with it."))
		return
	}

	newVer := blkVer + 1
	op := "archive"
	var archAt *time.Time
	var archBy *int64
	if archive {
		archAt = &now
		archBy = &actorAgentID
	} else {
		op = "restore"
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET archived_at = $1, archived_by = $2, version = $3, updated_by = $4, updated_session = $5, updated_at = $6
		WHERE id = $7
	`, archAt, archBy, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update block archive state: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, round, operation, content, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, blockID, newVer, deckRound, op, blkContent, blkAttID, blkCaption, blkPos, archive, blkStatus, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert block archive version: %w", err))
		return
	}
	// the contents of a panel leave and come back with the block that opens it
	if archive {
		err = archivePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, now)
	} else if blkArchived != nil {
		err = restorePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, *blkArchived, now)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit block archive tx: %w", err))
		return
	}
	if err := rt.deps.Content.RefreshDeckNature(r.Context(), deckID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}

func (rt *Router) handleResolveRemark(w http.ResponseWriter, r *http.Request) {
	rt.handleRemarkResolution(w, r, true)
}

func (rt *Router) handleReopenRemark(w http.ResponseWriter, r *http.Request) {
	rt.handleRemarkResolution(w, r, false)
}

func (rt *Router) handleRemarkResolution(w http.ResponseWriter, r *http.Request, resolve bool) {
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
	remarkID, err := parsePositiveID(r.PathValue("remark_id"), "remark_id")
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

	var (
		rm           domain.BlockRemark
		authorName   string
		authorType   string
		deckArchived *time.Time
		deckOwner    int64
		blockOwner   *int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT r.id, r.block_id, r.deck_id, r.thread_id, r.body, r.by_agent, r.by_session, r.at,
		       r.anchor, r.anchor_version, r.resolved_at, COALESCE(r.resolved_by, ''),
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''),
		       d.archived_at, d.owner_agent, b.owner_agent
		FROM block_remarks r
		JOIN decks d ON d.id = r.deck_id
		JOIN deck_threads dt ON dt.deck_id = r.deck_id AND dt.thread_id = $2
		LEFT JOIN blocks b ON b.id = r.block_id
		LEFT JOIN agents a ON a.id = r.by_agent
		WHERE r.id = $1
	`, remarkID, threadID).Scan(
		&rm.ID, &rm.BlockID, &rm.DeckID, &rm.ThreadID, &rm.Body, &rm.ByAgent, &rm.BySession, &rm.At,
		&rm.Anchor, &rm.AnchorVersion, &rm.ResolvedAt, &rm.ResolvedBy,
		&authorName, &authorType,
		&deckArchived, &deckOwner, &blockOwner,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Remark not found.", "Verify the remark ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load remark %d: %w", remarkID, err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if actor.Kind != domain.ActorOperator {
		owner := deckOwner
		if blockOwner != nil {
			owner = *blockOwner
		}
		if actorAgentID != rm.ByAgent && actorAgentID != owner {
			WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeNotAuthor, "Only the remark author or block owner can resolve or reopen this remark.", "Ask the author or an operator."))
			return
		}
	}
	rm.Author = domain.ActorIdentity{AgentID: rm.ByAgent, Name: authorName, AgentType: authorType}

	already := (resolve && rm.ResolvedAt != nil) || (!resolve && rm.ResolvedAt == nil)
	if !already {
		if resolve {
			now := rt.deps.Clock.Now().UTC()
			if _, err := rt.deps.DB.Exec(r.Context(), `
				UPDATE block_remarks SET resolved_at = $1, resolved_by = $2 WHERE id = $3
			`, now, whoName, remarkID); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve remark %d: %w", remarkID, err))
				return
			}
			rm.ResolvedAt = &now
			rm.ResolvedBy = whoName
		} else {
			if _, err := rt.deps.DB.Exec(r.Context(), `
				UPDATE block_remarks SET resolved_at = NULL, resolved_by = NULL WHERE id = $1
			`, remarkID); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("reopen remark %d: %w", remarkID, err))
				return
			}
			rm.ResolvedAt = nil
			rm.ResolvedBy = ""
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"remark":  remarkToJSON(rm),
		"already": already,
	})
}

func buildSimpleUnifiedDiff(oldText, newText string) string {
	oldLines := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	newLines := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	if oldText == newText {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "@@ -1,%d +1,%d @@\n", len(oldLines), len(newLines))
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	for i := 0; i < prefix; i++ {
		out.WriteString(" " + oldLines[i] + "\n")
	}
	for i := prefix; i < len(oldLines)-suffix; i++ {
		out.WriteString("-" + oldLines[i] + "\n")
	}
	for i := prefix; i < len(newLines)-suffix; i++ {
		out.WriteString("+" + newLines[i] + "\n")
	}
	for i := len(oldLines) - suffix; i < len(oldLines); i++ {
		out.WriteString(" " + oldLines[i] + "\n")
	}
	return out.String()
}

func (rt *Router) handleUICorrectBlock(
	w http.ResponseWriter,
	r *http.Request,
	actor domain.Actor,
	threadID, blockID int64,
	operation string,
	version int,
	content, caption, reason *string,
) {
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	humanAgentID, _, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if operation != "edit" && operation != "archive" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid proposal operation.", "Use 'edit' or 'archive'."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin correction tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID         int64
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
		blkType        string
		blkVer         int
		blkPos         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks).
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for correction: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`, blockID).Scan(&blkType, &blkVer, &blkPos, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for correction: %w", err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "Cannot edit an archived block.", "Restore the block first."))
		return
	}
	if version > 0 && version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", version, blkVer), "Reload the block and retry."))
		return
	}

	newVer := blkVer + 1
	newContent := blkContent
	newCaption := blkCaption
	newStatus := blkStatus
	var newArchAt *time.Time
	var newArchBy *int64
	if operation == "archive" {
		content = nil
		caption = nil
		newArchAt = &now
		newArchBy = &humanAgentID
	} else {
		if blkType == "attachment" {
			if caption != nil {
				c := strings.TrimSpace(*caption)
				if c == "" {
					newCaption = nil
					caption = nil
				} else {
					newCaption = &c
					caption = &c
				}
			}
			content = nil
		} else {
			if content == nil || strings.TrimSpace(*content) == "" {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Block content cannot be empty.", "Provide updated content."))
				return
			}
			if blkType == "section" {
				if _, ref := domain.ValidateSectionContent(*content); ref != nil {
					WriteError(w, r, rt.deps.Logger, ref)
					return
				}
			}
			c := strings.ReplaceAll(*content, "\r\n", "\n")
			newContent = &c
			content = &c
			caption = nil
		}
		if newStatus != nil && (*newStatus == "to_redo" || *newStatus == "a_refaire") {
			st := "to_review"
			newStatus = &st
		}
	}

	var propID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO block_proposals (
			block_id, deck_id, thread_id, operation, content, caption, reason,
			version_base, state, by_agent, at, decided_by, decided_at, result_version
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'accepted', $9, $10, $9, $10, $11)
		RETURNING id
	`, blockID, deckID, threadID, operation, content, caption, reason, blkVer, humanAgentID, now, newVer).Scan(&propID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert accepted correction proposal: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = NULL, updated_at = $8
		WHERE id = $9
	`, newContent, newCaption, newStatus, newArchAt, newArchBy, newVer, humanAgentID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("apply correction to block: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, blockID, newVer, operation, newContent, blkAttID, newCaption, blkPos, operation == "archive", newStatus, propID, humanAgentID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert correction block version: %w", err))
		return
	}
	if operation == "archive" {
		err = archivePanelContents(r.Context(), tx, blockID, humanAgentID, nil, now)
	} else {
		err = askPanelAgain(r.Context(), tx, blockID, humanAgentID, nil, now, sentBack)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit correction tx: %w", err))
		return
	}

	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, propID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken": rt.warnBlockAuthor(r.Context(), actor, threadID, blockID, func(who string, bid int64, subject string) string {
			return domain.LineBlockCorrection(who, bid, threadID, subject)
		}),
	})
}

func (rt *Router) loadProposalJSON(ctx context.Context, actor domain.Actor, threadID, proposalID int64) (map[string]any, error) {
	var (
		p           domain.BlockProposal
		authorName  string
		authorType  string
		deciderName *string
		blockVer    int
		blockType   string
		baseContent *string
		baseCaption *string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT p.id, p.block_id, p.deck_id, p.thread_id, p.operation, p.content, p.caption, p.reason,
		       p.version_base, p.state, p.by_agent, p.by_session, p.at,
		       p.decided_by, p.decided_at, p.decision_reason, p.result_version,
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''), ad.name,
		       b.version, b.type, bv.content, bv.caption
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		LEFT JOIN agents a ON a.id = p.by_agent
		LEFT JOIN agents ad ON ad.id = p.decided_by
		LEFT JOIN block_versions bv ON bv.block_id = p.block_id AND bv.version = p.version_base
		WHERE p.id = $1
	`, proposalID, threadID).Scan(
		&p.ID, &p.BlockID, &p.DeckID, &p.ThreadID, &p.Operation, &p.Content, &p.Caption, &p.Reason,
		&p.VersionBase, &p.State, &p.ByAgent, &p.BySession, &p.At,
		&p.DecidedBy, &p.DecidedAt, &p.DecisionReason, &p.ResultVersion,
		&authorName, &authorType, &deciderName,
		&blockVer, &blockType, &baseContent, &baseCaption,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
		return nil, fmt.Errorf("load proposal %d: %w", proposalID, err)
	}
	if rt.deps.Content != nil {
		readable, rErr := rt.deps.Content.FilterReadableThreadIDs(ctx, actor, threadID, []int64{p.ThreadID})
		if rErr != nil {
			return nil, rErr
		}
		if !readable[p.ThreadID] {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID.")
		}
	}
	p.Author = domain.ActorIdentity{AgentID: p.ByAgent, Name: authorName, AgentType: authorType}
	out := proposalToJSON(p)
	out["block_version"] = blockVer
	out["stale"] = p.State == "open" && blockVer != p.VersionBase
	if deciderName != nil {
		out["decided_by"] = *deciderName
	}
	if p.Operation == "archive" {
		out["diff"] = nil
	} else if blockType == "attachment" {
		out["diff"] = buildSimpleUnifiedDiff(derefStr(baseCaption), derefStr(p.Caption))
	} else {
		out["diff"] = buildSimpleUnifiedDiff(derefStr(baseContent), derefStr(p.Content))
	}
	return out, nil
}

func (rt *Router) handleGetProposal(w http.ResponseWriter, r *http.Request) {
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
	proposalID, err := parsePositiveID(r.PathValue("proposal_id"), "proposal_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleAcceptProposal(w http.ResponseWriter, r *http.Request) {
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
	proposalID, err := parsePositiveID(r.PathValue("proposal_id"), "proposal_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin accept proposal tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID       int64
		blockID      int64
		propOp       string
		propContent  *string
		propCaption  *string
		propVerBase  int
		propState    string
		blkOwner     int64
		blkType      string
		blkVer       int
		blkPos       int
		blkContent   *string
		blkAttID     *int64
		blkCaption   *string
		blkStatus    *string
		blkArchived  *time.Time
		deckArchived *time.Time
	)
	var (
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks/proposals).
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM block_proposals p
		JOIN decks d ON d.id = p.deck_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
		FOR SHARE OF dt
	`, proposalID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for accept: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, deckOriginID, deckIsOrigin, deckAccessMode, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT p.block_id, p.operation, p.content, p.caption, p.version_base, p.state,
		       b.owner_agent, b.type, b.version, b.position, b.content, b.attachment_id,
		       b.caption, b.status, b.archived_at, d.archived_at
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN decks d ON d.id = p.deck_id
		WHERE p.id = $1
		FOR UPDATE OF p, b
	`, proposalID).Scan(
		&blockID, &propOp, &propContent, &propCaption, &propVerBase, &propState,
		&blkOwner, &blkType, &blkVer, &blkPos, &blkContent, &blkAttID,
		&blkCaption, &blkStatus, &blkArchived, &deckArchived,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for accept: %w", err))
		return
	}
	if actor.Kind != domain.ActorOperator && actorAgentID != blkOwner {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.RefusalCode("not_owner"), "Only the block owner or a human operator can accept this proposal.", "Ask the block owner."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeBlockArchived, "This block is archived.", "Restore the block first."))
		return
	}
	if blkVer != propVerBase {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_stale"), fmt.Sprintf("Block has changed since proposal (v%d vs v%d).", blkVer, propVerBase), "Review the latest block version before deciding."))
		return
	}

	newVer := blkVer + 1
	newContent := blkContent
	newCaption := blkCaption
	newStatus := blkStatus
	var newArchAt *time.Time
	var newArchBy *int64
	if propOp == "archive" {
		newArchAt = &now
		newArchBy = &actorAgentID
	} else {
		if blkType == "attachment" {
			newCaption = propCaption
		} else if propContent != nil {
			newContent = propContent
		}
		if newStatus != nil && (*newStatus == "to_redo" || *newStatus == "a_refaire") {
			st := "to_review"
			newStatus = &st
		}
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET content = $1, caption = $2, status = $3, archived_at = $4, archived_by = $5,
		    version = $6, updated_by = $7, updated_session = $8, updated_at = $9
		WHERE id = $10
	`, newContent, newCaption, newStatus, newArchAt, newArchBy, newVer, actorAgentID, actorSessionID, now, blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("apply accepted proposal: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, operation, content, attachment_id, caption, position, archived, status, proposal_id, by_agent, by_session, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, blockID, newVer, propOp, newContent, blkAttID, newCaption, blkPos, propOp == "archive", newStatus, proposalID, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert accepted proposal version: %w", err))
		return
	}
	if propOp == "archive" {
		err = archivePanelContents(r.Context(), tx, blockID, actorAgentID, actorSessionID, now)
	} else {
		err = askPanelAgain(r.Context(), tx, blockID, actorAgentID, actorSessionID, now, sentBack)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'accepted', decided_by = $1, decided_session = $2, decided_at = $3, result_version = $4
		WHERE id = $5
	`, actorAgentID, actorSessionID, now, newVer, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark proposal accepted: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit accept proposal tx: %w", err))
		return
	}

	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken":    rt.warnProposer(r.Context(), actor, threadID, proposalID, true),
	})
}

func (rt *Router) handleRejectProposal(w http.ResponseWriter, r *http.Request) {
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
	proposalID, err := parsePositiveID(r.PathValue("proposal_id"), "proposal_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason *string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	var reasonPtr *string
	if body.Reason != nil {
		s := strings.TrimSpace(*body.Reason)
		if len(s) > 500 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Rejection reason cannot exceed 500 characters.", "Shorten the reason."))
			return
		}
		if s != "" {
			reasonPtr = &s
		}
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		propState string
		blkOwner  int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT p.state, b.owner_agent
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&propState, &blkOwner)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for reject: %w", err))
		return
	}
	if actor.Kind != domain.ActorOperator && actorAgentID != blkOwner {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.RefusalCode("not_owner"), "Only the block owner or a human operator can reject this proposal.", "Ask the block owner."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'rejected', decided_by = $1, decided_session = $2, decided_at = $3, decision_reason = $4
		WHERE id = $5
	`, actorAgentID, actorSessionID, now, reasonPtr, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("reject proposal %d: %w", proposalID, err))
		return
	}
	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"woken":    rt.warnProposer(r.Context(), actor, threadID, proposalID, false),
	})
}

func (rt *Router) handleWithdrawProposal(w http.ResponseWriter, r *http.Request) {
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
	proposalID, err := parsePositiveID(r.PathValue("proposal_id"), "proposal_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, _, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		propState string
		byAgent   int64
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT p.state, p.by_agent
		FROM block_proposals p
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&propState, &byAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Proposal not found.", "Verify the proposal ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load proposal for withdraw: %w", err))
		return
	}
	if actorAgentID != byAgent {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(apiv3.CodeNotAuthor, "Only the proposal author can withdraw it.", "Ask the author to withdraw it."))
		return
	}
	if propState != "open" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.RefusalCode("proposal_closed"), "This proposal is already closed.", "Reload the proposals list."))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE block_proposals
		SET state = 'withdrawn', decided_by = $1, decided_session = $2, decided_at = $3
		WHERE id = $4
	`, actorAgentID, actorSessionID, now, proposalID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("withdraw proposal %d: %w", proposalID, err))
		return
	}
	propJSON, err := rt.loadProposalJSON(r.Context(), actor, threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
	})
}

func (rt *Router) handleDepositDeckFile(w http.ResponseWriter, r *http.Request) {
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
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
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
	if err := rt.deps.Content.CanEditDeckInThread(r.Context(), actor, deck); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	originThreadID := deck.OriginThreadID
	if originThreadID <= 0 {
		originThreadID = deck.ThreadID
	}
	actorAgentID, actorSessionID, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// Settled before the upload: a refused panel leaves no orphan file behind.
	choices, err := queryBlockChoices(r, deck.Audience)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	storedChoices, err := domain.EncodeBlockChoices(choices)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("encode block choices: %w", err))
		return
	}
	afterPtr, err := queryInsertAfter(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	beside := r.URL.Query().Get("beside") == "true"
	panelID, err := queryPanel(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if panelID != nil {
		ref := domain.CheckPanelContent("attachment", len(choices) > 0, beside, afterPtr != nil)
		if ref == nil {
			ref = domain.CheckPanelOpen(deck.Blocks, *panelID)
		}
		if ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
		afterPtr = panelID
	}
	if beside {
		if ref := domain.CheckBeside(domain.BlocksBeforeInsertion(deck.Blocks, afterPtr)); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	}

	uploadIn, err := extractAttachmentUpload(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	uploadIn.SkipCarrierMessage = true
	defer uploadIn.Close()
	att, err := rt.deps.Content.UploadAttachment(r.Context(), actor, threadID, uploadIn)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var captionPtr *string
	if rawCap := strings.TrimSpace(strings.Join(strings.Fields(r.URL.Query().Get("caption")), " ")); rawCap != "" {
		if len(rawCap) > 500 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Caption cannot exceed 500 characters.", "Shorten the caption."))
			return
		}
		captionPtr = &rawCap
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin deck file tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckState        string
		deckRound        int
		lockedOriginID   int64
		lockedIsOrigin   bool
		lockedAccessMode string
		lockedOwnerAgent int64
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks).
	if err := tx.QueryRow(r.Context(), `
		SELECT d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM deck_threads dt
		JOIN decks d ON d.id = dt.deck_id
		WHERE dt.deck_id = $1 AND dt.thread_id = $2
		FOR SHARE OF dt
	`, deckID, threadID).Scan(&lockedOriginID, &lockedIsOrigin, &lockedAccessMode, &lockedOwnerAgent); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for file: %w", err))
		return
	}
	if err := rt.checkLockedDeckEditableInThread(r.Context(), actor, deckID, lockedOriginID, lockedIsOrigin, lockedAccessMode, lockedOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.QueryRow(r.Context(), `
		SELECT state, round
		FROM decks
		WHERE id = $1
		FOR UPDATE
	`, deckID).Scan(&deckState, &deckRound); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck for file: %w", err))
		return
	}
	if deckRound <= 0 {
		deckRound = 1
	}
	if deckState == "reviewed" {
		deckRound++
		deckState = "draft"
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET round = $1, state = 'draft' WHERE id = $2
		`, deckRound, deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("advance deck round for file: %w", err))
			return
		}
	}

	pos, err := computeInsertPosition(r.Context(), tx, deckID, afterPtr)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks SET position = position + 1 WHERE deck_id = $1 AND position >= $2
	`, deckID, pos); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("shift blocks for file: %w", err))
		return
	}
	status := domain.UndecidedBlockStatus(choices)
	var blockID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, attachment_id, caption, status, version,
			created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at, choices, beside, panel_id
		)
		VALUES ($1, $2, $3, $4, 'attachment', $5, $6, $7, 1, $8, $9, $10, $8, $8, $9, $10, $11, $12, $13)
		RETURNING id
	`, deckID, originThreadID, pos, deckRound, att.ID, captionPtr, status, actorAgentID, actorSessionID, now, storedChoices, beside, panelID).Scan(&blockID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert attachment block: %w", err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (block_id, version, round, operation, attachment_id, caption, position, archived, status, by_agent, by_session, at)
		VALUES ($1, 1, $2, 'add', $3, $4, $5, FALSE, $6, $7, $8, $9)
	`, blockID, deckRound, att.ID, captionPtr, pos, status, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert attachment block version: %w", err))
		return
	}
	var (
		msgID   int64
		grouped bool
	)
	if deckState != "draft" {
		by := "agent"
		if actor.Kind == domain.ActorOperator {
			by = "humain"
		}
		msgID, grouped, err = rt.upsertDeckFileAdditionMessage(
			r.Context(), tx, th, deckID, deck.Title, blockID, actorAgentID, by, whoName, now,
		)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit deck file tx: %w", err))
		return
	}
	if err := rt.deps.Content.RefreshDeckNature(r.Context(), deckID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if msgID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), threadID, msgID, domain.MessageKindSystem)
	}

	blkJSON, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := map[string]any{
		"block": blkJSON,
		"round": deckRound,
	}
	if msgID > 0 {
		resp["line"] = map[string]any{
			"id":      msgID,
			"grouped": grouped,
		}
	}
	WriteJSON(w, http.StatusCreated, resp)
}

// queryInsertAfter reads the `after` query parameter of a file deposit: the block the new
// one follows, 0 for the top, nil for the end.
func queryInsertAfter(r *http.Request) (*int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("after"))
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid 'after' block ID.", "Provide a non-negative integer.")
	}
	return &v, nil
}

// queryPanel reads the `panel` query parameter of a file deposit: the block that opens the
// panel the file joins, nil for a panel of its own.
func queryPanel(r *http.Request) (*int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("panel"))
	if raw == "" {
		return nil, nil
	}
	id, err := parsePositiveID(raw, "panel")
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// queryBlockChoices reads the `choices` query parameter of a file deposit: the same
// JSON array as in the body of the other block routes.
func queryBlockChoices(r *http.Request, audience string) ([]domain.DeckChoice, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("choices"))
	if raw == "" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidChoices,
			"The 'choices' parameter is not a JSON array.",
			`Pass an array of labels, e.g. ["Keep","Redo*"].`,
			apiv3.FieldProblem{Name: "choices", Problem: "must be a JSON array"},
		)
	}
	return checkedBlockChoices(items, "attachment", audience)
}

// checkedBlockChoices decodes and validates the choices given to a block.
func checkedBlockChoices(raw []json.RawMessage, blockType, audience string) ([]domain.DeckChoice, error) {
	choices, err := decodeDeckChoices(raw)
	if err != nil {
		return nil, err
	}
	choices, ref := domain.ValidateBlockChoices(blockType, choices)
	if ref == nil {
		ref = domain.CheckChoicesAudience(choices, audience)
	}
	if ref != nil {
		return nil, ref
	}
	return choices, nil
}

const deckFileGroupingWindow = 5 * time.Minute

func formatDeckFileAdditionContent(whoName string, count int, deckTitle string) string {
	if count == 1 {
		return fmt.Sprintf("%s added 1 file to %q", whoName, deckTitle)
	}
	return fmt.Sprintf("%s added %d files to %q", whoName, count, deckTitle)
}

func (rt *Router) upsertDeckFileAdditionMessage(
	ctx context.Context,
	tx pgx.Tx,
	th domain.ThreadSummary,
	deckID int64,
	deckTitle string,
	blockID int64,
	causedByAgent int64,
	by string,
	whoName string,
	now time.Time,
) (int64, bool, error) {
	var (
		candidateID  int64
		rawEventData []byte
		createdAt    time.Time
	)
	err := tx.QueryRow(ctx, `
		SELECT id, event_data, created_at
		FROM messages
		WHERE thread_id = $1
		  AND kind = 'system'
		  AND event = 'document'
		  AND deleted_at IS NULL
		  AND caused_by_agent = $2
		  AND event_data ? 'fichiers'
		  AND event_data->>'document' = $3
		ORDER BY id DESC
		LIMIT 1
		FOR UPDATE
	`, th.ID, causedByAgent, strconv.FormatInt(deckID, 10)).Scan(&candidateID, &rawEventData, &createdAt)
	if err == nil && candidateID > 0 {
		var hasIntervening bool
		if checkErr := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM messages
				WHERE thread_id = $1
				  AND id > $2
				  AND kind <> 'system'
				  AND deleted_at IS NULL
			)
		`, th.ID, candidateID).Scan(&hasIntervening); checkErr != nil {
			return 0, false, fmt.Errorf("check intervening messages for deck file grouping: %w", checkErr)
		}
		if !hasIntervening {
			var prevData map[string]any
			if len(rawEventData) > 0 && json.Unmarshal(rawEventData, &prevData) == nil && prevData != nil {
				prevCount := 0
				if f, ok := prevData["fichiers"].(float64); ok && f >= 1 {
					prevCount = int(f)
				}
				lastAt := createdAt.UTC()
				if rawLast, ok := prevData["dernier"].(string); ok && rawLast != "" {
					if parsed, pErr := time.Parse(time.RFC3339Nano, rawLast); pErr == nil {
						lastAt = parsed.UTC()
					} else if parsed, pErr := time.Parse(time.RFC3339, rawLast); pErr == nil {
						lastAt = parsed.UTC()
					}
				}
				gap := now.Sub(lastAt)
				if prevCount >= 1 && gap >= 0 && gap <= deckFileGroupingWindow {
					newCount := prevCount + 1
					var blocs []int64
					if rawBlocs, ok := prevData["blocs"].([]any); ok {
						for _, b := range rawBlocs {
							if bf, ok := b.(float64); ok && bf > 0 {
								blocs = append(blocs, int64(bf))
							}
						}
					}
					blocs = append(blocs, blockID)
					prevData["par"] = by
					prevData["qui"] = whoName
					prevData["titre"] = deckTitle
					prevData["document"] = deckID
					prevData["fil"] = th.ID
					prevData["travail"] = true
					prevData["fichiers"] = newCount
					prevData["blocs"] = blocs
					prevData["dernier"] = now.Format(time.RFC3339Nano)

					updatedRaw, mErr := json.Marshal(prevData)
					if mErr != nil {
						return 0, false, fmt.Errorf("marshal grouped deck event_data: %w", mErr)
					}
					content := formatDeckFileAdditionContent(whoName, newCount, deckTitle)
					if _, uErr := tx.Exec(ctx, `
						UPDATE messages
						SET content = $1, event_data = $2::jsonb
						WHERE id = $3
					`, content, updatedRaw, candidateID); uErr != nil {
						return 0, false, fmt.Errorf("update grouped deck system message: %w", uErr)
					}
					return candidateID, true, nil
				}
			}
		}
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, fmt.Errorf("query last deck file system message: %w", err)
	}

	eventData := map[string]any{
		"par":      by,
		"qui":      whoName,
		"titre":    deckTitle,
		"document": deckID,
		"fil":      th.ID,
		"travail":  true,
		"fichiers": 1,
		"blocs":    []int64{blockID},
		"dernier":  now.Format(time.RFC3339Nano),
	}
	content := formatDeckFileAdditionContent(whoName, 1, deckTitle)
	msgID, err := rt.insertDeckSystemMessage(ctx, tx, th, causedByAgent, content, eventData, now)
	if err != nil {
		return 0, false, err
	}
	return msgID, false, nil
}

func (rt *Router) handleArchiveDeck(w http.ResponseWriter, r *http.Request) {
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
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Done       bool `json:"done"`
		LegacyDone bool `json:"fini"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	done := body.Done || body.LegacyDone

	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if done && actor.Kind == domain.ActorOperator {
		if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
			IsOrigin:               deck.IsOrigin,
			AccessMode:             deck.AccessMode,
			OriginHasActiveGateway: deck.OriginHasActiveGateway,
			OriginThreadID:         deck.OriginThreadID,
		}); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	} else {
		if ref := domain.CanArchiveDeckInThread(deck.IsOrigin, deck.OriginThreadID); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var myRemarks []domain.BlockRemark
	effectiveMode := domain.EffectiveDeckAccessMode(deck.IsOrigin, deck.AccessMode, deck.OriginHasActiveGateway)
	if done && actor.Kind == domain.ActorOperator {
		humanIDs := rt.loadOperatorHumanAgentIDs(r.Context(), actor.UserID, actorAgentID)
		var rErr error
		myRemarks, rErr = rt.loadOpenHumanDeckRemarks(r.Context(), deck.ID, threadID, humanIDs, nil)
		if rErr != nil {
			WriteError(w, r, rt.deps.Logger, rErr)
			return
		}
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin archive deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var msgIDPtr *int64
	if done && actor.Kind == domain.ActorOperator {
		var exitErr error
		msgIDPtr, _, exitErr = rt.finalizeDeckReviewExitInTx(
			r.Context(), tx, actor, th, deck, actorAgentID, whoName, myRemarks, effectiveMode, now,
		)
		if exitErr != nil {
			WriteError(w, r, rt.deps.Logger, exitErr)
			return
		}
	} else {
		if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET archived_at = $1, archived_by = $2 WHERE id = $3
		`, now, whoName, deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("archive deck %d: %w", deckID, err))
			return
		}
		eventData := map[string]any{
			"par":         "humain",
			"qui":         whoName,
			"titre":       deck.Title,
			"document":    deckID,
			"fil":         threadID,
			"travail":     true,
			"archive_doc": "archiver",
		}
		mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, fmt.Sprintf("%s archived %q", whoName, deck.Title), eventData, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		msgIDPtr = &mid
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit archive deck tx: %w", err))
		return
	}
	if msgIDPtr != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *msgIDPtr, domain.MessageKindSystem)
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	woken := []string{}
	if done && actor.Kind == domain.ActorOperator {
		if names, werr := rt.deps.Content.WarnDeckEnd(r.Context(), actor, threadID, deckID); werr == nil {
			woken = append(woken, names...)
		}
	}
	out["woken"] = woken
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleRestoreDeck(w http.ResponseWriter, r *http.Request) {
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
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	th, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, true)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if ref := domain.CanArchiveDeckInThread(deck.IsOrigin, deck.OriginThreadID); ref != nil {
		WriteError(w, r, rt.deps.Logger, ref)
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin restore deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	if _, err := tx.Exec(r.Context(), `
		UPDATE decks SET archived_at = NULL, archived_by = NULL WHERE id = $1
	`, deckID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("restore deck %d: %w", deckID, err))
		return
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deckID,
		"fil":         threadID,
		"travail":     true,
		"archive_doc": "restaurer",
	}
	mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, fmt.Sprintf("%s restored %q", whoName, deck.Title), eventData, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit restore deck tx: %w", err))
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, mid, domain.MessageKindSystem)

	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deckToJSON(updated, true))
}

func (rt *Router) handlePinDeck(w http.ResponseWriter, r *http.Request) {
	rt.handleDeckPinToggle(w, r, true)
}

func (rt *Router) handleUnpinDeck(w http.ResponseWriter, r *http.Request) {
	rt.handleDeckPinToggle(w, r, false)
}

func (rt *Router) handleDeckPinToggle(w http.ResponseWriter, r *http.Request, pin bool) {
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
	deckID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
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
	actorAgentID, _, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin pin deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var pinAt *time.Time
	var pinBy *string
	epingleVal := "desepingler"
	msgText := fmt.Sprintf("%s unpinned %q", whoName, deck.Title)
	if pin {
		pinAt = &now
		pinBy = &whoName
		epingleVal = "epingler"
		msgText = fmt.Sprintf("%s pinned %q", whoName, deck.Title)
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE deck_threads SET pinned_at = $1, pinned_by = $2 WHERE deck_id = $3 AND thread_id = $4
	`, pinAt, pinBy, deckID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("toggle pin deck %d in thread %d: %w", deckID, threadID, err))
		return
	}
	if deck.IsOrigin {
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3
		`, pinAt, pinBy, deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("sync origin pin deck %d: %w", deckID, err))
			return
		}
	}
	eventData := map[string]any{
		"par":         "humain",
		"qui":         whoName,
		"titre":       deck.Title,
		"document":    deckID,
		"fil":         threadID,
		"travail":     true,
		"epingle_doc": epingleVal,
	}
	mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, msgText, eventData, now)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit pin deck tx: %w", err))
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), threadID, mid, domain.MessageKindSystem)

	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deckToJSON(updated, true))
}

func (rt *Router) handleSetDeckAudience(w http.ResponseWriter, r *http.Request) {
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
		Audience       string `json:"audience"`
		LegacyAudience string `json:"destinataire"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aud := strings.ToLower(strings.TrimSpace(body.Audience))
	if aud == "" {
		aud = strings.ToLower(strings.TrimSpace(body.LegacyAudience))
	}
	switch aud {
	case "human":
		aud = "human"
	case "agents":
		aud = "agents"
	default:
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid audience value.", "Use 'human' or 'agents'."))
		return
	}
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deckID = deck.ID
	if deck.Nature == "decide" && aud == "agents" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A review deck to decide always targets the human.", "Keep audience as 'human'."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE decks SET audience = $1 WHERE id = $2
	`, aud, deck.ID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck audience: %w", err))
		return
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	woken := []string{}
	if deck.Audience != aud {
		toAgents := aud == "agents"
		title := deck.Title
		if name, werr := rt.deps.Content.WarnAgent(r.Context(), actor, threadID, deck.OwnerAgent, deck.CreatedSession, func(who, subject string) string {
			return domain.LineDeckReclassified(who, title, toAgents, deckID, threadID, subject)
		}); werr == nil && name != "" {
			woken = append(woken, name)
		}
	}
	out["woken"] = woken
	WriteJSON(w, http.StatusOK, out)
}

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
	out["pinned_at"] = formatTimePtr(pinAt)
	if pinBy != nil {
		out["pinned_by"] = *pinBy
	} else {
		out["pinned_by"] = nil
	}
	WriteJSON(w, http.StatusOK, out)
}

// isHumanReviewingHumanDeck returns true when the human operator is performing
// a mid-review action (verdict or remark) on a deck targeting the human. Such
// intermediate gestures must not wake agents before the final feedback gesture.
func (rt *Router) isHumanReviewingHumanDeck(ctx context.Context, actor domain.Actor, threadID, blockID int64) bool {
	if actor.Kind != domain.ActorOperator {
		return false
	}
	if rt.deps.DB != nil {
		var audience string
		if err := rt.deps.DB.QueryRow(ctx, `
			SELECT d.audience
			FROM blocks b
			JOIN decks d ON d.id = b.deck_id
			JOIN deck_threads dt ON dt.deck_id = b.deck_id AND dt.thread_id = $2
			WHERE b.id = $1
		`, blockID, threadID).Scan(&audience); err == nil {
			return strings.EqualFold(strings.TrimSpace(audience), "human")
		}
	}
	if rt.deps.Content != nil {
		if blk, err := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID); err == nil {
			if deck, derr := rt.deps.Content.GetDeck(ctx, actor, threadID, blk.DeckID, false); derr == nil {
				return strings.EqualFold(strings.TrimSpace(deck.Audience), "human")
			}
		}
	}
	return false
}

// warnBlockAuthor leaves a targeted breadcrumb for the author of a block after a
// mutation by someone else. It is best effort and returns the notified names.
func (rt *Router) warnBlockAuthor(ctx context.Context, actor domain.Actor, threadID, blockID int64, line func(who string, blockID int64, subject string) string) []string {
	woken := []string{}
	if rt.deps.Content == nil {
		return woken
	}
	blk, err := rt.deps.Content.GetBlockDetail(ctx, actor, threadID, blockID)
	if err != nil {
		return woken
	}
	name, err := rt.deps.Content.WarnAgent(ctx, actor, threadID, blk.CreatedBy, blk.CreatedSession, func(who, subject string) string {
		return line(who, blk.ID, subject)
	})
	if err == nil && name != "" {
		woken = append(woken, name)
	}
	return woken
}

// warnProposer leaves a breadcrumb for the author of a proposal that was just
// accepted or rejected.
func (rt *Router) warnProposer(ctx context.Context, actor domain.Actor, threadID, proposalID int64, accepted bool) []string {
	woken := []string{}
	if rt.deps.Content == nil || rt.deps.DB == nil {
		return woken
	}
	var byAgent, blockID int64
	var bySession *int64
	if err := rt.deps.DB.QueryRow(ctx, `
		SELECT p.by_agent, p.by_session, p.block_id
		FROM block_proposals p
		JOIN deck_threads dt ON dt.deck_id = p.deck_id AND dt.thread_id = $2
		WHERE p.id = $1
	`, proposalID, threadID).Scan(&byAgent, &bySession, &blockID); err != nil {
		return woken
	}
	name, err := rt.deps.Content.WarnAgent(ctx, actor, threadID, byAgent, bySession, func(who, subject string) string {
		return domain.LineProposalDecision(who, proposalID, blockID, accepted, threadID, subject)
	})
	if err == nil && name != "" {
		woken = append(woken, name)
	}
	return woken
}

// zipPreviewRefusal reports why an archive must not be listed: too many entries
// or a declared uncompressed size beyond the preview ceiling (an archive bomb
// signature). The archive is never extracted; only its directory is read.
func zipPreviewRefusal(files []*zip.File) string {
	if len(files) > maxZipPreviewEntries {
		return "too_many_entries"
	}
	var total uint64
	for _, f := range files {
		if f.UncompressedSize64 > maxZipPreviewUncompressed-total {
			return "uncompressed_too_large"
		}
		total += f.UncompressedSize64
	}
	return ""
}

// --- Multi-thread document attachment & detachment ---

func (rt *Router) checkLockedDeckEditableInThread(ctx context.Context, actor domain.Actor, deckID, originThreadID int64, isOrigin bool, accessMode string, ownerAgent int64) error {
	if rt.deps.Content == nil {
		return nil
	}
	var originHasActiveGW bool
	if !isOrigin {
		gw, err := rt.deps.Content.ThreadHasActiveGateway(ctx, originThreadID)
		if err != nil {
			return err
		}
		originHasActiveGW = gw
	}
	return rt.deps.Content.CanEditDeckInThread(ctx, actor, domain.Deck{
		ID:                     deckID,
		ThreadID:               originThreadID,
		OriginThreadID:         originThreadID,
		IsOrigin:               isOrigin,
		AccessMode:             accessMode,
		OriginHasActiveGateway: originHasActiveGW,
		OwnerAgent:             ownerAgent,
	})
}

func (rt *Router) handleAttachDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	var body struct {
		TargetThreadID *int64 `json:"target_thread_id"`
		AccessMode     string `json:"access_mode"`
		ReadOnly       bool   `json:"readonly"`
		Confirm        bool   `json:"confirm"`
		Audience       string `json:"audience"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	targetThreadID := threadID
	if body.TargetThreadID != nil && *body.TargetThreadID > 0 {
		resolvedID, err := rt.deps.Content.ResolveDeckIDInThread(r.Context(), actor, threadID, docID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		docID = resolvedID
		targetThreadID = *body.TargetThreadID
	}
	accessMode := body.AccessMode
	if body.ReadOnly && strings.TrimSpace(accessMode) == "" {
		accessMode = domain.DeckAccessModeRead
	}
	res, err := rt.deps.Content.AttachDeck(r.Context(), actor, targetThreadID, docID, app.AttachDeckOptions{
		AccessMode: accessMode,
		Confirm:    body.Confirm,
		Audience:   body.Audience,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	links, _ := rt.deps.Content.ListDeckThreads(r.Context(), actor, targetThreadID, res.DeckID)
	attachedJSON, attachedCount := deckThreadLinksToJSON(links)
	status := http.StatusCreated
	if res.AlreadyAttached {
		status = http.StatusOK
	}
	WriteJSON(w, status, map[string]any{
		"document_id":           res.DeckID,
		"deck_id":               res.DeckID,
		"title":                 res.Title,
		"origin_thread_id":      res.OriginThreadID,
		"target_thread_id":      res.TargetThreadID,
		"access_mode":           res.AccessMode,
		"effective_access_mode": res.EffectiveAccessMode,
		"audience":              res.Audience,
		"already":               res.AlreadyAttached,
		"message_id":            res.MessageID,
		"attached_threads":      attachedJSON,
		"attached_count":        attachedCount,
	})
}

func (rt *Router) handleDetachDeck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	var body struct {
		TargetThreadID *int64 `json:"target_thread_id"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	targetThreadID := threadID
	if body.TargetThreadID != nil && *body.TargetThreadID > 0 {
		resolvedID, err := rt.deps.Content.ResolveDeckIDInThread(r.Context(), actor, threadID, docID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		docID = resolvedID
		targetThreadID = *body.TargetThreadID
	}
	res, err := rt.deps.Content.DetachDeck(r.Context(), actor, targetThreadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"document_id":      res.DeckID,
		"deck_id":          res.DeckID,
		"title":            res.Title,
		"origin_thread_id": res.OriginThreadID,
		"target_thread_id": res.TargetThreadID,
		"detached":         true,
		"message_id":       res.MessageID,
	})
}

func (rt *Router) handleListDeckThreads(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	links, err := rt.deps.Content.ListDeckThreads(r.Context(), actor, threadID, docID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	allJSON := make([]map[string]any, 0, len(links))
	var resolvedDeckID, originThreadID int64
	for _, l := range links {
		if resolvedDeckID == 0 {
			resolvedDeckID = l.DeckID
		}
		if l.IsOrigin {
			originThreadID = l.ThreadID
		}
		allJSON = append(allJSON, deckThreadLinkToJSON(l))
	}
	if resolvedDeckID == 0 {
		resolvedDeckID = docID
	}
	attachedJSON, attachedCount := deckThreadLinksToJSON(links)
	WriteJSON(w, http.StatusOK, map[string]any{
		"document_id":      resolvedDeckID,
		"origin_thread_id": originThreadID,
		"threads":          allJSON,
		"attached_threads": attachedJSON,
		"attached_count":   attachedCount,
	})
}

func (rt *Router) handleSetDeckAttachmentAccessMode(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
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
	targetThreadID, err := parsePositiveID(r.PathValue("target_thread_id"), "target_thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		AccessMode string `json:"access_mode"`
		ReadOnly   *bool  `json:"readonly"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	accessMode := strings.TrimSpace(body.AccessMode)
	if accessMode == "" && body.ReadOnly != nil {
		if *body.ReadOnly {
			accessMode = domain.DeckAccessModeRead
		} else {
			accessMode = domain.DeckAccessModeEdit
		}
	}
	if accessMode == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'access_mode' is required.",
			"Provide access_mode ('edit' or 'read') or readonly (boolean).",
			apiv3.FieldProblem{Name: "access_mode", Problem: "must be 'edit' or 'read'"},
		))
		return
	}
	res, err := rt.deps.Content.SetDeckAttachmentAccessMode(r.Context(), actor, threadID, docID, targetThreadID, accessMode)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if res.MessageID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), targetThreadID, res.MessageID, domain.MessageKindSystem)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"document_id":           res.DeckID,
		"deck_id":               res.DeckID,
		"title":                 res.Title,
		"origin_thread_id":      res.OriginThreadID,
		"target_thread_id":      res.TargetThreadID,
		"access_mode":           res.AccessMode,
		"effective_access_mode": res.EffectiveAccessMode,
		"changed":               res.Changed,
		"message_id":            res.MessageID,
	})
}
