package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/reqcache"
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

func (rt *Router) handleUISession(w http.ResponseWriter, r *http.Request) {
	if rt.deps.Auth == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"authenticated":  false,
			"setup_required": true,
			"lang":           detectRequestLang(r),
			"code_defined":   false,
			"login_required": false,
			"locked_for_s":   0,
			"passkeys":       false,
			"user":           nil,
		})
		return
	}
	cookieVal := extractInterfaceCookie(r)
	st, err := rt.deps.Auth.SessionState(r.Context(), cookieVal)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	lockedForS := rt.deps.Auth.CheckLoginLock(r.Context(), clientIP(r), "")
	var userPayload any
	if st.User != nil {
		userPayload = map[string]any{
			"login":          st.User.Login,
			"display_name":   st.User.DisplayName,
			"email":          st.User.Email,
			"platform_admin": st.User.PlatformAdmin,
			"short_code":     st.ShortCode,
		}
	}
	hasPasskeys := rt.passkeysAvailable(r)
	if hasPasskeys && rt.deps.DB != nil {
		var count int64
		if err := rt.deps.DB.QueryRow(r.Context(), `SELECT COUNT(*) FROM auth_factors WHERE kind = 'passkey'`).Scan(&count); err == nil {
			hasPasskeys = count > 0
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated":  st.Authenticated,
		"setup_required": st.SetupRequired,
		"lang":           detectRequestLang(r),
		"code_defined":   st.CodeDefined,
		"login_required": st.LoginRequired,
		"locked_for_s":   lockedForS,
		"passkeys":       hasPasskeys,
		"user":           userPayload,
	})
}

func (rt *Router) handleGetDisplay(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Sign in or provide a valid session token.",
		))
		return
	}
	val := "inline"
	if rt.deps.DB != nil {
		var raw *string
		var err error
		if !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && actor.AgentID > 0 {
			err = rt.deps.DB.QueryRow(r.Context(), `SELECT display FROM agents WHERE id = $1`, actor.AgentID).Scan(&raw)
		} else if actor.UserID > 0 {
			err = rt.deps.DB.QueryRow(r.Context(), `SELECT display FROM users WHERE id = $1`, actor.UserID).Scan(&raw)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("read display preference: %w", err))
			return
		}
		if raw != nil && (*raw == "inline" || *raw == "large") {
			val = *raw
		}
	} else if rt.deps.UI != nil && actor.UserID > 0 {
		if profile, err := rt.deps.UI.GetMe(r.Context(), actor); err == nil && (profile.Display == "inline" || profile.Display == "large") {
			val = profile.Display
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"display": val,
	})
}

func (rt *Router) handleSetDisplay(w http.ResponseWriter, r *http.Request) {
	var actor domain.Actor
	if strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		var err error
		actor, err = rt.requireUIOperator(r)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	} else {
		actor, _ = ActorFromContext(r.Context())
		if !actor.IsAuthenticated() {
			WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
				apiv3.CodeMissingToken,
				"Authentication is required.",
				"Sign in or provide a valid session token.",
			))
			return
		}
	}
	var body struct {
		Display string `json:"display"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	val := strings.TrimSpace(strings.ToLower(body.Display))
	if val != "inline" && val != "large" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Display preference must be 'inline' or 'large'.",
			"Send {\"display\": \"inline\"} or {\"display\": \"large\"}.",
			apiv3.FieldProblem{Name: "display", Problem: "must be 'inline' or 'large'"},
		))
		return
	}
	if rt.deps.DB != nil {
		var err error
		if !strings.HasPrefix(r.URL.Path, "/api/v3/ui/") && actor.AgentID > 0 {
			_, err = rt.deps.DB.Exec(r.Context(), `UPDATE agents SET display = $1 WHERE id = $2`, val, actor.AgentID)
		} else if actor.UserID > 0 {
			_, err = rt.deps.DB.Exec(r.Context(), `UPDATE users SET display = $1 WHERE id = $2`, val, actor.UserID)
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("persist display preference: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"display": val,
	})
}

func (rt *Router) handleUIVersion(w http.ResponseWriter, _ *http.Request) {
	ver := rt.staticAssetVersion()
	if ver == "" {
		ver = rt.deps.Version
	}
	if ver == "" {
		ver = "dev"
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, map[string]any{
		"version":     ver,
		"stylesheets": rt.listStaticStylesheets(),
	})
}

func (rt *Router) buildAutoHandoffPayload(ctx context.Context, userID int64) (map[string]any, error) {
	active := false
	threshold := autoHandoffDefaultThreshold
	onUnavailable := false
	wakeupsPaused := domain.DefaultWakeupsPaused
	warmHibernateEnabled := domain.WarmHibernateDefaultEnabled
	warmHibernateIdleMinutes := domain.WarmHibernateDefaultIdleMinutes
	warmHibernateContextMin := domain.WarmHibernateDefaultContextMin
	var warmHibernateFallbackRequests *int
	var warmHibernateFallbackTokens *int64
	var todayCount int64

	if rt.deps.DB != nil && userID > 0 {
		var dbThreshold *int
		err := rt.deps.DB.QueryRow(ctx, `
			SELECT auto_successor, auto_successor_threshold, auto_switch_on_unavailable, wakeups_paused,
			       warm_hibernate_enabled, warm_hibernate_idle_minutes, warm_hibernate_context_min,
			       warm_hibernate_fallback_requests, warm_hibernate_fallback_tokens
			FROM users
			WHERE id = $1
		`, userID).Scan(
			&active, &dbThreshold, &onUnavailable, &wakeupsPaused,
			&warmHibernateEnabled, &warmHibernateIdleMinutes, &warmHibernateContextMin,
			&warmHibernateFallbackRequests, &warmHibernateFallbackTokens,
		)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("read auto-handoff settings: %w", err)
		}
		if dbThreshold != nil && *dbThreshold > 0 {
			threshold = *dbThreshold
		}
		if warmHibernateIdleMinutes <= 0 {
			warmHibernateIdleMinutes = domain.WarmHibernateDefaultIdleMinutes
		}
		if warmHibernateContextMin <= 0 {
			warmHibernateContextMin = domain.WarmHibernateDefaultContextMin
		}
		dayStart := rt.deps.Clock.Now().UTC().Truncate(24 * time.Hour)
		_ = rt.deps.DB.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM handoffs
			WHERE owner_user_id = $1 AND trigger_kind = 'auto' AND requested_at >= $2
		`, userID, dayStart).Scan(&todayCount)
	}

	return map[string]any{
		"active":                           active,
		"threshold":                        threshold,
		"on_unavailable":                   onUnavailable,
		"wakeups_paused":                   wakeupsPaused,
		"warm_hibernate_enabled":           warmHibernateEnabled,
		"warm_hibernate_idle_minutes":      warmHibernateIdleMinutes,
		"warm_hibernate_context_min":       warmHibernateContextMin,
		"warm_hibernate_fallback_requests": warmHibernateFallbackRequests,
		"warm_hibernate_fallback_tokens":   warmHibernateFallbackTokens,
		"default":                          autoHandoffDefaultThreshold,
		"min":                              autoHandoffMinThreshold,
		"max":                              autoHandoffMaxThreshold,
		"proposed":                         []int{150000, 200000, 250000, 300000, 400000, 500000, 600000},
		"tools":                            []string{"claude-code", "gemini", "opencode", "vibe", "grok", "zcode"},
		"today":                            todayCount,
	}, nil
}

