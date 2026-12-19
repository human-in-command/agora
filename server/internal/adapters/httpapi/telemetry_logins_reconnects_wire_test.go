package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The tests in this file prove that the typed responses of the telemetry,
// logins and reconnects routes write the exact same bytes as the maps they
// replaced. Free JSON by nature: front_serveur.recents entries in
// uiTelemetryFrontServer (map[string]json.RawMessage).

func telemetryWireBytes(t *testing.T, v any) string {
	t.Helper()
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, v)
	return rec.Body.String()
}

func assertTelemetrySameWire(t *testing.T, name string, before, after any) {
	t.Helper()
	if b, a := telemetryWireBytes(t, before), telemetryWireBytes(t, after); b != a {
		t.Errorf("%s: JSON changed\nbefore: %s\n after: %s", name, b, a)
	}
}

func TestUITelemetryAcceptedWireUnchanged(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 2, 50} {
		assertTelemetrySameWire(t, "accepted",
			map[string]any{"accepted": n},
			uiTelemetryAcceptedResponse{Accepted: n},
		)
	}
}

func TestFirstRawSlogAttrFormatsValues(t *testing.T) {
	t.Parallel()
	ev := map[string]json.RawMessage{
		"status": json.RawMessage("null"),
		"statut": json.RawMessage(" 12 "),
	}
	var textBuf bytes.Buffer
	textLog := slog.New(slog.NewTextHandler(&textBuf, nil))
	textLog.Info("e", firstRawSlogAttr("status", ev, "status", "statut"), firstRawSlogAttr("missing", ev, "missing"))
	if got := textBuf.String(); !strings.Contains(got, "status=12") || !strings.Contains(got, "missing=<nil>") {
		t.Fatalf("text log = %q, want status=12 and missing=<nil>", got)
	}
}

func TestUITelemetryNilCollectorSnapshotWireUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 10, 0, 0, 123, time.UTC)
	var nilCollector *uiTelemetryCollector
	before := map[string]any{
		"server_time": now.UTC().Format(time.RFC3339Nano),
		"uptime_s":    0.0,
		"back":        map[string]any{"routes": []any{}},
		"front_serveur": map[string]any{
			"total_evenements": 0,
			"par_genre_vue":    []any{},
			"recents":          []any{},
		},
	}
	assertTelemetrySameWire(t, "nil collector snapshot", before, nilCollector.Snapshot(now))
}

