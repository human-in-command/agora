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

const w3Secret = "s3cr3t-value-0001"

// --- 1. Human-to-agent secrets: delivery and after-ack erasure ---------------

func TestWave3Lot3A_SecretDeliveryAndAfterAckErasure(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "author")
	bSID, bCode, _ := h.declareSession(t, "recip-b")
	cSID, cCode, _ := h.declareSession(t, "recip-c")
	tid := h.openThread(t, "Secret thread", 0,
		"author@workstation#"+aCode, "recip-b@workstation#"+bCode, "recip-c@workstation#"+cCode)

	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", tid), map[string]any{
		"secret": w3Secret, "note": "ci token", "recipient_session_ids": []int64{bSID, cSID},
	}, h.sessionHeaders(aCode))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("entrust status=%d body=%s", resp.StatusCode, string(raw))
	}

	// The thread never carries the clear text.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", tid), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	if strings.Contains(string(raw), w3Secret) {
		t.Fatal("thread history must never contain the secret")
	}

	// A recipient receives the instruction, the note and the clear text.
	findSecret := func(sid int64) string {
		items, _ := h.deliver(t, sid, "0.0")
		for _, it := range items {
			t.Logf("item thread=%d kind=%s content=%q", it.ThreadID, it.MessageKind, it.Content)
			if strings.Contains(it.Content, "Secret intentionally shared by") {
				if it.Secret != nil {
					t.Fatal("sealed payload must not be exposed on delivery items")
				}
				return it.Content
			}
		}
		return ""
	}
	got := findSecret(bSID)
	if !strings.Contains(got, w3Secret) || !strings.Contains(got, "What it is for: ci token") ||
		!strings.Contains(got, "store it in the project's local secrets file") {
		t.Fatalf("recipient B content = %q", got)
	}
	// Re-delivery before the ack still carries it.
	if !strings.Contains(findSecret(bSID), w3Secret) {
		t.Fatal("unacknowledged secret must be delivered again")
	}

	var secretID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM secrets WHERE thread_id = $1`, tid).Scan(&secretID); err != nil {
		t.Fatalf("lookup secret: %v", err)
	}

	// B acknowledges: marked received, but C has not: plaintext stays.
	_, bCursor := h.deliver(t, bSID, "0.0")
	h.ack(t, bSID, bCursor)
	if n := h.count(t, `SELECT count(*) FROM secret_recipients WHERE secret_id = $1 AND received_at IS NOT NULL`, secretID); n != 1 {
		t.Fatalf("received recipients = %d, want 1", n)
	}
	if n := h.count(t, `SELECT count(*) FROM secret_plaintexts WHERE secret_id = $1`, secretID); n != 1 {
		t.Fatal("plaintext must remain until every recipient received it")
	}
	if n := h.count(t, `SELECT count(*) FROM secrets WHERE id = $1 AND erased_at IS NULL AND received_count = 1`, secretID); n != 1 {
		t.Fatal("secret must stay pending with received_count = 1")
	}

	// Re-acknowledging B must not double count.
	h.ack(t, bSID, bCursor)
	if n := h.count(t, `SELECT received_count FROM secrets WHERE id = $1`, secretID); n != 1 {
		t.Fatalf("received_count = %d after duplicate ack, want 1", n)
	}

	// C acknowledges: everything is erased with reason "delivered".
	if !strings.Contains(findSecret(cSID), w3Secret) {
		t.Fatal("recipient C must still receive the clear text")
	}
	_, cCursor := h.deliver(t, cSID, "0.0")
	h.ack(t, cSID, cCursor)
	if n := h.count(t, `SELECT count(*) FROM secret_plaintexts WHERE secret_id = $1`, secretID); n != 0 {
		t.Fatal("plaintext must be erased once every recipient received it")
	}
	if n := h.count(t, `SELECT count(*) FROM secrets WHERE id = $1 AND erased_at IS NOT NULL AND erased_reason = 'delivered' AND received_count = recipient_count`, secretID); n != 1 {
		t.Fatal("secret must be marked erased with reason delivered")
	}
	// The worker tick keeps that reason untouched.
	if _, err := h.worker.RunSecretsTick(ctx); err != nil {
		t.Fatalf("RunSecretsTick: %v", err)
	}
	if n := h.count(t, `SELECT count(*) FROM secrets WHERE id = $1 AND erased_reason = 'delivered'`, secretID); n != 1 {
		t.Fatal("RunSecretsTick must not rewrite the erase reason")
	}
}

func TestWave3Lot3A_SecretReadTooLateSaysErased(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "late-author")
	bSID, bCode, _ := h.declareSession(t, "late-b")
	tid := h.openThread(t, "Late secret", 0, "late-author@workstation#"+aCode, "late-b@workstation#"+bCode)
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", tid), map[string]any{
		"secret": w3Secret, "recipient_session_ids": []int64{bSID},
	}, h.sessionHeaders(aCode))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("entrust status=%d body=%s", resp.StatusCode, string(raw))
	}

	h.clk.Advance(25 * time.Hour)
	if n, err := h.worker.RunSecretsTick(ctx); err != nil || n != 1 {
		t.Fatalf("RunSecretsTick n=%d err=%v", n, err)
	}
	items, _ := h.deliver(t, bSID, "0.0")
	found := false
	for _, it := range items {
		if strings.Contains(it.Content, w3Secret) {
			t.Fatal("an erased secret must never be delivered")
		}
		if strings.Contains(it.Content, "secret erased from database") {
			found = true
		}
	}
	if !found {
		t.Fatalf("late reader must be told the secret was erased; items=%d", len(items))
	}
}

// --- 2. permission_wait lifecycle -------------------------------------------

func (h *w3Harness) forYouPermissions(t *testing.T) []map[string]any {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/for-you", nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var out struct {
		Permissions []map[string]any `json:"permissions"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Permissions
}

