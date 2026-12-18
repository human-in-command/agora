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

	// CreditTargetMaxUtilizationOnLaunchFailures is the most a subscription may
	// be used to receive a switched session when switching on repeated launch
	// failures. Leaving margin prevents a burst of relays from exhausting a
	// nearly full target in turn.
	CreditTargetMaxUtilizationOnLaunchFailures = 85.0

	// CreditTargetCooldown is how long a subscription that just received an
	// automatic switch is left alone before receiving another one, unless a
	// quota measure taken after that switch confirms it is at or below
	// CreditTargetMaxUtilization (70%).
	CreditTargetCooldown = 5 * time.Minute

	// CreditResumeThreshold is the utilization percentage below which a fresh
	// quota reading wakes credit-paused sessions on that provider.
	CreditResumeThreshold = 95.0

	// CreditResetWakeDelay is the grace delay after a quota window's resets_at
	// before the server wakes credit-paused sessions automatically.
	CreditResetWakeDelay = 30 * time.Second

	// CreditRefusalRearmDelay is the minimum pause re-arm duration when a
	// provider still refuses a session with out-of-credit / 429 after wake.
	CreditRefusalRearmDelay = 5 * time.Minute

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
	UnavailableCauseNoteExpired    UnavailableCause = "note_deadline_expired"
	UnavailableCauseTurnCut        UnavailableCause = "turn_cut"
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
	case UnavailableCauseTurnCut:
		return "turn cut by a usage limit"
	case UnavailableCauseNoteExpired:
		return "predecessor did not deposit a handoff note before the deadline"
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

// splitWindowsByAccount groups quota windows by ToolAccountID when multiple
// distinct non-zero accounts share the same provider. A single-account (or
// unkeyed) slice returns nil so callers evaluate windows flatly.
func splitWindowsByAccount(windows []QuotaWindow) [][]QuotaWindow {
	var order []int64
	byAcc := make(map[int64][]QuotaWindow)
	for _, w := range windows {
		if w.ToolAccountID <= 0 {
			continue
		}
		if _, seen := byAcc[w.ToolAccountID]; !seen {
			order = append(order, w.ToolAccountID)
		}
		byAcc[w.ToolAccountID] = append(byAcc[w.ToolAccountID], w)
	}
	if len(order) <= 1 {
		return nil
	}
	groups := make([][]QuotaWindow, 0, len(order))
	for _, id := range order {
		groups = append(groups, byAcc[id])
	}
	return groups
}

// CreditHasRoomForCause reports whether a subscription may receive a switched
// session for cause: every active window must be recently measured, at most
// CreditTargetMaxUtilization (70%) when switching from exhausted credit, at most
// CreditTargetMaxUtilizationOnLaunchFailures (85%) when switching from repeated
// launch failures, or strictly below WallThreshold (100%) when the source
// subscription is suspended by the human. When multiple accounts share the same
// provider, the provider has room if at least one of its accounts has room.
func CreditHasRoomForCause(windows []QuotaWindow, scopes []string, cause UnavailableCause, now time.Time) bool {
	if groups := splitWindowsByAccount(windows); len(groups) > 0 {
		for _, g := range groups {
			if singleAccountHasRoomForCause(g, scopes, cause, now) {
				return true
			}
		}
		return false
	}
	return singleAccountHasRoomForCause(windows, scopes, cause, now)
}

func singleAccountHasRoomForCause(windows []QuotaWindow, scopes []string, cause UnavailableCause, now time.Time) bool {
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
		switch cause {
		case UnavailableCauseExhausted, UnavailableCauseTurnCut:
			// a turn cut by a limit moves like an exhausted subscription
			if *w.Utilization > CreditTargetMaxUtilization {
				return false
			}
		case UnavailableCauseLaunchFailures:
			if *w.Utilization > CreditTargetMaxUtilizationOnLaunchFailures {
				return false
			}
		default:
			if *w.Utilization >= WallThreshold {
				return false
			}
		}
		measured = true
	}
	return measured
}

// RecentCreditSwitch records one recent automatic switch toward a target
// provider, used to enforce CreditTargetCooldown per target provider.
type RecentCreditSwitch struct {
	TargetProvider string
	SwitchedAt     time.Time
}

// LatestCreditSwitchByProvider returns the most recent switch timestamp per
// target provider within CreditTargetCooldown ending at now.
func LatestCreditSwitchByProvider(switches []RecentCreditSwitch, now time.Time) map[string]time.Time {
	out := make(map[string]time.Time)
	cutoff := now.Add(-CreditTargetCooldown)
	for _, sw := range switches {
		prov := strings.ToLower(strings.TrimSpace(sw.TargetProvider))
		if prov == "" || sw.SwitchedAt.IsZero() || sw.SwitchedAt.After(now) || !sw.SwitchedAt.After(cutoff) {
			continue
		}
		if prev, ok := out[prov]; !ok || sw.SwitchedAt.After(prev) {
			out[prov] = sw.SwitchedAt
		}
	}
	return out
}

