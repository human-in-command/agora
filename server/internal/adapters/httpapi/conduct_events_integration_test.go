package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestConductEventsEndToEndAndAdminTelemetry(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	sid, sessCode, agentID := h.declareSession(t, "conduct-worker")
	sessHeaders := h.sessionHeaders(sessCode)
	_, peerCode, _ := h.declareSession(t, "conduct-peer")
	_ = peerCode

	const secretSubject = "SECRET_THREAD_SUBJECT_40"
	const secretBody = "SECRET_MESSAGE_BODY_40"
	const secretGoal = "SECRET_GOAL_TEXT_40 ABC-12 ABC-13 ABC-14 ABC-15"

	// Open a thread with the agent session and owner as participants.
	threadID := h.openThread(t, secretSubject, 0, "conduct-worker@workstation")
	// Mark thread read for the session so blind-write guard does not block normal writes.
	if resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), nil, sessHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("read thread messages: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 1. too_long reminder on threadID: a long message with summary in a DIFFERENT
	// thread must NOT resolve it; a long message with summary in the SAME thread DOES.
	otherThreadID := h.openThread(t, "Other thread for same-thread follow-up check", 0, "conduct-worker@workstation")
	if resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", otherThreadID), nil, sessHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("read other thread messages: status=%d body=%s", resp.StatusCode, string(raw))
	}
	longWithoutSummary := secretBody + " " + strings.Repeat("a", 1600)
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": longWithoutSummary,
	}, sessHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post too_long without summary: status=%d body=%s", resp.StatusCode, string(raw))
	}
	h.clk.now = h.clk.now.Add(2 * time.Minute)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", otherThreadID), map[string]any{
		"content": longWithoutSummary,
		"summary": "Summary in another thread must not resolve threadID",
	}, sessHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post too_long with summary on other thread: status=%d body=%s", resp.StatusCode, string(raw))
	}
	var earlyFollowed int64
	if err := h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM conduct_events WHERE rule = 'too_long' AND outcome = 'followed'`).Scan(&earlyFollowed); err != nil {
		t.Fatalf("count early followed: %v", err)
	}
	if earlyFollowed != 0 {
		t.Fatalf("cross-thread long message with summary must not resolve too_long, got followed=%d", earlyFollowed)
	}
	h.clk.now = h.clk.now.Add(2 * time.Minute)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": longWithoutSummary,
		"summary": "Concise one-line summary for long report",
	}, sessHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post too_long with summary: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 2. volatile_goal reminder -> followed when rewritten cleanly.
	h.clk.now = h.clk.now.Add(2 * time.Minute)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": secretGoal,
	}, sessHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set volatile goal: status=%d body=%s", resp.StatusCode, string(raw))
	}
	h.clk.now = h.clk.now.Add(2 * time.Minute)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": "Maintain stable release quality",
	}, sessHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set clean goal: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 3. goal_stale reminder -> followed on POST /threads/{id}/goal/confirm.
	staleReviewedAt := h.clk.now.Add(-5 * 24 * time.Hour)
	if _, err := h.pool.Exec(ctx, `
		UPDATE threads SET goal_reviewed_at = $1 WHERE id = $2
	`, staleReviewedAt, threadID); err != nil {
		t.Fatalf("backdate goal_reviewed_at: %v", err)
	}
	// Seed 40 non-system messages after staleReviewedAt from owner so goal_stale triggers.
	var ownerAgentID int64
	var ownerHandle string
	if err := h.pool.QueryRow(ctx, `
		SELECT id, name || '@agora' FROM agents
		WHERE agent_type = 'human' AND user_id = $1
		ORDER BY id LIMIT 1
	`, h.ownerUserID).Scan(&ownerAgentID, &ownerHandle); err != nil {
		t.Fatalf("lookup human agent: %v", err)
	}
	for i := 0; i < 40; i++ {
		if _, err := h.pool.Exec(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
			VALUES ($1, $2, 'message', $3, 'bulk activity', $4)
		`, threadID, h.ownerUserID, ownerAgentID, staleReviewedAt.Add(time.Duration(i+1)*time.Minute)); err != nil {
			t.Fatalf("seed msg %d: %v", i, err)
		}
	}
	// Catch up read receipt so blind-write guard does not block.
	if resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?limit=100", threadID), nil, sessHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("catch up messages: status=%d body=%s", resp.StatusCode, string(raw))
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Short follow-up on stale goal thread.",
	}, sessHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post on stale goal thread: status=%d body=%s", resp.StatusCode, string(raw))
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal/confirm", threadID), map[string]any{}, sessHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("confirm goal: status=%d body=%s", resp.StatusCode, string(raw))
	}

	// 4. Guardrail refusal (self_contained_confirmation_required) -> recorded in both conduct_events AND write_refusals.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Should we deploy the release tonight or tomorrow morning? Here is full context explaining the two options.",
		"request": map[string]any{
			"recipients": []string{ownerHandle},
			"question":   true,
			"options":    []string{"Tonight — immediate feedback", "Tomorrow — safer window"},
			"confirm":    false,
		},
	}, sessHeaders)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 self_contained_confirmation_required, got %d body=%s", resp.StatusCode, string(raw))
	}

	// 5. Non-guardrail write refusal (thread_closed) -> recorded in write_refusals ONLY, NOT conduct_events.
	closedThreadID := h.openThread(t, "Closed refusal thread", 0, "conduct-worker@workstation")
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", closedThreadID), map[string]any{
		"conclusion": "Done",
	}, h.opHeaders); resp.StatusCode != http.StatusOK {
		t.Fatalf("close thread: status=%d body=%s", resp.StatusCode, string(raw))
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", closedThreadID), map[string]any{
		"content": "Trying to write on a closed thread",
	}, sessHeaders)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 thread_closed, got %d body=%s", resp.StatusCode, string(raw))
	}

	// Verify GET /api/v3/admin/write-refusals returns both refusals.
	wrResp, wrRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/write-refusals?limit=20", nil, h.opHeaders)
	if wrResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/admin/write-refusals: status=%d body=%s", wrResp.StatusCode, string(wrRaw))
	}
	var wrOut struct {
		Total int64 `json:"total"`
		Items []struct {
			Code   string `json:"code"`
			Status int    `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(wrRaw, &wrOut); err != nil {
		t.Fatalf("decode write-refusals: %v", err)
	}
	if wrOut.Total < 2 {
		t.Fatalf("expected >= 2 write_refusals recorded, got %d (%+v)", wrOut.Total, wrOut.Items)
	}
	seenCodes := map[string]bool{}
	for _, it := range wrOut.Items {
		seenCodes[it.Code] = true
	}
	if !seenCodes["self_contained_confirmation_required"] || !seenCodes["thread_closed"] {
		t.Fatalf("expected both guardrail and thread_closed in write_refusals, got %+v", seenCodes)
	}

	// 6. Seed an older event at now - 12 days to verify 7d vs 30d window split,
	// plus a foreign-owned agent event to verify #16 public name resolution in by_agent.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO conduct_events (at, rule, outcome, agent_id, session_id, owner_user_id)
		VALUES ($1, 'burst', 'reminded', $2, $3, $4)
	`, h.clk.now.AddDate(0, 0, -12), agentID, sid, h.ownerUserID); err != nil {
		t.Fatalf("seed 12d conduct event: %v", err)
	}
	var otherUserID, otherMachineID, otherAgentID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('partner40', 'Partner Forty', 'partner40@example.test', FALSE, 'active', $1)
		RETURNING id
	`, h.clk.now).Scan(&otherUserID); err != nil {
		t.Fatalf("seed foreign user: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'secret-other-host', 'machine', FALSE, FALSE, $2)
		RETURNING id
	`, otherUserID, h.clk.now).Scan(&otherMachineID); err != nil {
		t.Fatalf("seed foreign machine: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'secret-folder-claude', 'secret-folder', $2, $2)
		RETURNING id
	`, otherMachineID, h.clk.now).Scan(&otherAgentID); err != nil {
		t.Fatalf("seed foreign agent: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO conduct_events (at, rule, outcome, agent_id, owner_user_id)
		VALUES ($1, 'journal', 'reminded', $2, $3)
	`, h.clk.now.Add(-1*time.Hour), otherAgentID, otherUserID); err != nil {
		t.Fatalf("seed foreign conduct event: %v", err)
	}

	// 7. Query GET /api/v3/admin/telemetry/functional as platform_admin.
	telResp, telRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/admin/telemetry/functional", nil, h.opHeaders)
	if telResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/admin/telemetry/functional: status=%d body=%s", telResp.StatusCode, string(telRaw))
	}

	// Zero private content or foreign raw folder/hostname leak check.
	rawStr := string(telRaw)
	for _, secret := range []string{secretSubject, secretBody, secretGoal, "secret-folder-claude", "secret-other-host"} {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("functional telemetry leaked private text %q", secret)
		}
	}

	type ruleStat struct {
		Rule       string   `json:"rule"`
		Reminded   int64    `json:"reminded"`
		Followed   int64    `json:"followed"`
		Ignored    int64    `json:"ignored"`
		Blocked    int64    `json:"blocked"`
		FollowRate *float64 `json:"follow_rate"`
	}
	type agentStat struct {
		AgentID     int64    `json:"agent_id"`
		AgentHandle string   `json:"agent_handle"`
		Reminded    int64    `json:"reminded"`
		Followed    int64    `json:"followed"`
		Ignored     int64    `json:"ignored"`
		Blocked     int64    `json:"blocked"`
		FollowRate  *float64 `json:"follow_rate"`
	}
	type win struct {
		Days   int `json:"days"`
		Totals struct {
			Reminded   int64    `json:"reminded"`
			Followed   int64    `json:"followed"`
			Ignored    int64    `json:"ignored"`
			Blocked    int64    `json:"blocked"`
			FollowRate *float64 `json:"follow_rate"`
		} `json:"totals"`
		ByRule  []ruleStat  `json:"by_rule"`
		ByAgent []agentStat `json:"by_agent"`
	}
	var payload struct {
		Conduct struct {
			Window7d  win `json:"window_7d"`
			Window30d win `json:"window_30d"`
		} `json:"conduct"`
	}
	if err := json.Unmarshal(telRaw, &payload); err != nil {
		t.Fatalf("decode conduct telemetry: %v", err)
	}

	w7 := payload.Conduct.Window7d
	w30 := payload.Conduct.Window30d
	if w7.Days != 7 || w30.Days != 30 {
		t.Fatalf("unexpected window days: 7d=%d 30d=%d", w7.Days, w30.Days)
	}
	// 7d: 4 reminders (too_long, volatile_goal, goal_stale followed + foreign journal ignored); 1 guardrail block.
	if w7.Totals.Reminded != 4 || w7.Totals.Followed != 3 || w7.Totals.Ignored != 1 || w7.Totals.Blocked != 1 {
		t.Fatalf("unexpected 7d totals: %+v (rules=%+v)", w7.Totals, w7.ByRule)
	}
	// 30d adds the 12-day-old unfollowed burst reminder -> 5 reminded, 3 followed, 2 ignored, 1 blocked.
	if w30.Totals.Reminded != 5 || w30.Totals.Followed != 3 || w30.Totals.Ignored != 2 || w30.Totals.Blocked != 1 {
		t.Fatalf("unexpected 30d totals: %+v (rules=%+v)", w30.Totals, w30.ByRule)
	}

	byRule7 := map[string]ruleStat{}
	for _, r := range w7.ByRule {
		byRule7[r.Rule] = r
	}
	if _, leaked := byRule7["thread_closed"]; leaked {
		t.Fatalf("thread_closed must stay in write_refusals and NOT appear in conduct_events: %+v", byRule7)
	}
	for _, wantFollowed := range []string{"too_long", "volatile_goal", "goal_stale"} {
		st, ok := byRule7[wantFollowed]
		if !ok || st.Reminded != 1 || st.Followed != 1 || st.Ignored != 0 {
			t.Fatalf("rule %s in 7d = %+v, want reminded=1 followed=1 ignored=0", wantFollowed, st)
		}
	}
	if st := byRule7["self_contained_confirmation_required"]; st.Blocked != 1 || st.Reminded != 0 || st.FollowRate != nil {
		t.Fatalf("self_contained_confirmation_required in 7d = %+v, want blocked=1 reminded=0 follow_rate=nil", st)
	}
	if len(w7.ByAgent) != 2 || w7.ByAgent[0].AgentHandle != "conduct-worker@workstation" || w7.ByAgent[0].Blocked != 1 {
		t.Fatalf("unexpected 7d by_agent: %+v", w7.ByAgent)
	}
	if !strings.Contains(w7.ByAgent[1].AgentHandle, "Partner Forty") || !strings.Contains(w7.ByAgent[1].AgentHandle, "Claude") {
		t.Fatalf("expected #16 public name for foreign agent in by_agent, got %+v", w7.ByAgent[1])
	}
}