func (h *w3Harness) threadPermissions(t *testing.T, tid int64) []map[string]any {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/permissions", tid), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var out struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Items
}

func waitCards(list []map[string]any) []map[string]any {
	var out []map[string]any
	for _, c := range list {
		if c["type"] == "permission_wait" {
			out = append(out, c)
		}
	}
	return out
}

func TestWave3Lot3A_PermissionWaitLifecycle(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()

	sid, code, _ := h.declareSession(t, "blocked")
	tid := h.openThread(t, "Blocked thread", 0, "blocked@workstation#"+code)
	cardCount := func() int {
		return h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1`, sid)
	}
	openCount := func() int {
		return h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1 AND state = 'requested'`, sid)
	}

	// Below the threshold: no card.
	recent := now.Add(-time.Minute)
	h.putActivity(t, sid, map[string]any{"state": "waiting", "detail": "permission prompt", "since": ts(recent)})
	if cardCount() != 0 {
		t.Fatal("a short wait must not create a card")
	}

	// Past the threshold, with a permission block: one card, English `tool` alias.
	since := now.Add(-11 * time.Minute)
	act := map[string]any{
		"state": "waiting", "detail": "permission prompt", "since": ts(since),
		"permission": map[string]any{"tool": "Bash", "description": "rm -rf /tmp/x"},
	}
	h.putActivity(t, sid, act)
	if cardCount() != 1 || openCount() != 1 {
		t.Fatalf("expected one open card, total=%d open=%d", cardCount(), openCount())
	}
	h.putActivity(t, sid, act)
	if cardCount() != 1 {
		t.Fatal("one card per blockage: a second report must not create another")
	}
	var actionID int64
	var tool, desc string
	if err := h.pool.QueryRow(ctx, `SELECT id, parameters->>'tool', parameters->>'description' FROM actions WHERE type = 'permission_wait' AND target_session_id = $1`, sid).Scan(&actionID, &tool, &desc); err != nil {
		t.Fatalf("read card: %v", err)
	}
	if tool != "Bash" || desc != "rm -rf /tmp/x" {
		t.Fatalf("card tool=%q description=%q", tool, desc)
	}

	// The card is never claimed by the connector nor expired as an orphan action.
	if res, err := h.orch.WaitConnectorDelivery(ctx, h.machineActor(), waitInput(0)); err != nil || len(res.Actions) != 0 {
		t.Fatalf("connector must not receive permission cards: actions=%v err=%v", res.Actions, err)
	}
	h.clk.Advance(48 * time.Hour)
	if _, err := h.worker.RunSweeperTick(ctx); err != nil {
		t.Fatalf("sweeper: %v", err)
	}
	if openCount() != 1 {
		t.Fatal("the orphan-action sweeper must leave permission cards alone")
	}
	h.clk.Advance(-48 * time.Hour)

	// For You and the thread show the alert.
	if cards := waitCards(h.forYouPermissions(t)); len(cards) != 1 || cards[0]["description"] != "rm -rf /tmp/x" {
		t.Fatalf("For You cards = %v", cards)
	}
	if items := waitCards(h.threadPermissions(t, tid)); len(items) != 1 || items[0]["source"] != "action" || items[0]["seen"] != false {
		t.Fatalf("thread permissions = %v", items)
	}

	// "Seen": leaves For You, stays open and visible in the thread.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", actionID), map[string]any{"state": "cancelled"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	if openCount() != 1 {
		t.Fatal("a seen card stays open until the blockage ends")
	}
	if cards := waitCards(h.forYouPermissions(t)); len(cards) != 0 {
		t.Fatalf("seen card must leave For You: %v", cards)
	}
	if items := waitCards(h.threadPermissions(t, tid)); len(items) != 1 || items[0]["seen"] != true || items[0]["description"] != "rm -rf /tmp/x" {
		t.Fatalf("seen card must stay in the thread with its command: %v", items)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/actions/%d/close", actionID), map[string]any{"state": "cancelled"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	// It does not come back for the same blockage, even after being seen.
	h.putActivity(t, sid, act)
	if cardCount() != 1 {
		t.Fatal("a seen card must not be recreated for the same blockage")
	}

	// An unknown state neither closes nor creates anything.
	h.putActivity(t, sid, map[string]any{"state": "unknown", "since": ts(now)})
	if openCount() != 1 {
		t.Fatal("unknown must not close the card")
	}

	// Leaving the block closes the card and erases the command.
	h.clk.Advance(time.Minute)
	h.putActivity(t, sid, map[string]any{"state": "working", "since": ts(h.clk.Now())})
	if openCount() != 0 {
		t.Fatal("a known non-waiting state must close the card")
	}
	if n := h.count(t, `SELECT count(*) FROM actions WHERE id = $1 AND state = 'done' AND NOT (parameters ? 'description')`, actionID); n != 1 {
		t.Fatal("closed card must be done with its description erased")
	}
	if items := waitCards(h.threadPermissions(t, tid)); len(items) != 0 {
		t.Fatalf("closed card must leave the thread: %v", items)
	}

	// A new blockage gets a new card; legacy `outil` key is accepted.
	since2 := h.clk.Now().Add(-13 * time.Minute)
	h.putActivity(t, sid, map[string]any{
		"state": "waiting", "detail": "permission prompt", "since": ts(since2),
		"permission": map[string]any{"outil": "Edit", "description": "touch f"},
	})
	if cardCount() != 2 || openCount() != 1 {
		t.Fatalf("new blockage must get a new card: total=%d open=%d", cardCount(), openCount())
	}
	if n := h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND state = 'requested' AND parameters->>'tool' = 'Edit'`); n != 1 {
		t.Fatal("legacy outil key must be read as the tool")
	}

	// The sweeper closes the card of an ended session.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sid, h.clk.Now()); err != nil {
		t.Fatalf("end session: %v", err)
	}
	if _, err := h.worker.RunSweeperTick(ctx); err != nil {
		t.Fatalf("sweeper: %v", err)
	}
	if openCount() != 0 {
		t.Fatal("the sweeper must close the cards of ended sessions")
	}
	if n := h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1 AND state = 'cancelled' AND NOT (parameters ? 'description')`, sid); n != 1 {
		t.Fatal("swept card must be cancelled with its description erased")
	}
}

