package claude

// Delivery of a Claude Code session by the connector, taken as is from
// `LivraisonClaude` (agora_outil_claude.py): the session's messaging socket, the
// authentication line with the messaging token, the mode attestation envelope,
// one connection per message; polling through the socket and the PID (same start
// time).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/local"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

func attestable(m string) bool { return m == "bypass" || m == "prompting" }

// escapeEnvelope: `re.sub(r"<(?!\\)(?=/?\s*cross-session-message)",
// r"<\\\\", texte, flags=re.I)`: a `<` that would open an envelope tag in the
// body becomes `<\\`.
func escapeEnvelope(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		b.WriteByte(c)
		if c != '<' {
			continue
		}
		rest := text[i+1:]
		if strings.HasPrefix(rest, `\`) {
			continue
		}
		r := strings.TrimPrefix(rest, "/")
		r = strings.TrimLeftFunc(r, pyjson.PySpace)
		if len(r) >= len(Envelope) && strings.EqualFold(r[:len(Envelope)], Envelope) {
			b.WriteString(`\\`)
		}
	}
	return b.String()
}

// Wrap follows `envelopper`: the attestation envelope recognized by
// Claude Code; the sender is the connector.
func Wrap(text, mode string) string {
	return `<` + Envelope + ` from="agora-connecteur" from-name="agora-connecteur" from-mode="` + mode +
		`">` + "\n" + escapeEnvelope(text) + "\n</" + Envelope + ">"
}

// DeliveryLines follows `lignes_de_livraison`: what goes onto the messaging
// socket (the authentication if a token is known, then the message), in Python's
// `json.dumps` (ASCII).
func DeliveryLines(text, token, mode string) []byte {
	if mode != "" {
		text = Wrap(text, mode)
	}
	var b strings.Builder
	if token != "" {
		b.WriteString(pyjson.DumpsAscii(pyjson.O("type", "auth", "token", token)) + "\n")
	}
	b.WriteString(pyjson.DumpsAscii(pyjson.O("type", "user", "message", pyjson.O("role", "user", "content", text))) + "\n")
	return []byte(b.String())
}

// PeerKeyFile: the box key that Claude Code publishes for its peers,
// `~/.claude/sessions/<pid>.<sha256(absolute path of the socket)>.key` (read in
// the 2.1.286 binary: `V(pid, socket)`).
func PeerKeyFile(root string, pid int, socket string) string {
	abs, err := filepath.Abs(socket)
	if err != nil {
		abs = socket
	}
	h := sha256.Sum256([]byte(abs))
	return filepath.Join(root, "sessions", fmt.Sprintf("%d.%s.key", pid, hex.EncodeToString(h[:])))
}

// ReadPeerKey: the `peerToken` of that file (32 hexadecimal characters), or "".
func ReadPeerKey(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var v struct {
		PeerToken string `json:"peerToken"`
	}
	if json.Unmarshal(b, &v) != nil || len(v.PeerToken) != 32 {
		return ""
	}
	for _, c := range v.PeerToken {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return ""
		}
	}
	return v.PeerToken
}

// claudeDelivery: a Claude Code session served by the connector.
type claudeDelivery struct {
	tool     *Claude
	key      string
	mu       sync.Mutex
	sid      int64
	socket   string
	token    string
	pid      int
	start    string
	mode     string
	lock     contract.Lock
	lockPath string
	// the wake-up watch (one per served session).
	stop    chan struct{}
	stopped bool
	// The messages that entered the channel and have not been collected yet, and
	// those waiting on the machine (file name → identifier).
	directs     []string
	expectedSet map[string]string
}

func (l *claudeDelivery) startOf(pid int) string {
	d, err := l.tool.machine.ProcessStart(pid)
	if err != nil {
		return ""
	}
	return d
}

// effectiveToken: the messaging token the hook shim passed on; without it, the
// key Claude Code publishes for its peers (the `peerToken`), re-read on each
// drop: a session resumed without a token stays deliverable.
func (l *claudeDelivery) effectiveToken() string {
	if l.token != "" || l.pid <= 0 {
		return l.token
	}
	return ReadPeerKey(PeerKeyFile(l.tool.root, l.pid, l.socket))
}

