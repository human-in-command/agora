package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type connectorQuotasResponseJSON struct {
	Quotas []quotaWindowJSON `json:"quotas"`
	Items  []quotaWindowJSON `json:"items"`
}

func (rt *Router) handlePutConnectorQuotas(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Quotas []struct {
			Provider     string   `json:"provider"`
			AccountKey   string   `json:"account_key"`
			AccountLabel string   `json:"account_label"`
			Scope        string   `json:"scope"`
			WindowName   string   `json:"window_name"`
			Window       string   `json:"window"`
			Utilization  *float64 `json:"utilization"`
			ResetsAt     string   `json:"resets_at"`
			MeasuredAt   string   `json:"measured_at"`
			Source       string   `json:"source"`
			Reliability  string   `json:"reliability"`
		} `json:"quotas"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]app.QuotaItemInput, 0, len(body.Quotas))
	for _, q := range body.Quotas {
		win := strings.TrimSpace(q.WindowName)
		if win == "" {
			win = strings.TrimSpace(q.Window)
		}
		resetsAt, err := parseOptionalTimestamp(q.ResetsAt, "resets_at")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		measuredAt, err := parseOptionalTimestamp(q.MeasuredAt, "measured_at")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = append(items, app.QuotaItemInput{
			Provider:     q.Provider,
			AccountKey:   q.AccountKey,
			AccountLabel: q.AccountLabel,
			Scope:        q.Scope,
			WindowName:   win,
			Utilization:  q.Utilization,
			ResetsAt:     resetsAt,
			MeasuredAt:   measuredAt,
			Source:       q.Source,
			Reliability:  q.Reliability,
		})
	}
	saved, err := rt.deps.Orchestration.UpsertConnectorQuotas(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := make([]quotaWindowJSON, 0, len(saved))
	for _, qw := range saved {
		out = append(out, quotaWindowToJSON(qw))
	}
	WriteJSON(w, http.StatusOK, connectorQuotasResponseJSON{Quotas: out, Items: out})
}

type outOfCreditResponseJSON struct {
	Recorded         bool   `json:"recorded"`
	Provider         string `json:"provider"`
	Scope            string `json:"scope"`
	Window           string `json:"window"`
	SessionID        *int64 `json:"session_id"`
	AutoSwitch       bool   `json:"auto_switch_on_unavailable"`
	FailoverEligible bool   `json:"failover_eligible"`
}

func (rt *Router) handlePostConnectorOutOfCredit(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Provider  string `json:"provider"`
		Tool      string `json:"tool"`
		Scope     string `json:"scope"`
		Window    string `json:"window"`
		SessionID *int64 `json:"session_id"`
		ResetsAt  string `json:"resets_at"`
		ResumesAt string `json:"resumes_at"`
		Detail    string `json:"detail"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawReset := strings.TrimSpace(body.ResetsAt)
	if rawReset == "" {
		rawReset = strings.TrimSpace(body.ResumesAt)
	}
	resetsAt, err := parseOptionalTimestamp(rawReset, "resets_at")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.ReportOutOfCredit(r.Context(), actor, app.OutOfCreditInput{
		Provider:  body.Provider,
		Tool:      body.Tool,
		Scope:     body.Scope,
		Window:    body.Window,
		SessionID: body.SessionID,
		ResetsAt:  resetsAt,
		Detail:    body.Detail,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, outOfCreditResponseJSON{
		Recorded:         res.Recorded,
		Provider:         res.Provider,
		Scope:            res.Scope,
		Window:           res.Window,
		SessionID:        res.SessionID,
		AutoSwitch:       res.AutoSwitchEnabled,
		FailoverEligible: res.FailoverEligible,
	})
}

type turnFailureResponseJSON struct {
	Said bool `json:"said"`
	Wait bool `json:"wait"`
}

type turnSuccessResponseJSON struct {
	OK bool `json:"ok"`
}

func (rt *Router) handlePostConnectorTurnFailure(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		SessionKey string `json:"session_key"`
		Cause      string `json:"cause"`
		Kind       string `json:"kind"`
		SignIn     bool   `json:"sign_in"`
		FirstTurn  bool   `json:"first_turn"`
		GaveUp     bool   `json:"gave_up"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.ReportTurnFailure(r.Context(), actor, app.TurnFailureInput{
		SessionKey: body.SessionKey, Cause: body.Cause, Kind: body.Kind, SignIn: body.SignIn, FirstTurn: body.FirstTurn, GaveUp: body.GaveUp,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, turnFailureResponseJSON{Said: res.Said, Wait: res.Wait})
}

// handlePostConnectorTurnSuccess: a turn really succeeded — the only report
// that clears a 'turn' failure state on the session.
func (rt *Router) handlePostConnectorTurnSuccess(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		SessionKey string `json:"session_key"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.deps.Orchestration.ReportTurnSuccess(r.Context(), actor, body.SessionKey); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, turnSuccessResponseJSON{OK: true})
}

