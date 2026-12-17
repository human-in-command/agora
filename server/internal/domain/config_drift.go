package domain

import (
	"fmt"
	"strings"
)

// effortSuffixes lists trailing reasoning-effort suffixes that some tools
// encode inside model identifiers (e.g. "gemini-4-neon-high"). Ordered longest
// first so "-xhigh" is matched before "-high".
var effortSuffixes = []string{"-xhigh", "-medium", "-high", "-low", "-max"}

// LaunchConfigDrift describes a mismatch between the model or reasoning effort
// requested at launch and the ones actually applied by the running session.
type LaunchConfigDrift struct {
	Severity        string
	ModelDrift      bool
	EffortDrift     bool
	RequestedModel  string
	AppliedModel    string
	RequestedEffort string
	AppliedEffort   string
	Message         string
}

// DetectLaunchConfigDrift compares the requested (reqModel, reqEffort) from a
// launch action against the applied (appModel, appEffort) reported by the
// running session. It returns nil when there is no drift or when the tool does
// not report enough information to conclude drift (rule 5: zero false positives).
func DetectLaunchConfigDrift(tool, reqModel, reqEffort, appModel, appEffort string) *LaunchConfigDrift {
	reqRawModel := strings.TrimSpace(reqModel)
	appRawModel := strings.TrimSpace(appModel)

	reqBase, reqSuffixEffort := splitDriftModelAndEffort(reqRawModel)
	appBase, appSuffixEffort := splitDriftModelAndEffort(appRawModel)

	modelDrift := false
	if isConcreteDriftModel(reqBase) && appBase != "" && reqBase != appBase {
		modelDrift = true
	}

	effReq := normalizeDriftEffort(reqEffort)
	if effReq == "" {
		effReq = reqSuffixEffort
	}
	effApp := normalizeDriftEffort(appEffort)
	if effApp == "" {
		effApp = appSuffixEffort
	}

	effortDrift := false
	severity := IncidentSeverityWarning
	switch {
	case effApp == "":
		// Tool does not report reasoning effort: stay silent (no false positive).
	case effReq != "":
		if effReq != effApp {
			effortDrift = true
			if effApp == "max" {
				severity = IncidentSeverityCritical
			}
		}
	case effApp == "max":
		// Unspecified requested effort, but applied effort escalated to "max"
		// on a model outside the max tier.
		if !isMaxTierDriftModel(tool, reqRawModel, appRawModel) {
			effortDrift = true
		}
	}

	if !modelDrift && !effortDrift {
		return nil
	}

	return &LaunchConfigDrift{
		Severity:        severity,
		ModelDrift:      modelDrift,
		EffortDrift:     effortDrift,
		RequestedModel:  reqRawModel,
		AppliedModel:    appRawModel,
		RequestedEffort: effReq,
		AppliedEffort:   effApp,
		Message:         formatLaunchConfigDriftMessage(modelDrift, effortDrift, reqRawModel, appRawModel, effReq, effApp),
	}
}

func splitDriftModelAndEffort(rawModel string) (base string, effort string) {
	if rawModel == "" {
		return "", ""
	}
	canon := CanonicalModelID(rawModel)
	if canon == "" {
		return "", ""
	}
	// Strip trailing bracketed context/variant markers (e.g. "[1m]").
	if strings.HasSuffix(canon, "]") {
		if idx := strings.LastIndexByte(canon, '['); idx > 0 {
			canon = strings.TrimSpace(canon[:idx])
		}
	}
	// Strip trailing dated snapshot suffix ("-YYYYMMDD", e.g. "-20251001").
	canon = stripDateSuffix(canon)
	for _, suf := range effortSuffixes {
		if trimmed, ok := strings.CutSuffix(canon, suf); ok && trimmed != "" {
			canon = trimmed
			effort = strings.TrimPrefix(suf, "-")
			break
		}
	}
	// Normalize dot/dash separators so equivalent version spellings
	// (e.g. "glm-5.4" vs "glm-5-4") match.
	canon = strings.ReplaceAll(canon, ".", "-")
	return canon, effort
}

func stripDateSuffix(s string) string {
	if len(s) > 9 && s[len(s)-9] == '-' {
		digits := s[len(s)-8:]
		for i := 0; i < 8; i++ {
			if digits[i] < '0' || digits[i] > '9' {
				return s
			}
		}
		return s[:len(s)-9]
	}
	return s
}

func isConcreteDriftModel(canonicalBase string) bool {
	switch canonicalBase {
	case "", "default", "auto", "free":
		return false
	default:
		return true
	}
}

func normalizeDriftEffort(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func isMaxTierDriftModel(tool, reqModel, appModel string) bool {
	if reqModel != "" {
		return GuardModelRank(tool, reqModel, "", MaxRank, nil, nil) >= MaxRank
	}
	if appModel != "" {
		return GuardModelRank(tool, appModel, "", MaxRank, nil, nil) >= MaxRank
	}
	return false
}

func formatLaunchConfigDriftMessage(modelDrift, effortDrift bool, reqModel, appModel, reqEffort, appEffort string) string {
	var parts []string
	if modelDrift {
		parts = append(parts, fmt.Sprintf("model requested %q, applied %q", reqModel, appModel))
	}
	if effortDrift {
		if reqEffort != "" {
			parts = append(parts, fmt.Sprintf("effort requested %q, applied %q", reqEffort, appEffort))
		} else {
			parts = append(parts, fmt.Sprintf("effort unspecified, applied %q", appEffort))
		}
	}
	return "launch config drift: " + strings.Join(parts, "; ")
}
