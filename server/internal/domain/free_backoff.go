package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// Unified failure -> retry_at backoff state persisted in tool_accounts.capabilities
// for free-tier providers (OpenRouter, OpenCode Zen, etc.). While now < Until,
// QuotaPausedProviders keeps the provider out of automatic arbitration without
// background probing; once now >= Until, the next real launch candidate retries it.
//
// An account carries two different pauses, each in its own capabilities key, so
// that nothing reads one for the other (#942):
//   - AccountBackoffKey: the account was refused (failed launch or turn, an
//     out-of-credit notice). It can stop working, and the launch choice and the
//     screens say so.
//   - QuotaReadBackoffKey: the provider refused to be measured (a 429 on its
//     usage endpoint). It only delays the next reading; the subscription keeps
//     working with its last known measure.

const (
	// AccountBackoffBase is the first cooldown duration after a free provider failure.
	AccountBackoffBase = 10 * time.Minute
	// AccountBackoffCap bounds repeated cooldown growth.
	AccountBackoffCap = time.Hour
	// AccountBackoffResetWindow resets the exponential attempt counter if no failure
	// occurred within this window after the previous cooldown expired.
	AccountBackoffResetWindow = 2 * time.Hour
	// UsageLimitBackoffBase is the first cooldown after a usage-limit refusal: such
	// a limit usually lasts hours, so trying again after minutes only fails again.
	UsageLimitBackoffBase = time.Hour
	// UsageLimitBackoffCap bounds the growth of the usage-limit cooldown.
	UsageLimitBackoffCap = 8 * time.Hour
	// UsageLimitBackoffResetWindow resets the usage-limit attempt counter, as
	// AccountBackoffResetWindow does for a transient failure.
	UsageLimitBackoffResetWindow = 12 * time.Hour
	maxBackoffReasonRunes        = 120
)

const (
	// QuotaSourceOutOfCredit marks a window written after a refusal, QuotaSourceBackoff
	// the window a pause of a free account shows. The reset time of such a window is
	// Odea's own (a default, the end of a pause curve) unless its reliability says
	// the tool gave it (QuotaReliabilityOfficial).
	QuotaSourceOutOfCredit = "out_of_credit"
	QuotaSourceBackoff     = "backoff"
	// QuotaReliabilityOfficial: the provider or tool stated the value.
	QuotaReliabilityOfficial = "official"
	QuotaReliabilityObserved = "observed"
)

// ResetIsStated reports whether a window's reset time is one a tool gave. A time
// Odea computed (default after an out-of-credit refusal, end of a pause curve) says
// nothing of when the limit really lifts.
func ResetIsStated(w QuotaWindow) bool {
	if w.Source == QuotaSourceOutOfCredit || w.Source == QuotaSourceBackoff {
		return w.Reliability == QuotaReliabilityOfficial
	}
	return true
}

const (
	// AccountBackoffKey is the capabilities key of the account pause.
	AccountBackoffKey = "backoff"
	// accountBackoffLegacyKey is the former French key of the account pause; it is
	// read and cleaned up, never written.
	accountBackoffLegacyKey = "recul"
	// QuotaReadBackoffKey is the capabilities key of the pause between two meter
	// readings. No account reader looks at it.
	QuotaReadBackoffKey = "read_backoff"
)

// AccountBackoff represents an account's scheduled cooldown retry_at state.
type AccountBackoff struct {
	N      int       `json:"n"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason,omitempty"`
	// Stated: Until is a reset time the tool gave, not a time Odea computed.
	Stated bool `json:"stated,omitempty"`
}

// AccountBackoffDelay computes the exponential cooldown delay for attempt n (1-based).
func AccountBackoffDelay(n int) time.Duration {
	if n <= 1 {
		return AccountBackoffBase
	}
	d := AccountBackoffBase
	for i := 1; i < n; i++ {
		if d >= AccountBackoffCap {
			return AccountBackoffCap
		}
		d *= 2
	}
	if d > AccountBackoffCap {
		return AccountBackoffCap
	}
	return d
}

