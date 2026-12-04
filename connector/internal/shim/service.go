package shim

// What is common to the hook shim of ALL tools for talking to the machine's
// service through its local socket (formerly `cmd/agora/cale.go`): the
// address, the limits, the ping, the wait after a start, the sending of a
// signal with a retry, and the reading of the process's ancestors. What is
// specific to a tool (the shape of its signal, its events) lives in
// `tools/<tool>`.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/journal"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// RestartWait: how long the socket is awaited after a start of the
// service.
const RestartWait = 10 * time.Second

func LocalAddress(m contract.Machine) string {
	return local.CommandAddress(m, config.Read().Socket, os.Getenv("HOME"))
}

func bounds(d time.Duration) local.Limits {
	g, _ := grammar.Embedded()
	max := 4 << 20
	if g != nil {
		max = g.Limits.MaxReply
	}
	return local.Limits{MaxReply: max, Timeout: d}
}

func Protocol() int {
	if g, _ := grammar.Embedded(); g != nil {
		return g.Protocol
	}
	return 2
}

// send sends a signal or a ping to the service, in its own words if it still
// speaks an older protocol.
func send(m contract.Machine, req map[string]any, lim local.Limits) (local.Response, error) {
	return local.SendCompat(m, LocalAddress(m), req, lim)
}

// Ping: nil if the service does not answer "pong".
func Ping(m contract.Machine, d time.Duration) local.Response {
	rep, err := send(m, map[string]any{"v": Protocol(), "command": "ping"}, bounds(d))
	if err != nil || rep.Code(1) != 0 || rep.Output() != "pong" {
		return nil
	}
	return rep
}

// AwaitService: that the service answers AND knows `signal`.
func AwaitService(m contract.Machine, signal string, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	for {
		if rep := Ping(m, time.Second); rep != nil {
			if l, ok := rep["signals"].([]any); ok {
				for _, x := range l {
					if x == signal {
						return true
					}
				}
			}
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// unknown: the signal's command is not known by the service on the other end
// (it has not been restarted yet after an update). A deviation reported
// rather than forced: a text comparison remains here — the exact output of
// this case (`usageLine`, "commande inconnue « … »") is fixed by a witness
// byte for byte against the Python
// (`internal/operations.TestPythonWitnesses/inconnue`); adding a structured field
// to it breaks this witness. Anchored on the exact prefix of the message
// (`usage : commande inconnue «`), not on the word "inconnue" alone.
func unknown(rep local.Response) bool {
	return rep.Code(1) == 2 && strings.HasPrefix(rep.Output(), "usage : commande inconnue «")
}

// SendSignal follows `envoyer_signal`: silent and `relancer`: the service
// is started once, then a second try. nil: unavailable. `signal` is already
// a JSON value (map): it is the serialization edge of the local protocol
// (hook shim ↔ service) — a contrat.Signal goes through Signal.View()
// (EnvoyerContrat), an ad hoc signal (for example `agora off`) directly.
func SendSignal(m contract.Machine, name string, signal map[string]any, timeout time.Duration, relaunch bool) map[string]any {
	req := map[string]any{"v": Protocol(), "command": name, "signal": signal}
	for attempt := 1; attempt <= 2; attempt++ {
		rep, err := send(m, req, bounds(timeout))
		if err == nil && !unknown(rep) {
			return map[string]any(rep)
		}
		if attempt == 2 || !relaunch {
			return nil
		}
		s := m.Service()
		if config.Read().NoStartup { // trials: never touch the service manager
			s = nil
		}
		if s == nil || s.Start() != nil {
			return nil // no service, no unit: nothing to wait for
		}
		if !AwaitService(m, name, RestartWait) {
			return nil
		}
	}
	return nil
}

// service: contract.ShimService, the port given by `cmd/agora` to each
// Shim.Run. The machine is injected at the assembly point.
type service struct{ m contract.Machine }

// NewService: the real implementation of contract.ShimService (the
// machine's local socket), for machine `m`.
func NewService(m contract.Machine) contract.ShimService { return service{m} }

func (s service) Send(command string, sig contract.Signal, timeout time.Duration, relaunch bool) map[string]any {
	return SendSignal(s.m, command, sig.View(), timeout, relaunch)
}

// RequestPermission: contract.PermissionService — the service's long
// "permission" command, without retry (a stopped service relays nothing: the
// tool's dialog stays). nil: unavailable.
func (s service) RequestPermission(d contract.PermissionRequest, timeout time.Duration) map[string]any {
	return SendSignal(s.m, contract.SignalPermission, d.View(), timeout, false)
}

// Unsubscribed: contract.ShimService (the ZCode hook shim used to ask for it by
// importing the `delivery` core directly, which already imports
// `internal/shim` — a cycle). `state.Unsubscribed` is the leaf package that both
// import without a cycle (the former aliases `livraison.Sur`, `.OffDir`,
// `.Unsubscribed` are gone, callers go through `etat` directly).
func (s service) Unsubscribed(key string) bool { return state.Unsubscribed(key) }

// Log: contract.ShimService — the line goes straight to the log file,
// without going through the service (it may be stopped). A write failure is
// silent: the hook shim never blocks the tool.
func (s service) Log(row string) {
	if c, err := state.Here(); err == nil {
		_ = journal.Append(c.Journal, "agora cale", row)
	}
}

// -- ancestry
// -----------------------------------------------------------------------

const MaxAncestors = 12

// Ancestors: applies `f` to the command line of each ancestor of process
// `depart` (itself included), from the closest to the farthest.
func Ancestors(m contract.Machine, start int, f func(argv []string) (string, bool)) (string, bool) {
	pid := start
	for i := 0; i < MaxAncestors; i++ {
		if pid <= 1 {
			return "", false
		}
		argv, _ := m.CommandLine(pid)
		if r, done := f(argv); done {
			return r, true
		}
		p, err := m.Parent(pid)
		if err != nil {
			return "", false
		}
		pid = p
	}
	return "", false
}

// -- the hook input
// -----------------------------------------------------------------

// JSONInput follows `entree_json`: an object, otherwise empty. A UTF-8 byte
// order mark at the head (a file written on Windows) is ignored (found with
// an input replayed by hand on a Windows machine).
func JSONInput(b []byte) map[string]any {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if strings.TrimSpace(string(b)) == "" {
		return map[string]any{}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return map[string]any{}
	}
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

func Say(w io.Writer, row string) { io.WriteString(w, row+"\n") }

func String(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return pyjson.Str(v)
}

// IsASCIIDigits: only ASCII digits, non-empty.
func IsASCIIDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// EnvMap: `environ` (the `os.Environ()` form) as a name → value table.
func EnvMap(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, kv := range environ {
		if name, val, ok := strings.Cut(kv, "="); ok {
			out[name] = val
		}
	}
	return out
}