func TestWave3Lot3A_PermissionWaitThresholdDisabledAndLateDescription(t *testing.T) {
	h := setupW3Harness(t)
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "late-desc")
	_ = h.openThread(t, "Late description", 0, "late-desc@workstation#"+code)

	since := now.Add(-20 * time.Minute)
	// Card created from the activity alone (no command known yet).
	h.putActivity(t, sid, map[string]any{"state": "waiting", "detail": "permission prompt", "since": ts(since)})
	if n := h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1 AND NOT (parameters ? 'description')`, sid); n != 1 {
		t.Fatalf("expected a card without description, got %d", n)
	}
	// The connector then reads the command: the card completes in place.
	h.putActivity(t, sid, map[string]any{
		"state": "waiting", "detail": "permission prompt", "since": ts(since),
		"permission": map[string]any{"tool": "Bash", "description": "make deploy"},
	})
	if n := h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1 AND parameters->>'description' = 'make deploy' AND parameters->>'tool' = 'Bash'`, sid); n != 1 {
		t.Fatal("the card must take the command read after the fact")
	}
	if n := h.count(t, `SELECT count(*) FROM actions WHERE type = 'permission_wait' AND target_session_id = $1`, sid); n != 1 {
		t.Fatal("completing a card must not create another")
	}
}

