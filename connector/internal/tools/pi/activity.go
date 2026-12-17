package pi

// Turn state, activity, token accounting, and context fill of a Pi conversation.
//
// All readings come from what Pi writes: the session file (cumulative usage
// of the assistant messages and usage entries; the last valid assistant usage's
// totalTokens for the fill level — Pi's own calculateContextTokens formula) and
// the turn's event stream (busy, last tool). Nothing is estimated.

import (
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// tokens: persisted totals and latest context fill level of a conversation.
type tokens struct {
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
	Requests   int64  `json:"requests"`
	Context    int64  `json:"context,omitempty"`
	ContextAt  string `json:"context_at,omitempty"`
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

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
// last tool Pi reported, from the turn's event stream), idle between turns.
// Pi asks no per-tool approval, so no waiting state exists.
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil {
		a.Mu.Unlock()
		return contract.Activity{}, false, nil
	}
	if turnspine.TurnBusy(a, c) {
		detail := contract.Truncate(c.LastTool, contract.MaxActivityDetail)
		act := contract.Activity{State: contract.ActivityWorking, Detail: detail, Since: c.TurnSince}
		a.Mu.Unlock()
		return act, true, nil
	}
	act := contract.Activity{State: contract.ActivityIdle, Since: c.TurnEnd}
	a.Mu.Unlock()
	return act, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadTokens: contract.ReadsTokens — cumulative counters of the session file.
// `input` is the fresh input only: Pi reports the cached tokens apart, in
// `cacheRead` (verified on recorded output), never inside `input`.
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil {
		return nil, nil
	}
	t := c.Tokens
	return &contract.Tokens{
		Input:        t.Input,
		Output:       t.Output,
		CacheRead:    t.CacheRead,
		CacheWrite:   t.CacheWrite,
		Requests:     t.Requests,
		WithRequests: true,
	}, nil
}

func (a *Agent) ReadTokensCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadContext: contract.ReadsContext — the fill level at the last LLM call
// (last valid assistant usage totalTokens), the window from the model catalog.
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.Mu.Unlock()
		return nil, nil
	}
	used, at := c.Tokens.Context, c.Tokens.ContextAt
	model := c.TurnModel
	if model == "" {
		model = c.Model
	}
	a.Mu.Unlock()
	return &contract.Context{Used: used, Max: int64(a.windowOf(model)), At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel — `provider/modelId` as the session file's
// model_change / assistant messages report it.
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
