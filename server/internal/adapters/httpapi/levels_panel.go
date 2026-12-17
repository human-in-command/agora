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

type levelsPanelJSON struct {
	Levels      []levelsPanelLevelJSON     `json:"levels"`
	Models      []levelsPanelModelJSON     `json:"models"`
	// Choices are the owner's stored per-level model choices (#838).
	Choices     []levelsPanelChoiceItemJSON `json:"choices"`
	Accounts    []levelsPanelAccountJSON   `json:"accounts"`
	NextLaunch  *levelsPanelNextLaunchJSON `json:"next_launch"`
	Launches    []levelsPanelLaunchJSON    `json:"launches"`
	Handoffs    []levelsPanelHandoffJSON   `json:"handoffs"`
	Sessions    []levelsPanelSessionJSON   `json:"sessions"`
	EvaluatedAt string                     `json:"evaluated_at"`
}

// levelsPanelChoiceItemJSON is one stored per-level model choice (#838);
// model_id "" means "no model at this level".
type levelsPanelChoiceItemJSON struct {
	Tool     string `json:"tool"`
	Provider string `json:"provider"`
	Rank     int    `json:"rank"`
	ModelID  string `json:"model_id"`
}

type levelsPanelLevelJSON struct {
	Rank       int                        `json:"rank"`
	Slug       string                     `json:"slug"`
	Chosen     *levelsPanelChoiceJSON     `json:"chosen"`
	Reason     string                     `json:"reason"`
	Candidates []levelsPanelCandidateJSON `json:"candidates"`
}

type levelsPanelChoiceJSON struct {
	Tool     string `json:"tool"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Provider string `json:"provider"`
	Rank     int    `json:"rank"`
}

type levelsPanelCandidateJSON struct {
	Tool         string   `json:"tool"`
	Model        string   `json:"model"`
	Effort       string   `json:"effort"`
	Provider     string   `json:"provider"`
	BillingTier  string   `json:"billing_tier"`
	Selected     bool     `json:"selected"`
	Eligible     bool     `json:"eligible"`
	Saturated    bool     `json:"saturated"`
	Overridden   bool     `json:"overridden"`
	Reason       string   `json:"reason"`
	Filling      *float64 `json:"filling"`
	Pace         *float64 `json:"pace"`
	RetryAt      any      `json:"retry_at"`
	RetryAttempt int      `json:"retry_attempt"`
	RetryReason  any      `json:"retry_reason"`
}

type levelsPanelAccountJSON struct {
	ID           int64               `json:"id"`
	Provider     string              `json:"provider"`
	Label        string              `json:"label"`
	Order        *int                `json:"order"`
	State        string              `json:"state"`
	BillingTier  string              `json:"billing_tier"`
	Weight       domain.LaunchWeight `json:"weight"`
	Filling      *float64            `json:"filling"`
	Pace         *float64            `json:"pace"`
	Trend24h     *float64            `json:"trend_24h"`
	History      []*float64          `json:"history"`
	Used         *float64            `json:"used"`
	ResetsAt     any                 `json:"resets_at"`
	RetryAt      any                 `json:"retry_at"`
	RetryAttempt int                 `json:"retry_attempt"`
	RetryReason  any                 `json:"retry_reason"`
}

type levelsPanelLaunchJSON struct {
	ID             int64  `json:"id"`
	At             string `json:"at"`
	Name           string `json:"name"`
	Level          string `json:"level"`
	RequestedLevel string `json:"requested_level"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	Fallback       bool   `json:"fallback"`
	ThreadID       *int64 `json:"thread_id"`
	SessionID      *int64 `json:"session_id"`
}

type levelsPanelModelEffortJSON struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type levelsPanelHandoffJSON struct {
	ID        int64                      `json:"id"`
	At        string                     `json:"at"`
	Name      string                     `json:"name"`
	Trigger   string                     `json:"trigger"`
	From      levelsPanelModelEffortJSON `json:"from"`
	To        levelsPanelModelEffortJSON `json:"to"`
	ThreadID  *int64                     `json:"thread_id"`
	SessionID *int64                     `json:"session_id"`
}

