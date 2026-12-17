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
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/incidents"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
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

// computerBuiltin: the built-in file requested by the environment, otherwise the most
// recent of the ZCode runtime.
func computerBuiltin() string {
	if builtin := os.Getenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE"); builtin != "" {
		return builtin
	}
	return defaultBuiltin()
}

// computerPersonal: the personal configuration file, otherwise that of the ZCode
// runtime.
func computerPersonal() string {
	if personal := os.Getenv("ZCODE_PERSONAL_PROVIDER_CONFIG_FILE"); personal != "" {
		return personal
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".zcode", "v2", "provider_config.json")
	}
	return ""
}

// errNoRelay: the detached relay is not set up here (neither Linux nor Windows,
// no scope on Linux, binary not found, tests without offService) — the engine starts
// inside the service, as before, without a word.
var errNoRelay = errors.New("no relay here")

// startEngine: the engine through its detached relay when the machine knows how to
// take it out of the service group — it will survive a restart of the connector, the
// resumed connector will re-adopt it —, otherwise through direct pipes, as always
// (macOS, fallback).
func (z *ZCode) startEngine(cfg SentinelConfig, folder string) (EngineHold, error) {
	if c, err := z.setEngineRelay(cfg, folder); err == nil {
		return c, nil
	} else if !errors.Is(err, errNoRelay) {
		z.journal("engine for %s: relay failed (%v) — running engine in service as before", folder, err)
	}
	return Start(cfg)
}

// enginePaths: the socket and files of a directory's relay, under the state —
// directory at 0700, short names (shortHash: the address of a Unix socket holds in
// ~108 characters), never the readable path.
func (z *ZCode) enginePaths(folder string) (socket, errs, journal string, err error) {
	d := filepath.Join(z.stateDir, enginesFolder)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", "", "", err
	}
	base := filepath.Join(d, shortHash(folder))
	return base + ".sock", base + ".err", base + ".relais.log", nil
}

// setEngineRelay: start `agora __relais-zcode` outside the service (the engine in
// its care), wait for its socket, connect to it. The registry keeps the relay
// identity (pid + start): the resumed connector will distinguish a live relay from a
// recycled pid. Outside the service: on Linux, in a systemd scope; on Windows,
// detached without a console (startRelay) — the restart of the scheduled task
// only stops the connector, and it is through its pipes that the engine died.
func (z *ZCode) setEngineRelay(cfg SentinelConfig, folder string) (*Client, error) {
	system := z.machine.Name()
	if z.holding.offService == nil || (system != "linux" && system != "windows") {
		return nil, errNoRelay
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil, errNoRelay
	}
	socket, errs, relayJournal, err := z.enginePaths(folder)
	if err != nil {
		return nil, err
	}
	engine := append(cliLine(cfg.Binary, scriptCLI(cfg.Binary), system), "app-server", "--stdio", "--surface", "desktop")
	argv := []string{self, "__relais-zcode", "--socket", socket, "--erreurs", errs,
		"--journal", relayJournal, "--"}
	argv = append(argv, engine...)
	// a UNIQUE unit name per relay. The former fixed name
	// (odea-zcode-<directory hash>) was refused by systemd as long as a scope of the
	// same name lived — and a process left in the old scope (a `python3 -m http.server`
	// started by a session, orphaned for days) kept it open for days: the relay of this
	// directory no longer started, its engine fell back into the service and died at
	// each restart. Windows: neither scope nor unit, the exit is played on the creation
	// flags (startRelay).
	unit, cmdArgv := "", argv
	if system == "linux" {
		unit = relayUnit(folder)
		cmdArgv = z.holding.offService(argv, unit)
		if len(cmdArgv) == 0 || cmdArgv[0] == argv[0] {
			return nil, errNoRelay // no scope: the relay would die with the service
		}
	}
	env := LaunchEnv(os.Environ(), map[string]string{
		"ZCODE_BUILTIN_PROVIDER_CONFIG_FILE":  cfg.Builtin,
		"ZCODE_PERSONAL_PROVIDER_CONFIG_FILE": cfg.Personal,
	}, "")
	cmd, err := startRelay(func() *exec.Cmd {
		c := exec.Command(cmdArgv[0], cmdArgv[1:]...)
		c.Dir, c.Env = cfg.Folder, env
		return c
	})
	if err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }() // reap: no zombie
	pid := cmd.Process.Pid
	start, err := z.machine.ProcessStart(pid)
	if err != nil || start == "" {
		return nil, fmt.Errorf("relay started (pid %d): unreadable start time %v", pid, err)
	}
	if err := waitPath(socket, engineSocketTimeout); err != nil {
		return nil, fmt.Errorf("relay exited (pid %d): %w", pid, err)
	}
	cut := func() { z.cutRelay(folder, pid, start) }
	cfg.ErrorsFile = errs
	c, banner, err := Plug(cfg, socket, cut)
	if err != nil {
		cut()
		return nil, err
	}
	// the relay says who it is: it must be the one just started
	if banner.PID != pid || banner.Start != start {
		c.Close()
		return nil, fmt.Errorf("socket %s belongs to another relay (pid %d, expected %d)", socket, banner.PID, pid)
	}
	z.noteEngine(&persistedEngine{Folder: folder, Socket: socket, Errors: errs,
		Journal: relayJournal, SystemdUnit: unit, PID: pid, Start: start})
	z.journal("engine for %s detached (relay %d, engine %d) — will survive restart", folder, pid, banner.Engine.PID)
	return c, nil
}