type modelSelectionCandidateJSON struct {
	Tool        string   `json:"tool"`
	ModelID     string   `json:"model_id"`
	Provider    string   `json:"provider"`
	Rank        int      `json:"rank"`
	DefaultRank int      `json:"default_rank"`
	ServesRanks []int    `json:"serves_ranks"`
	Filling     *float64 `json:"filling"`
	Saturated   bool     `json:"saturated"`
	Selected    bool     `json:"selected"`
	Eligible    bool     `json:"eligible"`
	Overridden  bool     `json:"overridden"`
	Reason      string   `json:"reason"`
}

type modelSelectionChoiceJSON struct {
	Model    string   `json:"model"`
	Effort   string   `json:"effort"`
	Tool     string   `json:"tool"`
	Provider string   `json:"provider"`
	Rank     int      `json:"rank"`
	Filling  *float64 `json:"filling"`
}

type modelSelectionFallbackJSON struct {
	Model       string   `json:"model"`
	Effort      string   `json:"effort"`
	Tool        string   `json:"tool"`
	ToolAccount string   `json:"tool_account"`
	Provider    string   `json:"provider"`
	Rank        int      `json:"rank"`
	Slug        string   `json:"slug"`
	Role        string   `json:"role"`
	Filling     *float64 `json:"filling"`
}

type modelSelectionLevelEntryJSON struct {
	Rank        int                           `json:"rank"`
	Slug        string                        `json:"slug"`
	Role        string                        `json:"role"`
	Saturated   bool                          `json:"saturated"`
	Explanation string                        `json:"explanation"`
	Candidates  []modelSelectionCandidateJSON `json:"candidates"`
	Model       *string                       `json:"model,omitempty"`
	Effort      *string                       `json:"effort,omitempty"`
	Tool        *string                       `json:"tool,omitempty"`
	ToolAccount *string                       `json:"tool_account,omitempty"`
	// Filling is present (possibly null) only when a choice exists: the
	// raw form keeps a nil reading as an explicit JSON null.
	Filling  json.RawMessage             `json:"filling,omitempty"`
	Choice   *modelSelectionChoiceJSON   `json:"choice,omitempty"`
	Fallback *modelSelectionFallbackJSON `json:"fallback,omitempty"`
}

func renderModelSelectionLevelEntry(lv app.ModelSelectionLevelView) modelSelectionLevelEntryJSON {
	candidates := make([]modelSelectionCandidateJSON, 0, len(lv.Candidates))
	for _, c := range lv.Candidates {
		candidates = append(candidates, modelSelectionCandidateJSON{
			Tool:        c.Tool,
			ModelID:     c.ModelID,
			Provider:    c.Provider,
			Rank:        c.Rank,
			DefaultRank: c.DefaultRank,
			ServesRanks: c.ServesRanks,
			Filling:     c.Filling,
			Saturated:   c.Saturated,
			Selected:    c.Selected,
			Eligible:    c.Eligible,
			Overridden:  c.Overridden,
			Reason:      c.Reason,
		})
	}
	entry := modelSelectionLevelEntryJSON{
		Rank:        lv.Rank,
		Slug:        lv.Slug,
		Role:        lv.Role,
		Saturated:   lv.Saturated,
		Explanation: lv.Explanation,
		Candidates:  candidates,
	}
	if lv.Choice != nil {
		model := lv.Choice.Model.LevelID()
		effort := lv.Choice.Model.Effort
		tool := lv.Choice.Model.Tool
		account := lv.Choice.Model.Account
		entry.Model = &model
		entry.Effort = &effort
		entry.Tool = &tool
		entry.ToolAccount = &account
		entry.Filling, _ = json.Marshal(lv.Choice.Filling)
		entry.Choice = &modelSelectionChoiceJSON{
			Model:    model,
			Effort:   effort,
			Tool:     tool,
			Provider: account,
			Rank:     lv.Choice.Model.Rank,
			Filling:  lv.Choice.Filling,
		}
	}
	if lv.Fallback != nil {
		fbRole := domain.LevelRoles[domain.LevelOfRank(lv.Fallback.Model.Rank)]
		entry.Fallback = &modelSelectionFallbackJSON{
			Model:       lv.Fallback.Model.LevelID(),
			Effort:      lv.Fallback.Model.Effort,
			Tool:        lv.Fallback.Model.Tool,
			ToolAccount: lv.Fallback.Model.Account,
			Provider:    lv.Fallback.Model.Account,
			Rank:        lv.Fallback.Model.Rank,
			Slug:        fbRole,
			Role:        fbRole,
			Filling:     lv.Fallback.Filling,
		}
	}
	return entry
}

