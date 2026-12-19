package httpapi

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

// The tests of this file prove that the typed capability entries and summaries
// write the same JSON as the maps they replaced. Each former value is the map
// literal the builder used, copied as it was.
// Free JSON by nature: capabilityDeclarationJSON.Contract,
// capabilityEntryJSON.Modes, buildInstallationCapsMap fields (present, missing,
// models, repositories, stale, gaps), and machineDeclarationCaps fields
// (contract, connector, machine, present, missing, roots, inventory).

func stringFromAnyMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func formerDefaultSessionCapabilitiesMap() map[string]any {
	out := make(map[string]any, len(defaultSessionCapabilityKeys))
	for _, k := range defaultSessionCapabilityKeys {
		lvl := "session"
		switch k {
		case "odea/host.session.spawn", "odea/session.terminate", "odea/session.effort.set", "odea/host.sessions.list", "odea/host.models.list":
			lvl = "installation"
		case "odea/host.fs.browse":
			lvl = "machine"
		case "odea/account.quota.read":
			lvl = "tool_account"
		}
		out[k] = map[string]any{
			"state":       "no",
			"kind":        string(apiv3.CapabilityUnavailable),
			"reason":      nil,
			"reason_code": "no_active_connector",
			"level":       lvl,
		}
	}
	return out
}

func formerPresentCapabilityEntry(key string, rawVal any) map[string]any {
	entry := map[string]any{"state": "yes", "kind": "yes", "reason": nil, "reason_code": nil, "level": capabilityLevel(key)}
	vm, ok := rawVal.(map[string]any)
	if !ok {
		return entry
	}
	if via := stringFromAnyMap(vm, "via"); via != "" {
		entry["via"] = via
	}
	if rel := normalizeReliability(stringFromAnyMap(vm, "reliability", "fiabilite")); rel != "" {
		entry["reliability"] = rel
	}
	if prec := stringFromAnyMap(vm, "precision"); prec != "" {
		entry["precision"] = prec
	}
	if modes, ok := vm["modes"]; ok && modes != nil {
		entry["modes"] = modes
	}
	return entry
}

func TestDefaultSessionCapabilitiesWire(t *testing.T) {
	t.Parallel()
	assertSameJSONValue(t, "default", formerDefaultSessionCapabilitiesMap(), defaultSessionCapabilities())
}

func TestPresentCapabilityEntryWire(t *testing.T) {
	t.Parallel()
	decl := func(s string) any {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, raw := range []string{
		`true`, `{}`, `{"modes":null}`, `{"via":" claude stop ","reliability":"observed","precision":"verified"}`,
		`{"fiabilite":"observe","modes":["cle","pid"]}`, `{"modes":{"a":[1,2.5],"b":"<x>&"},"via":""}`,
	} {
		for _, key := range []string{"odea/session.context.read", "odea/host.session.spawn", "odea/host.fs.browse"} {
			assertSameJSONValue(t, raw+" "+key, formerPresentCapabilityEntry(key, decl(raw)), buildPresentCapabilityEntryFromRaw(key, json.RawMessage(raw)))
		}
	}
}

func TestAbsentCapabilityEntryWire(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"", "session has ended", `a <b> & "c"`} {
		former := map[string]any{"state": "no", "kind": "unavailable", "reason": reason, "reason_code": nil, "level": "session"}
		assertSameJSONValue(t, "absent "+reason, former, absentCapabilityEntry("unavailable", reason, "session"))
	}
}

func TestSessionCapabilitiesSummaryWire(t *testing.T) {
	t.Parallel()
	former := func(raw []byte, hasDeliverer bool) map[string]any {
		present, missing := parseSessionCapabilitiesRaw(raw)
		yes := make([]string, 0, len(present))
		for k := range present {
			yes = append(yes, k)
		}
		sort.Strings(yes)
		no := make(map[string]string)
		for k, v := range missing {
			no[k] = v
		}
		reason := "not declared: no active connector"
		if hasDeliverer {
			reason = "not declared"
		}
		for _, k := range defaultSessionCapabilityKeys {
			if _, ok := present[k]; ok {
				continue
			}
			if _, ok := no[k]; !ok {
				no[k] = reason
			}
		}
		return map[string]any{"yes": yes, "no": no}
	}
	raws := [][]byte{nil, []byte(`{}`), []byte(`{"present":{"odea/session.context.read":{}},"missing":{"odea/session.wake.push":"nope"}}`)}
	for _, raw := range raws {
		for _, deliverer := range []bool{false, true} {
			assertSameWire(t, string(raw), former(raw, deliverer), parseSessionCapabilitiesSummary(raw, deliverer))
		}
	}
	ended := map[string]string{"odea/session.wake.push": "session has ended"}
	assertSameWire(t, "ended", map[string]any{"yes": []string{}, "no": ended}, sessionCapabilitiesSummaryJSON{No: ended, Yes: []string{}})
}

