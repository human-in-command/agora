package httpapi

import "agora/shared/apiv3"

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

func normalizeMissingKindsAny(raw any) map[string]string {
	switch m := raw.(type) {
	case map[string]string:
		return normalizeMissingKindsMap(m)
	case map[string]any:
		if len(m) == 0 {
			return nil
		}
		out := make(map[string]string, len(m))
		for k, v := range m {
			if s, ok := v.(string); ok {
				if kind := apiv3.NormalizeCapabilityAbsenceKind(s); kind != "" {
					out[k] = string(kind)
				}
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	default:
		return nil
	}
}

func attachMissingKindsIfAbsent(caps map[string]any, missingKinds map[string]string) {
	if _, exists := caps["missing_kinds"]; exists {
		return
	}
	if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
		caps["missing_kinds"] = norm
	}
}

func setIfNonEmptyMap(dst map[string]any, key string, val map[string]any) {
	if len(val) > 0 {
		dst[key] = val
	}
}

func setIfNonEmptySlice(dst map[string]any, key string, val []any) {
	if len(val) > 0 {
		dst[key] = val
	}
}

func setIfNonEmptyString(dst map[string]any, key, val string) {
	if val != "" {
		dst[key] = val
	}
}

func buildInstallationCapsMap(
	existing, present, missing map[string]any,
	missingKinds map[string]string,
	models []any,
	subscription string,
	repositories []any,
	permission string,
	stale, gaps []any,
) map[string]any {
	if len(existing) > 0 {
		attachMissingKindsIfAbsent(existing, missingKinds)
		return existing
	}
	if len(present) == 0 && len(missing) == 0 && len(missingKinds) == 0 &&
		len(models) == 0 && len(repositories) == 0 && permission == "" {
		return existing
	}
	caps := map[string]any{}
	setIfNonEmptyMap(caps, "present", present)
	setIfNonEmptyMap(caps, "missing", missing)
	if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
		caps["missing_kinds"] = norm
	}
	setIfNonEmptySlice(caps, "models", models)
	setIfNonEmptyString(caps, "subscription", subscription)
	setIfNonEmptySlice(caps, "repositories", repositories)
	setIfNonEmptyString(caps, "permission", permission)
	setIfNonEmptySlice(caps, "stale", stale)
	setIfNonEmptySlice(caps, "gaps", gaps)
	return caps
}

func mergeMachineDeclarationCaps(machCaps, machine map[string]any) {
	if len(machine) == 0 {
		return
	}
	machCaps["machine"] = machine
	if p, ok := machine["present"]; ok {
		machCaps["present"] = p
	}
	if m, ok := machine["missing"]; ok {
		machCaps["missing"] = m
	}
	if mk := normalizeMissingKindsAny(machine["missing_kinds"]); len(mk) > 0 {
		machCaps["missing_kinds"] = mk
	}
}
