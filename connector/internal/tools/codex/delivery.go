package codex

// Delivery of a Codex session by the connector:
//   - Deliver hands the message to the daemon (Daemon.Deposit: turn/steer in the
//     middle of a turn, thread/queue/add otherwise) under the client identifier
//     `agora-<message number>`; a message already handed over is never handed
//     over twice;
//   - daemon unreachable or incomplete: the letter goes into the session's box
//     (mailbox.go), collected by the Stop hook at the end of a turn, or poured into
//     the daemon as soon as it comes back (watch, every 2 s);
//   - Pulse: the session is over when the SessionEnd hook said so, or when the
//     daemon says its thread is unloaded (thread/closed, notLoaded); without a
//     daemon, we cannot know: it is considered alive.
//   - a single deliverer per session: the lock `<etat>/codex/<thread>.deliver.lock`.

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// watchPeriod: the fallback box is poured into the returned daemon at this
// rate.
const watchPeriod = 2 * time.Second

type codexDelivery struct {
	tool    *Codex
	key     string
	mailbox string
	lock    contract.Lock

	mu         sync.Mutex
	sid        int64
	handed     map[string]bool
	lane       string
	stop       chan struct{}
	stoppedOne bool
}

// DeliverCondition: contract.Delivers.
func (c *Codex) DeliverCondition(s *contract.LocalSession) string {
	if s != nil && c.deliveries.De(s) != nil {
		return ""
	}
	return "no deliverer: session is handed over to the connector on its first turn (SessionStart hook)"
}

// OpenDelivery: contract.Delivers.
func (c *Codex) OpenDelivery(s *contract.LocalSession, sig contract.Signal) (contract.Delivery, error) {
	if s == nil || !ThreadRe.MatchString(s.Key) {
		return nil, contract.NewRefusal("invalid Codex session: expected thread identifier")
	}
	if err := prepareMailbox(mailboxOf(c.mailboxes, s.Key)); err != nil {
		return nil, contract.NewRefusal("cannot prepare Codex mailbox (%v)", err)
	}
	v, err := c.machine.Lock(filepath.Join(c.mailboxes, state.Safe(s.Key)+".deliver.lock"))
	if err != nil {
		return nil, contract.NewRefusal("delivery lock failed: %v", err)
	}
	if v == nil {
		return nil, contract.NewAlreadyDeliveredRefusal("another deliverer already holds this Codex session (deliverer lock)")
	}
	l := &codexDelivery{tool: c, key: s.Key, mailbox: mailboxOf(c.mailboxes, s.Key), lock: v,
		handed: map[string]bool{}, stop: make(chan struct{})}
	if s.WithSessionID {
		l.sid = s.SessionID
	}
	if sig.WithSessionID {
		l.sid = sig.SessionID
	}
	c.Daemon() // the connection is made in the background
	go l.watchOver()
	return c.deliveries.Keep(s.Key, l), nil
}

// clientIdent: the client identifier of a message (`agora-<number>`), or, for a
// connector notice (without a number), by the hash of its text.
func clientIdent(text string, msg map[string]any) string {
	if msg != nil {
		if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
			return "agora-" + state.Safe(pyjson.Str(v))
		}
	}
	h := sha1.Sum([]byte(text))
	return fmt.Sprintf("agora-avis-%s-%d", hex.EncodeToString(h[:])[:12], time.Now().UnixMilli())
}

// Deliver: contract.Delivery.
func (l *codexDelivery) Deliver(text string, msg map[string]any) error {
	client := clientIdent(text, msg)
	l.mu.Lock()
	if l.handed[client] {
		l.mu.Unlock()
		return nil
	}
	l.mu.Unlock()
	model, effort := l.tool.spawnModelEffort(l.key)
	lane, err := l.tool.Daemon().Deposit(l.key, client, text, model, effort)
	if errors.Is(err, ErrDaemonMissing) {
		// End of turn only: the box, collected by the Stop hook or poured into the
		// daemon when it returns.
		if e := depositLetter(l.mailbox, client, text); e != nil {
			return contract.NewFailure("Codex daemon unreachable and fallback mailbox failed (%v)", e)
		}
		lane = "mailbox (end of turn)"
		err = nil
	}
	if err != nil {
		return contract.NewFailure("deposit to Codex daemon: %v", err)
	}
	l.mu.Lock()
	l.handed[client] = true
	l.lane = lane
	l.mu.Unlock()
	return nil
}

// watchOver: pours the fallback box into the returned daemon.
func (l *codexDelivery) watchOver() {
	t := time.NewTicker(watchPeriod)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		d := l.tool.daemonIfStarted()
		if d == nil || !pending(l.mailbox) {
			continue
		}
		if ready, complete, _ := d.State(); !ready || !complete {
			continue
		}
		model, effort := l.tool.spawnModelEffort(l.key)
		for _, x := range collectLetters(l.mailbox) {
			if _, err := d.Deposit(l.key, x.ID, x.Text, model, effort); err != nil {
				// put back into the box: the Stop hook or the next watch
				_ = depositLetterForced(l.mailbox, x)
				break
			}
		}
	}
}

// depositLetterForced: puts a collected letter back into waiting (its id is
// already in read/: it is removed from there first).
func depositLetterForced(b string, x letter) error {
	_, r, _ := mailboxFolders(b)
	if x.ID != "" {
		m, _ := filepath.Glob(filepath.Join(r, "*-agora-"+x.ID+".json"))
		for _, f := range m {
			_ = os.Remove(f)
		}
	}
	return depositLetter(b, x.ID, x.Text)
}

// Pulse: contract.Delivery.
func (l *codexDelivery) Pulse() (bool, string, bool) {
	if finishedOne(l.tool.mailboxes, l.key) {
		return false, "Codex session ended (SessionEnd hook)", false
	}
	if d := l.tool.daemonIfStarted(); d != nil {
		if st, _, ok := d.KnownStatus(l.key); ok && st.Type == NotLoadedStatus {
			return false, "Codex thread unloaded from daemon (session closed)", false
		}
	}
	return true, "", false
}

// Refresh: contract.Delivery — a resume (SessionStart resume) erases a
// noted end.
func (l *codexDelivery) Refresh(sig contract.Signal) {
	if sig.WithSessionID {
		l.mu.Lock()
		l.sid = sig.SessionID
		l.mu.Unlock()
	}
}

// Detail: contract.Delivery.
func (l *codexDelivery) Detail() string {
	d := l.tool.daemonIfStarted()
	if d == nil {
		return "via Codex daemon (not connected yet)"
	}
	ready, complete, reason := d.State()
	if ready && complete {
		return "via Codex daemon: thread/queue/add when idle, turn/steer mid-turn"
	}
	return "at turn end only (Stop hook): " + contract.Truncate(reason, 120)
}

// SessionID: contract.Delivery.
func (l *codexDelivery) SessionID() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sid
}

// Close: contract.Delivery.
func (l *codexDelivery) Close() error {
	l.mu.Lock()
	if l.stoppedOne {
		l.mu.Unlock()
		return nil
	}
	l.stoppedOne = true
	close(l.stop)
	l.mu.Unlock()
	l.tool.deliveries.Forget(l.key, l)
	if l.lock != nil {
		return l.lock.Release()
	}
	return nil
}