func TestUITelemetrySnapshotAndResetWireUnchanged(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	now := start.Add(12500 * time.Millisecond)

	c := newUITelemetryCollector(start)
	c.RecordHTTP("GET", "/api/v3/threads", "/api/v3/threads", 200, 15*time.Millisecond)
	c.RecordHTTP("GET", "/api/v3/threads", "/api/v3/threads", 500, 45*time.Millisecond)
	c.RecordHTTP("POST", "/api/v3/ui/logins/{login_id}/seen", "/api/v3/ui/logins/1/seen", 200, 5*time.Millisecond)

	longDetail := "  <b>" + strings.Repeat("x", telemetryMaxJSErrorLen+20) + "&</b>  "
	rawEvents := `[
		null,
		{"kind":"js_error","view":"for-you","detail":` + func() string { b, _ := json.Marshal(longDetail); return string(b) }() + `,"nested":{"z":1,"a":"<tag>&"},"lineno":42},
		{"kind":"js_error","detail":null,"message":12},
		{"genre":"appel_lent","vue":"reseau","path":"/api/v3/ui/overview?a=1&b=2","dureeMs":512.5,"status":200}
	]`

	var oldEvents []map[string]any
	if err := json.Unmarshal([]byte(rawEvents), &oldEvents); err != nil {
		t.Fatalf("unmarshal old events: %v", err)
	}
	var newEvents []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawEvents), &newEvents); err != nil {
		t.Fatalf("unmarshal new events: %v", err)
	}

	gotCount := c.RecordFront(newEvents, now)
	if gotCount != 3 {
		t.Fatalf("RecordFront = %d, want 3", gotCount)
	}

	// Build the former Snapshot output on the same inputs.
	ts := now.UTC().Format(time.RFC3339Nano)
	oldRecents := make([]map[string]any, 0, 3)
	for _, ev := range oldEvents {
		if ev == nil {
			continue
		}
		kind, _ := ev["kind"].(string)
		if kind == "" {
			kind, _ = ev["genre"].(string)
		}
		entry := make(map[string]any, len(ev)+1)
		for k, v := range ev {
			if (kind == "js_error" || kind == "js_unhandled_rejection") && (k == "detail" || k == "details" || k == "message") {
				if s, ok := v.(string); ok {
					entry[k] = truncateRunes(strings.TrimSpace(s), telemetryMaxJSErrorLen)
					continue
				}
			}
			entry[k] = v
		}
		entry["received_at"] = ts
		oldRecents = append(oldRecents, entry)
	}

	beforePopulated := map[string]any{
		"server_time": now.UTC().Format(time.RFC3339Nano),
		"uptime_s":    12.5,
		"journal":     "",
		"seuils":      map[string]any{},
		"systeme":     map[string]any{},
		"back": map[string]any{
			"total_requests": int64(3),
			"total_errors":   int64(1),
			"routes": []map[string]any{
				{
					"route":  "GET /api/v3/threads",
					"count":  int64(2),
					"errors": int64(1),
					"avg_ms": 30.0,
					"p50_ms": 15.0,
					"p95_ms": 45.0,
					"max_ms": 45.0,
				},
				{
					"route":  "POST /api/v3/ui/logins/{login_id}/seen",
					"count":  int64(1),
					"errors": int64(0),
					"avg_ms": 5.0,
					"p50_ms": 5.0,
					"p95_ms": 5.0,
					"max_ms": 5.0,
				},
			},
		},
		"front_serveur": map[string]any{
			"total_evenements": int64(3),
			"par_genre_vue": []map[string]any{
				{"kind": "appel_lent", "view": "reseau", "count": int64(1)},
				{"kind": "js_error", "view": "for-you", "count": int64(1)},
				{"kind": "js_error", "view": "unknown", "count": int64(1)},
			},
			"recents": oldRecents,
		},
	}
	assertTelemetrySameWire(t, "populated snapshot", beforePopulated, c.Snapshot(now))

	resetAt := now.Add(5 * time.Second)
	beforeReset := map[string]any{
		"server_time": resetAt.UTC().Format(time.RFC3339Nano),
		"uptime_s":    0.0,
		"journal":     "",
		"seuils":      map[string]any{},
		"systeme":     map[string]any{},
		"back": map[string]any{
			"total_requests": int64(0),
			"total_errors":   int64(0),
			"routes":         []map[string]any{},
		},
		"front_serveur": map[string]any{
			"total_evenements": int64(0),
			"par_genre_vue":    []map[string]any{},
			"recents":          []map[string]any{},
		},
	}
	assertTelemetrySameWire(t, "reset snapshot", beforeReset, c.Reset(resetAt))
}