// CreditTargetReady reports whether a target subscription is out of its
// post-switch cooldown at now. Without a recent switch (lastSwitchAt is zero),
// or once CreditTargetCooldown (5 minutes) has elapsed since lastSwitchAt, the
// target is ready. Inside the cooldown window, it becomes ready early only when
// every active window in scopes has been measured after lastSwitchAt and sits
// at or below CreditTargetMaxUtilization (70%).
func CreditTargetReady(windows []QuotaWindow, scopes []string, lastSwitchAt time.Time, now time.Time) bool {
	if lastSwitchAt.IsZero() || !now.Before(lastSwitchAt.Add(CreditTargetCooldown)) {
		return true
	}
	if groups := splitWindowsByAccount(windows); len(groups) > 0 {
		for _, g := range groups {
			if singleAccountTargetReady(g, scopes, lastSwitchAt, now) {
				return true
			}
		}
		return false
	}
	return singleAccountTargetReady(windows, scopes, lastSwitchAt, now)
}

func singleAccountTargetReady(windows []QuotaWindow, scopes []string, lastSwitchAt time.Time, now time.Time) bool {
	measured := false
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if w.Utilization == nil {
			continue
		}
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if !w.MeasuredAt.After(lastSwitchAt) || !creditMeasureFresh(w, now) {
			return false
		}
		if *w.Utilization > CreditTargetMaxUtilization {
			return false
		}
		measured = true
	}
	return measured
}

// CreditSwitchAction is the decision taken for a blocked session by the relay
// circuit breaker.
type CreditSwitchAction string

const (
	CreditSwitchActionSwitch CreditSwitchAction = "switch"
	CreditSwitchActionPause  CreditSwitchAction = "pause"
)

// DecideCreditSwitchAction applies the relay circuit breaker in pure domain:
// when the session's history forbids another switch (for instance, its lineage
// was already relayed) or no target passes the margin and cooldown checks, the
// session is not switched — it stays paused cleanly.
func DecideCreditSwitchAction(h CreditSwitchHistory, target *ArbitrationChoice, now time.Time) CreditSwitchAction {
	if target == nil || !CreditSwitchAllowed(h, now) {
		return CreditSwitchActionPause
	}
	return CreditSwitchActionSwitch
}

// QuotaDroppedBelowResume reports whether any updated quota window brought a
// previously exhausted (>= WallThreshold) window strictly below
// CreditResumeThreshold (95%).
func QuotaDroppedBelowResume(prev, updated []QuotaWindow) bool {
	type key struct {
		accountID int64
		scope     string
		window    string
	}
	wasExhausted := make(map[key]bool)
	for _, w := range prev {
		if w.Utilization != nil && *w.Utilization >= WallThreshold {
			wasExhausted[key{
				accountID: w.ToolAccountID,
				scope:     strings.ToLower(strings.TrimSpace(w.Scope)),
				window:    NormalizeQuotaWindow(w.WindowName),
			}] = true
		}
	}
	if len(wasExhausted) == 0 {
		return false
	}
	for _, w := range updated {
		if w.Utilization == nil || *w.Utilization >= CreditResumeThreshold {
			continue
		}
		k := key{
			accountID: w.ToolAccountID,
			scope:     strings.ToLower(strings.TrimSpace(w.Scope)),
			window:    NormalizeQuotaWindow(w.WindowName),
		}
		if wasExhausted[k] {
			return true
		}
	}
	return false
}

// CreditResetDueForWake reports whether an exhausted quota window has passed
// its reset time plus CreditResetWakeDelay (30s) and is still within
// CreditMeasureMaxAge of its reset, so paused sessions should be woken.
func CreditResetDueForWake(w QuotaWindow, now time.Time) bool {
	if w.Utilization == nil || *w.Utilization < WallThreshold || w.ResetsAt == nil {
		return false
	}
	if !w.MeasuredAt.IsZero() && !w.MeasuredAt.Before(*w.ResetsAt) {
		return false
	}
	wakeAt := w.ResetsAt.Add(CreditResetWakeDelay)
	if now.Before(wakeAt) {
		return false
	}
	return now.Sub(*w.ResetsAt) <= CreditMeasureMaxAge
}

// CreditResetDueForWakeWindow returns the most recently reset exhausted window
// matching scopes that has passed resets_at + CreditResetWakeDelay (30s) and is
// still within CreditMeasureMaxAge of its reset, or nil when none is due.
func CreditResetDueForWakeWindow(windows []QuotaWindow, scopes []string, now time.Time) *QuotaWindow {
	var latest *QuotaWindow
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if !CreditResetDueForWake(w, now) {
			continue
		}
		if latest == nil || w.ResetsAt.After(*latest.ResetsAt) {
			cp := w
			latest = &cp
		}
	}
	return latest
}

