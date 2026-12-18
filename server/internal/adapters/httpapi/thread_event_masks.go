package httpapi

import (
	"agora/server/internal/domain"
)

// sanitizeSystemEventDataWithMasks names the agents of a line's event data field
// by field: the same handle can stand twice through two sessions of one agent,
// and each field reads the role of its own session (#943).
func sanitizeSystemEventDataWithMasks(data map[string]any, masks []domain.AgentTextMask) map[string]any {
	if len(data) == 0 || len(masks) == 0 {
		return data
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = sanitizeSystemEventValueWithMasks(v, masks, k)
	}
	return out
}

func sanitizeSystemEventValueWithMasks(v any, masks []domain.AgentTextMask, field string) any {
	switch tv := v.(type) {
	case string:
		return domain.SanitizeLineField(tv, masks, field)
	case map[string]any:
		return sanitizeSystemEventDataWithMasks(tv, masks)
	case []any:
		cp := make([]any, len(tv))
		for i, elem := range tv {
			cp[i] = sanitizeSystemEventValueWithMasks(elem, masks, field)
		}
		return cp
	case []string:
		cp := make([]string, len(tv))
		for i, s := range tv {
			cp[i] = domain.SanitizeLineField(s, masks, field)
		}
		return cp
	default:
		return v
	}
}
