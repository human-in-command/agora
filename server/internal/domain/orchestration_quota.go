package domain

import (
	"math"
	"strings"
	"time"
)

// Quota account saturation and window evaluation.

// Credit thresholds: those a subscription shows, and the failover switch (see credit_switch.go).
const (
	PreventiveThreshold         = 90.0
	PreventiveThreshold5hBase   = 90.0
	MarginPerExtraActiveSession = 4.0
	MarginPerIdleSession        = 1.5
	PreventiveThreshold5hFloor  = 68.0
	EarlyStopLaunchGap5h        = 5.0
	WallThreshold               = 100.0

	// DefaultAutoSwitchOnUnavailable keeps automatic failover on unavailable
	// subscriptions disabled until explicitly enabled by the operator.
	DefaultAutoSwitchOnUnavailable = false

	// DefaultAutoSuccessorThreshold is the default context token threshold for
	// automatic session handoff when users.auto_successor_threshold is NULL.
	DefaultAutoSuccessorThreshold = 300000
	MinAutoSuccessorThreshold     = 150000
	MaxAutoSuccessorThreshold     = 900000

	// EndWithoutThreadActiveWindow is the post-warning wake-up trail window
	// during which a session's reaction to the warning breadcrumb does not
	// reset the threadless grace timer.
	EndWithoutThreadActiveWindow = 10 * time.Minute
)

// AccountCreditState represents the credit pressure classification of an account scope.
type AccountCreditState string

const (
	CreditStateOK         AccountCreditState = "ok"
	CreditStatePreventive AccountCreditState = "preventive"
	CreditStateWall       AccountCreditState = "wall"
)

// ValidQuotas filters out negative or expired quota windows.
func (a QuotaAccount) ValidQuotas() map[string]float64 {
	out := make(map[string]float64, len(a.Quotas))
	for win, util := range a.Quotas {
		if util < 0 || math.IsNaN(util) || math.IsInf(util, 0) {
			continue
		}
		if !a.Now.IsZero() && a.Resets != nil {
			if reset := a.Resets[win]; reset != nil && !reset.After(a.Now) {
				continue
			}
		}
		out[win] = util
	}
	return out
}

func (a QuotaAccount) matchedScopes(applicable []string) []QuotaAccount {
	if len(a.Scopes) == 0 {
		return nil
	}
	var matched []QuotaAccount
	for _, sc := range applicable {
		if sub, ok := a.Scopes[sc]; ok {
			matched = append(matched, sub)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	if sub, ok := a.Scopes[""]; ok {
		return []QuotaAccount{sub}
	}
	// Every scope on this account is named and none applies: falling back to all
	// scopes would let an unrelated saturated scope block this launch.
	return nil
}

// IsSaturated reports whether any active window has reached the 100% ceiling.
func (a QuotaAccount) IsSaturated() bool {
	if len(a.Scopes) > 0 && len(a.Quotas) == 0 {
		for _, sub := range a.Scopes {
			if sub.IsSaturated() {
				return true
			}
		}
		return false
	}
	for _, u := range a.ValidQuotas() {
		if u >= SaturationThreshold {
			return true
		}
	}
	return false
}

// IsSaturatedFor reports whether any applicable quota scope is saturated.
func (a QuotaAccount) IsSaturatedFor(applicable []string) bool {
	if len(a.Scopes) == 0 {
		return a.IsSaturated()
	}
	for _, sub := range a.matchedScopes(applicable) {
		if sub.IsSaturated() {
			return true
		}
	}
	return false
}

// PreventiveThreshold5h computes the dynamic preventive threshold on the 5h window.
func PreventiveThreshold5h(provider string, activeSessions, idleSessions int, base, floor float64) float64 {
	if base <= 0 {
		base = PreventiveThreshold5hBase
	}
	if floor <= 0 {
		floor = PreventiveThreshold5hFloor
	}
	extraAct := activeSessions - 1
	if extraAct < 0 {
		extraAct = 0
	}
	idle := idleSessions
	if idle < 0 {
		idle = 0
	}
	if idle > AccountRestMax {
		idle = AccountRestMax
	}
	if extraAct == 0 && idle == 0 {
		return base
	}
	removal := CautionFactor(provider) * (float64(extraAct)*MarginPerExtraActiveSession + float64(idle)*MarginPerIdleSession)
	val := base - removal
	if val < floor {
		return floor
	}
	return val
}

// WindowEnabled reports whether a measured quota window is valid and not yet reset.
func WindowEnabled(w QuotaWindow, now time.Time) bool {
	if w.Utilization == nil || *w.Utilization < 0 || math.IsNaN(*w.Utilization) {
		return false
	}
	if w.ResetsAt != nil && !now.IsZero() && !w.ResetsAt.After(now) {
		return false
	}
	return true
}

func filterWindowsByScopes(windows []QuotaWindow, scopes []string) []QuotaWindow {
	if len(scopes) == 0 {
		return windows
	}
	allowed := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		allowed[strings.ToLower(strings.TrimSpace(s))] = true
	}
	var matched []QuotaWindow
	for _, w := range windows {
		if allowed[strings.ToLower(strings.TrimSpace(w.Scope))] {
			matched = append(matched, w)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	var general []QuotaWindow
	for _, w := range windows {
		if strings.TrimSpace(w.Scope) == "" {
			general = append(general, w)
		}
	}
	if len(general) > 0 {
		return general
	}
	// Every window carries a scope, and none is applicable: applying them
	// would let one scope's quota block models of another scope. Unscoped
	// accounts never reach this point (their windows are general above).
	return nil
}

func windowOrder(name string) int {
	switch name {
	case "5h":
		return 0
	case "semaine", "week":
		return 1
	case "cycle":
		return 2
	default:
		return 9
	}
}

// EvaluateAccountState classifies an account's active quota windows into ok, preventive, or wall.
func EvaluateAccountState(
	windows []QuotaWindow,
	now time.Time,
	preventiveThreshold float64,
	preventiveThreshold5h float64,
	wallThreshold float64,
	scopes []string,
) (AccountCreditState, *QuotaWindow) {
	if preventiveThreshold <= 0 {
		preventiveThreshold = PreventiveThreshold
	}
	if preventiveThreshold5h <= 0 {
		preventiveThreshold5h = preventiveThreshold
	}
	if wallThreshold <= 0 {
		wallThreshold = WallThreshold
	}

	scoped := filterWindowsByScopes(windows, scopes)
	var active []QuotaWindow
	for _, w := range scoped {
		if WindowEnabled(w, now) {
			active = append(active, w)
		}
	}
	if len(active) == 0 {
		return CreditStateOK, nil
	}

	pickCritical := func(list []QuotaWindow) *QuotaWindow {
		best := list[0]
		for _, w := range list[1:] {
			bu, wu := *best.Utilization, *w.Utilization
			if wu > bu || (wu == bu && windowOrder(w.WindowName) < windowOrder(best.WindowName)) {
				best = w
			}
		}
		return &best
	}

	var walls []QuotaWindow
	for _, w := range active {
		if *w.Utilization >= wallThreshold {
			walls = append(walls, w)
		}
	}
	if len(walls) > 0 {
		return CreditStateWall, pickCritical(walls)
	}

	var prevs []QuotaWindow
	for _, w := range active {
		thresh := preventiveThreshold
		if w.WindowName == "5h" {
			thresh = preventiveThreshold5h
		}
		if *w.Utilization >= thresh {
			prevs = append(prevs, w)
		}
	}
	if len(prevs) > 0 {
		return CreditStatePreventive, pickCritical(prevs)
	}
	return CreditStateOK, nil
}