func TestUILoginsWireUnchanged(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 19, 9, 30, 0, 456, time.UTC)
	seenAt := at.Add(10 * time.Minute)

	beforeItems := []map[string]any{
		{
			"id":           int64(1),
			"at":           at.UTC().Format(time.RFC3339Nano),
			"ok":           true,
			"login":        emptyToNil("alice"),
			"display_name": emptyToNil("Alice <Admin & Ops>"),
			"ip":           "203.0.113.10",
			"origin":       "https://odea.example",
			"browser":      "Firefox",
			"new_ip":       false,
			"method":       "passkey",
			"seen_at":      formatTimePtr(&seenAt),
		},
		{
			"id":           int64(2),
			"at":           at.UTC().Format(time.RFC3339Nano),
			"ok":           false,
			"login":        emptyToNil(""),
			"display_name": emptyToNil(""),
			"ip":           "203.0.113.11",
			"origin":       "",
			"browser":      "",
			"new_ip":       true,
			"method":       "password",
			"seen_at":      formatTimePtr(nil),
		},
	}
	afterItems := []uiLoginItem{
		{
			ID:          1,
			At:          at.UTC().Format(time.RFC3339Nano),
			OK:          true,
			Login:       textOrNil("alice"),
			DisplayName: textOrNil("Alice <Admin & Ops>"),
			IP:          "203.0.113.10",
			Origin:      "https://odea.example",
			Browser:     "Firefox",
			NewIP:       false,
			Method:      "passkey",
			SeenAt:      timeTextOrNil(&seenAt),
		},
		{
			ID:          2,
			At:          at.UTC().Format(time.RFC3339Nano),
			OK:          false,
			Login:       textOrNil(""),
			DisplayName: textOrNil(""),
			IP:          "203.0.113.11",
			Origin:      "",
			Browser:     "",
			NewIP:       true,
			Method:      "password",
			SeenAt:      timeTextOrNil(nil),
		},
	}

	assertTelemetrySameWire(t, "logins populated",
		map[string]any{"items": beforeItems, "all": true},
		uiLoginsResponse{Items: afterItems, All: true},
	)
	assertTelemetrySameWire(t, "logins empty",
		map[string]any{"items": make([]map[string]any, 0), "all": false},
		uiLoginsResponse{Items: make([]uiLoginItem, 0), All: false},
	)
	assertTelemetrySameWire(t, "login seen",
		map[string]any{"ok": true, "id": int64(42)},
		uiLoginSeenResponse{OK: true, ID: 42},
	)
}

func TestUIReconnectsWireUnchanged(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, 12, 19, 8, 0, 0, 789, time.UTC)
	expiresAt := createdAt.Add(15 * time.Minute)
	machineID := int64(7)
	urlStr := "https://auth.example/login?a=1&b=<x>"
	codeStr := "ABCD-1234"
	msgStr := "Check <browser> & paste code"

	beforeItems := []map[string]any{
		{
			"id":            "rec-1",
			"machine_id":    &machineID,
			"tool":          "claude",
			"step":          "awaiting_code",
			"url":           derefStrPtr(&urlStr),
			"user_code":     derefStrPtr(&codeStr),
			"awaiting_code": true,
			"message":       derefStrPtr(&msgStr),
			"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
			"expires_at":    expiresAt.UTC().Format(time.RFC3339Nano),
		},
		{
			"id":            "rec-2",
			"machine_id":    (*int64)(nil),
			"tool":          "codex",
			"step":          "pending",
			"url":           derefStrPtr(nil),
			"user_code":     derefStrPtr(nil),
			"awaiting_code": false,
			"message":       derefStrPtr(nil),
			"created_at":    createdAt.UTC().Format(time.RFC3339Nano),
			"expires_at":    expiresAt.UTC().Format(time.RFC3339Nano),
		},
	}
	afterItems := []uiReconnectItem{
		{
			ID:           "rec-1",
			MachineID:    &machineID,
			Tool:         "claude",
			Step:         "awaiting_code",
			URL:          derefStrPtr(&urlStr),
			UserCode:     derefStrPtr(&codeStr),
			AwaitingCode: true,
			Message:      derefStrPtr(&msgStr),
			CreatedAt:    createdAt.UTC().Format(time.RFC3339Nano),
			ExpiresAt:    expiresAt.UTC().Format(time.RFC3339Nano),
		},
		{
			ID:           "rec-2",
			MachineID:    nil,
			Tool:         "codex",
			Step:         "pending",
			URL:          derefStrPtr(nil),
			UserCode:     derefStrPtr(nil),
			AwaitingCode: false,
			Message:      derefStrPtr(nil),
			CreatedAt:    createdAt.UTC().Format(time.RFC3339Nano),
			ExpiresAt:    expiresAt.UTC().Format(time.RFC3339Nano),
		},
	}

	assertTelemetrySameWire(t, "reconnects populated",
		map[string]any{"items": beforeItems, "count": len(beforeItems)},
		uiReconnectsResponse{Items: afterItems, Count: len(afterItems)},
	)
	assertTelemetrySameWire(t, "reconnects empty",
		map[string]any{"items": make([]map[string]any, 0), "count": 0},
		uiReconnectsResponse{Items: make([]uiReconnectItem, 0), Count: 0},
	)
}
