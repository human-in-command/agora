package domain

import (
	"encoding/json"
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

const maxAvailableModelsInMessage = 25

// CheckModelRequiresTool refuses a launch that names an explicit model without
// naming its tool (empty or "auto"). A model identifier only exists within a
// tool's catalog on the target machine; omitting the tool would require
// guessing which tool owns the model.
func CheckModelRequiresTool(tool, model string) *Refusal {
	if IsToolOwnPick(model) {
		return nil
	}
	t := strings.TrimSpace(tool)
	if t != "" && !strings.EqualFold(t, "auto") {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("Model %q requires --tool: specify which tool must run it.", strings.TrimSpace(model)),
		"Add --tool <tool> alongside --model, or drop --model and give --level <level> to let Odea choose.",
		apiv3.FieldProblem{Name: "tool", Problem: "required when model is specified"},
	)
}

// ExtractDeclaredModelIDs parses declared model identifiers from an
// installation's JSON capabilities payload, supporting both
// {"models": [{"id": "..."}]} and {"models": ["..."]}.
func ExtractDeclaredModelIDs(rawCaps []byte) []string {
	if len(rawCaps) == 0 {
		return nil
	}
	var capDoc struct {
		Models json.RawMessage `json:"models"`
	}
	if json.Unmarshal(rawCaps, &capDoc) != nil || len(capDoc.Models) == 0 {
		return nil
	}
	return ExtractDeclaredModelIDsFromArray(capDoc.Models)
}

// ExtractDeclaredModelIDsFromArray parses model identifiers from a JSON array
// of strings or {"id": "..."} objects.
func ExtractDeclaredModelIDsFromArray(rawArray []byte) []string {
	if len(rawArray) == 0 {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(rawArray, &list) != nil || len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if id := strings.TrimSpace(s); id != "" {
				out = append(out, id)
			}
			continue
		}
		var obj struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			if id := strings.TrimSpace(obj.ID); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

// InstallationDeclaresCatalog reports whether inst declares a model catalog
// (either in installation_accounts.models or in capabilities.models, including
// an explicit empty array).
func InstallationDeclaresCatalog(inst Installation) bool {
	for _, ia := range inst.Accounts {
		if len(ExtractDeclaredModelIDsFromArray(ia.Models)) > 0 {
			return true
		}
	}
	if len(inst.Capabilities) == 0 {
		return false
	}
	var capDoc map[string]json.RawMessage
	if json.Unmarshal(inst.Capabilities, &capDoc) != nil {
		return false
	}
	raw, ok := capDoc["models"]
	if !ok || len(raw) == 0 {
		return false
	}
	var list []json.RawMessage
	return json.Unmarshal(raw, &list) == nil
}

// installationAccountModelsComplete reports whether inst has bound accounts
// with authoritative per-account model lists.
func installationAccountModelsComplete(inst Installation) bool {
	if len(inst.Accounts) == 0 {
		return false
	}
	anyWithModels := false
	allWithModels := true
	for _, ia := range inst.Accounts {
		if len(ExtractDeclaredModelIDsFromArray(ia.Models)) > 0 {
			anyWithModels = true
		} else {
			allWithModels = false
		}
	}
	if !anyWithModels {
		return false
	}
	return allWithModels && (len(inst.Accounts) > 1 || SupportsParallelAccounts(inst.Tool))
}

// InstallationAvailableModels returns the concrete model identifiers declared
// by inst (deduplicated case-insensitively, preserving declaration order,
// excluding tool-own-pick sentinels such as "auto" and "default").
func InstallationAvailableModels(inst Installation) []string {
	var rawIDs []string
	if installationAccountModelsComplete(inst) {
		for _, ia := range inst.Accounts {
			rawIDs = append(rawIDs, ExtractDeclaredModelIDsFromArray(ia.Models)...)
		}
	} else {
		rawIDs = append(rawIDs, ExtractDeclaredModelIDs(inst.Capabilities)...)
		for _, ia := range inst.Accounts {
			rawIDs = append(rawIDs, ExtractDeclaredModelIDsFromArray(ia.Models)...)
		}
	}
	seen := make(map[string]bool, len(rawIDs))
	out := make([]string, 0, len(rawIDs))
	for _, id := range rawIDs {
		if IsToolOwnPick(id) {
			continue
		}
		low := strings.ToLower(strings.TrimSpace(id))
		if low == "" || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, id)
	}
	return out
}

// MatchInstallationModel resolves modelID against the models declared by inst.
// When modelID carries an explicit provider prefix (e.g. "localbox/qwen4-35b-a3b"),
// bare-name fallback never crosses to a different provider prefix.
func MatchInstallationModel(inst Installation, modelID string) (string, bool) {
	return matchModelIDInList(InstallationAvailableModels(inst), modelID)
}

func modelProviderPrefix(modelID string) string {
	trimmed := strings.TrimSpace(modelID)
	prefix, _, ok := strings.Cut(trimmed, "/")
	if !ok {
		return ""
	}
	p := strings.ToLower(strings.TrimSpace(prefix))
	if p == "" || strings.HasPrefix(p, "account:") {
		return ""
	}
	return p
}

func matchModelIDExact(ids []string, modelID string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(modelID))
	if low == "" {
		return "", false
	}
	for _, id := range ids {
		if strings.ToLower(strings.TrimSpace(id)) == low {
			return id, true
		}
	}
	return "", false
}