type levelsPanelSessionJSON struct {
	ID             int64  `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	Level          any    `json:"level"`
	RequestedLevel any    `json:"requested_level"`
}

type levelsPanelModelJSON struct {
	Provider    string `json:"provider"`
	Tool        string `json:"tool"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	Rank        int    `json:"rank"`
	DefaultRank int    `json:"default_rank"`
	UpToRank    int    `json:"up_to_rank"`
	ServesRanks []int  `json:"serves_ranks"`
	Current     bool   `json:"current"`
}

type levelsPanelNextLaunchJSON struct {
	Level    string `json:"level"`
	Provider string `json:"provider"`
}

func levelsPanelLevelsJSON(view app.LevelsPanelView) []levelsPanelLevelJSON {
	levels := make([]levelsPanelLevelJSON, 0, len(view.Levels))
	for _, lv := range view.Levels {
		var chosen *levelsPanelChoiceJSON
		if c := lv.Chosen; c != nil {
			chosen = &levelsPanelChoiceJSON{
				Tool:     c.Tool,
				Model:    c.Model,
				Effort:   c.Effort,
				Provider: c.Provider,
				Rank:     c.Rank,
			}
		}
		candidates := make([]levelsPanelCandidateJSON, 0, len(lv.Candidates))
		for _, c := range lv.Candidates {
			candidates = append(candidates, levelsPanelCandidateJSON{
				Tool:         c.Tool,
				Model:        c.ModelID,
				Effort:       c.Effort,
				Provider:     c.Provider,
				BillingTier:  string(c.BillingTier),
				Selected:     c.Selected,
				Eligible:     c.Eligible,
				Saturated:    c.Saturated,
				Overridden:   c.Overridden,
				Reason:       c.Reason,
				Filling:      c.Filling,
				Pace:         c.Pace,
				RetryAt:      formatTimePtr(c.RetryAt),
				RetryAttempt: c.RetryAttempt,
				RetryReason:  nullableString(c.RetryReason),
			})
		}
		levels = append(levels, levelsPanelLevelJSON{
			Rank:       lv.Rank,
			Slug:       domain.LevelRoles[lv.Rank],
			Chosen:     chosen,
			Reason:     lv.Reason,
			Candidates: candidates,
		})
	}
	return levels
}

func levelsPanelAccountsJSON(view app.LevelsPanelView) []levelsPanelAccountJSON {
	accounts := make([]levelsPanelAccountJSON, 0, len(view.Accounts))
	for _, a := range view.Accounts {
		var order *int
		if a.Order > 0 {
			v := a.Order
			order = &v
		}
		accounts = append(accounts, levelsPanelAccountJSON{
			ID:           a.ID,
			Provider:     a.Provider,
			Label:        a.Label,
			Order:        order,
			State:        a.State,
			BillingTier:  string(a.BillingTier),
			Weight:       a.Weight,
			Filling:      a.Filling,
			Pace:         a.Pace,
			Trend24h:     a.Trend24h,
			History:      a.History,
			Used:         a.Used,
			ResetsAt:     formatTimePtr(a.ResetsAt),
			RetryAt:      formatTimePtr(a.RetryAt),
			RetryAttempt: a.RetryAttempt,
			RetryReason:  nullableString(a.RetryReason),
		})
	}
	return accounts
}

func levelsPanelLaunchesJSON(view app.LevelsPanelView, visible func(sessionID *int64) bool) []levelsPanelLaunchJSON {
	launches := make([]levelsPanelLaunchJSON, 0, len(view.Launches))
	for _, l := range view.Launches {
		if !visible(l.SessionID) {
			continue
		}
		launches = append(launches, levelsPanelLaunchJSON{
			ID:             l.ActionID,
			At:             l.At.UTC().Format(time.RFC3339Nano),
			Name:           l.Name,
			Level:          l.Level,
			RequestedLevel: l.RequestedLevel,
			Model:          l.Model,
			Effort:         l.Effort,
			Fallback:       l.Fallback,
			ThreadID:       l.ThreadID,
			SessionID:      l.SessionID,
		})
	}
	return launches
}

