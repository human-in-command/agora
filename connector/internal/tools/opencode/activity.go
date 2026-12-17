package opencode

// The turn state, activity, tokens and context of an OpenCode conversation. The
// connector starts each turn itself: it knows whether it is running. The tokens
// are the `step_finish` usage of each turn, summed over the conversation; the
// context is the total of the last step, which is a real fill level: each step
// is one model call that sends the whole conversation (measured: a resumed turn
// reads the previous turn back from the cache).

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// tokens: the persisted total of a conversation.
type tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Requests   int64 `json:"requests"`
	Turns      int64 `json:"turns"`
	// Context: the size of the context after the last step, and ContextAt the
	// moment it was read.
	Context   int64  `json:"context,omitempty"`
	ContextAt string `json:"context_at,omitempty"`
}

// addResult (pure): the usage of a finished turn added to the total; the
// context follows the last step. A turn without a step leaves everything as is.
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

// noteResult: the session and usage of a finished turn, persisted.
func (a *Agent) noteResult(c *conversation, r Result) {
	if r.Session != "" {
		a.attach(c, r.Session, "turn output")
	}
	if r.Steps == 0 {
		return
	}
	a.Mu.Lock()
	c.Tokens = addResult(c.Tokens, r, turnspine.NowISO())
	if m := c.Model; m != "" {
		c.TurnModel = m
	}
	a.Mu.Unlock()
	a.persist()
}

func nowISO() string { return turnspine.NowISO() }

// saidReply: what the log says of a turn's reply.
func (a *Agent) saidReply(c *conversation, text string) string {
	return turnspine.Reply(&a.Core, c, turnspine.Facts{Text: text})
}

// ReadTurnState: contract.ReadsTurnState — a turn started by the connector is
// still running. Each reading first reconciles a re-adopted turn whose end would
// have been lost.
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

// ReadActivity: contract.ReadsActivity — working during a turn, idle between
// two. No permission wait: `--auto` answers them.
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

// ReadTokens: contract.ReadsTokens — the total of the finished turns, model
// calls included (one per step).
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil {
		return nil, nil
	}
	t := c.Tokens
	return &contract.Tokens{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite,
		Requests: t.Requests, WithRequests: true}, nil
}

func (a *Agent) ReadTokensCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadContext: contract.ReadsContext — the fill level after the last step,
// against the window the catalog gives for the served model (0: unknown, the
// gauge takes the one Odea declares).
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.Mu.Lock()
	c := a.Convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.Mu.Unlock()
		return nil, nil
	}
	used, at, model := c.Tokens.Context, c.Tokens.ContextAt, c.Model
	a.Mu.Unlock()
	return &contract.Context{Used: used, Max: int64(a.windowOf(model)), At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel — the model of the spawn, served on each turn.
func (a *Agent) ReadModel(s *contract.LocalSession) (string, error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	c := a.Convs[s.Key]
	if c == nil {
		return "", nil
	}
	if m := c.TurnModel; m != "" {
		return m, nil
	}
	return c.Model, nil
}

func (a *Agent) ReadModelCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// followedCondition: the session is a conversation spawned by this connector.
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
