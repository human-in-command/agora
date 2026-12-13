package domain

import "testing"

func TestNormalizeIncidentKindConfigDrift(t *testing.T) {
	if got := NormalizeIncidentKind("config_drift"); got != IncidentKindConfigDrift {
		t.Fatalf("NormalizeIncidentKind(config_drift) = %q, want %q", got, IncidentKindConfigDrift)
	}
	if got := NormalizeIncidentKind("  CONFIG_DRIFT "); got != IncidentKindConfigDrift {
		t.Fatalf("NormalizeIncidentKind(CONFIG_DRIFT) = %q, want %q", got, IncidentKindConfigDrift)
	}
}

func TestDetectLaunchConfigDriftNoFalsePositives(t *testing.T) {
	cases := []struct {
		name      string
		tool      string
		reqModel  string
		reqEffort string
		appModel  string
		appEffort string
	}{
		{
			name:      "exact match",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "medium",
			appModel:  "claude-opus-5-5",
			appEffort: "medium",
		},
		{
			name:      "account prefix and case normalized",
			tool:      "zcode",
			reqModel:  "account:zai-plan/GLM-5.4",
			reqEffort: "high",
			appModel:  "glm-5.4",
			appEffort: "high",
		},
		{
			name:      "dot vs dash version normalized",
			tool:      "zcode",
			reqModel:  "account:zai-plan/GLM-5.4",
			reqEffort: "high",
			appModel:  "glm-5-4",
			appEffort: "high",
		},
		{
			name:      "effort suffix stripped from requested model",
			tool:      "gemini",
			reqModel:  "gemini-4-neon-high",
			reqEffort: "",
			appModel:  "gemini-4-neon",
			appEffort: "high",
		},
		{
			name:      "effort suffix on both requested and applied model",
			tool:      "gemini",
			reqModel:  "google/gemini-4-neon-xhigh",
			reqEffort: "",
			appModel:  "gemini-4-neon-xhigh",
			appEffort: "xhigh",
		},
		{
			name:      "tool does not report effort (silence)",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "medium",
			appModel:  "claude-opus-5-5",
			appEffort: "",
		},
		{
			name:      "neither model nor effort reported yet",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "medium",
			appModel:  "",
			appEffort: "",
		},
		{
			name:      "max tier model with unspecified effort running at max",
			tool:      "claude-code",
			reqModel:  "claude-fable-5-2",
			reqEffort: "",
			appModel:  "claude-fable-5-2",
			appEffort: "max",
		},
		{
			name:      "explicit max effort requested and applied",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "max",
			appModel:  "claude-opus-5-5",
			appEffort: "max",
		},
		{
			name:      "openrouter free router resolves to concrete model",
			tool:      "opencode",
			reqModel:  OpenRouterFreeRouter,
			reqEffort: "",
			appModel:  "openrouter/google/gemma-4-31b-it:free",
			appEffort: "",
		},
		{
			name:      "default model alias skips model comparison",
			tool:      "codex",
			reqModel:  "default",
			reqEffort: "",
			appModel:  "gpt-6.1-terra",
			appEffort: "medium",
		},
		{
			name:      "mistral-medium-3.5 does not strip infix medium",
			tool:      "vibe",
			reqModel:  "mistral-medium-3.5",
			reqEffort: "",
			appModel:  "mistral-medium-3.5",
			appEffort: "",
		},
		{
			name:      "dated snapshot suffix stripped",
			tool:      "claude-code",
			reqModel:  "claude-haiku-5-5",
			reqEffort: "low",
			appModel:  "claude-haiku-5-5-20251001",
			appEffort: "low",
		},
		{
			name:      "bracketed context marker stripped",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "medium",
			appModel:  "claude-opus-5-5[1m]",
			appEffort: "medium",
		},
		{
			name:      "dated snapshot and bracketed marker both stripped",
			tool:      "claude-code",
			reqModel:  "claude-opus-5-5",
			reqEffort: "high",
			appModel:  "claude-opus-5-5-20251001[1m]",
			appEffort: "high",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectLaunchConfigDrift(tc.tool, tc.reqModel, tc.reqEffort, tc.appModel, tc.appEffort); got != nil {
				t.Fatalf("DetectLaunchConfigDrift(%q, %q, %q, %q, %q) = %+v, want nil",
					tc.tool, tc.reqModel, tc.reqEffort, tc.appModel, tc.appEffort, got)
			}
		})
	}
}

