package httpapi

import (
	"encoding/json"
	"testing"
)

func TestBuildSessionEffectiveCapabilitiesKinds(t *testing.T) {
	t.Parallel()

	instCaps, _ := json.Marshal(map[string]any{
		"present": map[string]any{
			"agora/host.session.spawn": map[string]any{"via": "cli", "reliability": "observed"},
			"agora/host.models.list":   map[string]any{"via": "catalogue_modeles", "reliability": "assumed"},
		},
		"missing": map[string]any{
			"agora/host.sessions.list": "only spawned conversations are tracked",
		},
		"missing_kinds": map[string]string{
			"agora/host.sessions.list": "not_applicable",
		},
	})
	accCaps, _ := json.Marshal(map[string]any{
		"missing": map[string]any{
			"agora/account.quota.read": "no recent Codex session rate limit reported",
		},
		"missing_codes": map[string]string{
			"agora/account.quota.read": "no_recent_rate_limit",
		},
	})
	sessCaps, _ := json.Marshal(map[string]any{
		"present": map[string]any{
			"agora/session.context.read": map[string]any{"via": "transcript", "reliability": "observed"},
		},
		"missing": map[string]any{
			"agora/session.permission.answer": "runs in autonomous mode",
			"agora/session.wake.push":         "no deliverer: conversation not held",
			"agora/session.compact.trigger":   "adapter gemini does not implement compacter()",
		},
		"missing_kinds": map[string]string{
			"agora/session.permission.answer": "not_applicable",
			"agora/session.wake.push":         "unavailable",
			"agora/session.compact.trigger":   "unsupported",
		},
	})

	caps, _, _ := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps:      sessCaps,
		InstallationCaps: instCaps,
		AccountCaps:      accCaps,
		HasAccount:       true,
	})

	if _, legacy := caps["agora/account.models.list"]; legacy {
		t.Fatalf("legacy agora/account.models.list must not be present")
	}

	wantKinds := map[string]string{
		"agora/host.session.spawn":        "yes",
		"agora/host.models.list":          "yes",
		"agora/host.sessions.list":        "not_applicable",
		"agora/account.quota.read":        "unavailable",
		"agora/session.context.read":      "yes",
		"agora/session.permission.answer": "not_applicable",
		"agora/session.wake.push":         "unavailable",
		"agora/session.compact.trigger":   "unsupported",
		"agora/host.fs.browse":            "unavailable",
	}
	for k, want := range wantKinds {
		entry, ok := caps[k].(map[string]any)
		if !ok {
			t.Fatalf("capability %s missing from output", k)
		}
		if got, _ := entry["kind"].(string); got != want {
			t.Errorf("%s kind = %q, want %q (entry=%v)", k, got, want, entry)
		}
	}

	// Quota unmeasured maps to unsupported.
	unmeasuredAcc, _ := json.Marshal(map[string]any{
		"missing":       map[string]any{"agora/account.quota.read": "adapter xai does not implement lire_quotas()"},
		"missing_codes": map[string]string{"agora/account.quota.read": "unmeasured"},
	})
	caps2, _, _ := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		AccountCaps: unmeasuredAcc,
		HasAccount:  true,
	})
	if got := caps2["agora/account.quota.read"].(map[string]any)["kind"]; got != "unsupported" {
		t.Errorf("unmeasured quota kind = %v, want unsupported", got)
	}
}

func TestCollectInstallationDeclPreservesMetadataAndKinds(t *testing.T) {
	t.Parallel()

	decl := map[string]any{
		"present": map[string]any{
			"agora/session.terminate": map[string]any{
				"via":         "claude stop",
				"reliability": "observe",
				"precision":   "verified",
				"modes":       []any{"cle", "pid"},
			},
			"agora/session.context.read": map[string]any{
				"via":         "transcript",
				"reliability": "observed",
			},
		},
		"missing": map[string]any{
			"agora/host.sessions.list":        "sessions registry missing",
			"agora/session.permission.answer": "runs in autonomous mode",
			"agora/session.compact.trigger":   "adapter x does not implement compacter()",
		},
		"missing_kinds": map[string]any{
			"agora/host.sessions.list":        "unavailable",
			"agora/session.permission.answer": "not_applicable",
			"agora/session.compact.trigger":   "unsupported",
		},
	}

	declBytes, err := json.Marshal(decl)
	if err != nil {
		t.Fatal(err)
	}
	var declRaw map[string]json.RawMessage
	if err := json.Unmarshal(declBytes, &declRaw); err != nil {
		t.Fatal(err)
	}
	lvl, out := collectInstallationDecl("claude-code", "confirmed", declRaw, map[string]*overviewRepoAccum{})
	if lvl != 2 {
		t.Fatalf("lvl = %d, want 2", lvl)
	}
	term := out["agora/session.terminate"]
	if term.Kind != "yes" || term.Via == nil || *term.Via != "claude stop" || term.Reliability == nil || *term.Reliability != "observed" || term.Precision == nil || *term.Precision != "verified" || term.Modes == nil {
		t.Fatalf("unexpected terminate entry: %#v", term)
	}
	ctxEntry := out["agora/session.context.read"]
	if ctxEntry.Kind != "yes" || ctxEntry.Level != "session" {
		t.Fatalf("unexpected context entry: %#v", ctxEntry)
	}
	if out["agora/host.sessions.list"].Kind != "unavailable" {
		t.Errorf("sessions.list kind = %v, want unavailable", out["agora/host.sessions.list"])
	}
	if out["agora/session.permission.answer"].Kind != "not_applicable" {
		t.Errorf("permission.answer kind = %v, want not_applicable", out["agora/session.permission.answer"])
	}
	if out["agora/session.compact.trigger"].Kind != "unsupported" {
		t.Errorf("compact.trigger kind = %v, want unsupported", out["agora/session.compact.trigger"])
	}
}
