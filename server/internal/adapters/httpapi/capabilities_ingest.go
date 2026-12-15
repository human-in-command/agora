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

func buildInstallationCapsMap(
	existing, present, missing map[string]any,
	missingKinds map[string]string,
	models []any,
	subscription string,
	repositories []any,
	permission string,
	stale, gaps []any,
) map[string]any {
	caps := existing
	if len(caps) > 0 {
		if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
			if _, exists := caps["missing_kinds"]; !exists {
				caps["missing_kinds"] = norm
			}
		}
		return caps
	}
	if len(present) == 0 && len(missing) == 0 && len(missingKinds) == 0 &&
		len(models) == 0 && len(repositories) == 0 && permission == "" {
		return caps
	}
	caps = map[string]any{}
	if len(present) > 0 {
		caps["present"] = present
	}
	if len(missing) > 0 {
		caps["missing"] = missing
	}
	if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
		caps["missing_kinds"] = norm
	}
	if len(models) > 0 {
		caps["models"] = models
	}
	if subscription != "" {
		caps["subscription"] = subscription
	}
	if len(repositories) > 0 {
		caps["repositories"] = repositories
	}
	if permission != "" {
		caps["permission"] = permission
	}
	if len(stale) > 0 {
		caps["stale"] = stale
	}
	if len(gaps) > 0 {
		caps["gaps"] = gaps
	}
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
