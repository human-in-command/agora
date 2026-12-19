package httpapi

import (
	"encoding/json"
	"strings"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func rawMessageList(m map[string]json.RawMessage, key string) ([]json.RawMessage, bool) {
	raw, ok := m[key]
	if !ok || string(raw) == "null" {
		return nil, false
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, false
	}
	return list, true
}

func stringFromRawMap(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func rawSubMap(m map[string]json.RawMessage, keys ...string) map[string]json.RawMessage {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var sub map[string]json.RawMessage
		if json.Unmarshal(raw, &sub) == nil && sub != nil {
			return sub
		}
	}
	return nil
}

type capabilityEntryJSON struct {
	State       string          `json:"state"`
	Kind        string          `json:"kind"`
	Reason      json.RawMessage `json:"reason"`
	ReasonCode  *string         `json:"reason_code"`
	Level       string          `json:"level"`
	Via         *string         `json:"via,omitempty"`
	Reliability *string         `json:"reliability,omitempty"`
	Precision   *string         `json:"precision,omitempty"`
	Modes       json.RawMessage `json:"modes,omitempty"`
}

// presentCapabilityEntry is a declared capability: reason null, at its level.
func presentCapabilityEntry(level string) capabilityEntryJSON {
	return capabilityEntryJSON{State: "yes", Kind: "yes", Reason: json.RawMessage("null"), Level: level}
}

// absentCapabilityEntry is an absent capability with its reason as text.
func absentCapabilityEntry(kind, reason, level string) capabilityEntryJSON {
	return missingCapabilityEntry(kind, unescapedJSON(reason), level)
}

// codedAbsentCapabilityEntry is an absent capability the server decided: the code travels
// alone and reason is null.
func codedAbsentCapabilityEntry(kind apiv3.CapabilityAbsenceKind, level string, code domain.NoticeCode) capabilityEntryJSON {
	return capabilityEntryJSON{State: "no", Kind: string(kind), Reason: json.RawMessage("null"), ReasonCode: ptrOf(string(code)), Level: level}
}

// reasonText is the reason as text; "" when it is null or not a string.
func (e capabilityEntryJSON) reasonText() string {
	var reason string
	if json.Unmarshal(e.Reason, &reason) != nil {
		return ""
	}
	return reason
}

func buildPresentCapabilityEntryFromRaw(key string, rawVal json.RawMessage) capabilityEntryJSON {
	entry := presentCapabilityEntry(capabilityLevel(key))
	var vm map[string]json.RawMessage
	if json.Unmarshal(rawVal, &vm) != nil || vm == nil {
		return entry
	}
	if via := stringFromRawMap(vm, "via"); via != "" {
		entry.Via = &via
	}
	if rel := normalizeReliability(stringFromRawMap(vm, "reliability", "fiabilite")); rel != "" {
		entry.Reliability = &rel
	}
	if prec := stringFromRawMap(vm, "precision"); prec != "" {
		entry.Precision = &prec
	}
	if rawModes, ok := vm["modes"]; ok && string(rawModes) != "null" {
		entry.Modes = rawModes
	}
	return entry
}

// missingCapabilityEntry is the entry of an absent capability: when the connector's reason
// is a tool decision code, the code travels alone and reason is null; otherwise reason is the
// connector's free text.
func missingCapabilityEntry(kind string, whyRaw json.RawMessage, level string) capabilityEntryJSON {
	entry := capabilityEntryJSON{State: "no", Kind: kind, Reason: whyRaw, Level: level}
	var why string
	if json.Unmarshal(whyRaw, &why) == nil {
		if code := domain.NoticeCodeFromConnectorReason(why); code != "" {
			entry.Reason = json.RawMessage("null")
			entry.ReasonCode = ptrOf(string(code))
		}
	}
	return entry
}

func resolveMissingCapabilityKindFromRaw(key, reason string, missingKinds, missingCodes map[string]json.RawMessage) apiv3.CapabilityAbsenceKind {
	if raw, ok := missingKinds[key]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if k := apiv3.NormalizeCapabilityAbsenceKind(s); k != "" {
				return k
			}
		}
	}
	if raw, ok := missingCodes[key]; ok {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if code := apiv3.NormalizeQuotaReadCode(s); code != "" {
				if code == apiv3.QuotaReadUnmeasured {
					return apiv3.CapabilityUnsupported
				}
				return apiv3.CapabilityUnavailable
			}
		}
	}
	return inferMissingCapabilityKind(reason)
}

