package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) buildAutoHandoffPayload(ctx context.Context, userID int64) (*autoHandoffSettingsResponse, error) {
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

	return &autoHandoffSettingsResponse{
		Active:                        active,
		Threshold:                     threshold,
		OnUnavailable:                 onUnavailable,
		WakeupsPaused:                 wakeupsPaused,
		WarmHibernateEnabled:          warmHibernateEnabled,
		WarmHibernateIdleMinutes:      warmHibernateIdleMinutes,
		WarmHibernateContextMin:       warmHibernateContextMin,
		WarmHibernateFallbackRequests: warmHibernateFallbackRequests,
		WarmHibernateFallbackTokens:   warmHibernateFallbackTokens,
		Default:                       autoHandoffDefaultThreshold,
		Min:                           autoHandoffMinThreshold,
		Max:                           autoHandoffMaxThreshold,
		Proposed:                      []int{150000, 200000, 250000, 300000, 400000, 500000, 600000},
		Tools:                         []string{"claude-code", "gemini", "opencode", "pi", "dsh", "vibe", "grok", "zcode"},
		Today:                         todayCount,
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
		WriteJSON(w, http.StatusOK, autoHandoffSettingsFallbackResponse{
			Active:                        enabled,
			Enabled:                       enabled,
			Threshold:                     threshold,
			Default:                       autoHandoffDefaultThreshold,
			Min:                           autoHandoffMinThreshold,
			Max:                           autoHandoffMaxThreshold,
			Proposed:                      []int{200000, 300000, 450000, 600000},
			Tools:                         []string{"claude-code", "codex", "gemini"},
			Today:                         0,
			OnUnavailable:                 onUnavailable,
			WakeupsPaused:                 wakeupsPaused,
			WarmHibernateEnabled:          warmHibernateEnabled,
			WarmHibernateIdleMinutes:      warmHibernateIdleMinutes,
			WarmHibernateContextMin:       warmHibernateContextMin,
			WarmHibernateFallbackRequests: warmHibernateFallbackRequests,
			WarmHibernateFallbackTokens:   warmHibernateFallbackTokens,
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

// autoHandoffSettingsRequest is the decoded body of PUT /api/v3/ui/settings/auto-handoff.
type autoHandoffSettingsRequest struct {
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

// activeValue resolves the "active" flag, accepting the legacy "enabled" alias.
func (b autoHandoffSettingsRequest) activeValue() *bool {
	if b.Active != nil {
		return b.Active
	}
	return b.Enabled
}

// empty reports whether no setting field was provided at all.
func (b autoHandoffSettingsRequest) empty() bool {
	return b.activeValue() == nil && b.Threshold == nil && b.OnUnavailable == nil &&
		b.WakeupsPaused == nil && b.WarmHibernateEnabled == nil &&
		b.WarmHibernateIdleMinutes == nil && b.WarmHibernateContextMin == nil &&
		b.WarmHibernateFallbackRequests == nil && b.WarmHibernateFallbackTokens == nil
}

// parseAutoHandoffSettingsRequest decodes the request body and checks it.
func parseAutoHandoffSettingsRequest(w http.ResponseWriter, r *http.Request) (autoHandoffSettingsRequest, error) {
	var body autoHandoffSettingsRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		return body, err
	}
	if body.empty() {
		return body, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"At least one setting field must be provided.",
			"Send active, threshold, on_unavailable, wakeups_paused, or a warm_hibernate_* setting.",
		)
	}
	if body.Threshold != nil && (*body.Threshold < autoHandoffMinThreshold || *body.Threshold > autoHandoffMaxThreshold) {
		return body, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("threshold must be between %d and %d.", autoHandoffMinThreshold, autoHandoffMaxThreshold),
			"Choose a context threshold between 150000 and 900000 tokens.",
			apiv3.FieldProblem{Name: "threshold", Problem: "out of range"},
		)
	}
	if err := domain.ValidateWarmHibernateSettingsUpdate(
		body.WarmHibernateIdleMinutes,
		body.WarmHibernateContextMin,
		body.WarmHibernateFallbackRequests,
		body.WarmHibernateFallbackTokens,
	); err != nil {
		return body, err
	}
	return body, nil
}

// buildAutoHandoffSettingsUpdate builds the UPDATE users statement carrying
// exactly the fields the request provided, owner id last.
func buildAutoHandoffSettingsUpdate(body autoHandoffSettingsRequest, userID int64) (string, []any) {
	var sets []string
	var args []any
	add := func(field string, val any) {
		args = append(args, val)
		sets = append(sets, fmt.Sprintf("%s = $%d", field, len(args)))
	}
	if activeVal := body.activeValue(); activeVal != nil {
		add("auto_successor", *activeVal)
	}
	if body.Threshold != nil {
		add("auto_successor_threshold", *body.Threshold)
	}
	if body.OnUnavailable != nil {
		add("auto_switch_on_unavailable", *body.OnUnavailable)
	}
	if body.WakeupsPaused != nil {
		add("wakeups_paused", *body.WakeupsPaused)
	}
	if body.WarmHibernateEnabled != nil {
		add("warm_hibernate_enabled", *body.WarmHibernateEnabled)
	}
	if body.WarmHibernateIdleMinutes != nil {
		add("warm_hibernate_idle_minutes", *body.WarmHibernateIdleMinutes)
	}
	if body.WarmHibernateContextMin != nil {
		add("warm_hibernate_context_min", *body.WarmHibernateContextMin)
	}
	if body.WarmHibernateFallbackRequests != nil {
		add("warm_hibernate_fallback_requests", *body.WarmHibernateFallbackRequests)
	}
	if body.WarmHibernateFallbackTokens != nil {
		add("warm_hibernate_fallback_tokens", *body.WarmHibernateFallbackTokens)
	}
	args = append(args, userID)
	return fmt.Sprintf("UPDATE users SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args)), args
}

func (rt *Router) handleSetUIAutoHandoffSettings(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	body, err := parseAutoHandoffSettingsRequest(w, r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB != nil {
		query, args := buildAutoHandoffSettingsUpdate(body, actor.UserID)
		if body.WakeupsPaused == nil {
			if _, err := rt.deps.DB.Exec(r.Context(), query, args...); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("update auto-handoff settings: %w", err))
				return
			}
		} else if err := rt.updateSettingsWithWakeupPauseTransition(r.Context(), actor.UserID, *body.WakeupsPaused, query, args); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	payload, err := rt.buildAutoHandoffPayload(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, payload)
}

// lockWakeupsPaused reads and row-locks the owner's wakeups_paused inside the tx.
func lockWakeupsPaused(ctx context.Context, tx pgx.Tx, userID int64) (bool, error) {
	var wasPaused bool
	if err := tx.QueryRow(ctx, `SELECT wakeups_paused FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&wasPaused); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, domain.ErrNotFound
		}
		return false, fmt.Errorf("lock user wakeups_paused %d: %w", userID, err)
	}
	return wasPaused, nil
}

// listOverdueWakeupsForResume reads the overdue active wake-ups of the owner,
// locked, in fire order.
func listOverdueWakeupsForResume(ctx context.Context, tx pgx.Tx, userID int64, now time.Time) ([]domain.PausedWakeup, error) {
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
		return nil, fmt.Errorf("list overdue wakeups on pause exit: %w", err)
	}
	defer rows.Close()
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
			return nil, fmt.Errorf("scan overdue wakeup on pause exit: %w", err)
		}
		overdue = append(overdue, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overdue wakeups on pause exit: %w", err)
	}
	return overdue, nil
}

// applyWakeupResumeActions applies the planned reschedule/stop actions in the tx.
func applyWakeupResumeActions(ctx context.Context, tx pgx.Tx, actions []domain.WakeupResumeAction, now time.Time) error {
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
	return nil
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

	wasPaused, err := lockWakeupsPaused(ctx, tx, userID)
	if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, updateQuery, updateArgs...); err != nil {
		return fmt.Errorf("update auto-handoff settings: %w", err)
	}

	if wasPaused && !nextPaused {
		now := rt.deps.Clock.Now().UTC()
		overdue, err := listOverdueWakeupsForResume(ctx, tx, userID, now)
		if err != nil {
			return err
		}
		actions := domain.PlanWakeupsResume(overdue, now, rt.deps.Location)
		if err := applyWakeupResumeActions(ctx, tx, actions, now); err != nil {
			return err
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
	WriteJSON(w, http.StatusOK, sessionAutoHandoffResponse{
		SessionID: sessionID,
		Excluded:  *body.Excluded,
	})
}