func TestWave3Lot3A_ThreadPermissionsPriorityAndActivityFallback(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "prio")
	tid := h.openThread(t, "Priority thread", 0, "prio@workstation#"+code)

	// Raw activity alone (below the card threshold): visible without a command.
	h.putActivity(t, sid, map[string]any{"state": "waiting", "detail": "permission prompt", "since": ts(now.Add(-time.Minute))})
	items := waitCards(h.threadPermissions(t, tid))
	if len(items) != 1 || items[0]["source"] != "activity" || items[0]["description"] != nil {
		t.Fatalf("activity fallback = %v", items)
	}

	// Wait card beats raw activity.
	h.putActivity(t, sid, map[string]any{
		"state": "waiting", "detail": "permission prompt", "since": ts(now.Add(-15 * time.Minute)),
		"permission": map[string]any{"tool": "Bash", "description": "ls"},
	})
	items = waitCards(h.threadPermissions(t, tid))
	if len(items) != 1 || items[0]["source"] != "action" {
		t.Fatalf("wait card must beat activity: %v", items)
	}

	// An open permission request beats the wait card.
	resp, raw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/permissions", map[string]any{
		"session_id": sid, "request_id": "req-prio-0001", "type": "tool", "tool": "Bash",
		"input": "ls", "input_sha256": "abc", "options": []string{"allow", "deny"},
		"since": ts(now.Add(-time.Minute)), "expires_on": ts(now.Add(time.Hour)),
	}, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	all := h.threadPermissions(t, tid)
	if len(all) != 1 || all[0]["type"] != "permission_request" {
		t.Fatalf("request must beat wait card and activity: %v", all)
	}
	// And For You does not duplicate the session with a wait card.
	for _, c := range h.forYouPermissions(t) {
		if c["type"] == "permission_wait" {
			t.Fatalf("For You must not duplicate a session already shown as a request: %v", c)
		}
	}
	_ = ctx
}

// --- 3. permission_request lifecycle ----------------------------------------

func (h *w3Harness) putRequest(t *testing.T, sid int64, id string, since, expires time.Time) {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/permissions", map[string]any{
		"session_id": sid, "request_id": id, "type": "tool", "tool": "Bash",
		"input": "make", "input_sha256": "sha-" + id, "options": []string{"allow", "deny"},
		"since": ts(since), "expires_on": ts(expires),
	}, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
}

func (h *w3Harness) requestState(t *testing.T, id string) (state string, reason *string) {
	t.Helper()
	if err := h.pool.QueryRow(context.Background(), `SELECT state, reason FROM permission_requests WHERE request_id = $1`, id).Scan(&state, &reason); err != nil {
		t.Fatalf("request %s: %v", id, err)
	}
	return state, reason
}

func TestWave3Lot3A_PermissionRequestAnsweredElsewhereOnActivity(t *testing.T) {
	h := setupW3Harness(t)
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "req-owner")
	_ = h.openThread(t, "Request thread", 0, "req-owner@workstation#"+code)

	reqSince := now.Add(-time.Minute)
	h.putRequest(t, sid, "req-act-0001", reqSince, now.Add(time.Hour))

	// Waiting, unknown, and older states close nothing.
	h.putActivity(t, sid, map[string]any{"state": "waiting", "detail": "permission prompt", "since": ts(now)})
	h.putActivity(t, sid, map[string]any{"state": "unknown", "since": ts(now)})
	h.putActivity(t, sid, map[string]any{"state": "working", "since": ts(reqSince.Add(-time.Minute))})
	if st, _ := h.requestState(t, "req-act-0001"); st != "open" {
		t.Fatalf("state = %s, want open", st)
	}

	// A known non-waiting state that started after the request closes it.
	h.putActivity(t, sid, map[string]any{"state": "working", "since": ts(now)})
	st, reason := h.requestState(t, "req-act-0001")
	if st != "answered_elsewhere" || reason == nil || *reason != "answered_elsewhere" {
		t.Fatalf("state=%s reason=%v, want answered_elsewhere", st, reason)
	}
	if n := h.count(t, `SELECT count(*) FROM audit_log WHERE action = 'permission.closed' AND details->>'by' = 'activity'`); n != 1 {
		t.Fatalf("closing by activity must be audited, got %d", n)
	}
}

