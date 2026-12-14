package cursor

// `odea shim cursor-agent <event>`: the CLI's hooks. `start` (sessionStart) notes
// the conversation of the turn. `after-tool` (postToolUse): Cursor waits
// for its answer before handing the tool's result back to the model: the messages
// waiting for the conversation enter the turn there, as `additional_context`.
// Without this hook (not confirmed, or removed), they wait for the end of the
// turn (agentDelivery.push).
//
// The hook confirms what it gave Cursor; unconfirmed messages are delivered again.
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

// turnKeyVar: in a turn's environment, the key of its Odea session.
const turnKeyVar = "ODEA_CURSOR_TURN"

// agentShimTimeout: the hook holds the turn while it waits.
const agentShimTimeout = 3 * time.Second

// Events: contract.Shim.
func (*Agent) Events() []string { return []string{"start", "after-tool"} }

// Run: contract.Shim.
func (a *Agent) Run(evt string, stdin []byte, environ []string, svc contract.ShimService, output, errs io.Writer) (code int) {
	said := false
	say := func(o *pyjson.Object) error {
		said = true
		_, err := fmt.Fprintln(output, pyjson.Dumps(o, -1))
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(errs, "odea shim %s %s : %T : %v\n", AgentTool, evt, r, r)
			code = 0
		}
		if !said {
			_ = say(pyjson.New())
		}
	}()
	env := shim.EnvMap(environ)
	conv := conversationOf(shim.JSONInput(stdin))
	if conv == "" || env["ODEA_OFF"] == "1" {
		return 0
	}
	if evt == "start" {
		// The turn's own sessionStart comes before any of its tools: noted first,
		// it wins over a cursor-agent the turn starts later (attachment.go).
		if job := strings.TrimSpace(env["ODEA_CURSOR_JOB"]); jobRe.MatchString(job) {
			if _, err := noteAttachment(a.attachments, job, conv); err != nil {
				svc.Log("cursor-agent: spawn " + job + ": conversation not recorded (" + err.Error() + ")")
			}
		}
		return 0
	}
	key := strings.TrimSpace(env[turnKeyVar])
	if evt != "after-tool" || !ConversationRe.MatchString(key) {
		return 0
	}
	sig := contract.Signal{Tool: AgentTool, Key: key, Source: conv}
	resp := svc.Send(contract.SignalCursorShim, sig, agentShimTimeout, false)
	if resp == nil {
		return 0
	}
	t := strings.TrimSpace(shim.String(resp["messages"]))
	if t == "" {
		return 0
	}
	// Read only once Cursor was given them: said here, then confirmed. Without
	// this confirmation the connector delivers them again.
	if say(pyjson.O("additional_context", t)) == nil {
		sig.Name = shim.String(resp["hand"])
		svc.Send(contract.SignalCursorShim, sig, agentShimTimeout, false)
	}
	return 0
}

// Signals: contract.ExtraSignals — the local signal of the hook above.
func (a *Agent) Signals(contract.RepositoryChecker, []contract.Tool) map[string]contract.SignalFunc {
	return map[string]contract.SignalFunc{contract.SignalCursorShim: a.shimSignal}
}

func (a *Agent) shimSignal(raw any, _ int, _ bool) (*pyjson.Object, error) {
	m, _ := raw.(map[string]any)
	key, _ := m["key"].(string)
	conv, _ := m["source"].(string)
	if hand, _ := m["name"].(string); hand != "" {
		if l, ok := a.deliveries.ByKey(key).(*agentDelivery); ok {
			l.confirm(hand)
		}
		return pyjson.O("code", grammar.OK, "output", ""), nil
	}
	text, hand := a.betweenTools(key, conv)
	return pyjson.O("code", grammar.OK, "output", "", "messages", text, "hand", hand), nil
}

