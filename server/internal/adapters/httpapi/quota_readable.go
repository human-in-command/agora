package httpapi

import (
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func extractAccountMachinesJSON(caps map[string]any) []map[string]any {
	out := make([]map[string]any, 0)
	hosts := firstAnyMap(caps, "postes", "machines")
	if len(hosts) == 0 {
		return out
	}
	names := make([]string, 0, len(hosts))
	for k := range hosts {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, m := range names {
		if p, ok := hosts[m].(map[string]any); ok {
			out = append(out, accountMachineToJSON(m, p, caps))
		}
	}
	return out
}

func accountMachineToJSON(name string, p, caps map[string]any) map[string]any {
	tools := firstNonNil(p, "tools", "outils")
	if tools == nil {
		tools = []any{}
	}
	var errCodeVal any
	if ec := domain.ExtractMachineErrorCode(p, caps); ec != "" {
		errCodeVal = string(ec)
	}
	return map[string]any{
		"machine":    name,
		"tools":      tools,
		"seen_at":    firstNonNil(p, "seen_at", "vu_le"),
		"error":      firstNonNil(p, "error", "erreur"),
		"error_code": errCodeVal,
		"state":      normalizeAccountMachineState(firstMapString(p, "state", "etat")),
		"attached":   false,
	}
}

func firstAnyMap(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if sub, ok := m[k].(map[string]any); ok {
			return sub
		}
	}
	return nil
}

func firstNonNil(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v := m[k]; v != nil {
			return v
		}
	}
	return nil
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func normalizeAccountMachineState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	default:
		return "detected"
	}
}

func buildQuotaReadableJSON(caps map[string]any, latestMeasured *time.Time, now time.Time) map[string]any {
	qr := domain.EvaluateQuotaReadable(caps, latestMeasured, now)
	var code any
	if qr.Code != "" {
		code = string(qr.Code)
	}
	var reason any
	if qr.Reason != "" {
		reason = qr.Reason
	}
	return map[string]any{
		"state":  qr.State,
		"code":   code,
		"reason": reason,
	}
}

// enrichQuotaAccountEntry attaches active failure->retry_at backoff fields and
// trailing 24h / 7d real consumption summaries onto a GET /api/v3/ui/quotas entry.
func enrichQuotaAccountEntry(
	entry map[string]any,
	accountID int64,
	provider string,
	capsRaw []byte,
	usageSummary ports.OwnerAccountUsageSummary,
	now time.Time,
) {
	if active := domain.ActiveAccountBackoff(capsRaw, now); active != nil {
		entry["retry_at"] = active.Until.UTC().Format(time.RFC3339Nano)
		entry["retry_attempt"] = active.N
		entry["retry_reason"] = nullableString(active.Reason)
	} else {
		entry["retry_at"] = nil
		entry["retry_attempt"] = 0
		entry["retry_reason"] = nil
	}

	var sum ports.AccountUsageSummary
	if s, ok := usageSummary.ByAccount[accountID]; ok {
		sum = s
	} else if s, ok := usageSummary.ByProvider[strings.ToLower(strings.TrimSpace(provider))]; ok {
		sum = s
	}

	entry["usage_24h"] = map[string]any{
		"tokens":      sum.Last24h.Tokens,
		"input":       sum.Last24h.Input,
		"output":      sum.Last24h.Output,
		"cache_read":  sum.Last24h.CacheRead,
		"cache_write": sum.Last24h.CacheWrite,
		"requests":    sum.Last24h.Requests,
		"sessions":    sum.Last24h.Sessions,
	}
	daily := make([]int64, 7)
	copy(daily, sum.Daily7d[:])
	entry["usage_7d"] = map[string]any{
		"tokens":      sum.Last7d.Tokens,
		"input":       sum.Last7d.Input,
		"output":      sum.Last7d.Output,
		"cache_read":  sum.Last7d.CacheRead,
		"cache_write": sum.Last7d.CacheWrite,
		"requests":    sum.Last7d.Requests,
		"sessions":    sum.Last7d.Sessions,
		"daily":       daily,
	}
}
