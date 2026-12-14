package domain

import (
	"strings"
	"time"

	"agora/shared/apiv3"
)

const quotaReadCapKey = "agora/account.quota.read"

// QuotaReadable describes whether a tool account's quotas can be read by at
// least one machine, and the structured code/reason when they cannot.
type QuotaReadable struct {
	State  string
	Code   apiv3.QuotaReadCode
	Reason string
}

// EvaluateQuotaReadable computes the quota_readable state from an account's
// merged capabilities JSON and its latest measured quota timestamp.
//
// When missing/missing_codes declares agora/account.quota.read absent and
// present does not declare it, the account is always reported as unmeasured
// ("no") even if an observed (turn-refusal) window was recently recorded.
func EvaluateQuotaReadable(caps map[string]any, latestMeasured *time.Time, _ time.Time) QuotaReadable {
	absentReason := extractAbsentQuotaReason(caps)
	missingCode := extractMissingQuotaCode(caps)
	present := hasPresentQuotaCap(caps)

	if (absentReason != "" || missingCode != "") && !present {
		if missingCode == "" {
			missingCode = apiv3.QuotaReadUnmeasured
		}
		return QuotaReadable{
			State:  "no",
			Code:   missingCode,
			Reason: absentReason,
		}
	}
	if present || latestMeasured != nil {
		return QuotaReadable{State: "yes"}
	}
	return QuotaReadable{
		State:  "no",
		Code:   apiv3.QuotaReadNoMachine,
		Reason: "no machine reads this account",
	}
}

func extractAbsentQuotaReason(caps map[string]any) string {
	for _, key := range []string{"absentes", "missing"} {
		if m, ok := caps[key].(map[string]any); ok {
			if reason, _ := m[quotaReadCapKey].(string); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func hasPresentQuotaCap(caps map[string]any) bool {
	for _, key := range []string{"presentes", "present"} {
		if m, ok := caps[key].(map[string]any); ok {
			if _, present := m[quotaReadCapKey]; present {
				return true
			}
		}
	}
	return false
}

// ExtractMachineErrorCode returns the normalized QuotaReadCode for a machine
// entry in capabilities, falling back to missing_codes when an error string is
// present without an explicit machine error_code.
func ExtractMachineErrorCode(pm map[string]any, caps map[string]any) apiv3.QuotaReadCode {
	if raw, ok := pm["error_code"].(string); ok {
		if code := apiv3.NormalizeQuotaReadCode(raw); code != "" {
			return code
		}
	}
	if hasNonEmptyError(pm) {
		if code := extractMissingQuotaCode(caps); code != "" {
			return code
		}
	}
	return ""
}

func extractMissingQuotaCode(caps map[string]any) apiv3.QuotaReadCode {
	if len(caps) == 0 {
		return ""
	}
	switch mc := caps["missing_codes"].(type) {
	case map[string]any:
		if raw, ok := mc[quotaReadCapKey].(string); ok {
			return apiv3.NormalizeQuotaReadCode(raw)
		}
	case map[string]string:
		if raw, ok := mc[quotaReadCapKey]; ok {
			return apiv3.NormalizeQuotaReadCode(raw)
		}
	}
	return ""
}

func hasNonEmptyError(pm map[string]any) bool {
	for _, k := range []string{"error", "erreur"} {
		if s, ok := pm[k].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}