// betweenTools: a tool of the turn in progress of this session has just
// finished. The messages that started the turn have been read (the model acted
// on them): acknowledged now. Returns those waiting since ("": none), and the
// name under which the hook confirms them.
func (a *Agent) betweenTools(key, conv string) (text, hand string) {
	if !ConversationRe.MatchString(conv) {
		return "", ""
	}
	a.mu.Lock()
	c := a.convs[key]
	if c == nil || c.Terminated {
		a.mu.Unlock()
		return "", ""
	}
	a.mu.Unlock()
	// Not known yet: nothing is attached here, a cursor-agent started by the turn
	// may call first.
	if conv != a.conversationOf(c) {
		return "", ""
	}
	a.mu.Lock()
	// turnBusy: a hook later than its turn must take nothing, nobody would read it.
	if !a.turnBusy(c) {
		a.mu.Unlock()
		return "", ""
	}
	var carried []string
	if c.Persisted != nil {
		carried, c.Persisted.Messages = c.Persisted.Messages, nil
	}
	a.mu.Unlock()
	a.acknowledgeMessages(c, carried)
	l, ok := a.deliveries.ByKey(key).(*agentDelivery)
	if !ok {
		return "", ""
	}
	return l.takeInTurn(c)
}

// handedBatch: messages given to the hook, entered once it confirms them.
type handedBatch struct {
	name  string
	at    time.Time
	batch []entry
}

// confirmWait: beyond it, a batch the hook did not confirm goes back to the
// queue. Longer than the hook's two calls: rather a message twice than lost.
var confirmWait = 3 * agentShimTimeout

// takeInTurn: the waiting messages that fit, out of the queue and handed to the
// hook: the text to slip into the turn, and the name of the batch.
func (l *agentDelivery) takeInTurn(c *conversation) (text, hand string) {
	a := l.tool
	a.mu.Lock()
	name := c.Code
	if name == "" {
		name = fmt.Sprint(c.SID)
	}
	a.mu.Unlock()
	l.mu.Lock()
	l.reclaimLocked(time.Now())
	if l.closed || len(l.file) == 0 {
		l.mu.Unlock()
		return "", ""
	}
	batch, rest, note := batchThatFits(l.file, batchBudget(a.goos), a.goos)
	l.file = rest
	parts := []string{batchHeader(name)}
	for _, e := range batch {
		parts = append(parts, e.text)
	}
	l.hands++
	hand = fmt.Sprintf("%d-%d", time.Now().UnixNano(), l.hands)
	l.handed = append(l.handed, handedBatch{hand, time.Now(), batch})
	l.mu.Unlock()
	time.AfterFunc(confirmWait, l.push)
	if note != "" {
		a.journal("conversation %s : %s", l.key, note)
	}
	return strings.Join(parts, "\n\n"), hand
}

// confirm: the hook gave this batch to Cursor: its messages have entered. A
// batch already taken back is ignored: it goes out again.
func (l *agentDelivery) confirm(hand string) {
	l.mu.Lock()
	n := -1
	for i, h := range l.handed {
		if h.name == hand {
			n = i
		}
	}
	if n < 0 {
		l.mu.Unlock()
		return
	}
	batch := l.handed[n].batch
	l.handed = append(l.handed[:n], l.handed[n+1:]...)
	for _, e := range batch {
		if e.id != "" {
			l.entered = append(l.entered, e.id)
		}
	}
	l.mu.Unlock()
	l.tool.journal("conversation %s: %d message(s) delivered during the turn (postToolUse hook)", l.key, len(batch))
}

// reclaimLocked: the batches never confirmed, back at the head of the queue.
func (l *agentDelivery) reclaimLocked(now time.Time) {
	var waiting []handedBatch
	var back []entry
	for _, h := range l.handed {
		if now.Sub(h.at) >= confirmWait {
			back = append(back, h.batch...)
		} else {
			waiting = append(waiting, h)
		}
	}
	l.handed = waiting
	if len(back) > 0 {
		l.file = append(back, l.file...)
	}
}

var (
	_ contract.Shim         = (*Agent)(nil)
	_ contract.ExtraSignals = (*Agent)(nil)
)