func TestDetectLaunchConfigDriftRules(t *testing.T) {
	cases := []struct {
		name            string
		tool            string
		reqModel        string
		reqEffort       string
		appModel        string
		appEffort       string
		wantSeverity    string
		wantModelDrift  bool
		wantEffortDrift bool
	}{
		{
			name:            "effort mismatch escalating to max is critical",
			tool:            "claude-code",
			reqModel:        "claude-opus-5-5",
			reqEffort:       "medium",
			appModel:        "claude-opus-5-5",
			appEffort:       "max",
			wantSeverity:    IncidentSeverityCritical,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "effort mismatch not escalating to max is warning",
			tool:            "claude-code",
			reqModel:        "claude-opus-5-5",
			reqEffort:       "medium",
			appModel:        "claude-opus-5-5",
			appEffort:       "high",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "effort downgrade from max to high is warning",
			tool:            "claude-code",
			reqModel:        "claude-opus-5-5",
			reqEffort:       "max",
			appModel:        "claude-opus-5-5",
			appEffort:       "high",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "unspecified effort escalating to max on lower tier is warning",
			tool:            "claude-code",
			reqModel:        "claude-sonnet-5-5",
			reqEffort:       "",
			appModel:        "claude-sonnet-5-5",
			appEffort:       "max",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "unspecified effort escalating to max on codex expert model is warning",
			tool:            "codex",
			reqModel:        "gpt-6.2-astra",
			reqEffort:       "",
			appModel:        "gpt-6.2-astra",
			appEffort:       "max",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "model mismatch alone is warning",
			tool:            "claude-code",
			reqModel:        "claude-sonnet-5-5",
			reqEffort:       "medium",
			appModel:        "claude-opus-5-5",
			appEffort:       "medium",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  true,
			wantEffortDrift: false,
		},
		{
			name:            "model mismatch with unknown effort is warning",
			tool:            "codex",
			reqModel:        "gpt-6.1-terra",
			reqEffort:       "",
			appModel:        "gpt-6.2-astra",
			appEffort:       "",
			wantSeverity:    IncidentSeverityWarning,
			wantModelDrift:  true,
			wantEffortDrift: false,
		},
		{
			name:            "suffix effort mismatch escalating to max is critical",
			tool:            "gemini",
			reqModel:        "gemini-4-neon-high",
			reqEffort:       "",
			appModel:        "gemini-4-neon",
			appEffort:       "max",
			wantSeverity:    IncidentSeverityCritical,
			wantModelDrift:  false,
			wantEffortDrift: true,
		},
		{
			name:            "both model and effort drift with max escalation is critical",
			tool:            "claude-code",
			reqModel:        "claude-sonnet-5-5",
			reqEffort:       "medium",
			appModel:        "claude-opus-5-5",
			appEffort:       "max",
			wantSeverity:    IncidentSeverityCritical,
			wantModelDrift:  true,
			wantEffortDrift: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectLaunchConfigDrift(tc.tool, tc.reqModel, tc.reqEffort, tc.appModel, tc.appEffort)
			if got == nil {
				t.Fatalf("DetectLaunchConfigDrift(%q, %q, %q, %q, %q) = nil, want drift",
					tc.tool, tc.reqModel, tc.reqEffort, tc.appModel, tc.appEffort)
			}
			if got.Severity != tc.wantSeverity {
				t.Errorf("Severity = %q, want %q", got.Severity, tc.wantSeverity)
			}
			if got.ModelDrift != tc.wantModelDrift {
				t.Errorf("ModelDrift = %v, want %v", got.ModelDrift, tc.wantModelDrift)
			}
			if got.EffortDrift != tc.wantEffortDrift {
				t.Errorf("EffortDrift = %v, want %v", got.EffortDrift, tc.wantEffortDrift)
			}
			if got.Message == "" {
				t.Errorf("Message is empty")
			}
		})
	}
}