func (l *claudeDelivery) Deliver(text string, msg map[string]any) error {
	err := l.writeToChannel(text)
	if err == nil {
		l.noteDelivered(messageIdent(msg), true) // entered
		return nil
	}
	// A refused attestation or an unconfirmed delivery are not a dead channel — the
	// session is alive and its channel works, no resume turn will take the message.
	// The failure propagates as is: visible, and the message will be retried when it
	// is taken (the cursor has not moved).
	var ec *confirmationError
	if errors.Is(err, errUnknownMode) || errors.As(err, &ec) {
		return err
	}
	// The channel does not answer. The conversation is known to the connector's
	// table — dead but wakeable: the message waits for the resume turn on the machine
	// (the acknowledgement goes out: the connector has taken it over). Outside the
	// table (desktop, remote driving from elsewhere): the failure propagates as
	// before.
	taken, derr := l.tool.depositPending(l.key, text, msg)
	if !taken {
		name := socketErrorName(l.tool.machine, err)
		if errors.Is(err, fs.ErrNotExist) || name == "FileNotFoundError" {
			// The socket is gone: the session ended while the message was on its
			// way (Claude Code removes it at exit). Not a delivery failure.
			return contract.NewSessionEndedRefusal(fmt.Sprintf("session ended: socket %s gone", l.path()))
		}
		return contract.NewFailure("socket %s : %s", l.path(), name)
	}
	if derr != nil {
		return contract.NewFailure("waiting for resume: %s", ErrorName(derr))
	}
	l.noteDelivered(messageIdent(msg), false) // delivered, not read
	return nil
}

// channel: the connection to a session's messaging (Unix socket, or named pipe on
// Windows).
type channel interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
	SetReadDeadline(time.Time) error
}

func socketErrorName(m contract.Machine, err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "TimeoutError"
	}
	return local.PyErrorName(m, err)
}

func (l *claudeDelivery) Pulse() (bool, string, bool) {
	l.mu.Lock()
	path, pid, start := l.socket, l.pid, l.start
	l.mu.Unlock()
	// What the connector's table says about this conversation (mirror of
	// zcodeDelivery.Pulse): ended, the end is already decided by the action being
	// reported; known and dead, the connector wakes it — it is not detached.
	r := l.tool.launchedByKey(l.key)
	dead := func(why string) (bool, string, bool) {
		if r != nil {
			l.tool.lmu.Lock()
			end := r.Terminated
			l.tool.lmu.Unlock()
			if end {
				return false, "conversation " + l.key + " ended by Agora", true
			}
			// Wakeable is not woken — messages that wait without a wake-up report the outage
			// (outage.go).
			if reason, outage := l.tool.wakeInOutage(l.key, time.Now()); outage {
				l.tool.journal("%s", reason)
				return false, reason, false
			}
			// (C): wakeable, but not while Claude is logged out on the machine — the polling
			// says so.
			if reason := l.tool.logout(); reason != "" {
				return true, "conversation " + l.key + " dead: " + reason +
					"; woken by claude --resume when connection returns", false
			}
			return true, "conversation " + l.key + " stopped: woken by claude --resume on incoming message", false
		}
		if l.tool.endDecided(l.key) {
			// stopped by an end outside a spawn, being reported.
			return false, "conversation " + l.key + " ended by Agora", true
		}
		return false, why, false
	}
	ok, err := isChannel(path)
	if err != nil {
		return dead("socket de session disparue (" + path + ")")
	}
	if !ok {
		return dead(path + " is no longer a socket")
	}
	if pid > 0 {
		d, err := l.tool.machine.ProcessStart(pid)
		if err != nil {
			return true, "alive", false
		}
		if d == "" {
			return dead(fmt.Sprintf("session process %d dead", pid))
		}
		if start != "" && d != start {
			return dead(fmt.Sprintf("PID %d reused: session dead", pid))
		}
	}
	return true, "vivant", false
}

func (l *claudeDelivery) Refresh(sig contract.Signal) {
	// (D): the same key under a new Agora session (a resume declared before the
	// former delivery was closed) — not a signal from the served session
	// (compaction, re-declaration).
	l.mu.Lock()
	fresh := sig.WithSessionID && sig.SessionID != 0 && sig.SessionID != l.sid
	pid := l.pid
	l.mu.Unlock()
	if sig.WithPID && sig.PID > 0 {
		pid = sig.PID
	}
	if fresh {
		l.tool.reopenIfResumed(l.key, pid)
	}
	// The re-declaration of a served session links its conversation to the connector
	// (it enters the wake-up table).
	l.tool.linkUp(l.key, sig)
	// A signal silent about the mode does not unlearn an attestation — the connector
	// keeps one from what it knows (attestation.go).
	mode := sig.Mode
	if !attestable(mode) {
		mode = l.tool.knownMode(l.key)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if sig.Token != "" {
		l.token = sig.Token
	}
	l.mode = mode
	if sig.Socket != "" {
		l.socket = sig.Socket
	}
	if sig.WithPID && sig.PID > 0 && sig.PID != l.pid {
		l.pid = sig.PID
		l.start = l.startOf(sig.PID)
	}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
}

// Detail: how the session is served, for the log and introspection. No more
// "mode attestation" — the "Réveil" line of the welcome sheet states the delivery
// in plain words, the "Permissions" line the mode (contract/wakeup.go); the
// attested mode stays in the envelope (`from-mode`), Claude Code's protocol.
func (l *claudeDelivery) Detail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tool.WokenByConnector(l.key) {
		// apart from the channel, the session's messaging.
		return "by the machine connector; stopped, woken by claude --resume"
	}
	return "by the machine connector"
}

