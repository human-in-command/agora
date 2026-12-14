package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// --- Block 1: Blind-write guard & read receipts ------------------------------

func TestWave3Lot3B_BlindWriteGuardAndReceipts(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "bw-author")
	bSID, bCode, bAgent := h.declareSession(t, "bw-poll")
	cSID, cCode, _ := h.declareSession(t, "bw-push")

	// Set B to polling mode and C to push mode with an active deliverer.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET wake_mode = 'poll' WHERE id = $1`, bSID); err != nil {
		t.Fatalf("set poll mode: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		UPDATE sessions SET wake_mode = 'push', deliverer = 'connector', deliverer_at = $2
		WHERE id = $1
	`, cSID, h.clk.Now()); err != nil {
		t.Fatalf("set push mode: %v", err)
	}

	tid := h.openThread(t, "Blind write thread", 0,
		"bw-author@workstation#"+aCode,
		"bw-poll@workstation#"+bCode,
		"bw-push@workstation#"+cCode,
	)

	// Session A posts a request addressed to B.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Please check the deployment status.",
		"request": map[string]any{
			"recipients": []string{"bw-poll@workstation#" + bCode},
		},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var postA struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &postA); err != nil {
		t.Fatalf("decode postA: %v", err)
	}
	reqMsgID := postA.Message.ID

	// 1. Polling session B tries to write without reading: 409 not_received.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Blind reply from B",
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "not_received" {
		t.Fatalf("blind write error code = %q, want not_received; body=%s", code, string(raw))
	}

	// 2. Operator is exempt from the blind-write guard.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Operator note",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusCreated)

	// 3. Push session C with active deliverer is allowed to write, receives
	// pending_delivery, and does NOT advance thread_receipts past missed messages.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Push session note",
	}, h.sessionHeaders(cCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var postC struct {
		PendingDelivery     []string `json:"pending_delivery"`
		PendingDeliveryNote string   `json:"pending_delivery_note"`
	}
	if err := json.Unmarshal(raw, &postC); err != nil {
		t.Fatalf("decode postC: %v", err)
	}
	if len(postC.PendingDelivery) == 0 || postC.PendingDeliveryNote == "" {
		t.Fatalf("expected pending_delivery for push session, got %+v", postC)
	}
	if n := h.count(t, `SELECT count(*) FROM thread_receipts WHERE session_id = $1 AND thread_id = $2`, cSID, tid); n != 0 {
		t.Fatalf("PostMessage must not advance thread_receipts for push session (rows=%d)", n)
	}

	// 4. ListMessages for push session C must NOT advance thread_receipts.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", tid), nil, h.sessionHeaders(cCode))
	mustStatus(t, resp, raw, http.StatusOK)
	if n := h.count(t, `SELECT count(*) FROM thread_receipts WHERE session_id = $1 AND thread_id = $2`, cSID, tid); n != 0 {
		t.Fatalf("ListMessages must not advance thread_receipts for push-delivered session (rows=%d)", n)
	}

	// 5. ListMessages for polling session B advances thread_receipts AND sets request_statuses.received_at.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", tid), nil, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusOK)
	if n := h.count(t, `SELECT count(*) FROM thread_receipts WHERE session_id = $1 AND thread_id = $2 AND received_upto >= $3`, bSID, tid, reqMsgID); n != 1 {
		t.Fatalf("ListMessages must advance thread_receipts for polling session")
	}
	if n := h.count(t, `SELECT count(*) FROM request_statuses WHERE message_id = $1 AND agent_id = $2 AND received_at IS NOT NULL`, reqMsgID, bAgent); n != 1 {
		t.Fatalf("ListMessages must set request_statuses.received_at for polling recipient")
	}

	// 6. Now polling session B can post cleanly.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Caught-up reply from B",
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusCreated)
}

// --- Block 2: Requests, UI questions & Decisions -----------------------------

func TestWave3Lot3B_GetRequestOptionsAndReadsFrom(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "req-author")
	_, bCode, bAgent := h.declareSession(t, "req-late")
	bSID := int64(0)
	if err := h.pool.QueryRow(ctx, `SELECT id FROM sessions WHERE code = $1`, bCode).Scan(&bSID); err != nil {
		t.Fatalf("lookup session B: %v", err)
	}

	tid := h.openThread(t, "Request options thread", 0, "req-author@workstation#"+aCode)

	// Ensure human agent is in the thread and post a structured question.
	var humanHandle string
	if err := h.pool.QueryRow(ctx, `SELECT name || '@agora' FROM agents WHERE agent_type = 'human' AND user_id = $1 LIMIT 1`, h.ownerUserID).Scan(&humanHandle); err != nil {
		// Trigger human creation via UI message first or direct insert.
		var humanID int64
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, user_id)
			VALUES ('owner', $1, 'human', $2)
			RETURNING id
		`, h.machineID, h.ownerUserID).Scan(&humanID); err != nil {
			t.Fatalf("create human agent: %v", err)
		}
		humanHandle = "owner@agora"
	}

	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Choose the rollout strategy for the upcoming deployment window across all nodes.",
		"request": map[string]any{
			"recipients":  []string{humanHandle},
			"question":    true,
			"confirm":     true,
			"options":     []string{"Canary rollout", "Full rollout"},
			"recommended": 0,
		},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var postOut struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &postOut); err != nil {
		t.Fatalf("decode question: %v", err)
	}
	reqID := postOut.Message.ID

	// Human answers option [0].
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/answer", map[string]any{
		"request_id": reqID,
		"options":    []int{0},
		"body":       "Proceed with canary",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)

	// GET /api/v3/requests/{id} must decode answer.options as []int.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/requests/%d", reqID), nil, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusOK)
	var reqView struct {
		Answer *struct {
			Options []int  `json:"options"`
			Body    string `json:"body"`
		} `json:"answer"`
	}
	if err := json.Unmarshal(raw, &reqView); err != nil {
		t.Fatalf("decode request view: %v; body=%s", err, string(raw))
	}
	if reqView.Answer == nil || len(reqView.Answer.Options) != 1 || reqView.Answer.Options[0] != 0 {
		t.Fatalf("answer.options = %+v, want [0]; body=%s", reqView.Answer, string(raw))
	}

	// Add session B without history (reads_from = reqID + 1): GET request must return 404.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
		VALUES ($1, $2, $3, 'member', now(), $4)
	`, tid, bAgent, bSID, reqID+1); err != nil {
		t.Fatalf("add late participant: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/requests/%d", reqID), nil, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusNotFound)
}

func TestWave3Lot3B_UIQuestionAnswerAndCloseGuards(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "q-author")
	_, bCode, bAgent := h.declareSession(t, "q-agent")
	tid := h.openThread(t, "UI Question guards", 0, "q-author@workstation#"+aCode, "q-agent@workstation#"+bCode)

	// 1. Request addressed ONLY to agent B (not human): human answer & close must return 403 not_recipient.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Agent-only request",
		"request": map[string]any{
			"recipients": []string{"q-agent@workstation#" + bCode},
		},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var agentReq struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &agentReq)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/answer", map[string]any{
		"request_id": agentReq.Message.ID,
		"body":       "Trying to answer agent request",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusForbidden)
	if code := errCode(raw); code != "not_recipient" {
		t.Fatalf("answer non-recipient code = %q, want not_recipient", code)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/question/%d/close", agentReq.Message.ID), map[string]any{
		"comment": "obsolete",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusForbidden)
	if code := errCode(raw); code != "not_recipient" {
		t.Fatalf("close non-recipient code = %q, want not_recipient", code)
	}

	// 2. Request addressed to BOTH human and agent B: answering must only resolve human's status row.
	var humanID int64
	var humanName string
	if err := h.pool.QueryRow(ctx, `SELECT id, name FROM agents WHERE agent_type = 'human' AND user_id = $1 LIMIT 1`, h.ownerUserID).Scan(&humanID, &humanName); err != nil {
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, user_id)
			VALUES ('owner', $1, 'human', $2)
			RETURNING id, name
		`, h.machineID, h.ownerUserID).Scan(&humanID, &humanName); err != nil {
			t.Fatalf("create human: %v", err)
		}
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Shared request for human and agent",
		"request": map[string]any{
			"recipients": []string{humanName + "@agora", "q-agent@workstation#" + bCode},
		},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var sharedReq struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &sharedReq)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/answer", map[string]any{
		"request_id": sharedReq.Message.ID,
		"body":       "Human approves",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)

	if n := h.count(t, `SELECT count(*) FROM request_statuses WHERE message_id = $1 AND agent_id = $2 AND done_at IS NOT NULL`, sharedReq.Message.ID, humanID); n != 1 {
		t.Fatalf("human request_status must be marked done")
	}
	if n := h.count(t, `SELECT count(*) FROM request_statuses WHERE message_id = $1 AND agent_id = $2 AND done_at IS NULL`, sharedReq.Message.ID, bAgent); n != 1 {
		t.Fatalf("co-recipient agent request_status must remain open (done_at IS NULL)")
	}

	// 3. Closed thread rejects both answer and close question with 409 thread_closed.
	// Catch session A up after the human's reply before posting the next question.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", tid), nil, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusOK)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Another question for closed-thread check",
		"request": map[string]any{
			"recipients": []string{humanName + "@agora"},
			"additional": true,
		},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var closedQ struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &closedQ)

	if _, err := h.pool.Exec(ctx, `UPDATE threads SET state = 'closed', closed_at = now(), closed_reason = 'operator' WHERE id = $1`, tid); err != nil {
		t.Fatalf("close thread: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/answer", map[string]any{
		"request_id": closedQ.Message.ID,
		"body":       "Late answer",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "thread_closed" {
		t.Fatalf("closed thread answer code = %q, want thread_closed", code)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/question/%d/close", closedQ.Message.ID), map[string]any{
		"comment": "closing",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "thread_closed" {
		t.Fatalf("closed thread close code = %q, want thread_closed", code)
	}
}

func TestWave3Lot3B_CreateDecisionGuards(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	aSID, aCode, aAgent := h.declareSession(t, "dec-holder")
	_, bCode, bAgent := h.declareSession(t, "dec-other")
	tid := h.openThread(t, "Decisions thread", 0, "dec-holder@workstation#"+aCode, "dec-other@workstation#"+bCode)

	// Create two human participants in the thread.
	var bobUserID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('bob-u', 'Bob', 'bob-u@example.test', FALSE)
		RETURNING id
	`).Scan(&bobUserID); err != nil {
		t.Fatalf("create bob user: %v", err)
	}
	var h1ID, h2ID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
		VALUES ('alice', $1, 'human', 'none', $2)
		RETURNING id
	`, h.machineID, h.ownerUserID).Scan(&h1ID); err != nil {
		t.Fatalf("create human 1: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
		VALUES ('bob', $1, 'human', 'none', $2)
		RETURNING id
	`, h.machineID, bobUserID).Scan(&h2ID); err != nil {
		t.Fatalf("create human 2: %v", err)
	}
	for _, hid := range []int64{h1ID, h2ID} {
		if _, err := h.pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
			VALUES ($1, $2, 'member', now(), 0)
		`, tid, hid); err != nil {
			t.Fatalf("add human participant: %v", err)
		}
	}

	// Grant mandate to session A.
	if _, err := h.pool.Exec(ctx, `
		UPDATE threads SET mandate_holder = $1, mandate_session = $2, mandate_since = now()
		WHERE id = $3
	`, aAgent, aSID, tid); err != nil {
		t.Fatalf("set mandate: %v", err)
	}

	// 1. Non-mandate holder B cannot record said_by_human: 403 not_mandate_holder.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":          "Ship v2 on Friday",
		"said_by_human": true,
		"said_by":       "alice",
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusForbidden)
	if code := errCode(raw); code != "not_mandate_holder" {
		t.Fatalf("non-mandate code = %q, want not_mandate_holder; body=%s", code, string(raw))
	}

	// 2. Mandate holder A omits said_by when 2 humans participate: 422 human_required.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":          "Ambiguous human decision",
		"said_by_human": true,
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	if code := errCode(raw); code != "human_required" {
		t.Fatalf("multi-human code = %q, want human_required; body=%s", code, string(raw))
	}

	// 3. Naming a non-human participant in said_by: 422 invalid_field.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":    "Agent named as human",
		"said_by": "dec-other@workstation",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusUnprocessableEntity)
	if code := errCode(raw); code != "invalid_field" {
		t.Fatalf("non-human said_by code = %q, want invalid_field; body=%s", code, string(raw))
	}

	// 4. Bare name "alice" normalizes to "alice@agora" and succeeds.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":    "Use PostgreSQL 17",
		"said_by": "alice",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var decOut struct {
		SaidByHuman bool `json:"said_by_human"`
		SaidBy      struct {
			ID     int64  `json:"id"`
			Handle string `json:"handle"`
		} `json:"said_by"`
	}
	if err := json.Unmarshal(raw, &decOut); err != nil {
		t.Fatalf("decode decision: %v", err)
	}
	if !decOut.SaidByHuman || decOut.SaidBy.ID != h1ID || decOut.SaidBy.Handle != "alice@agora" {
		t.Fatalf("unexpected decision said_by: %+v", decOut)
	}

	// 5. message_id belonging to another thread or < reads_from returns 404.
	otherTID := h.openThread(t, "Other thread", 0, "dec-holder@workstation#"+aCode)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", otherTID), map[string]any{
		"content": "Other thread message",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var otherMsg struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &otherMsg)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":       "Cross-thread message ref",
		"message_id": otherMsg.Message.ID,
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusNotFound)

	// Set reads_from on B beyond a message in tid and verify B gets 404 for message_id < reads_from.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Message in tid",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var tidMsg struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &tidMsg)

	if _, err := h.pool.Exec(ctx, `UPDATE thread_participants SET reads_from = $1 WHERE thread_id = $2 AND agent_id = $3`, tidMsg.Message.ID+1, tid, bAgent); err != nil {
		t.Fatalf("set reads_from: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", tid), map[string]any{
		"text":       "Pre-history message ref",
		"message_id": tidMsg.Message.ID,
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusNotFound)
}