func matchModelIDInList(ids []string, modelID string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(modelID))
	if len(ids) == 0 || low == "" {
		return "", false
	}
	if exact, ok := matchModelIDExact(ids, modelID); ok {
		return exact, true
	}
	// If the caller explicitly qualified a namespace prefix (e.g. "localbox/..."),
	// only consider entries with the same prefix so one provider's model never
	// silently resolves to another provider's catalog entry.
	reqPrefix := ""
	if reqSlash := strings.IndexByte(low, '/'); reqSlash > 0 {
		reqPrefix = low[:reqSlash]
	}
	declared := buildDeclaredModelIndex(ids, reqPrefix)
	return lookupDeclaredModel(declared, low, BareModelID(modelID))
}

func hasRequiredModelPrefix(idLow, reqPrefix string) bool {
	if reqPrefix == "" {
		return true
	}
	idSlash := strings.IndexByte(idLow, '/')
	return idSlash > 0 && idLow[:idSlash] == reqPrefix
}

func indexModelKey(declared map[string]string, key, rawID string) {
	if key == "" {
		return
	}
	if _, exists := declared[key]; !exists {
		declared[key] = rawID
	}
}

func buildDeclaredModelIndex(ids []string, reqPrefix string) map[string]string {
	declared := make(map[string]string, len(ids))
	for _, id := range ids {
		idLow := strings.ToLower(strings.TrimSpace(id))
		if idLow == "" || !hasRequiredModelPrefix(idLow, reqPrefix) {
			continue
		}
		indexModelKey(declared, idLow, id)
		indexModelKey(declared, BareModelID(id), id)
		indexModelKey(declared, CanonicalModelID(id), id)
	}
	return declared
}

func lookupDeclaredModel(declared map[string]string, low, bare string) (string, bool) {
	if exact, ok := declared[low]; ok {
		return exact, true
	}
	if bare != "" && bare != low {
		if exact, ok := declared[bare]; ok {
			return exact, true
		}
	}
	for _, suffix := range []string{"-medium", "-high", "-low"} {
		if exact, ok := declared[low+suffix]; ok {
			return exact, true
		}
		if bare != "" && bare != low {
			if exact, ok := declared[bare+suffix]; ok {
				return exact, true
			}
		}
	}
	return "", false
}

// ModelNotInToolCatalogRefusal builds a deterministic 422 refusal when modelID
// is not offered by tool on machineName, listing the tool's available models.
func ModelNotInToolCatalogRefusal(machineName, tool, modelID string, available []string) *Refusal {
	var why, whatToDo string
	if len(available) > 0 {
		shown := available
		tail := ""
		if len(shown) > maxAvailableModelsInMessage {
			tail = fmt.Sprintf(" (+%d more)", len(shown)-maxAvailableModelsInMessage)
			shown = shown[:maxAvailableModelsInMessage]
		}
		availText := strings.Join(shown, ", ") + tail
		why = fmt.Sprintf("model %s is not in tool %s catalog on machine %s (available: %s)", modelID, tool, machineName, availText)
		whatToDo = fmt.Sprintf("Choose one of the available models for %s on %s: %s, or omit 'model' for automatic selection.", tool, machineName, availText)
	} else {
		why = fmt.Sprintf("model %s is not in tool %s catalog on machine %s (no available models declared)", modelID, tool, machineName)
		whatToDo = fmt.Sprintf("Verify the models declared by %s on %s, or omit 'model' for automatic selection.", tool, machineName)
	}
	ref := InvalidInput(
		apiv3.CodeInvalidField,
		why,
		whatToDo,
		apiv3.FieldProblem{Name: "model", Problem: "not in tool catalog"},
	)
	if len(available) > 0 {
		ref = ref.WithDetails(map[string]any{"available_models": available})
	}
	return ref
}

// ModelNotServedByAccountRefusal builds the 422 refusal for a model that tool offers on
// machineName but that none of the owner's accounts serves (no subscription declared for the
// tool on that machine, or one that does not carry this model).
func ModelNotServedByAccountRefusal(machineName, tool, modelID string) *Refusal {
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("model %s is offered by tool %s on machine %s, but none of your accounts serves it", modelID, tool, machineName),
		fmt.Sprintf("Declare your subscription for %s on %s on the Machines screen, or choose a model one of your accounts serves, or omit 'model' for automatic selection.", tool, machineName),
		apiv3.FieldProblem{Name: "model", Problem: "no account serves this model"},
	)
}
