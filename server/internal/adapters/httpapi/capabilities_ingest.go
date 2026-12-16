package httpapi

import (
	"encoding/json"

	"agora/shared/apiv3"
)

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

func normalizeMissingKindsRawMessage(raw json.RawMessage) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			continue
		}
		if kind := apiv3.NormalizeCapabilityAbsenceKind(s); kind != "" {
			out[k] = string(kind)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func rawObjectToAny(m map[string]json.RawMessage) (any, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func buildInstallationCapsMap(
	existing, present, missing map[string]json.RawMessage,
	missingKinds map[string]string,
	models []any,
	subscription string,
	repositories []any,
	permission string,
	stale, gaps []any,
) (map[string]any, error) {
	existingAny, err := rawObjectToAny(existing)
	if err != nil {
		return nil, err
	}
	existingMap, _ := existingAny.(map[string]any)
	if len(existingMap) > 0 {
		if _, exists := existingMap["missing_kinds"]; !exists {
			if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
				existingMap["missing_kinds"] = norm
			}
		}
		return existingMap, nil
	}
	if len(present) == 0 && len(missing) == 0 && len(missingKinds) == 0 &&
		len(models) == 0 && len(repositories) == 0 && permission == "" {
		return existingMap, nil
	}
	caps := make(map[string]any, 9)
	if len(present) > 0 {
		v, err := rawObjectToAny(present)
		if err != nil {
			return nil, err
		}
		caps["present"] = v
	}
	if len(missing) > 0 {
		v, err := rawObjectToAny(missing)
		if err != nil {
			return nil, err
		}
		caps["missing"] = v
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
	return caps, nil
}

type machineDeclarationCaps struct {
	DeclaredAt   string                     `json:"declared_at"`
	Contract     any                        `json:"contract,omitempty"`
	Connector    map[string]json.RawMessage `json:"connector,omitempty"`
	Machine      map[string]json.RawMessage `json:"machine,omitempty"`
	Present      json.RawMessage            `json:"present,omitempty"`
	Missing      json.RawMessage            `json:"missing,omitempty"`
	MissingKinds map[string]string          `json:"missing_kinds,omitempty"`
	Roots        []any                      `json:"roots,omitempty"`
	Inventory    map[string]json.RawMessage `json:"inventory,omitempty"`
}

func mergeMachineDeclarationCaps(caps *machineDeclarationCaps, machine map[string]json.RawMessage) {
	if len(machine) == 0 {
		return
	}
	caps.Machine = machine
	if p, ok := machine["present"]; ok {
		caps.Present = p
	}
	if m, ok := machine["missing"]; ok {
		caps.Missing = m
	}
	if mk := normalizeMissingKindsRawMessage(machine["missing_kinds"]); len(mk) > 0 {
		caps.MissingKinds = mk
	}
}