func (rt *Router) handleUIAutoHandoffSettings(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil && rt.deps.UI != nil {
		enabled := false
		threshold := autoHandoffDefaultThreshold
		onUnavailable := false
		wakeupsPaused := domain.DefaultWakeupsPaused
		warmHibernateEnabled := domain.WarmHibernateDefaultEnabled
		warmHibernateIdleMinutes := domain.WarmHibernateDefaultIdleMinutes
		warmHibernateContextMin := domain.WarmHibernateDefaultContextMin
		var warmHibernateFallbackRequests *int
		var warmHibernateFallbackTokens *int64
		if profile, err := rt.deps.UI.GetMe(r.Context(), actor); err == nil {
			enabled = profile.AutoSuccessor
			if profile.AutoSuccessorThreshold != nil && *profile.AutoSuccessorThreshold > 0 {
				threshold = *profile.AutoSuccessorThreshold
			}
			onUnavailable = profile.AutoSwitchOnUnavailable
			wakeupsPaused = profile.WakeupsPaused
			warmHibernateEnabled = profile.WarmHibernateEnabled
			if profile.WarmHibernateIdleMinutes > 0 {
				warmHibernateIdleMinutes = profile.WarmHibernateIdleMinutes
			}
			if profile.WarmHibernateContextMin > 0 {
				warmHibernateContextMin = profile.WarmHibernateContextMin
			}
			warmHibernateFallbackRequests = profile.WarmHibernateFallbackRequests
			warmHibernateFallbackTokens = profile.WarmHibernateFallbackTokens
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"active":                           enabled,
			"enabled":                          enabled,
			"threshold":                        threshold,
			"default":                          autoHandoffDefaultThreshold,
			"min":                              autoHandoffMinThreshold,
			"max":                              autoHandoffMaxThreshold,
			"proposed":                         []int{200000, 300000, 450000, 600000},
			"tools":                            []string{"claude-code", "codex", "gemini"},
			"today":                            0,
			"on_unavailable":                   onUnavailable,
			"wakeups_paused":                   wakeupsPaused,
			"warm_hibernate_enabled":           warmHibernateEnabled,
			"warm_hibernate_idle_minutes":      warmHibernateIdleMinutes,
			"warm_hibernate_context_min":       warmHibernateContextMin,
			"warm_hibernate_fallback_requests": warmHibernateFallbackRequests,
			"warm_hibernate_fallback_tokens":   warmHibernateFallbackTokens,
		})
		return
	}
	payload, err := rt.buildAutoHandoffPayload(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleSetUIAutoHandoffSettings(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Active                        *bool  `json:"active"`
		Enabled                       *bool  `json:"enabled"`
		Threshold                     *int   `json:"threshold"`
		OnUnavailable                 *bool  `json:"on_unavailable"`
		WakeupsPaused                 *bool  `json:"wakeups_paused"`
		WarmHibernateEnabled          *bool  `json:"warm_hibernate_enabled"`
		WarmHibernateIdleMinutes      *int   `json:"warm_hibernate_idle_minutes"`
		WarmHibernateContextMin       *int   `json:"warm_hibernate_context_min"`
		WarmHibernateFallbackRequests *int   `json:"warm_hibernate_fallback_requests"`
		WarmHibernateFallbackTokens   *int64 `json:"warm_hibernate_fallback_tokens"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	activeVal := body.Active
	if activeVal == nil {
		activeVal = body.Enabled
	}
	if activeVal == nil &&
		body.Threshold == nil &&
		body.OnUnavailable == nil &&
		body.WakeupsPaused == nil &&
		body.WarmHibernateEnabled == nil &&
		body.WarmHibernateIdleMinutes == nil &&
		body.WarmHibernateContextMin == nil &&
		body.WarmHibernateFallbackRequests == nil &&
		body.WarmHibernateFallbackTokens == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one setting field must be provided.",
			"Send active, threshold, on_unavailable, wakeups_paused, or a warm_hibernate_* setting.",
		))
		return
	}
	if body.Threshold != nil && (*body.Threshold < autoHandoffMinThreshold || *body.Threshold > autoHandoffMaxThreshold) {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("threshold must be between %d and %d.", autoHandoffMinThreshold, autoHandoffMaxThreshold),
			"Choose a context threshold between 150000 and 900000 tokens.",
			apiv3.FieldProblem{Name: "threshold", Problem: "out of range"},
		))
		return
	}
	if err := domain.ValidateWarmHibernateSettingsUpdate(
		body.WarmHibernateIdleMinutes,
		body.WarmHibernateContextMin,
		body.WarmHibernateFallbackRequests,
		body.WarmHibernateFallbackTokens,
	); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB != nil {
		var sets []string
		var args []any
		if activeVal != nil {
			args = append(args, *activeVal)
			sets = append(sets, fmt.Sprintf("auto_successor = $%d", len(args)))
		}
		if body.Threshold != nil {
			args = append(args, *body.Threshold)
			sets = append(sets, fmt.Sprintf("auto_successor_threshold = $%d", len(args)))
		}
		if body.OnUnavailable != nil {
			args = append(args, *body.OnUnavailable)
			sets = append(sets, fmt.Sprintf("auto_switch_on_unavailable = $%d", len(args)))
		}
		if body.WakeupsPaused != nil {
			args = append(args, *body.WakeupsPaused)
			sets = append(sets, fmt.Sprintf("wakeups_paused = $%d", len(args)))
		}
		if body.WarmHibernateEnabled != nil {
			args = append(args, *body.WarmHibernateEnabled)
			sets = append(sets, fmt.Sprintf("warm_hibernate_enabled = $%d", len(args)))
		}
		if body.WarmHibernateIdleMinutes != nil {
			args = append(args, *body.WarmHibernateIdleMinutes)
			sets = append(sets, fmt.Sprintf("warm_hibernate_idle_minutes = $%d", len(args)))
		}
		if body.WarmHibernateContextMin != nil {
			args = append(args, *body.WarmHibernateContextMin)
			sets = append(sets, fmt.Sprintf("warm_hibernate_context_min = $%d", len(args)))
		}
		if body.WarmHibernateFallbackRequests != nil {
			args = append(args, *body.WarmHibernateFallbackRequests)
			sets = append(sets, fmt.Sprintf("warm_hibernate_fallback_requests = $%d", len(args)))
		}
		if body.WarmHibernateFallbackTokens != nil {
			args = append(args, *body.WarmHibernateFallbackTokens)
			sets = append(sets, fmt.Sprintf("warm_hibernate_fallback_tokens = $%d", len(args)))
		}
		args = append(args, actor.UserID)
		query := fmt.Sprintf("UPDATE users SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args))

		if body.WakeupsPaused == nil {
			if _, err := rt.deps.DB.Exec(r.Context(), query, args...); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("update auto-handoff settings: %w", err))
				return
			}
		} else {
			if err := rt.updateSettingsWithWakeupPauseTransition(r.Context(), actor.UserID, *body.WakeupsPaused, query, args); err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
		}
	}
	payload, err := rt.buildAutoHandoffPayload(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, payload)
}

// updateSettingsWithWakeupPauseTransition atomically updates the owner's settings
// and, when wakeups_paused transitions from true to false, reschedules or stops
// overdue active wake-ups in the same transaction so leaving pause causes no burst.
func (rt *Router) updateSettingsWithWakeupPauseTransition(
	ctx context.Context,
	userID int64,
	nextPaused bool,
	updateQuery string,
	updateArgs []any,
) error {
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin wakeups pause update tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var wasPaused bool
	if err := tx.QueryRow(ctx, `SELECT wakeups_paused FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&wasPaused); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("lock user wakeups_paused %d: %w", userID, err)
	}

	if _, err := tx.Exec(ctx, updateQuery, updateArgs...); err != nil {
		return fmt.Errorf("update auto-handoff settings: %w", err)
	}

	if wasPaused && !nextPaused {
		now := rt.deps.Clock.Now().UTC()
		rows, err := tx.Query(ctx, `
			SELECT w.id, w.first_fire_at, w.interval_seconds, COALESCE(w.days, ''), w.ends_at, w.next_fire_at
			FROM wakeups w
			JOIN threads t ON t.id = w.thread_id
			JOIN agents a ON a.id = w.set_by_agent
			JOIN machines m ON m.id = a.machine_id
			WHERE m.owner_user_id = $1
			  AND w.state = 'active'
			  AND t.state = 'open'
			  AND w.next_fire_at IS NOT NULL
			  AND w.next_fire_at <= $2
			ORDER BY w.next_fire_at ASC, w.id ASC
			FOR UPDATE OF w
		`, userID, now)
		if err != nil {
			return fmt.Errorf("list overdue wakeups on pause exit: %w", err)
		}
		var overdue []domain.PausedWakeup
		for rows.Next() {
			var item domain.PausedWakeup
			if err := rows.Scan(
				&item.ID,
				&item.FirstFireAt,
				&item.IntervalSeconds,
				&item.Days,
				&item.EndsAt,
				&item.NextFireAt,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan overdue wakeup on pause exit: %w", err)
			}
			overdue = append(overdue, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate overdue wakeups on pause exit: %w", err)
		}
		rows.Close()

		actions := domain.PlanWakeupsResume(overdue, now, rt.deps.Location)
		for _, act := range actions {
			switch act.Kind {
			case domain.WakeupResumeReschedule:
				if _, err := tx.Exec(ctx, `
					UPDATE wakeups
					SET next_fire_at = $1
					WHERE id = $2 AND state = 'active'
				`, *act.NextFireAt, act.ID); err != nil {
					return fmt.Errorf("reschedule wakeup %d on pause exit: %w", act.ID, err)
				}
			case domain.WakeupResumeStop:
				if _, err := tx.Exec(ctx, `
					UPDATE wakeups
					SET state = $1,
					    end_reason = $2,
					    next_fire_at = NULL,
					    finished_at = $3
					WHERE id = $4 AND state = 'active'
				`, domain.WakeupStateStopped, act.EndReason, now, act.ID); err != nil {
					return fmt.Errorf("stop wakeup %d on pause exit: %w", act.ID, err)
				}
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit wakeups pause update tx: %w", err)
	}
	return nil
}

func (rt *Router) handleSetSessionAutoHandoff(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Excluded *bool `json:"excluded"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.Excluded == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"excluded must be a boolean.",
			"Send {\"excluded\": true} or {\"excluded\": false}.",
			apiv3.FieldProblem{Name: "excluded", Problem: "required boolean"},
		))
		return
	}
	if rt.deps.DB != nil {
		tag, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE sessions s
			SET auto_successor_excluded = $1
			FROM agents a
			JOIN machines m ON m.id = a.machine_id
			WHERE s.id = $2
			  AND s.agent_id = a.id
			  AND m.owner_user_id = $3
		`, *body.Excluded, sessionID, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update session auto-handoff: %w", err))
			return
		}
		if tag.RowsAffected() == 0 {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(
				apiv3.CodeUnknownSession,
				"Session was not found.",
				"Verify the session identifier.",
			))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id": sessionID,
		"excluded":   *body.Excluded,
	})
}

func (rt *Router) handleAdminListEnrollments(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"Enrollment administration is restricted to the platform administrator.",
			"Authenticate as a platform administrator and retry.",
		))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	stateFilter := strings.TrimSpace(r.URL.Query().Get("state"))
	if stateFilter == "" {
		stateFilter = "pending"
	}
	limit := queryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, owner_user_id, user_code, machine_name, COALESCE(account, ''),
			       kind, state, requested_at, expires_at, COALESCE(requested_ip, ''),
			       polls_count, decided_at, COALESCE(decided_by, ''), COALESCE(decision_note, '')
			FROM enrollments
			WHERE ($1 = 'all' OR state = $1) AND expires_at > $3
			ORDER BY requested_at DESC, id DESC
			LIMIT $2
		`, stateFilter, limit, now)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var e domain.Enrollment
				if rows.Scan(
					&e.ID, &e.OwnerUserID, &e.UserCode, &e.MachineName, &e.Account,
					&e.Kind, &e.State, &e.RequestedAt, &e.ExpiresAt, &e.RequestedIP,
					&e.PollsCount, &e.DecidedAt, &e.DecidedBy, &e.DecisionNote,
				) == nil {
					items = append(items, enrollmentToJSON(e, now))
				}
			}
		}
	} else if rt.deps.UI != nil {
		if data, err := rt.deps.UI.GetForYou(r.Context(), actor); err == nil {
			for _, e := range data.PendingEnrollments {
				if e.ExpiresAt.After(now) && (stateFilter == "all" || e.State == stateFilter) {
					items = append(items, enrollmentToJSON(e, now))
				}
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) handleUIListDocuments(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"documents": items,
			"items":     items,
			"count":     0,
			"total":     0,
			"has_more":  false,
		})
		return
	}

	q := r.URL.Query()
	limit := queryInt(r, "limit", 50)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := 0
	if rawAfter := strings.TrimSpace(q.Get("after")); rawAfter != "" {
		if v, err := strconv.Atoi(rawAfter); err == nil && v >= 0 {
			offset = v
		}
	}
	var threadFilter *int64
	if rawTID := strings.TrimSpace(q.Get("thread_id")); rawTID != "" {
		tid, err := parsePositiveID(rawTID, "thread_id")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		threadFilter = &tid
	}
	includeArchived := queryBool(r, "archived")

	clauses := []string{
		userSeesThreadSQL("t", "$1"),
	}
	args := []any{actor.UserID}
	if !includeArchived {
		clauses = append(clauses, `d.archived_at IS NULL`)
	}
	if threadFilter != nil {
		args = append(args, *threadFilter)
		clauses = append(clauses, fmt.Sprintf("d.thread_id = $%d", len(args)))
	}
	whereSQL := strings.Join(clauses, " AND ")

	var total int64
	if err := rt.deps.DB.QueryRow(r.Context(), `
		SELECT COUNT(*)
		FROM documents d
		JOIN threads t ON t.id = d.thread_id
		WHERE `+whereSQL, args...).Scan(&total); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("count ui documents: %w", err))
		return
	}

	args = append(args, limit, offset)
	rows, err := rt.deps.DB.Query(r.Context(), fmt.Sprintf(`
		SELECT d.id, d.thread_id, t.subject, d.deck_id, d.title,
		       COALESCE(a.name || '@' || m.name, ''), a.name, m.name, a.agent_type,
		       COALESCE(a.user_id, m.owner_user_id, 0),
		       d.created_at, d.archived_at, d.archived_by
		FROM documents d
		JOIN threads t ON t.id = d.thread_id
		JOIN agents a ON a.id = d.created_by
		JOIN machines m ON m.id = a.machine_id
		WHERE %s
		ORDER BY d.created_at DESC, d.id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, len(args)-1, len(args)), args...)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list ui documents: %w", err))
		return
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id, threadID, ownerUserID      int64
			deckID                         *int64
			subject, title, handle         string
			agentName, machineName, agType string
			createdAt                      time.Time
			archivedAt                     *time.Time
			archivedBy                     *string
		)
		if err := rows.Scan(
			&id, &threadID, &subject, &deckID, &title,
			&handle, &agentName, &machineName, &agType,
			&ownerUserID,
			&createdAt, &archivedAt, &archivedBy,
		); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan ui document: %w", err))
			return
		}
		var handleVal any = handle
		var machineVal any = machineName
		authorMap := map[string]any{
			"handle":     handleVal,
			"name":       agentName,
			"machine":    machineVal,
			"agent_type": agType,
		}
		if isForeignOwner(actor.UserID, ownerUserID) {
			if !isHumanAgentType(agType) {
				authorMap["handle"] = nil
			}
			authorMap["machine"] = nil
			authorMap["external"] = true
			authorMap["externe"] = true
		}
		items = append(items, map[string]any{
			"id":             id,
			"thread_id":      threadID,
			"thread_subject": subject,
			"deck_id":        deckID,
			"title":          title,
			"author":         authorMap,
			"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
			"archived_at":    formatTimePtr(archivedAt),
			"archived_by":    derefStrPtr(archivedBy),
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui documents: %w", err))
		return
	}

	hasMore := int64(offset+len(items)) < total
	var nextCursor any
	if hasMore {
		nextCursor = strconv.Itoa(offset + len(items))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"documents":   items,
		"items":       items,
		"count":       len(items),
		"total":       total,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
	})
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