// modelSelectionChoiceItemJSON is one stored per-level model choice (#838).
// ModelID "" means "no model at this level".
type modelSelectionChoiceItemJSON struct {
	Tool     string `json:"tool"`
	Provider string `json:"provider"`
	Rank     int    `json:"rank"`
	ModelID  string `json:"model_id"`
}

type modelSelectionViewJSON struct {
	ToolAccounts []toolAccountViewJSON                   `json:"tool_accounts"`
	Levels       map[string]modelSelectionLevelEntryJSON `json:"levels"`
	Tiers        []modelSelectionLevelEntryJSON          `json:"tiers"`
	Choices      []modelSelectionChoiceItemJSON          `json:"choices"`
}

func renderModelSelectionView(view app.ModelSelectionView) modelSelectionViewJSON {
	accounts := make([]toolAccountViewJSON, 0, len(view.Accounts))
	for _, a := range view.Accounts {
		accounts = append(accounts, toolAccountViewToJSON(a))
	}
	levels := make(map[string]modelSelectionLevelEntryJSON)
	tiers := make([]modelSelectionLevelEntryJSON, 0, len(view.Levels))
	for _, lv := range view.Levels {
		entry := renderModelSelectionLevelEntry(lv)
		tiers = append(tiers, entry)
		if len(accounts) > 0 {
			levels[strconv.Itoa(lv.Rank)] = entry
		}
	}
	choices := make([]modelSelectionChoiceItemJSON, 0, len(view.Choices))
	for _, c := range view.Choices {
		choices = append(choices, modelSelectionChoiceItemJSON{
			Tool:     c.Tool,
			Provider: c.Provider,
			Rank:     c.LevelRank,
			ModelID:  c.ModelID,
		})
	}
	return modelSelectionViewJSON{
		ToolAccounts: accounts,
		Levels:       levels,
		Tiers:        tiers,
		Choices:      choices,
	}
}

func (rt *Router) handleGetUIModelSelection(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	view, err := rt.deps.Orchestration.GetUIModelSelection(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, renderModelSelectionView(view))
}

