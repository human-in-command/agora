package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

// The typed uiUsageResponse must reproduce the exact JSON contract of the
// previous untyped response: same keys, explicit nulls for nullable fields,
// and [] (never null) for the list fields.
func TestUIUsageResponseJSONContract(t *testing.T) {
	empty := uiUsageResponse{
		Totals:          uiUsageTotals{Engines: map[string]int64{}},
		Sessions:        make([]uiUsageSessionItem, 0),
		Repositories:    make([]uiUsageNamedGroup, 0),
		Threads:         make([]uiUsageThreadGroup, 0),
		Models:          make([]uiUsageModelGroup, 0),
		Launchers:       make([]uiUsageNamedGroup, 0),
		QuotaDeltas:     map[string]domain.AccountQuotaDelta{},
		CacheEfficiency: make([]domain.ToolCacheEfficiency, 0),
	}
	emptyRaw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty response: %v", err)
	}
	var emptyTop map[string]json.RawMessage
	if err := json.Unmarshal(emptyRaw, &emptyTop); err != nil {
		t.Fatalf("unmarshal empty response: %v", err)
	}
	wantTop := []string{
		"totals", "sessions", "repositories", "threads", "models", "launchers",
		"quota_deltas", "now", "window", "since", "until", "custom_range",
		"step_s", "bar_count", "measured_since", "cache_efficiency",
	}
	if len(emptyTop) != len(wantTop) {
		t.Fatalf("expected %d top-level keys, got %d (%v)", len(wantTop), len(emptyTop), emptyTop)
	}
	for _, k := range wantTop {
		if _, ok := emptyTop[k]; !ok {
			t.Fatalf("missing top-level key %q in %s", k, emptyRaw)
		}
	}
	for k, want := range map[string]string{
		"sessions": "[]", "repositories": "[]", "threads": "[]",
		"models": "[]", "launchers": "[]", "quota_deltas": "{}",
		"cache_efficiency": "[]",
	} {
		if got := string(emptyTop[k]); got != want {
			t.Fatalf("%q = %s, want %s", k, got, want)
		}
	}
	var tot map[string]json.RawMessage
	_ = json.Unmarshal(emptyTop["totals"], &tot)
	if got := string(tot["engines"]); got != "{}" {
		t.Fatalf("engines = %s, want {}", got)
	}
	if got := string(emptyTop["measured_since"]); got != "null" {
		t.Fatalf("measured_since = %s, want null", got)
	}

	// Filled response: nullable semantics and the exact 40 session keys.
	tier := domain.BillingTierPaid
	share := 12.5
	acc := int64(3)
	tid := int64(11)
	slot := 4
	filled := uiUsageResponse{
		Sessions: []uiUsageSessionItem{{
			ID: 7, Role: usageStrPtr("dev"), Agent: "a", AgentType: "gemini",
			Tool: "gemini", Machine: "m", Repository: "r", Spaces: []string{},
			Level: usageStrPtr("advanced"), ToolAccountID: &acc,
			BillingTier: &tier, QuotaSharePct: &share, ThreadID: &tid,
			RequestsMeasure: domain.RequestsNotReported,
			Bars:            [][5]int64{{1, 2, 3, 4, 5}},
		}},
		Repositories: []uiUsageNamedGroup{{Name: "repo", Color: &slot}},
		Threads:      []uiUsageThreadGroup{{ID: 11, Subject: "thread 11"}},
		Models:       []uiUsageModelGroup{{Name: "m", Reasoning: usageStrPtr("high")}},
	}
	filledRaw, err := json.Marshal(filled)
	if err != nil {
		t.Fatalf("marshal filled response: %v", err)
	}
	filledBody := string(filledRaw)
	for _, want := range []string{
		`"code":null`, `"role":"dev"`, `"spaces":[]`, `"level":"advanced"`,
		`"tool_account_id":3`, `"billing_tier":"paid"`, `"quota_share_pct":12.5`, `"requests_measure":"not_reported"`,
		`"thread_id":11`, `"thread_subject":null`, `"ended_at":null`,
		`"context_used":null`, `"context_max":null`, `"context_nature":null`,
		`"bars":[[1,2,3,4,5]]`, `"color":4`, `"reasoning":"high"`, `"cache_efficiency":null`,
	} {
		if !strings.Contains(filledBody, want) {
			t.Fatalf("missing %s in %s", want, filledBody)
		}
	}
	var top map[string]json.RawMessage
	_ = json.Unmarshal(filledRaw, &top)
	var sessList []map[string]json.RawMessage
	if err := json.Unmarshal(top["sessions"], &sessList); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	if len(sessList) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessList))
	}
	wantKeys := []string{
		"id", "code", "role", "agent", "agent_type", "tool", "machine", "repository",
		"spaces", "all_spaces", "model", "reasoning", "by_reasoning", "level", "engine",
		"tool_account_id", "provider", "account_label", "billing_tier", "quota_share_pct",
		"messages", "messages_total", "launcher", "thread_id", "thread_subject", "tokens",
		"input", "output", "cache_read", "cache_write", "context_used", "context_max",
		"context_nature", "requests", "requests_measure", "open", "started_at", "ended_at", "bars",
		"cache_efficiency",
	}
	sess := sessList[0]
	if len(sess) != len(wantKeys) {
		t.Fatalf("expected %d session keys, got %d (%v)", len(wantKeys), len(sess), sess)
	}
	for _, k := range wantKeys {
		if _, ok := sess[k]; !ok {
			t.Fatalf("missing session key %q in %s", k, filledBody)
		}
	}
}
