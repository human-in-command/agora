package domain

import (
	"sort"
	"strings"
	"time"
)

// Automatic switch of a session to another subscription (users.auto_switch_on_unavailable).
// A switch costs a handoff and a full context reload, and moves the load it
// reacts to: the rule only acts when the session cannot go on at all.
const (
	// CreditMeasureMaxAge is how old a quota measure may be and still decide a switch.
	CreditMeasureMaxAge = time.Hour

	// CreditWaitingWindow is how long an unanswered message makes its session
	// worth switching.
	CreditWaitingWindow = time.Hour

	// CreditTargetMaxUtilization is the most a subscription may be used to
	// receive a switched session when switching on exhausted credit. The gap
	// with WallThreshold prevents sessions from going back and forth between
	// two nearly exhausted subscriptions.
	CreditTargetMaxUtilization = 70.0

	// LaunchFailureWindow is how recent finished launches must be to count a
	// provider as unavailable for automatic emergency handoff.
	LaunchFailureWindow = time.Hour

	// LaunchFailureThreshold is the minimum number of consecutive failed
	// launches on a provider (with no successful launch since) that marks it
	// unavailable.
	LaunchFailureThreshold = 3

	// HandoffParamCreditSwitch marks a handoff made by the emergency switch in its parameters.
	HandoffParamCreditSwitch = "credit_switch"
)

// UnavailableCause states why a session's subscription cannot serve it.
type UnavailableCause string

const (
	UnavailableCauseExhausted      UnavailableCause = "exhausted"
	UnavailableCauseSuspended      UnavailableCause = "suspended"
	UnavailableCauseLaunchFailures UnavailableCause = "launch_failures"
)

// Label returns the fixed factual cause shown in the emergency handoff brief.
func (c UnavailableCause) Label() string {
	switch c {
	case UnavailableCauseSuspended:
		return "subscription suspended by the human"
	case UnavailableCauseExhausted:
		return "subscription credit exhausted"
	case UnavailableCauseLaunchFailures:
		return "repeated launch failures"
	default:
		return "subscription unavailable"
	}
}

// ProviderLaunchOutcome is one finished launch action on a provider, used to
// detect repeated consecutive launch failures.
type ProviderLaunchOutcome struct {
	Provider   string
	Succeeded  bool
	FinishedAt time.Time
}

// ProviderRepeatedLaunchFailures returns the providers that suffered at least
// LaunchFailureThreshold consecutive failed launches within LaunchFailureWindow
// ending at now, with no successful launch after them. Each value is the
// timestamp of the latest failure in the streak.
func ProviderRepeatedLaunchFailures(outcomes []ProviderLaunchOutcome, now time.Time) map[string]time.Time {
	byProv := make(map[string][]ProviderLaunchOutcome)
	for _, o := range outcomes {
		prov := strings.ToLower(strings.TrimSpace(o.Provider))
		if prov == "" || o.FinishedAt.IsZero() || o.FinishedAt.After(now) || now.Sub(o.FinishedAt) > LaunchFailureWindow {
			continue
		}
		o.Provider = prov
		byProv[prov] = append(byProv[prov], o)
	}
	out := make(map[string]time.Time)
	for prov, list := range byProv {
		sort.SliceStable(list, func(i, j int) bool {
			if !list[i].FinishedAt.Equal(list[j].FinishedAt) {
				return list[i].FinishedAt.After(list[j].FinishedAt)
			}
			// A simultaneous success conservatively breaks a failure streak.
			return list[i].Succeeded && !list[j].Succeeded
		})
		failures := 0
		for _, o := range list {
			if o.Succeeded {
				break
			}
			failures++
		}
		if failures >= LaunchFailureThreshold {
			out[prov] = list[0].FinishedAt
		}
	}
	return out
}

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

// CreditHasRoom reports whether a subscription may receive a session switched on
// exhausted credit: every active window recently measured, at most
// CreditTargetMaxUtilization (70%). A window past its reset is empty again.
// Without a recent measure, there is no room.
func CreditHasRoom(windows []QuotaWindow, scopes []string, now time.Time) bool {
	return CreditHasRoomForCause(windows, scopes, UnavailableCauseExhausted, now)
}

// CreditHasRoomForCause reports whether a subscription may receive a switched
// session for cause: every active window must be recently measured, at most
// CreditTargetMaxUtilization (70%) when switching from exhausted credit (to
// avoid bouncing between two nearly exhausted subscriptions), or strictly below
// WallThreshold (100%) when the source subscription is suspended or suffering
// repeated launch failures (no margin: the target stays usable until exhausted).
func CreditHasRoomForCause(windows []QuotaWindow, scopes []string, cause UnavailableCause, now time.Time) bool {
	measured := false
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if w.Utilization == nil {
			continue
		}
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if !creditMeasureFresh(w, now) {
			return false
		}
		if cause == UnavailableCauseExhausted {
			if *w.Utilization > CreditTargetMaxUtilization {
				return false
			}
		} else if *w.Utilization >= WallThreshold {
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
func MessageHeldBySuspension(heldSince, suspendedAt time.Time) bool {
	return heldSince.After(suspendedAt)
}

// CreditSwitchHistory is what already happened to a session on unavailability switch.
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
	if h.LineageSwitched || !h.LaunchedByAgora || h.Excluded || h.AlreadyRelayed || AutoHandoffBreakerTripped(h.AbandonedCount) {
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
	cause UnavailableCause,
	now time.Time,
) *ArbitrationChoice {
	level := LevelOfRank(rank)
	if level == 0 || level == MaxRank {
		return nil
	}
	var withRoom []AvailableModel
	for _, m := range available {
		if CreditHasRoomForCause(windowsByProvider[m.Account], a.scopesOf(m), cause, now) {
			withRoom = append(withRoom, m)
		}
	}
	return a.Choose(withRoom, accounts, level, nil)
}