func (rt *Router) handlePutUIModelSelectionLevels(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Choices []struct {
			Tool     string  `json:"tool"`
			Provider string  `json:"provider"`
			Rank     int     `json:"rank"`
			ModelID  *string `json:"model_id"`
		} `json:"choices"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	inputs := make([]app.LevelChoiceInput, 0, len(body.Choices))
	for _, c := range body.Choices {
		inputs = append(inputs, app.LevelChoiceInput{
			Tool:     c.Tool,
			Provider: c.Provider,
			Rank:     c.Rank,
			ModelID:  c.ModelID,
		})
	}
	view, err := rt.deps.Orchestration.SetUIModelSelectionLevels(r.Context(), actor, inputs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, renderModelSelectionView(view))
}

type listUIToolAccountsResponseJSON struct {
	ToolAccounts []toolAccountViewJSON `json:"tool_accounts"`
	Items        []toolAccountViewJSON `json:"items"`
}

func (rt *Router) handleListUIToolAccounts(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Orchestration.ListUIToolAccounts(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]toolAccountViewJSON, 0, len(list))
	for _, a := range list {
		items = append(items, toolAccountViewToJSON(a))
	}
	WriteJSON(w, http.StatusOK, listUIToolAccountsResponseJSON{ToolAccounts: items, Items: items})
}

type toolAccountSavedJSON struct {
	ID         int64             `json:"id"`
	Provider   string            `json:"provider"`
	Label      string            `json:"label"`
	Quotas     []quotaWindowJSON `json:"quotas"`
	NextReadAt any               `json:"next_read_at"`
	Error      any               `json:"error"`
}

type putToolAccountsResponseJSON struct {
	ToolAccounts []toolAccountSavedJSON `json:"tool_accounts"`
}

func (rt *Router) handleConnectorToolAccounts(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		ToolAccounts []struct {
			Provider      string            `json:"provider"`
			ProviderLabel string            `json:"provider_label"`
			Label         string            `json:"label"`
			Type          string            `json:"type"`
			BillingTier   string            `json:"billing_tier"`
			Tools         []string          `json:"tools"`
			Identifier    string            `json:"identifier"`
			State         string            `json:"state"`
			Plan          string            `json:"plan"`
			Reliability   string            `json:"reliability"`
			Error         string            `json:"error"`
			ErrorCode     string            `json:"error_code"`
			Deferred      bool              `json:"deferred"`
			Request       bool              `json:"request"`
			Contract      any               `json:"contract"`
			Present       json.RawMessage   `json:"present"`
			Missing       json.RawMessage   `json:"missing"`
			MissingCodes  map[string]string `json:"missing_codes"`
			Quotas        []struct {
				Scope       string   `json:"scope"`
				Window      string   `json:"window"`
				WindowName  string   `json:"window_name"`
				Utilization *float64 `json:"utilization"`
				ResetsAt    string   `json:"resets_at"`
			} `json:"quotas"`
		} `json:"tool_accounts"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]app.ConnectorToolAccountInput, 0, len(body.ToolAccounts))
	for _, ta := range body.ToolAccounts {
		item := app.ConnectorToolAccountInput{
			Provider:      ta.Provider,
			ProviderLabel: ta.ProviderLabel,
			Label:         ta.Label,
			Type:          ta.Type,
			BillingTier:   ta.BillingTier,
			Tools:         ta.Tools,
			Identifier:    ta.Identifier,
			State:         ta.State,
			Plan:          ta.Plan,
			Reliability:   ta.Reliability,
			Error:         ta.Error,
			ErrorCode:     ta.ErrorCode,
			Deferred:      ta.Deferred,
			Request:       ta.Request,
			Contract:      ta.Contract,
			MissingCodes:  ta.MissingCodes,
		}
		if len(ta.Present) > 0 {
			if err := json.Unmarshal(ta.Present, &item.Present); err != nil {
				WriteError(w, r, rt.deps.Logger, invalidRawJSONBodyError(err))
				return
			}
		}
		if len(ta.Missing) > 0 {
			if err := json.Unmarshal(ta.Missing, &item.Missing); err != nil {
				WriteError(w, r, rt.deps.Logger, invalidRawJSONBodyError(err))
				return
			}
		}
		qs := make([]app.ConnectorToolAccountQuotaInput, 0, len(ta.Quotas))
		for _, q := range ta.Quotas {
			win := strings.TrimSpace(q.Window)
			if win == "" {
				win = strings.TrimSpace(q.WindowName)
			}
			resetsAt, err := parseOptionalTimestamp(q.ResetsAt, "resets_at")
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			qs = append(qs, app.ConnectorToolAccountQuotaInput{
				Scope: q.Scope, Window: win, Utilization: q.Utilization, ResetsAt: resetsAt,
			})
		}
		item.Quotas = qs
		items = append(items, item)
	}
	saved, err := rt.deps.Orchestration.PutConnectorToolAccounts(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := make([]toolAccountSavedJSON, 0, len(saved))
	for _, s := range saved {
		qs := make([]quotaWindowJSON, 0, len(s.Quotas))
		for _, qw := range s.Quotas {
			qs = append(qs, quotaWindowToJSON(qw))
		}
		resp = append(resp, toolAccountSavedJSON{
			ID:         s.ID,
			Provider:   s.Provider,
			Label:      s.Label,
			Quotas:     qs,
			NextReadAt: nullableTime(s.NextReadAt),
			Error:      nullableString(s.Error),
		})
	}
	WriteJSON(w, http.StatusOK, putToolAccountsResponseJSON{ToolAccounts: resp})
}
