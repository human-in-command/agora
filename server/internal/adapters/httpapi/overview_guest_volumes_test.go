package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestOverviewGuestVolumesIntegration checks that GET /api/v3/ui/overview gives a code
// gateway guest the volume of its messages in its gateway's thread over the window
// (`messages`, `recent`, `threads`), so the Network view styles its line by activity
// (agora#18); a silent guest keeps zero and no thread.
func TestOverviewGuestVolumesIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	newGuest := func(name string) int64 {
		t.Helper()
		var aid int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, repo) VALUES ($1, $2, 'guest', 'gateway') RETURNING id`,
			name, h.machineID).Scan(&aid); err != nil {
			t.Fatalf("insert guest agent %s: %v", name, err)
		}
		return aid
	}

	tBusy := h.openThread(t, "Guest busy thread", 0)
	tQuiet := h.openThread(t, "Guest quiet thread", 0)
	busy := newGuest("guest-busy")
	quiet := newGuest("guest-quiet")
	// The overview compares the expiry with the database's now(), not with the fake clock.
	for _, g := range []struct {
		agent, thread int64
		name          string
	}{{busy, tBusy, "Busy guest"}, {quiet, tQuiet, "Quiet guest"}} {
		exec(`
			INSERT INTO gateways (thread_id, agent_id, name, salt, code_hash, created_by, created_by_user_id, expires_at, activated_at)
			VALUES ($1, $2, $3, 'salt', $4, 'test', $5, $6, $7)`,
			g.thread, g.agent, g.name, "hash-"+g.name, h.ownerUserID, time.Now().Add(48*time.Hour), now.Add(-2*time.Hour))
	}
	// the busy guest: 3 messages (kind 'message', as the gateway writes them) in the window,
	// 1 of them in the last 10 minutes, plus one system line and one before the window
	// (neither counts).
	for _, at := range []time.Duration{-90 * time.Minute, -40 * time.Minute, -5 * time.Minute} {
		exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'guest note', $4)`, tBusy, h.ownerUserID, busy, now.Add(at))
	}
	// a system line caused by the guest carries no author (messages CHECK: system <=> no
	// author_agent): it must not count either.
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, caused_by_agent, content, created_at)
		VALUES ($1, $2, 'system', $3, 'system line', $4)`, tBusy, h.ownerUserID, busy, now.Add(-20*time.Minute))
	exec(`INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'old note', $4)`, tBusy, h.ownerUserID, busy, now.Add(-5*time.Hour))

	resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var ov struct {
		Window struct {
			Guests []struct {
				AgentID  int64 `json:"agent_id"`
				ThreadID int64 `json:"thread_id"`
				Messages int   `json:"messages"`
				Recent   int   `json:"recent"`
				Threads  []struct {
					ThreadID int64 `json:"thread_id"`
					Messages int   `json:"messages"`
				} `json:"threads"`
			} `json:"guests"`
		} `json:"window"`
	}
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	seen := map[int64]bool{}
	for _, g := range ov.Window.Guests {
		switch g.AgentID {
		case busy:
			seen[busy] = true
			if g.Messages != 3 || g.Recent != 1 || len(g.Threads) != 1 || g.Threads[0].ThreadID != tBusy || g.Threads[0].Messages != 3 {
				t.Errorf("busy guest: got %+v, want 3 messages, 1 recent, threads [{%d 3}]", g, tBusy)
			}
		case quiet:
			seen[quiet] = true
			if g.Messages != 0 || g.Recent != 0 || len(g.Threads) != 0 {
				t.Errorf("quiet guest: got %+v, want zero and no thread", g)
			}
		}
	}
	if !seen[busy] || !seen[quiet] {
		t.Fatalf("overview guests missing (busy %v, quiet %v): %s", seen[busy], seen[quiet], raw)
	}
}
