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
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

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
	rt.mux.HandleFunc("GET /api/v3/ui/threads/{thread_id}/gateways", rt.handleListGateways)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/revoke", rt.handleRevokeGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/extend", rt.handleExtendGateway)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/gateways/{pid}/rearm", rt.handleRearmGateway)

	rt.mux.HandleFunc("POST /api/v3/gateway/activate", rt.handleActivateGateway)
	rt.mux.HandleFunc("GET /api/v3/gateway/thread", rt.handleGetGatewayThread)
	rt.mux.HandleFunc("GET /api/v3/gateway/wait", rt.handleWaitGateway)
	rt.mux.HandleFunc("POST /api/v3/gateway/messages", rt.handlePostGatewayMessage)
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
	out := documentToJSON(doc, true)
	humanName := rt.lookupHumanDisplayName(r.Context(), actor.UserID)
	out["human_state"] = map[string]any{
		"human":     nullableString(humanName),
		"state":     "new",
		"comment":   nil,
		"opened_at": nil,
		"filed_at":  nil,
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
	att, err := rt.deps.Content.UploadAttachment(r.Context(), actor, threadID, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if att.MessageID != nil {
		rt.publishThreadMessageWakeup(r.Context(), threadID, *att.MessageID, domain.MessageKindMessage)
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"attachment": attachmentToJSON(att),
	})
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
		defer func() { _ = file.Close() }() // read-only multipart body
		data, err := io.ReadAll(io.LimitReader(file, apiv3.AttachmentMaxBytes+1))
		if err != nil {
			return app.UploadAttachmentInput{}, fmt.Errorf("read multipart file: %w", err)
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
			ContentType:        resolveAttachmentContentType(name, partCT, data),
			Data:               data,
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

	// 3. Raw binary body upload (used by contract suite).
	limited := http.MaxBytesReader(w, r.Body, apiv3.AttachmentMaxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return app.UploadAttachmentInput{}, domain.NewRefusal(
				http.StatusRequestEntityTooLarge,
				apiv3.CodeAttachmentTooLarge,
				"Attachment exceeds the 100 MiB size limit.",
				"Upload a smaller file.",
			)
		}
		return app.UploadAttachmentInput{}, fmt.Errorf("read attachment body: %w", err)
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = strings.TrimSpace(r.Header.Get("X-Filename"))
	}
	carrier := parseCarrierFlag(r, nil)
	return app.UploadAttachmentInput{
		Name:               name,
		ContentType:        resolveAttachmentContentType(name, rawCT, data),
		Data:               data,
		SkipCarrierMessage: !carrier,
	}, nil
}

