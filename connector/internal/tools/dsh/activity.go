package dsh

// Turn state, activity, token accounting, and context fill of a dsh
// conversation.
//
// All readings come from what dsh writes: the projection file (cumulative
// tokenUsage.totals; contextPressure for the fill level and the window;
// modelSelection.lastUsed for the model) and the turn's event stream (busy,
// last status phase / tool). Nothing is estimated; a reading dsh does not
// carry (the request counter) is declared missing (WithRequests false).

import (
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// tokens: persisted totals and latest context fill of a conversation.
type tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	// Context: the fill level (contextPressure.pressureTokens); Window: the
	// model's context window (contextPressure.contextWindow).
	Context   int64  `json:"context,omitempty"`
	Window    int64  `json:"window,omitempty"`
	ContextAt string `json:"context_at,omitempty"`
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

// shortSheet: the short welcome sheet of the session, "" if unreachable.
func (a *Agent) shortSheet(sid int64) string {
	a.Mu.Lock()
	read := a.sheet
	a.Mu.Unlock()
	if read == nil || sid <= 0 {
		return ""
	}
	t, err := read(sid, true)
	if err != nil {
		a.SpineJournal("session %d: short sheet unreachable (%v)", sid, err)
		return ""
	}
	return strings.TrimSpace(t)
}

// ReadTurnState: contract.ReadsTurnState.
func (a *Agent) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	a.Mu.Unlock()
	if c == nil {
		return false, false, nil
	}
	turnspine.ReconcileTurn(a, c)
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return turnspine.TurnBusy(a, c), true, nil
}

func (a *Agent) ReadTurnStateCondition(s *contract.LocalSession) string {
	return a.followedCondition(s)
}

// ReadActivity: contract.ReadsActivity — working during a turn (detail: the
// last status phase or tool of the event stream), idle between turns. Headless
// approvals fail closed, so no waiting state exists.
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil {
		a.Mu.Unlock()
		return contract.Activity{}, false, nil
	}
	if turnspine.TurnBusy(a, c) {
		detail := c.LastPhase
		if detail == "" {
			detail = c.LastTool
		}
		act := contract.Activity{State: contract.ActivityWorking,
			Detail: contract.Truncate(detail, contract.MaxActivityDetail), Since: c.TurnSince}
		a.Mu.Unlock()
		return act, true, nil
	}
	act := contract.Activity{State: contract.ActivityIdle, Since: c.TurnEnd}
	a.Mu.Unlock()
	return act, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadTokens: contract.ReadsTokens — cumulative counters of the projection
// file. dsh reports no request counter: WithRequests false (declared missing).
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil {
		return nil, nil
	}
	t := c.Tokens
	return &contract.Tokens{
		Input:      t.Input,
		Output:     t.Output,
		CacheRead:  t.CacheRead,
		CacheWrite: t.CacheWrite,
	}, nil
}

func (a *Agent) ReadTokensCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadContext: contract.ReadsContext — the fill level and the window of the
// projection file's contextPressure (provider-reported, never estimated).
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.Mu.Unlock()
		return nil, nil
	}
	used, window, at := c.Tokens.Context, c.Tokens.Window, c.Tokens.ContextAt
	a.Mu.Unlock()
	if window <= 0 {
		window = 0
	}
	return &contract.Context{Used: used, Max: window, At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel — `provider/model` as the projection file's
// modelSelection.lastUsed reports it (fallback: the requested model).
func (a *Agent) ReadModel(s *contract.LocalSession) (string, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil {
		return "", nil
	}
	if c.TurnModel != "" {
		return c.TurnModel, nil
	}
	return c.Model, nil
}

func (a *Agent) ReadModelCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

func (a *Agent) followedCondition(s *contract.LocalSession) string {
	if s == nil {
		return "unreadable session"
	}
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if a.Convs[s.Key] == nil {
		return "conversation not spawned by this connector"
	}
	return ""
}
