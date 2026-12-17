package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

const (
	autoHandoffDefaultThreshold = 300000
	autoHandoffMinThreshold     = 150000
	autoHandoffMaxThreshold     = 900000
)

func (rt *Router) registerUIRoutes() {
	// Self-documentation is always available for authenticated callers.
	rt.mux.HandleFunc("GET /api/v3/selfdoc", rt.handleSelfDoc)
	rt.mux.HandleFunc("GET /api/v3/ui/selfdoc", rt.handleSelfDoc)

	// Browser interface session lock state (public read-only check).
	rt.mux.HandleFunc("GET /api/v3/ui/session", rt.handleUISession)

	// Sender display preference (inline / large).
	rt.mux.HandleFunc("GET /api/v3/ui/me/display", rt.handleGetDisplay)
	rt.mux.HandleFunc("PUT /api/v3/ui/me/display", rt.handleSetDisplay)
	rt.mux.HandleFunc("GET /api/v3/me/display", rt.handleGetDisplay)
	rt.mux.HandleFunc("PUT /api/v3/me/display", rt.handleSetDisplay)

	// Auxiliary UI boot/polling endpoints.
	rt.mux.HandleFunc("GET /api/v3/ui/version", rt.handleUIVersion)
	rt.mux.HandleFunc("GET /api/v3/ui/settings/auto-handoff", rt.handleUIAutoHandoffSettings)
	rt.mux.HandleFunc("PUT /api/v3/ui/settings/auto-handoff", rt.handleSetUIAutoHandoffSettings)
	rt.mux.HandleFunc("PUT /api/v3/ui/sessions/{session_id}/auto-handoff", rt.handleSetSessionAutoHandoff)
	rt.mux.HandleFunc("GET /api/v3/admin/enrollments", rt.handleAdminListEnrollments)
	// Cloisonned /admin console overview (strictly sealed to the platform admin).
	rt.mux.HandleFunc("GET /api/v3/admin/overview", rt.handleAdminConsoleOverview)
	rt.mux.HandleFunc("GET /api/v3/admin/presets", rt.handleAdminListPresets)
	rt.mux.HandleFunc("POST /api/v3/admin/presets", rt.handleAdminCreatePreset)
	rt.mux.HandleFunc("PATCH /api/v3/admin/presets/{preset_id}", rt.handleAdminPatchPreset)
	rt.mux.HandleFunc("DELETE /api/v3/admin/presets/{preset_id}", rt.handleAdminDeletePreset)
	rt.mux.HandleFunc("GET /api/v3/ui/documents", rt.handleUIListDocumentsParity)
	rt.mux.HandleFunc("POST /api/v3/ui/documents/file", rt.handleUIFileDocuments)
	rt.mux.HandleFunc("POST /api/v3/ui/documents/unfile", rt.handleUIUnfileDocuments)
	rt.mux.HandleFunc("POST /api/v3/ui/documents/new", rt.handleUINewDocuments)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/decks/{document_id}/visit", rt.handleUIVisitDeck)
	rt.mux.HandleFunc("GET /api/v3/ui/documents/{document_id}", rt.handleUIGetDocument)
	rt.mux.HandleFunc("GET /api/v3/ui/decks/{deck_id}/thread", rt.handleUIDeckThread)
	rt.mux.HandleFunc("GET /api/v3/ui/messages/{message_id}/thread", rt.handleUIMessageThread)
	rt.mux.HandleFunc("GET /api/v3/ui/quotas", rt.handleUIQuotas)
	rt.mux.HandleFunc("GET /api/v3/ui/quotas/history", rt.handleUIQuotasHistory)
	rt.mux.HandleFunc("GET /api/v3/ui/quotas/forecast", rt.handleUIQuotasForecast)
	rt.mux.HandleFunc("GET /api/v3/ui/usage", rt.handleUIUsageParity)
	rt.mux.HandleFunc("GET /api/v3/ui/recent", rt.handleUIRecent)
	rt.mux.HandleFunc("GET /api/v3/ui/silent-sessions", rt.handleUISilentSessions)
	rt.mux.HandleFunc("GET /api/v3/ui/reconnects", rt.handleUIReconnects)
	rt.mux.HandleFunc("GET /api/v3/ui/forge-aliases", rt.handleUIForgeAliases)
	rt.mux.HandleFunc("POST /api/v3/ui/forge-aliases", rt.handleUICreateForgeAlias)
	rt.mux.HandleFunc("DELETE /api/v3/ui/forge-aliases/{alias_id}", rt.handleUIDeleteForgeAlias)
	rt.mux.HandleFunc("GET /api/v3/ui/people", rt.handleUIPeople)
	rt.mux.HandleFunc("GET /api/v3/ui/logins", rt.handleUILogins)
	rt.mux.HandleFunc("POST /api/v3/ui/logins/{login_id}/seen", rt.handleUILoginSeen)
	rt.mux.HandleFunc("GET /api/v3/ui/auth-factors", rt.handleUIAuthFactors)
	rt.mux.HandleFunc("GET /api/v3/ui/availabilities", rt.handleUIAvailabilities)
	rt.mux.HandleFunc("GET /api/v3/ui/machines/choices", rt.handleUIMachineChoices)
	rt.mux.HandleFunc("GET /api/v3/ui/telemetry", rt.handleUIGetTelemetry)
	rt.mux.HandleFunc("POST /api/v3/ui/telemetry", rt.handleUITelemetry)
	rt.mux.HandleFunc("POST /api/v3/ui/telemetry/reset", rt.handleUIResetTelemetry)
	rt.mux.HandleFunc("POST /api/v3/ui/logout", rt.handleUILogout)
	rt.mux.HandleFunc("GET /api/v3/pulse", rt.handlePulseParity)
	rt.mux.HandleFunc("GET /api/v3/activity", rt.handleActivityParity)
	rt.mux.HandleFunc("GET /api/v3/activity/history", rt.handleActivityHistoryParity)

	// Unified UI SSE stream.
	rt.mux.HandleFunc("GET /api/v3/ui/events", rt.handleUIEvents)

	if rt.deps.UI == nil {
		return
	}
	rt.mux.HandleFunc("GET /api/v3/ui/me", rt.handleUIMe)
	rt.mux.HandleFunc("GET /api/v3/ui/for-you", rt.handleUIForYou)
	rt.mux.HandleFunc("GET /api/v3/ui/overview", rt.handleUIOverview)
	rt.mux.HandleFunc("GET /api/v3/ui/network", rt.handleUINetwork)
	rt.mux.HandleFunc("GET /api/v3/ui/activity", rt.handleUIActivity)
}

