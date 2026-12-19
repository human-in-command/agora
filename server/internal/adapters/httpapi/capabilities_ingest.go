package httpapi

import (
	"bytes"
	"encoding/json"
	"maps"

	"odea/shared/apiv3"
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

func marshalCapField[T any](caps map[string]json.RawMessage, key string, val T) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(val); err != nil {
		return err
	}
	caps[key] = bytes.TrimRight(buf.Bytes(), "\n")
	return nil
}

func buildInstallationCapsMap(
	existing, present, missing map[string]json.RawMessage,
	missingKinds map[string]string,
	models []json.RawMessage,
	subscription string,
	repositories []json.RawMessage,
	permission string,
	stale, gaps []json.RawMessage,
) (map[string]json.RawMessage, error) {
	if len(existing) > 0 {
		out := maps.Clone(existing)
		if _, exists := out["missing_kinds"]; !exists {
			if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
				if err := marshalCapField(out, "missing_kinds", norm); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	}
	if len(present) == 0 && len(missing) == 0 && len(missingKinds) == 0 &&
		len(models) == 0 && len(repositories) == 0 && permission == "" {
		return nil, nil
	}
	caps := make(map[string]json.RawMessage, 9)
	if len(present) > 0 {
		if err := marshalCapField(caps, "present", present); err != nil {
			return nil, err
		}
	}
	if len(missing) > 0 {
		if err := marshalCapField(caps, "missing", missing); err != nil {
			return nil, err
		}
	}
	if norm := normalizeMissingKindsMap(missingKinds); len(norm) > 0 {
		if err := marshalCapField(caps, "missing_kinds", norm); err != nil {
			return nil, err
		}
	}
	if len(models) > 0 {
		if err := marshalCapField(caps, "models", models); err != nil {
			return nil, err
		}
	}
	if subscription != "" {
		if err := marshalCapField(caps, "subscription", subscription); err != nil {
			return nil, err
		}
	}
	if len(repositories) > 0 {
		if err := marshalCapField(caps, "repositories", repositories); err != nil {
			return nil, err
		}
	}
	if permission != "" {
		if err := marshalCapField(caps, "permission", permission); err != nil {
			return nil, err
		}
	}
	if len(stale) > 0 {
		if err := marshalCapField(caps, "stale", stale); err != nil {
			return nil, err
		}
	}
	if len(gaps) > 0 {
		if err := marshalCapField(caps, "gaps", gaps); err != nil {
			return nil, err
		}
	}
	return caps, nil
}

// machineDeclarationCaps is the persisted capabilities JSON blob for a machine.
// Optional sections are omitted when unset.
type machineDeclarationCaps struct {
	Connector    map[string]json.RawMessage `json:"connector,omitempty"`
	Contract     json.RawMessage            `json:"contract,omitempty"`
	DeclaredAt   string                     `json:"declared_at"`
	Inventory    map[string]json.RawMessage `json:"inventory,omitempty"`
	Machine      map[string]json.RawMessage `json:"machine,omitempty"`
	Missing      json.RawMessage            `json:"missing,omitempty"`
	MissingKinds map[string]string          `json:"missing_kinds,omitempty"`
	Present      json.RawMessage            `json:"present,omitempty"`
	Roots        []json.RawMessage          `json:"roots,omitempty"`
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
