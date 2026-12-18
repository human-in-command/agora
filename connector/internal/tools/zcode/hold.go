package zcode

// Holding a conversation through the sentinel.
//
// A "held" conversation lives in an ENGINE (app-server) that the machine keeps open:
// its turns go through session/send, their ends arrive by event — no more throwaway
// process per message. The engine is shared per workspace; sessions are resumed there
// (resume) after a restart of the machine.
//
// THE ZCode mode (a deliberate decision: no more setting, holding everywhere).
//
// A FAILURE IS VISIBLE (a deliberate decision: no former mode kept "just in case"):
// the slightest break in the chain (engine dead, account push refused, turn failed)
// puts the messages back into the box, is logged — and for a spawn without a
// conversation, reported on the action — then retries THE HOLDING after the pause.
// Never a switch to another mode.
//
// THE AUTO RESUME: on a RESUMABLE failure — provider stream cut (the engine's
// "retryable"), engine gone in the middle of a turn — neither the conversation is
// closed nor its engine cut: when the pause expires (backoff 15 s → 1 min → 5 min),
// the wake-up restarts the engine (session/resume: the same conversation) and replays
// the undelivered messages — the promise of the log is kept. BOUNDED: beyond
// maxResumeAttempts resumes, or on a failure that does not want one (auth,
// configuration), the conversation is abandoned to the operator — its reason given to
// the deliverer through the polling, which detaches the session with it: the thread
// sees it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/incidents"
	"agora/connector/internal/machine"
	"agora/connector/internal/zcodevault"
)

// EngineHold: what the holding asks of an engine (the client satisfies it; tests
// build a fake).
type EngineHold interface {
	Call(ctx context.Context, method string, params map[string]any) (map[string]any, error)
	Events() <-chan Event
	LastError() string
	Close()
	Alive() bool
}

// engineMaker: start an engine (injected for tests).
type engineMaker func(SentinelConfig) (EngineHold, error)

type heldEngine struct {
	m        EngineHold
	mu       sync.Mutex
	ends     map[string]chan string // session → end-of-turn channel ("ok", or "echec <payload>")
	detached bool                   // held by a relay outside the service group
}

// resolve: the end of a session's turn, delivered to its watcher — or nobody waits
// for it (the entry goes anyway: no more zombie).
func (mt *heldEngine) resolve(session, verdict string) {
	mt.mu.Lock()
	ch := mt.ends[session]
	delete(mt.ends, session)
	mt.mu.Unlock()
	if ch != nil {
		ch <- verdict
	}
}

// The holding lives on the ZCode tool.
type holding struct {
	mu       sync.Mutex
	byFolder map[string]*heldEngine
	build    engineMaker
	// offService: run a command outside the service group (a systemd scope; injected for
	// tests, nil: never a detached relay).
	offService func(cmd []string, unit string) []string
	// activeScopes: the active systemd scopes of a prefix (to report orphans at resume;
	// nil: never, as in tests).
	activeScopes func(prefix string) []machine.ActiveScope
}

// startHold: (re)put a conversation into its engine. Returns the engine, or an
// error — the caller says it (holdFailure) and will retry.
func (z *ZCode) startHold(r *launchedConversation) (*heldEngine, string, error) {
	mt, err := z.engineOf(r.Folder)
	if err != nil {
		return nil, "moteur", err
	}
	m := mt.m
	// the spawn mode (yolo by default) is set at creation AND at each resume. Without
	// it, ZCode creates the session in "build": each tool asks for an approval through
	// the interaction/requestPermission callback, which the sentinel cannot give
	// (-32601 -> "Permission request failed"). An adopted conversation without a known
	// mode (empty r.Mode) keeps its own.
	mode := r.Mode
	if r.Key != "" {
		if _, err := m.Call(context.Background(), "session/resume",
			map[string]any{"sessionId": r.Key}); err != nil {
			return nil, "resume", err
		}
		if mode != "" {
			if _, err := m.Call(context.Background(), "session/setMode",
				map[string]any{"sessionId": r.Key, "mode": mode}); err != nil {
				return nil, "mode", err
			}
		}
	} else {
		mode = ModeOf(mode)
		creation := map[string]any{
			"workspace": map[string]any{"workspaceKey": r.Folder, "workspacePath": r.Folder},
			"mode":      mode}
		// the model requested at spawn, at creation ONLY — a resumed session keeps its own
		// (changing it during its life is another action). It no longer goes into
		// session/create — the engine requires a reasoning level there ("Reasoning level is
		// required", observed on a spawn) and loses the options —, but through
		// session/setModel right after, with its level (reasoning.go).
		resp, err := m.Call(context.Background(), "session/create", creation)
		if err != nil {
			return nil, "creation", err
		}
		s, _ := resp["session"].(map[string]any)
		key := str(s["sessionId"])
		if key == "" {
			return nil, "creation", errors.New("session without ID")
		}
		if err := z.setModel(m, key, object(resp["settings"]), r.Model, r.Reasoning); err != nil {
			_, _ = m.Call(context.Background(), "session/close", map[string]any{"sessionId": key})
			return nil, "model", err
		}
		z.lmu.Lock()
		r.Key = key
		z.lmu.Unlock()
	}
	if _, err := m.Call(context.Background(), "session/subscribe", map[string]any{
		"sessionId": r.Key, "deliveryKind": "desktop-continuous"}); err != nil {
		return nil, "abonnement", err
	}
	z.lmu.Lock()
	r.Hold = true
	z.persist()
	z.lmu.Unlock()
	z.journal("conversation %s held by sentinel (engine %s)", r.Key, r.Folder)
	return mt, "", nil
}