func (rt *Router) handleUIQuotas(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	accounts := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"now":           now.Format(time.RFC3339Nano),
			"accounts":      accounts,
			"tool_accounts": accounts,
			"items":         accounts,
			"scopes":        []any{},
		})
		return
	}

	accRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT ta.id, ta.provider, ta.label, ta.type, ta.billing_tier, COALESCE(ta.billing_tier_override, ''), ta.billing_tier_override_at,
		       COALESCE(ta.preferred_tool, ''), ta.key, ta.capabilities,
		       COALESCE(tac.state = 'confirmed', FALSE) AS manual_only,
		       COALESCE(tas.state = 'confirmed', FALSE) AS suspended,
		       COALESCE(taap.state, '') AS auto_pick_state
		FROM tool_accounts ta
		LEFT JOIN tool_account_choices tac
		       ON tac.tool_account_id = ta.id AND tac.kind = 'manual_only'
		LEFT JOIN tool_account_choices tas
		       ON tas.tool_account_id = ta.id AND tas.kind = 'suspended'
		LEFT JOIN tool_account_choices taap
		       ON taap.tool_account_id = ta.id AND taap.kind = 'auto_pick'
		WHERE ta.owner_user_id = $1
		ORDER BY ta.provider ASC, ta.label ASC, ta.id ASC
	`, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list tool accounts: %w", err))
		return
	}
	defer accRows.Close()

	accMap := make(map[int64]map[string]any)
	accCaps := make(map[int64]map[string]any)
	order := make([]int64, 0)
	for accRows.Next() {
		var (
			id                                                               int64
			provider, label, typ, billingTier, billingTierOverride, pref, ky string
			billingTierOverrideAt                                            *time.Time
			capsRaw                                                          []byte
			manualOnly, suspended                                            bool
			autoPickState                                                    string
		)
		if err := accRows.Scan(&id, &provider, &label, &typ, &billingTier, &billingTierOverride, &billingTierOverrideAt, &pref, &ky, &capsRaw, &manualOnly, &suspended, &autoPickState); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan tool account: %w", err))
			return
		}
		var caps map[string]any
		if len(capsRaw) > 0 {
			_ = json.Unmarshal(capsRaw, &caps)
		}
		accCaps[id] = caps
		provLabel := providerDisplayLabel(provider)
		if pl, _ := caps["provider_label"].(string); strings.TrimSpace(pl) != "" {
			provLabel = pl
		} else if pl, _ := caps["provider_libelle"].(string); strings.TrimSpace(pl) != "" {
			provLabel = pl
		}
		var planVal any
		if p, _ := caps["plan"].(string); strings.TrimSpace(p) != "" {
			planVal = p
		}
		detectedTier := domain.NormalizeBillingTier(domain.BillingTier(billingTier), typ)
		effectiveTier := domain.EffectiveBillingTier(detectedTier, domain.BillingTier(billingTierOverride))
		autoPick := domain.EffectiveAutoPick(autoPickState, effectiveTier)
		entry := map[string]any{
			"id":                       id,
			"provider":                 provider,
			"provider_label":           provLabel,
			"label":                    label,
			"type":                     typ,
			"billing_tier":             string(effectiveTier),
			"detected_billing_tier":    string(detectedTier),
			"billing_tier_override":    nullableString(billingTierOverride),
			"effective_billing_tier":   string(effectiveTier),
			"billing_tier_override_at": nullableTime(billingTierOverrideAt),
			"preferred_tool":           nullableString(pref),
			"key":            ky,
			"plan":           planVal,
			"manual_only":    manualOnly,
			"suspended":      suspended,
			"auto_pick":      autoPick,
			"machines":       extractAccountMachinesJSON(caps),
			"quotas":         make([]map[string]any, 0),
			"windows":        make([]map[string]any, 0),
		}
		accMap[id] = entry
		order = append(order, id)
	}
	if err := accRows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate tool accounts: %w", err))
		return
	}

	scopesSet := make(map[string]struct{})
	qRows, err := rt.deps.DB.Query(r.Context(), `
		SELECT q.tool_account_id, q.scope, q.window_name, q.utilization,
		       q.resets_at, q.measured_at, q.source, q.reliability, q.machine
		FROM quotas q
		JOIN tool_accounts ta ON ta.id = q.tool_account_id
		WHERE ta.owner_user_id = $1
		ORDER BY q.tool_account_id ASC, q.scope ASC, q.window_name ASC
	`, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("list quotas: %w", err))
		return
	}
	defer qRows.Close()

	type quotaDedupEntry struct {
		measuredAt time.Time
		util       float64
		hasUtil    bool
		payload    map[string]any
	}
	dedupByAcc := make(map[int64]map[string]quotaDedupEntry)
	dedupOrder := make(map[int64][]string)

	for qRows.Next() {
		var (
			accID                          int64
			scope, windowName, source, rel string
			util                           *float64
			resetsAt                       *time.Time
			measuredAt                     time.Time
			machine                        *string
		)
		if err := qRows.Scan(&accID, &scope, &windowName, &util, &resetsAt, &measuredAt, &source, &rel, &machine); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan quota: %w", err))
			return
		}
		normScope := strings.ToLower(strings.TrimSpace(scope))
		if normScope != "" {
			scopesSet[normScope] = struct{}{}
		}
		normWin := normalizeQuotaWindow(windowName)
		normRel := normalizeReliability(rel)
		if _, ok := accMap[accID]; !ok {
			continue
		}
		dedupKey := normScope + "\x00" + normWin
		byKey := dedupByAcc[accID]
		if byKey == nil {
			byKey = make(map[string]quotaDedupEntry)
			dedupByAcc[accID] = byKey
		}
		var uVal float64
		hasUtil := util != nil
		if hasUtil {
			uVal = *util
		}
		candidate := quotaDedupEntry{
			measuredAt: measuredAt.UTC(),
			util:       uVal,
			hasUtil:    hasUtil,
			payload: map[string]any{
				"scope":       normScope,
				"window":      normWin,
				"utilization": util,
				"unit":        quotaUnit(normWin),
				"official":    normRel == "official",
				"resets_at":   formatTimePtr(resetsAt),
				"measured_at": measuredAt.UTC().Format(time.RFC3339Nano),
				"source":      source,
				"reliability": normRel,
				"machine":     derefStrPtr(machine),
			},
		}
		if prev, exists := byKey[dedupKey]; !exists {
			byKey[dedupKey] = candidate
			dedupOrder[accID] = append(dedupOrder[accID], dedupKey)
		} else if candidate.measuredAt.After(prev.measuredAt) ||
			(candidate.measuredAt.Equal(prev.measuredAt) && candidate.hasUtil && (!prev.hasUtil || candidate.util > prev.util)) {
			byKey[dedupKey] = candidate
		}
	}
	if err := qRows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate quotas: %w", err))
		return
	}

	for _, id := range order {
		entry := accMap[id]
		wins := make([]map[string]any, 0, len(dedupOrder[id]))
		var latestMeasured *time.Time
		for _, k := range dedupOrder[id] {
			item := dedupByAcc[id][k]
			wins = append(wins, item.payload)
			if latestMeasured == nil || item.measuredAt.After(*latestMeasured) {
				t := item.measuredAt
				latestMeasured = &t
			}
		}
		entry["quotas"] = wins
		entry["windows"] = wins
		entry["quota_readable"] = buildQuotaReadableJSON(accCaps[id], latestMeasured, now)
		accounts = append(accounts, entry)
	}
	_ = scopesSet
	WriteJSON(w, http.StatusOK, map[string]any{
		"now":           now.Format(time.RFC3339Nano),
		"tool_accounts": accounts,
	})
}

func extractAccountMachinesJSON(caps map[string]any) []map[string]any {
	out := make([]map[string]any, 0)
	if len(caps) == 0 {
		return out
	}
	hosts, _ := caps["postes"].(map[string]any)
	if hosts == nil {
		hosts, _ = caps["machines"].(map[string]any)
	}
	if len(hosts) == 0 {
		return out
	}
	names := make([]string, 0, len(hosts))
	for k := range hosts {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, m := range names {
		p, ok := hosts[m].(map[string]any)
		if !ok {
			continue
		}
		tools := p["tools"]
		if tools == nil {
			tools = p["outils"]
		}
		if tools == nil {
			tools = []any{}
		}
		seenAt := p["seen_at"]
		if seenAt == nil {
			seenAt = p["vu_le"]
		}
		errVal := p["error"]
		if errVal == nil {
			errVal = p["erreur"]
		}
		stateStr, _ := p["state"].(string)
		if stateStr == "" {
			stateStr, _ = p["etat"].(string)
		}
		switch strings.ToLower(strings.TrimSpace(stateStr)) {
		case "confirme", "confirmed":
			stateStr = "confirmed"
		case "exclu", "excluded":
			stateStr = "excluded"
		default:
			stateStr = "detected"
		}
		out = append(out, map[string]any{
			"machine":  m,
			"tools":    tools,
			"seen_at":  seenAt,
			"error":    errVal,
			"state":    stateStr,
			"attached": false,
		})
	}
	return out
}

func buildQuotaReadableJSON(caps map[string]any, latestMeasured *time.Time, now time.Time) map[string]any {
	const quotaCapKey = "agora/account.quota.read"
	var absentReason string
	var present bool
	if len(caps) > 0 {
		if abs, ok := caps["absentes"].(map[string]any); ok {
			absentReason, _ = abs[quotaCapKey].(string)
		}
		if absentReason == "" {
			if abs, ok := caps["missing"].(map[string]any); ok {
				absentReason, _ = abs[quotaCapKey].(string)
			}
		}
		if pres, ok := caps["presentes"].(map[string]any); ok {
			_, present = pres[quotaCapKey]
		}
		if !present {
			if pres, ok := caps["present"].(map[string]any); ok {
				_, present = pres[quotaCapKey]
			}
		}
	}
	if present && absentReason == "" {
		return map[string]any{"state": "yes", "reason": nil}
	}
	if latestMeasured != nil && now.Sub(*latestMeasured) < time.Hour {
		return map[string]any{"state": "yes", "reason": nil}
	}
	if absentReason != "" {
		return map[string]any{"state": "no", "reason": absentReason}
	}
	if latestMeasured != nil {
		return map[string]any{"state": "yes", "reason": nil}
	}
	return map[string]any{"state": "no", "reason": "no machine reads this account"}
}

func (rt *Router) handleUIQuotasHistory(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sinceMin := queryInt(r, "since", 120)
	if sinceMin < 1 {
		sinceMin = 120
	}
	if sinceMin > 7*24*60 {
		sinceMin = 7 * 24 * 60
	}
	now := rt.deps.Clock.Now().UTC()
	since := now.Add(-time.Duration(sinceMin) * time.Minute)
	points := make([]map[string]any, 0)

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT tool_account_id, scope, window_name, utilization, resets_at, measured_at
			FROM (
				SELECT id, tool_account_id, scope, window_name, utilization, resets_at, measured_at
				FROM quota_history
				WHERE owner_user_id = $1 AND measured_at >= $2
				ORDER BY measured_at DESC, id DESC
				LIMIT 20000
			) recent
			ORDER BY measured_at ASC, id ASC
		`, actor.UserID, since)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query quota history: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				accID             int64
				scope, windowName string
				util              *float64
				resetsAt          *time.Time
				measuredAt        time.Time
			)
			if err := rows.Scan(&accID, &scope, &windowName, &util, &resetsAt, &measuredAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan quota history: %w", err))
				return
			}
			points = append(points, map[string]any{
				"account_id":      accID,
				"tool_account_id": accID,
				"scope":           scope,
				"window":          normalizeQuotaWindow(windowName),
				"utilization":     util,
				"resets_at":       formatTimePtr(resetsAt),
				"measured_at":     measuredAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate quota history: %w", err))
			return
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"now":          now.Format(time.RFC3339Nano),
		"since_min":    sinceMin,
		"measurements": points,
	})
}