// --- Block 3: Tombstones, secrets erasure, reply_to, access, not_operable, refers_to ---

func TestWave3Lot3B_HiddenAndErasedMessagesAndSecrets(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "vis-a")
	bSID, bCode, _ := h.declareSession(t, "vis-b")
	tid := h.openThread(t, "Tombstone thread", 0, "vis-a@workstation#"+aCode, "vis-b@workstation#"+bCode)

	// Ensure human participates in thread so UI erase succeeds.
	var humanID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM agents WHERE agent_type = 'human' AND user_id = $1 LIMIT 1`, h.ownerUserID).Scan(&humanID); err != nil {
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, user_id)
			VALUES ('owner', $1, 'human', $2)
			RETURNING id
		`, h.machineID, h.ownerUserID).Scan(&humanID); err != nil {
			t.Fatalf("create human: %v", err)
		}
	}
	_, _ = h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
		VALUES ($1, $2, 'member', now(), 0) ON CONFLICT DO NOTHING
	`, tid, humanID)

	// 1. Post a normal message and hide it (archived_at).
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Sensitive draft to hide",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var hiddenMsg struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &hiddenMsg)
	if _, err := h.pool.Exec(ctx, `UPDATE messages SET archived_at = now(), archived_by = 'vis-a@workstation' WHERE id = $1`, hiddenMsg.Message.ID); err != nil {
		t.Fatalf("hide message: %v", err)
	}

	// 2. Entrust a secret in the thread, then erase its carrier message via UI erase.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", tid), map[string]any{
		"secret": "top-secret-token-xyz", "note": "deploy key", "recipient_session_ids": []int64{bSID},
	}, h.sessionHeaders(aCode))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("entrust status=%d body=%s", resp.StatusCode, string(raw))
	}
	var secretMsgID, secretID int64
	if err := h.pool.QueryRow(ctx, `SELECT id, message_id FROM secrets WHERE thread_id = $1`, tid).Scan(&secretID, &secretMsgID); err != nil {
		t.Fatalf("lookup secret: %v", err)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/messages/%d/erase", tid, secretMsgID), map[string]any{
		"reason": "leaked credential",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)

	// Verify secret_plaintexts deleted AND secrets.erased_at + erased_reason = 'message_deleted'.
	if n := h.count(t, `SELECT count(*) FROM secret_plaintexts WHERE secret_id = $1`, secretID); n != 0 {
		t.Fatalf("secret_plaintexts must be empty after message erase")
	}
	if n := h.count(t, `SELECT count(*) FROM secrets WHERE id = $1 AND erased_at IS NOT NULL AND erased_reason = 'message_deleted'`, secretID); n != 1 {
		t.Fatalf("secrets row must be marked erased with erased_reason='message_deleted'")
	}

	// 3. GET /messages keeps BOTH hidden (placeholder) and erased (tombstone) in place!
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", tid), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var page struct {
		Items []struct {
			ID      int64  `json:"id"`
			Content string `json:"content"`
			Deleted bool   `json:"deleted"`
			Hidden  bool   `json:"hidden"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("decode messages page: %v", err)
	}
	foundHidden, foundDeleted := false, false
	for _, it := range page.Items {
		if it.ID == hiddenMsg.Message.ID {
			foundHidden = true
			if !it.Hidden || it.Content != "" {
				t.Fatalf("hidden message must be placeholder (hidden=true, content=''), got %+v", it)
			}
		}
		if it.ID == secretMsgID {
			foundDeleted = true
			if !it.Deleted || it.Content != "" {
				t.Fatalf("erased message must be tombstone (deleted=true, content=''), got %+v", it)
			}
		}
	}
	if !foundHidden || !foundDeleted {
		t.Fatalf("expected both hidden (%v) and deleted (%v) messages in place", foundHidden, foundDeleted)
	}

	// With ?hidden=true, hidden message reveals its content.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0&hidden=true", tid), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	_ = json.Unmarshal(raw, &page)
	for _, it := range page.Items {
		if it.ID == hiddenMsg.Message.ID && it.Content != "Sensitive draft to hide" {
			t.Fatalf("hidden=true must reveal content, got %q", it.Content)
		}
	}
}

