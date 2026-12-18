package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Single trial of a free account (#1022). When the pause of a free account ends and
// the tool never said when its limit lifts (the pause is Odea's own curve), nothing
// tells that the account works again. One launch tries it; the others choose
// elsewhere until that launch has had a successful turn, and the try expires when it
// never gives a result. The lock is the "trial" key of the account's capabilities,
// beside "backoff", and any write of the pause (a new failure, a success) ends it.

const (
	// TrialKey is the capabilities key of the single trial.
	TrialKey = "trial"
	// TrialWindow is how long a trial holds the account without a result.
	TrialWindow = 10 * time.Minute
)

// TrialOutcome says what a launch aimed at a free account owes the single trial.
type TrialOutcome string

const (
	TrialNotNeeded   TrialOutcome = "not_needed"    // no pause, a stated one, or one still running
	TrialClaimable   TrialOutcome = "claimable"     // the pause ended without a stated time, nobody tries it
	TrialHeldByOther TrialOutcome = "held_by_other" // another launch is trying it
)

// TrialUntil reads the end of the running trial held on an account, nil when none.
func TrialUntil(caps []byte, now time.Time) *time.Time {
	if len(caps) == 0 {
		return nil
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(caps, &root) != nil {
		return nil
	}
	var t struct {
		Until string `json:"until"`
	}
	if raw, ok := root[TrialKey]; !ok || json.Unmarshal(raw, &t) != nil || strings.TrimSpace(t.Until) == "" {
		return nil
	}
	until, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(t.Until))
	if err != nil || !now.Before(until) {
		return nil
	}
	u := until.UTC()
	return &u
}

// TrialOutcomeOf decides, from the account's capabilities, whether a launch aimed
// at it must claim the single trial.
func TrialOutcomeOf(caps []byte, now time.Time) TrialOutcome {
	st := ReadAccountBackoff(caps)
	if st == nil || st.Stated || now.Before(st.Until) {
		return TrialNotNeeded
	}
	if TrialUntil(caps, now) != nil {
		return TrialHeldByOther
	}
	return TrialClaimable
}

// TrialHeld reports whether another launch is trying the account now: the launch
// choice treats it as paused until the trial has a result or expires.
func TrialHeld(caps []byte, now time.Time) bool {
	return TrialOutcomeOf(caps, now) == TrialHeldByOther
}

// TrialRefusal is the 409 for a launch that names an account another launch is
// trying. confirm_exhausted lifts it, as it lifts an exhausted account.
func TrialRefusal(acc ToolAccount, until time.Time) *Refusal {
	prov := strings.ToLower(strings.TrimSpace(acc.Provider))
	label := strings.TrimSpace(acc.Label)
	if label == "" {
		label = prov
	}
	return Conflict(
		CodeAccountExhausted,
		fmt.Sprintf("The %s subscription (%s) is being tried by another launch after a pause: its limit may still hold. The try ends at the first successful turn, or at %s.",
			label, prov, until.UTC().Format("15:04 UTC")),
		"Let Odea choose with --level, wait for that launch, or confirm with --confirm-exhausted.",
	).WithDetails(map[string]any{
		"provider":   prov,
		"account_id": acc.ID,
		"label":      label,
		"trial":      true,
		"until":      until.UTC().Format(time.RFC3339),
	})
}