func TestWakeupSummaryReadsTheTypedEntry(t *testing.T) {
	t.Parallel()
	caps := map[string]capabilityEntryJSON{"odea/session.wake.push": absentCapabilityEntry("unavailable", "IDE turn only", "session")}
	got := buildSessionWakeupSummary("push", nil, nil, caps)
	if got.Yes != false || got.Reason != "IDE turn only" || got.Source != "connector" {
		t.Fatalf("wakeup = %+v", got)
	}
	caps["odea/session.wake.push"] = presentCapabilityEntry("session")
	if got := buildSessionWakeupSummary("push", nil, nil, caps); got.Yes != true {
		t.Fatalf("wakeup = %+v", got)
	}
}

func TestSessionUsageEffortQuotaLaunchedWire(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, 12, 19, 12, 0, 0, 123, time.UTC)
	later := ts.Add(5 * time.Minute)
	earlier := ts.Add(-5 * time.Minute)
	inTok := int64(100)
	reqCnt := 3
	row := ports.SessionCapabilitiesRow{
		TokensInput:        &inTok,
		TokensRequestCount: &reqCnt,
		TokensAt:           &ts,
	}
	formerUsage := map[string]any{
		"input": int64(100), "output": int64(0), "cache_read": int64(0),
		"cache_write": int64(0), "requests": 3, "at": ts.UTC().Format(time.RFC3339Nano),
	}
	assertSameWire(t, "usage nil", nil, buildSessionUsageSummary(ports.SessionCapabilitiesRow{}))
	assertSameWire(t, "usage populated", formerUsage, buildSessionUsageSummary(row))

	blank := "   "
	level := "high & <max>"
	assertSameWire(t, "effort nil", nil, buildSessionEffortSummary(nil))
	assertSameWire(t, "effort blank", nil, buildSessionEffortSummary(&blank))
	assertSameWire(t, "effort set", map[string]any{"level": level, "source": "measured"}, buildSessionEffortSummary(&level))

	util := 0.75
	acc := ports.SessionToolAccountSummary{Provider: "anthropic", Label: "work <main>"}
	qRows := []ports.SessionQuotaRow{
		{Scope: " Model ", WindowName: "5h", Utilization: &util, ResetsAt: &later, MeasuredAt: ts},
		{Scope: "model", WindowName: "5h", Utilization: nil, ResetsAt: nil, MeasuredAt: earlier},
	}
	formerQuota := map[string]any{
		"provider":     "anthropic",
		"tool_account": "work <main>",
		"windows": []map[string]any{{
			"scope": "model", "window": "5h", "utilization": &util, "unit": quotaUnit("5h"),
			"resets_at": later.UTC().Format(time.RFC3339Nano), "measured_at": ts.UTC().Format(time.RFC3339Nano),
		}},
	}
	assertSameWire(t, "quota no account", nil, buildSessionQuotaSummary(false, acc, qRows))
	assertSameWire(t, "quota empty", map[string]any{"provider": "anthropic", "tool_account": "work <main>", "windows": []map[string]any{}}, buildSessionQuotaSummary(true, acc, nil))
	assertSameWire(t, "quota populated", formerQuota, buildSessionQuotaSummary(true, acc, qRows))

	tid := int64(42)
	subj := "Fix <bug> & deploy"
	sid := int64(99)
	code := "abc12"
	role := "dev"
	lRows := []ports.SessionLaunchedActionRow{
		{ActionID: 1, TargetSessionID: &sid, TargetCode: &code, TargetRole: &role, ThreadID: &tid, ThreadSubject: &subj, RequestedAt: ts, LastActivityAt: &later},
		{ActionID: 2, RequestedAt: ts, LastActivityAt: &earlier},
	}
	formerLaunched := []map[string]any{
		{
			"action_id": int64(1), "session_id": &sid, "code": &code, "role": &role,
			"thread": map[string]any{"id": int64(42), "subject": subj},
			"since":  ts.UTC().Format(time.RFC3339Nano), "declared": true, "last_activity": later.UTC().Format(time.RFC3339Nano),
		},
		{
			"action_id": int64(2), "session_id": (*int64)(nil), "code": (*string)(nil), "role": (*string)(nil),
			"thread": nil, "since": ts.UTC().Format(time.RFC3339Nano), "declared": false, "last_activity": ts.UTC().Format(time.RFC3339Nano),
		},
	}
	assertSameWire(t, "launched empty", []map[string]any{}, buildSessionLaunchedSummary(nil))
	assertSameWire(t, "launched populated", formerLaunched, buildSessionLaunchedSummary(lRows))
}