// OutOfCreditResetsAt computes the resets_at timestamp stored when a provider
// refuses a session with out-of-credit / 429: at least now + CreditRefusalRearmDelay
// (5 minutes), or the provider-reported resetsAt when it is further in the future.
func OutOfCreditResetsAt(reported *time.Time, now time.Time) time.Time {
	floor := now.UTC().Add(CreditRefusalRearmDelay)
	if reported != nil && !reported.IsZero() && reported.UTC().After(floor) {
		return reported.UTC()
	}
	return floor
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
	LaunchedByAgora bool
	AlreadyRelayed  bool
	// AbandonedAutoCount: abandoned automatic relays of this session; at the
	// breaker threshold the session receives no further automatic relay,
	// credit switches included.
	AbandonedAutoCount int
	LastAbandonedAt    *time.Time
}

// CreditSwitchAllowed reports whether the history of a session lets it be switched.
// A lineage may be switched again and again: what prevents going back and forth is
// the accounts it left in the last day, which are no target (LeftAccountsTried).
func CreditSwitchAllowed(h CreditSwitchHistory, now time.Time) bool {
	if !h.LaunchedByAgora || h.AlreadyRelayed ||
		AutoHandoffBreakerTripped(h.AbandonedAutoCount) {
		return false
	}
	return h.LastAbandonedAt == nil || !now.Before(h.LastAbandonedAt.Add(time.Hour))
}

// DuplicateRelaunch reports whether the requester launched the same work again in
// the same thread under the same role after the blocked session started (#1007):
// the failed session is then ended, not relayed. Only a session that never wrote
// and never finished a turn is ended this way — one with real work is left alone —
// and only a later launch still alive counts (the query already excludes failed
// ones).
func DuplicateRelaunch(laterAliveLaunches int, neverWorked bool) bool {
	return neverWorked && laterAliveLaunches > 0
}

// ChooseCreditSwitchTarget picks the model a session of this level moves to, among
// the available ones; nil when no other subscription has room at the same level
// or every candidate is still in its post-switch cooldown.
// The max level has no substitute.
func (a Arbiter) ChooseCreditSwitchTarget(
	available []AvailableModel,
	accounts map[string]QuotaAccount,
	windowsByProvider map[string][]QuotaWindow,
	lastSwitchByProvider map[string]time.Time,
	rank int,
	cause UnavailableCause,
	now time.Time,
) *ArbitrationChoice {
	level := LevelOfRank(rank)
	if level == 0 || level == MaxRank {
		return nil
	}
	var withRoom []AvailableModel
	inCooldown := make(map[int]bool)
	readyOfTier := make(map[BillingTier]bool)
	tierOfCandidate := make(map[int]BillingTier)
	for _, m := range available {
		scopes := a.scopesOf(m)
		windows := windowsByProvider[m.Account]
		tier := a.tierOf(m.Account)
		// A local or free subscription that cannot be measured is accepted: it
		// has no quota to run out of. Pause and repeated failures are already
		// out of the candidates (Arbiter.keepsOut, the failing providers).
		unmeasured := (tier == BillingTierLocal || tier == BillingTierFree) && !hasLiveWindow(windows, scopes, now)
		if !unmeasured && !CreditHasRoomForCause(windows, scopes, cause, now) {
			continue
		}
		provKey := strings.ToLower(strings.TrimSpace(m.Account))
		ready := unmeasured || CreditTargetReady(windows, scopes, lastSwitchByProvider[provKey], now)
		if tier == BillingTierPaid && !ready {
			continue // the paid tier keeps today's cooldown
		}
		idx := len(withRoom)
		withRoom = append(withRoom, m)
		tierOfCandidate[idx] = tier
		if !ready {
			inCooldown[idx] = true
		} else {
			readyOfTier[tier] = true
		}
	}
	// The relay cooldown only chooses between subscriptions of the same tier: a
	// free or local one in cooldown is dropped when another of its tier is ready,
	// kept when it is the only one — never replaced by a paid one.
	var kept []AvailableModel
	for i, m := range withRoom {
		if inCooldown[i] && readyOfTier[tierOfCandidate[i]] {
			continue
		}
		kept = append(kept, m)
	}
	withRoom = kept
	return a.Choose(withRoom, accounts, level, nil)
}

// hasLiveWindow reports whether a subscription has a measured window, still running,
// for these scopes: without one, nothing says how full it is.
func hasLiveWindow(windows []QuotaWindow, scopes []string, now time.Time) bool {
	for _, w := range filterWindowsByScopes(windows, scopes) {
		if w.Utilization != nil && (w.ResetsAt == nil || w.ResetsAt.After(now)) {
			return true
		}
	}
	return false
}
