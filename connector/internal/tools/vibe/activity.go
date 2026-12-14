package vibe

// Turn state, activity, token accounting, and context fill level of a Mistral
// Vibe conversation.
//
// Each headless Vibe invocation counts its own usage (`export.json` /
// `meta.json`), so summing across turns yields cumulative token usage while
// `stats.context_tokens` (the prompt + completion tokens of the last LLM call)
// gives the true fill level for Odea's automatic handoff gauge.

import (
	"time"

	"agora/connector/internal/contract"
)

// tokens: persisted token total and latest context fill level of a conversation.
type tokens struct {
	Input     int64  `json:"input"`
	Output    int64  `json:"output"`
	CacheRead int64  `json:"cache_read"`
	Requests  int64  `json:"requests"`
	Turns     int64  `json:"turns"`
	Context   int64  `json:"context,omitempty"`
	ContextAt string `json:"context_at,omitempty"`
}

// addResult (pure): folds a finished turn's usage into the running total and
// updates the context fill level when known.
func addResult(t *tokens, r Result, at string) *tokens {
	if r.Steps == 0 && r.Usage.Input == 0 && r.Usage.Output == 0 && r.Context <= 0 {
		return t
	}
	if t == nil {
		t = &tokens{}
	}
	t.Input += r.Usage.Input
	t.Output += r.Usage.Output
	t.CacheRead += r.Usage.CacheRead
	t.Requests += r.Usage.Requests
	t.Turns++
	if r.Context > 0 {
		t.Context, t.ContextAt = r.Context, at
	}
	return t
}

// noteResult: records the Vibe session ID, model, and usage of a finished turn.
func (a *Agent) noteResult(c *conversation, r Result) {
	if r.Session != "" {
		a.attach(c, r.Session, "turn output")
	}
	if r.Steps == 0 && r.Usage.Input == 0 && r.Usage.Output == 0 && r.Context <= 0 && r.Model == "" {
		return
	}
	a.mu.Lock()
	c.Tokens = addResult(c.Tokens, r, nowISO())
	if r.Model != "" {
		c.TurnModel = r.Model
	} else if c.Model != "" {
		c.TurnModel = c.Model
	}
	a.mu.Unlock()
	a.persist()
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

// saidReply: what the log says of a turn's reply.
func (a *Agent) saidReply(c *conversation, text string) string {
	a.mu.Lock()
	since := c.TurnSince
	a.mu.Unlock()
	return contract.JournalReply(text, since, time.Now())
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

// ReadActivity: contract.ReadsActivity — working during a turn, idle between
// turns; `--auto-approve` answers tool approvals without blocking.
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
	if c == nil {
		return contract.Activity{}, false, nil
	}
	if a.turnBusy(c) {
		return contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: c.TurnSince}, true, nil
	}
	return contract.Activity{State: contract.ActivityIdle, Since: c.TurnEnd}, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadTokens: contract.ReadsTokens.
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
	if c == nil || c.Tokens == nil {
		return nil, nil
	}
	t := c.Tokens
	return &contract.Tokens{
		Input:        t.Input,
		Output:       t.Output,
		CacheRead:    t.CacheRead,
		Requests:     t.Requests,
		WithRequests: true,
	}, nil
}

func (a *Agent) ReadTokensCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadContext: contract.ReadsContext — true fill level from the last LLM call.
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	if c == nil || c.Tokens == nil || c.Tokens.Context <= 0 {
		a.mu.Unlock()
		return nil, nil
	}
	used, at := c.Tokens.Context, c.Tokens.ContextAt
	model := c.TurnModel
	if model == "" {
		model = c.Model
	}
	a.mu.Unlock()
	return &contract.Context{Used: used, Max: int64(a.windowOf(model)), At: at, Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadModel: contract.ReadsModel.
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
