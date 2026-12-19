package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// --- Area 1: Claude Code OAuth code-paste reconnection & tool_connections outages ---

func TestWave3Lot3C_OAuthReconnectAndToolOutages(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	// 1. Start reconnect via UI while connector is long-polling /api/v3/connector/reconnect.
	type pollRes struct {
		status int
		raw    []byte
	}
	pollCh := make(chan pollRes, 1)
	go func() {
		resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/connector/reconnect?wait=5", nil, h.machHeaders)
		pollCh <- pollRes{status: resp.StatusCode, raw: raw}
	}()
	time.Sleep(150 * time.Millisecond)

	startResp, startRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/reconnects", map[string]any{
		"machine_id": h.machineID,
		"tool":       "claude-code",
	}, h.opHeaders)
	mustStatus(t, startResp, startRaw, http.StatusOK)
	var started struct {
		ID   string `json:"id"`
		Step string `json:"step"`
	}
	if err := json.Unmarshal(startRaw, &started); err != nil || started.ID == "" || started.Step != "request" {
		t.Fatalf("unexpected start reconnect response: %s", string(startRaw))
	}

	// Connector wakes immediately with step="request".
	select {
	case pr := <-pollCh:
		if pr.status != http.StatusOK {
			t.Fatalf("connector reconnect poll status=%d body=%s", pr.status, string(pr.raw))
		}
		var out struct {
			Flow struct {
				ID   string `json:"id"`
				Step string `json:"step"`
			} `json:"flow"`
		}
		if err := json.Unmarshal(pr.raw, &out); err != nil || out.Flow.ID != started.ID || out.Flow.Step != "request" {
			t.Fatalf("unexpected connector wake payload: %s", string(pr.raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connector reconnect poll did not wake on start")
	}

	// 2. Wave 1 allowlist: untrusted URL must still be rejected.
	badURLResp, badURLRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/reconnect/"+started.ID, map[string]any{
		"step":          "link",
		"url":           "https://evil.example.com/oauth",
		"awaiting_code": true,
	}, h.machHeaders)
	mustStatus(t, badURLResp, badURLRaw, http.StatusUnprocessableEntity)

	// Start a fresh flow for valid link + code paste.
	startResp2, startRaw2 := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/reconnects", map[string]any{
		"machine_id": h.machineID,
		"tool":       "claude-code",
	}, h.opHeaders)
	mustStatus(t, startResp2, startRaw2, http.StatusOK)
	if err := json.Unmarshal(startRaw2, &started); err != nil {
		t.Fatalf("decode start2: %v", err)
	}

	// Connector reports valid Claude OAuth link with awaiting_code=true.
	awaitingTrue := true
	linkResp, linkRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/reconnect/"+started.ID, map[string]any{
		"step":          "link",
		"url":           "https://claude.ai/oauth/authorize?client_id=test",
		"awaiting_code": awaitingTrue,
	}, h.machHeaders)
	mustStatus(t, linkResp, linkRaw, http.StatusOK)

	// Connector starts long-poll knowing "<id>:link".
	pollCh2 := make(chan pollRes, 1)
	go func() {
		resp, raw := rtJSON(t, h.srv, http.MethodGet,
			fmt.Sprintf("/api/v3/connector/reconnect?wait=5&known=%s:link", started.ID), nil, h.machHeaders)
		pollCh2 <- pollRes{status: resp.StatusCode, raw: raw}
	}()
	time.Sleep(150 * time.Millisecond)

	// Operator pastes OAuth code via UI.
	secretCode := "oauth_code_ephemeral_98765"
	pasteResp, pasteRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/reconnects/"+started.ID+"/code", map[string]any{
		"code": secretCode,
	}, h.opHeaders)
	mustStatus(t, pasteResp, pasteRaw, http.StatusOK)
	if strings.Contains(string(pasteRaw), secretCode) {
		t.Fatalf("UI paste response must never echo the OAuth code: %s", string(pasteRaw))
	}

	// Verify code is NEVER persisted in DB (neither code nor pasted_code).
	var dbCode, dbPasted *string
	if err := h.pool.QueryRow(ctx, `SELECT code, pasted_code FROM reconnect_streams WHERE id = $1`, started.ID).Scan(&dbCode, &dbPasted); err != nil {
		t.Fatalf("query reconnect_streams: %v", err)
	}
	if dbCode != nil || dbPasted != nil {
		t.Fatalf("OAuth code must never be stored in DB: code=%v pasted_code=%v", dbCode, dbPasted)
	}

	// Connector wakes immediately with step="code" and the ephemeral code.
	select {
	case pr := <-pollCh2:
		if pr.status != http.StatusOK {
			t.Fatalf("connector code poll status=%d body=%s", pr.status, string(pr.raw))
		}
		var out struct {
			Flow struct {
				ID   string  `json:"id"`
				Step string  `json:"step"`
				Code *string `json:"code"`
			} `json:"flow"`
		}
		if err := json.Unmarshal(pr.raw, &out); err != nil {
			t.Fatalf("decode code poll: %v", err)
		}
		if out.Flow.Step != "code" || out.Flow.Code == nil || *out.Flow.Code != secretCode {
			t.Fatalf("expected step=code and ephemeral code, got %s", string(pr.raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connector reconnect poll did not wake on code paste")
	}

	// Next poll sees step="verification" and code=null (delivered once only).
	nextResp, nextRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/connector/reconnect?wait=0", nil, h.machHeaders)
	mustStatus(t, nextResp, nextRaw, http.StatusOK)
	var nextOut struct {
		Flow struct {
			Step string  `json:"step"`
			Code *string `json:"code"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(nextRaw, &nextOut); err != nil {
		t.Fatalf("decode next poll: %v", err)
	}
	if nextOut.Flow.Step != "verification" || nextOut.Flow.Code != nil {
		t.Fatalf("expected step=verification and nil code after consumption, got %s", string(nextRaw))
	}

	// Cancel wakes a waiting connector immediately.
	pollCh3 := make(chan pollRes, 1)
	go func() {
		resp, raw := rtJSON(t, h.srv, http.MethodGet,
			fmt.Sprintf("/api/v3/connector/reconnect?wait=5&known=%s:verification", started.ID), nil, h.machHeaders)
		pollCh3 <- pollRes{status: resp.StatusCode, raw: raw}
	}()
	time.Sleep(150 * time.Millisecond)
	cancelResp, cancelRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/reconnects/"+started.ID+"/cancel", nil, h.opHeaders)
	mustStatus(t, cancelResp, cancelRaw, http.StatusOK)
	select {
	case pr := <-pollCh3:
		if pr.status != http.StatusOK {
			t.Fatalf("connector cancel poll status=%d body=%s", pr.status, string(pr.raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connector reconnect poll did not wake on cancel")
	}

	// 3. Tool disconnection outage reflected in /pulse and message write response.
	sA, aCode, _ := h.declareSession(t, "outage-sender")
	sB, bCode, _ := h.declareSession(t, "outage-recv")
	_ = sA
	// Claim delivery and make sB appear freshly listening.
	claimResp, claimRaw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", sB), map[string]any{
		"deliverer": "connector",
	}, h.machHeaders)
	mustStatus(t, claimResp, claimRaw, http.StatusOK)

	// Mark claude-code disconnected on this machine.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO tool_connections (machine_id, tool, state, since, reason, reconnect)
		VALUES ($1, 'claude-code', 'disconnected', $2, 'token expired', TRUE)
		ON CONFLICT (machine_id, tool) DO UPDATE SET state = 'disconnected', since = $2
	`, h.machineID, h.clk.Now().Add(-5*time.Minute)); err != nil {
		t.Fatalf("insert tool_connections outage: %v", err)
	}

	// Check GET /api/v3/pulse reflects the disconnection and sets session state to unreachable.
	pulseResp, pulseRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/pulse", nil, h.opHeaders)
	mustStatus(t, pulseResp, pulseRaw, http.StatusOK)
	var pulseOut struct {
		Items []struct {
			Name     string `json:"name"`
			State    string `json:"state"`
			Sessions []struct {
				SessionID     int64          `json:"session_id"`
				State         string         `json:"state"`
				Disconnection map[string]any `json:"disconnection"`
			} `json:"sessions"`
		} `json:"items"`
	}
	if err := json.Unmarshal(pulseRaw, &pulseOut); err != nil {
		t.Fatalf("decode pulse: %v", err)
	}
	foundPulseOutage := false
	for _, it := range pulseOut.Items {
		for _, s := range it.Sessions {
			if s.SessionID == sB {
				foundPulseOutage = true
				if s.State != "unreachable" {
					t.Fatalf("pulse session state during outage = %q, want unreachable", s.State)
				}
				if s.Disconnection == nil || !strings.Contains(fmt.Sprint(s.Disconnection["text"]), "Claude Code disconnected") {
					t.Fatalf("expected disconnection notice in pulse, got %v", s.Disconnection)
				}
			}
		}
	}
	if !foundPulseOutage {
		t.Fatalf("session %d not found in /pulse output", sB)
	}

	// Check POST /api/v3/threads/{id}/messages reflects the outage in recipients_status.
	tid := h.openThread(t, "Outage notice thread", 0,
		"outage-sender@workstation#"+aCode,
		"outage-recv@workstation#"+bCode,
	)
	msgResp, msgRaw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{
		"content": "Checking if outage notice is returned.",
	}, h.sessionHeaders(aCode))
	mustStatus(t, msgResp, msgRaw, http.StatusCreated)
	var msgOut struct {
		RecipientsStatus []struct {
			Handle string `json:"handle"`
			State  string `json:"state"`
			Line   string `json:"line"`
		} `json:"recipients_status"`
	}
	if err := json.Unmarshal(msgRaw, &msgOut); err != nil {
		t.Fatalf("decode write response: %v", err)
	}
	foundWriteOutage := false
	for _, rs := range msgOut.RecipientsStatus {
		if strings.HasPrefix(rs.Handle, "outage-recv@") {
			foundWriteOutage = true
			if rs.State != "unreachable" || !strings.Contains(rs.Line, "Claude Code disconnected") {
				t.Fatalf("expected unreachable outage line in write response, got state=%q line=%q", rs.State, rs.Line)
			}
		}
	}
	if !foundWriteOutage {
		t.Fatalf("outage-recv not found in recipients_status: %+v", msgOut.RecipientsStatus)
	}
}

// --- Area 2: POST /connector/wait & POST /connector/acks parity ---

func TestWave3Lot3C_ConnectorWaitAndAcksParity(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	s1, _, _ := h.declareSession(t, "cw-sess1")
	s2, _, _ := h.declareSession(t, "cw-sess2")
	sEnded, _, _ := h.declareSession(t, "cw-ended")
	sSucc, _, _ := h.declareSession(t, "cw-succ")

	// Link sSucc as successor of sEnded and end sEnded.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sEnded, h.clk.Now()); err != nil {
		t.Fatalf("end sEnded: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET relaunch_of = $2 WHERE id = $1`, sSucc, sEnded); err != nil {
		t.Fatalf("link successor: %v", err)
	}

	// Claim s1.
	claimResp, claimRaw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", s1), map[string]any{
		"deliverer": "connector",
	}, h.machHeaders)
	mustStatus(t, claimResp, claimRaw, http.StatusOK)

	// Record heartbeat_at before calling wait with listening=false.
	oldHB := h.clk.Now().Add(-10 * time.Minute)
	if _, err := h.pool.Exec(ctx, `UPDATE session_deliverers SET heartbeat_at = $2 WHERE session_id = $1`, s1, oldHB); err != nil {
		t.Fatalf("backdate heartbeat: %v", err)
	}

	// 1. listening=false must NOT refresh heartbeat_at or LastPulseAt, and
	// duplicate session_id entries are deduplicated (last mention wins).
	listeningFalse := false
	waitResp, waitRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/wait", map[string]any{
		"wait": 0,
		"sessions": []map[string]any{
			{"session_id": s1, "listening": true},
			{"session_id": s1, "listening": listeningFalse},
			{"session_id": sEnded, "listening": true},
		},
	}, h.machHeaders)
	mustStatus(t, waitResp, waitRaw, http.StatusOK)
	var waitOut struct {
		Rejected []struct {
			SessionID int64  `json:"session_id"`
			Code      string `json:"code"`
			Successor *int64 `json:"successor"`
		} `json:"rejected"`
	}
	if err := json.Unmarshal(waitRaw, &waitOut); err != nil {
		t.Fatalf("decode waitOut: %v", err)
	}
	if len(waitOut.Rejected) != 1 || waitOut.Rejected[0].SessionID != sEnded || waitOut.Rejected[0].Code != "session_ended" {
		t.Fatalf("unexpected rejected: %+v", waitOut.Rejected)
	}
	if waitOut.Rejected[0].Successor == nil || *waitOut.Rejected[0].Successor != sSucc {
		t.Fatalf("expected successor=%d on session_ended rejection, got %v", sSucc, waitOut.Rejected[0].Successor)
	}

	var gotHB time.Time
	if err := h.pool.QueryRow(ctx, `SELECT heartbeat_at FROM session_deliverers WHERE session_id = $1`, s1).Scan(&gotHB); err != nil {
		t.Fatalf("read heartbeat_at: %v", err)
	}
	if gotHB.Sub(oldHB).Abs() > time.Second {
		t.Fatalf("listening=false refreshed heartbeat_at: got %v, want %v", gotHB, oldHB)
	}

	// 2. Early wake with to_reread: true when another session is claimed, whether
	// just before the long poll subscribes or once it has.
	for _, at := range []struct {
		name string
		hook *atomic.Pointer[func()]
	}{{"before the subscription", &h.bus.beforeSubscribe}, {"after the subscription", &h.bus.afterSubscribe}} {
		claim := func() {
			h.clk.Advance(time.Second) // the claim follows the request
			if _, err := h.orch.ClaimSessionDelivery(ctx, h.machineActor(), s2, "connector"); err != nil {
				t.Errorf("claim s2 %s: %v", at.name, err)
			}
		}
		at.hook.Store(&claim)
		resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/wait", map[string]any{
			"wait":     5,
			"sessions": []map[string]any{{"session_id": s1, "listening": true}},
		}, h.machHeaders)
		mustStatus(t, resp, raw, http.StatusOK)
		var out struct {
			ToReread bool `json:"to_reread"`
			Woken    bool `json:"woken"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode early wake: %v", err)
		}
		if !out.ToReread || !out.Woken {
			t.Fatalf("claim %s: expected to_reread=true and woken=true, got %s", at.name, raw)
		}
	}

	// 3. POST /api/v3/connector/acks: reject future_cursor and deduplicate duplicate acks.
	ackResp, ackRaw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/connector/acks", map[string]any{
		"acks": []map[string]any{
			{"session_id": s1, "up_to": "999999.0"},
			{"session_id": s2, "up_to": "0.0"},
			{"session_id": s2, "up_to": "0.0"},
		},
	}, h.machHeaders)
	mustStatus(t, ackResp, ackRaw, http.StatusOK)
	var ackOut struct {
		Acks []struct {
			SessionID int64  `json:"session_id"`
			Taken     bool   `json:"taken"`
			Code      string `json:"code"`
		} `json:"acks"`
	}
	if err := json.Unmarshal(ackRaw, &ackOut); err != nil {
		t.Fatalf("decode ackOut: %v", err)
	}
	if len(ackOut.Acks) != 2 {
		t.Fatalf("expected deduplicated 2 ack results, got %d: %s", len(ackOut.Acks), string(ackRaw))
	}
	for _, a := range ackOut.Acks {
		if a.SessionID == s1 {
			if a.Taken || a.Code != "future_cursor" {
				t.Fatalf("expected future_cursor rejection for s1, got %+v", a)
			}
		}
		if a.SessionID == s2 {
			if !a.Taken {
				t.Fatalf("expected s2 ack to be taken, got %+v", a)
			}
		}
	}
}

// --- Area 3: Effective session capabilities (4 scopes, ended, IDE_TURN) ---

func TestWave3Lot3C_EffectiveCapabilitiesAll4ScopesAndIDETurn(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	sid, _, _ := h.declareSession(t, "cap-4scope")

	// Seed machine, installation, tool_account, and session capabilities across all 4 scopes.
	if _, err := h.pool.Exec(ctx, `
		UPDATE machines
		SET capabilities = '{"present":{"odea/host.fs.browse":{"via":"connector"}}}'::jsonb
		WHERE id = $1
	`, h.machineID); err != nil {
		t.Fatalf("update machine capabilities: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, version, capabilities)
		VALUES ($1, 'claude-code', '1.2.3', '{"present":{"odea/host.session.spawn":{"via":"cli"},"odea/session.terminate":{"via":"sigterm"}}}'::jsonb)
		ON CONFLICT (machine_id, tool) DO UPDATE SET capabilities = EXCLUDED.capabilities
	`, h.machineID); err != nil {
		t.Fatalf("upsert installation capabilities: %v", err)
	}
	var accID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key, capabilities)
		VALUES ($1, 'anthropic', 'Main', 'subscription', 'anthropic:main', '{"present":{"odea/account.quota.read":{"via":"oauth"}}}'::jsonb)
		RETURNING id
	`, h.ownerUserID).Scan(&accID); err != nil {
		t.Fatalf("insert tool_account: %v", err)
	}
	// Session declares IDE_TURN wake refusal even though deliverer='connector'.
	if _, err := h.pool.Exec(ctx, `
		UPDATE sessions
		SET tool_account_id = $2,
		    deliverer = 'connector',
		    capabilities = '{"tool":"cursor-ide","version":"2.0","present":{"odea/session.metrics.read":{"via":"hook"}},"missing":{"odea/session.wake.push":"receives on the next IDE turn"}}'::jsonb
		WHERE id = $1
	`, sid, accID); err != nil {
		t.Fatalf("update session capabilities: %v", err)
	}

	resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/capabilities", sid), nil, h.opHeaders)
	mustStatus(t, resp, raw, http.StatusOK)
	var out struct {
		Wakeup struct {
			Yes    bool   `json:"yes"`
			Reason string `json:"reason"`
		} `json:"wakeup"`
		Capabilities map[string]struct {
			State  string  `json:"state"`
			Reason *string `json:"reason"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	// All 4 scopes present:
	for _, key := range []string{
		"odea/session.metrics.read", // session scope
		"odea/host.session.spawn",   // installation scope
		"odea/host.fs.browse",       // machine scope
		"odea/account.quota.read",   // tool_account scope
	} {
		if out.Capabilities[key].State != "yes" {
			t.Fatalf("expected capability %s = yes, got %+v", key, out.Capabilities[key])
		}
	}
	// IDE_TURN wake refusal preserved despite deliverer='connector':
	wakeCap := out.Capabilities["odea/session.wake.push"]
	if wakeCap.State != "no" || wakeCap.Reason == nil || *wakeCap.Reason != "receives on the next IDE turn" {
		t.Fatalf("expected IDE_TURN wake refusal preserved, got %+v", wakeCap)
	}
	if out.Wakeup.Yes || out.Wakeup.Reason != "receives on the next IDE turn" {
		t.Fatalf("expected wakeup object to preserve IDE_TURN, got %+v", out.Wakeup)
	}

	// The Machines screen shows the same declarations, not a fixed "no" everywhere.
	respM, rawM := rtJSON(t, h.srv, http.MethodGet, "/api/v3/machines", nil, h.opHeaders)
	mustStatus(t, respM, rawM, http.StatusOK)
	var machinesOut struct {
		Machines []struct {
			Sessions []struct {
				SessionID    int64 `json:"session_id"`
				Capabilities map[string]struct {
					State      string  `json:"state"`
					Reason     *string `json:"reason"`
					ReasonCode *string `json:"reason_code"`
				} `json:"capabilities"`
			} `json:"sessions"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(rawM, &machinesOut); err != nil {
		t.Fatalf("decode machines: %v", err)
	}
	seen := false
	for _, m := range machinesOut.Machines {
		for _, s := range m.Sessions {
			if s.SessionID != sid {
				continue
			}
			seen = true
			for key, want := range map[string]string{
				"odea/session.metrics.read": "yes",
				"odea/host.session.spawn":   "yes",
				"odea/host.fs.browse":       "yes",
				"odea/account.quota.read":   "yes",
				"odea/session.wake.push":    "no",
				"odea/session.effort.set":   "no",
			} {
				if got := s.Capabilities[key].State; got != want {
					t.Errorf("machines capability %s = %q, want %q", key, got, want)
				}
			}
			if got := s.Capabilities["odea/session.wake.push"].Reason; got == nil || *got != "receives on the next IDE turn" {
				t.Errorf("machines capability wake.push reason = %v, want the connector's text", got)
			}
			if c := s.Capabilities["odea/session.effort.set"]; c.Reason != nil || c.ReasonCode == nil || *c.ReasonCode != "not_declared" {
				t.Errorf("machines capability effort.set = %+v, want reason_code not_declared and no sentence", c)
			}
		}
	}
	if !seen {
		t.Fatalf("session %d missing from /api/v3/machines", sid)
	}

	// End the session: ALL capabilities must become "no" with "session has ended".
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sid, h.clk.Now()); err != nil {
		t.Fatalf("end session: %v", err)
	}
	resp2, raw2 := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/capabilities", sid), nil, h.opHeaders)
	mustStatus(t, resp2, raw2, http.StatusOK)
	var out2 struct {
		Capabilities map[string]struct {
			State      string  `json:"state"`
			Reason     *string `json:"reason"`
			ReasonCode *string `json:"reason_code"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw2, &out2); err != nil {
		t.Fatalf("decode ended capabilities: %v", err)
	}
	for k, v := range out2.Capabilities {
		if v.State != "no" || v.Reason != nil || v.ReasonCode == nil || *v.ReasonCode != "session_ended" {
			t.Fatalf("ended session capability %s = %+v, want state=no reason_code='session_ended' and no sentence", k, v)
		}
	}
}

