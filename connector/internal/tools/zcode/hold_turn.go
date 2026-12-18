package zcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/incidents"
)

// sendHold: a turn through the conversation's live engine.
func (z *ZCode) sendHold(r *launchedConversation, text string) error {
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	z.holding.mu.Unlock()
	if mt == nil {
		return errors.New("no engine running")
	}
	return mt.send(r.Key, text)
}

// follow: route the turn ends to their senders.
func (mt *heldEngine) follow() {
	for ev := range mt.m.Events() {
		if ev.Type != "turn.completed" && ev.Type != "turn.failed" {
			continue
		}
		verdict := "ok"
		if ev.Type == "turn.failed" {
			// the payload of the failed turn often carries the cause (the exhausted plan): it
			// follows the verdict.
			b, _ := json.Marshal(ev.Payload)
			verdict = "echec " + string(b)
		}
		if ev.Type == "turn.completed" && emptyTurn(ev.Payload) {
			// The engine reported a clean end, but nothing was produced: no
			// assistant text and no model usage. Delivering that as a success
			// would drop the messages silently, so it is a (retryable) failure.
			msg := "empty turn: the engine ended the turn with no assistant output and zero model usage"
			incidents.Report(incidents.Incident{
				Kind:        incidents.KindEmptyTurn,
				Severity:    incidents.SeverityWarning,
				SessionCode: ev.SessionID,
				Tool:        "zcode",
				Message:     msg,
				Details:     map[string]any{"event": ev.Type},
			})
			b, _ := json.Marshal(map[string]any{"error": map[string]any{
				"message":   msg,
				"retryable": true}})
			verdict = "echec " + string(b)
		}
		mt.resolve(ev.SessionID, verdict)
	}
}

// emptyTurn: does a turn.completed payload describe a turn that produced nothing?
// Only an explicit empty "response" with a zero or missing "tokenCount" counts; a
// payload without a "response" field says nothing and is never judged empty, and a
// turn that consumed tokens (tool calls only, for instance) did work.
func emptyTurn(payload map[string]any) bool {
	resp, ok := payload["response"]
	if !ok {
		return false
	}
	if s, isStr := resp.(string); resp != nil && (!isStr || strings.TrimSpace(s) != "") {
		return false
	}
	switch n := payload["tokenCount"].(type) {
	case nil:
		return true
	case float64:
		return n == 0
	case int:
		return n == 0
	case int64:
		return n == 0
	case json.Number:
		f, err := n.Float64()
		return err == nil && f == 0
	}
	return false
}

// send: a turn through the live engine, its end awaited by event. The watcher is
// set BEFORE the send (a short turn may end before the send returns — its end would
// be lost). We wait AS LONG AS THE ENGINE LIVES: a real turn lasts 10 to 40 minutes
// (from an expert review) — a fixed delay would recreate duplicate turns. The error
// of a failed turn carries the payload of turn.failed and what the engine's standard
// error gained during the turn (the plan's 429 — never an old error left in the
// buffer).
func (mt *heldEngine) send(session, text string) error {
	wait, err := mt.setTurn(session, text)
	if err != nil {
		return err
	}
	return wait()
}

// setTurn: the turn set in the engine (watcher then session/send); returns what is
// needed to wait for its end. The spawn only waits for the send to be accepted — the
// end of the first turn (10 to 40 min) is awaited in the background, the action is
// reported as soon as the conversation is created.
func (mt *heldEngine) setTurn(session, text string) (func() error, error) {
	before := mt.m.LastError()
	ch := make(chan string, 1)
	mt.mu.Lock()
	mt.ends[session] = ch
	mt.mu.Unlock()
	if _, err := mt.m.Call(context.Background(), "session/send", map[string]any{
		"sessionId": session, "content": text}); err != nil {
		mt.mu.Lock()
		delete(mt.ends, session)
		mt.mu.Unlock()
		return nil, fmt.Errorf("%w %s", err, newFrom(before, mt.m.LastError()))
	}
	return func() error {
		for {
			select {
			case v := <-ch:
				if v != "ok" {
					payload := map[string]any{}
					_ = json.Unmarshal([]byte(strings.TrimPrefix(v, "echec ")), &payload)
					return &errTurn{payload: payload,
						stderr: newFrom(before, mt.m.LastError())}
				}
				return nil
			case <-time.After(30 * time.Second):
				if !mt.m.Alive() {
					mt.mu.Lock()
					delete(mt.ends, session)
					mt.mu.Unlock()
					return errors.New("engine exited mid-turn")
				}
			}
		}
	}, nil
}

// closeIfUseless: cut the engine of a directory when no active conversation uses it
// any more ("zero orphan" criterion). Test `!r.Terminated && !r.Abandoned` and not
// `r.Hold` alone, since `holdFailure` and `waitTurnEnd` temporarily set
// `r.Hold = false` during the pause before retrying a conversation that is still
// alive. The detached engine cuts through its relay, and its entry leaves the
// registry.
func (z *ZCode) closeIfUseless(folder string) {
	z.lmu.Lock()
	stillThere := false
	for _, r := range z.launchedList {
		if r != nil && !r.Terminated && !r.Abandoned && r.Folder == folder {
			stillThere = true
			break
		}
	}
	z.lmu.Unlock()
	if stillThere {
		return
	}
	z.holding.mu.Lock()
	mt, ok := z.holding.byFolder[folder]
	if ok {
		delete(z.holding.byFolder, folder)
	}
	z.holding.mu.Unlock()
	if ok {
		mt.m.Close()
		z.removeEngine(folder)
		z.journal("engine for %s stopped: no held conversations left", folder)
	}
}
