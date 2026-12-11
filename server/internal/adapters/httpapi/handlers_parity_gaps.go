package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/adapters/machinereturn"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) registerParityGapRoutes() {
	// Enrollment installation code verification, exchange, and connector self-revocation.
	rt.mux.HandleFunc("POST /api/v3/enroll/installation", rt.handleEnrollInstallation)
	rt.mux.HandleFunc("POST /api/v3/enroll/installation/verify", rt.handleVerifyEnrollInstallation)
	rt.mux.HandleFunc("POST /api/v3/connector/revoke", rt.handleConnectorRevoke)

	// Caller identity and single request detail.
	rt.mux.HandleFunc("GET /api/v3/me", rt.handleGetMe)
	rt.mux.HandleFunc("GET /api/v3/requests/{message_id}", rt.handleGetRequest)
	rt.mux.HandleFunc("GET /api/v3/ui/requests/{message_id}", rt.handleGetRequest)

	// Breadcrumbs listing.
	rt.mux.HandleFunc("GET /api/v3/breadcrumbs", rt.handleListBreadcrumbs)

	// Remote machine folder browser.
	rt.mux.HandleFunc("POST /api/v3/ui/machines/browse", rt.handleUIMachinesBrowse)

	// Thread management (CLI + UI mirrors).
	for _, prefix := range []string{"/api/v3/threads", "/api/v3/ui/threads"} {
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}", rt.handleRenameThread)
		rt.mux.HandleFunc("PUT "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/goal/confirm", rt.handleConfirmThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/decisions", rt.handleCreateDecision)

		// Message soft-delete / hide / unhide.
		rt.mux.HandleFunc("DELETE "+prefix+"/{thread_id}/messages/{message_id}", rt.handleDeleteOrHideMessage)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages/{message_id}/hide", rt.handleHideMessage)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages/{message_id}/unhide", rt.handleUnhideMessage)

		// Review deck block read and edit.
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/blocks/{block_id}", rt.handleGetBlock)
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}/blocks/{block_id}", rt.handlePatchBlock)

		// Attachment archive and restore.
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/attachments/{attachment_id}/archive", rt.handleArchiveAttachment)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/attachments/{attachment_id}/restore", rt.handleRestoreAttachment)
	}

	// Thread access (UI route is already registered in registerUIActionRoutes).
	rt.mux.HandleFunc("PUT /api/v3/threads/{thread_id}/access", rt.handleSetThreadAccess)
}

// --- 1. Message hide, unhide, and soft-delete ---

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

	var (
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
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.kind, m.author_agent, m.author_session, a.user_id, m.deleted_at, m.archived_at, m.archived_by,
		       m.content, m.summary, m.reply_to, m.created_at, a.name, mach.name
		FROM messages m
		LEFT JOIN agents a ON a.id = m.author_agent
		LEFT JOIN machines mach ON mach.id = a.machine_id
		WHERE m.id = $1 AND m.thread_id = $2
	`, messageID, threadID).Scan(
		&kind, &authorAgent, &authorSession, &authorUserID, &deletedAt, &archivedAt, &archivedBy,
		&content, &summary, &replyTo, &createdAt, &authorName, &authorMach,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d was not found in thread %d.", messageID, threadID),
				"Verify the thread and message identifiers.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load message %d: %w", messageID, err))
		return
	}

	if kind == "system" || authorAgent == nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("system_line"),
			"System lines cannot be hidden or deleted.",
			"Only participant messages can be hidden.",
		))
		return
	}

	allowed := false
	switch actor.Kind {
	case domain.ActorOperator:
		// Operators may hide/unhide messages if they own the thread, authored the
		// message, or are a platform administrator on a team thread.
		isThreadOwner := th.OwnerUserID != nil && *th.OwnerUserID == actor.UserID
		isMsgAuthor := authorUserID != nil && *authorUserID == actor.UserID
		isTeamAdmin := actor.PlatformAdmin && th.TeamID != nil
		allowed = isThreadOwner || isMsgAuthor || isTeamAdmin
	case domain.ActorSession:
		allowed = actor.AgentID > 0 && *authorAgent == actor.AgentID
	}
	if !allowed {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.RefusalCode("not_author"),
			"Only the message author or workspace operator can hide or unhide this message.",
			"Ask the author to hide the message.",
		))
		return
	}

	by := actor.Handle()
	if by == "" {
		if actor.UserLogin != "" {
			by = actor.UserLogin
		} else {
			by = "operator"
		}
	}

	now := rt.deps.Clock.Now().UTC()
	currentlyHidden := archivedAt != nil
	changed := false
	if deletedAt == nil && currentlyHidden != hide {
		var newAt *time.Time
		var newBy *string
		if hide {
			newAt = &now
			newBy = &by
		}
		if _, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE messages
			SET archived_at = $1, archived_by = $2
			WHERE id = $3 AND thread_id = $4 AND deleted_at IS NULL
		`, newAt, newBy, messageID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update message hidden state: %w", err))
			return
		}
		archivedAt = newAt
		archivedBy = newBy
		changed = true
	}

	// Build the author identity object using the same shape as GET /messages
	// so in-place message updates never overwrite author with a bare handle string.
	var authorObj any
	if authorAgent != nil {
		var sessIDs []int64
		if authorSession != nil {
			sessIDs = []int64{*authorSession}
		}
		agentsMap, sessMap := rt.lookupAgentIdentities(r.Context(), actor.UserID, []int64{*authorAgent}, sessIDs)
		ident, ok := agentsMap[*authorAgent]
		if !ok || ident.Handle == "" {
			var name, mach string
			if authorName != nil {
				name = *authorName
			}
			if authorMach != nil {
				mach = *authorMach
			}
			handle := ""
			if name != "" && mach != "" {
				handle = name + "@" + mach
			}
			ident = agentIdentityRow{
				Handle:  handle,
				Name:    name,
				Machine: mach,
				Repo:    "aucun",
			}
		}
		if authorSession != nil {
			ident.SessionID = authorSession
			if si, ok := sessMap[*authorSession]; ok {
				if si.code != "" {
					c := si.code
					ident.SessionCode = &c
				}
				if si.role != "" {
					r := si.role
					ident.SessionRole = &r
				}
			}
		}
		authorObj = ident.toJSONForViewer(actor.UserID)
	}
	var sumVal any
	if summary != nil {
		sumVal = *summary
	}
	var repVal any
	if replyTo != nil {
		repVal = *replyTo
	}
	var archByVal any
	if archivedBy != nil {
		archByVal = *archivedBy
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          messageID,
		"thread_id":   threadID,
		"kind":        kind,
		"author":      authorObj,
		"content":     content,
		"summary":     sumVal,
		"reply_to":    repVal,
		"created_at":  createdAt.UTC().Format(time.RFC3339Nano),
		"hidden":      archivedAt != nil,
		"hidden_at":   formatTimePtr(archivedAt),
		"hidden_by":   archByVal,
		"archived_at": formatTimePtr(archivedAt),
		"archived_by": archByVal,
		"deleted":     deletedAt != nil,
		"already":     !changed,
	})
}

// --- 2. Remote machine folder browser ---

