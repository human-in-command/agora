package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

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

// --- Review Decks & Blocks ---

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
				detailLines = append(detailLines, fmt.Sprintf("  - On %s (`odea block read %d %d`): %s", target, deck.ThreadID, *rm.BlockID, txt))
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
	head += fmt.Sprintf(" — odea deck read %d %d", threadID, deck.ID)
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

// isNoRows reports whether err is the pgx "no rows" sentinel. It lives in this
// file, the only httpapi content file allowed to import pgx, so the block files
// stay free of the driver import.
func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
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
