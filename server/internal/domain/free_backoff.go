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
	maxBackoffReasonRunes     = 120
)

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
		return &AccountBackoff{
			N:      n,
			Until:  parsed.UTC(),
			Reason: SanitizeBackoffReason(reason),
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
		root[AccountBackoffKey] = entry
	}
	b, err := json.Marshal(root)
	if err != nil {
		return caps
	}
	return b
}

// AdvanceAccountBackoff computes the next retry_at cooldown after a failure.
// When minUntil is supplied and lies later than the exponential delay (e.g. an
// official provider resets_at), minUntil wins so Odea does not retry prematurely.
func AdvanceAccountBackoff(prev *AccountBackoff, reason string, now time.Time, minUntil *time.Time) AccountBackoff {
	nowUTC := now.UTC()
	n := 1
	if prev != nil && prev.N > 0 && nowUTC.Sub(prev.Until) < AccountBackoffResetWindow {
		n = prev.N + 1
	}
	until := nowUTC.Add(AccountBackoffDelay(n))
	if minUntil != nil && !minUntil.IsZero() && minUntil.UTC().After(until) {
		until = minUntil.UTC()
	}
	return AccountBackoff{
		N:      n,
		Until:  until,
		Reason: SanitizeBackoffReason(reason),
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
		out = append(out, QuotaWindow{
			ToolAccountID: acc.ID, WindowName: "5h", Utilization: &full, ResetsAt: &until, MeasuredAt: measured,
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