func rewriteCapabilityReasonNotDeclared(caps any) any {
	b, err := json.Marshal(caps)
	if err != nil {
		return caps
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil || m == nil {
		return caps
	}
	changed := false
	for cid, rawEntry := range m {
		var e map[string]json.RawMessage
		if json.Unmarshal(rawEntry, &e) != nil || e == nil {
			continue
		}
		var code string
		if json.Unmarshal(e["reason_code"], &code) != nil || code != string(domain.NoticeNoActiveConnector) {
			continue
		}
		e["reason_code"] = json.RawMessage(`"` + string(domain.NoticeNotDeclared) + `"`)
		nb, err := json.Marshal(e)
		if err != nil {
			continue
		}
		m[cid] = nb
		changed = true
	}
	if !changed {
		return caps
	}
	out, err := json.Marshal(m)
	if err != nil {
		return caps
	}
	return json.RawMessage(out)
}

type installationModelJSON struct {
	ID      string          `json:"id"`
	Default *bool           `json:"default,omitempty"`
	Window  json.RawMessage `json:"window,omitempty"`
}

type modelDescriptionJSON struct {
	Rank int `json:"rank"`
}

type overviewQuotaJSON struct {
	Scope       string   `json:"scope"`
	Window      string   `json:"window"`
	Utilization *float64 `json:"utilization"`
	Unit        string   `json:"unit"`
	ResetsAt    any      `json:"resets_at"`
	MeasuredAt  string   `json:"measured_at"`
	Source      string   `json:"source"`
	Reliability string   `json:"reliability"`
	Official    bool     `json:"official"`
	Machine     string   `json:"machine"`
}

type overviewAliasJSON struct {
	Machine string `json:"machine"`
	SetAt   string `json:"set_at"`
	SetBy   string `json:"set_by"`
}

type toolAccountMachineEntryJSON struct {
	Machine   string   `json:"machine"`
	Tools     []string `json:"tools"`
	SeenAt    *string  `json:"seen_at"`
	Error     *string  `json:"error"`
	ErrorCode *string  `json:"error_code"`
	State     string   `json:"state"`
	Attached  bool     `json:"attached"`
}

type overviewToolAccountJSON struct {
	ID                    int64                         `json:"id"`
	Provider              string                        `json:"provider"`
	ProviderLabel         string                        `json:"provider_label"`
	Label                 string                        `json:"label"`
	Type                  string                        `json:"type"`
	BillingTier           string                        `json:"billing_tier"`
	DetectedBillingTier   string                        `json:"detected_billing_tier"`
	BillingTierOverride   any                           `json:"billing_tier_override"`
	EffectiveBillingTier  string                        `json:"effective_billing_tier"`
	BillingTierOverrideAt any                           `json:"billing_tier_override_at"`
	PreferredTool         any                           `json:"preferred_tool"`
	CreatedAt             string                        `json:"created_at"`
	Plan                  any                           `json:"plan"`
	ManualOnly            bool                          `json:"manual_only"`
	Suspended             bool                          `json:"suspended"`
	AutoPick              bool                          `json:"auto_pick"`
	FillingKnown          bool                          `json:"filling_known"`
	ZDR                   string                        `json:"zdr"`
	Supervised            bool                          `json:"supervised"`
	StableIdentifier      bool                          `json:"stable_identifier"`
	LocalTo               *string                       `json:"local_to"`
	Main                  any                           `json:"main"`
	QuotaReadable         uiQuotaReadable               `json:"quota_readable"`
	Machines              []toolAccountMachineEntryJSON `json:"machines"`
	Attached              []overviewAliasJSON           `json:"attached"`
	Quotas                []overviewQuotaJSON           `json:"quotas"`
	Declaration           map[string]json.RawMessage    `json:"declaration"`
}

type machinesOverviewResponseJSON struct {
	VocabularyVersion int                       `json:"vocabulary_version"`
	Now               string                    `json:"now"`
	Machines          []machineOverviewJSON     `json:"machines"`
	ToolAccounts      []overviewToolAccountJSON `json:"tool_accounts"`
}

type machineWakeupJSON struct {
	Mode   string `json:"mode"`
	Source string `json:"source"`
	Yes    bool   `json:"yes"`
	Reason string `json:"reason"`
}

type machineSessionItemJSON struct {
	SessionID         int64             `json:"session_id"`
	Code              string            `json:"code"`
	Handle            string            `json:"handle"`
	AgentType         string            `json:"agent_type"`
	WakeMode          string            `json:"wake_mode"`
	Wakeup            machineWakeupJSON `json:"wakeup"`
	Waiting           any               `json:"waiting"`
	VocabularyVersion int               `json:"vocabulary_version"`
	Declaration       any               `json:"declaration"`
	Source            any               `json:"source"`
	Capabilities      any               `json:"capabilities"`
	Metrics           any               `json:"metrics"`
	Role              any               `json:"role"`
	Repo              string            `json:"repo"`
	Adapter           string            `json:"adapter"`
	ColorSlot         int               `json:"color_slot"`
	ColorHex          any               `json:"color_hex"`
	Name              string            `json:"name"`
	Machine           string            `json:"machine"`
	State             string            `json:"state"`
	Presence          *string           `json:"presence"`
	PresenceNote      *string           `json:"presence_note"`
	PresenceAt        any               `json:"presence_at"`
	StartedAt         string            `json:"started_at"`
	LastSeenAt        string            `json:"last_seen_at"`
	ToolAccountID     *int64            `json:"tool_account_id"`
	Provider          any               `json:"provider"`
	AccountLabel      any               `json:"account_label"`
	Model             *string           `json:"model"`
	Shell             *string           `json:"shell"`
	Spaces            *[]string         `json:"spaces,omitempty"`
	AllSpaces         *bool             `json:"all_spaces,omitempty"`
}

func setSessionItemSpaces(item *machineSessionItemJSON, set domain.SpaceSet) {
	spaces := nonNilStrings(set.Keys)
	item.Spaces = &spaces
	all := set.AllSpaces
	item.AllSpaces = &all
}

func keepContextSessions(items []machineSessionItemJSON, mode string) []machineSessionItemJSON {
	if mode == "" || mode == domain.SpaceKeyAll {
		return items
	}
	kept := make([]machineSessionItemJSON, 0, len(items))
	for _, it := range items {
		set := domain.SpaceSet{AllSpaces: it.AllSpaces != nil && *it.AllSpaces}
		if it.Spaces != nil {
			set.Keys = *it.Spaces
		}
		if domain.SpaceSetVisible(set, mode) {
			kept = append(kept, it)
		}
	}
	return kept
}

type inventoryToolJSON struct {
	Tool          string          `json:"tool"`
	State         string          `json:"state"`
	Installed     bool            `json:"installed"`
	Version       json.RawMessage `json:"version"`
	SourceVersion json.RawMessage `json:"source_version"`
	Family        string          `json:"family"`
	Level         int             `json:"level"`
	Deprecated    bool            `json:"deprecated"`
}

type inventoryRootJSON struct {
	Path     string `json:"path"`
	State    string `json:"state"`
	TrustNew bool   `json:"trust_new"`
}

type inventoryAccountJSON struct {
	Provider         string          `json:"provider"`
	Label            json.RawMessage `json:"label"`
	State            string          `json:"state"`
	StableIdentifier json.RawMessage `json:"stable_identifier"`
}

type machineInventoryJSON struct {
	Tools        []inventoryToolJSON    `json:"tools"`
	Roots        []inventoryRootJSON    `json:"roots"`
	ToolAccounts []inventoryAccountJSON `json:"tool_accounts"`
}

type machineConnectorJSON struct {
	Version     string          `json:"version"`
	Fingerprint string          `json:"fingerprint"`
	Contract    json.RawMessage `json:"contract"`
	DeclaredAt  json.RawMessage `json:"declared_at"`
	SeenAt      any             `json:"seen_at"`
	Alive       bool            `json:"alive"`
}

type machineInstallationJSON struct {
	ID                int64                           `json:"id"`
	Tool              string                          `json:"tool"`
	Version           *string                         `json:"version"`
	State             string                          `json:"state"`
	ToolAccountID     *int64                          `json:"tool_account_id"`
	Capabilities      map[string]capabilityEntryJSON  `json:"capabilities"`
	Declaration       map[string]json.RawMessage      `json:"declaration"`
	AgoraModel        any                             `json:"agora_model"`
	ModelDescriptions map[string]modelDescriptionJSON `json:"model_descriptions"`
	MeasuredAt        any                             `json:"measured_at"`
	TestedMinVersion  *string                         `json:"tested_min_version"`
	TestedMaxVersion  *string                         `json:"tested_max_version"`
	CompatStatus      string                          `json:"compat_status"`
	Family            string                          `json:"family"`
	Level             int                             `json:"level"`
	Deprecated        bool                            `json:"deprecated"`
}

type machineRepositoryJSON struct {
	Key       string   `json:"key"`
	Path      string   `json:"path"`
	Name      string   `json:"name"`
	Tools     []string `json:"tools"`
	State     string   `json:"state"`
	Checked   bool     `json:"checked"`
	UnderRoot *string  `json:"under_root"`
	Declared  bool     `json:"declared"`
	Ignored   bool     `json:"ignored"`
	Missing   bool     `json:"missing"`
}

type machineOverviewJSON struct {
	ID                  int64                     `json:"id"`
	Machine             string                    `json:"machine"`
	Mine                bool                      `json:"mine"`
	Kind                string                    `json:"kind"`
	System              any                       `json:"system"`
	Connector           *machineConnectorJSON     `json:"connector"`
	AccessCut           bool                      `json:"access_cut"`
	Capabilities        any                       `json:"capabilities"`
	Roots               []string                  `json:"roots"`
	Inventory           *machineInventoryJSON     `json:"inventory"`
	Installations       []machineInstallationJSON `json:"installations"`
	Sessions            []machineSessionItemJSON  `json:"sessions"`
	Repositories        []machineRepositoryJSON   `json:"repositories"`
	MissingRepositories int                       `json:"missing_repositories"`
	RepositoriesToCheck int                       `json:"repositories_to_check"`
	ToConfirm           int                       `json:"to_confirm"`
	ToolAccounts        []int64                   `json:"tool_accounts"`
	Owner               *string                   `json:"owner,omitempty"`
	LaunchesElsewhere   *bool                     `json:"launches_elsewhere,omitempty"`
}