func (rt *Router) requireUIOperator(r *http.Request) (domain.Actor, error) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		return domain.Actor{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required for UI endpoints.",
			"Sign in via POST /api/v3/ui/login.",
		)
	}
	if actor.Kind == domain.ActorOperator && actor.UserID > 0 {
		return actor, nil
	}
	return domain.Actor{}, domain.Forbidden(
		apiv3.CodeNotOperator,
		"Human interface authentication is required for this endpoint.",
		"Authenticate with an interface session cookie.",
	)
}

func (rt *Router) handleSelfDoc(w http.ResponseWriter, _ *http.Request) {
	if rt.deps.UI != nil {
		WriteJSON(w, http.StatusOK, rt.deps.UI.SelfDoc())
		return
	}
	svc := app.NewUIService(nil, rt.deps.Clock, rt.deps.Version)
	WriteJSON(w, http.StatusOK, svc.SelfDoc())
}

func extractInterfaceCookie(r *http.Request) string {
	return readInterfaceCookie(r)
}

func (rt *Router) handleUIGetDocument(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	docID, err := parsePositiveID(r.PathValue("document_id"), "document_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID."))
		return
	}

	var (
		id, threadID, ownerUserID      int64
		deckID                         *int64
		subject, title, content        string
		handle, agentName, machineName string
		agentType                      string
		createdAt                      time.Time
		archivedAt                     *time.Time
		archivedBy                     *string
		audience                       *string
		pinnedAt                       *time.Time
		pinnedBy                       *string
		version                        *int
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT d.id, d.thread_id, t.subject, d.deck_id, d.title,
		       COALESCE((SELECT b.content FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), d.content),
		       COALESCE(a.name || '@' || m.name, ''), a.name, m.name, a.agent_type,
		       COALESCE(a.user_id, m.owner_user_id, 0),
		       d.created_at, d.archived_at, d.archived_by,
		       dk.audience, dk.pinned_at, dk.pinned_by,
		       COALESCE((SELECT b.version FROM blocks b WHERE b.deck_id = d.deck_id ORDER BY b.position ASC LIMIT 1), 1)
		FROM documents d
		JOIN threads t ON t.id = d.thread_id
		LEFT JOIN decks dk ON dk.id = d.deck_id
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		WHERE d.id = $1
		  AND `+userSeesThreadSQL("t", "$2")+`
	`, docID, actor.UserID).Scan(
		&id, &threadID, &subject, &deckID, &title, &content,
		&handle, &agentName, &machineName, &agentType,
		&ownerUserID,
		&createdAt, &archivedAt, &archivedBy,
		&audience, &pinnedAt, &pinnedBy, &version,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("get ui document %d: %w", docID, err))
		return
	}
	aud := "human"
	if audience != nil && *audience != "" {
		aud = *audience
	}
	ver := 1
	if version != nil && *version > 0 {
		ver = *version
	}
	authorMap := map[string]any{
		"handle":     handle,
		"name":       agentName,
		"machine":    machineName,
		"agent_type": agentType,
	}
	if isForeignOwner(actor.UserID, ownerUserID) {
		if !isHumanAgentType(agentType) {
			authorMap["handle"] = nil
		}
		authorMap["machine"] = nil
		authorMap["external"] = true
		authorMap["externe"] = true
	}
	out := map[string]any{
		"id":             id,
		"thread_id":      threadID,
		"thread_subject": subject,
		"deck_id":        deckID,
		"title":          title,
		"content":        content,
		"version":        ver,
		"audience":       aud,
		"pinned":         pinnedAt != nil,
		"pinned_at":      formatTimePtr(pinnedAt),
		"pinned_by":      derefStrPtr(pinnedBy),
		"author":         authorMap,
		"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
		"archived_at":    formatTimePtr(archivedAt),
		"archived_by":    derefStrPtr(archivedBy),
		"secret_like":    []any{},
	}
	if deckID != nil && rt.deps.Content != nil {
		if deck, dErr := rt.deps.Content.GetDeck(r.Context(), actor, threadID, *deckID, queryBool(r, "archived")); dErr == nil {
			blocks := make([]map[string]any, 0, len(deck.Blocks))
			for _, b := range deck.Blocks {
				blocks = append(blocks, blockToJSON(b))
			}
			rt.enrichBlocksWithPreviousVerdicts(r.Context(), blocks)
			out["blocks"] = blocks
		}
	}
	if refs := rt.resolveTextRefs(r.Context(), actor, content); refs != nil {
		out["refs"] = refs
	}
	WriteJSON(w, http.StatusOK, out)
}