func (l *claudeDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

func (l *claudeDelivery) Close() error {
	l.mu.Lock()
	if !l.stopped {
		l.stopped = true
		close(l.stop) // the wake-up watch stops
	}
	v := l.lock
	l.lock = nil
	l.mu.Unlock()
	if v != nil {
		_ = v.Release()
	}
	l.tool.deliveries.Forget(l.key, l)
	return nil
}

// HandoffIdentity follows `identite_relais`: `<agent>|<depot>|<cle>`,
// sanitized; the delivery lock is `<etat>/v2_<identite>.lock` (that of the former
// relay: never two deliverers).
func HandoffIdentity(name, repo, key string) string { return state.Safe(name + "|" + repo + "|" + key) }

// heldLock follows `verrou_tenu`: a shared, non-blocking probe (variable:
// tests replace it).
var heldLock = machine.LockHeld

// OpenDelivery follows `ouvrir_livraison`: the messaging socket (that of the
// hook shim, otherwise that of the registry) exists, and the session's delivery
// lock is free. Error: *contract.Refusal. A dead but wakeable conversation (known to
// the connector's table) opens without a live channel — its messages wait for the
// resume turn, which is the case of a resume after the machine restarts.
func (c *Claude) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	if s.Version != "" && VersionBelow(s.Version, MessagingVersion) {
		return nil, contract.NewRefusal("version %s on %s (no messaging)", s.Version, MessagingVersion)
	}
	path := sig.Socket
	if path == "" {
		path = s.Socket
	}
	wakeable := c.WokenByConnector(s.Key)
	if path == "" && !wakeable {
		return nil, contract.NewRefusal("unknown messaging socket (neither shim nor registry provided it)")
	}
	if path != "" {
		ok, err := isChannel(path)
		if (err != nil || !ok) && !wakeable {
			if err != nil {
				return nil, contract.NewRefusal("session messaging socket disappeared")
			}
			return nil, contract.NewRefusal("session messaging socket is not a socket")
		}
	}
	name, repo := sig.Name, sig.Repository
	if name == "" || repo == "" || s.Key == "" {
		return nil, contract.NewRefusal("missing name, project, or session key: cannot compute relay lock")
	}
	mode := sig.Mode
	if !attestable(mode) {
		// The hook shim saw nothing (a --bg session born from a spare of the daemon:
		// neither permission_mode in the hook, nor CLI in the ancestry) — the connector
		// attests from what it knows about the conversation.
		mode = c.knownMode(s.Key)
	}
	clean := filepath.Join(c.stateDir, "v2_"+HandoffIdentity(name, repo, s.Key)+".lock")
	others, _ := filepath.Glob(filepath.Join(escapedGlob(c.stateDir, c.machine.Name()), "v2_*_"+escapedGlob(state.Safe(s.Key), c.machine.Name())+".lock"))
	for _, f := range others {
		if f != clean && heldLock(f) {
			return nil, contract.NewAlreadyDeliveredRefusal(fmt.Sprintf("another deliverer already holds this session (lock %s)", filepath.Base(f)))
		}
	}
	v, err := c.machine.Lock(clean)
	if err != nil {
		return nil, contract.NewRefusal("delivery lock failed: %v", err)
	}
	if v == nil {
		return nil, contract.NewAlreadyDeliveredRefusal(fmt.Sprintf("another deliverer already holds this session (lock %s)", filepath.Base(clean)))
	}
	pid := s.PID
	if sig.WithPID {
		pid = sig.PID
	}
	sid := int64(0)
	if sig.WithSessionID {
		sid = sig.SessionID
	}
	token := sig.Token
	liv := &claudeDelivery{tool: c, key: s.Key, sid: sid, socket: path, token: token, pid: pid, mode: mode,
		lock: v, lockPath: clean, stop: make(chan struct{})}
	if s.WithSessionID && sid == 0 {
		liv.sid = s.SessionID
	}
	if pid > 0 {
		liv.start = liv.startOf(pid)
	}
	// (D): a live resume of a conversation ended by Agora makes it wakeable again.
	c.reopenIfResumed(s.Key, pid)
	go liv.watchOver() // the wake-up, if needed
	return c.deliveries.Keep(s.Key, liv), nil
}
