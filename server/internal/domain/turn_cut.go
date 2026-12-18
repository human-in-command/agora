package domain

import "time"

// A turn cut by a usage limit leaves unfinished work. The session carries that fact
// (a failed turn of kind quota, reported by its connector) until a turn ends
// normally. The rules below decide what Odea does with it; none reads a text.
const (
	// TurnCutMaxWait is the longest a session waits for a limit the tool says will
	// lift: beyond it, the session moves to the next subscription.
	TurnCutMaxWait = 10 * time.Minute

	// LineageLeftWindow is how long an account the session's lineage left is no
	// target for it. After it, the account may serve again.
	LineageLeftWindow = 24 * time.Hour
)

// TurnCutAction is what the relay does with a session whose turn a limit cut.
type TurnCutAction string

const (
	TurnCutSwitch TurnCutAction = "switch" // move to the next subscription now
	TurnCutWait   TurnCutAction = "wait"   // the limit lifts soon: wait for it
	TurnCutHold   TurnCutAction = "hold"   // already waiting: nothing to do yet
	TurnCutResume TurnCutAction = "resume" // the wait is over and the limit is gone
)

// TurnCutResetsAt returns when the limit that blocks a model of these scopes
// lifts, only when every blocking window states its own reset time. A time Odea
// computed (the default after an out-of-credit refusal, the end of a pause curve)
// is no statement: with one of them, or with no reset at all, the time is unknown.
func TurnCutResetsAt(windows []QuotaWindow, scopes []string, now time.Time) *time.Time {
	var latest *time.Time
	blocking := false
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if !WindowEnabled(w, now) || w.Utilization == nil || *w.Utilization < WallThreshold {
			continue
		}
		blocking = true
		if w.ResetsAt == nil || !ResetIsStated(w) {
			return nil
		}
		if latest == nil || w.ResetsAt.After(*latest) {
			r := w.ResetsAt.UTC()
			latest = &r
		}
	}
	if !blocking {
		return nil
	}
	return latest
}

// DecideTurnCut applies the rule to a session whose turn was cut. waitUntil is the
// time it already waits for (nil when it does not); limitOn says whether a limit
// still blocks its subscription; resetsAt is TurnCutResetsAt.
func DecideTurnCut(waitUntil *time.Time, limitOn bool, resetsAt *time.Time, now time.Time) (TurnCutAction, time.Time) {
	if waitUntil != nil {
		if now.Before(waitUntil.Add(CreditResetWakeDelay)) {
			return TurnCutHold, *waitUntil
		}
		// A session waits once: when the limit holds past its time, it moves.
		if limitOn {
			return TurnCutSwitch, time.Time{}
		}
		return TurnCutResume, *waitUntil
	}
	if resetsAt != nil && resetsAt.After(now) && resetsAt.Sub(now) <= TurnCutMaxWait {
		return TurnCutWait, *resetsAt
	}
	return TurnCutSwitch, time.Time{}
}

// LeftAccount is an account a session's lineage was moved away from.
type LeftAccount struct {
	AccountID int64
	LeftAt    time.Time
}

// LeftAccountsTried turns the accounts the lineage left in the last
// LineageLeftWindow into excluded targets, whole accounts: the session never goes
// back to one of them, however many accounts it has left. After the window an
// account serves again.
func LeftAccountsTried(left []LeftAccount, now time.Time) []TriedAttempt {
	var out []TriedAttempt
	for _, l := range left {
		if l.AccountID <= 0 || l.LeftAt.After(now) || now.Sub(l.LeftAt) >= LineageLeftWindow {
			continue
		}
		out = append(out, TriedAttempt{Account: l.AccountID})
	}
	return out
}

// TurnCutAwaitsSession: a session whose turn a limit cut has work waiting, whatever
// else says the subscription is unavailable.
func TurnCutAwaitsSession(cutAt *time.Time, neverWorked bool) bool {
	return cutAt != nil && !neverWorked
}
