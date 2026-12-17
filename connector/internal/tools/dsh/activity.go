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
)

// tokens: persisted totals and latest context fill of a conversation.
type tokens struct {
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
	// Context: the fill level (contextPressure.pressureTokens); Window: the
	// model's context window (contextPressure.contextWindow).
	Context   int64  `json:"context,omitempty"`
	Window    int64  `json:"window,omitempty"`
	ContextAt string `json:"context_at,omitempty"`
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

// saidReply: what the log says of a turn's reply.
func (a *Agent) saidReply(c *conversation, text string) string {
	a.mu.Lock()
	since := c.TurnSince
	a.mu.Unlock()
	return contract.JournalReply(text, since, time.Now())
}

// shortSheet: the short welcome sheet of the session, "" if unreachable.
func (a *Agent) shortSheet(sid int64) string {
	a.mu.Lock()
	read := a.sheet
	a.mu.Unlock()
	if read == nil || sid <= 0 {
		return ""
	}
	t, err := read(sid, true)
	if err != nil {
		a.journal("session %d: short sheet unreachable (%v)", sid, err)
		return ""
	}
	return strings.TrimSpace(t)
}

// ReadTurnState: contract.ReadsTurnState.
func (a *Agent) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil {
		return false, false, nil
	}
	a.reconcileTurn(c)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turnBusy(c), true, nil
}

func (a *Agent) ReadTurnStateCondition(s *contract.LocalSession) string {
	return a.followedCondition(s)
}

// ReadActivity: contract.ReadsActivity — working during a turn (detail: the
// last status phase or tool of the event stream), idle between turns. Headless
// approvals fail closed, so no waiting state exists.
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	if c == nil {
		a.mu.Unlock()
		return contract.Activity{}, false, nil
	}
	if a.turnBusy(c) {
		detail := c.LastPhase
		if detail == "" {
			detail = c.LastTool
		}
		act := contract.Activity{State: contract.ActivityWorking,
			Detail: contract.Truncate(detail, contract.MaxActivityDetail), Since: c.TurnSince}
		a.mu.Unlock()
		return act, true, nil
	}
	act := contract.Activity{State: contract.ActivityIdle, Since: c.TurnEnd}
	a.mu.Unlock()
	return act, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadTokens: contract.ReadsTokens — cumulative counters of the projection
// file. dsh reports no request counter: WithRequests false (declared missing).
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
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
	a.mu.Lock()
	c := a.convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.mu.Unlock()
		return nil, nil
	}
	used, window, at := c.Tokens.Context, c.Tokens.Window, c.Tokens.ContextAt
	a.mu.Unlock()
	if window <= 0 {
		window = 0
	}
	return &contract.Context{Used: used, Max: window, At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel — `provider/model` as the projection file's
// modelSelection.lastUsed reports it (fallback: the requested model).
func (a *Agent) ReadModel(s *contract.LocalSession) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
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
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.convs[s.Key] == nil {
		return "conversation not spawned by this connector"
	}
	return ""
}