func (rt *Router) handleUIMachinesBrowse(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var body struct {
		Machine string  `json:"machine"`
		Tool    string  `json:"tool"`
		Path    *string `json:"path"`
		Reread  bool    `json:"reread"`
		WaitMS  int     `json:"wait_ms"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineName := strings.TrimSpace(body.Machine)
	toolName := strings.TrimSpace(body.Tool)
	if machineName == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Machine name is required.",
			"Specify the target machine name.",
			apiv3.FieldProblem{Name: "machine", Problem: "is required"},
		))
		return
	}

	var (
		machineID int64
		capsRaw   []byte
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT id, capabilities
		FROM machines
		WHERE name = $1
		  AND retired_at IS NULL
		  AND owner_user_id = $2
		LIMIT 1
	`, machineName, actor.UserID).Scan(&machineID, &capsRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Machine %q was not found.", machineName),
				"Verify the machine name.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q for browse: %w", machineName, err))
		return
	}

	var (
		instID   int64
		instTool string
	)
	if toolName != "" {
		err = rt.deps.DB.QueryRow(r.Context(), `
			SELECT id, tool
			FROM installations
			WHERE machine_id = $1 AND tool = $2
			ORDER BY id ASC
			LIMIT 1
		`, machineID, toolName).Scan(&instID, &instTool)
	} else {
		err = rt.deps.DB.QueryRow(r.Context(), `
			SELECT id, tool
			FROM installations
			WHERE machine_id = $1
			ORDER BY id ASC
			LIMIT 1
		`, machineID).Scan(&instID, &instTool)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.RefusalCode("browse_refused"),
				fmt.Sprintf("No active installation found on machine %q for browsing.", machineName),
				"Ensure the connector is running and has declared at least one tool.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup installation for browse: %w", err))
		return
	}

	roots := extractDeclaredRoots(capsRaw)
	var reqPath any
	if body.Path != nil && strings.TrimSpace(*body.Path) != "" {
		reqPath = strings.TrimSpace(*body.Path)
	}

	paramsBytes, err := json.Marshal(map[string]any{
		"machine": machineName,
		"tool":    instTool,
		"path":    reqPath,
		"reread":  body.Reread,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("marshal browse params: %w", err))
		return
	}

	now := rt.deps.Clock.Now().UTC()
	reqHandle := actor.UserLogin
	if reqHandle == "" {
		reqHandle = "operator"
	}
	var actionID int64
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO actions (
			type, target_installation_id, requester_kind, requester_handle,
			depth, state, parameters, requested_at
		)
		VALUES ($1, $2, 'operator', $3, 1, 'requested', $4, $5)
		RETURNING id
	`, domain.ActionTypeHostFSBrowse, instID, reqHandle, paramsBytes, now).Scan(&actionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create browse action: %w", err))
		return
	}

	// Wake up the machine connector immediately if EventBus is attached.
	if rt.deps.EventBus != nil {
		if rawEv, mErr := json.Marshal(map[string]any{
			"action_id":  actionID,
			"machine_id": machineID,
			"type":       domain.ActionTypeHostFSBrowse,
		}); mErr == nil {
			ev := ports.Event{
				Type:       "action.requested",
				Payload:    rawEv,
				OccurredAt: now,
			}
			_ = rt.deps.EventBus.Publish(r.Context(), fmt.Sprintf("actions_machine_%d", machineID), ev)
			_ = rt.deps.EventBus.Publish(r.Context(), fmt.Sprintf("connector_machine_%d", machineID), ev)
		}
	}

	waitTimeout := 8 * time.Second
	if body.WaitMS > 0 && body.WaitMS <= 15000 {
		waitTimeout = time.Duration(body.WaitMS) * time.Millisecond
	}
	deadline := time.Now().Add(waitTimeout)
	var (
		state     string
		resultRaw []byte
	)
	for {
		err = rt.deps.DB.QueryRow(r.Context(), `
			SELECT state, result
			FROM actions
			WHERE id = $1
		`, actionID).Scan(&state, &resultRaw)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("poll browse action %d: %w", actionID, err))
			return
		}
		if state != domain.ActionStateRequested && state != domain.ActionStateInProgress {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}

	if state == domain.ActionStateRequested {
		cancelRes, _ := json.Marshal(map[string]any{"detail": "host did not respond in time"})
		_, _ = rt.deps.DB.Exec(r.Context(), `
			UPDATE actions
			SET state = 'cancelled', result = $1, finished_at = $2
			WHERE id = $3 AND state = 'requested'
		`, cancelRes, rt.deps.Clock.Now().UTC(), actionID)
	}
	if state == domain.ActionStateRequested || state == domain.ActionStateInProgress {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGatewayTimeout,
			apiv3.RefusalCode("slow_host"),
			fmt.Sprintf("The host service on %s did not return the directory listing in time.", machineName),
			"Verify that the connector is running and retry.",
		))
		return
	}

	var resMap map[string]any
	if len(resultRaw) > 0 {
		_ = json.Unmarshal(resultRaw, &resMap)
	}
	if resMap == nil {
		resMap = map[string]any{}
	}
	if state != domain.ActionStateDone {
		detail, _ := resMap["detail"].(string)
		if detail == "" {
			detail, _ = resMap["error"].(string)
		}
		if detail == "" {
			detail = state
		}
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.RefusalCode("browse_refused"),
			fmt.Sprintf("Host refused directory browse: %s.", detail),
			"Choose a folder under an allowed root.",
		))
		return
	}

	entries := resMap["entries"]
	if entries == nil {
		entries = []any{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"action_id":  actionID,
		"machine":    machineName,
		"tool":       instTool,
		"roots":      roots,
		"path":       resMap["path"],
		"parent":     resMap["parent"],
		"root":       resMap["root"],
		"entries":    entries,
		"truncated":  resMap["truncated"],
		"to_approve": resMap["to_approve"],
		"repository": resMap["repository"],
	})
}

func extractDeclaredRoots(capsRaw []byte) []string {
	if len(capsRaw) == 0 {
		return []string{}
	}
	var caps map[string]any
	if err := json.Unmarshal(capsRaw, &caps); err != nil {
		return []string{}
	}
	for _, key := range []string{"roots", "racines"} {
		if arr, ok := caps[key].([]any); ok {
			out := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
			return out
		}
	}
	return []string{}
}

// --- 3. Block GET & PATCH ---

func (rt *Router) handleGetBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, domain.ErrNotFound) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Block %d was not found in thread %d.", blockID, threadID),
				"Verify the thread and block identifiers.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, blk)
}

func (rt *Router) handlePatchBlock(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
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
		Version    int                `json:"version"`
		Content    *string            `json:"content"`
		Caption    *string            `json:"caption"`
		Attachment *int64             `json:"attachment"`
		Choices    *[]json.RawMessage `json:"choices"` // an empty array removes them
		Beside     *bool              `json:"beside"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sameBlock := body.Content == nil && body.Caption == nil && body.Attachment == nil && body.Choices == nil
	if sameBlock && body.Beside == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Provide 'content', 'caption', 'attachment', 'choices' or 'beside' to edit a block.",
			"Supply the updated text content, caption, attachment ID, choices or place.",
		))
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
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin edit block tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		deckID          int64
		deckOriginID    int64
		deckIsOrigin    bool
		deckAccessMode  string
		deckOwnerAgent  int64
		deckState       string
		deckRound       int
		deckNature      string
		blkType         string
		blkVer          int
		blkPos          int
		blkArchived     *time.Time
		deckArchived    *time.Time
		blkContent      *string
		blkAttID        *int64
		blkCaption      *string
		blkStatus       *string
		blkUpdatedAt    time.Time
		updAgentName    string
		updMachineName  string
		deckChoiceRaw   []byte
		deckAudience    string
		blkChoicesRaw   []byte
		blkPanelID      *int64
	)
	// Lock deck_threads first (canonical lock order: deck_threads -> decks/blocks)
	// before locking blocks/decks for update.
	err = tx.QueryRow(r.Context(), `
		SELECT dt.deck_id, d.thread_id, dt.is_origin, dt.access_mode, d.owner_agent
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		JOIN deck_threads dt ON dt.deck_id = d.id AND dt.thread_id = $2
		WHERE b.id = $1
		FOR SHARE OF dt
	`, blockID, threadID).Scan(&deckID, &deckOriginID, &deckIsOrigin, &deckAccessMode, &deckOwnerAgent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				"Block not found.",
				"Verify the block ID.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock deck attachment for edit: %w", err))
		return
	}
	var originHasActiveGW bool
	if !deckIsOrigin && rt.deps.Content != nil {
		gw, gwErr := rt.deps.Content.ThreadHasActiveGateway(r.Context(), deckOriginID)
		if gwErr != nil {
			WriteError(w, r, rt.deps.Logger, gwErr)
			return
		}
		originHasActiveGW = gw
	}
	if err := rt.deps.Content.CanEditDeckInThread(r.Context(), actor, domain.Deck{
		ID:                     deckID,
		ThreadID:               deckOriginID,
		OriginThreadID:         deckOriginID,
		IsOrigin:               deckIsOrigin,
		AccessMode:             deckAccessMode,
		OriginHasActiveGateway: originHasActiveGW,
		OwnerAgent:             deckOwnerAgent,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	err = tx.QueryRow(r.Context(), `
		SELECT d.state, d.round, d.nature,
		       b.type, b.version, b.position, b.archived_at, d.archived_at,
		       b.content, b.attachment_id, b.caption, b.status,
		       b.updated_at, COALESCE(ua.name, ''), COALESCE(um.name, ''),
		       d.choice, d.audience, b.choices, b.panel_id
		FROM blocks b
		JOIN decks d ON d.id = b.deck_id
		LEFT JOIN agents ua ON ua.id = b.updated_by
		LEFT JOIN machines um ON um.id = ua.machine_id
		WHERE b.id = $1
		FOR UPDATE OF b, d
	`, blockID).Scan(
		&deckState, &deckRound, &deckNature,
		&blkType, &blkVer, &blkPos, &blkArchived, &deckArchived,
		&blkContent, &blkAttID, &blkCaption, &blkStatus,
		&blkUpdatedAt, &updAgentName, &updMachineName,
		&deckChoiceRaw, &deckAudience, &blkChoicesRaw, &blkPanelID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				"Block not found.",
				"Verify the block ID.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load block for edit: %w", err))
		return
	}
	if deckArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"This deck is archived.",
			"Restore the deck first.",
		))
		return
	}
	if blkArchived != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeDocumentArchived,
			"This block is archived.",
			"Restore the block before editing it.",
		))
		return
	}
	if body.Version <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Field 'version' is required to edit a block.",
			"Provide the current block version to prevent conflicting edits.",
			apiv3.FieldProblem{Name: "version", Problem: "must be a positive integer"},
		))
		return
	}
	if body.Version != blkVer {
		currentBy := updAgentName
		if updAgentName != "" && updMachineName != "" {
			currentBy = updAgentName + "@" + updMachineName
		}
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeStaleVersion,
			"Block version mismatch.",
			"Reload the block and retry with its current version.",
		).WithDetails(map[string]any{
			"current_version": blkVer,
			"current_by":      currentBy,
			"current_at":      blkUpdatedAt.UTC().Format(time.RFC3339Nano),
		}))
		return
	}
	if blkPanelID != nil {
		if ref := domain.CheckPanelContent(blkType, body.Choices != nil, body.Beside != nil, false); ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
	}
	if body.Beside != nil {
		if err := rt.placeBlock(r.Context(), tx, actor, threadID, deckID, blockID, blkType, *body.Beside); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	if sameBlock {
		// Only its place changes: neither its version, nor the verdict it received.
		if err := tx.Commit(r.Context()); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit block place tx: %w", err))
			return
		}
		blk, err := rt.loadBlockJSON(r.Context(), actor, threadID, blockID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		WriteJSON(w, http.StatusOK, blk)
		return
	}
	newContent := blkContent
	newCaption := blkCaption
	newAttID := blkAttID
	if body.Attachment != nil {
		if blkType == "text" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Text blocks do not have an attachment; edit 'content' instead.",
				"Provide 'content' for text blocks.",
				apiv3.FieldProblem{Name: "attachment", Problem: "not supported on text blocks"},
			))
			return
		}
		if *body.Attachment <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Attachment ID must be a positive integer.",
				"Provide a valid attachment identifier.",
				apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
			))
			return
		}
		var attExists bool
		if err := tx.QueryRow(r.Context(), `
			SELECT EXISTS(
				SELECT 1 FROM attachments att
				WHERE att.id = $1
				  AND (
					att.thread_id = $2
					OR EXISTS (
						SELECT 1 FROM blocks b2
						JOIN deck_threads dt2 ON dt2.deck_id = b2.deck_id
						WHERE b2.attachment_id = att.id AND dt2.thread_id = $2
					)
				  )
			)
		`, *body.Attachment, threadID).Scan(&attExists); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check attachment %d: %w", *body.Attachment, err))
			return
		}
		if !attExists {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeAttachmentMissing,
				"Attachment not found in this thread.",
				"Verify the attachment ID.",
			))
			return
		}
		attID := *body.Attachment
		newAttID = &attID
	}
	if body.Content != nil {
		if blkType == "attachment" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Attachment blocks do not have text content; edit 'caption' instead.",
				"Provide 'caption' for attachment blocks.",
			))
			return
		}
		var (
			c   string
			ref *domain.Refusal
		)
		if blkType == "section" {
			c, ref = domain.ValidateSectionContent(*body.Content)
		} else {
			c, ref = domain.ValidateDocumentContent(*body.Content)
		}
		if ref != nil {
			WriteError(w, r, rt.deps.Logger, ref)
			return
		}
		newContent = &c
	}
	if body.Caption != nil {
		if blkType == "text" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Text blocks do not have a caption; edit 'content' instead.",
				"Provide 'content' for text blocks.",
			))
			return
		}
		capStr := strings.TrimSpace(*body.Caption)
		if capStr == "" {
			newCaption = nil
		} else {
			if utf8.RuneCountInString(capStr) > domain.BlockCaptionMaxLen {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Caption exceeds 500 characters.",
					"Shorten the caption.",
				))
				return
			}
			newCaption = &capStr
		}
	}

	choices := domain.BlockChoices(blkType, blkContent, blkChoicesRaw, deckNature, domain.ParseDeckChoices(deckChoiceRaw))
	if body.Choices != nil {
		choices, err = checkedBlockChoices(*body.Choices, blkType, deckAudience)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if blkChoicesRaw, err = domain.EncodeBlockChoices(choices); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("encode block choices: %w", err))
			return
		}
	}

	if deckRound <= 0 {
		deckRound = 1
	}
	newStatus := blkStatus
	if body.Choices != nil {
		// other choices ask another question: the former verdict stays in block_versions
		newStatus = domain.UndecidedBlockStatus(choices)
	}
	if deckState == "reviewed" {
		deckRound++
		if _, err := tx.Exec(r.Context(), `
			UPDATE decks SET round = $1, state = 'draft' WHERE id = $2
		`, deckRound, deckID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("advance deck round on block edit: %w", err))
			return
		}
		newStatus = domain.UndecidedBlockStatus(choices)
	} else if deckState == "ready" && domain.IsBlockDecided(blkStatus) {
		// In-place versioning: keep the old verdict in block_versions at blkVer
		// and reset the current block status to to_review so the reviewer sees
		// the updated version with its previous verdict and diff.
		newStatus = domain.UndecidedBlockStatus(choices)
	} else if blkStatus != nil && domain.ChoiceResumes(*blkStatus, choices) {
		newStatus = domain.UndecidedBlockStatus(choices)
	}

	newVer := blkVer + 1
	if _, err := tx.Exec(r.Context(), `
		UPDATE blocks
		SET content = $1, attachment_id = $2, caption = $3, version = $4, status = $5,
		    updated_by = $6, updated_session = $7, updated_at = $8, choices = $10
		WHERE id = $9
	`, newContent, newAttID, newCaption, newVer, newStatus, actorAgentID, actorSessionID, now, blockID, blkChoicesRaw); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update block %d: %w", blockID, err))
		return
	}
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO block_versions (
			block_id, version, round, operation, content, attachment_id, caption,
			position, archived, status, by_agent, by_session, at
		)
		VALUES ($1, $2, $3, 'edit', $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, blockID, newVer, deckRound, newContent, newAttID, newCaption, blkPos, blkArchived != nil, newStatus, actorAgentID, actorSessionID, now); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert block edit version: %w", err))
		return
	}
	// an edited content asks the decision of its panel again, as an edited panel does
	delivered := deckState == "reviewed" || deckState == "ready"
	if err := askPanelAgain(r.Context(), tx, blockID, actorAgentID, actorSessionID, now,
		func(status string, choices []domain.DeckChoice) bool { return delivered || sentBack(status, choices) }); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit block edit tx: %w", err))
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