func (rt *Router) handleActivityHistory(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(apiv3.CodeMissingToken, "Authentication is required.", "Provide valid credentials."))
		return
	}
	sinceMin := queryInt(r, "since", 60)
	if sinceMin < 1 {
		sinceMin = 60
	}
	if sinceMin > 7*24*60 {
		sinceMin = 7 * 24 * 60
	}
	stepMin := queryInt(r, "step", 5)
	if stepMin < 1 {
		stepMin = 1
	}
	if stepMin > 1440 {
		stepMin = 1440
	}
	now := rt.deps.Clock.Now().UTC()
	since := now.Add(-time.Duration(sinceMin) * time.Minute)
	buckets := make([]map[string]any, 0)

	if rt.deps.DB != nil && actor.UserID > 0 {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT am.session_id, am.minute, am.working_seconds,
			       am.input_tokens, am.output_tokens, am.cache_read_tokens,
			       am.cache_write_tokens, am.requests
			FROM activity_minutes am
			JOIN sessions s ON s.id = am.session_id
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE m.owner_user_id = $1 AND am.minute >= $2
			ORDER BY am.minute ASC
		`, actor.UserID, since)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query activity history: %w", err))
			return
		}
		defer rows.Close()

		type bucketAgg struct {
			at         time.Time
			working    int64
			input      int64
			output     int64
			cacheRead  int64
			cacheWrite int64
			requests   int64
		}
		stepDur := time.Duration(stepMin) * time.Minute
		byBucket := make(map[int64]*bucketAgg)
		keys := make([]int64, 0)

		for rows.Next() {
			var (
				sessID                                     int64
				minute                                     time.Time
				working, reqs                              int64
				inTok, outTok, cacheReadTok, cacheWriteTok int64
			)
			if err := rows.Scan(&sessID, &minute, &working, &inTok, &outTok, &cacheReadTok, &cacheWriteTok, &reqs); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan activity minute: %w", err))
				return
			}
			bt := minute.UTC().Truncate(stepDur)
			k := bt.Unix()
			agg, ok := byBucket[k]
			if !ok {
				agg = &bucketAgg{at: bt}
				byBucket[k] = agg
				keys = append(keys, k)
			}
			agg.working += working
			agg.input += inTok
			agg.output += outTok
			agg.cacheRead += cacheReadTok
			agg.cacheWrite += cacheWriteTok
			agg.requests += reqs
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate activity minutes: %w", err))
			return
		}
		for _, k := range keys {
			agg := byBucket[k]
			buckets = append(buckets, map[string]any{
				"at":                 agg.at.Format(time.RFC3339Nano),
				"working_seconds":    agg.working,
				"input_tokens":       agg.input,
				"output_tokens":      agg.output,
				"cache_read_tokens":  agg.cacheRead,
				"cache_write_tokens": agg.cacheWrite,
				"tokens":             agg.input + agg.output + agg.cacheRead + agg.cacheWrite,
				"requests":           agg.requests,
			})
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"now":       now.Format(time.RFC3339Nano),
		"since_min": sinceMin,
		"step_min":  stepMin,
		"buckets":   buckets,
		"items":     buckets,
	})
}

func (rt *Router) handleAdminListPresets(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, title, content, place, created_at, updated_at
			FROM presets
			WHERE owner_user_id = $1
			ORDER BY lower(title) ASC, id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list presets: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                   int64
				title, content, pl   string
				createdAt, updatedAt time.Time
			)
			if err := rows.Scan(&id, &title, &content, &pl, &createdAt, &updatedAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan preset: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":         id,
				"title":      title,
				"content":    content,
				"place":      pl,
				"created_at": createdAt.UTC().Format(time.RFC3339Nano),
				"updated_at": updatedAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate presets: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"has_more":    false,
		"next_cursor": nil,
	})
}

func (rt *Router) handleAdminCreatePreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Place   string `json:"place"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" || len(title) > 100 || strings.ContainsAny(title, "\r\n") {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset title must be a single line between 1 and 100 characters.",
			"Provide a valid preset title.",
			apiv3.FieldProblem{Name: "title", Problem: "must be 1..100 single-line characters"},
		))
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset content cannot be empty.",
			"Provide non-empty preset content.",
			apiv3.FieldProblem{Name: "content", Problem: "required"},
		))
		return
	}
	place := strings.TrimSpace(strings.ToLower(body.Place))
	if place == "" {
		place = "thread"
	}
	if place != "thread" && place != "for_you" && place != "both" {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Preset place must be 'thread', 'for_you', or 'both'.",
			"Specify a valid place.",
			apiv3.FieldProblem{Name: "place", Problem: "must be thread, for_you, or both"},
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	var id int64
	var createdAt, updatedAt time.Time
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO presets (owner_user_id, title, content, place, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, created_at, updated_at
	`, actor.UserID, title, content, place, now).Scan(&id, &createdAt, &updatedAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("create preset: %w", err))
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         id,
		"title":      title,
		"content":    content,
		"place":      place,
		"created_at": createdAt.UTC().Format(time.RFC3339Nano),
		"updated_at": updatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleAdminPatchPreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	presetID, err := parsePositiveID(r.PathValue("preset_id"), "preset_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Title   *string `json:"title"`
		Content *string `json:"content"`
		Place   *string `json:"place"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}

	var (
		title, content, place string
		createdAt, updatedAt  time.Time
	)
	err = rt.deps.DB.QueryRow(r.Context(), `
		SELECT title, content, place, created_at, updated_at
		FROM presets
		WHERE id = $1 AND owner_user_id = $2
	`, presetID, actor.UserID).Scan(&title, &content, &place, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Preset not found.", "Verify the preset ID."))
			return
		}
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("load preset %d: %w", presetID, err))
		return
	}

	changed := false
	if body.Title != nil {
		t := strings.TrimSpace(*body.Title)
		if t == "" || len(t) > 100 || strings.ContainsAny(t, "\r\n") {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid preset title.", "Title must be 1..100 single-line characters."))
			return
		}
		title = t
		changed = true
	}
	if body.Content != nil {
		c := strings.TrimSpace(*body.Content)
		if c == "" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Preset content cannot be empty.", "Provide non-empty content."))
			return
		}
		content = c
		changed = true
	}
	if body.Place != nil {
		p := strings.TrimSpace(strings.ToLower(*body.Place))
		if p != "thread" && p != "for_you" && p != "both" {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid preset place.", "Use 'thread', 'for_you', or 'both'."))
			return
		}
		place = p
		changed = true
	}
	if changed {
		updatedAt = rt.deps.Clock.Now().UTC()
		if _, err := rt.deps.DB.Exec(r.Context(), `
			UPDATE presets SET title = $1, content = $2, place = $3, updated_at = $4
			WHERE id = $5 AND owner_user_id = $6
		`, title, content, place, updatedAt, presetID, actor.UserID); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("update preset %d: %w", presetID, err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         presetID,
		"title":      title,
		"content":    content,
		"place":      place,
		"created_at": createdAt.UTC().Format(time.RFC3339Nano),
		"updated_at": updatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleAdminDeletePreset(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	presetID, err := parsePositiveID(r.PathValue("preset_id"), "preset_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `DELETE FROM presets WHERE id = $1 AND owner_user_id = $2`, presetID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete preset %d: %w", presetID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Preset not found.", "Verify the preset ID."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": presetID,
		"removed": presetID,
		"ok":      true,
	})
}

func (rt *Router) handleUIUsage(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	win := strings.TrimSpace(r.URL.Query().Get("window"))
	if win != "24h" && win != "7d" {
		win = "24h"
	}
	dur := 24 * time.Hour
	if win == "7d" {
		dur = 7 * 24 * time.Hour
	}
	since := rt.deps.Clock.Now().UTC().Add(-dur)

	totals := map[string]any{
		"sessions":    int64(0),
		"open":        int64(0),
		"tokens":      int64(0),
		"input":       int64(0),
		"output":      int64(0),
		"cache_read":  int64(0),
		"cache_write": int64(0),
		"requests":    int64(0),
		"engines":     map[string]int64{},
	}
	sessionsList := make([]map[string]any, 0)
	reposList := make([]map[string]any, 0)
	modelsList := make([]map[string]any, 0)

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT s.id, s.code, a.name || '@' || m.name, a.agent_type, a.repo,
			       s.role, s.model, s.ended_at IS NULL AS is_open,
			       COALESCE(SUM(am.input_tokens), 0),
			       COALESCE(SUM(am.output_tokens), 0),
			       COALESCE(SUM(am.cache_read_tokens), 0),
			       COALESCE(SUM(am.cache_write_tokens), 0),
			       COALESCE(SUM(am.requests), 0)
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			LEFT JOIN activity_minutes am ON am.session_id = s.id AND am.minute >= $2
			WHERE m.owner_user_id = $1
			  AND (s.ended_at IS NULL OR s.last_seen_at >= $2)
			GROUP BY s.id, a.id, m.id
			ORDER BY (s.ended_at IS NULL) DESC,
			         COALESCE(SUM(am.input_tokens + am.output_tokens + am.cache_read_tokens + am.cache_write_tokens), 0) DESC,
			         s.id DESC
			LIMIT 200
		`, actor.UserID, since)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query ui usage: %w", err))
			return
		}
		defer rows.Close()

		engines := map[string]int64{}
		byRepo := map[string]int64{}
		byModel := map[string]int64{}
		var totalSess, openSess, sumIn, sumOut, sumCR, sumCW, sumReq int64

		for rows.Next() {
			var (
				id                               int64
				code, handle, agentType, repo    string
				role, model                      *string
				isOpen                           bool
				inTok, outTok, crTok, cwTok, req int64
			)
			if err := rows.Scan(&id, &code, &handle, &agentType, &repo, &role, &model, &isOpen, &inTok, &outTok, &crTok, &cwTok, &req); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan usage row: %w", err))
				return
			}
			tok := inTok + outTok + crTok + cwTok
			totalSess++
			if isOpen {
				openSess++
			}
			sumIn += inTok
			sumOut += outTok
			sumCR += crTok
			sumCW += cwTok
			sumReq += req
			engines[agentType] += tok
			if repo != "" {
				byRepo[repo] += tok
			}
			mName := derefStrPtr(model)
			if mName != "" {
				byModel[mName] += tok
			}
			sessionsList = append(sessionsList, map[string]any{
				"session_id":  id,
				"code":        code,
				"handle":      handle,
				"engine":      agentType,
				"repository":  repo,
				"role":        derefStrPtr(role),
				"model":       mName,
				"open":        isOpen,
				"tokens":      tok,
				"input":       inTok,
				"output":      outTok,
				"cache_read":  crTok,
				"cache_write": cwTok,
				"requests":    req,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate usage rows: %w", err))
			return
		}

		totals["sessions"] = totalSess
		totals["open"] = openSess
		totals["tokens"] = sumIn + sumOut + sumCR + sumCW
		totals["input"] = sumIn
		totals["output"] = sumOut
		totals["cache_read"] = sumCR
		totals["cache_write"] = sumCW
		totals["requests"] = sumReq
		totals["engines"] = engines

		for rName, tok := range byRepo {
			reposList = append(reposList, map[string]any{"name": rName, "tokens": tok})
		}
		for mName, tok := range byModel {
			modelsList = append(modelsList, map[string]any{"name": mName, "tokens": tok})
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"window":       win,
		"totals":       totals,
		"repositories": reposList,
		"threads":      []any{},
		"models":       modelsList,
		"launchers":    []any{},
		"sessions":     sessionsList,
	})
}

func (rt *Router) handleUIRecent(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	payload := rt.buildUIRecentJSON(r.Context(), actor, r)
	rt.filterRecentByContext(r.Context(), actor.UserID, payload, contextMode)
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleUIRecentLegacyUnused(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	messages := make([]map[string]any, 0)
	deliveries := make([]map[string]any, 0)
	rev := "0"

	if rt.deps.DB != nil {
		q := r.URL.Query()
		var afterID int64
		if raw := strings.TrimSpace(q.Get("after")); raw != "" {
			if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
				afterID = v
			}
		}
		sinceS := queryInt(r, "since_s", 0)
		var sinceTime *time.Time
		if sinceS > 0 && afterID == 0 {
			if sinceS > 60 {
				sinceS = 60
			}
			t := now.Add(-time.Duration(sinceS) * time.Second)
			sinceTime = &t
		}

		var msgQuery string
		var msgArgs []any
		recentBase := `
				SELECT msg.id, msg.thread_id, msg.kind,
				       COALESCE(a.name, ''),
				       COALESCE(CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, ''),
				       COALESCE(s.code, ''),
				       COALESCE(
				         (a.id IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) <> $1)
				         OR a.agent_type IN ('invite', 'guest'),
				         false
				       ),
				       msg.created_at
				FROM messages msg
				JOIN threads t ON t.id = msg.thread_id
				LEFT JOIN agents a ON a.id = msg.author_agent
				LEFT JOIN machines m ON m.id = a.machine_id
				LEFT JOIN sessions s ON s.id = msg.author_session
				WHERE msg.deleted_at IS NULL
				  AND ` + userSeesThreadSQL("t", "$1") + `
		`
		if sinceTime != nil {
			msgQuery = recentBase + `
				  AND msg.created_at >= $2
				ORDER BY msg.id ASC
				LIMIT 200
			`
			msgArgs = []any{actor.UserID, *sinceTime}
		} else {
			msgQuery = recentBase + `
				  AND msg.id > $2
				ORDER BY msg.id ASC
				LIMIT 200
			`
			msgArgs = []any{actor.UserID, afterID}
		}

		rows, err := rt.deps.DB.Query(r.Context(), msgQuery, msgArgs...)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query ui recent messages: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id, tid                  int64
				kind, authorName, author string
				sessCode                 string
				external                 bool
				createdAt                time.Time
			)
			if err := rows.Scan(&id, &tid, &kind, &authorName, &author, &sessCode, &external, &createdAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan ui recent message: %w", err))
				return
			}
			var handleVal any = author
			var sessCodeVal any = sessCode
			if external {
				author = authorName
				handleVal = nil
				sessCodeVal = nil
			}
			messages = append(messages, map[string]any{
				"id":           id,
				"thread_id":    tid,
				"kind":         kind,
				"author":       author,
				"handle":       handleVal,
				"session_code": sessCodeVal,
				"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
				"at":           createdAt.UTC().Format(time.RFC3339Nano),
				"external":     external,
			})
			rev = strconv.FormatInt(id, 10)
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui recent messages: %w", err))
			return
		}

		var delSince *time.Time
		if raw := strings.TrimSpace(q.Get("delivered_after")); raw != "" {
			ts, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"delivered_after must be a valid RFC3339 timestamp.",
					"Pass the delivered_at timestamp from the previous response.",
					apiv3.FieldProblem{Name: "delivered_after", Problem: "invalid RFC3339 timestamp"},
				))
				return
			}
			delSince = &ts
		} else if sinceTime != nil {
			delSince = sinceTime
		}

		if delSince != nil {
			dRows, err := rt.deps.DB.Query(r.Context(), `
				SELECT s.code, tr.thread_id, tr.received_upto, tr.received_at
				FROM thread_receipts tr
				JOIN sessions s ON s.id = tr.session_id
				JOIN agents a ON a.id = s.agent_id
				JOIN machines m ON m.id = a.machine_id
				JOIN threads t ON t.id = tr.thread_id
				WHERE tr.received_at >= $2
				  AND m.owner_user_id = $1
				  AND `+userSeesThreadSQL("t", "$1")+`
				ORDER BY tr.received_at ASC
				LIMIT 200
			`, actor.UserID, *delSince)
			if err == nil {
				defer dRows.Close()
				for dRows.Next() {
					var (
						code       string
						tid, upto  int64
						receivedAt time.Time
					)
					if err := dRows.Scan(&code, &tid, &upto, &receivedAt); err == nil {
						deliveries = append(deliveries, map[string]any{
							"session_code": code,
							"thread_id":    tid,
							"upto":         upto,
							"at":           receivedAt.UTC().Format(time.RFC3339Nano),
						})
					}
				}
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"messages":     messages,
		"deliveries":   deliveries,
		"delivered_at": now.Format(time.RFC3339Nano),
		"activity_rev": rev,
		"server_time":  now.Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUISilentSessions(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	thresholdMin := queryInt(r, "threshold_min", 30)
	if thresholdMin < 5 {
		thresholdMin = 5
	}
	if thresholdMin > 1440 {
		thresholdMin = 1440
	}
	now := rt.deps.Clock.Now().UTC()
	threadsOut := make([]map[string]any, 0)
	totalSessions := 0

	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT t.id, t.subject, s.id, s.code, a.name || '@' || m.name, s.role,
			       s.started_at,
			       MAX(CASE WHEN tp.session_id IS NOT NULL THEN tp.joined_at END) AS joined_at,
			       (SELECT MAX(msg.created_at)
			        FROM messages msg
			        WHERE msg.thread_id = t.id
			          AND msg.author_session = s.id
			          AND msg.kind IN ('message', 'request')
			          AND msg.deleted_at IS NULL) AS last_message_at,
			       (SELECT MAX(msg.created_at)
			        FROM messages msg
			        JOIN agents ha ON ha.id = msg.author_agent
			        WHERE msg.thread_id = t.id
			          AND ha.agent_type IN ('human', 'humain')
			          AND msg.kind IN ('message', 'request')
			          AND msg.deleted_at IS NULL) AS last_human_at,
			       EXISTS (
			           SELECT 1
			           FROM messages msg
			           JOIN request_statuses rs ON rs.message_id = msg.id
			           JOIN agents ha ON ha.id = rs.agent_id AND ha.agent_type IN ('human', 'humain')
			           WHERE msg.thread_id = t.id
			             AND msg.author_session = s.id
			             AND msg.kind = 'request'
			             AND msg.deleted_at IS NULL
			             AND msg.withdrawn_at IS NULL
			             AND rs.done_at IS NULL
			       ) AS waiting_human
			FROM thread_participants tp
			JOIN threads t ON t.id = tp.thread_id
			JOIN agents a ON a.id = tp.agent_id AND a.agent_type NOT IN ('human', 'humain')
			JOIN machines m ON m.id = a.machine_id
			JOIN sessions s ON s.agent_id = a.id
			  AND s.ended_at IS NULL
			  AND (s.id = tp.session_id OR (tp.session_id IS NULL AND EXISTS (
			      SELECT 1 FROM messages m2 WHERE m2.thread_id = t.id AND m2.author_session = s.id
			  )))
			WHERE t.state = 'open'
			  AND t.archived_at IS NULL
			  AND m.owner_user_id = $1
			GROUP BY t.id, t.subject, s.id, s.code, a.name, m.name, s.role, s.started_at
			ORDER BY t.id ASC, s.id ASC
			LIMIT 500
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("query silent sessions: %w", err))
			return
		}
		defer rows.Close()

		type silentCandidate struct {
			threadID      int64
			subject       string
			sessionID     int64
			code          string
			handle        string
			role          *string
			silentMin     int
			lastMessageAt *time.Time
		}

		candidates := make([]silentCandidate, 0)
		sessionIDSet := make(map[int64]struct{})
		for rows.Next() {
			var (
				tid, sid      int64
				subject, code string
				handle        string
				role          *string
				startedAt     time.Time
				joinedAt      *time.Time
				lastMsgAt     *time.Time
				lastHumanAt   *time.Time
				waitingHuman  bool
			)
			if err := rows.Scan(
				&tid, &subject, &sid, &code, &handle, &role,
				&startedAt, &joinedAt, &lastMsgAt, &lastHumanAt, &waitingHuman,
			); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan silent session: %w", err))
				return
			}
			if waitingHuman {
				continue
			}
			ref := startedAt
			if joinedAt != nil && joinedAt.After(ref) {
				ref = *joinedAt
			}
			if lastMsgAt != nil && lastMsgAt.After(ref) {
				ref = *lastMsgAt
			}
			if lastHumanAt != nil && lastHumanAt.After(ref) {
				ref = *lastHumanAt
			}
			silentMin := int(now.Sub(ref).Minutes())
			if silentMin < thresholdMin {
				continue
			}
			candidates = append(candidates, silentCandidate{
				threadID:      tid,
				subject:       subject,
				sessionID:     sid,
				code:          code,
				handle:        handle,
				role:          role,
				silentMin:     silentMin,
				lastMessageAt: lastMsgAt,
			})
			sessionIDSet[sid] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate silent sessions: %w", err))
			return
		}

		sessIDs := make([]int64, 0, len(sessionIDSet))
		for sid := range sessionIDSet {
			sessIDs = append(sessIDs, sid)
		}
		presMap := make(map[int64]ports.SessionPresence)
		if rt.deps.Ephemeral != nil && len(sessIDs) > 0 {
			if loaded, pErr := rt.deps.Ephemeral.GetPresences(r.Context(), sessIDs); pErr == nil && loaded != nil {
				presMap = loaded
			}
		}
		sessSpaces := rt.loadSessionSpaces(r.Context(), actor.UserID, sessIDs)

		type silentThreadGroup struct {
			threadID int64
			subject  string
			sessions []silentCandidate
		}
		byThread := make(map[int64]*silentThreadGroup)
		for _, c := range candidates {
			g, ok := byThread[c.threadID]
			if !ok {
				g = &silentThreadGroup{
					threadID: c.threadID,
					subject:  c.subject,
				}
				byThread[c.threadID] = g
			}
			g.sessions = append(g.sessions, c)
		}

		groups := make([]*silentThreadGroup, 0, len(byThread))
		for _, g := range byThread {
			sort.Slice(g.sessions, func(i, j int) bool {
				if g.sessions[i].silentMin != g.sessions[j].silentMin {
					return g.sessions[i].silentMin > g.sessions[j].silentMin
				}
				return g.sessions[i].sessionID < g.sessions[j].sessionID
			})
			groups = append(groups, g)
		}
		sort.Slice(groups, func(i, j int) bool {
			if groups[i].sessions[0].silentMin != groups[j].sessions[0].silentMin {
				return groups[i].sessions[0].silentMin > groups[j].sessions[0].silentMin
			}
			return groups[i].threadID < groups[j].threadID
		})

		groupThreadIDs := make([]int64, 0, len(groups))
		for _, g := range groups {
			groupThreadIDs = append(groupThreadIDs, g.threadID)
		}
		threadContexts := rt.loadThreadContexts(r.Context(), actor.UserID, groupThreadIDs)

		for _, g := range groups {
			sessItems := make([]map[string]any, 0, len(g.sessions))
			for _, c := range g.sessions {
				var lastMsgStr any
				if c.lastMessageAt != nil {
					lastMsgStr = c.lastMessageAt.UTC().Format(time.RFC3339Nano)
				}
				var presenceVal any
				inTurn := false
				if p, ok := presMap[c.sessionID]; ok {
					if p.Presence != "" {
						presenceVal = p.Presence
					}
					if p.PulseState == "alive_busy" || (p.InTurn != nil && *p.InTurn) {
						inTurn = true
					}
				}
				sessItems = append(sessItems, map[string]any{
					"session_id":      c.sessionID,
					"code":            c.code,
					"handle":          c.handle,
					"address":         c.handle + "#" + c.code,
					"role":            derefStrPtr(c.role),
					"silent_min":      c.silentMin,
					"last_message_at": lastMsgStr,
					"presence":        presenceVal,
					"in_turn":         inTurn,
					"spaces":          nonNilStrings(sessSpaces[c.sessionID].Keys),
					"all_spaces":      sessSpaces[c.sessionID].AllSpaces,
				})
				totalSessions++
			}
			threadsOut = append(threadsOut, map[string]any{
				"thread_id":  g.threadID,
				"subject":    g.subject,
				"spaces":     nonNilStrings(threadContexts[g.threadID].spaces.Keys),
				"all_spaces": threadContexts[g.threadID].spaces.AllSpaces,
				"sessions":   sessItems,
			})
		}
	}

	// The work/personal context filter: the other context's threads and sessions leave.
	threadsOut, totalSessions = filterSilentThreadsByContext(threadsOut, contextMode)
	WriteJSON(w, http.StatusOK, map[string]any{
		"threshold_min": thresholdMin,
		"threads":       threadsOut,
		"sessions":      totalSessions,
	})
}

func (rt *Router) handleUIReconnects(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		if err := rt.ensureReconnectTable(r.Context()); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, machine_id, tool, step, url, user_code, awaiting_code, message, created_at, expires_at
			FROM reconnect_streams
			WHERE owner_user_id = $1
			ORDER BY created_at DESC
			LIMIT 50
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list reconnects: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id, tool, step           string
				machineID                *int64
				urlStr, userCode, msgStr *string
				awaitingCode             bool
				createdAt, expiresAt     time.Time
			)
			if err := rows.Scan(&id, &machineID, &tool, &step, &urlStr, &userCode, &awaitingCode, &msgStr, &createdAt, &expiresAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan reconnect: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":            id,
				"machine_id":    machineID,
				"tool":          tool,
				"step":          step,
				"url":           derefStrPtr(urlStr),
				"user_code":     derefStrPtr(userCode),
				"awaiting_code": awaitingCode,
				"message":       derefStrPtr(msgStr),
				"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
				"expires_at":    expiresAt.UTC().Format(time.RFC3339Nano),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate reconnects: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (rt *Router) handleUIForgeAliases(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, alias_host, canonical_host, created_at, created_by
			FROM forge_aliases
			WHERE owner_user_id = $1
			ORDER BY alias_host ASC, id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list forge aliases: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                            int64
				aliasHost, canonHost, created string
				createdAt                     time.Time
			)
			if err := rows.Scan(&id, &aliasHost, &canonHost, &createdAt, &created); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan forge alias: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":             id,
				"alias_host":     aliasHost,
				"canonical_host": canonHost,
				"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
				"created_by":     created,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate forge aliases: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (rt *Router) handleUICreateForgeAlias(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		AliasHost     string `json:"alias_host"`
		CanonicalHost string `json:"canonical_host"`
		Alias         string `json:"alias"`
		Canonical     string `json:"canonical"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aliasHost := strings.ToLower(strings.TrimSpace(body.AliasHost))
	if aliasHost == "" {
		aliasHost = strings.ToLower(strings.TrimSpace(body.Alias))
	}
	canonHost := strings.ToLower(strings.TrimSpace(body.CanonicalHost))
	if canonHost == "" {
		canonHost = strings.ToLower(strings.TrimSpace(body.Canonical))
	}
	if aliasHost == "" || len(aliasHost) > 255 || canonHost == "" || len(canonHost) > 255 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Both alias_host and canonical_host are required (1..255 characters).",
			"Provide valid hostnames.",
		))
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	createdBy := actor.UserLogin
	if createdBy == "" {
		createdBy = "operator"
	}
	var id int64
	var createdAt time.Time
	err = rt.deps.DB.QueryRow(r.Context(), `
		INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (owner_user_id, alias_host)
		DO UPDATE SET canonical_host = EXCLUDED.canonical_host
		RETURNING id, created_at
	`, actor.UserID, aliasHost, canonHost, createdBy).Scan(&id, &createdAt)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("upsert forge alias: %w", err))
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"id":             id,
		"alias_host":     aliasHost,
		"canonical_host": canonHost,
		"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
		"created_by":     createdBy,
	})
}

