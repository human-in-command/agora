package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// CodeAccountExhausted is the 409 code for an explicit launch or handoff aimed at
// a subscription with no credit left, or paused for quota (#912).
const CodeAccountExhausted apiv3.RefusalCode = apiv3.CodeAccountExhausted

// ExhaustedRefusal is the deterministic 409 for an explicit launch or handoff
// aimed at an exhausted or quota-paused subscription. The reset, when known, is
// in the text (UTC) and as the structured details.resets_at: clients format it
// locally, never by parsing the sentence.
func ExhaustedRefusal(acc ToolAccount, tool string, w *QuotaWindow) *Refusal {
	prov := strings.ToLower(strings.TrimSpace(acc.Provider))
	label := strings.TrimSpace(acc.Label)
	if label == "" {
		label = prov
	}
	window := NormalizeQuotaWindow(w.WindowName)
	why := fmt.Sprintf("The %s subscription (%s) has no credit left for %s: its %s quota is at the wall.", label, prov, strings.TrimSpace(tool), window)
	details := map[string]any{
		"provider":   prov,
		"account_id": acc.ID,
		"window":     window,
		"label":      label,
		"tool":       strings.TrimSpace(tool),
	}
	if w.ResetsAt != nil {
		reset := w.ResetsAt.UTC()
		why += fmt.Sprintf(" It resets at %s.", reset.Format("2006-01-02 15:04 UTC"))
		details["resets_at"] = reset.Format(time.RFC3339)
	}
	return Conflict(
		CodeAccountExhausted,
		why,
		"Let Odea choose with --level, wait for the reset, or confirm with --confirm-exhausted.",
	).WithDetails(details)
}

// CheckAccountNotExhausted refuses (#912) an explicit launch or handoff aimed at
// the account acc, judged by the existing exhaustion rule: a recently measured
// window of the requested model's scopes at the wall (CreditExhausted), with a
// free-tier account's quota pause shown as a full window (BackoffQuotaWindows).
// Accepted: a subscription with room, without any measure, whose window has
// ended, paused for another cause than quota, or whose other scopes are full
// while the model's own scope has room. No account (local tool): nil.
func CheckAccountNotExhausted(acc ToolAccount, tool, model string, windows []QuotaWindow, now time.Time) *Refusal {
	if acc.ID <= 0 {
		return nil
	}
	scopes := ScopesForModel(tool, model, acc.Provider)
	accWindows := make([]QuotaWindow, 0, len(windows)+1)
	for _, w := range windows {
		if w.ToolAccountID == acc.ID {
			accWindows = append(accWindows, w)
		}
	}
	accWindows = append(accWindows, BackoffQuotaWindows([]ToolAccount{acc}, now)...)
	blocking := CreditExhausted(accWindows, scopes, now)
	if blocking == nil {
		if until := TrialUntil(acc.Capabilities, now); until != nil && TrialHeld(acc.Capabilities, now) {
			return TrialRefusal(acc, *until)
		}
		return nil
	}
	return ExhaustedRefusal(acc, tool, blocking)
}