// UsageLimitBackoffDelay computes the cooldown for attempt n (1-based) after a
// usage-limit refusal: 1 h, then 2 h, 4 h, at most 8 h.
func UsageLimitBackoffDelay(n int) time.Duration {
	d := UsageLimitBackoffBase
	for i := 1; i < n; i++ {
		d *= 2
		if d >= UsageLimitBackoffCap {
			return UsageLimitBackoffCap
		}
	}
	return d
}

// BackoffDelayFor picks the curve of a failure: a plan that ran out (usage limit,
// quota, credit) waits hours, anything else (503, overloaded) keeps the short curve.
func BackoffDelayFor(reason string, n int) (delay, resetWindow time.Duration) {
	if isQuotaPause(reason) {
		return UsageLimitBackoffDelay(n), UsageLimitBackoffResetWindow
	}
	return AccountBackoffDelay(n), AccountBackoffResetWindow
}

// ReadAccountBackoff reads the persisted backoff (or legacy French recul) object
// from a tool account's capabilities JSON.
func ReadAccountBackoff(caps []byte) *AccountBackoff {
	if len(caps) == 0 {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal(caps, &root); err != nil {
		return nil
	}
	for _, key := range []string{AccountBackoffKey, accountBackoffLegacyKey} {
		raw, ok := root[key].(map[string]any)
		if !ok {
			continue
		}
		untilStr, _ := raw["until"].(string)
		if untilStr == "" {
			untilStr, _ = raw["jusqua"].(string)
		}
		untilStr = strings.TrimSpace(untilStr)
		if untilStr == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, untilStr)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, untilStr)
			if err != nil {
				continue
			}
		}
		n := 0
		if nf, ok := raw["n"].(float64); ok && nf > 0 {
			n = int(nf)
		}
		reason, _ := raw["reason"].(string)
		stated, _ := raw["stated"].(bool)
		return &AccountBackoff{
			N:      n,
			Until:  parsed.UTC(),
			Reason: SanitizeBackoffReason(reason),
			Stated: stated,
		}
	}
	return nil
}

// ActiveAccountBackoff returns the account's backoff state only when its retry_at
// timestamp is still in the future relative to now.
func ActiveAccountBackoff(caps []byte, now time.Time) *AccountBackoff {
	st := ReadAccountBackoff(caps)
	if st == nil || !now.Before(st.Until) {
		return nil
	}
	return st
}

// WriteAccountBackoff updates or removes the backoff object inside capabilities JSON
// while preserving all unrelated keys.
func WriteAccountBackoff(caps []byte, st *AccountBackoff) []byte {
	root := make(map[string]any)
	if len(caps) > 0 {
		_ = json.Unmarshal(caps, &root)
	}
	delete(root, accountBackoffLegacyKey)
	// Writing the pause ends the single trial: a new failure starts another
	// pause, a success clears it. An explicit null, not a missing key, so that a
	// writer holding an older read cannot be taken for one that kept the trial.
	if _, ok := root[TrialKey]; ok {
		root[TrialKey] = nil
	}
	if st == nil {
		delete(root, AccountBackoffKey)
	} else {
		entry := map[string]any{
			"n":     st.N,
			"until": st.Until.UTC().Format(time.RFC3339Nano),
		}
		if r := SanitizeBackoffReason(st.Reason); r != "" {
			entry["reason"] = r
		}
		if st.Stated {
			entry["stated"] = true
		}
		root[AccountBackoffKey] = entry
	}
	b, err := json.Marshal(root)
	if err != nil {
		return caps
	}
	return b
}

// StatedReset returns the reset time a tool gave, only when it lies in the future:
// a zero or past value, or none, is no statement. Odea's own default (see
// OutOfCreditResetsAt) is never passed here.
func StatedReset(reported *time.Time, now time.Time) *time.Time {
	if reported == nil || reported.IsZero() || !reported.UTC().After(now) {
		return nil
	}
	t := reported.UTC()
	return &t
}