// placeBlock puts a block beside the panel before it, or below it.
func (rt *Router) placeBlock(ctx context.Context, tx pgx.Tx, actor domain.Actor, threadID, deckID, blockID int64, blockType string, beside bool) error {
	if beside {
		if ref := domain.CheckBesideType(blockType); ref != nil {
			return ref
		}
		deck, err := rt.deps.Content.GetDeck(ctx, actor, threadID, deckID, false)
		if err != nil {
			return err
		}
		if ref := domain.CheckBeside(domain.BlocksBefore(deck.Blocks, blockID)); ref != nil {
			return ref
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE blocks SET beside = $1 WHERE id = $2`, beside, blockID); err != nil {
		return fmt.Errorf("place block %d: %w", blockID, err)
	}
	return nil
}

// --- 4. Attachment archive & restore ---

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

	var (
		name       string
		createdBy  int64
		archivedAt *time.Time
		archivedBy *string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT name, created_by, archived_at, archived_by
		FROM attachments
		WHERE id = $1 AND thread_id = $2
	`, attID, threadID).Scan(&name, &createdBy, &archivedAt, &archivedBy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeAttachmentMissing,
				fmt.Sprintf("Attachment %d was not found in thread %d.", attID, threadID),
				"Verify the attachment identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load attachment %d: %w", attID, err))
		return
	}

	if actor.Kind == domain.ActorSession && createdBy != actorAgentID {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.RefusalCode("not_uploader"),
			"Only the uploader or workspace operator can archive or restore this attachment.",
			"Ask the uploader to archive or restore the attachment.",
		))
		return
	}

	currentlyArchived := archivedAt != nil
	already := currentlyArchived == archive
	if !already {
		now := rt.deps.Clock.Now().UTC()
		var newAt *time.Time
		var newBy *string
		if archive {
			newAt = &now
			by := whoName
			if by == "" {
				by = actor.Handle()
			}
			newBy = &by
		}
		if _, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE attachments
			SET archived_at = $1, archived_by = $2
			WHERE id = $3 AND thread_id = $4
		`, newAt, newBy, attID, threadID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update attachment %d archive state: %w", attID, err))
			return
		}
		archivedAt = newAt
		archivedBy = newBy
	}

	var archByVal any
	if archivedBy != nil {
		archByVal = *archivedBy
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          attID,
		"thread_id":   threadID,
		"name":        name,
		"archived":    archivedAt != nil,
		"archived_at": formatTimePtr(archivedAt),
		"archived_by": archByVal,
		"already":     already,
	})
}

// --- 5. Breadcrumbs listing ---

func (rt *Router) handleListBreadcrumbs(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	q := r.URL.Query()
	var afterID int64
	if raw := strings.TrimSpace(q.Get("after")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'after' cursor.",
				"Provide a non-negative integer cursor.",
				apiv3.FieldProblem{Name: "after", Problem: "must be a non-negative integer"},
			))
			return
		}
		afterID = v
	}
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid 'limit' parameter.",
				"Provide a positive integer limit.",
				apiv3.FieldProblem{Name: "limit", Problem: "must be a positive integer"},
			))
			return
		}
		if v > 200 {
			v = 200
		}
		limit = v
	}

	var (
		rows pgx.Rows
		err  error
	)
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		rows, err = rt.deps.DB.Query(r.Context(), `
			SELECT b.id, b.kind, b.line, b.thread_id, b.created_at,
			       fa.name, fm.name
			FROM breadcrumbs b
			LEFT JOIN agents fa ON fa.id = b.from_agent
			LEFT JOIN machines fm ON fm.id = fa.machine_id
			WHERE b.to_agent = $1
			  AND (b.to_session IS NULL OR b.to_session = $2)
			  AND b.id > $3
			ORDER BY b.id ASC
			LIMIT $4
		`, actor.AgentID, actor.SessionID, afterID, limit+1)
	} else {
		rows, err = rt.deps.DB.Query(r.Context(), `
			SELECT b.id, b.kind, b.line, b.thread_id, b.created_at,
			       fa.name, fm.name
			FROM breadcrumbs b
			JOIN agents ta ON ta.id = b.to_agent
			LEFT JOIN agents fa ON fa.id = b.from_agent
			LEFT JOIN machines fm ON fm.id = fa.machine_id
			WHERE ta.user_id = $1
			  AND ta.agent_type = 'human'
			  AND b.id > $2
			ORDER BY b.id ASC
			LIMIT $3
		`, actor.UserID, afterID, limit+1)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list breadcrumbs: %w", err))
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0, limit)
	hasMore := false
	var nextCursor any
	for rows.Next() {
		var (
			id        int64
			kind      string
			line      string
			threadID  *int64
			createdAt time.Time
			fromName  *string
			fromMach  *string
		)
		if err := rows.Scan(&id, &kind, &line, &threadID, &createdAt, &fromName, &fromMach); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan breadcrumb: %w", err))
			return
		}
		if len(items) >= limit {
			hasMore = true
			break
		}
		var fromHandle any
		if fromName != nil && fromMach != nil {
			fromHandle = *fromName + "@" + *fromMach
		}
		var tidVal any
		if threadID != nil {
			tidVal = *threadID
		}
		items = append(items, map[string]any{
			"id":         id,
			"kind":       kind,
			"line":       line,
			"thread_id":  tidVal,
			"from":       fromHandle,
			"created_at": createdAt.UTC().Format(time.RFC3339Nano),
		})
		nextCursor = id
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate breadcrumbs: %w", err))
		return
	}
	if !hasMore {
		nextCursor = nil
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
}

// --- 6. Installation code enrollment & connector self-revocation ---

// installCodeAlphabet matches the connector's unambiguous 30-character alphabet
// (digits 2-9 and uppercase letters without O, I, L, or U).
const (
	installCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
	installCodeLength   = 8
)

func generateInstallationCode() (displayCode, normalizedCode string, err error) {
	maxIdx := big.NewInt(int64(len(installCodeAlphabet)))
	buf := make([]byte, installCodeLength)
	for i := range buf {
		n, randErr := rand.Int(rand.Reader, maxIdx)
		if randErr != nil {
			return "", "", randErr
		}
		buf[i] = installCodeAlphabet[n.Int64()]
	}
	normalized := string(buf)
	return normalized[:4] + "-" + normalized[4:], normalized, nil
}

func (rt *Router) publishedPublicKey() string {
	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err != nil || m == nil {
		return ""
	}
	return strings.TrimSpace(m.PublicKey)
}

func (rt *Router) servedVersionForMachine(machineName string) string {
	m, err := readOnboardingManifestFromDir(rt.deps.BinariesDir)
	if err == nil && m != nil {
		if len(m.Machines) > 0 {
			allowed := false
			for _, allowedName := range m.Machines {
				if allowedName == machineName {
					allowed = true
					break
				}
			}
			if !allowed {
				return ""
			}
		}
		if v := strings.TrimSpace(m.Version); v != "" {
			return v
		}
	}
	if v := strings.TrimSpace(rt.deps.Version); v != "" && v != "dev" {
		return v
	}
	return ""
}

func normalizeInstallationCode(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	return cleaned
}

const (
	installRateLimitMax    = 10
	installRateLimitWindow = 1 * time.Minute
)

func (rt *Router) checkInstallRateLimit(ctx context.Context, r *http.Request) error {
	ip := strings.TrimSpace(clientIP(r))
	if ip == "" {
		return nil
	}
	key := "enroll:install:ip:" + ip
	now := rt.deps.Clock.Now().UTC()

	rt.installLimitMu.Lock()
	defer rt.installLimitMu.Unlock()

	var st ports.RateLimitState
	var found bool
	if rt.deps.Ephemeral != nil {
		if existing, err := rt.deps.Ephemeral.GetRateLimit(ctx, key); err == nil && existing != nil {
			st = *existing
			found = true
		}
	} else if existing, ok := rt.installMemLimits[key]; ok {
		st = existing
		found = true
	}

	if !found || now.Sub(st.UpdatedAt) >= installRateLimitWindow {
		st = ports.RateLimitState{
			Failures:  1,
			UpdatedAt: now,
			Until:     now.Add(installRateLimitWindow),
		}
	} else {
		if st.Failures >= installRateLimitMax {
			return domain.RateLimited(
				"Too many installation enrollment requests from this IP address.",
				"Wait a minute before trying again.",
			)
		}
		st.Failures++
	}

	if rt.deps.Ephemeral != nil {
		_ = rt.deps.Ephemeral.SetRateLimit(ctx, key, st, installRateLimitWindow)
	} else {
		if len(rt.installMemLimits) > 512 {
			for k, v := range rt.installMemLimits {
				if now.Sub(v.UpdatedAt) >= installRateLimitWindow {
					delete(rt.installMemLimits, k)
				}
			}
		}
		rt.installMemLimits[key] = st
	}
	return nil
}

// installationCodeDefect says, in words, why raw is not an installation code
// ("empty", "character '~'", "7 characters instead of 8"), or "" if it is one.
// A malformed code is refused with a 400 naming the defect, so that the
// connector shows it instead of treating the answer as an unknown route.
func installationCodeDefect(raw string) string {
	code := normalizeInstallationCode(raw)
	if code == "" {
		return "empty"
	}
	for _, ch := range code {
		if !strings.ContainsRune(installCodeAlphabet, ch) {
			return fmt.Sprintf("character '%c'", ch)
		}
	}
	if len(code) != installCodeLength {
		return fmt.Sprintf("%d characters instead of %d", len(code), installCodeLength)
	}
	return ""
}

const installCodeWhatToDo = "Copy the code shown in the web UI (8 characters, e.g. K7QM-2XPA: digits 2-9 and uppercase letters without O, I, L, or U)."

func malformedInstallationCodeRefusal(defect string) *domain.Refusal {
	ref := domain.NewRefusal(http.StatusBadRequest, apiv3.RefusalCode("code_malformed"),
		"Malformed installation code: "+defect+".", installCodeWhatToDo)
	ref.Details = map[string]any{"defaut": defect, "defect": defect}
	return ref
}

func unknownInstallationCodeRefusal() *domain.Refusal {
	return domain.NewRefusal(http.StatusBadRequest, apiv3.RefusalCode("code_unknown"),
		"This installation code does not exist.",
		"Copy the code shown in the web UI, or generate a new one.")
}

// setNoStore marks a response as uncacheable: enrollment responses can carry a
// plaintext machine token.
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func (rt *Router) handleVerifyEnrollInstallation(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if err := rt.checkInstallRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code    string `json:"code"`
		Machine string `json:"machine"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if defect := installationCodeDefect(body.Code); defect != "" {
		WriteError(w, r, rt.deps.Logger, malformedInstallationCodeRefusal(defect))
		return
	}
	code := normalizeInstallationCode(body.Code)
	sum := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(sum[:])
	now := rt.deps.Clock.Now().UTC()

	var (
		ownerUserID *int64
		machineID   *int64
		createdAt   time.Time
		expiresAt   time.Time
		usedAt      *time.Time
	)
	err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT owner_user_id, machine_id, created_at, expires_at, used_at
		FROM installation_codes
		WHERE code_hash = $1
	`, codeHash).Scan(&ownerUserID, &machineID, &createdAt, &expiresAt, &usedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, unknownInstallationCodeRefusal())
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup installation code: %w", err))
		return
	}
	if usedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("code_used"),
			"This installation code has already been used.",
			"Generate a new installation code from the web UI.",
		))
		return
	}
	if !expiresAt.After(now) {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGone,
			apiv3.RefusalCode("code_expired"),
			"This installation code has expired.",
			"Generate a new installation code from the web UI.",
		))
		return
	}

	if machineID != nil {
		var back domain.MachineReturn
		var isOperator bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT m.name, m.is_operator, m.retired_at, COALESCE(target.name, '')
			FROM machines m
			LEFT JOIN machines target ON target.id = m.merged_into_machine_id
			WHERE m.id = $1
		`, *machineID).Scan(&back.Name, &isOperator, &back.RetiredAt, &back.MergedInto); err == nil {
			if isOperator {
				WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
				return
			}
			if refusal := back.Check(createdAt); refusal != nil {
				WriteError(w, r, rt.deps.Logger, refusal)
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{
				"state":  "linked",
				"linked": back.Name,
			})
			return
		}
	}

	machineName := strings.TrimSpace(body.Machine)
	if machineName == "" {
		WriteJSON(w, http.StatusOK, map[string]any{
			"state": "free",
		})
		return
	}
	validName, nameRefusal := domain.ValidateMachineName(machineName)
	if nameRefusal != nil {
		WriteError(w, r, rt.deps.Logger, nameRefusal)
		return
	}
	machineName = validName
	if strings.EqualFold(machineName, "agora") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidMachine,
			"Machine name 'agora' is reserved for the internal web interface.",
			"Choose a different machine name.",
			apiv3.FieldProblem{Name: "machine", Problem: "is reserved"},
		))
		return
	}

	var activeCount int
	if ownerUserID != nil {
		var isOperator bool
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM machines WHERE owner_user_id = $1 AND name = $2 AND is_operator)
		`, *ownerUserID, machineName).Scan(&isOperator); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check administration entry %q: %w", machineName, err))
			return
		}
		if isOperator {
			WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
			return
		}
		// The account is the one of the code: another one's machine stays unsaid.
		var mergedInto string
		err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT COALESCE(target.name, '')
			FROM machines m
			LEFT JOIN machines target ON target.id = m.merged_into_machine_id
			WHERE m.owner_user_id = $1 AND m.name = $2 AND m.retired_at IS NOT NULL AND NOT m.is_interface
		`, *ownerUserID, machineName).Scan(&mergedInto)
		if err == nil {
			WriteJSON(w, http.StatusOK, map[string]any{
				"state":       "retired",
				"merged_into": nullableString(mergedInto),
			})
			return
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check retired machine %q: %w", machineName, err))
			return
		}
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT COUNT(*)
			FROM machines m
			JOIN machine_tokens mt ON mt.machine_id = m.id AND mt.revoked_at IS NULL
			WHERE m.owner_user_id = $1 AND m.name = $2 AND m.retired_at IS NULL
		`, *ownerUserID, machineName).Scan(&activeCount)
	}
	if activeCount > 0 {
		WriteJSON(w, http.StatusOK, map[string]any{
			"state": "exists",
		})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"state": "free",
	})
}

func (rt *Router) handleEnrollInstallation(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if err := rt.checkInstallRateLimit(r.Context(), r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Code    string `json:"code"`
		Machine string `json:"machine"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if defect := installationCodeDefect(body.Code); defect != "" {
		WriteError(w, r, rt.deps.Logger, malformedInstallationCodeRefusal(defect))
		return
	}
	code := normalizeInstallationCode(body.Code)
	sum := sha256.Sum256([]byte(code))
	codeHash := hex.EncodeToString(sum[:])
	now := rt.deps.Clock.Now().UTC()

	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin enroll installation tx: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var (
		codeID      int64
		ownerUserID *int64
		boundMachID *int64
		createdAt   time.Time
		expiresAt   time.Time
		usedAt      *time.Time
	)
	err = tx.QueryRow(r.Context(), `
		SELECT id, owner_user_id, machine_id, created_at, expires_at, used_at
		FROM installation_codes
		WHERE code_hash = $1
		FOR UPDATE
	`, codeHash).Scan(&codeID, &ownerUserID, &boundMachID, &createdAt, &expiresAt, &usedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, unknownInstallationCodeRefusal())
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lock installation code: %w", err))
		return
	}
	if usedAt != nil {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.RefusalCode("code_used"),
			"This installation code has already been used.",
			"Generate a new installation code from the web UI.",
		))
		return
	}
	if !expiresAt.After(now) {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusGone,
			apiv3.RefusalCode("code_expired"),
			"This installation code has expired.",
			"Generate a new installation code from the web UI.",
		))
		return
	}

	var (
		machineID   int64
		machineName string
		replaced    bool
	)
	if boundMachID != nil {
		var (
			isInterface bool
			isOperator  bool
		)
		err = tx.QueryRow(r.Context(), `
			SELECT id, name, is_interface, is_operator FROM machines WHERE id = $1
		`, *boundMachID).Scan(&machineID, &machineName, &isInterface, &isOperator)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				"Target machine for this installation code no longer exists.",
				"Generate a new installation code.",
			))
			return
		}
		if isOperator {
			WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
			return
		}
		if isInterface {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.CodeInvalidMachine,
				fmt.Sprintf("Machine %q is an internal interface machine and cannot be enrolled with an installation code.", machineName),
				"Enroll a regular machine instead.",
			))
			return
		}
		back, err := machinereturn.Lock(r.Context(), tx, machineID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		if refusal := back.Check(createdAt); refusal != nil {
			WriteError(w, r, rt.deps.Logger, refusal)
			return
		}
		if back.RetiredAt != nil {
			if err := machinereturn.BringBack(r.Context(), tx, machineID, now); err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
		}
		revTag, err := tx.Exec(r.Context(), `
			UPDATE machine_tokens
			SET revoked_at = $1, revoked_by = $2, revoked_reason = 'replaced by installation code'
			WHERE machine_id = $3 AND revoked_at IS NULL
		`, now, machineName, machineID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke previous machine tokens: %w", err))
			return
		}
		replaced = revTag.RowsAffected() > 0
	} else {
		var refusal *domain.Refusal
		machineName, refusal = domain.ValidateMachineName(body.Machine)
		if refusal != nil {
			WriteError(w, r, rt.deps.Logger, refusal)
			return
		}
		if strings.EqualFold(machineName, "agora") {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidMachine,
				"Machine name 'agora' is reserved for the internal web interface.",
				"Choose a different machine name.",
				apiv3.FieldProblem{Name: "machine", Problem: "is reserved"},
			))
			return
		}
		var isInterfaceCollision bool
		if err := tx.QueryRow(r.Context(), `
			SELECT EXISTS(
				SELECT 1 FROM machines
				WHERE is_interface = TRUE AND LOWER(name) = LOWER($1)
			)
		`, machineName).Scan(&isInterfaceCollision); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("check interface machine collision for %q: %w", machineName, err))
			return
		}
		if isInterfaceCollision {
			WriteError(w, r, rt.deps.Logger, domain.Conflict(
				apiv3.CodeInvalidMachine,
				fmt.Sprintf("Machine name %q is reserved for an internal interface machine.", machineName),
				"Choose a different machine name.",
			))
			return
		}
		var retiredAt *time.Time
		var isOperator bool
		err = tx.QueryRow(r.Context(), `
			SELECT id, retired_at, is_operator FROM machines
			WHERE owner_user_id = $1 AND name = $2 AND is_interface = FALSE
			ORDER BY (retired_at IS NULL) DESC, id ASC
			LIMIT 1
		`, ownerUserID, machineName).Scan(&machineID, &retiredAt, &isOperator)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(r.Context(), `
				INSERT INTO machines (owner_user_id, name, kind, created_at, launches_elsewhere)
				VALUES ($1, $2, 'machine', $3, NOT EXISTS (
					SELECT 1 FROM machines
					WHERE owner_user_id = $1 AND kind = 'machine'
					  AND NOT is_operator AND NOT is_interface AND retired_at IS NULL
				))
				RETURNING id
			`, ownerUserID, machineName, now).Scan(&machineID)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("create machine %q: %w", machineName, err))
				return
			}
		} else if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup machine %q: %w", machineName, err))
			return
		} else {
			if isOperator {
				WriteError(w, r, rt.deps.Logger, domain.OperatorEntryNotEnrollable())
				return
			}
			if retiredAt != nil {
				WriteError(w, r, rt.deps.Logger, domain.MachineRetiredRefusal(machineName))
				return
			}
			var activeTokens int
			if err := tx.QueryRow(r.Context(), `
				SELECT COUNT(*)
				FROM machine_tokens
				WHERE machine_id = $1 AND revoked_at IS NULL
			`, machineID).Scan(&activeTokens); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("count active tokens for machine %q: %w", machineName, err))
				return
			}
			if activeTokens > 0 {
				WriteError(w, r, rt.deps.Logger, domain.Conflict(
					apiv3.CodeMachineExists,
					fmt.Sprintf("Machine %q already exists with an active token.", machineName),
					"Use a reinstall code explicitly linked to this machine, or choose a different machine name.",
				))
				return
			}
		}
	}

	var rnd [32]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("generate machine token: %w", err))
		return
	}
	rawToken := "agora2-" + hex.EncodeToString(rnd[:])
	tokSum := sha256.Sum256([]byte(rawToken))
	tokHash := hex.EncodeToString(tokSum[:])

	var tokenID int64
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'enrollment')
		RETURNING id
	`, machineID, tokHash, now).Scan(&tokenID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("insert machine token: %w", err))
		return
	}

	if _, err := tx.Exec(r.Context(), `
		UPDATE installation_codes
		SET used_at = $1, used_machine = $2, used_ip = $3, token_id = $4
		WHERE id = $5
	`, now, machineName, clientIP(r), tokenID, codeID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark installation code used: %w", err))
		return
	}

	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit enroll installation tx: %w", err))
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"token":           rawToken,
		"machine":         machineName,
		"kind":            "machine",
		"replaced":        replaced,
		"publication_key": rt.publishedPublicKey(),
	})
}

func (rt *Router) handleConnectorRevoke(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var (
		kind        string
		isInterface bool
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT kind, is_interface
		FROM machines
		WHERE id = $1
	`, actor.MachineID).Scan(&kind, &isInterface); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Verify the machine token."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("lookup connector machine %d: %w", actor.MachineID, err))
		return
	}
	if err := app.ValidateSelfRevoke(actor, kind, isInterface); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "revoked by connector"
	}
	if len(reason) > 300 {
		reason = reason[:300]
	}
	now := rt.deps.Clock.Now().UTC()
	tx, err := rt.deps.DB.Begin(r.Context())
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin revoke connector token: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	tag, err := tx.Exec(r.Context(), `
		UPDATE machine_tokens
		SET revoked_at = $1, revoked_by = $2, revoked_reason = $3
		WHERE machine_id = $4 AND revoked_at IS NULL
	`, now, actor.MachineName, reason, actor.MachineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("revoke connector token: %w", err))
		return
	}
	sessTag, err := tx.Exec(r.Context(), `
		UPDATE sessions
		SET ended_at = $1, end_reason = 'token_revoked'
		WHERE ended_at IS NULL
		  AND agent_id IN (SELECT id FROM agents WHERE machine_id = $2)
	`, now, actor.MachineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("end sessions on connector self-revoke: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit revoke connector token: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"revoked":        tag.RowsAffected() > 0,
		"machine":        actor.MachineName,
		"reason":         reason,
		"revoked_at":     now.Format(time.RFC3339Nano),
		"sessions_ended": sessTag.RowsAffected(),
	})
}