func (rt *Router) handleUIDeleteForgeAlias(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	aliasID, err := parsePositiveID(r.PathValue("alias_id"), "alias_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `DELETE FROM forge_aliases WHERE id = $1 AND owner_user_id = $2`, aliasID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("delete forge alias %d: %w", aliasID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Forge alias not found.", "Verify the alias ID."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"id":      aliasID,
		"removed": aliasID,
	})
}

func (rt *Router) handleUIPeople(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgs := make([]map[string]any, 0)
	var mePayload any
	if rt.deps.UI != nil {
		if profile, err := rt.deps.UI.GetMe(r.Context(), actor); err == nil {
			mePayload = map[string]any{
				"login":        profile.User.Login,
				"display_name": profile.User.DisplayName,
				"email":        profile.User.Email,
			}
		}
	}
	if rt.deps.DB != nil {
		now := rt.deps.Clock.Now().UTC()
		var peopleErr error
		orgs, peopleErr = rt.loadPeopleOrganizations(r.Context(), actor.UserID, actor.CanAdmin(), now)
		if peopleErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load people organizations: %w", peopleErr))
			return
		}
		// The Work / Personal filter: teams follow their threads and availabilities.
		if contextMode != domain.SpaceKeyAll {
			filterPeopleByContext(orgs, rt.teamsVisibleUnder(r.Context(), actor.UserID, peopleTeamIDs(orgs), contextMode))
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"me":             mePayload,
		"platform_admin": actor.CanAdmin(),
		"roles":          []string{"owner", "admin", "member", "guest"},
		"organizations":  orgs,
	})
}