// AdvanceAccountBackoff computes the next retry_at cooldown after a failure. The
// curve depends on the reason (BackoffDelayFor) and its counter starts again at 1
// when the kind of failure changes (a usage limit after 503s, or the reverse).
// statedReset is a reset time the tool itself gave: after a usage limit it replaces
// the curve, earlier or later, since the tool knows better; after any other
// failure it only lengthens the wait.
func AdvanceAccountBackoff(prev *AccountBackoff, reason string, now time.Time, statedReset *time.Time) AccountBackoff {
	nowUTC := now.UTC()
	n := 1
	_, window := BackoffDelayFor(reason, 1)
	if prev != nil && prev.N > 0 && nowUTC.Sub(prev.Until) < window &&
		isQuotaPause(prev.Reason) == isQuotaPause(reason) {
		n = prev.N + 1
	}
	delay, _ := BackoffDelayFor(reason, n)
	until := nowUTC.Add(delay)
	stated := false
	if r := StatedReset(statedReset, nowUTC); r != nil && (isQuotaPause(reason) || r.After(until)) {
		until, stated = *r, true
	}
	return AccountBackoff{
		N:      n,
		Until:  until,
		Reason: SanitizeBackoffReason(reason),
		Stated: stated,
	}
}

// IsFreeFailureTriggeringBackoff reports whether a spawn or turn failure message
// on a free-tier provider reflects quota exhaustion or upstream
// unavailability (a withdrawn model included) that warrants placing the account
// in a retry_at cooldown. A
// gateway refusing for too many concurrent requests (Requesty at a zero
// balance) is such a wait, not a failure. A bare 429 or "rate limit" is one
// busy model and sets nothing aside: the account's other models still answer.
func IsFreeFailureTriggeringBackoff(errText string) bool {
	s := strings.ToLower(strings.TrimSpace(errText))
	if s == "" {
		return false
	}
	if strings.Contains(s, "model") && strings.Contains(s, "does not exist") {
		return true
	}
	for _, needle := range []string{
		"503",
		"502",
		"quota",
		"per-day",
		"per day",
		"spending limit",
		"key limit",
		"usage limit",
		"credit",
		"insufficient",
		"overloaded",
		"concurren",
		"service unavailable",
		"temporarily unavailable",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// SanitizeBackoffReason trims, flattens whitespace, and bounds a backoff reason.
func SanitizeBackoffReason(raw string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > maxBackoffReasonRunes {
		return string(r[:maxBackoffReasonRunes])
	}
	return s
}

// BackoffQuotaWindows shows the pause of a free-tier account as a full quota
// window that resets when the pause ends, so that everything reading quotas (the
// credit switch, held deliveries, the wake on reset) treats the account as
// exhausted until then. Only a pause for quota does: a gone model or an
// unavailable upstream says nothing of the account's other models. A pause just over is still listed: its past reset is
// what wakes the sessions it held.
func BackoffQuotaWindows(accounts []ToolAccount, now time.Time) []QuotaWindow {
	var out []QuotaWindow
	for _, acc := range accounts {
		if EffectiveAccountBillingTier(acc) != BillingTierFree {
			continue
		}
		st := ReadAccountBackoff(acc.Capabilities)
		if st == nil || !isQuotaPause(st.Reason) || now.Sub(st.Until) >= AccountBackoffResetWindow {
			continue
		}
		full, until := 100.0, st.Until
		// The measure of a finished pause predates its end: a measure after a
		// reset would mean the reset is already known, and nothing would wake.
		measured := now
		if !now.Before(until) {
			measured = until.Add(-time.Second)
		}
		reliability := QuotaReliabilityObserved
		if st.Stated {
			reliability = QuotaReliabilityOfficial
		}
		out = append(out, QuotaWindow{
			ToolAccountID: acc.ID, WindowName: "5h", Utilization: &full, ResetsAt: &until, MeasuredAt: measured,
			Source: QuotaSourceBackoff, Reliability: reliability,
		})
	}
	return out
}

// isQuotaPause reports whether a pause comes from an exhausted plan. A limit
// on concurrent requests is a short wait, whatever else its message says.
func isQuotaPause(reason string) bool {
	s := strings.ToLower(reason)
	if strings.Contains(s, "concurren") {
		return false
	}
	for _, needle := range []string{
		"quota", "usage limit", "key limit", "spending limit", "credit", "insufficient",
		"month", "per-day", "per day", "daily", "budget", "billing", "balance",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
