package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

func TestCommandUsageFromConnectorToAdmin(t *testing.T) {
	h := setupW3Harness(t)
	sid, code, _ := h.declareSession(t, "usage-worker")

	post := func(headers map[string]string, totals ...map[string]any) int {
		t.Helper()
		resp, _ := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/usage", map[string]any{"totals": totals}, headers)
		return resp.StatusCode
	}
	total := func(session int64, command, outcome, slug string, uses int) map[string]any {
		return map[string]any{"session_id": session, "command": command, "outcome": outcome,
			"error": slug, "le_ms": 250, "uses": uses, "argument": "SECRET_ARGUMENT"}
	}
	if s := post(nil, total(sid, "read", "ok", "", 1)); s != http.StatusUnauthorized && s != http.StatusForbidden {
		t.Fatalf("anonymous report: %d", s)
	}
	for i := 0; i < 2; i++ { // two batches add up
		if s := post(h.machHeaders,
			total(sid, "write", "ok", "", 3),
			total(sid, "write", "error", "usage", 1),
			total(sid, "write", "refused", "not_received", 4),
			total(sid+999, "read", "ok", "", 1), // no such session: counted without an agent
			total(sid, "SECRET typed words", "ok", "", 1),
		); s != http.StatusOK {
			t.Fatalf("report: %d", s)
		}
	}

	const path = "/api/v3/admin/telemetry/functional"
	if resp, _ := rtJSON(t, h.srv, http.MethodGet, path, nil, h.sessionHeaders(code)); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an agent must not read the usage: %d", resp.StatusCode)
	}
	read := func() domain.CommandUsageReport {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, path, nil, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("telemetry: %d %s", resp.StatusCode, raw)
		}
		if strings.Contains(string(raw), "SECRET") {
			t.Fatalf("content reached the usage: %s", raw)
		}
		var out struct {
			Commands domain.CommandUsageReport `json:"commands"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Commands
	}
	w := read().Window7d
	if w.Totals.Uses != 18 || w.Totals.Refused != 8 || w.Totals.Errors != 2 {
		t.Fatalf("totals %+v", w.Totals)
	}
	if len(w.ByCommand) != 2 || w.ByCommand[0].Command != "write" || *w.ByCommand[0].P50MS != 250 {
		t.Fatalf("commands %+v", w.ByCommand)
	}
	if len(w.ByAgent) != 1 || w.ByAgent[0].AgentHandle != "usage-worker@workstation" || w.ByAgent[0].Uses != 16 {
		t.Fatalf("agents %+v", w.ByAgent)
	}

	// The window follows the clock: 10 days later, only the 30 days see them.
	h.clk.now = h.clk.now.AddDate(0, 0, 10)
	later := read()
	if later.Window7d.Totals.Uses != 0 || later.Window30d.Totals.Uses != 18 {
		t.Fatalf("windows %+v", later)
	}
}