// setModel: the requested model and its reasoning level, on a session just created.
// Nothing requested: no call. `persistAsWorkspaceLastUsed` false: the choice of a
// spawn does not become that of the workspace.
func (z *ZCode) setModel(m EngineHold, key string, settings map[string]any, model, reasoning string) error {
	if model != "" {
		sel, fb, err := modelSelection(settings, model, reasoning)
		if err != nil {
			return err
		}
		if fb != nil {
			z.journal("conversation %s: reasoning level %q not offered by %s (allowed: %s) — falling back to %q (%s)",
				key, fb.Requested, model, strings.Join(fb.Allowed, ", "), fb.Chosen, fb.Reason)
		}
		_, err = m.Call(context.Background(), "session/setModel", map[string]any{
			"sessionId": key, "model": sel, "persistAsWorkspaceLastUsed": false})
		return err
	}
	level, fb := levelOnly(settings, reasoning)
	if fb != nil {
		z.journal("conversation %s: reasoning level %q not offered by engine default model (allowed: %s) — falling back to %q (%s)",
			key, fb.Requested, strings.Join(fb.Allowed, ", "), fb.Chosen, fb.Reason)
	}
	if level != "" {
		return setLevel(m, key, level)
	}
	return nil
}

// setLevel: the reasoning level of an engine session, through
// session/setThoughtLevel — at creation (setModel) and on the fly (the level of a
// live session changes between two turns). The engine validates the level against
// the served model: its error goes up as is.
func setLevel(m EngineHold, key, level string) error {
	_, err := m.Call(context.Background(), "session/setThoughtLevel", map[string]any{
		"sessionId": key, "thoughtLevel": level, "persistAsWorkspaceLastUsed": false})
	return err
}

// engineOf: the engine of the workspace, started and pushed if it does not exist yet.
func (z *ZCode) engineOf(folder string) (*heldEngine, error) {
	z.holding.mu.Lock()
	defer z.holding.mu.Unlock()
	if z.holding.byFolder == nil {
		z.holding.byFolder = map[string]*heldEngine{}
	}
	if mt, ok := z.holding.byFolder[folder]; ok {
		if mt.m.Alive() {
			return mt, nil
		}
		// a dead engine serves nobody: it leaves the table (from a review — otherwise each
		// attempt goes through the corpse again).
		delete(z.holding.byFolder, folder)
	}
	fab := z.holding.build
	if fab == nil {
		fab = func(cfg SentinelConfig) (EngineHold, error) { return z.startEngine(cfg, folder) }
	}
	builtin, personal := computerBuiltin(), computerPersonal()
	// The completion of the OAuth vault — BEFORE the push, which judges "entitled" on
	// these entries. The providerId comes from the built-in (the catalog: the engine
	// only reads the keys named with IT). Idempotent: a restart with nothing to complete
	// rewrites nothing; only the NAMES go to the log.
	if writtenOnes, err := zcodevault.CompleteIdentity(defaultVault(), planProviderID(builtin)); err != nil {
		z.journal("ZCode vault: completion failed (%v)", err)
	} else if len(writtenOnes) > 0 {
		z.journal("ZCode vault: completed (%s) — backup next to vault", strings.Join(writtenOnes, ", "))
	}
	m, err := fab(SentinelConfig{
		Binary: z.Binary(), Folder: folder, Builtin: builtin, Personal: personal,
		Auth:    accountAuthentication, // plan key or OAuth, re-read on each callback
		Journal: func(s string) { z.journal("%s", s) }, CallTimeout: 45 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	// The account push, built — never replayed.
	p, err := BuildPush(builtin, defaultVault)
	if err == nil {
		_, err = m.Call(context.Background(), "provider/updateAccountConfig", map[string]any{
			"revision": p.Revision, "basedOnZCodeBuiltinRevision": p.BasedOnZCodeBuiltinRevision,
			"providers": p.Providers, "states": p.States})
	}
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("account push: %w", err)
	}
	mt := &heldEngine{m: m, ends: map[string]chan string{}}
	if d, ok := m.(interface{ Detached() bool }); ok {
		mt.detached = d.Detached()
	}
	z.holding.byFolder[folder] = mt
	go mt.follow()
	return mt, nil
}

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
