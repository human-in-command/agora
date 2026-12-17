package grok

// Turn state, activity, token totals, and context fill level of a Grok Build
// conversation. Tokens sum all per-response `usage` events across turns;
// context tracks the last `usage` event's total (real fill level).

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

type tokens struct {
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
	Requests   int64  `json:"requests"`
	Turns      int64  `json:"turns"`
	Context    int64  `json:"context,omitempty"`
	ContextAt  string `json:"context_at,omitempty"`
}

func addResult(t *tokens, r Result, at string) *tokens {
	if r.Steps == 0 {
		return t
	}
	if t == nil {
		t = &tokens{}
	}
	t.Input += r.Usage.Input
	t.Output += r.Usage.Output
	t.CacheRead += r.Usage.CacheRead
	t.CacheWrite += r.Usage.CacheWrite
	t.Requests += r.Usage.Requests
	t.Turns++
	if r.Context > 0 {
		t.Context, t.ContextAt = r.Context, at
	}
	return t
}

func (a *Agent) noteResult(c *conversation, r Result) {
	if r.Session != "" {
		a.attach(c, r.Session, "turn output")
	} else if r.HasEvents && c.SessionUUID != "" {
		a.attach(c, c.SessionUUID, "identifier set at spawn")
	}
	if r.Steps == 0 {
		return
	}
	a.Mu.Lock()
	c.Tokens = addResult(c.Tokens, r, turnspine.NowISO())
	if r.Model != "" {
		c.TurnModel = r.Model
	} else if c.Model != "" {
		c.TurnModel = c.Model
	}
	a.Mu.Unlock()
	a.Persist()
}

// saidReply: what the log says of a turn's reply.
func (a *Agent) saidReply(c *conversation, text string) string {
	a.Mu.Lock()
	since := c.SpineTurnSince()
	a.Mu.Unlock()
	return contract.JournalReply(text, since, a.clock())
}

// ReadTurnState: contract.ReadsTurnState.
func (a *Agent) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	a.Mu.Unlock()
	if c == nil {
		return false, false, nil
	}
	a.reconcileTurn(c)
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.turnBusy(c), true, nil
}

func (a *Agent) ReadTurnStateCondition(s *contract.LocalSession) string {
	return a.followedCondition(s)
}

// ReadActivity: contract.ReadsActivity.
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil {
		return contract.Activity{}, false, nil
	}
	if a.turnBusy(c) {
		return contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: c.SpineTurnSince()}, true, nil
	}
	return contract.Activity{State: contract.ActivityIdle, Since: c.TurnEnd}, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadTokens: contract.ReadsTokens.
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

// ReadContext: contract.ReadsContext — fill level of the last `usage` event.
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.Mu.Unlock()
		return nil, nil
	}
	used, at, model := c.Tokens.Context, c.Tokens.ContextAt, c.TurnModel
	if model == "" {
		model = c.Model
	}
	a.Mu.Unlock()
	// windowOf may wait on `grok models` (up to 30 s): never under the adapter
	// lock, the whole adapter would freeze meanwhile.
	window := a.windowOfFn
	if window == nil {
		window = a.windowOf
	}
	return &contract.Context{Used: used, Max: int64(window(model)), At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel.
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
