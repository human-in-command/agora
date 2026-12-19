package httpapi

import (
	"encoding/json"
	"testing"
)

func TestBuildSessionEffectiveCapabilitiesKinds(t *testing.T) {
	t.Parallel()

	instCaps, _ := json.Marshal(map[string]any{
		"present": map[string]any{
			"odea/host.session.spawn": map[string]any{"via": "cli", "reliability": "observed"},
			"odea/host.models.list":   map[string]any{"via": "catalogue_modeles", "reliability": "assumed"},
		},
		"missing": map[string]any{
			"odea/host.sessions.list": "only spawned conversations are tracked",
		},
		"missing_kinds": map[string]string{
			"odea/host.sessions.list": "not_applicable",
		},
	})
	accCaps, _ := json.Marshal(map[string]any{
		"missing": map[string]any{
			"odea/account.quota.read": "no recent Codex session rate limit reported",
		},
		"missing_codes": map[string]string{
			"odea/account.quota.read": "no_recent_rate_limit",
		},
	})
	sessCaps, _ := json.Marshal(map[string]any{
		"present": map[string]any{
			"odea/session.context.read": map[string]any{"via": "transcript", "reliability": "observed"},
		},
		"missing": map[string]any{
			"odea/session.permission.answer": "runs in autonomous mode",
			"odea/session.wake.push":         "no deliverer: conversation not held",
			"odea/session.compact.trigger":   "adapter gemini does not implement compacter()",
		},
		"missing_kinds": map[string]string{
			"odea/session.permission.answer": "not_applicable",
			"odea/session.wake.push":         "unavailable",
			"odea/session.compact.trigger":   "unsupported",
		},
	})

	caps, _, _ := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps:      sessCaps,
		InstallationCaps: instCaps,
		AccountCaps:      accCaps,
		HasAccount:       true,
	})

	if _, legacy := caps["odea/account.models.list"]; legacy {
		t.Fatalf("legacy odea/account.models.list must not be present")
	}

	wantKinds := map[string]string{
		"odea/host.session.spawn":        "yes",
		"odea/host.models.list":          "yes",
		"odea/host.sessions.list":        "not_applicable",
		"odea/account.quota.read":        "unavailable",
		"odea/session.context.read":      "yes",
		"odea/session.permission.answer": "not_applicable",
		"odea/session.wake.push":         "unavailable",
		"odea/session.compact.trigger":   "unsupported",
		"odea/host.fs.browse":            "unavailable",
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
		"missing":       map[string]any{"odea/account.quota.read": "adapter xai does not implement lire_quotas()"},
		"missing_codes": map[string]string{"odea/account.quota.read": "unmeasured"},
	})
	caps2, _, _ := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		AccountCaps: unmeasuredAcc,
		HasAccount:  true,
	})
	if got := caps2["odea/account.quota.read"].(map[string]any)["kind"]; got != "unsupported" {
		t.Errorf("unmeasured quota kind = %v, want unsupported", got)
	}
}

func TestCollectInstallationDeclPreservesMetadataAndKinds(t *testing.T) {
	t.Parallel()

	decl := map[string]any{
		"present": map[string]any{
			"odea/session.terminate": map[string]any{
				"via":         "claude stop",
				"reliability": "observe",
				"precision":   "verified",
				"modes":       []any{"cle", "pid"},
			},
			"odea/session.context.read": map[string]any{
				"via":         "transcript",
				"reliability": "observed",
			},
		},
		"missing": map[string]any{
			"odea/host.sessions.list":        "sessions registry missing",
			"odea/session.permission.answer": "runs in autonomous mode",
			"odea/session.compact.trigger":   "adapter x does not implement compacter()",
		},
		"missing_kinds": map[string]any{
			"odea/host.sessions.list":        "unavailable",
			"odea/session.permission.answer": "not_applicable",
			"odea/session.compact.trigger":   "unsupported",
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
	term := out["odea/session.terminate"]
	if term.Kind != "yes" || term.Via == nil || *term.Via != "claude stop" || term.Reliability == nil || *term.Reliability != "observed" || term.Precision == nil || *term.Precision != "verified" || term.Modes == nil {
		t.Fatalf("unexpected terminate entry: %#v", term)
	}
	ctxEntry := out["odea/session.context.read"]
	if ctxEntry.Kind != "yes" || ctxEntry.Level != "session" {
		t.Fatalf("unexpected context entry: %#v", ctxEntry)
	}
	if out["odea/host.sessions.list"].Kind != "unavailable" {
		t.Errorf("sessions.list kind = %v, want unavailable", out["odea/host.sessions.list"])
	}
	if out["odea/session.permission.answer"].Kind != "not_applicable" {
		t.Errorf("permission.answer kind = %v, want not_applicable", out["odea/session.permission.answer"])
	}
	if out["odea/session.compact.trigger"].Kind != "unsupported" {
		t.Errorf("compact.trigger kind = %v, want unsupported", out["odea/session.compact.trigger"])
	}
}
