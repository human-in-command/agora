package domain

import "time"

// Automatic switch of a session to another subscription (users.auto_switch_on_quota).
// A switch costs a handoff and a full context reload, and moves the load it
// reacts to: the rule only acts when the session cannot go on at all.
const (
	// CreditMeasureMaxAge is how old a quota measure may be and still decide a switch.
	CreditMeasureMaxAge = time.Hour

	// CreditWaitingWindow is how long an unanswered message makes its session
	// worth switching.
	CreditWaitingWindow = time.Hour

	// CreditTargetMaxUtilization is the most a subscription may be used to
	// receive a switched session. The gap with WallThreshold prevents sessions
	// from going back and forth between two nearly exhausted subscriptions.
	CreditTargetMaxUtilization = 70.0

	// HandoffParamCreditSwitch marks a handoff made by the switch in its parameters.
	HandoffParamCreditSwitch = "credit_switch"
)

func creditMeasureFresh(w QuotaWindow, now time.Time) bool {
	return !w.MeasuredAt.IsZero() && now.Sub(w.MeasuredAt) <= CreditMeasureMaxAge
}

// CreditExhausted returns the window that blocks a model of these scopes, from a
// recent measure; nil when none does.
func CreditExhausted(windows []QuotaWindow, scopes []string, now time.Time) *QuotaWindow {
	var worst *QuotaWindow
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if !WindowEnabled(w, now) || !creditMeasureFresh(w, now) || *w.Utilization < WallThreshold {
			continue
		}
		if worst == nil || *w.Utilization > *worst.Utilization {
			blocking := w
			worst = &blocking
		}
	}
	return worst
}

// CreditHasRoom reports whether a subscription may receive a switched session on
// a model of these scopes: every window recently measured, at most
// CreditTargetMaxUtilization. A window past its reset is empty again. Without a
// recent measure, there is no room.
func CreditHasRoom(windows []QuotaWindow, scopes []string, now time.Time) bool {
	measured := false
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if w.Utilization == nil {
			continue
		}
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if !creditMeasureFresh(w, now) || *w.Utilization > CreditTargetMaxUtilization {
			return false
		}
		measured = true
	}
	return measured
}

// MessageAwaitsSession reports whether a message left unanswered since waitingSince
// still makes its session worth switching.
func MessageAwaitsSession(waitingSince *time.Time, now time.Time) bool {
	return waitingSince != nil && !waitingSince.After(now) && now.Sub(*waitingSince) <= CreditWaitingWindow
}

// MessageHeldBySuspension reports whether a message not delivered since heldSince came
// after the subscription was suspended. However long it waits, it still awaits its session.
func MessageHeldBySuspension(heldSince *time.Time, suspendedAt time.Time) bool {
	return heldSince != nil && heldSince.After(suspendedAt)
}

// CreditSwitchHistory is what already happened to a session on exhausted credit.
type CreditSwitchHistory struct {
	// LineageSwitched: the session, or one it succeeds, was already switched.
	LineageSwitched bool
	LaunchedByAgora bool
	// Excluded: the human refused automatic handoffs for this session.
	Excluded        bool
	AlreadyRelayed  bool
	AbandonedCount  int
	LastAbandonedAt *time.Time
}

// CreditSwitchAllowed reports whether the history of a session lets it be switched.
func CreditSwitchAllowed(h CreditSwitchHistory, now time.Time) bool {
	if h.LineageSwitched || !h.LaunchedByAgora || h.Excluded || h.AlreadyRelayed || h.AbandonedCount >= 2 {
		return false
	}
	return h.LastAbandonedAt == nil || !now.Before(h.LastAbandonedAt.Add(time.Hour))
}

// ChooseCreditSwitchTarget picks the model a session of this level moves to, among
// the available ones; nil when no other subscription has room at the same level.
// The max level has no substitute.
func (a Arbiter) ChooseCreditSwitchTarget(
	available []AvailableModel,
	accounts map[string]QuotaAccount,
	windowsByProvider map[string][]QuotaWindow,
	rank int,
	now time.Time,
) *ArbitrationChoice {
	level := LevelOfRank(rank)
	if level == 0 || level == MaxRank {
		return nil
	}
	var withRoom []AvailableModel
	for _, m := range available {
		if CreditHasRoom(windowsByProvider[m.Account], a.scopesOf(m), now) {
			withRoom = append(withRoom, m)
		}
	}
	return a.Choose(withRoom, accounts, level, nil, nil)
}