// cutRelay: stop the relay of an engine, identified by pid AND start (never a
// recycled pid). Where stopping is ported (Linux): SIGTERM — the relay cuts its
// engine cleanly —, then SIGKILL. On Windows, where machine.Stop refuses: the
// whole tree (relay, engine, MCP) through `taskkill /T /F` (killGroupOf), the
// identity checked just before.
func (z *ZCode) cutRelay(folder string, pid int, start string) {
	if z.machine.Name() != "windows" {
		if _, err := machine.Stop(z.machine, pid, start, time.Duration(cutTimeout.Load())); err != nil {
			z.journal("engine relay for %s (pid %d): cannot stop (%v)", folder, pid, err)
		}
		return
	}
	if pid <= 1 || start == "" {
		z.journal("engine relay for %s (pid %d): cannot stop (unknown identity)", folder, pid)
		return
	}
	if v, err := z.machine.ProcessAlive(pid, start); err != nil || !v {
		return // gone, or another one lives at this pid: nothing to cut
	}
	killGroupOf(pid)
}

// relayUnit: the name of a relay's scope, unique at each start.
func relayUnit(folder string) string {
	return machine.UnitName(scopePrefix + shortHash(folder) + "-" +
		strconv.FormatInt(time.Now().UnixNano(), 36))
}