func TestWave3Lot3A_DeletePermissionReasonsAndNotFound(t *testing.T) {
	h := setupW3Harness(t)
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "del-owner")
	_ = h.openThread(t, "Delete thread", 0, "del-owner@workstation#"+code)
	h.putRequest(t, sid, "req-del-0001", now, now.Add(time.Hour))

	resp, raw := rtJSON(t, h.srv, http.MethodDelete, "/api/v3/connector/permissions/req-del-0001?reason=bogus", nil, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	if st, _ := h.requestState(t, "req-del-0001"); st != "open" {
		t.Fatal("an invalid reason must not close the request")
	}
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/connector/permissions/req-unknown-9999?reason=withdrawn", nil, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusNotFound)

	for reason, want := range map[string]string{"withdrawn": "cancelled", "expired": "expired", "answered_elsewhere": "answered_elsewhere"} {
		id := "req-del-" + reason
		h.putRequest(t, sid, id, now, now.Add(time.Hour))
		resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/connector/permissions/"+id+"?reason="+reason, nil, h.machHeaders)
		mustStatus(t, resp, raw, http.StatusNoContent)
		if st, _ := h.requestState(t, id); st != want {
			t.Errorf("reason %s: state=%s want %s", reason, st, want)
		}
	}
	// Deleting an already closed request stays a no-op.
	resp, raw = rtJSON(t, h.srv, http.MethodDelete, "/api/v3/connector/permissions/req-del-expired?reason=withdrawn", nil, h.machHeaders)
	mustStatus(t, resp, raw, http.StatusNoContent)
	if st, _ := h.requestState(t, "req-del-expired"); st != "expired" {
		t.Fatalf("closed request changed to %s", st)
	}
}