// --- 7. CLI Thread Management: rename, access, goal, decisions ---

func (rt *Router) handleRenameThread(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Subject string `json:"subject"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	subj := strings.TrimSpace(body.Subject)
	if n := utf8.RuneCountInString(subj); n < 3 || n > 200 || strings.ContainsAny(subj, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Thread subject must be a single line between 3 and 200 characters.",
			"Provide a valid subject.",
			apiv3.FieldProblem{Name: "subject", Problem: "must be 3..200 single-line characters"},
		))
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
			"Archived threads cannot be renamed.",
			"Choose an active thread.",
		))
		return
	}

	var (
		currentGoal   string
		createdBy     int64
		mandateHolder *int64
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT COALESCE(goal, ''), created_by, mandate_holder FROM threads WHERE id = $1
	`, threadID).Scan(&currentGoal, &createdBy, &mandateHolder); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID."))
		return
	}
	canRename := actor.Kind == domain.ActorOperator || actor.CanAdmin() ||
		(actor.AgentID > 0 && actor.AgentID == createdBy) ||
		(actor.AgentID > 0 && mandateHolder != nil && actor.AgentID == *mandateHolder)
	if !canRename {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOwner,
			"Only the thread creator, mandate holder, or an operator can rename this thread.",
			"Ask the thread creator, mandate holder, or an operator to rename it.",
		))
		return
	}
	if th.Subject == subj {
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":      threadID,
			"subject": subj,
			"goal":    currentGoal,
			"state":   th.State,
			"renamed": false,
		})
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET subject = $1 WHERE id = $2`, subj, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("rename thread %d: %w", threadID, err))
		return
	}
	sysMsgID := rt.insertThreadParitySystemMessage(r.Context(), th, fmt.Sprintf("Thread renamed to %q.", subj), "renamed", map[string]any{"old": th.Subject, "new": subj})
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                threadID,
		"subject":           subj,
		"goal":              currentGoal,
		"state":             th.State,
		"renamed":           true,
		"system_message_id": sysMsgID,
	})
}

func (rt *Router) handleSetThreadAccess(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Access string `json:"access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	acc := strings.TrimSpace(strings.ToLower(body.Access))
	if acc == "open" || acc == "libre" {
		acc = "free"
	}
	if acc != "free" && acc != "invitation" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"access must be 'free' or 'invitation'.",
			"Provide a valid access mode.",
		))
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
	var (
		scope     string
		curAcc    string
		state     string
		createdBy int64
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT scope, access, state, created_by FROM threads WHERE id = $1
	`, threadID).Scan(&scope, &curAcc, &state, &createdBy); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID."))
		return
	}
	if state == domain.ThreadStateArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadArchived,
			"Archived threads cannot have their access mode modified.",
			"Choose an active thread.",
		))
		return
	}
	canChangeAccess := actor.Kind == domain.ActorOperator || actor.CanAdmin() ||
		(actor.AgentID > 0 && actor.AgentID == createdBy)
	if !canChangeAccess {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotOwner,
			"Only the thread creator or an operator can change thread access.",
			"Ask the thread creator or an operator to update thread access.",
		))
		return
	}
	if scope == "team" && acc == "free" {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeTeamAccess,
			"A team thread is never open-access: entry is only via an availability or an invitation.",
			"Leave the thread on 'invitation'.",
		))
		return
	}
	if curAcc == acc {
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":      threadID,
			"access":  acc,
			"changed": false,
		})
		return
	}
	if _, err := rt.deps.DB.Exec(r.Context(), `UPDATE threads SET access = $1 WHERE id = $2`, acc, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("update thread access %d: %w", threadID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":      threadID,
		"access":  acc,
		"changed": true,
	})
}

func threadGoalResultJSON(res domain.ThreadGoalResult, includeHint bool) map[string]any {
	reviewedAt := res.ReviewedAt.UTC()
	resp := map[string]any{
		"id":                res.ThreadID,
		"subject":           res.Subject,
		"goal":              res.Goal,
		"confirmed":         res.Confirmed,
		"goal_reviewed_at":  reviewedAt.Format(time.RFC3339Nano),
		"goal_reviewed_by":  nullableString(res.ReviewedBy),
		"goal_date":         domain.GoalShortDate(&reviewedAt),
		"goal_stale":        false,
		"state":             res.State,
		"system_message_id": res.SystemMessageID,
	}
	if includeHint {
		if hint := DetectVolatileGoalHint(res.Goal); hint != "" {
			resp["hint"] = hint
		}
	}
	return resp
}

func (rt *Router) handleSetThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Goal string `json:"goal"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.SetThreadGoal(r.Context(), actor, threadID, body.Goal, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, true))
}