// peopleInvitationState names the lifecycle state of an invitation.
func peopleInvitationState(revokedAt, usedAt *time.Time, expiresAt, now time.Time) string {
	switch {
	case revokedAt != nil:
		return "revoked"
	case usedAt != nil:
		return "used"
	case !expiresAt.After(now):
		return "expired"
	default:
		return "pending"
	}
}

// loadPeopleOrganizations builds the People screen: the caller's organizations
// with members, teams, invitations (managers only) and removed accounts, then,
// for a platform admin, the other organizations reduced to their counts (a
// freshly created organization has no member yet, so it appears only here).
func (rt *Router) loadPeopleOrganizations(ctx context.Context, userID int64, platformAdmin bool, now time.Time) ([]map[string]any, error) {
	type myOrg struct {
		id    int64
		name  string
		state string
		role  string
	}
	var mine []myOrg
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT o.id, o.name, o.state, mb.role
		FROM memberships mb
		JOIN organizations o ON o.id = mb.organization_id
		WHERE mb.user_id = $1
		ORDER BY o.name ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o myOrg
		if err := rows.Scan(&o.id, &o.name, &o.state, &o.role); err != nil {
			rows.Close()
			return nil, err
		}
		mine = append(mine, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	orgs := make([]map[string]any, 0, len(mine))
	seen := make(map[int64]struct{}, len(mine))
	for _, o := range mine {
		seen[o.id] = struct{}{}
		manager := o.role == "owner" || o.role == "admin"

		members := make([]map[string]any, 0)
		logins := make(map[string]struct{})
		mRows, err := rt.deps.DB.Query(ctx, `
			SELECT u.id, u.login, u.display_name, u.email, u.state, m.role, m.created_at
			FROM memberships m
			JOIN users u ON u.id = m.user_id
			WHERE m.organization_id = $1
			ORDER BY u.login ASC
		`, o.id)
		if err != nil {
			return nil, err
		}
		for mRows.Next() {
			var (
				uid                         int64
				login, dname, email, st, rl string
				joinedAt                    time.Time
			)
			if err := mRows.Scan(&uid, &login, &dname, &email, &st, &rl, &joinedAt); err != nil {
				mRows.Close()
				return nil, err
			}
			logins[login] = struct{}{}
			members = append(members, map[string]any{
				"login":        login,
				"display_name": dname,
				"email":        email,
				"state":        st,
				"role":         rl,
				"since":        joinedAt.UTC().Format(time.RFC3339Nano),
				"is_me":        uid == userID,
			})
		}
		mRows.Close()
		if err := mRows.Err(); err != nil {
			return nil, err
		}

		teams := make([]map[string]any, 0)
		teamIdx := make(map[int64]int)
		teamIDs := make([]int64, 0)
		tRows, err := rt.deps.DB.Query(ctx, `
			SELECT t.id, t.name, t.is_default, t.created_at,
			       (SELECT COUNT(*) FROM threads th WHERE th.team_id = t.id) AS thread_count
			FROM teams t
			WHERE t.organization_id = $1
			ORDER BY t.is_default DESC, t.name ASC
		`, o.id)
		if err != nil {
			return nil, err
		}
		for tRows.Next() {
			var (
				tid         int64
				tname       string
				isDef       bool
				createdAt   time.Time
				threadCount int64
			)
			if err := tRows.Scan(&tid, &tname, &isDef, &createdAt, &threadCount); err != nil {
				tRows.Close()
				return nil, err
			}
			isDefInt := 0
			if isDef {
				isDefInt = 1
			}
			teamIdx[tid] = len(teams)
			teamIDs = append(teamIDs, tid)
			teams = append(teams, map[string]any{
				"id":           tid,
				"name":         tname,
				"is_default":   isDefInt,
				"thread_count": threadCount,
				"context_tags": []string{},
				"members":      make([]string, 0),
				"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
			})
		}
		tRows.Close()
		if err := tRows.Err(); err != nil {
			return nil, err
		}
		teamTags, err := rt.loadTeamContextTagsByIDs(ctx, teamIDs)
		if err != nil {
			return nil, err
		}
		for tid, idx := range teamIdx {
			teams[idx]["context_tags"] = nonNilContextTags(teamTags[tid])
		}
		tmRows, err := rt.deps.DB.Query(ctx, `
			SELECT tm.team_id, u.login
			FROM team_members tm
			JOIN users u ON u.id = tm.user_id
			JOIN teams t ON t.id = tm.team_id
			WHERE t.organization_id = $1
			ORDER BY u.login ASC
		`, o.id)
		if err != nil {
			return nil, err
		}
		for tmRows.Next() {
			var tid int64
			var lg string
			if err := tmRows.Scan(&tid, &lg); err != nil {
				tmRows.Close()
				return nil, err
			}
			if i, ok := teamIdx[tid]; ok {
				teams[i]["members"] = append(teams[i]["members"].([]string), lg)
			}
		}
		tmRows.Close()
		if err := tmRows.Err(); err != nil {
			return nil, err
		}

		invitations := make([]map[string]any, 0)
		former := make([]map[string]any, 0)
		suspended := make([]map[string]any, 0)
		if manager {
			iRows, err := rt.deps.DB.Query(ctx, `
				SELECT i.id, i.team_id, t.name, i.role, i.label, i.email, i.created_at, i.expires_at,
				       i.used_at, i.revoked_at, cu.login, uu.login
				FROM invitations i
				JOIN users cu ON cu.id = i.created_by_user_id
				LEFT JOIN users uu ON uu.id = i.used_by_user_id
				LEFT JOIN teams t ON t.id = i.team_id
				WHERE i.organization_id = $1
				ORDER BY i.created_at DESC, i.id DESC
			`, o.id)
			if err != nil {
				return nil, err
			}
			for iRows.Next() {
				var (
					iid                  int64
					tid                  *int64
					teamName             *string
					role                 string
					label, email         *string
					createdAt, expiresAt time.Time
					usedAt, revokedAt    *time.Time
					createdBy, usedBy    string
					usedByPtr            *string
				)
				if err := iRows.Scan(&iid, &tid, &teamName, &role, &label, &email, &createdAt, &expiresAt,
					&usedAt, &revokedAt, &createdBy, &usedByPtr); err != nil {
					iRows.Close()
					return nil, err
				}
				if usedByPtr != nil {
					usedBy = *usedByPtr
				}
				// Anonymize whoever is no longer a member: the platform admin who
				// invited a first owner does not appear by login.
				var createdByOut, usedByOut any
				if _, ok := logins[createdBy]; ok {
					createdByOut = createdBy
				}
				if _, ok := logins[usedBy]; ok && usedBy != "" {
					usedByOut = usedBy
				}
				invitations = append(invitations, map[string]any{
					"id":         iid,
					"team_id":    tid,
					"team":       derefStrPtr(teamName),
					"role":       role,
					"label":      derefStrPtr(label),
					"email":      derefStrPtr(email),
					"created_at": createdAt.UTC().Format(time.RFC3339Nano),
					"expires_at": expiresAt.UTC().Format(time.RFC3339Nano),
					"used_at":    formatTimePtr(usedAt),
					"revoked_at": formatTimePtr(revokedAt),
					"state":      peopleInvitationState(revokedAt, usedAt, expiresAt, now),
					"created_by": createdByOut,
					"used_by":    usedByOut,
				})
			}
			iRows.Close()
			if err := iRows.Err(); err != nil {
				return nil, err
			}

			// Accounts that arrived through an invitation of this organization
			// and are no longer members. "elsewhere": another organization still
			// counts them, so this one cannot act on the account.
			fRows, err := rt.deps.DB.Query(ctx, `
				SELECT u.login, u.display_name, u.email, u.state,
				       (SELECT COUNT(*) FROM memberships WHERE user_id = u.id) AS elsewhere
				FROM users u
				WHERE u.platform_admin = FALSE
				  AND u.id IN (SELECT used_by_user_id FROM invitations
				               WHERE organization_id = $1 AND used_by_user_id IS NOT NULL)
				  AND u.id NOT IN (SELECT user_id FROM memberships WHERE organization_id = $1)
				ORDER BY u.login ASC
			`, o.id)
			if err != nil {
				return nil, err
			}
			for fRows.Next() {
				var login, dname, email, st string
				var others int64
				if err := fRows.Scan(&login, &dname, &email, &st, &others); err != nil {
					fRows.Close()
					return nil, err
				}
				item := map[string]any{
					"login":        login,
					"display_name": dname,
					"email":        email,
					"state":        st,
					"elsewhere":    others > 0,
				}
				former = append(former, item)
				if st == "suspended" {
					suspended = append(suspended, item)
				}
			}
			fRows.Close()
			if err := fRows.Err(); err != nil {
				return nil, err
			}
		}

		orgs = append(orgs, map[string]any{
			"id":          o.id,
			"name":        o.name,
			"state":       o.state,
			"my_role":     o.role,
			"can_manage":  manager,
			"members":     members,
			"teams":       teams,
			"invitations": invitations,
			"former":      former,
			"suspended":   suspended,
		})
	}

	if platformAdmin {
		oRows, err := rt.deps.DB.Query(ctx, `
			SELECT o.id, o.name, o.state,
			       (SELECT COUNT(*) FROM memberships mb WHERE mb.organization_id = o.id),
			       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = o.id)
			FROM organizations o
			ORDER BY o.name ASC
		`)
		if err != nil {
			return nil, err
		}
		for oRows.Next() {
			var (
				id                     int64
				name, state            string
				memberCount, teamCount int64
			)
			if err := oRows.Scan(&id, &name, &state, &memberCount, &teamCount); err != nil {
				oRows.Close()
				return nil, err
			}
			if _, ok := seen[id]; ok {
				continue
			}
			orgs = append(orgs, map[string]any{
				"id":           id,
				"name":         name,
				"state":        state,
				"my_role":      nil,
				"can_manage":   false,
				"member_count": memberCount,
				"team_count":   teamCount,
			})
		}
		oRows.Close()
		if err := oRows.Err(); err != nil {
			return nil, err
		}
	}
	return orgs, nil
}

func (rt *Router) handleUILogins(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit := queryInt(r, "limit", 100)
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		var rows pgx.Rows
		if actor.CanAdmin() {
			rows, err = rt.deps.DB.Query(r.Context(), `
				SELECT l.id, l.at, l.ok, COALESCE(u.login, ''), COALESCE(u.display_name, ''), l.ip, l.origin, l.browser, l.new_ip, l.method, l.seen_at
				FROM ui_logins l
				LEFT JOIN users u ON u.id = l.user_id
				ORDER BY l.at DESC, l.id DESC
				LIMIT $1
			`, limit)
		} else {
			rows, err = rt.deps.DB.Query(r.Context(), `
				SELECT l.id, l.at, l.ok, COALESCE(u.login, ''), COALESCE(u.display_name, ''), l.ip, l.origin, l.browser, l.new_ip, l.method, l.seen_at
				FROM ui_logins l
				LEFT JOIN users u ON u.id = l.user_id
				WHERE l.user_id = $1
				ORDER BY l.at DESC, l.id DESC
				LIMIT $2
			`, actor.UserID, limit)
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list ui logins: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                                              int64
				at                                              time.Time
				ok, newIP                                       bool
				login, displayName, ip, origin, browser, method string
				seenAt                                          *time.Time
			)
			if err := rows.Scan(&id, &at, &ok, &login, &displayName, &ip, &origin, &browser, &newIP, &method, &seenAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan ui login: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":           id,
				"at":           at.UTC().Format(time.RFC3339Nano),
				"ok":           ok,
				"login":        emptyToNil(login),
				"display_name": emptyToNil(displayName),
				"ip":           ip,
				"origin":       origin,
				"browser":      browser,
				"new_ip":       newIP,
				"method":       method,
				"seen_at":      formatTimePtr(seenAt),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui logins: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"all":   actor.CanAdmin(),
	})
}