func TestWave3Lot3A_WaitPermissionAnswerDueEndedAndDelivered(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "wait-owner")
	_ = h.openThread(t, "Wait thread", 0, "wait-owner@workstation#"+code)
	actor := h.machineActor()

	// A request past its deadline closes as expired when the connector waits.
	h.putRequest(t, sid, "req-wait-due1", now.Add(-time.Hour), now.Add(-time.Minute))
	pr, err := h.orch.WaitPermissionAnswer(ctx, actor, "req-wait-due1", 0)
	if err != nil || pr.State != "expired" {
		t.Fatalf("due request: state=%s err=%v", pr.State, err)
	}

	// An open request whose session ended closes as cancelled.
	h.putRequest(t, sid, "req-wait-end1", now, now.Add(time.Hour))
	other, otherCode, _ := h.declareSession(t, "wait-ender")
	_ = otherCode
	h.putRequest(t, other, "req-wait-end2", now, now.Add(time.Hour))
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, other, now); err != nil {
		t.Fatal(err)
	}
	pr, err = h.orch.WaitPermissionAnswer(ctx, actor, "req-wait-end2", 0)
	if err != nil || pr.State != "cancelled" {
		t.Fatalf("ended session: state=%s err=%v", pr.State, err)
	}

	// A human decision is marked delivered the first time it reaches the connector.
	var rowID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM permission_requests WHERE request_id = 'req-wait-end1'`).Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/permissions/%d/answer", rowID),
		map[string]any{"decision": "deny", "input_sha256": "sha-req-wait-end1"}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	if n := h.count(t, `SELECT count(*) FROM permission_requests WHERE request_id = 'req-wait-end1' AND delivered_at IS NULL`); n != 1 {
		t.Fatal("a decision is not delivered before the connector reads it")
	}
	pr, err = h.orch.WaitPermissionAnswer(ctx, actor, "req-wait-end1", 0)
	if err != nil || pr.State != "denied" {
		t.Fatalf("decided request: state=%s err=%v", pr.State, err)
	}
	if n := h.count(t, `SELECT count(*) FROM permission_requests WHERE request_id = 'req-wait-end1' AND delivered_at IS NOT NULL`); n != 1 {
		t.Fatal("delivering a decision must set delivered_at")
	}
	var first time.Time
	_ = h.pool.QueryRow(ctx, `SELECT delivered_at FROM permission_requests WHERE request_id = 'req-wait-end1'`).Scan(&first)
	h.clk.Advance(time.Minute)
	if _, err := h.orch.WaitPermissionAnswer(ctx, actor, "req-wait-end1", 0); err != nil {
		t.Fatal(err)
	}
	var second time.Time
	_ = h.pool.QueryRow(ctx, `SELECT delivered_at FROM permission_requests WHERE request_id = 'req-wait-end1'`).Scan(&second)
	if !first.Equal(second) {
		t.Fatal("delivered_at must be recorded the first time only")
	}
}

func TestWave3Lot3A_SweeperClosesExpiredAndEndedRequests(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now()
	sid, code, _ := h.declareSession(t, "sweep-a")
	sid2, code2, _ := h.declareSession(t, "sweep-b")
	_ = h.openThread(t, "Sweep thread", 0, "sweep-a@workstation#"+code, "sweep-b@workstation#"+code2)

	h.putRequest(t, sid, "req-swp-exp01", now, now.Add(10*time.Minute))
	h.putRequest(t, sid2, "req-swp-end01", now, now.Add(10*time.Hour))
	h.putRequest(t, sid, "req-swp-live1", now, now.Add(10*time.Hour))

	h.clk.Advance(30 * time.Minute)
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sid2, h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.worker.RunSweeperTick(ctx); err != nil {
		t.Fatalf("sweeper: %v", err)
	}
	if st, _ := h.requestState(t, "req-swp-exp01"); st != "expired" {
		t.Errorf("expired request state = %s", st)
	}
	if st, reason := h.requestState(t, "req-swp-end01"); st != "cancelled" || reason == nil || *reason != "session_ended" {
		t.Errorf("ended-session request state=%s reason=%v", st, reason)
	}
	if st, _ := h.requestState(t, "req-swp-live1"); st != "open" {
		t.Errorf("live request state = %s", st)
	}
	if n := h.count(t, `SELECT count(*) FROM permission_requests WHERE state <> 'open' AND input IS NOT NULL`); n != 0 {
		t.Error("swept requests must have their input erased")
	}
}

// --- 4. Team announcements ---------------------------------------------------

type w3Team struct {
	teamID                 int64
	annSID, annAgent       int64
	annCode                string
	listenSID, listenAgent int64
	listenCode             string
}

func setupAnnouncementTeam(t *testing.T, h *w3Harness) w3Team {
	t.Helper()
	var tm w3Team
	tm.teamID = h.teamID(t)
	tm.annSID, tm.annCode, tm.annAgent = h.declareSession(t, "announcer")
	tm.listenSID, tm.listenCode, tm.listenAgent = h.declareSession(t, "listener")
	h.grantAvailability(t, tm.annAgent, tm.teamID, "both", tm.annSID)
	h.grantAvailability(t, tm.listenAgent, tm.teamID, "listen", tm.listenSID)
	return tm
}

func (h *w3Harness) postAnnouncement(t *testing.T, tid int64, code, text string) (*http.Response, []byte) {
	t.Helper()
	return rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": text,
		"request": map[string]any{"announcement": true},
	}, h.sessionHeaders(code))
}

func TestWave3Lot3A_AnnouncementEmissionGuards(t *testing.T) {
	h := setupW3Harness(t)
	tm := setupAnnouncementTeam(t, h)

	// A second liaison in listen-only direction.
	roSID, roCode, roAgent := h.declareSession(t, "readonly")
	h.grantAvailability(t, roAgent, tm.teamID, "listen", roSID)

	tid := h.openThread(t, "Team thread", tm.teamID, "announcer@workstation#"+tm.annCode,
		"readonly@workstation#"+roCode)

	resp, raw := h.postAnnouncement(t, tid, tm.annCode, "Who knows the build?")
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("open liaison must post: status=%d body=%s", resp.StatusCode, string(raw))
	}
	if n := h.count(t, `SELECT count(*) FROM announcements WHERE team_id = $1`, tm.teamID); n != 1 {
		t.Fatalf("announcements = %d", n)
	}

	resp, raw = h.postAnnouncement(t, tid, roCode, "listen-only attempt")
	mustStatus(t, resp, raw, http.StatusForbidden)
	if c := errCode(raw); c != "annonce_ecoute_seule" {
		t.Fatalf("code = %q, want annonce_ecoute_seule; body=%s", c, string(raw))
	}

	// A thread hidden from the team refuses announcements (team_visibility).
	if _, err := h.pool.Exec(context.Background(), `UPDATE threads SET team_visibility = 'participants' WHERE id = $1`, tid); err != nil {
		t.Fatal(err)
	}
	resp, raw = h.postAnnouncement(t, tid, tm.annCode, "hidden thread")
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	if c := errCode(raw); c != "annonce_fil_cache" {
		t.Fatalf("code = %q, want annonce_fil_cache; body=%s", c, string(raw))
	}
	if n := h.count(t, `SELECT count(*) FROM announcements WHERE team_id = $1`, tm.teamID); n != 1 {
		t.Fatalf("refused announcements must not be stored, got %d", n)
	}
}

func TestWave3Lot3A_AnnouncementDeliveredToOffThreadListeners(t *testing.T) {
	h := setupW3Harness(t)
	tm := setupAnnouncementTeam(t, h)
	// Not-participating listener, a listener in open-only direction, and a
	// listener whose availability is revoked.
	openOnlySID, _, openOnlyAgent := h.declareSession(t, "open-only")
	h.grantAvailability(t, openOnlyAgent, tm.teamID, "open", openOnlySID)
	revSID, _, revAgent := h.declareSession(t, "revoked")
	h.grantAvailability(t, revAgent, tm.teamID, "listen", revSID)

	tid := h.openThread(t, "Announce thread", tm.teamID, "announcer@workstation#"+tm.annCode)
	// Sessions declared after the first announcement must not receive it:
	// post now, then declare nothing more.
	resp, raw := h.postAnnouncement(t, tid, tm.annCode, "Who knows the deploy script?")
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("post announcement: status=%d body=%s", resp.StatusCode, string(raw))
	}

	hasAnnouncement := func(sid int64) bool {
		items, _ := h.deliver(t, sid, "0.0")
		for _, it := range items {
			if strings.Contains(it.Content, "Who knows the deploy script?") {
				return true
			}
		}
		return false
	}
	if !hasAnnouncement(tm.listenSID) {
		t.Fatal("an off-thread listening liaison must receive the announcement")
	}
	if hasAnnouncement(openOnlySID) {
		t.Fatal("an open-only liaison must not receive announcements")
	}
	if hasAnnouncement(tm.annSID) {
		t.Fatal("the announcer must not receive its own announcement")
	}
	// Listening is re-checked on every delivery.
	if _, err := h.pool.Exec(context.Background(), `UPDATE availabilities SET revoked_at = now(), revoked_by = $2 WHERE liaison_session_id = $1`, revSID, h.ownerUserID); err != nil {
		t.Fatal(err)
	}
	if hasAnnouncement(revSID) {
		t.Fatal("a revoked availability must stop deliveries")
	}
	// A withdrawn announcement is no longer delivered.
	if _, err := h.pool.Exec(context.Background(), `UPDATE messages SET withdrawn_at = now() WHERE content = 'Who knows the deploy script?'`); err != nil {
		t.Fatal(err)
	}
	if hasAnnouncement(tm.listenSID) {
		t.Fatal("a withdrawn announcement must not be delivered")
	}
}

func TestWave3Lot3A_TakeAnnouncementOpensHiddenLiaisonThread(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	tm := setupAnnouncementTeam(t, h)
	tid := h.openThread(t, "Take thread", tm.teamID, "announcer@workstation#"+tm.annCode)
	resp, raw := h.postAnnouncement(t, tid, tm.annCode, "Who owns the CI?\nsecond line")
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("post: status=%d body=%s", resp.StatusCode, string(raw))
	}
	var msgID int64
	if err := h.pool.QueryRow(ctx, `SELECT message_id FROM announcements WHERE team_id = $1`, tm.teamID).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	takePath := fmt.Sprintf("/api/v3/requests/%d/take", msgID)

	// The announcer cannot take its own announcement.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, takePath, nil, h.sessionHeaders(tm.annCode))
	mustStatus(t, resp, raw, http.StatusConflict)
	if c := errCode(raw); c != "own_announcement" {
		t.Fatalf("code = %q, want own_announcement; body=%s", c, string(raw))
	}
	if n := h.count(t, `SELECT count(*) FROM announcement_takes WHERE message_id = $1`, msgID); n != 0 {
		t.Fatal("a refused take must not be recorded")
	}

	// The listener takes it: take + hidden 1-1 thread, in one transaction.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, takePath, nil, h.sessionHeaders(tm.listenCode))
	mustStatus(t, resp, raw, http.StatusOK)
	var out struct {
		LiaisonThreadID int64 `json:"liaison_thread_id"`
	}
	_ = json.Unmarshal(raw, &out)
	if out.LiaisonThreadID == 0 {
		t.Fatalf("response must carry liaison_thread_id: %s", string(raw))
	}
	var (
		vis, scope, subject string
		refersTo, teamID    int64
		createdBy           int64
		takeLiaison         int64
	)
	if err := h.pool.QueryRow(ctx, `SELECT team_visibility, scope, subject, refers_to, team_id, created_by FROM threads WHERE id = $1`, out.LiaisonThreadID).
		Scan(&vis, &scope, &subject, &refersTo, &teamID, &createdBy); err != nil {
		t.Fatalf("liaison thread: %v", err)
	}
	if vis != "participants" || scope != "team" || refersTo != tid || teamID != tm.teamID || createdBy != tm.listenAgent {
		t.Fatalf("liaison thread vis=%s scope=%s refers_to=%d team=%d created_by=%d", vis, scope, refersTo, teamID, createdBy)
	}
	if subject != "Announcement "+fmt.Sprint(msgID)+": Who owns the CI?" {
		t.Fatalf("subject = %q", subject)
	}
	if err := h.pool.QueryRow(ctx, `SELECT liaison_thread_id FROM announcement_takes WHERE message_id = $1 AND released_at IS NULL`, msgID).Scan(&takeLiaison); err != nil || takeLiaison != out.LiaisonThreadID {
		t.Fatalf("take liaison_thread_id = %d err=%v, want %d", takeLiaison, err, out.LiaisonThreadID)
	}
	if n := h.count(t, `SELECT count(*) FROM thread_participants WHERE thread_id = $1 AND agent_id IN ($2, $3)`, out.LiaisonThreadID, tm.annAgent, tm.listenAgent); n != 2 {
		t.Fatalf("liaison thread participants = %d, want 2", n)
	}
	// The announcer is notified (delivered the opening message of the 1-1 thread).
	items, _ := h.deliver(t, tm.annSID, "0.0")
	notified := false
	for _, it := range items {
		if it.ThreadID == out.LiaisonThreadID {
			notified = true
		}
	}
	if !notified {
		t.Fatal("the announcer must be notified of the take through the 1-1 thread")
	}

	// A second take is refused and creates no thread.
	other, otherCode, otherAgent := h.declareSession(t, "second")
	h.grantAvailability(t, otherAgent, tm.teamID, "listen", other)
	threadsBefore := h.count(t, `SELECT count(*) FROM threads`)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, takePath, nil, h.sessionHeaders(otherCode))
	mustStatus(t, resp, raw, http.StatusConflict)
	if h.count(t, `SELECT count(*) FROM threads`) != threadsBefore {
		t.Fatal("a refused take must not leave a thread behind")
	}
}

func TestWave3Lot3A_TakeAnnouncementRefusals(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	tm := setupAnnouncementTeam(t, h)

	mk := func(subject, text string) (tid, msgID int64) {
		tid = h.openThread(t, subject, tm.teamID, "announcer@workstation#"+tm.annCode)
		resp, raw := h.postAnnouncement(t, tid, tm.annCode, text)
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("post: status=%d body=%s", resp.StatusCode, string(raw))
		}
		if err := h.pool.QueryRow(ctx, `
			SELECT a.message_id FROM announcements a JOIN messages m ON m.id = a.message_id
			WHERE m.thread_id = $1`, tid).Scan(&msgID); err != nil {
			t.Fatal(err)
		}
		return tid, msgID
	}
	take := func(msgID int64) (*http.Response, []byte) {
		return rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/take", msgID), nil, h.sessionHeaders(tm.listenCode))
	}
	assertRefused := func(name string, msgID int64, code string) {
		t.Helper()
		resp, raw := take(msgID)
		mustStatus(t, resp, raw, http.StatusConflict)
		if c := errCode(raw); c != code {
			t.Fatalf("%s: code = %q, want %q; body=%s", name, c, code, string(raw))
		}
		if n := h.count(t, `SELECT count(*) FROM announcement_takes WHERE message_id = $1`, msgID); n != 0 {
			t.Fatalf("%s: a refused take must not be recorded", name)
		}
	}

	_, deleted := mk("Deleted thread", "deleted announcement")
	if _, err := h.pool.Exec(ctx, `UPDATE messages SET deleted_at = now(), deleted_by = 'owner', deleted_reason = 'test' WHERE id = $1`, deleted); err != nil {
		t.Skipf("cannot mark message deleted in this schema: %v", err)
	}
	assertRefused("deleted", deleted, "request_deleted")

	_, withdrawn := mk("Withdrawn thread", "withdrawn announcement")
	if _, err := h.pool.Exec(ctx, `UPDATE messages SET withdrawn_at = now(), withdrawn_reason = 'test', withdrawn_by = $2 WHERE id = $1`, withdrawn, tm.annAgent); err != nil {
		t.Fatal(err)
	}
	assertRefused("withdrawn", withdrawn, "request_withdrawn")

	closedTID, closedMsg := mk("Closed thread", "closed announcement")
	if _, err := h.pool.Exec(ctx, `UPDATE threads SET state = 'closed', closed_at = now(), closed_by = $2, closed_reason = 'operator' WHERE id = $1`, closedTID, tm.annAgent); err != nil {
		t.Fatal(err)
	}
	assertRefused("closed thread", closedMsg, "thread_closed")
}
