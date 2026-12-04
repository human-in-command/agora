package zcode

// Delivery of a ZCode session by the connector, taken as is from `LivraisonZCode`
// (agora_outil_zcode.py):
//   - Deliver writes the envelope (temporary file then rename: ZCode never reads a
//     half-written file); a message already dropped (same id, read or not) is never
//     dropped again;
//   - the acknowledgement waits for the actual entry: the file moved into `read/`
//     (by ZCode or by the `agora attendre` watch) — Entrees;
//   - a single deliverer per session: the lock `<etat>/zcode_<sess>.deliver.lock`;
//   - Pulse: the session exists in ZCode's database, is not archived, and the
//     conversation is not dead (Verdict, recomputed at most every 30 s).

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// Settings of ZCode delivery.
const (
	scanS      = 500 * time.Millisecond // reading read/ for acknowledgements
	purgeReadS = 86400.0                // our files read more than a day ago are erased
	signsS     = 30.0                   // the "dead conversation" verdict is recomputed at most this often
)

// Envelope follows `enveloppe`: the one ZCode 0.16.9 validates strictly (version
// 1, five fields), in `json.dumps(…, ensure_ascii=False)`.
func Envelope(ident, sessionID, text string, when time.Time) string {
	return pyjson.Dumps(pyjson.O("version", 1, "messageId", "agora-"+ident, "fromSessionId", "agora",
		"toSessionId", sessionID, "content", text, "createdAt", when.UTC().Format("2006-01-02T15:04:05Z")), -1)
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

type zcodeDelivery struct {
	tool      *ZCode
	key       string
	unread    string
	read      string
	tmp       string
	watchLock string
	rollout   string
	deadS     float64
	clock     func() float64

	mu          sync.Mutex
	sid         int64
	mailbox     *bool
	last        float64
	verdict     [2]any
	verdictAt   float64
	hasVerdict  bool
	lock        contract.Lock
	expectedSet map[string]bool
	entered     map[string]bool
	renderedSet map[string]bool
	stop        chan struct{}
	stopped     bool
	purgedAt    time.Time
}

func identOf(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if i := strings.Index(base, "-agora-"); i >= 0 {
		return base[i+len("-agora-"):]
	}
	return ""
}

func files(d string) []string {
	e, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []string
	for _, x := range e {
		if filepath.Ext(x.Name()) == ".json" {
			out = append(out, filepath.Join(d, x.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func already(ident, d string) bool {
	m, _ := filepath.Glob(filepath.Join(d, "*-agora-"+ident+".json"))
	return len(m) > 0
}

func newDelivery(z *ZCode, s *contract.LocalSession, v contract.Lock, deadS float64, sign *float64, mailbox *bool) (*zcodeDelivery, error) {
	box := filepath.Join(z.mailboxes, s.Key)
	l := &zcodeDelivery{tool: z, key: s.Key, unread: filepath.Join(box, "unread"), read: filepath.Join(box, "read"),
		tmp: filepath.Join(box, "tmp"), watchLock: filepath.Join(box, ".attendre.lock"),
		rollout: filepath.Join(filepath.Dir(filepath.Dir(z.base)), "rollout", "model-io-"+s.Key+".jsonl"),
		deadS:   deadS, clock: now, mailbox: mailbox, lock: v, expectedSet: map[string]bool{},
		entered: map[string]bool{}, renderedSet: map[string]bool{}, stop: make(chan struct{})}
	if s.WithSessionID {
		l.sid = s.SessionID
	}
	l.last = l.clock()
	if sign != nil {
		l.last = *sign
	}
	for _, d := range []string{l.unread, l.read, l.tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Dropped by a previous deliverer, not read yet: we follow them too.
	for _, f := range files(l.unread) {
		if i := identOf(filepath.Base(f)); i != "" {
			l.expectedSet[i] = true
		}
	}
	go l.watchOver()
	return l, nil
}

func (l *zcodeDelivery) Deliver(text string, msg map[string]any) error {
	ident := ""
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			ident = pyjson.Str(v)
		}
	}
	if ident == "" {
		h := sha1.Sum([]byte(text))
		ident = fmt.Sprintf("notice-%s-%x", hex.EncodeToString(h[:])[:12], time.Now().UnixMilli())
	}
	ident = state.Safe(ident)
	if already(ident, l.read) {
		l.mu.Lock()
		l.entered[ident] = true
		l.mu.Unlock()
		return nil
	}
	// a message taken by the turn in flight ("encours") is not dropped again — Agora
	// sends it back as long as it is not read, and the connector restarted in the middle
	// of a turn made a duplicate of it that the next turn replayed (acceptance test on
	// Windows). It will be acknowledged when moving to read/.
	if !already(ident, l.unread) && !already(ident, l.tool.inProgressFolder(l.key)) {
		name := fmt.Sprintf("%013d-agora-%s.json", time.Now().UnixMilli(), ident)
		tmp := filepath.Join(l.tmp, name)
		body := Envelope(ident, l.key, text, time.Now())
		if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
			return contract.NewFailure("ZCode mailbox: %s", fileErrorName(err))
		}
		_ = os.Chmod(tmp, 0o600)
		if err := os.Rename(tmp, filepath.Join(l.unread, name)); err != nil {
			return contract.NewFailure("ZCode mailbox: %s", fileErrorName(err))
		}
	}
	l.mu.Lock()
	l.expectedSet[ident] = true
	l.mu.Unlock()
	return nil
}

func fileErrorName(err error) string {
	switch {
	case os.IsNotExist(err):
		return "FileNotFoundError"
	case os.IsPermission(err):
		return "PermissionError"
	}
	return "OSError"
}

// Entered: the entered ids not returned yet (`take_entered` of the relay).
func (l *zcodeDelivery) Entered() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for i := range l.entered {
		if !l.renderedSet[i] {
			l.renderedSet[i] = true
			out = append(out, i)
		}
	}
	sort.Strings(out)
	return out
}

func (l *zcodeDelivery) Pulse() (bool, string, bool) {
	lc := l.tool.launchedByKey(l.key)
	if lc != nil {
		// the life of a spawned conversation is judged from the table of spawned ones —
		// never from the ZCode database, which a turn failure leaves archived
		// (session/close) or silent: that is what detached the session and killed the watch
		// before any retry. The connector judges: it restarts the engine (resume) and
		// replays the messages.
		l.tool.lmu.Lock()
		abandonedOne, pattern, end, holding := lc.Abandoned, lc.AbandonReason, lc.Terminated, lc.Hold
		next, trials := lc.nextTry, lc.resumeAttempts
		firstFrozen := lc.FirstInFlight && !lc.followedFirst
		folder := lc.Folder
		l.tool.lmu.Unlock()
		if abandonedOne {
			// the resume has had its say: the reason goes to the detachment, which the server
			// states in the threads the session leaves.
			return false, pattern, false
		}
		if end {
			// Finish() sets Terminated=true before stopping the process (up to 5 s); if this
			// polling happens during that delay, the end is already decided by the action being
			// reported — not detached here, the report does it on the server side.
			return false, "conversation " + l.key + " ended by Agora", true
		}
		// the polling states the REAL state of the conversation — "held by the live engine"
		// only if there is one.
		if firstFrozen {
			return true, "first turn unwatched (connector restarted): resumed on next wake-up, " +
				"welcome instruction redeposited if its engine died", false
		}
		if d := time.Until(next); d > 0 {
			return true, fmt.Sprintf("conversation without live engine: resuming in %s (attempt %d/%d)",
				d.Round(time.Second), trials, maxResumeAttempts), false
		}
		if holding {
			if !l.tool.liveEngineOf(folder) {
				return true, "conversation marked held but without a live engine: " +
					"will resume on next message", false
			}
			return true, "conversation held by sentinel: turn via live engine " +
				"(no process restart)", false
		}
		return true, "conversation spawned by connector: held by sentinel on next wake-up", false
	}
	r := line(l.tool.base, 6, 500*time.Millisecond, 2*time.Second,
		"SELECT directory, time_archived, time_updated FROM session WHERE id = ?", l.key)
	if r == nil {
		return false, "session " + l.key + " disparue de ZCode", false
	}
	if r[1] != nil {
		return false, "session " + l.key + " archivee dans ZCode", false
	}
	var tu float64
	if len(r) > 2 {
		if n, ok := integer(r[2]); ok {
			tu = float64(n)
		}
	}
	ok, why := l.conversation(tu)
	return ok, why, false
}

func (l *zcodeDelivery) conversation(timeUpdatedMs float64) (bool, string) {
	now := l.clock()
	l.mu.Lock()
	if l.hasVerdict && now-l.verdictAt < signsS {
		v := l.verdict
		l.mu.Unlock()
		return v[0].(bool), v[1].(string)
	}
	last := l.last
	l.mu.Unlock()
	_, err := os.Stat(l.rollout)
	inMemory := err == nil
	ok, why := Verdict(now, last, l.deadS, false, inMemory, timeUpdatedMs)
	if !ok && machine.LockHeld(l.watchLock) {
		ok, why = Verdict(now, last, l.deadS, true, inMemory, timeUpdatedMs)
	}
	l.mu.Lock()
	l.verdict, l.verdictAt, l.hasVerdict = [2]any{ok, why}, now, true
	l.mu.Unlock()
	return ok, why
}

func (l *zcodeDelivery) Refresh(sig contract.Signal) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = l.clock()
	l.hasVerdict = false
	if sig.WithInbox {
		b := sig.Inbox
		l.mailbox = &b
	}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
}

func (l *zcodeDelivery) Detail() string {
	if l.tool.launchedByKey(l.key) != nil {
		return "by the machine connector; when idle, a turn via the live engine of the " +
			"conversation — conversation spawned by connector"
	}
	return "by the machine connector; picked up mid-turn by ZCode, when idle " +
		"par la veille agora attendre"
}

func (l *zcodeDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

// SignalledAt: the last sign of life (kept in the state, for the resume).
func (l *zcodeDelivery) SignalledAt() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

func (l *zcodeDelivery) activeMailbox() *bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.mailbox
}

func (l *zcodeDelivery) Close() error {
	l.mu.Lock()
	if !l.stopped {
		l.stopped = true
		close(l.stop)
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

// watchOver follows `_veille`: a file of ours arriving in read/ is an entered message.
func (l *zcodeDelivery) watchOver() {
	t := time.NewTicker(scanS)
	defer t.Stop()
	for {
		readList := map[string]bool{}
		for _, f := range files(l.read) {
			if i := identOf(filepath.Base(f)); i != "" {
				readList[i] = true
			}
		}
		l.mu.Lock()
		freshOnes := false
		for i := range l.expectedSet {
			if readList[i] && !l.entered[i] {
				l.entered[i] = true
				delete(l.expectedSet, i)
				freshOnes = true
			}
		}
		if freshOnes {
			// C1: a message that really entered is a sign of life.
			l.last = l.clock()
		}
		purge := time.Now().After(l.purgedAt)
		if purge {
			l.purgedAt = time.Now().Add(time.Hour)
		}
		l.mu.Unlock()
		if purge {
			l.purge()
		}
		l.tool.drive(l) // the wake-up of spawned conversations
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
	}
}

func (l *zcodeDelivery) purge() {
	threshold := time.Now().Add(-time.Duration(purgeReadS * float64(time.Second)))
	for _, f := range files(l.read) {
		if identOf(filepath.Base(f)) == "" {
			continue
		}
		if st, err := os.Stat(f); err == nil && st.ModTime().Before(threshold) {
			_ = os.Remove(f)
		}
	}
}

// -- the adapter -----------------------------------------------------------------------

// Listening, AckOnInput, ReplyFooter: the delivery attributes taken from the relay.
func (*ZCode) Listening() bool   { return Listening }
func (*ZCode) AckOnInput() bool  { return AckOnInput }
func (*ZCode) ReplyFooter() bool { return ReplyFooter }

// MultipleSessionsPerProcess: one `zcode-cli` per workspace, which carries all
// its conversations (measured on application 3.14.4).
func (*ZCode) MultipleSessionsPerProcess() bool { return true }

// OpenDelivery follows `ouvrir_livraison`: the session is a `sess_…` and the
// deliverer lock is free. Error: *contract.Refusal.
func (z *ZCode) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	if !ReSession.MatchString(s.Key) {
		return nil, contract.NewRefusal("invalid ZCode session (%s): expected sess_… id", pyjson.ReprString(s.Key))
	}
	v, err := z.machine.Lock(filepath.Join(z.stateDir, "zcode_"+state.Safe(s.Key)+".deliver.lock"))
	if err != nil {
		return nil, contract.NewRefusal("delivery lock failed: %v", err)
	}
	if v == nil {
		return nil, contract.NewAlreadyDeliveredRefusal("another deliverer already holds this ZCode session (deliverer lock)")
	}
	var sign *float64
	if sig.WithSignalledAt {
		f := sig.SignalledAt
		sign = &f
	}
	var mailbox *bool
	if sig.WithInbox {
		b := sig.Inbox
		mailbox = &b
	}
	l, err := newDelivery(z, s, v, z.DeadAfterS(), sign, mailbox)
	if err != nil {
		_ = v.Release()
		return nil, contract.NewRefusal("cannot prepare ZCode mailbox (%s)", fileErrorName(err))
	}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
	return z.deliveries.Keep(s.Key, l), nil
}
