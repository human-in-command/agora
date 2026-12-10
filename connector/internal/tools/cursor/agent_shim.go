package cursor

// `agora shim cursor-agent after-tool`: the CLI's postToolUse hook. Cursor waits
// for its answer before handing the tool's result back to the model: the messages
// waiting for the conversation enter the turn there, as `additional_context`.
// Without this hook (not confirmed, or removed), they wait for the end of the
// turn (agentDelivery.push).
//
// Only a turn the connector started speaks to it (turnKeyVar); a cursor-agent
// started inside that turn inherits the variable: its conversation differs, it
// takes nothing. Always exit code 0 and a JSON object on the output.

import (
	"fmt"
	"io"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/shim"
)

// turnKeyVar: in a turn's environment, the key of its Agora session.
const turnKeyVar = "AGORA_CURSOR_TURN"

// agentShimTimeout: the hook holds the turn while it waits.
const agentShimTimeout = 3 * time.Second

// Events: contract.Shim.
func (*Agent) Events() []string { return []string{"after-tool"} }

// Run: contract.Shim.
func (a *Agent) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	rendered := pyjson.New()
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errs, "agora shim %s %s : %T : %v\n", AgentTool, evt, r, r)
			rendered, code = pyjson.New(), 0
		}
		shim.Say(output, pyjson.Dumps(rendered, -1))
	}()
	env := shim.EnvMap(environ)
	key := strings.TrimSpace(env[turnKeyVar])
	conv := conversationOf(shim.JSONInput(stdin))
	if evt != "after-tool" || !ConversationRe.MatchString(key) || conv == "" || env["AGORA_OFF"] == "1" {
		return 0
	}
	resp := svc.Send(contract.SignalCursorShim, contract.Signal{Tool: AgentTool, Key: key, Source: conv}, agentShimTimeout, false)
	if resp == nil {
		return 0
	}
	if t := strings.TrimSpace(shim.String(resp["messages"])); t != "" {
		rendered = pyjson.O("additional_context", t)
	}
	return 0
}

// Signals: contract.ExtraSignals — the local signal of the hook above.
func (a *Agent) Signals(contract.RepositoryChecker, []contract.Tool) map[string]contract.SignalFunc {
	return map[string]contract.SignalFunc{contract.SignalCursorShim: a.shimSignal}
}

func (a *Agent) shimSignal(raw any, _ int, _ bool) (*pyjson.Object, error) {
	m, _ := raw.(map[string]any)
	text := a.betweenTools(strings.TrimSpace(pyjson.Str(m["key"])), strings.TrimSpace(pyjson.Str(m["source"])))
	return pyjson.O("code", grammar.OK, "output", "", "messages", text), nil
}

// betweenTools: a tool of the turn in progress of this session has just
// finished. The messages that started the turn have been read (the model acted
// on them): acknowledged now. Returns those waiting since, acknowledged too
// ("": none).
func (a *Agent) betweenTools(key, conv string) string {
	if !ConversationRe.MatchString(conv) {
		return ""
	}
	a.mu.Lock()
	c := a.convs[key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return ""
	}
	a.mu.Unlock()
	current := a.conversationOf(c)
	if current == "" {
		a.attach(c, conv, "turn hook")
		current = conv
	}
	if conv != current {
		return ""
	}
	a.mu.Lock()
	// turnBusy: a hook later than its turn must take nothing, nobody would read it.
	if !a.turnBusy(c) {
		a.mu.Unlock()
		return ""
	}
	var carried []string
	if c.Persisted != nil {
		carried, c.Persisted.Messages = c.Persisted.Messages, nil
	}
	a.mu.Unlock()
	a.acknowledgeMessages(c, carried)
	l, ok := a.deliveries.ByKey(key).(*agentDelivery)
	if !ok {
		return ""
	}
	return l.takeInTurn(c)
}

// takeInTurn: the waiting messages that fit, out of the queue and entered; the
// text to slip into the turn.
func (l *agentDelivery) takeInTurn(c *conversation) string {
	a := l.tool
	a.mu.Lock()
	name := c.Code
	if name == "" {
		name = fmt.Sprint(c.SID)
	}
	a.mu.Unlock()
	l.mu.Lock()
	if l.closed || len(l.file) == 0 {
		l.mu.Unlock()
		return ""
	}
	batch, rest, note := batchThatFits(l.file, batchBudget(a.goos), a.goos)
	l.file = rest
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
		if e.id != "" {
			l.entered = append(l.entered, e.id)
		}
	}
	l.mu.Unlock()
	if note != "" {
		a.journal("conversation %s : %s", l.key, note)
	}
	a.journal("conversation %s: %d message(s) delivered during the turn (postToolUse hook)", l.key, len(batch))
	return strings.Join(parts, "\n\n")
}

var (
	_ contract.Shim         = (*Agent)(nil)
	_ contract.ExtraSignals = (*Agent)(nil)
)
