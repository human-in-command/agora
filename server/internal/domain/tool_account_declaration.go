package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// ToolAccountDeclaration holds the machine-side declaration fields pushed for
// one tool account by PUT /api/v3/connector/tool-accounts.
type ToolAccountDeclaration struct {
	Machine       string
	Key           string
	ProviderLabel string
	Plan          string
	Tools         []string
	State         string
	Error         string
	Deferred      bool
	Contract      any
	Present       map[string]any
	Missing       map[string]any
}

// MergeToolAccountDeclaration merges a connector's declaration for one machine
// into the account's existing capabilities JSON. It updates the declaring
// machine entry, preserves other machines, read back-off and unrelated keys,
// and migrates legacy French keys (postes, provider_libelle, presentes,
// absentes) so readers always see the merged state.
func MergeToolAccountDeclaration(existing []byte, decl ToolAccountDeclaration, now time.Time) []byte {
	root := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &root)
		if root == nil {
			root = make(map[string]any)
		}
	}

	if pl := strings.TrimSpace(decl.ProviderLabel); pl != "" {
		root["provider_label"] = pl
		delete(root, "provider_libelle")
	}
	if plan := strings.TrimSpace(decl.Plan); plan != "" {
		root["plan"] = plan
	}
	if decl.Contract != nil {
		if s, ok := decl.Contract.(string); !ok || strings.TrimSpace(s) != "" {
			root["contract"] = decl.Contract
		}
	}
	if decl.Present != nil {
		root["present"] = cloneStringAnyMap(decl.Present)
		delete(root, "presentes")
	}
	if decl.Missing != nil {
		root["missing"] = cloneStringAnyMap(decl.Missing)
		delete(root, "absentes")
	}

	machines := make(map[string]any)
	if legacy, ok := root["postes"].(map[string]any); ok {
		for k, v := range legacy {
			machines[k] = v
		}
	}
	if cur, ok := root["machines"].(map[string]any); ok {
		for k, v := range cur {
			machines[k] = v
		}
	}
	delete(root, "postes")

	machineName := strings.TrimSpace(decl.Machine)
	if machineName != "" {
		var prevError string
		if prev, ok := machines[machineName].(map[string]any); ok {
			if e, ok := prev["error"].(string); ok && strings.TrimSpace(e) != "" {
				prevError = strings.TrimSpace(e)
			} else if e, ok := prev["erreur"].(string); ok && strings.TrimSpace(e) != "" {
				prevError = strings.TrimSpace(e)
			}
		}

		tools := make([]string, 0, len(decl.Tools))
		seenTool := make(map[string]bool, len(decl.Tools))
		for _, t := range decl.Tools {
			t = strings.TrimSpace(t)
			if t == "" || seenTool[t] {
				continue
			}
			seenTool[t] = true
			tools = append(tools, t)
		}

		entry := map[string]any{
			"key":     strings.TrimSpace(decl.Key),
			"tools":   tools,
			"state":   normalizeAccountDeclarationState(decl.State),
			"seen_at": now.UTC().Format(time.RFC3339Nano),
		}
		errMsg := strings.TrimSpace(decl.Error)
		if errMsg != "" {
			entry["error"] = errMsg
		} else if decl.Deferred && prevError != "" {
			entry["error"] = prevError
		}
		machines[machineName] = entry
	}
	if len(machines) > 0 {
		root["machines"] = machines
	}

	b, err := json.Marshal(root)
	if err != nil {
		return existing
	}
	return b
}

func normalizeAccountDeclarationState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirmed", "confirme":
		return "confirmed"
	case "excluded", "exclu":
		return "excluded"
	default:
		return "detected"
	}
}

func cloneStringAnyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
