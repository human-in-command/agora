package httpapi

import (
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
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