func resolveAttachmentContentType(name, rawCT string, data []byte) string {
	mt, _, err := mime.ParseMediaType(rawCT)
	if err == nil {
		mt = strings.ToLower(strings.TrimSpace(mt))
	} else {
		mt = strings.ToLower(strings.TrimSpace(rawCT))
	}
	if mt != "" && mt != "application/octet-stream" {
		return mt
	}
	if ext := strings.ToLower(path.Ext(strings.TrimSpace(name))); ext != "" {
		if byExt := mime.TypeByExtension(ext); byExt != "" {
			if parsed, _, err := mime.ParseMediaType(byExt); err == nil && parsed != "" {
				return strings.ToLower(parsed)
			}
		}
		switch ext {
		case ".webp":
			return "image/webp"
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".svg":
			return "image/svg+xml"
		case ".pdf":
			return "application/pdf"
		case ".zip":
			return "application/zip"
		}
	}
	if len(data) > 0 {
		sample := data
		if len(sample) > 512 {
			sample = sample[:512]
		}
		detected := http.DetectContentType(sample)
		if parsed, _, err := mime.ParseMediaType(detected); err == nil && parsed != "" {
			return strings.ToLower(parsed)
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

	w.Header().Set("Content-Type", att.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", att.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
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
	_, rc, err := rt.deps.Content.DownloadAttachment(r.Context(), actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_ = rc.Close()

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
		raw, err := io.ReadAll(io.LimitReader(rc, 25<<20))
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "read_failed"})
			return
		}
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"id": att.ID, "state": "unavailable", "reason": "invalid_zip"})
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
		raw, _ := io.ReadAll(io.LimitReader(rc, 10<<20))
		pages := estimatePDFPages(raw)
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":    att.ID,
			"state": "ready",
			"pdf": map[string]any{
				"pages":     pages,
				"format_pt": nil,
			},
			"kind":         "pdf",
			"content_type": att.ContentType,
			"size":         att.SizeBytes,
			"name":         att.Name,
		})
		return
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
	maxThumbnailPixels    = 64_000_000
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

	att, rc, err := rt.downloadAttachmentForRequest(r, actor, threadID, attID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	defer func() { _ = rc.Close() }()

	etag := fmt.Sprintf("%q", att.SHA256+"-"+sizeParam)
	if r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if !strings.HasPrefix(att.ContentType, "image/") {
		WriteError(w, r, rt.deps.Logger, domain.NotFound("thumbnail_unavailable", "Thumbnail is not available for this attachment type.", "Download the attachment directly."))
		return
	}
	if att.ContentType == "image/webp" {
		raw, err := io.ReadAll(io.LimitReader(rc, 25<<20))
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("read webp thumbnail: %w", err))
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	var hdrBuf bytes.Buffer
	cfg, _, err := image.DecodeConfig(io.TeeReader(rc, &hdrBuf))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound("thumbnail_unavailable", "Unable to decode image for thumbnail.", "Download the attachment directly."))
		return
	}
	if cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxThumbnailDimension || cfg.Height > maxThumbnailDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxThumbnailPixels {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusRequestEntityTooLarge,
			"image_too_large",
			fmt.Sprintf("Image dimensions (%dx%d) exceed thumbnail decoding limits.", cfg.Width, cfg.Height),
			"Download the attachment directly instead of requesting a thumbnail.",
		))
		return
	}
	img, format, err := image.Decode(io.MultiReader(&hdrBuf, rc))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound("thumbnail_unavailable", "Unable to decode image for thumbnail.", "Download the attachment directly."))
		return
	}

	thumb := resizeImageMaxSide(img, maxSide)
	var buf bytes.Buffer
	outCT := "image/jpeg"
	if format == "png" || format == "gif" {
		outCT = "image/png"
		if err := png.Encode(&buf, thumb); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("encode png thumbnail: %w", err))
			return
		}
	} else {
		if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 82}); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("encode jpeg thumbnail: %w", err))
			return
		}
	}

	w.Header().Set("Content-Type", outCT)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func resizeImageMaxSide(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxSide && sh <= maxSide) {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxSide
		dh = max(1, sh*maxSide/sw)
	} else {
		dh = maxSide
		dw = max(1, sw*maxSide/sh)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + y*sh/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + x*sw/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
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
		Title    string              `json:"title"`
		Nature   string              `json:"nature"`
		Audience string              `json:"audience"`
		State    string              `json:"state"`
		Choices  []domain.DeckChoice `json:"choices"`
		Display  string              `json:"display"`
		Pinned   bool                `json:"pinned"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	deck, err := rt.deps.Content.CreateDeck(r.Context(), actor, threadID, app.CreateDeckInput{
		Title:    body.Title,
		Nature:   body.Nature,
		Audience: body.Audience,
		State:    body.State,
		Choices:  body.Choices,
		Pinned:   body.Pinned,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, deckToJSON(deck, true))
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
	items := make([]map[string]any, 0, len(list))
	for _, dk := range list {
		item := deckToJSON(dk, false)
		modAt := dk.CreatedAt
		remarkCount := 0
		toReview := 0
		if rt.deps.DB != nil {
			var (
				bc     int
				tr     int
				maxUpd *time.Time
			)
			if err := rt.deps.DB.QueryRow(r.Context(), `
				SELECT
					COUNT(*),
					COUNT(*) FILTER (WHERE type <> 'section' AND status IN ('to_review', 'a_voir')),
					MAX(updated_at)
				FROM blocks
				WHERE deck_id = $1 AND archived_at IS NULL
			`, dk.ID).Scan(&bc, &tr, &maxUpd); err == nil {
				item["block_count"] = bc
				toReview = tr
				if maxUpd != nil && maxUpd.After(modAt) {
					modAt = *maxUpd
				}
			}
			_ = rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM block_remarks WHERE deck_id = $1`, dk.ID).Scan(&remarkCount)
		}
		item["audience_human"] = nullableString(humanName)
		item["modified_at"] = modAt.UTC().Format(time.RFC3339Nano)
		item["remarks"] = remarkCount
		item["to_review"] = toReview
		item["human_state"] = rt.lookupDeckHumanState(r.Context(), actor.UserID, dk.ID, humanName)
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
	out := deckToJSON(deck, true)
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
	toReview := 0
	for _, b := range deck.Blocks {
		if b.UpdatedAt.After(modAt) {
			modAt = b.UpdatedAt
		}
		openPropsTotal += len(b.OpenProposals)
		if b.ArchivedAt == nil && b.Type != "section" && b.Status != nil && (*b.Status == "to_review" || *b.Status == "a_voir") {
			humanCommented := false
			for _, rm := range b.Remarks {
				if strings.EqualFold(rm.Author.AgentType, "human") || strings.EqualFold(rm.Author.AgentType, "humain") {
					humanCommented = true
					break
				}
			}
			if !humanCommented {
				toReview++
			}
		}
	}
	globalRemarks := make([]map[string]any, 0, len(deck.GlobalRemarks))
	for _, rm := range deck.GlobalRemarks {
		globalRemarks = append(globalRemarks, remarkToJSON(rm))
	}

	out["modified_at"] = modAt.UTC().Format(time.RFC3339Nano)
	out["global_remarks"] = globalRemarks
	out["open_proposals"] = openPropsTotal
	out["to_review"] = toReview
	out["human_state"] = rt.lookupDeckHumanState(r.Context(), actor.UserID, deck.ID, humanName)
	if fb := rt.lookupDeckFeedback(r.Context(), threadID, deck.ID, deck.Nature); fb != nil {
		out["feedback"] = fb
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
		var total int
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT COUNT(*) FROM block_remarks WHERE thread_id = $1 AND deck_id = $2
		`, threadID, deckID).Scan(&total)

		rows, qErr := rt.deps.DB.Query(r.Context(), `
			SELECT
				br.id, br.block_id, br.body, br.at, br.anchor, br.anchor_version,
				br.resolved_at, br.resolved_by,
				a.id, a.name, m.name, a.agent_type, a.repo,
				br.by_session, s.code, s.role,
				b.version
			FROM block_remarks br
			JOIN agents a ON a.id = br.by_agent
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = br.by_session
			LEFT JOIN blocks b ON b.id = br.block_id
			WHERE br.thread_id = $1 AND br.deck_id = $2 AND br.id > $3
			ORDER BY br.id ASC
			LIMIT $4
		`, threadID, deckID, afterID, limit+1)
		if qErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list deck remarks %d: %w", deckID, qErr))
			return
		}
		defer rows.Close()

		for rows.Next() {
			var (
				id           int64
				blockID      *int64
				body         string
				at           time.Time
				anchorRaw    []byte
				anchorVer    *int
				resolvedAt   *time.Time
				resolvedBy   *string
				author       domain.ActorIdentity
				sessionCode  *string
				sessionRole  *string
				blockVersion *int
			)
			if err := rows.Scan(
				&id, &blockID, &body, &at, &anchorRaw, &anchorVer,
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
			items = append(items, map[string]any{
				"id":             id,
				"block":          blockID,
				"block_id":       blockID,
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
		WriteJSON(w, http.StatusOK, map[string]any{
			"items":       items,
			"total":       total,
			"has_more":    hasMore,
			"next_cursor": nextCursor,
		})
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
	if text == "" || len(text) > domain.RemarkBodyMaxLen {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Remark body must be 1..4000 characters.", "Provide a non-empty remark body."))
		return
	}
	deck, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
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
	var remarkID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO block_remarks (block_id, deck_id, thread_id, body, by_agent, by_session, at)
		VALUES (NULL, $1, $2, $3, $4, $5, $6)
		RETURNING id
	`, deckID, threadID, text, byAgent, bySession, now).Scan(&remarkID)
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
		"woke":        nil,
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
		WriteJSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0})
		return
	}
	var exists bool
	if err := rt.deps.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM blocks WHERE id = $1 AND thread_id = $2)`, blockID, threadID).Scan(&exists); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("check block %d: %w", blockID, err))
		return
	}
	if !exists {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID and thread ID."))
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
		"items": items,
		"total": len(items),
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
			SELECT EXISTS(SELECT 1 FROM decks WHERE id = $1 AND thread_id = $2)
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
		Type       string `json:"type"`
		Content    string `json:"content"`
		Attachment *int64 `json:"attachment"`
		Caption    string `json:"caption"`
		After      *int64 `json:"after"`
		Confirm    bool   `json:"confirm"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.deps.Content.AddBlock(r.Context(), actor, threadID, deckID, app.AddBlockInput{
		Type:         body.Type,
		Content:      body.Content,
		AttachmentID: body.Attachment,
		Caption:      body.Caption,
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"block": blockToJSON(blk),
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
		Body          string `json:"body"`
		AnchorVersion *int   `json:"anchor_version"`
		ReplyTo       *int64 `json:"reply_to"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rm, err := rt.deps.Content.AddBlockRemark(r.Context(), actor, threadID, blockID, app.AddBlockRemarkInput{
		Body:          body.Body,
		AnchorVersion: body.AnchorVersion,
		ReplyTo:       body.ReplyTo,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"block_id": blockID,
		"remark":   remarkToJSON(rm),
	})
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
		"woken":    nil,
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
		Name      string `json:"name"`
		DurationH int    `json:"duration_h"`
		History   *bool  `json:"history"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Content.CreateGateway(r.Context(), actor, threadID, app.CreateGatewayInput{
		Name:           body.Name,
		DurationHours:  body.DurationH,
		IncludeHistory: body.History,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	out["code"] = res.Code
	WriteJSON(w, http.StatusCreated, out)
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
	baseURL := "http://" + r.Host
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		baseURL = "https://" + r.Host
	}
	items := make([]map[string]any, 0, len(list))
	for _, gw := range list {
		item := gatewayToJSON(gw, now)
		item["code"] = nil
		item["link"] = nil
		item["doc"] = nil
		item["to_send"] = nil
		if code, ok := rt.deps.Content.RecomputeGatewayCode(gw, now); ok {
			link := baseURL + "/guest#" + code
			item["code"] = code
			item["link"] = link
			item["to_send"] = fmt.Sprintf("%s\nCode: %s", link, code)
		}
		item["doc_link"] = baseURL + "/passerelle/doc"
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
	gw, err := rt.deps.Content.RevokeGateway(r.Context(), actor, threadID, gwID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(gw, rt.deps.Clock.Now().UTC()))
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
	gw, err := rt.deps.Content.ExtendGateway(r.Context(), actor, threadID, gwID, body.DurationHours)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, gatewayToJSON(gw, rt.deps.Clock.Now().UTC()))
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
		DurationHours int `json:"duration_h"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	res, err := rt.deps.Content.RearmGateway(r.Context(), actor, threadID, gwID, body.DurationHours)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := gatewayToJSON(res.Gateway, rt.deps.Clock.Now().UTC())
	out["code"] = res.Code
	WriteJSON(w, http.StatusOK, out)
}

func (rt *Router) handleActivateGateway(w http.ResponseWriter, r *http.Request) {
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

func (rt *Router) handleGetGatewayThread(w http.ResponseWriter, r *http.Request) {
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
	if len(view.Messages) > 0 || waitSec <= 0 {
		WriteJSON(w, http.StatusOK, rt.enrichGuestViewJSON(r.Context(), view))
		return
	}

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
		case <-eventCh:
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
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Content string `json:"content"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	msgID, gw, err := rt.deps.Content.PostGatewayMessage(r.Context(), actor, body.Content)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rt.publishThreadMessageWakeup(r.Context(), gw.ThreadID, msgID, domain.MessageKindMessage)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":        msgID,
		"thread_id": gw.ThreadID,
		"author":    gw.Name,
		"content":   strings.TrimSpace(body.Content),
	})
}

