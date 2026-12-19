package connector

// The machine's owner account is disabled by an admin of its organization.
// Odea then refuses the machine's token (403 `account_disabled`) until
// reactivation, without revoking anything. Rather than every loop hammering
// Odea with its own back-off, the connector remembers the refusal and
// returns it itself, without a call, during AccountBackoffS; then a single call
// tries again. Once reactivated, the first call that is no longer refused
// this way lifts the cut: everything resumes with the same token.

import (
	"errors"
	"sync"
	"time"

	"agora/connector/internal/api"
)

// AccountBackoffS: the interval between two tries, account disabled.
const AccountBackoffS = 300

type accountOutage struct {
	mu      sync.Mutex
	refusal *api.Refusal
	upTo    time.Time
	trial   bool // a trial call is in flight
}

// before: the remembered refusal, to be returned without calling Odea; nil
// if the call leaves (no cut, or the time of the trial has come — only one
// at a time).
func (k *accountOutage) before(now time.Time) *api.Refusal {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.refusal == nil {
		return nil
	}
	if !k.trial && !now.Before(k.upTo) {
		k.trial = true
		return nil
	}
	return k.refusal
}

// after: what the call returned. Returns "coupe" at the first cut, "reprise"
// when it is lifted, "" otherwise (the log only says it once). An error that
// is not an Odea refusal (unreachable, timeout) decides nothing.
func (k *accountOutage) after(now time.Time, err error) string {
	var r *api.Refusal
	isRefusal := errors.As(err, &r)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.trial = false
	switch {
	case isRefusal && r.ErrorName == "account_disabled":
		fresh := k.refusal == nil
		k.refusal, k.upTo = r, now.Add(AccountBackoffS*time.Second)
		if fresh {
			return "coupe"
		}
	case k.refusal != nil && (err == nil || isRefusal):
		k.refusal = nil
		return "reprise"
	case k.refusal != nil:
		// Unreachable during the trial: we will try again at the next
		// back-off.
		k.upTo = now.Add(AccountBackoffS * time.Second)
	}
	return ""
}

// keepAccount wraps a call to Odea with the machine's token.
func (c *Connector) keepAccount(f func() (any, error)) (any, error) {
	if r := c.account.before(time.Now()); r != nil {
		return nil, r
	}
	v, err := f()
	if c.refused.after(time.Now(), err) {
		c.Journal("authentication refused repeatedly: checking for an update right away")
		c.wakeUpdate()
	}
	switch c.account.after(time.Now(), err) {
	case "coupe":
		c.Journal("account disabled: " + err.Error() + " — machine and agents stopped; " +
			"retrying every 5 min, will resume automatically when reactivated")
	case "reprise":
		c.Journal("account reactivated: machine resuming")
	}
	return v, err
}
