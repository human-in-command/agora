package app

import (
	"encoding/json"

	"agora/shared/apiv3"
)

func marshalSessionCapabilities(present, missing map[string]any, missingKinds map[string]string, version string) []byte {
	if len(present) == 0 && len(missing) == 0 {
		return nil
	}
	doc := map[string]any{
		"present": present,
		"missing": missing,
		"version": version,
	}
	if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
		doc["missing_kinds"] = norm
	}
	b, _ := json.Marshal(doc)
	return b
}

func normalizeMissingKindsMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if kind := apiv3.NormalizeCapabilityAbsenceKind(v); kind != "" {
			out[k] = string(kind)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