func (rt *Router) handleDepositGatewayDocument(w http.ResponseWriter, r *http.Request) {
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

func actorIdentityToJSON(a domain.ActorIdentity) map[string]any {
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

func deckToJSON(d domain.Deck, includeBlocks bool) map[string]any {
	choices := d.Choices
	if len(choices) == 0 && (d.Nature == "decide" || d.Nature == "trancher") {
		choices = domain.DefaultDeckChoices()
	}
	choicesOut := make([]map[string]any, 0, len(choices))
	for _, c := range choices {
		choicesOut = append(choicesOut, map[string]any{
			"key":    c.Key,
			"label":  c.Label,
			"resume": c.Resume || c.Key == "a_refaire" || c.Key == "to_redo",
		})
	}
	state := d.State
	if state == "" {
		state = "ready"
	}
	round := d.Round
	if round <= 0 {
		round = 1
	}
	out := map[string]any{
		"id":                 d.ID,
		"thread_id":          d.ThreadID,
		"title":              d.Title,
		"nature":             d.Nature,
		"choices":            choicesOut,
		"audience":           d.Audience,
		"state":              state,
		"round":              round,
		"ready_at":           formatTimePtr(d.ReadyAt),
		"reviewed_at":        formatTimePtr(d.ReviewedAt),
		"legacy_document_id": d.LegacyDocumentID,
		"owner":              actorIdentityToJSON(d.Owner),
		"created_at":         d.CreatedAt.UTC().Format(time.RFC3339Nano),
		"archived":           d.ArchivedAt != nil,
		"archived_at":        formatTimePtr(d.ArchivedAt),
		"archived_by":        emptyToNil(d.ArchivedBy),
		"pinned":             d.PinnedAt != nil,
		"pinned_at":          formatTimePtr(d.PinnedAt),
		"pinned_by":          emptyToNil(d.PinnedBy),
		"block_count":        len(d.Blocks),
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

func blockToJSON(b domain.Block) map[string]any {
	remarks := make([]map[string]any, 0, len(b.Remarks))
	for _, rm := range b.Remarks {
		remarks = append(remarks, remarkToJSONWithBlockVersion(rm, b.Version))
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
	return map[string]any{
		"id":             b.ID,
		"document_id":    b.DeckID,
		"deck_id":        b.DeckID,
		"thread_id":      b.ThreadID,
		"position":       b.Position,
		"round":          b.Round,
		"type":           b.Type,
		"content":        b.Content,
		"title":          sectionTitle,
		"description":    sectionDesc,
		"attachment":     attObj,
		"caption":        b.Caption,
		"section":        b.SectionID,
		"status":         b.Status,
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
	return remarkToJSONWithBlockVersion(rm, 0)
}

func remarkToJSONWithBlockVersion(rm domain.BlockRemark, blockVersion int) map[string]any {
	anchor := parseRawJSONOrNil(rm.Anchor)
	var anchorState any
	if anchor != nil {
		if blockVersion > 0 && rm.AnchorVersion != nil && *rm.AnchorVersion != blockVersion {
			anchorState = "modified"
		} else {
			anchorState = "intact"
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
		"history_scope": gw.HistoryScope(),
		"created_by":    gw.CreatedBy,
		"created_at":    gw.CreatedAt.UTC().Format(time.RFC3339Nano),
		"expires_on":    gw.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"activated_at":  formatTimePtr(gw.ActivatedAt),
		"seen_on":       formatTimePtr(gw.LastSeenAt),
		"revoked_on":    formatTimePtr(gw.RevokedAt),
		"revoked_by":    emptyToNil(gw.RevokedByUser),
	}
}

func guestViewToJSON(v app.GuestView) map[string]any {
	msgs := make([]map[string]any, 0, len(v.Messages))
	for _, m := range v.Messages {
		authorKind := m.AuthorKind
		if authorKind == "" {
			authorKind = m.Kind
		}
		msgs = append(msgs, map[string]any{
			"id":         m.ID,
			"kind":       authorKind,
			"type":       m.Kind,
			"access":     nil,
			"author":     m.Author,
			"content":    m.Content,
			"at":         m.CreatedAt.UTC().Format(time.RFC3339Nano),
			"answer_to":  nil,
			"document":   nil,
			"attachment": nil,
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
		"allowed":         []string{"read", "write", "deposit a document", "wait"},
		"history_scope":   v.Gateway.HistoryScope(),
		"older":           v.Gateway.SinceMessageID != nil,
		"help":            "Guest gateway: this thread only. Use X-Agora-Passerelle header.",
		"messages":        msgs,
		"documents":       docs,
		"documents_total": len(docs),
		"last":            v.LastID,
		"more_remaining":  false,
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

func (rt *Router) lookupDeckFeedback(ctx context.Context, threadID, deckID int64, nature string) map[string]any {
	if rt.deps.DB == nil || nature != "decide" {
		return nil
	}
	var feedbackAt time.Time
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT created_at
		FROM messages
		WHERE thread_id = $1
		  AND event = 'document'
		  AND (event_data->>'document') ~ '^[0-9]+$'
		  AND (event_data->>'document')::bigint = $2
		  AND (COALESCE((event_data->>'travail')::boolean, false) OR COALESCE((event_data->>'deck')::boolean, false))
		  AND (
		        COALESCE((event_data->>'retours')::boolean, false)
		     OR COALESCE((event_data->>'feedback')::boolean, false)
		     OR COALESCE((event_data->>'fini')::boolean, false)
		     OR COALESCE((event_data->>'done')::boolean, false)
		  )
		ORDER BY id DESC
		LIMIT 1
	`, threadID, deckID).Scan(&feedbackAt)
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
		err := rt.deps.DB.QueryRow(ctx, `
			SELECT id, owner_user_id, team_id, subject, state
			FROM threads
			WHERE id = $1
		`, threadID).Scan(&ts.ID, &ts.OwnerUserID, &ts.TeamID, &ts.Subject, &ts.State)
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
			return domain.ThreadSummary{}, domain.Forbidden(apiv3.CodeNotParticipant, "You are not a participant of this thread.", "Join the thread first.")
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
	choices := deck.Choices
	if len(choices) == 0 && deck.Nature == "decide" {
		choices = domain.DefaultDeckChoices()
	}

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

	// Collect all human agent IDs belonging to this operator so their own remarks are matched.
	humanIDs := []int64{humanAgentID}
	hRows, hErr := rt.deps.DB.Query(r.Context(), `
		SELECT a.id
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE m.owner_user_id = $1 AND a.agent_type IN ('human', 'humain')
	`, actor.UserID)
	if hErr == nil {
		defer hRows.Close()
		for hRows.Next() {
			var id int64
			if hRows.Scan(&id) == nil && id != humanAgentID {
				humanIDs = append(humanIDs, id)
			}
		}
	}

	// Load unresolved remarks authored by this human on the deck.
	allMyRemarks := make([]domain.BlockRemark, 0)
	rRows, rErr := rt.deps.DB.Query(r.Context(), `
		SELECT id, block_id, deck_id, thread_id, body, by_agent, at, anchor, anchor_version
		FROM block_remarks
		WHERE deck_id = $1 AND thread_id = $2 AND resolved_at IS NULL AND by_agent = ANY($3)
		ORDER BY id ASC
	`, deckID, threadID, humanIDs)
	if rErr != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load human remarks: %w", rErr))
		return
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
		if err := rt.upsertDeckReadFiled(r.Context(), tx, actor.UserID, deckID, comment, true, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("file deck read: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deckID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck reviewed on send: %w", err))
			return
		}
		mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, humanAgentID, content, eventData, now)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		msgIDPtr = &mid
	} else {
		// Validate & file: resolve the human's open remarks and file the deck.
		if len(myRemarks) > 0 {
			remIDs := make([]int64, 0, len(myRemarks))
			for _, rm := range myRemarks {
				remIDs = append(remIDs, rm.ID)
			}
			if _, err := tx.Exec(r.Context(), `
				UPDATE block_remarks
				SET resolved_at = $1, resolved_by = $2
				WHERE id = ANY($3)
			`, now, whoName, remIDs); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("resolve remarks on validate: %w", err))
				return
			}
		}
		if err := rt.upsertDeckReadFiled(r.Context(), tx, actor.UserID, deckID, comment, true, now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("file deck read on validate: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deckID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck reviewed on validate: %w", err))
			return
		}
		if deck.Nature == "decide" {
			eventData := map[string]any{
				"par":         "humain",
				"qui":         whoName,
				"titre":       deck.Title,
				"document":    deckID,
				"fil":         threadID,
				"travail":     true,
				"archive_doc": "archiver",
				"fini":        true,
				"range":       true,
			}
			content := fmt.Sprintf("%s finished with %q", whoName, deck.Title)
			mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, humanAgentID, content, eventData, now)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			msgIDPtr = &mid
		}
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit feedback tx: %w", err))
		return
	}

	if msgIDPtr != nil {
		rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{
			"thread_id":  threadID,
			"message_id": *msgIDPtr,
		})
	}

	var respMsgID any
	if action == "send" && msgIDPtr != nil {
		respMsgID = *msgIDPtr
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"action":      action,
		"document_id": deckID,
		"thread_id":   threadID,
		"message_id":  respMsgID,
		"state":       "filed",
		"comment":     comment,
		"resuming":    action == "send",
		"woken":       []string{},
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
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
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

	pos, err := computeInsertPosition(r.Context(), tx, deckID, body.After)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks SET position = position + 1 WHERE deck_id = $1 AND position >= $2
	`, deckID, pos); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("shift blocks for section: %w", err))
		return
	}

	var blockID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO blocks (deck_id, thread_id, position, type, content, status, version, created_by, created_at, owner_agent, updated_by, updated_at)
		VALUES ($1, $2, $3, 'section', $4, NULL, 1, $5, $6, $5, $5, $6)
		RETURNING id
	`, deckID, threadID, pos, content, humanAgentID, now).Scan(&blockID); err != nil {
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

	blk, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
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
	err := tx.QueryRow(ctx, `SELECT position FROM blocks WHERE id = $1 AND deck_id = $2`, *after, deckID).Scan(&afterPos)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Reference block not found in this deck.", "Verify the 'after' block ID.")
		}
		return 0, fmt.Errorf("lookup after block: %w", err)
	}
	return afterPos + 1, nil
}

func (rt *Router) loadBlockJSON(ctx context.Context, threadID, blockID int64) (map[string]any, error) {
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
		LEFT JOIN agents ao ON ao.id = b.owner_agent
		LEFT JOIN agents au ON au.id = b.updated_by
		LEFT JOIN attachments att ON att.id = b.attachment_id
		WHERE b.id = $1 AND b.thread_id = $2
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
		deckID       int64
		blkType      string
		blkVer       int
		blkArchived  *time.Time
		deckArchived *time.Time
		blkContent   *string
		blkAttID     *int64
		blkCaption   *string
		blkStatus    *string
	)
	err = tx.QueryRow(r.Context(), `
		SELECT b.deck_id, b.type, b.version, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1 AND b.thread_id = $2
		FOR UPDATE OF b
	`, blockID, threadID).Scan(&deckID, &blkType, &blkVer, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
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
	if body.Version > 0 && body.Version != blkVer {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeStaleVersion, fmt.Sprintf("Block version mismatch: expected %d, current is %d.", body.Version, blkVer), "Reload the deck and retry."))
		return
	}

	type blockOrderRow struct {
		id       int64
		blkType  string
		archived bool
	}
	rows, err := tx.Query(r.Context(), `
		SELECT id, type, archived_at IS NOT NULL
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
		if rows.Scan(&row.id, &row.blkType, &row.archived) == nil {
			ordered = append(ordered, row)
		}
	}
	rows.Close()

	// Find the moving slice (either just blockID, or the section + its following non-section blocks).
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
	if body.WithBlocks && blkType == "section" {
		for endIdx < len(ordered) && ordered[endIdx].blkType != "section" {
			endIdx++
		}
	}
	moving := make([]blockOrderRow, endIdx-startIdx)
	copy(moving, ordered[startIdx:endIdx])
	movingSet := make(map[int64]bool, len(moving))
	for _, m := range moving {
		movingSet[m.id] = true
	}
	if body.After != nil && *body.After > 0 && movingSet[*body.After] {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Cannot move a block after itself.", "Choose another target position."))
		return
	}

	remaining := make([]blockOrderRow, 0, len(ordered)-len(moving))
	for _, row := range ordered {
		if !movingSet[row.id] {
			remaining = append(remaining, row)
		}
	}

	insertAt := len(remaining)
	if body.After != nil {
		if *body.After == 0 {
			insertAt = 0
		} else {
			found := false
			for i, row := range remaining {
				if row.id == *body.After {
					insertAt = i + 1
					found = true
					break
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

	blk, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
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
		blkVer         int
		blkPos         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		deckOwnerAgent int64
		deckRound      int
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
	)
	err = tx.QueryRow(r.Context(), `
		SELECT b.version, b.position, b.archived_at, d.archived_at,
		       d.owner_agent, d.round,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1 AND b.thread_id = $2
		FOR UPDATE OF b
	`, blockID, threadID).Scan(&blkVer, &blkPos, &blkArchived, &deckArchived, &deckOwnerAgent, &deckRound, &blkContent, &blkAttID, &blkCaption, &blkStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for archive: %w", err))
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deckOwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit block archive tx: %w", err))
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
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
		LEFT JOIN blocks b ON b.id = r.block_id
		LEFT JOIN agents a ON a.id = r.by_agent
		WHERE r.id = $1 AND r.thread_id = $2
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
		deckID       int64
		blkType      string
		blkVer       int
		blkPos       int
		blkArchived  *time.Time
		deckArchived *time.Time
		blkContent   *string
		blkAttID     *int64
		blkCaption   *string
		blkStatus    *string
	)
	err = tx.QueryRow(r.Context(), `
		SELECT b.deck_id, b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		WHERE b.id = $1 AND b.thread_id = $2
		FOR UPDATE OF b
	`, blockID, threadID).Scan(&deckID, &blkType, &blkVer, &blkPos, &blkArchived, &deckArchived, &blkContent, &blkAttID, &blkCaption, &blkStatus)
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
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit correction tx: %w", err))
		return
	}

	propJSON, err := rt.loadProposalJSON(r.Context(), threadID, propID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken":    nil,
	})
}

func (rt *Router) loadProposalJSON(ctx context.Context, threadID, proposalID int64) (map[string]any, error) {
	var (
		p            domain.BlockProposal
		authorName   string
		authorType   string
		deciderName  *string
		blockVer     int
		blockType    string
		baseContent  *string
		baseCaption  *string
	)
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT p.id, p.block_id, p.deck_id, p.thread_id, p.operation, p.content, p.caption, p.reason,
		       p.version_base, p.state, p.by_agent, p.by_session, p.at,
		       p.decided_by, p.decided_at, p.decision_reason, p.result_version,
		       COALESCE(a.name, ''), COALESCE(a.agent_type, ''), ad.name,
		       b.version, b.type, bv.content, bv.caption
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		LEFT JOIN agents a ON a.id = p.by_agent
		LEFT JOIN agents ad ON ad.id = p.decided_by
		LEFT JOIN block_versions bv ON bv.block_id = p.block_id AND bv.version = p.version_base
		WHERE p.id = $1 AND p.thread_id = $2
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
	out, err := rt.loadProposalJSON(r.Context(), threadID, proposalID)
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
	err = tx.QueryRow(r.Context(), `
		SELECT p.block_id, p.operation, p.content, p.caption, p.version_base, p.state,
		       b.owner_agent, b.type, b.version, b.position, b.content, b.attachment_id,
		       b.caption, b.status, b.archived_at, d.archived_at
		FROM block_proposals p
		JOIN blocks b ON b.id = p.block_id
		JOIN decks d ON d.id = p.deck_id
		WHERE p.id = $1 AND p.thread_id = $2
		FOR UPDATE OF p, b
	`, proposalID, threadID).Scan(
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

	propJSON, err := rt.loadProposalJSON(r.Context(), threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blkJSON, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"block":    blkJSON,
		"woken":    nil,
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
		WHERE p.id = $1 AND p.thread_id = $2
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
	propJSON, err := rt.loadProposalJSON(r.Context(), threadID, proposalID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"proposal": propJSON,
		"woken":    nil,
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
		SELECT state, by_agent FROM block_proposals WHERE id = $1 AND thread_id = $2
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
	propJSON, err := rt.loadProposalJSON(r.Context(), threadID, proposalID)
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
	if deck.ArchivedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(apiv3.CodeDocumentArchived, "This deck is archived.", "Restore the deck first."))
		return
	}
	if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	actorAgentID, actorSessionID, whoName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	uploadIn, err := extractAttachmentUpload(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	uploadIn.SkipCarrierMessage = true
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
	var afterPtr *int64
	if rawAfter := strings.TrimSpace(r.URL.Query().Get("after")); rawAfter != "" {
		v, pErr := strconv.ParseInt(rawAfter, 10, 64)
		if pErr != nil || v < 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid 'after' block ID.", "Provide a non-negative integer."))
			return
		}
		afterPtr = &v
	}

	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin deck file tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckState string
		deckRound int
	)
	if err := tx.QueryRow(r.Context(), `
		SELECT state, round FROM decks WHERE id = $1 AND thread_id = $2 FOR UPDATE
	`, deckID, threadID).Scan(&deckState, &deckRound); err != nil {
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
			UPDATE decks SET round = $1, state = 'draft' WHERE id = $2 AND thread_id = $3
		`, deckRound, deckID, threadID); err != nil {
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
	status := "to_review"
	var blockID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO blocks (
			deck_id, thread_id, position, round, type, attachment_id, caption, status, version,
			created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at
		)
		VALUES ($1, $2, $3, $4, 'attachment', $5, $6, $7, 1, $8, $9, $10, $8, $8, $9, $10)
		RETURNING id
	`, deckID, threadID, pos, deckRound, att.ID, captionPtr, status, actorAgentID, actorSessionID, now).Scan(&blockID); err != nil {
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
	if msgID > 0 {
		rt.publishThreadMessageWakeup(r.Context(), threadID, msgID, domain.MessageKindSystem)
	}

	blkJSON, err := rt.loadBlockJSON(r.Context(), threadID, blockID)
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin archive deck tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var msgIDPtr *int64
	if done && actor.Kind == domain.ActorOperator {
		comment := "read"
		if deck.Nature == "decide" {
			comment = "decided"
		}
		if err := rt.upsertDeckReadFiled(r.Context(), tx, actor.UserID, deckID, comment, deck.Nature == "decide", now); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("file deck on done: %w", err))
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET state = 'reviewed', reviewed_at = $1 WHERE id = $2 AND thread_id = $3
		`, now, deckID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark deck reviewed on done: %w", err))
			return
		}
		if deck.Nature == "decide" {
			eventData := map[string]any{
				"par":         "humain",
				"qui":         whoName,
				"titre":       deck.Title,
				"document":    deckID,
				"fil":         threadID,
				"travail":     true,
				"archive_doc": "archiver",
				"fini":        true,
				"range":       true,
			}
			mid, err := rt.insertDeckSystemMessage(r.Context(), tx, th, actorAgentID, fmt.Sprintf("%s finished with %q", whoName, deck.Title), eventData, now)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			msgIDPtr = &mid
		}
	} else {
		if err := rt.deps.Content.CanEditDeck(r.Context(), actor, deck.OwnerAgent); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET archived_at = $1, archived_by = $2 WHERE id = $3 AND thread_id = $4
		`, now, whoName, deckID, threadID); err != nil {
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
		rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": *msgIDPtr})
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	out["woken"] = []string{}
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
		UPDATE decks SET archived_at = NULL, archived_by = NULL WHERE id = $1 AND thread_id = $2
	`, deckID, threadID); err != nil {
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
	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": mid})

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
		UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3 AND thread_id = $4
	`, pinAt, pinBy, deckID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("toggle pin deck %d: %w", deckID, err))
		return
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
	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": mid})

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
	case "human", "humain":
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
	if deck.Nature == "decide" && aud == "agents" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "A review deck to decide always targets the human.", "Keep audience as 'human'."))
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE decks SET audience = $1 WHERE id = $2 AND thread_id = $3
	`, aud, deckID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update deck audience: %w", err))
		return
	}
	updated, err := rt.deps.Content.GetDeck(r.Context(), actor, threadID, deckID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := deckToJSON(updated, true)
	out["woken"] = nil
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
	rt.publishUIEvent(r.Context(), "message.created", threadID, map[string]any{"thread_id": threadID, "message_id": mid})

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
			UPDATE decks SET pinned_at = $1, pinned_by = $2 WHERE id = $3 AND thread_id = $4
		`, pinAt, pinBy, *doc.DeckID, threadID)
	}
	out := documentToJSON(doc, true)
	out["pinned_at"] = formatTimePtr(pinAt)
	if pinBy != nil {
		out["pinned_by"] = *pinBy
	} else {
		out["pinned_by"] = nil
	}
	WriteJSON(w, http.StatusOK, out)
}