func TestWave3Lot3B_ReplyToReadsFromAndDefault(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	_, aCode, _ := h.declareSession(t, "rep-a")
	bSID, bCode, bAgent := h.declareSession(t, "rep-b")
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET wake_mode = 'poll' WHERE id = $1`, bSID); err != nil {
		t.Fatalf("set poll: %v", err)
	}
	tid := h.openThread(t, "Reply-to thread", 0, "rep-a@workstation#"+aCode, "rep-b@workstation#"+bCode)

	// A posts msg 1 and msg 2.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "First message from A",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var m1 struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &m1)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Second message from A",
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var m2 struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &m2)

	// Set B's reads_from = m2.ID so m1 is before B's history.
	if _, err := h.pool.Exec(ctx, `UPDATE thread_participants SET reads_from = $1 WHERE thread_id = $2 AND agent_id = $3`, m2.Message.ID, tid, bAgent); err != nil {
		t.Fatalf("set reads_from: %v", err)
	}

	// B reads to catch up on m2.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", tid), nil, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusOK)

	// 1. B tries reply_to = m1 (< reads_from): 404 unknown_reply_to.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content":  "Replying before reads_from",
		"reply_to": m1.Message.ID,
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusNotFound)
	if code := errCode(raw); code != "unknown_reply_to" {
		t.Fatalf("reply_to < reads_from code = %q, want unknown_reply_to", code)
	}

	// 2. B omits reply_to: defaults to m2 with reply_to_defaulted=true.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Default reply from B",
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var defOut struct {
		Message struct {
			ReplyTo          *int64 `json:"reply_to"`
			ReplyToDefaulted bool   `json:"reply_to_defaulted"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &defOut)
	if defOut.Message.ReplyTo == nil || *defOut.Message.ReplyTo != m2.Message.ID || !defOut.Message.ReplyToDefaulted {
		t.Fatalf("expected default reply_to=%d defaulted=true, got %+v", m2.Message.ID, defOut.Message)
	}

	// 3. B passes explicit reply_to: null -> reply_to=null, reply_to_defaulted=false.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content":  "Standalone note from B",
		"reply_to": nil,
	}, h.sessionHeaders(bCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var nullOut struct {
		Message struct {
			ReplyTo          *int64 `json:"reply_to"`
			ReplyToDefaulted bool   `json:"reply_to_defaulted"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &nullOut)
	if nullOut.Message.ReplyTo != nil || nullOut.Message.ReplyToDefaulted {
		t.Fatalf("explicit reply_to:null must stay nil/false, got %+v", nullOut.Message)
	}
}

func TestWave3Lot3B_AccessDefaultsNotOperableAndRefersTo(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	aSID, aCode, aAgent := h.declareSession(t, "acc-a")
	_, bCode, _ := h.declareSession(t, "acc-b")

	// 1. Personal thread defaults to access="free".
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Personal default access",
		"participants": []string{"acc-b@workstation#" + bCode},
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)
	var personalTh struct {
		ID     int64  `json:"id"`
		Access string `json:"access"`
	}
	_ = json.Unmarshal(raw, &personalTh)
	if personalTh.Access != "free" {
		t.Fatalf("personal thread default access = %q, want free", personalTh.Access)
	}

	// 2. Team thread defaults to access="invitation" and forbids access="free" (409 team_access).
	teamID := h.teamID(t)
	h.grantAvailability(t, aAgent, teamID, "open", aSID)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Team free forbidden",
		"team_id": teamID,
		"access":  "free",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "team_access" {
		t.Fatalf("team free creation code = %q, want team_access; body=%s", code, string(raw))
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject": "Team default access",
		"team_id": teamID,
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusCreated)
	var teamTh struct {
		ID     int64  `json:"id"`
		Access string `json:"access"`
	}
	_ = json.Unmarshal(raw, &teamTh)
	if teamTh.Access != "invitation" {
		t.Fatalf("team thread default access = %q, want invitation", teamTh.Access)
	}

	// PUT access="free" on team thread is forbidden (409 team_access) on both UI and v3 routes.
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/threads/%d/access", teamTh.ID), map[string]any{
		"access": "free",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "team_access" {
		t.Fatalf("UI set team access free code = %q, want team_access", code)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/access", teamTh.ID), map[string]any{
		"access": "free",
	}, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusConflict)
	if code := errCode(raw); code != "team_access" {
		t.Fatalf("v3 set team access free code = %q, want team_access", code)
	}

	// 3. refers_to: referencing a thread owned by another user (outside scope) returns 404.
	var otherUserID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('other-u', 'Other User', 'other-u@example.test', FALSE)
		RETURNING id
	`).Scan(&otherUserID); err != nil {
		t.Fatalf("create other user: %v", err)
	}
	var otherMachID, otherAgentID, privateThreadID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id) VALUES ('other-box', 'machine', $1) RETURNING id
	`, otherUserID).Scan(&otherMachID); err != nil {
		t.Fatalf("create other machine: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id) VALUES ('other-human', $1, 'human', 'none', $2) RETURNING id
	`, otherMachID, otherUserID).Scan(&otherAgentID); err != nil {
		t.Fatalf("create other agent: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO threads (type, subject, created_by, state, scope, owner_user_id, access)
		VALUES ('closed', 'Private other thread', $1, 'open', 'personal', $2, 'invitation')
		RETURNING id
	`, otherAgentID, otherUserID).Scan(&privateThreadID); err != nil {
		t.Fatalf("create private thread: %v", err)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Unauthorized refers_to",
		"participants": []string{"acc-b@workstation#" + bCode},
		"refers_to":    privateThreadID,
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusNotFound)

	// Referencing own visible thread succeeds.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Valid refers_to",
		"participants": []string{"acc-b@workstation#" + bCode},
		"refers_to":    personalTh.ID,
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)

	// 4. not_operable: demote h.ownerUserID to a guest member of teamTh's org
	// (while participating as a human in teamTh so they can SEE it), and verify
	// operator close/reopen/rename/goal return 403 thread_not_operable.
	var h1HumanID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM agents WHERE agent_type = 'human' AND user_id = $1 LIMIT 1`, h.ownerUserID).Scan(&h1HumanID); err != nil {
		if err := h.pool.QueryRow(ctx, `
			INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
			VALUES ('owner', $1, 'human', 'none', $2) RETURNING id
		`, h.machineID, h.ownerUserID).Scan(&h1HumanID); err != nil {
			t.Fatalf("create owner human: %v", err)
		}
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
		VALUES ($1, $2, 'member', now(), 0) ON CONFLICT DO NOTHING
	`, teamTh.ID, h1HumanID); err != nil {
		t.Fatalf("add human to team thread: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE users SET platform_admin = FALSE WHERE id = $1`, h.ownerUserID); err != nil {
		t.Fatalf("set platform_admin false: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		UPDATE memberships SET role = 'guest'
		WHERE user_id = $1 AND organization_id = (SELECT organization_id FROM teams WHERE id = $2)
	`, h.ownerUserID, teamID); err != nil {
		t.Fatalf("set guest role: %v", err)
	}

	for _, tc := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"close", fmt.Sprintf("/api/v3/admin/threads/%d/close", teamTh.ID), map[string]any{"conclusion": "nope"}},
		{"reopen", fmt.Sprintf("/api/v3/admin/threads/%d/reopen", teamTh.ID), map[string]any{"reason": "nope"}},
		{"rename", fmt.Sprintf("/api/v3/admin/threads/%d/rename", teamTh.ID), map[string]any{"subject": "New Name"}},
		{"goal", fmt.Sprintf("/api/v3/admin/threads/%d/goal", teamTh.ID), map[string]any{"goal": "New Goal"}},
		{"goal/confirm", fmt.Sprintf("/api/v3/admin/threads/%d/goal/confirm", teamTh.ID), map[string]any{}},
	} {
		resp, raw = rtJSON(t, h.srv, http.MethodPost, tc.path, tc.body, h.opHeaders)
		mustStatus(t, resp, raw, http.StatusForbidden)
		if code := errCode(raw); code != "thread_not_operable" {
			t.Fatalf("admin %s code = %q, want thread_not_operable; body=%s", tc.name, code, string(raw))
		}
	}
}

// --- Block 4: Wakeups weekly presentation & auto-stop ------------------------

func TestWave3Lot3B_WakeupsWeeklyAndAutoStop(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	aSID, aCode, _ := h.declareSession(t, "wk-a")
	bSID, bCode, _ := h.declareSession(t, "wk-b")
	tid := h.openThread(t, "Wakeups thread", 0, "wk-a@workstation#"+aCode, "wk-b@workstation#"+bCode)

	// 1. Create a weekly wakeup ("mon,thu" at 09:00, times: 4) and verify max_times=4.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/wakeups", tid), map[string]any{
		"body":  "Weekly standup",
		"every": "mon,thu",
		"to":    "09:00",
		"times": 4,
	}, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusCreated)

	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/wakeups", tid), nil, h.sessionHeaders(aCode))
	mustStatus(t, resp, raw, http.StatusOK)
	var listOut struct {
		Items []struct {
			Number   int    `json:"number"`
			MaxTimes int    `json:"max_times"`
			Cadence  string `json:"cadence"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &listOut); err != nil {
		t.Fatalf("decode wakeups list: %v", err)
	}
	if len(listOut.Items) != 1 || listOut.Items[0].MaxTimes != 4 {
		t.Fatalf("weekly wakeup max_times = %+v, want 4", listOut.Items)
	}

	// 2. End all agent sessions in the thread and make the wakeup due: RunWakeupsTick
	// must auto-stop it with state='stopped' and end_reason='missing_recipient'.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = now(), end_reason = 'detached' WHERE id IN ($1, $2)`, aSID, bSID); err != nil {
		t.Fatalf("end sessions: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE wakeups SET next_fire_at = $2 WHERE thread_id = $1`, tid, h.clk.Now().Add(-60*1e9)); err != nil {
		t.Fatalf("backdate wakeup: %v", err)
	}

	n, err := h.worker.RunWakeupsTick(ctx)
	if err != nil {
		t.Fatalf("RunWakeupsTick: %v", err)
	}
	if n != 1 {
		t.Fatalf("RunWakeupsTick effects = %d, want 1", n)
	}

	var state, endReason string
	if err := h.pool.QueryRow(ctx, `SELECT state, COALESCE(end_reason, '') FROM wakeups WHERE thread_id = $1 AND number = $2`, tid, listOut.Items[0].Number).Scan(&state, &endReason); err != nil {
		t.Fatalf("query wakeup state: %v", err)
	}
	if state != "stopped" || endReason != "missing_recipient" {
		t.Fatalf("wakeup state=%q end_reason=%q, want stopped/missing_recipient", state, endReason)
	}
}