func TestCapabilitiesDeclarationAndResponseWire(t *testing.T) {
	t.Parallel()
	declNil, srcNil := extractCapabilitiesDeclarationMeta(nil)
	assertSameWire(t, "decl nil", nil, declNil)
	assertSameWire(t, "src nil", nil, srcNil)

	rawDecl := []byte(`{"tool":"claude","version":"1.2","contract":{"v":2},"declared_at":"2026-12-19T10:00:00Z","present":{}}`)
	declObj, srcVal := extractCapabilitiesDeclarationMeta(rawDecl)
	formerDecl := map[string]any{"tool": "claude", "version": "1.2", "contract": map[string]any{"v": 2}, "declared_at": "2026-12-19T10:00:00Z"}
	assertSameWire(t, "decl set", formerDecl, declObj)
	assertSameWire(t, "src set", "connector", srcVal)

	rawNullContract := []byte(`{"contract":null,"contrat":{"v":2},"present":{}}`)
	var rootNull map[string]any
	if err := json.Unmarshal(rawNullContract, &rootNull); err != nil {
		t.Fatal(err)
	}
	contractFallback := rootNull["contract"]
	if contractFallback == nil {
		contractFallback = rootNull["contrat"]
	}
	formerNullContract := map[string]any{"tool": nil, "version": nil, "contract": contractFallback, "declared_at": nil}
	gotNullContract, _ := extractCapabilitiesDeclarationMeta(rawNullContract)
	assertSameWire(t, "decl null contract falls back to contrat", formerNullContract, gotNullContract)

	caps := defaultSessionCapabilities()
	wakeup := buildSessionWakeupSummary("push", nil, nil, caps)
	formerWakeup := map[string]any{"mode": "push", "source": "declaration", "yes": false, "reason": "no active push deliverer"}
	assertSameWire(t, "wakeup", formerWakeup, wakeup)

	metrics := buildSessionMetricsView(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC), SessionMetricsInput{AgentType: "claude"})
	resp := sessionCapabilitiesResponse{
		AgentType: "claude", Capabilities: caps, Code: "vdp9y", Declaration: declObj,
		Effort: nil, Handle: "a@m", Launched: []sessionLaunchedItemJSON{}, Metrics: metrics,
		Quota: nil, SessionID: 7, Source: srcVal, Usage: nil, VocabularyVersion: 2,
		Waiting: nil, WakeMode: "push", Wakeup: wakeup,
	}
	formerResp := map[string]any{
		"session_id": int64(7), "code": "vdp9y", "handle": "a@m", "agent_type": "claude",
		"wake_mode": "push", "wakeup": formerWakeup, "waiting": nil, "vocabulary_version": 2,
		"declaration": formerDecl, "source": "connector", "capabilities": caps, "metrics": metrics,
		"launched": []map[string]any{}, "usage": nil, "quota": nil, "effort": nil,
	}
	assertSameWire(t, "full response", formerResp, resp)
}

func TestCapabilitiesIngestWire(t *testing.T) {
	t.Parallel()
	caps, err := buildInstallationCapsMap(
		nil,
		map[string]json.RawMessage{"odea/session.context.read": json.RawMessage(`{"via":"stop"}`)},
		map[string]json.RawMessage{"odea/session.wake.push": json.RawMessage(`"a < b & c"`)},
		map[string]string{"odea/session.wake.push": "unavailable"},
		[]json.RawMessage{json.RawMessage(`{"id":"m1"}`)},
		"pro",
		[]json.RawMessage{json.RawMessage(`"/repo"`)},
		"ask",
		[]json.RawMessage{json.RawMessage(`"old"`)},
		[]json.RawMessage{json.RawMessage(`"gap"`)},
	)
	if err != nil {
		t.Fatalf("buildInstallationCapsMap: %v", err)
	}
	former := map[string]any{
		"present":       map[string]any{"odea/session.context.read": map[string]any{"via": "stop"}},
		"missing":       map[string]any{"odea/session.wake.push": "a < b & c"},
		"missing_kinds": map[string]string{"odea/session.wake.push": "unavailable"},
		"models":        []any{map[string]any{"id": "m1"}},
		"subscription":  "pro",
		"repositories":  []any{"/repo"},
		"permission":    "ask",
		"stale":         []any{"old"},
		"gaps":          []any{"gap"},
	}
	assertSameWire(t, "install caps", former, caps)

	emptyCaps, err := buildInstallationCapsMap(nil, nil, nil, nil, nil, "", nil, "", nil, nil)
	if err != nil || emptyCaps != nil {
		t.Fatalf("empty caps = %v, %v", emptyCaps, err)
	}

	var mc machineDeclarationCaps
	mc.DeclaredAt = "2026-12-19T12:00:00Z"
	mergeMachineDeclarationCaps(&mc, map[string]json.RawMessage{
		"present":       json.RawMessage(`{"odea/host.fs.browse":{}}`),
		"missing":       json.RawMessage(`{"odea/host.models.list":"none"}`),
		"missing_kinds": json.RawMessage(`{"odea/host.models.list":"unsupported"}`),
	})
	b, err := json.Marshal(mc)
	if err != nil {
		t.Fatalf("marshal machineDeclarationCaps: %v", err)
	}
	if !strings.Contains(string(b), `"missing_kinds":{"odea/host.models.list":"unsupported"}`) {
		t.Fatalf("unexpected machineDeclarationCaps JSON: %s", b)
	}
}