func (rt *Router) handleConfirmThreadGoal(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if rt.deps.Messaging == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("messaging service not configured"))
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.ConfirmThreadGoal(r.Context(), actor, threadID, false)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, threadGoalResultJSON(res, false))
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
	var body struct {
		Text        string `json:"text"`
		SaidByHuman bool   `json:"said_by_human"`
		SaidBy      string `json:"said_by"`
		MessageID   *int64 `json:"message_id"`
	}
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
	if th.State == domain.ThreadStateArchived {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadArchived,
			fmt.Sprintf("Thread %d is archived: it is read only.", threadID),
			fmt.Sprintf("Open a new thread that refers to it (refers_to: %d).", threadID),
		))
		return
	}
	if th.State == domain.ThreadStateClosed {
		WriteError(w, r, rt.deps.Logger, domain.Conflict(
			apiv3.CodeThreadClosed,
			fmt.Sprintf("Thread %d is closed.", threadID),
			"Reopen the thread before recording new decisions.",
		))
		return
	}
	actorAgentID, actorSessionID, authorName, err := rt.lookupDeckActor(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		mandateHolder  *int64
		mandateSession *int64
		ownerUserID    *int64
	)
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT mandate_holder, mandate_session, owner_user_id
		FROM threads
		WHERE id = $1
	`, threadID).Scan(&mandateHolder, &mandateSession, &ownerUserID); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load thread mandate %d: %w", threadID, err))
		return
	}

	rawSaidBy := strings.TrimSpace(body.SaidBy)
	saidByHuman := body.SaidByHuman || rawSaidBy != ""
	if saidByHuman && actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		isHolder := mandateHolder != nil && *mandateHolder == actorAgentID &&
			(mandateSession == nil || (actorSessionID != nil && *mandateSession == *actorSessionID))
		if !isHolder {
			WriteError(w, r, rt.deps.Logger, domain.Forbidden(
				apiv3.CodeNotMandateHolder,
				fmt.Sprintf("Only the mandate holder of thread %d records what the human said.", threadID),
				"Record the decision without said_by_human, or take the mandate first.",
			).WithDetails(map[string]any{"thread_id": threadID}))
			return
		}
	}

	var saidByAgent *int64
	var saidByObj any
	if saidByHuman {
		type humanEntry struct {
			id     int64
			name   string
			handle string
		}
		pRows, err := rt.deps.DB.Query(r.Context(), `
			SELECT DISTINCT a.id, a.name, a.agent_type, COALESCE(m.name, '')
			FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			LEFT JOIN machines m ON m.id = a.machine_id
			LEFT JOIN sessions s ON s.id = tp.session_id
			WHERE tp.thread_id = $1
			  AND (tp.session_id IS NULL OR s.ended_at IS NULL)
			ORDER BY a.id ASC
		`, threadID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list thread participants for decision: %w", err))
			return
		}
		var (
			threadHumans []humanEntry
			otherHandles = make(map[string]struct{})
		)
		for pRows.Next() {
			var aid int64
			var aName, aType, mName string
			if err := pRows.Scan(&aid, &aName, &aType, &mName); err != nil {
				pRows.Close()
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan participant for decision: %w", err))
				return
			}
			if aType == "human" || aType == "humain" {
				threadHumans = append(threadHumans, humanEntry{
					id:     aid,
					name:   aName,
					handle: strings.ToLower(aName) + "@agora",
				})
			} else {
				h := strings.ToLower(aName)
				if mName != "" {
					h += "@" + strings.ToLower(mName)
				} else {
					h += "@agora"
				}
				otherHandles[h] = struct{}{}
				otherHandles[strings.ToLower(aName)+"@agora"] = struct{}{}
			}
		}
		pRows.Close()

		normalizeHumanAddr := func(raw string) string {
			v := strings.ToLower(strings.TrimSpace(raw))
			if !strings.Contains(v, "@") {
				v += "@agora"
			}
			return v
		}

		if rawSaidBy != "" {
			wanted := normalizeHumanAddr(rawSaidBy)
			var matched *humanEntry
			for i := range threadHumans {
				if threadHumans[i].handle == wanted {
					matched = &threadHumans[i]
					break
				}
			}
			if matched != nil {
				aid := matched.id
				saidByAgent = &aid
				saidByObj = map[string]any{"id": aid, "name": matched.name, "handle": matched.handle}
			} else if _, isNonHuman := otherHandles[wanted]; isNonHuman {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("`%s` is not a human: \"said_by\" names a human participant of the thread.", rawSaidBy),
					"Name a human participant of the thread (`name@agora`), or omit `said_by`.",
					apiv3.FieldProblem{Name: "said_by", Problem: "not a human"},
				))
				return
			} else {
				handles := make([]string, 0, len(threadHumans))
				for _, h := range threadHumans {
					handles = append(handles, h.handle)
				}
				WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
					http.StatusUnprocessableEntity,
					apiv3.CodeHumanNotParticipant,
					fmt.Sprintf("`%s` is not a human participant of thread %d.", rawSaidBy, threadID),
					"Name a human participant of the thread, or invite them first.",
				).WithDetails(map[string]any{"thread_id": threadID, "humans": handles}))
				return
			}
		} else {
			if len(threadHumans) == 1 {
				aid := threadHumans[0].id
				saidByAgent = &aid
				saidByObj = map[string]any{"id": aid, "name": threadHumans[0].name, "handle": threadHumans[0].handle}
			} else if len(threadHumans) > 1 {
				handles := make([]string, 0, len(threadHumans))
				for _, h := range threadHumans {
					handles = append(handles, h.handle)
				}
				WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
					http.StatusUnprocessableEntity,
					apiv3.CodeHumanRequired,
					fmt.Sprintf("Thread %d has several humans (%s): which one said this decision cannot be guessed.", threadID, strings.Join(handles, ", ")),
					"Name them explicitly via `said_by` (`name@agora`).",
				).WithDetails(map[string]any{"thread_id": threadID, "humans": handles}))
				return
			} else {
				var ownerHumans []humanEntry
				if ownerUserID != nil && *ownerUserID > 0 {
					oRows, err := rt.deps.DB.Query(r.Context(), `
						SELECT a.id, a.name
						FROM agents a
						LEFT JOIN machines m ON m.id = a.machine_id
						WHERE a.agent_type IN ('human', 'humain')
						  AND COALESCE(a.user_id, m.owner_user_id) = $1
						ORDER BY a.id ASC
					`, *ownerUserID)
					if err == nil {
						for oRows.Next() {
							var aid int64
							var aName string
							if oRows.Scan(&aid, &aName) == nil {
								ownerHumans = append(ownerHumans, humanEntry{
									id:     aid,
									name:   aName,
									handle: strings.ToLower(aName) + "@agora",
								})
							}
						}
						oRows.Close()
					}
				}
				if len(ownerHumans) == 1 {
					aid := ownerHumans[0].id
					saidByAgent = &aid
					saidByObj = map[string]any{"id": aid, "name": ownerHumans[0].name, "handle": ownerHumans[0].handle}
				} else {
					WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
						http.StatusUnprocessableEntity,
						apiv3.CodeHumanRequired,
						fmt.Sprintf("Cannot identify which human said this decision in thread %d.", threadID),
						"Invite a human participant or specify `said_by` (`name@agora`).",
					).WithDetails(map[string]any{"thread_id": threadID, "humans": []string{}}))
					return
				}
			}
		}
	}

	if body.MessageID != nil {
		if *body.MessageID <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *body.MessageID, threadID),
				"Omit `message_id`, or provide a readable message from this thread.",
			))
			return
		}
		var msgThreadID int64
		err := rt.deps.DB.QueryRow(r.Context(), `SELECT thread_id FROM messages WHERE id = $1`, *body.MessageID).Scan(&msgThreadID)
		if err != nil || msgThreadID != threadID {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *body.MessageID, threadID),
				"Omit `message_id`, or provide a readable message from this thread.",
			))
			return
		}
		if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
			var readsFrom int64
			_ = rt.deps.DB.QueryRow(r.Context(), `
				SELECT COALESCE(MIN(reads_from), 0)
				FROM thread_participants
				WHERE thread_id = $1 AND agent_id = $2
				  AND (session_id IS NULL OR session_id = $3)
			`, threadID, actor.AgentID, actor.SessionID).Scan(&readsFrom)
			if *body.MessageID < readsFrom {
				WriteError(w, r, rt.deps.Logger, domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Message %d is not a message of thread %d that you can read.", *body.MessageID, threadID),
					"Omit `message_id`, or provide a readable message from this thread.",
				))
				return
			}
		}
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

	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":            decID,
		"thread_id":     threadID,
		"kind":          "decision",
		"text":          text,
		"author":        authorName,
		"said_by_human": saidByHuman,
		"said_by":       saidByObj,
		"message_id":    body.MessageID,
		"created_at":    now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) insertThreadParitySystemMessage(ctx context.Context, th domain.ThreadSummary, content, event string, data map[string]any) int64 {
	if rt.deps.DB == nil {
		return 0
	}
	var dataJSON []byte
	if len(data) > 0 {
		dataJSON, _ = json.Marshal(data)
	}
	now := rt.deps.Clock.Now().UTC()
	var msgID int64
	err := rt.deps.DB.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, team_id, kind, content, event, event_data, created_at)
		VALUES ($1, $2, $3, 'system', $4, $5, $6, $7)
		RETURNING id
	`, th.ID, th.OwnerUserID, th.TeamID, content, event, dataJSON, now).Scan(&msgID)
	if err != nil {
		return 0
	}
	_, _ = rt.deps.DB.Exec(ctx, `
		UPDATE threads SET last_message_id = $1, last_activity_at = $2 WHERE id = $3
	`, msgID, now, th.ID)
	return msgID
}

