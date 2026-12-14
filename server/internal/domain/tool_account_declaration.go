package domain

import (
	"encoding/json"
	"strings"
	"time"

	"agora/shared/apiv3"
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
	ErrorCode     string
	Deferred      bool
	Contract      any
	Present       map[string]any
	Missing       map[string]any
	MissingCodes  map[string]string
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
		if len(decl.Missing) == 0 && len(decl.MissingCodes) == 0 {
			delete(root, "missing_codes")
		}
	}
	if len(decl.MissingCodes) > 0 {
		normCodes := make(map[string]string, len(decl.MissingCodes))
		for k, v := range decl.MissingCodes {
			if code := apiv3.NormalizeQuotaReadCode(v); code != "" {
				normCodes[k] = string(code)
			}
		}
		if len(normCodes) > 0 {
			root["missing_codes"] = normCodes
		} else {
			delete(root, "missing_codes")
		}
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
		var prevErrorCode apiv3.QuotaReadCode
		if prev, ok := machines[machineName].(map[string]any); ok {
			if e, ok := prev["error"].(string); ok && strings.TrimSpace(e) != "" {
				prevError = strings.TrimSpace(e)
			} else if e, ok := prev["erreur"].(string); ok && strings.TrimSpace(e) != "" {
				prevError = strings.TrimSpace(e)
			}
			if ec, ok := prev["error_code"].(string); ok {
				prevErrorCode = apiv3.NormalizeQuotaReadCode(ec)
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
		errCode := apiv3.NormalizeQuotaReadCode(decl.ErrorCode)
		if errCode != "" {
			entry["error_code"] = string(errCode)
		} else if decl.Deferred && prevErrorCode != "" {
			entry["error_code"] = string(prevErrorCode)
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