func levelsPanelHandoffsJSON(view app.LevelsPanelView, visible func(sessionID *int64) bool) []levelsPanelHandoffJSON {
	handoffs := make([]levelsPanelHandoffJSON, 0, len(view.Handoffs))
	for _, h := range view.Handoffs {
		if !visible(h.SessionID) {
			continue
		}
		handoffs = append(handoffs, levelsPanelHandoffJSON{
			ID:        h.HandoffID,
			At:        h.At.UTC().Format(time.RFC3339Nano),
			Name:      h.Name,
			Trigger:   h.Trigger,
			From:      levelsPanelModelEffortJSON{Model: h.FromModel, Effort: h.FromEffort},
			To:        levelsPanelModelEffortJSON{Model: h.ToModel, Effort: h.ToEffort},
			ThreadID:  h.ThreadID,
			SessionID: h.SessionID,
		})
	}
	return handoffs
}

func levelsPanelSessionsJSON(view app.LevelsPanelView, visible func(sessionID *int64) bool) []levelsPanelSessionJSON {
	sessions := make([]levelsPanelSessionJSON, 0, len(view.Sessions))
	for _, s := range view.Sessions {
		if !visible(&s.ID) {
			continue
		}
		sessions = append(sessions, levelsPanelSessionJSON{
			ID:             s.ID,
			Code:           s.Code,
			Name:           s.Name,
			Model:          s.Model,
			Effort:         s.Effort,
			Level:          resolvedSessionLevelVal(s.Tool, &s.Model, s.Effort, view.Choices, view.Overrides),
			RequestedLevel: nullableString(s.RequestedLevel),
		})
	}
	return sessions
}

func levelsPanelModelsJSON(view app.LevelsPanelView) []levelsPanelModelJSON {
	models := make([]levelsPanelModelJSON, 0, len(view.Models))
	for _, m := range view.Models {
		models = append(models, levelsPanelModelJSON{
			Provider:    m.Provider,
			Tool:        m.Tool,
			Model:       m.Model,
			Effort:      m.Effort,
			Rank:        m.Rank,
			DefaultRank: m.DefaultRank,
			UpToRank:    m.UpToRank,
			ServesRanks: m.ServesRanks,
			Current:     m.Current,
		})
	}
	return models
}

func levelsPanelToJSON(view app.LevelsPanelView, visible func(sessionID *int64) bool) levelsPanelJSON {
	var nextLaunch *levelsPanelNextLaunchJSON
	if n := view.NextLaunch; n != nil {
		nextLaunch = &levelsPanelNextLaunchJSON{Level: n.Level, Provider: n.Provider}
	}

	choices := make([]levelsPanelChoiceItemJSON, 0, len(view.Choices))
	for _, c := range view.Choices {
		choices = append(choices, levelsPanelChoiceItemJSON{
			Tool:     c.Tool,
			Provider: c.Provider,
			Rank:     c.LevelRank,
			ModelID:  c.ModelID,
		})
	}
	return levelsPanelJSON{
		Levels:      levelsPanelLevelsJSON(view),
		Models:      levelsPanelModelsJSON(view),
		Choices:     choices,
		Accounts:    levelsPanelAccountsJSON(view),
		NextLaunch:  nextLaunch,
		Launches:    levelsPanelLaunchesJSON(view, visible),
		Handoffs:    levelsPanelHandoffsJSON(view, visible),
		Sessions:    levelsPanelSessionsJSON(view, visible),
		EvaluatedAt: view.EvaluatedAt.UTC().Format(time.RFC3339Nano),
	}
}
