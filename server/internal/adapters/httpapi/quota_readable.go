package httpapi

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"odea/server/internal/domain"
)

// The `caps map[string]any` inputs below decode arbitrary connector JSONB
// (per-machine keys and values the server never defines); they are the strict
// minimum of untyped maps kept for that decoding. Their outputs are typed.
func extractAccountMachinesJSON(caps map[string]any) []uiQuotaMachineItem {
	out := make([]uiQuotaMachineItem, 0)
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

func accountMachineToJSON(name string, p, caps map[string]any) uiQuotaMachineItem {
	tools := firstNonNil(p, "tools", "outils")
	if tools == nil {
		tools = []any{}
	}
	var errCodeVal *string
	if ec := domain.ExtractMachineErrorCode(p, caps); ec != "" {
		v := string(ec)
		errCodeVal = &v
	}
	return uiQuotaMachineItem{
		Machine:   name,
		Tools:     tools,
		SeenAt:    firstNonNil(p, "seen_at", "vu_le"),
		Error:     firstNonNil(p, "error", "erreur"),
		ErrorCode: errCodeVal,
		State:     normalizeAccountMachineState(firstMapString(p, "state", "etat")),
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

// decodeDeclarationObject decodes a raw declaration object into the document the
// domain quota readers (EvaluateQuotaReadable, ExtractMachineErrorCode) take:
// connector JSONB whose keys and values the server never defines. It is the one
// place that bridge is made, and it feeds no response. A nil or non-object input
// yields a nil map, exactly as decoding it directly would.
func decodeDeclarationObject(m map[string]json.RawMessage) (out map[string]any) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	_ = json.Unmarshal(b, &out)
	return out
}

// anyToRawMap round-trips a decoded value into a raw-message object map for
// the raw quota readers. A marshal error or a non-object value yields nil.
func anyToRawMap(v any) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	if b, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func buildQuotaReadableJSON(caps map[string]json.RawMessage, latestMeasured *time.Time, now time.Time) uiQuotaReadable {
	qr := domain.EvaluateQuotaReadable(decodeDeclarationObject(caps), latestMeasured, now)
	out := uiQuotaReadable{State: qr.State}
	if qr.Code != "" {
		v := string(qr.Code)
		out.Code = &v
	}
	if qr.Reason != "" {
		v := qr.Reason
		out.Reason = &v
	}
	return out
}