// --- Area 4: /api/v3/ui/overview (window_h=0, recent 10m, ended/closed, silent_dead_min, chains) & manual compaction ---

func TestWave3Lot3C_OverviewChainsAndManualCompaction(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()

	sOld, oldCode, _ := h.declareSession(t, "ov-chain-a")
	sNew, newCode, _ := h.declareSession(t, "ov-chain-b")
	sDead, deadCode, _ := h.declareSession(t, "ov-silent-dead")
	sEndedActive, endedCode, _ := h.declareSession(t, "ov-ended-active")

	// Link sNew -> sOld (handoff chain), end sOld and sEndedActive, backdate sDead beyond 30m.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET relaunch_of = $2 WHERE id = $1`, sNew, sOld); err != nil {
		t.Fatalf("link chain: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, sDead, h.clk.Now().Add(-90*time.Minute)); err != nil {
		t.Fatalf("backdate sDead: %v", err)
	}

	// Open a thread, post messages from sOld (25m ago), sNew (2m ago), and sEndedActive (5m ago), then close the thread.
	tid := h.openThread(t, "Closed active thread", 0,
		"ov-chain-a@workstation#"+oldCode,
		"ov-chain-b@workstation#"+newCode,
		"ov-ended-active@workstation#"+endedCode,
	)
	r1, b1 := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{"content": "Msg from old"}, h.sessionHeaders(oldCode))
	mustStatus(t, r1, b1, http.StatusCreated)
	var m1 struct {
		Message struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(b1, &m1)
	// Backdate m1 to 25 minutes ago (in 3h window, OUTSIDE 10-min recent window).
	if _, err := h.pool.Exec(ctx, `UPDATE messages SET created_at = $2 WHERE id = $1`, m1.Message.ID, h.clk.Now().Add(-25*time.Minute)); err != nil {
		t.Fatalf("backdate m1: %v", err)
	}

	// Read thread before posting to satisfy Lot 3B's blind-write guard.
	rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", tid), nil, h.sessionHeaders(newCode))
	r2, b2 := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{"content": "Msg from new"}, h.sessionHeaders(newCode))
	mustStatus(t, r2, b2, http.StatusCreated)
	rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", tid), nil, h.sessionHeaders(endedCode))
	r3, b3 := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", tid), map[string]any{"content": "Msg from ended"}, h.sessionHeaders(endedCode))
	mustStatus(t, r3, b3, http.StatusCreated)

	// End sOld and sEndedActive, and close the thread.
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id IN ($1, $3)`, sOld, h.clk.Now(), sEndedActive); err != nil {
		t.Fatalf("end sessions: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE threads SET state = 'closed', closed_at = $2 WHERE id = $1`, tid, h.clk.Now()); err != nil {
		t.Fatalf("close thread: %v", err)
	}

	// Query GET /api/v3/ui/overview?window_h=0 ("All").
	ovResp, ovRaw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?window_h=0", nil, h.opHeaders)
	mustStatus(t, ovResp, ovRaw, http.StatusOK)
	var ov struct {
		Window struct {
			H        int `json:"h"`
			Sessions []struct {
				SessionID    int64    `json:"session_id"`
				Code         string   `json:"code"`
				Messages     int      `json:"messages"`
				Recent       int      `json:"recent"`
				HandedOff    int      `json:"handed_off"`
				Chain        string   `json:"chain"`
				HandoffCodes []string `json:"handoff_codes"`
				State        string   `json:"state"`
			} `json:"sessions"`
			Threads []struct {
				ID    int64  `json:"id"`
				State string `json:"state"`
			} `json:"threads"`
		} `json:"window"`
	}
	if err := json.Unmarshal(ovRaw, &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.Window.H != 0 {
		t.Fatalf("window.h = %d, want 0", ov.Window.H)
	}

	var foundChainHead, foundOldNode, foundDeadNode, foundEndedActive bool
	for _, s := range ov.Window.Sessions {
		switch s.SessionID {
		case sNew:
			foundChainHead = true
			if s.HandedOff != 1 || s.Chain != oldCode || len(s.HandoffCodes) != 1 || s.HandoffCodes[0] != oldCode {
				t.Fatalf("unexpected folded chain head: %+v", s)
			}
			if s.Messages != 2 || s.Recent != 1 {
				t.Fatalf("expected folded messages=2 recent(10m)=1, got messages=%d recent=%d", s.Messages, s.Recent)
			}
		case sOld:
			foundOldNode = true
		case sDead:
			foundDeadNode = true
			_ = deadCode
		case sEndedActive:
			foundEndedActive = true
			if s.State != "ended" {
				t.Fatalf("ended active session state = %q, want ended", s.State)
			}
		}
	}
	if !foundChainHead {
		t.Fatalf("chain head session %d missing from overview", sNew)
	}
	if foundOldNode {
		t.Fatalf("folded predecessor session %d should not appear as separate node", sOld)
	}
	if foundDeadNode {
		t.Fatalf("silent dead session %d (>30m without activity) should be filtered out", sDead)
	}
	if !foundEndedActive {
		t.Fatalf("ended active session %d with messages in window should appear in overview", sEndedActive)
	}

	foundClosedThread := false
	for _, th := range ov.Window.Threads {
		if th.ID == tid && th.State == "closed" {
			foundClosedThread = true
		}
	}
	if !foundClosedThread {
		t.Fatalf("closed thread %d with activity in window should appear in overview", tid)
	}

	// --- Manual compaction lifecycle ---
	sComp, _, _ := h.declareSession(t, "compact-target")
	// Push initial high context metric (100,000 tokens).
	mInitResp, mInitRaw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/sessions/metrics", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": sComp,
				"metrics": map[string]any{
					"model":        "claude-opus-4-6",
					"context_used": 100000,
					"context_max":  200000,
				},
			},
		},
	}, h.machHeaders)
	mustStatus(t, mInitResp, mInitRaw, http.StatusOK)

	// Request manual compaction via UI endpoint.
	cReqResp, cReqRaw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/compact", sComp), map[string]any{
		"reason": "context getting full",
	}, h.opHeaders)
	mustStatus(t, cReqResp, cReqRaw, http.StatusCreated)
	var compAct struct {
		ID    int64  `json:"id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(cReqRaw, &compAct); err != nil || compAct.ID <= 0 || compAct.State != "requested" {
		t.Fatalf("unexpected compact action response: %s", string(cReqRaw))
	}

	// Idempotent second call returns same open action (200 OK).
	cReq2Resp, cReq2Raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/compact", sComp), map[string]any{}, h.opHeaders)
	mustStatus(t, cReq2Resp, cReq2Raw, http.StatusOK)
	var compAct2 struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(cReq2Raw, &compAct2)
	if compAct2.ID != compAct.ID {
		t.Fatalf("expected idempotent compaction action %d, got %d", compAct.ID, compAct2.ID)
	}

	// Worker sweeper must NOT fail manual compaction action even after 30 minutes!
	h.clk.Advance(30 * time.Minute)
	if _, err := h.worker.RunSweeperTick(ctx); err != nil {
		t.Fatalf("RunSweeperTick: %v", err)
	}
	var stAfterSweep string
	if err := h.pool.QueryRow(ctx, `SELECT state FROM actions WHERE id = $1`, compAct.ID).Scan(&stAfterSweep); err != nil {
		t.Fatalf("query compaction state: %v", err)
	}
	if stAfterSweep != "requested" {
		t.Fatalf("sweeper must not fail open manual compaction action: got state=%q", stAfterSweep)
	}

	// Metrics drop from 100,000 -> 30,000 (< 50%): auto-observes compaction completion!
	mDropResp, mDropRaw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/sessions/metrics", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": sComp,
				"metrics": map[string]any{
					"model":        "claude-opus-4-6",
					"context_used": 30000,
					"context_max":  200000,
				},
			},
		},
	}, h.machHeaders)
	mustStatus(t, mDropResp, mDropRaw, http.StatusOK)
	var dropOut struct {
		Sessions []struct {
			SessionID           int64   `json:"session_id"`
			ObservedCompactions []int64 `json:"observed_compactions"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(mDropRaw, &dropOut); err != nil {
		t.Fatalf("decode dropOut: %v", err)
	}
	if len(dropOut.Sessions) != 1 || len(dropOut.Sessions[0].ObservedCompactions) != 1 || dropOut.Sessions[0].ObservedCompactions[0] != compAct.ID {
		t.Fatalf("expected observed_compactions=[%d], got %s", compAct.ID, string(mDropRaw))
	}
	var stAfterDrop string
	if err := h.pool.QueryRow(ctx, `SELECT state FROM actions WHERE id = $1`, compAct.ID).Scan(&stAfterDrop); err != nil {
		t.Fatalf("query compaction state after drop: %v", err)
	}
	if stAfterDrop != "done" {
		t.Fatalf("compaction state after context drop = %q, want done", stAfterDrop)
	}

	// Open a second compaction action, end the session, and verify sweeper cancels it.
	cReq3Resp, cReq3Raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/compact", sComp), map[string]any{}, h.opHeaders)
	mustStatus(t, cReq3Resp, cReq3Raw, http.StatusCreated)
	var compAct3 struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(cReq3Raw, &compAct3)

	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET ended_at = $2, end_reason = 'detached' WHERE id = $1`, sComp, h.clk.Now()); err != nil {
		t.Fatalf("end sComp: %v", err)
	}
	if _, err := h.worker.RunSweeperTick(ctx); err != nil {
		t.Fatalf("RunSweeperTick after session end: %v", err)
	}
	var stAfterEnd string
	if err := h.pool.QueryRow(ctx, `SELECT state FROM actions WHERE id = $1`, compAct3.ID).Scan(&stAfterEnd); err != nil {
		t.Fatalf("query compaction state after session end: %v", err)
	}
	if stAfterEnd != "cancelled" {
		t.Fatalf("compaction state after session end = %q, want cancelled", stAfterEnd)
	}
}
