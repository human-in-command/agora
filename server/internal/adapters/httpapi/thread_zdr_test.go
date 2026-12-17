package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"agora/server/internal/domain"
)

// A thread where a client's project meets a subscription that is not ZDR says so once,
// without waking anyone.
func TestThreadZDRSignalIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	tick := func(want int) {
		t.Helper()
		if n, err := h.worker.RunThreadZDRTick(ctx); err != nil || n != want {
			t.Fatalf("tick: %d line(s), err=%v, want %d", n, err, want)
		}
	}
	lines := func(tid int64) []string {
		t.Helper()
		rows, err := h.pool.Query(ctx, `SELECT content FROM messages WHERE thread_id = $1 AND event_data->>'by' = 'zdr' ORDER BY id`, tid)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}

	clientID, _, _ := h.declareSession(t, "client-agent")
	homeID, homeCode, homeAgent := h.declareSession(t, "home-agent")
	exec(`UPDATE sessions SET adapter = 'cursor-agent' WHERE id = $1`, clientID)
	var accountID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'cursor', 'Cursor', 'subscription', 'cursor:zdr') RETURNING id`, h.ownerUserID).Scan(&accountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/tool-accounts/%d/marks", accountID), map[string]any{"zdr": "yes"}, h.opHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("mark the subscription: %d %s", resp.StatusCode, raw)
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects", map[string]any{"display_name": "Client Site"}, h.opHeaders)
	var project struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &project); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project: %d %s", resp.StatusCode, raw)
	}
	exec(`UPDATE sessions SET repository_id = $1 WHERE id = $2`, project.ID, clientID)

	tid := h.openThread(t, "Client work", 0, "client-agent@workstation")
	invite := func(tid int64) string {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", tid), map[string]any{"reason": "why this test brings the participant in", "agent": "home-agent@workstation"}, h.opHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("invite: %d %s", resp.StatusCode, raw)
		}
		var out struct {
			Warning string `json:"warning"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.Warning
	}

	// No project is marked: nothing is said.
	unmarked := h.openThread(t, "Unmarked", 0, "client-agent@workstation")
	if w := invite(unmarked); w != "" {
		t.Fatalf("warning without a mark: %q", w)
	}
	tick(0)
	exec(`DELETE FROM thread_participants WHERE thread_id = $1`, unmarked)

	if resp, raw := rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/projects/%d/client-zdr", project.ID), map[string]any{"client_zdr": true}, h.opHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("mark the project: %d %s", resp.StatusCode, raw)
	}
	tick(0)
	if w := invite(tid); !strings.Contains(w, "Claude Code is not ZDR") {
		t.Fatalf("invitation warning = %q", w)
	}

	// Only the sessions of the thread's owner count.
	var otherUser, otherMachine int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin) VALUES ('mate', 'Mate', 'mate@example.test', false) RETURNING id`).Scan(&otherUser); err != nil {
		t.Fatal(err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'mate-box', 'machine') RETURNING id`, otherUser).Scan(&otherMachine); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE agents SET machine_id = $1 WHERE id = $2`, otherMachine, homeAgent)
	tick(0)
	exec(`UPDATE agents SET machine_id = $1 WHERE id = $2`, h.machineID, homeAgent)

	if items, cursor := h.deliver(t, clientID, ""); len(items) > 0 {
		h.ack(t, clientID, cursor)
	}
	tick(1)
	tick(0)
	if got := lines(tid); len(got) != 1 || got[0] != "Claude Code is not ZDR: talk freely, without the client's confidential data." {
		t.Fatalf("lines = %q", got)
	}

	// The line alone wakes nobody; it comes with the next message.
	if items, _ := h.deliver(t, clientID, ""); len(items) != 0 {
		t.Fatalf("the line woke a session: %+v", items)
	}
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{"content": "hello"}, h.opHeaders); resp.StatusCode != http.StatusCreated {
		t.Fatalf("post: %d %s", resp.StatusCode, raw)
	}
	items, _ := h.deliver(t, clientID, "")
	if len(items) != 2 || items[0].MessageKind != domain.MessageKindSystem || items[1].Content != "hello" {
		t.Fatalf("items = %+v, want the line then the message", items)
	}

	// A newcomer reads it in its welcome sheet.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/welcome", homeID), nil, h.sessionHeaders(homeCode))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), fmt.Sprintf("Client under ZDR (#%d)", tid)) {
		t.Fatalf("welcome: %d %s", resp.StatusCode, raw)
	}

	// A session of the client's project outside ZDR is said too, once.
	exec(`UPDATE sessions SET adapter = 'claude-code' WHERE id = $1`, clientID)
	tick(1)
	tick(0)
	if got := lines(tid); len(got) != 2 || !strings.Contains(got[1], "client-agent") {
		t.Fatalf("lines = %q", got)
	}
}