func (rt *Router) handleUILoginSeen(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	loginID, err := parsePositiveID(r.PathValue("login_id"), "login_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE ui_logins SET seen_at = $1
		WHERE id = $2 AND user_id = $3
	`, rt.deps.Clock.Now().UTC(), loginID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark login seen %d: %w", loginID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Login record not found.", "Verify the login ID."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": loginID})
}

func (rt *Router) handleUIAuthFactors(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT id, kind, label, data, created_at, last_used_at
			FROM auth_factors
			WHERE user_id = $1
			ORDER BY (kind = 'code') DESC, created_at ASC, id ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list auth factors: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id         int64
				kind       string
				label      *string
				rawData    []byte
				createdAt  time.Time
				lastUsedAt *time.Time
			)
			if err := rows.Scan(&id, &kind, &label, &rawData, &createdAt, &lastUsedAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan auth factor: %w", err))
				return
			}
			synced := false
			if kind == "passkey" && len(rawData) > 0 {
				var parsed map[string]any
				if json.Unmarshal(rawData, &parsed) == nil {
					if v, ok := parsed["backed_up"].(bool); ok {
						synced = v
					}
				}
			}
			item := map[string]any{
				"id":           id,
				"kind":         kind,
				"created_at":   createdAt.UTC().Format(time.RFC3339Nano),
				"last_used_at": formatTimePtr(lastUsedAt),
			}
			if kind == "passkey" {
				item["label"] = derefStrPtr(label)
				item["synced"] = synced
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate auth factors: %w", err))
			return
		}
	} else {
		items = append(items, map[string]any{
			"kind": "code",
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	passkeysAvail := rt.passkeysAvailable(r)
	domainVal := rt.effectivePasskeyRPID(r)
	if !passkeysAvail && strings.TrimSpace(rt.deps.PasskeyRPID) == "" {
		domainVal = ""
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":              items,
		"passkeys_available": passkeysAvail,
		"domain":             domainVal,
	})
}

func (rt *Router) handleUIAvailabilities(w http.ResponseWriter, r *http.Request) {
	rt.handleUIAvailabilitiesO6(w, r)
}

func (rt *Router) handleUIMachineChoices(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	choicesMap := make(map[string]map[string]map[string]string)
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(r.Context(), `
			SELECT ic.id, m.name, ic.kind, ic.key, ic.state, ic.decided_at, ic.decided_by
			FROM inventory_choices ic
			JOIN machines m ON m.id = ic.machine_id
			WHERE m.owner_user_id = $1 AND m.retired_at IS NULL
			ORDER BY m.name ASC, ic.kind ASC, ic.key ASC
		`, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list machine choices: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                                     int64
				machineName, kind, key, state, decided string
				decidedAt                              time.Time
			)
			if err := rows.Scan(&id, &machineName, &kind, &key, &state, &decidedAt, &decided); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan machine choice: %w", err))
				return
			}
			if choicesMap[machineName] == nil {
				choicesMap[machineName] = make(map[string]map[string]string)
			}
			if choicesMap[machineName][kind] == nil {
				choicesMap[machineName][kind] = make(map[string]string)
			}
			choicesMap[machineName][kind][key] = state
			items = append(items, map[string]any{
				"id":         id,
				"machine":    machineName,
				"kind":       kind,
				"key":        key,
				"state":      state,
				"decided_at": decidedAt.UTC().Format(time.RFC3339Nano),
				"decided_by": decided,
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate machine choices: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"choices": choicesMap,
		"items":   items,
		"count":   len(items),
	})
}

func (rt *Router) handleUITelemetry(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requireUIOperator(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var payload struct {
		Events []map[string]any `json:"events"`
	}
	if err := DecodeJSON(w, r, &payload, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	accepted := rt.telemetry.RecordFront(payload.Events, now)
	if accepted > 0 {
		for i, ev := range payload.Events {
			if i >= accepted || ev == nil {
				break
			}
			kind := firstStringField(ev, "kind", "genre", "type")
			isJSError := kind == "js_error" || kind == "js_unhandled_rejection"
			if isJSError {
				rt.deps.Metrics.IncUIJSError(kind)
			}
			if rt.deps.Logger != nil {
				details := firstStringField(ev, "details", "detail", "message")
				if isJSError {
					details = truncateRunes(details, telemetryMaxJSErrorLen)
				}
				attrs := []any{
					"kind", kind,
					"view", firstStringField(ev, "view", "vue"),
					"path", firstStringField(ev, "path", "chemin", "route", "cible"),
					"duration_ms", firstAnyField(ev, "duration_ms", "duree_ms", "dureeMs", "ms"),
					"details", details,
					"status", firstAnyField(ev, "status", "statut"),
					"batch_size", accepted,
				}
				if isJSError {
					attrs = append(attrs,
						"filename", firstStringField(ev, "filename"),
						"lineno", firstAnyField(ev, "lineno"),
						"colno", firstAnyField(ev, "colno"),
					)
				}
				rt.deps.Logger.Info("ui telemetry", attrs...)
			}
		}
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"accepted": accepted})
}

func (rt *Router) handleUIResetTelemetry(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !actor.PlatformAdmin {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			"not_platform_admin",
			"Resetting server telemetry is restricted to the platform administrator.",
			"Sign in as a platform administrator.",
		))
		return
	}
	WriteJSON(w, http.StatusOK, rt.telemetry.Reset(rt.deps.Clock.Now().UTC()))
}

func (rt *Router) handleUILogout(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get("X-Agora-Interface")) != "1" {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeInterfaceHeaderMiss,
			"The X-Agora-Interface: 1 header is required for logout.",
			"Send X-Agora-Interface: 1 when calling POST /api/v3/ui/logout.",
		))
		return
	}
	if rt.deps.Auth != nil {
		if val := strings.TrimSpace(readInterfaceCookie(r)); val != "" {
			if err := rt.deps.Auth.Logout(r.Context(), val); err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "__Host-agora_interface",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     "agora_interface",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (rt *Router) handlePulse(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	items := make([]map[string]any, 0)
	if rt.deps.Sessions != nil {
		if sessions, err := rt.deps.Sessions.ListSessions(r.Context(), actor); err == nil {
			byHandle := make(map[string][]map[string]any)
			order := make([]string, 0)
			for _, s := range sessions {
				h := s.Handle()
				if _, ok := byHandle[h]; !ok {
					order = append(order, h)
				}
				byHandle[h] = append(byHandle[h], map[string]any{
					"session_id":       s.Session.ID,
					"code":             s.Session.Code,
					"role":             s.Session.Role,
					"repo":             s.Repo,
					"machine":          s.MachineName,
					"state":            "open",
					"started_at":       s.Session.StartedAt.UTC().Format(time.RFC3339Nano),
					"last_seen_at":     s.Session.LastSeenAt.UTC().Format(time.RFC3339Nano),
					"threads_listened": 0,
				})
			}
			for _, h := range order {
				items = append(items, map[string]any{
					"handle":   h,
					"sessions": byHandle[h],
				})
			}
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"count":       len(items),
		"total":       len(items),
		"complete":    true,
		"server_time": rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIMe(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	profile, err := rt.deps.UI.GetMe(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	orgs := make([]map[string]any, 0, len(profile.Organizations))
	for _, o := range profile.Organizations {
		orgs = append(orgs, map[string]any{
			"id":    o.ID,
			"name":  o.Name,
			"role":  o.Role,
			"state": o.State,
		})
	}
	var primaryOrg any
	if len(orgs) > 0 {
		primaryOrg = orgs[0]
	}

	autoThreshold := autoHandoffDefaultThreshold
	if profile.AutoSuccessorThreshold != nil && *profile.AutoSuccessorThreshold > 0 {
		autoThreshold = *profile.AutoSuccessorThreshold
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":             profile.User.ID,
			"login":          profile.User.Login,
			"display_name":   profile.User.DisplayName,
			"email":          profile.User.Email,
			"platform_admin": profile.User.PlatformAdmin,
			"state":          profile.User.State,
			"created_at":     profile.User.CreatedAt.UTC().Format(time.RFC3339Nano),
		},
		"organization":   primaryOrg,
		"organizations":  orgs,
		"platform_admin": profile.User.PlatformAdmin,
		"preferences": map[string]any{
			"display":                          profile.Display,
			"auto_successor":                   profile.AutoSuccessor,
			"auto_successor_threshold":         autoThreshold,
			"auto_switch_on_unavailable":       profile.AutoSwitchOnUnavailable,
			"wakeups_paused":                   profile.WakeupsPaused,
			"warm_hibernate_enabled":           profile.WarmHibernateEnabled,
			"warm_hibernate_idle_minutes":      profile.WarmHibernateIdleMinutes,
			"warm_hibernate_context_min":       profile.WarmHibernateContextMin,
			"warm_hibernate_fallback_requests": profile.WarmHibernateFallbackRequests,
			"warm_hibernate_fallback_tokens":   profile.WarmHibernateFallbackTokens,
		},
	})
}

func (rt *Router) handleUIForYou(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
	defer func() { timer.logRouteIfSlow(rt.deps.Logger, "GET /api/v3/ui/for-you", forYouSlowThreshold) }()
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	data, err := rt.deps.UI.GetForYou(r.Context(), actor)
	timer.mark("get_for_you")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	payload := rt.buildUIForYouJSON(r.Context(), actor, data)
	timer.mark("build_json")
	unapprovedRepos := rt.loadForYouUnapprovedRepositories(r.Context(), actor.UserID)
	timer.mark("unapproved_repos")
	payload["unapproved_repositories"] = unapprovedRepos
	if badge, ok := payload["badge"].(int); ok {
		payload["badge"] = badge + len(unapprovedRepos)
	}
	// The work/personal context filter: the other context's items leave the lists and the badge.
	filterForYouByContext(payload, contextMode)
	WriteJSON(w, http.StatusOK, payload)
	timer.mark("write_json")
}

func (rt *Router) handleUIOverview(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(reqcache.WithProjectIndexes(withPublicNameCache(r.Context())))
	r = r.WithContext(ctx)
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	windowH, err := parseOptionalWindowHours(r.URL.Query().Get("window_h"), 3)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if windowH < 0 || windowH > 720 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"window_h must be between 0 and 720.",
			"Pass a valid window_h query parameter (e.g. 3, 24, 168, 720, or 0).",
			apiv3.FieldProblem{Name: "window_h", Problem: "must be between 0 and 720"},
		))
		return
	}
	windowHours := windowH
	defer func() { timer.logWindowIfSlow(rt.deps.Logger, "GET /api/v3/ui/overview", windowHours) }()
	payload := rt.buildUIOverviewJSON(r.Context(), actor, windowH)
	var teamVisible map[int64]bool
	if contextMode != domain.SpaceKeyAll {
		teamVisible = rt.teamsVisibleUnder(r.Context(), actor.UserID, overviewTeamIDs(payload), contextMode)
	}
	filterOverviewByContext(payload, contextMode, teamVisible)
	timer.mark("assemble")
	WriteJSON(w, http.StatusOK, payload)
	timer.mark("write_json")
}

func (rt *Router) handleUINetwork(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	windowH, err := parseOptionalWindowHours(r.URL.Query().Get("window_h"), 24)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.UI.GetNetwork(r.Context(), actor, windowH)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	machines := make([]map[string]any, 0, len(res.Graph.Machines))
	for _, m := range res.Graph.Machines {
		machines = append(machines, map[string]any{
			"id":              m.ID,
			"name":            m.Name,
			"kind":            m.Kind,
			"online":          m.Online,
			"active_sessions": m.ActiveSessions,
		})
	}
	sessions := make([]map[string]any, 0, len(res.Graph.Sessions))
	for _, s := range res.Graph.Sessions {
		sessions = append(sessions, map[string]any{
			"id":           s.ID,
			"code":         s.Code,
			"handle":       s.Handle,
			"agent_name":   s.AgentName,
			"agent_type":   s.AgentType,
			"machine_id":   s.MachineID,
			"machine_name": s.MachineName,
			"repo":         s.Repo,
			"role":         s.Role,
			"last_seen_at": s.LastSeenAt.UTC().Format(time.RFC3339Nano),
		})
	}
	threads := make([]map[string]any, 0, len(res.Graph.Threads))
	for _, th := range res.Graph.Threads {
		threads = append(threads, map[string]any{
			"id":               th.ID,
			"subject":          th.Subject,
			"state":            th.State,
			"message_count":    th.MessageCount,
			"last_activity_at": th.LastActivityAt.UTC().Format(time.RFC3339Nano),
		})
	}
	links := make([]map[string]any, 0, len(res.Graph.Links))
	for _, l := range res.Graph.Links {
		links = append(links, map[string]any{
			"source_type": l.SourceType,
			"source_id":   l.SourceID,
			"target_type": l.TargetType,
			"target_id":   l.TargetID,
			"kind":        l.Kind,
			"weight":      l.Weight,
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"machines":    machines,
		"sessions":    sessions,
		"threads":     threads,
		"links":       links,
		"window_h":    res.WindowHours,
		"server_time": res.ServerTime.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIActivity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	q := r.URL.Query()

	filter := ports.UIActivityFilter{
		Action:     strings.TrimSpace(q.Get("action")),
		ObjectType: strings.TrimSpace(q.Get("object_type")),
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"limit must be a positive integer.",
				"Pass a positive integer limit between 1 and 200.",
				apiv3.FieldProblem{Name: "limit", Problem: "must be a positive integer"},
			))
			return
		}
		filter.Limit = n
	}
	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		ts, err := time.Parse(time.RFC3339, rawSince)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("since %q is not a valid RFC3339 timestamp.", rawSince),
				"Pass an ISO-8601 / RFC3339 timestamp such as 2026-12-01T12:00:00Z.",
				apiv3.FieldProblem{Name: "since", Problem: "must be a valid RFC3339 timestamp"},
			))
			return
		}
		filter.Since = &ts
	}

	entries, err := rt.deps.UI.ListActivity(r.Context(), actor, filter)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	items := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		var details any
		if len(e.Details) > 0 {
			_ = json.Unmarshal(e.Details, &details)
		}
		items = append(items, map[string]any{
			"id":               e.ID,
			"at":               e.At.UTC().Format(time.RFC3339Nano),
			"actor_kind":       e.ActorKind,
			"actor_user_id":    e.ActorUserID,
			"actor_agent_id":   e.ActorAgentID,
			"actor_session_id": e.ActorSessionID,
			"action":           e.Action,
			"object_type":      e.ObjectType,
			"object_id":        e.ObjectID,
			"details":          details,
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"entries":     items,
		"items":       items,
		"count":       len(items),
		"server_time": rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	})
}

func parseOptionalWindowHours(raw string, def int) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def, nil
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"window_h must be an integer.",
			"Pass an integer number of hours (0 for all time, up to 720).",
			apiv3.FieldProblem{Name: "window_h", Problem: "must be an integer"},
		)
	}
	return v, nil
}

func derefStrPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
