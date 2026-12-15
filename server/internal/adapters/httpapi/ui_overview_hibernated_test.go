package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestOverviewHibernatedSessionIntegration checks that GET /api/v3/ui/overview keeps a
// hibernated session visible even when it is ended and silent in the window: it carries
// state "hibernated", hibernated=true, hibernated_at set, and stays listed among the
// members of the open thread it takes part in.
func TestOverviewHibernatedSessionIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()

	sid, code, agentID := h.declareSession(t, "hibernated-worker")

	// An open thread the session takes part in.
	tid := h.openThread(t, "Hibernated member thread", 0)
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role) VALUES ($1, $2, $3, 'member')`,
		tid, agentID, sid); err != nil {
		t.Fatalf("insert participant: %v", err)
	}

	// The session ended long ago, is unseen in the window and wrote nothing in it.
	if _, err := h.pool.Exec(ctx, `
		UPDATE sessions SET ended_at = $2, end_reason = 'detached', last_seen_at = $3 WHERE id = $1`,
		sid, now.Add(-6*time.Hour), now.Add(-6*time.Hour)); err != nil {
		t.Fatalf("end session: %v", err)
	}

	// The hibernated handoff that keeps it warm.
	var handoffID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle,
		                      trigger_kind, handoff_note, deposited_at)
		VALUES ($1, $2, 'hibernated', 'operator', 'owner', 'hibernate', 'hibernated note', $3)
		RETURNING id`, sid, agentID, now.Add(-2*time.Hour)).Scan(&handoffID); err != nil {
		t.Fatalf("insert hibernated handoff: %v", err)
	}
	if handoffID == 0 {
		t.Fatal("no hibernated handoff id")
	}

	resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?window_h=3", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var ov struct {
		Window struct {
			Sessions []struct {
				Code         string  `json:"code"`
				State        string  `json:"state"`
				Hibernated   bool    `json:"hibernated"`
				HibernatedAt *string `json:"hibernated_at"`
			} `json:"sessions"`
			Threads []struct {
				ID      int64    `json:"id"`
				Members []string `json:"members"`
			} `json:"threads"`
		} `json:"window"`
	}
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}

	var found bool
	for _, s := range ov.Window.Sessions {
		if s.Code != code {
			continue
		}
		found = true
		if s.State != "hibernated" {
			t.Errorf("session %s: state %q, want %q", code, s.State, "hibernated")
		}
		if !s.Hibernated {
			t.Errorf("session %s: hibernated = false, want true", code)
		}
		if s.HibernatedAt == nil || *s.HibernatedAt == "" {
			t.Errorf("session %s: hibernated_at missing", code)
		}
	}
	if !found {
		t.Fatalf("overview: hibernated session %s missing from window.sessions", code)
	}

	for _, th := range ov.Window.Threads {
		if th.ID != tid {
			continue
		}
		member := false
		for _, m := range th.Members {
			if m == code {
				member = true
			}
		}
		if !member {
			t.Errorf("thread %d: members %v, want the hibernated session %s", tid, th.Members, code)
		}
		return
	}
	t.Fatalf("overview: open thread %d missing", tid)
}