// waitPath: the path exists — anything, a Unix socket is not a regular file —
// or timeout expired.
func waitPath(path string, timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for {
		if _, err := os.Lstat(path); err == nil { // Lstat: on Windows, an AF_UNIX socket is a reparse point
			return nil
		}
		if !time.Now().Before(end) {
			return fmt.Errorf("%s missing after %s", path, timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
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

// errTurn: a failed turn, with the payload of turn.failed (the engine's "retryable"
// lives there) and what the engine's standard error gained during the turn (the
// plan's 429).
type errTurn struct {
	payload map[string]any
	stderr  string
}

func (e *errTurn) Error() string {
	b, _ := json.Marshal(e.payload)
	return fmt.Sprintf("turn failed: %s %s", b, e.stderr)
}

// noResumeWords: a failure carrying one of these words is not resumed —
// authentication and configuration are not repaired by restarting the same engine.
// Judged on the error text (the engine payload, the standard error, the sentinel's
// messages).
var noResumeWords = []string{
	"401", "403", "unauthorized", "forbidden", "invalid api key", "invalid_api_key",
	"authentication unavailable", "key unavailable", "key reader not wired",
	"unknown model", "model not found", "invalid request",
}

// retryableIn: the engine's "retryable", searched in the payload of turn.failed —
// at the first level or nested (under "error" and others; the exact form varies with
// the failure). Returns the value and whether it found it.
func retryableIn(payload map[string]any) (value, found bool) {
	if v, ok := payload["retryable"].(bool); ok {
		return v, true
	}
	for _, v := range payload {
		if sub, ok := v.(map[string]any); ok {
			if r, ok := retryableIn(sub); ok {
				return r, true
			}
		}
	}
	return false, false
}

// resumePossible: does this failure deserve a resume? The engine's `retryable` is
// authoritative when present; without it, the auth and configuration words say no —
// and the doubt favors the resume (bounded anyway: maxResumeAttempts).
func resumePossible(why error) bool {
	if why == nil {
		return false
	}
	var t *errTurn
	if errors.As(why, &t) {
		if r, ok := retryableIn(t.payload); ok {
			return r
		}
	}
	s := strings.ToLower(why.Error())
	for _, m := range noResumeWords {
		if strings.Contains(s, m) {
			return false
		}
	}
	return true
}

// holdFailure: holding failed (engine that does not start, send refused, engine dead
// in the middle of a turn) — it shows in the log, and it is retried on the holding,
// never elsewhere. On a resumable failure, the session is NEITHER closed (it would be
// archived in the ZCode database and the polling would detach the session — the
// promised retry would die with the watch that carries it), NOR the engine cut (the
// resume needs it, dead or alive) — the conversation stays spawned, resume scheduled
// with backoff (15 s, 1 min, 5 min); abandonment, on the other hand, closes and cuts,
// and states its reason in the thread. The messages stay in the box (the caller put
// them back there). An ENDED conversation has no more pause to set nor abandonment to
// say — its failure (the watcher reused by its closing) is logged and nothing more.
func (z *ZCode) holdFailure(r *launchedConversation, orElse string, why error) {
	z.lmu.Lock()
	finished := r.Terminated
	z.lmu.Unlock()
	if finished {
		z.journal("conversation %s: terminal failure (%s: %s) — ended", r.Key, orElse, contract.JournalCause(why.Error()))
		return
	}
	if contract.ModelGone(why.Error()) {
		// the provider withdrew the model: no resume attempt — the hold is
		// abandoned at once (TurnGaveUp, the session closed), the session
		// state says to relaunch with another model
		z.abandonHold(r, fmt.Sprintf("model gone (%s)", orElse), why)
		return
	}
	if turnAlreadyRunning(why) {
		z.waitTurnEnd(r, orElse, why)
		return
	}
	z.lmu.Lock()
	r.busySince = time.Time{} // another failure: the wait for a turn is over
	z.lmu.Unlock()
	if !resumePossible(why) {
		z.abandonHold(r, fmt.Sprintf("resume not attempted, non-retryable failure (%s)", orElse), why)
		return
	}
	z.lmu.Lock()
	r.Hold = false
	r.resumeAttempts++
	abandon := r.resumeAttempts > maxResumeAttempts
	var pause time.Duration
	if !abandon {
		pause = resumePause(r.resumeAttempts)
		r.nextTry = time.Now().Add(pause)
	}
	z.persist()
	z.lmu.Unlock()
	if abandon {
		z.abandonHold(r, fmt.Sprintf("resume abandoned after %d attempts (%s)", maxResumeAttempts, orElse), why)
		return
	}
	z.journal("conversation %s: hold failure (%s): %s — messages kept in mailbox, resuming in %s (attempt %d/%d)",
		r.Key, orElse, contract.JournalCause(why.Error()), pause, r.resumeAttempts, maxResumeAttempts)
}

// turnAlreadyRunning: the engine refuses a prompt because a turn of this session is
// still running ("A prompt is already running for this session", seen on
// session/send). Judged on the text, like noResumeWords — before any `retryable`,
// since this refusal is a wait whatever it says.
func turnAlreadyRunning(why error) bool {
	return why != nil &&
		strings.Contains(strings.ToLower(why.Error()), "prompt is already running")
}

// waitTurnEnd: a "prompt already running" is not a turn failure — the
// conversation stays spawned, engine and session intact, messages in the box (the
// caller put them back there), and the resume comes back after busyPause WITHOUT
// using up resumeAttempts. The wait is bounded: at maxBusyWait since the first
// refusal, abandonment with a reason like the others.
func (z *ZCode) waitTurnEnd(r *launchedConversation, orElse string, why error) {
	z.lmu.Lock()
	if r.busySince.IsZero() {
		r.busySince = time.Now()
	}
	since := time.Since(r.busySince)
	abandon := since > maxBusyWait
	if !abandon {
		r.Hold = false
		r.nextTry = time.Now().Add(busyPause)
	}
	z.persist()
	z.lmu.Unlock()
	if abandon {
		z.abandonHold(r, fmt.Sprintf("resume abandoned: engine still reports a turn in progress after waiting %s (%s)",
			since.Round(time.Second), orElse), why)
		return
	}
	z.journal("conversation %s: a turn is still running in the engine (%s) — waiting without penalty, retrying in %s (waiting %s, max %s)",
		r.Key, orElse, busyPause, since.Round(time.Second), maxBusyWait)
}

// abandonHold: no more automatic resume — the conversation is left to the
// operator: session closed in its engine if it lives, engine cut if it no longer
// serves, reason kept in the table of spawned ones (persisted); the polling returns
// it to the deliverer, which detaches the session WITH it — Odea says so in the
// threads the session leaves. The messages stay in the box. The watcher of a turn in
// flight is REUSED — the engine says nothing about a session closed in mid-flight,
// and the silent wait counted the conversation dead "in flight" forever (the
// observed zombie).
func (z *ZCode) abandonHold(r *launchedConversation, what string, why error) {
	// Summed up here, whole in the failed turn sent to Odea.
	pattern := what + ": " + contract.JournalCause(why.Error())
	key, folder := r.Key, r.Folder
	z.lmu.Lock()
	first := r.Turns == 0
	z.lmu.Unlock()
	// Before the polling sees the end: the session still is in its threads.
	z.TurnGaveUp(key, first, fmt.Sprintf("%s: %v", what, why))
	z.holding.mu.Lock()
	mt := z.holding.byFolder[folder]
	z.holding.mu.Unlock()
	if mt != nil && key != "" {
		mt.resolve(key, "echec {\"error\":\"session closed by Odea\"}")
	}
	if mt != nil && key != "" && mt.m.Alive() {
		_, _ = mt.m.Call(context.Background(), "session/close",
			map[string]any{"sessionId": key})
	}
	z.lmu.Lock()
	r.Hold, r.Terminated = false, true
	r.Abandoned, r.AbandonReason = true, pattern
	r.nextTry, r.resumeAttempts, r.busySince = time.Time{}, 0, time.Time{}
	z.persist()
	z.lmu.Unlock()
	z.closeIfUseless(folder)
	z.journal("conversation %s: %s — messages kept in mailbox, manual resume needed", key, pattern)
}

// defaultBuiltin: the built-in file with the highest `revision` of the ZCode
// runtime, any platform (in headless CLI mode, ZCode writes under `0.0.0-dev` while a
// past graphical opening may have left an older `3.14.4` directory — the JSON
// revision decides before the path).
func defaultBuiltin() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates, _ := filepath.Glob(filepath.Join(
		home, ".zcode/v2/runtime/provider/*/*", "endpoint-*", "zcode-builtin.json"))
	if len(candidates) == 0 {
		return ""
	}
	revOf := func(p string) int {
		b, err := os.ReadFile(p)
		if err != nil {
			return -1
		}
		var header struct {
			Revision int `json:"revision"`
		}
		if json.Unmarshal(b, &header) != nil {
			return -1
		}
		return header.Revision
	}
	sort.Slice(candidates, func(i, j int) bool {
		ri, rj := revOf(candidates[i]), revOf(candidates[j])
		if ri != rj {
			return ri > rj
		}
		return candidates[i] > candidates[j]
	})
	return candidates[0]
}

// handleHold: the wake-up of a spawned conversation (called by piloter). Everything
// goes through here: a failure keeps the messages in the box and sets the pause
// (holdFailure); the next wake-up retries the holding.
func (z *ZCode) handleHold(r *launchedConversation, l *zcodeDelivery) {
	z.lmu.Lock()
	leftovers := append([]string(nil), r.Ongoing...)
	z.lmu.Unlock()
	if len(leftovers) > 0 && !z.adoptedTurnInFlight(r) {
		// handleHold is the only writer and it is synchronous: a leftover "encours" on entry
		// can only be orphaned (turn cut by a restart of the connector). Its messages go back
		// into the box — this wake-up takes them up. Except if the turn is re-adopted — the
		// watcher set at resume waits for its end in the detached engine that survived;
		// returning the messages now would make two turns of the same conversation.
		d := z.inProgressFolder(r.Key)
		var renderedSet int
		for _, name := range leftovers {
			if move(filepath.Join(d, name), filepath.Join(l.unread, name)) == nil {
				renderedSet++
			}
		}
		z.lmu.Lock()
		r.Ongoing = nil
		z.persist()
		z.lmu.Unlock()
		if renderedSet > 0 {
			z.journal("conversation %s: %d message(s) returned to mailbox (turn in flight interrupted by restart)",
				r.Key, renderedSet)
		}
	}
	// a first turn "in flight" that this process does not watch and whose engine is dead
	// is a leftover of a vanished connector — lowered here, otherwise the next test would
	// freeze the conversation at each wake-up, without a word.
	z.recoverLostFirst(r)
	z.lmu.Lock()
	first := r.FirstInFlight
	z.lmu.Unlock()
	if first || z.adoptedTurnInFlight(r) {
		return // the first turn is still flying, only one turn at
		// a time — a re-adopted turn too (its watcher waits for the end in the detached
		// engine).
	}
	if time.Now().Before(r.nextTry) {
		return // error pause: delivery is not doubled
	}
	if z.planSuspended() {
		return // plan exhausted, the messages wait in the box
	}
	// the take (re)starts from the LIVE engine — a conversation still marked held whose
	// engine is dead (cut, crash) has it restarted here, the session is resumed there;
	// without this check, the wake-up would send into a gone engine and burn a pause for
	// nothing.
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	alive := mt != nil && mt.m.Alive()
	z.holding.mu.Unlock()
	if !r.Hold || !alive {
		if _, orElse, err := z.startHold(r); err != nil {
			// an engine that does not start (ZCode update, protocol changed): logged, resumed
			// when the pause expires.
			z.holdFailure(r, orElse, err)
			return
		}
	}
	msgs := agoraMessages(l.unread)
	if len(msgs) == 0 {
		return
	}
	text, taken := ResumeText(msgs)
	if len(taken) == 0 {
		return
	}
	d := z.inProgressFolder(r.Key)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return
	}
	var names []string
	for _, f := range taken {
		if move(f, filepath.Join(d, filepath.Base(f))) == nil {
			names = append(names, filepath.Base(f))
		}
	}
	// persisted BEFORE the send — a connector restarted in the middle of a turn (update)
	// must read this turn "in flight" on disk to re-adopt it: without that, no watcher
	// ("0 turn(s) in flight resumed"), the session shell is no longer recognized by
	// ancestry (ProcessSessions reads the watchers) and the wake-up sends a turn
	// into a busy engine ("A prompt is already running") — found in acceptance testing
	// on Windows.
	z.lmu.Lock()
	r.Ongoing = names
	z.persist()
	z.lmu.Unlock()
	if err := z.sendHold(r, text); err != nil {
		z.lmu.Lock()
		r.Ongoing = nil
		z.lmu.Unlock()
		for _, name := range names {
			_ = move(filepath.Join(d, name), filepath.Join(l.unread, name))
		}
		if z.observePlan(err.Error()) {
			// the plan, not the holding — no failure, the conversation stays in its engine; the
			// wake-ups wait.
			return
		}
		z.holdFailure(r, "tour", err)
		return
	}
	for _, name := range names {
		_ = move(filepath.Join(d, name), filepath.Join(l.read, name))
	}
	z.lmu.Lock()
	r.Ongoing = nil
	r.Turns++
	r.resumeAttempts, r.busySince = 0, time.Time{} // a returned turn, the failure episode is over
	z.persist()
	z.lmu.Unlock()
	z.TurnSucceeded(r.Key)
	z.journal("held conversation %s: turn returned (%d message(s))", r.Key, len(names))
}

// adoptedTurnInFlight: does the conversation have a turn in flight in a re-adopted engine
// (a watcher set by ResumeTurns)? Then its "encours" are not orphaned: the turn is
// still alive, its end is awaited.
func (z *ZCode) adoptedTurnInFlight(r *launchedConversation) bool {
	if r == nil || r.Key == "" {
		return false
	}
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	z.holding.mu.Unlock()
	if mt == nil {
		return false
	}
	mt.mu.Lock()
	defer mt.mu.Unlock()
	_, inFlight := mt.ends[r.Key]
	return inFlight
}

// launchHold: the first turn of a conversation born held — the instruction goes
// through the live engine, the session key is known from the start. Start only waits
// for the creation of the conversation and the acceptance of the send; the end of the
// first turn (10 to 40 min: it is a real working turn) is awaited in the background —
// otherwise the action is never reported in time (expired at 10 min on the server
// side), the session does not enter its thread. During this turn, the wake-up starts
// no other (firstInFlight: never two turns on the same session). Exhausted plan: the
// instruction waits in the conversation's box, it goes on the first wake-up after the
// resume. First turn failing ordinarily: the instruction waits in the box too — it
// goes on the next wake-up, the holding retried after the pause, never lost.
func (z *ZCode) launchHold(r *launchedConversation, instruction string) (string, error) {
	// set BEFORE creation: as soon as the session exists, its hooks declare it and its
	// delivery opens — the wake-up must send nothing before the instruction.
	z.lmu.Lock()
	r.FirstInFlight, r.followedFirst = true, true
	z.lmu.Unlock()
	fallBack := func() {
		z.lmu.Lock()
		r.FirstInFlight, r.followedFirst = false, false
		r.FirstPID, r.FirstStart = 0, ""
		z.lmu.Unlock()
	}
	mt, orElse, err := z.startHold(r)
	if err != nil {
		fallBack()
		z.lmu.Lock()
		key := r.Key
		z.lmu.Unlock()
		if key == "" {
			return "", fmt.Errorf("%s : %w", orElse, err)
		}
		// the conversation already exists (created, then a subscription failure): it stays
		// with the connector, its instruction waits in its box, the holding retried on the
		// next wake-up after the pause.
		z.holdFailure(r, orElse, err)
		z.pendingInstruction(r, instruction, orElse+" failed")
		return key, nil
	}
	z.lmu.Lock()
	key := r.Key
	z.lmu.Unlock()
	if z.planSuspended() {
		z.pendingInstruction(r, instruction, "GLM plan exhausted")
		fallBack()
		return key, nil
	}
	// the instruction and the engine identity survive the connector while the first turn
	// flies — if a restart cuts it, the instruction is dropped again
	// (recoverLostFirst), once the engine is observed dead.
	z.keepInstruction(key, instruction)
	z.noteFirstEngine(r, mt)
	wait, err := mt.setTurn(key, instruction)
	if err != nil {
		z.firstTurnEnd(r, instruction, err)
		return key, nil // the conversation exists: the instruction waits in its box
	}
	go func() { z.firstTurnEnd(r, instruction, wait()) }()
	return key, nil
}

// firstTurnEnd: the end (or refusal) of the first turn of a conversation born held;
// firstInFlight falls last, once the instruction is put back into the box if need be
// (the wake-up then takes it up).
func (z *ZCode) firstTurnEnd(r *launchedConversation, instruction string, err error) {
	defer func() {
		z.lmu.Lock()
		r.FirstInFlight, r.followedFirst = false, false
		r.FirstPID, r.FirstStart = 0, ""
		key := r.Key
		z.lmu.Unlock()
		z.forgetInstruction(key) // returned, or dropped again into the box: the file is done
	}()
	z.lmu.Lock()
	finished := r.Terminated
	z.lmu.Unlock()
	switch {
	case err == nil:
		z.lmu.Lock()
		r.Turns++
		r.resumeAttempts, r.busySince = 0, time.Time{} // a returned turn, the failure episode is over
		z.persist()
		z.lmu.Unlock()
		z.journal("held conversation %s: first turn completed", r.Key)
	case finished:
		// ended by Odea during its first turn: nothing to take up.
		z.journal("held conversation %s: first turn interrupted by shutdown (%v)", r.Key, contract.JournalCause(err.Error()))
	case z.observePlan(err.Error()):
		z.pendingInstruction(r, instruction, "GLM plan exhausted")
	default:
		// the failure BEFORE the drop: its pause is set when the instruction arrives in the
		// box — no wake-up sends it back into the session the failure closes.
		z.holdFailure(r, "first turn", err)
		z.pendingInstruction(r, instruction, "first turn failed")
	}
}

// pendingInstruction: the welcome instruction dropped into the conversation's box, like
// an Odea message (the wake-up will carry it). `pourquoi`: for the log. Does not
// take lmu: the key is read by the caller.
func (z *ZCode) pendingInstruction(r *launchedConversation, instruction, why string) {
	z.depositInstruction(r.Key, r.Job, instruction, why)
}

// depositInstruction: the drop itself, by key and job (without lmu).
func (z *ZCode) depositInstruction(key, job, instruction, why string) {
	box := filepath.Join(z.mailboxes, key)
	unread, tmp := filepath.Join(box, "unread"), filepath.Join(box, "tmp")
	ident := state.Safe("consigne-" + job)
	name := fmt.Sprintf("%013d-agora-%s.json", time.Now().UnixMilli(), ident)
	err := os.MkdirAll(unread, 0o700)
	if err == nil {
		err = os.MkdirAll(tmp, 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, name), []byte(Envelope(ident, key, instruction, time.Now())), 0o600)
	}
	if err == nil {
		err = os.Rename(filepath.Join(tmp, name), filepath.Join(unread, name))
	}
	if err != nil {
		z.journal("conversation %s: welcome instruction not deposited (%v)", key, err)
		return
	}
	z.journal("conversation %s: %s, welcome instruction waiting in mailbox", key, why)
}

// endHold: close the session in its engine, cut the engine if it no longer
// serves ("zero orphan" criterion). The watcher of a turn in flight is reused before
// closing — the engine says nothing about a session closed in mid-flight, and the
// silent wait counted the conversation dead "in flight" forever (observed).
func (z *ZCode) endHold(key, folder string) error {
	z.holding.mu.Lock()
	mt := z.holding.byFolder[folder]
	z.holding.mu.Unlock()
	if mt != nil && key != "" {
		mt.resolve(key, "echec {\"error\":\"session closed by Odea\"}")
		_, _ = mt.m.Call(context.Background(), "session/close",
			map[string]any{"sessionId": key})
	}
	z.forgetInstruction(key)
	z.closeIfUseless(folder)
	return nil
}
