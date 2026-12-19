package httpapi

import (
	"encoding/json"
	"sort"
	"testing"

	"odea/shared/apiv3"
)

// The tests of this file prove that the typed capability entries and summaries
// write the same JSON as the maps they replaced. Each former value is the map
// literal the builder used, copied as it was.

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
		`{"fiabilite":"observe","modes":["cle","pid"]}`, `{"modes":{"b":"<x>&","a":[1,2.50]},"via":""}`,
	} {
		for _, key := range []string{"odea/session.context.read", "odea/host.session.spawn", "odea/host.fs.browse"} {
			assertSameJSONValue(t, raw+" "+key, formerPresentCapabilityEntry(key, decl(raw)), buildPresentCapabilityEntry(key, decl(raw)))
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
	if got["yes"] != false || got["reason"] != "IDE turn only" || got["source"] != "connector" {
		t.Fatalf("wakeup = %v", got)
	}
	caps["odea/session.wake.push"] = presentCapabilityEntry("session")
	if got := buildSessionWakeupSummary("push", nil, nil, caps); got["yes"] != true {
		t.Fatalf("wakeup = %v", got)
	}
}
