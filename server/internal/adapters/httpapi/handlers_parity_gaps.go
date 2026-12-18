package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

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
		deckID         int64
		deckOriginID   int64
		deckIsOrigin   bool
		deckAccessMode string
		deckOwnerAgent int64
		deckState      string
		deckRound      int
		deckNature     string
		blkType        string
		blkVer         int
		blkPos         int
		blkArchived    *time.Time
		deckArchived   *time.Time
		blkContent     *string
		blkAttID       *int64
		blkCaption     *string
		blkStatus      *string
		blkUpdatedAt   time.Time
		updAgentName   string
		updMachineName string
		deckChoiceRaw  []byte
		deckAudience   string
		blkChoicesRaw  []byte
		blkPanelID     *int64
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