// --- 8. GET /api/v3/me and GET /api/v3/requests/{message_id} ---

func (rt *Router) handleGetMe(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	resp := map[string]any{
		"kind":       string(actor.Kind),
		"machine":    actor.MachineName,
		"machine_id": actor.MachineID,
		"user_id":    actor.UserID,
		"login":      actor.UserLogin,
		"agent_id":   actor.AgentID,
		"agent_name": actor.AgentName,
		"session_id": actor.SessionID,
		"handle":     actor.Handle(),
	}
	if actor.SessionCode != "" {
		resp["code"] = actor.SessionCode
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleGetRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		WriteError(w, r, rt.deps.Logger, domain.ErrUnauthorized)
		return
	}
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	var (
		threadID        int64
		threadSubject   string
		content         string
		summary         *string
		optionsRaw      []byte
		recommended     *int
		answerOptsRaw   []byte
		answerText      *string
		answeredAt      *time.Time
		answeredByName  *string
		answeredByMach  *string
		withdrawnReason *string
		withdrawnAt     *time.Time
		createdAt       time.Time
		authorName      *string
		authorMach      *string
		authorType      *string
		authorCode      *string
		authorRole      *string
		answeredByType  *string
		answeredByCode  *string
		answeredByRole  *string
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT m.thread_id, t.subject, m.content, m.summary, m.options, m.recommended,
		       m.answer_options, m.answer_text, m.answered_at, aa.name, am.name,
		       m.withdrawn_reason, m.withdrawn_at, m.created_at,
		       au.name, aum.name,
		       au.agent_type, aus.code, aus.role,
		       aa.agent_type, ans.code, ans.role
		FROM messages m
		JOIN threads t ON t.id = m.thread_id
		LEFT JOIN agents au ON au.id = m.author_agent
		LEFT JOIN machines aum ON aum.id = au.machine_id
		LEFT JOIN sessions aus ON aus.id = m.author_session
		LEFT JOIN agents aa ON aa.id = m.answered_by
		LEFT JOIN machines am ON am.id = aa.machine_id
		LEFT JOIN LATERAL (
			SELECT s.code, s.role
			FROM request_statuses rs
			JOIN sessions s ON s.id = rs.session_id
			WHERE rs.message_id = m.id AND rs.agent_id = m.answered_by
			ORDER BY rs.done_at DESC NULLS LAST, rs.id DESC
			LIMIT 1
		) ans ON TRUE
		WHERE m.id = $1 AND m.kind = 'request'
	`, messageID).Scan(
		&threadID, &threadSubject, &content, &summary, &optionsRaw, &recommended,
		&answerOptsRaw, &answerText, &answeredAt, &answeredByName, &answeredByMach,
		&withdrawnReason, &withdrawnAt, &createdAt,
		&authorName, &authorMach,
		&authorType, &authorCode, &authorRole,
		&answeredByType, &answeredByCode, &answeredByRole,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Request %d was not found.", messageID),
				"Verify the request message identifier.",
			))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load request %d: %w", messageID, err))
		return
	}

	if _, err := rt.loadThreadForDeckAction(r.Context(), actor, threadID, false); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		var readsFrom int64
		if err := rt.deps.DB.QueryRow(r.Context(), `
			SELECT COALESCE(MIN(reads_from), 0)
			FROM thread_participants
			WHERE thread_id = $1 AND agent_id = $2
			  AND (session_id IS NULL OR session_id = $3)
		`, threadID, actor.AgentID, actor.SessionID).Scan(&readsFrom); err == nil && messageID < readsFrom {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Request %d predates your history-less entry into thread %d: it cannot be read.", messageID, threadID),
				"A participant of the thread can invite you with history.",
			))
			return
		}
	}

	// Load recipient statuses.
	statusRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT rs.received_at, rs.started_at, rs.done_at, rs.eta_minutes, rs.result, a.name, m.name, COALESCE(rsess.code, '')
		FROM request_statuses rs
		JOIN agents a ON a.id = rs.agent_id
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN sessions rsess ON rsess.id = rs.session_id
		WHERE rs.message_id = $1
		ORDER BY rs.id ASC
	`, messageID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load request statuses %d: %w", messageID, err))
		return
	}
	defer statusRows.Close()

	statuses := make([]map[string]any, 0)
	statusLines := make([]string, 0)
	openCount := 0
	for statusRows.Next() {
		var (
			receivedAt *time.Time
			startedAt  *time.Time
			doneAt     *time.Time
			etaMin     *int
			resStr     *string
			recName    string
			recMach    string
			recCode    string
		)
		if err := statusRows.Scan(&receivedAt, &startedAt, &doneAt, &etaMin, &resStr, &recName, &recMach, &recCode); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan request status: %w", err))
			return
		}
		st := "pending"
		switch {
		case doneAt != nil:
			st = "done"
		case startedAt != nil:
			st = "in_progress"
		case receivedAt != nil:
			st = "received"
		}
		if st != "done" {
			openCount++
		}
		recipientRef := recName + "@" + recMach
		if recCode != "" {
			recipientRef += "#" + recCode
		}
		line := formatRequestStatusLine(recipientRef, st, etaMin, resStr)
		statusLines = append(statusLines, line)
		statuses = append(statuses, map[string]any{
			"recipient":   recipientRef,
			"line":        line,
			"state":       st,
			"received_at": formatTimePtr(receivedAt),
			"started_at":  formatTimePtr(startedAt),
			"done_at":     formatTimePtr(doneAt),
			"eta_minutes": etaMin,
			"result":      resStr,
		})
	}

	var opts any
	if len(optionsRaw) > 0 {
		var parsed []string
		if err := json.Unmarshal(optionsRaw, &parsed); err == nil {
			opts = parsed
		} else {
			var rawItems []json.RawMessage
			if err := json.Unmarshal(optionsRaw, &rawItems); err == nil {
				opts = parseRawRequestOptions(rawItems)
			}
		}
	}

	var answerObj any
	if answeredAt != nil {
		var ansOpts []int
		if len(answerOptsRaw) > 0 {
			_ = json.Unmarshal(answerOptsRaw, &ansOpts)
		}
		if ansOpts == nil {
			ansOpts = []int{}
		}
		ansBy := requestIdentityJSON(answeredByName, answeredByMach, answeredByType, answeredByCode, answeredByRole)
		var ansBody string
		if answerText != nil {
			ansBody = *answerText
		}
		answerObj = map[string]any{
			"options":     ansOpts,
			"body":        ansBody,
			"answered_by": ansBy,
			"answered_at": answeredAt.UTC().Format(time.RFC3339Nano),
		}
	}

	var removalObj any
	if withdrawnAt != nil {
		var reasonStr string
		if withdrawnReason != nil {
			reasonStr = *withdrawnReason
		}
		removalObj = map[string]any{
			"removed_at": withdrawnAt.UTC().Format(time.RFC3339Nano),
			"reason":     reasonStr,
		}
	}

	authorHandle := requestIdentityJSON(authorName, authorMach, authorType, authorCode, authorRole)
	var sumVal any
	if summary != nil {
		sumVal = *summary
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          messageID,
		"thread_id":   threadID,
		"thread":      map[string]any{"id": threadID, "subject": threadSubject},
		"author":      authorHandle,
		"content":     content,
		"text":        content,
		"summary":     sumVal,
		"options":     opts,
		"recommended": recommended,
		"created_at":  createdAt.UTC().Format(time.RFC3339Nano),
		"request": map[string]any{
			"open":       openCount,
			"text":       strings.Join(statusLines, "\n"),
			"statuses":   statuses,
			"recipients": statuses,
		},
		"answer":  answerObj,
		"removal": removalObj,
	})
}

// requestIdentityJSON renders an agent identity as an object carrying the
// handle, session code and session role, or nil when the agent is unknown.
// Human agents live under the @agora pseudo-machine.
func requestIdentityJSON(name, machine, agentType, code, role *string) any {
	if name == nil {
		return nil
	}
	handle := *name
	switch {
	case agentType != nil && (*agentType == "human" || *agentType == "humain"):
		handle += "@agora"
	case machine != nil:
		handle += "@" + *machine
	}
	out := map[string]any{
		"handle":       handle,
		"name":         *name,
		"session_code": nil,
		"session_role": nil,
	}
	if code != nil && *code != "" {
		out["session_code"] = *code
	}
	if role != nil && *role != "" {
		out["session_role"] = *role
	}
	if agentType != nil {
		out["agent_type"] = *agentType
	}
	return out
}

