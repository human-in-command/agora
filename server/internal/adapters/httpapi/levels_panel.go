package httpapi

import (
	"net/http"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// handleGetUILevelsPanel serves GET /api/v3/ui/model-selection/panel: what each
// cognitive level gives right now and what it gave lately. Its sessions,
// launches and handoffs obey the context filter; the levels and subscriptions
// are the same whatever the filter.
func (rt *Router) handleGetUILevelsPanel(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	view, err := rt.deps.Orchestration.GetLevelsPanel(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	visible := func(*int64) bool { return true }
	if contextMode != domain.SpaceKeyAll {
		spaces := rt.loadSessionSpaces(r.Context(), actor.UserID, levelsPanelSessionIDs(view))
		visible = func(id *int64) bool { return id == nil || domain.SpaceSetVisible(spaces[*id], contextMode) }
	}
	WriteJSON(w, http.StatusOK, levelsPanelToJSON(view, visible))
}

func levelsPanelSessionIDs(view app.LevelsPanelView) []int64 {
	var ids []int64
	for _, s := range view.Sessions {
		ids = append(ids, s.ID)
	}
	for _, l := range view.Launches {
		if l.SessionID != nil {
			ids = append(ids, *l.SessionID)
		}
	}
	for _, h := range view.Handoffs {
		if h.SessionID != nil {
			ids = append(ids, *h.SessionID)
		}
	}
	return ids
}

func levelsPanelToJSON(view app.LevelsPanelView, visible func(sessionID *int64) bool) map[string]any {
	levels := make([]map[string]any, 0, len(view.Levels))
	for _, lv := range view.Levels {
		var chosen any
		if c := lv.Chosen; c != nil {
			chosen = map[string]any{
				"tool":     c.Tool,
				"model":    c.Model,
				"effort":   c.Effort,
				"provider": c.Provider,
				"rank":     c.Rank,
			}
		}
		candidates := make([]map[string]any, 0, len(lv.Candidates))
		for _, c := range lv.Candidates {
			candidates = append(candidates, map[string]any{
				"tool":          c.Tool,
				"model":         c.ModelID,
				"effort":        c.Effort,
				"provider":      c.Provider,
				"billing_tier":  string(c.BillingTier),
				"selected":      c.Selected,
				"eligible":      c.Eligible,
				"saturated":     c.Saturated,
				"overridden":    c.Overridden,
				"reason":        c.Reason,
				"filling":       c.Filling,
				"pace":          c.Pace,
				"retry_at":      formatTimePtr(c.RetryAt),
				"retry_attempt": c.RetryAttempt,
				"retry_reason":  nullableString(c.RetryReason),
			})
		}
		levels = append(levels, map[string]any{
			"rank":       lv.Rank,
			"slug":       domain.LevelRoles[lv.Rank],
			"chosen":     chosen,
			"reason":     lv.Reason,
			"candidates": candidates,
		})
	}

	accounts := make([]map[string]any, 0, len(view.Accounts))
	for _, a := range view.Accounts {
		var order any
		if a.Order > 0 {
			order = a.Order
		}
		accounts = append(accounts, map[string]any{
			"id":            a.ID,
			"provider":      a.Provider,
			"label":         a.Label,
			"order":         order,
			"state":         a.State,
			"billing_tier":  string(a.BillingTier),
			"weight":        a.Weight,
			"filling":       a.Filling,
			"pace":          a.Pace,
			"trend_24h":     a.Trend24h,
			"history":       a.History,
			"used":          a.Used,
			"resets_at":     formatTimePtr(a.ResetsAt),
			"retry_at":      formatTimePtr(a.RetryAt),
			"retry_attempt": a.RetryAttempt,
			"retry_reason":  nullableString(a.RetryReason),
		})
	}

	launches := make([]map[string]any, 0, len(view.Launches))
	for _, l := range view.Launches {
		if !visible(l.SessionID) {
			continue
		}
		launches = append(launches, map[string]any{
			"id":              l.ActionID,
			"at":              l.At.UTC().Format(time.RFC3339Nano),
			"name":            l.Name,
			"level":           l.Level,
			"requested_level": l.RequestedLevel,
			"model":           l.Model,
			"effort":          l.Effort,
			"fallback":        l.Fallback,
			"thread_id":       l.ThreadID,
			"session_id":      l.SessionID,
		})
	}

	handoffs := make([]map[string]any, 0, len(view.Handoffs))
	for _, h := range view.Handoffs {
		if !visible(h.SessionID) {
			continue
		}
		handoffs = append(handoffs, map[string]any{
			"id":         h.HandoffID,
			"at":         h.At.UTC().Format(time.RFC3339Nano),
			"name":       h.Name,
			"trigger":    h.Trigger,
			"from":       map[string]any{"model": h.FromModel, "effort": h.FromEffort},
			"to":         map[string]any{"model": h.ToModel, "effort": h.ToEffort},
			"thread_id":  h.ThreadID,
			"session_id": h.SessionID,
		})
	}

	sessions := make([]map[string]any, 0, len(view.Sessions))
	for _, s := range view.Sessions {
		if !visible(&s.ID) {
			continue
		}
		sessions = append(sessions, map[string]any{
			"id":              s.ID,
			"code":            s.Code,
			"name":            s.Name,
			"model":           s.Model,
			"effort":          s.Effort,
			"level":           resolvedSessionLevelVal(s.Tool, &s.Model, s.Effort, view.Overrides),
			"requested_level": nullableString(s.RequestedLevel),
		})
	}

	models := make([]map[string]any, 0, len(view.Models))
	for _, m := range view.Models {
		models = append(models, map[string]any{
			"provider":     m.Provider,
			"tool":         m.Tool,
			"model":        m.Model,
			"effort":       m.Effort,
			"rank":         m.Rank,
			"default_rank": m.DefaultRank,
			"up_to_rank":   m.UpToRank,
			"current":      m.Current,
		})
	}

	var nextLaunch any
	if n := view.NextLaunch; n != nil {
		nextLaunch = map[string]any{"level": n.Level, "provider": n.Provider}
	}

	return map[string]any{
		"levels":       levels,
		"models":       models,
		"accounts":     accounts,
		"next_launch":  nextLaunch,
		"launches":     launches,
		"handoffs":     handoffs,
		"sessions":     sessions,
		"evaluated_at": view.EvaluatedAt.UTC().Format(time.RFC3339Nano),
	}
}
