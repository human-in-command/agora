package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/goleak"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

func startConnectorTestPG(t *testing.T) (*pgxpool.Pool, *postgres.EventBus) {
	t.Helper()
	pool := testpg.NewDatabase(t)
	bus := postgres.NewEventBus(pool)
	t.Cleanup(func() { _ = bus.Close() })
	return pool, bus
}

type testClient struct {
	t       *testing.T
	baseURL string
	http    *http.Client
}

func (c *testClient) doJSON(method, path string, headers map[string]string, body any) (int, map[string]any) {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.baseURL+path, reader)
	if err != nil {
		c.t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read response %s %s: %v", method, path, err)
	}
	var out map[string]any
	if len(bytes.TrimSpace(rawResp)) > 0 {
		if err := json.Unmarshal(rawResp, &out); err != nil {
			c.t.Fatalf("unmarshal %s %s (%d): %v\nbody=%s", method, path, resp.StatusCode, err, string(rawResp))
		}
	}
	return resp.StatusCode, out
}

func (c *testClient) mustJSON(method, path string, headers map[string]string, body any, wantStatus int) map[string]any {
	c.t.Helper()
	code, out := c.doJSON(method, path, headers, body)
	if code != wantStatus {
		b, _ := json.Marshal(out)
		c.t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, code, wantStatus, string(b))
	}
	return out
}

func TestConnectorRuntimeAndCLIIntegration(t *testing.T) {
	t.Cleanup(func() {
		goleak.VerifyNone(t,
			goleak.IgnoreTopFunction("internal/poll.runtime_pollWait"),
			goleak.IgnoreTopFunction("net/http.(*persistConn).readLoop"),
			goleak.IgnoreTopFunction("net/http.(*persistConn).writeLoop"),
		)
	})

	pool, bus := startConnectorTestPG(t)

	clk := ports.RealClock{}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-runtime")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-runtime",
		Clock:         clk,
		Logger:        logger,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		EventBus:      bus,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	client := &testClient{
		t:       t,
		baseURL: srv.URL,
		http:    &http.Client{Timeout: 15 * time.Second},
	}

	// 1. Setup operator account and enroll a machine connector.
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", bytes.NewReader([]byte(`{
		"login": "owner",
		"email": "owner@example.test",
		"display_name": "Owner",
		"organization_name": "Test Org",
		"personal_code": "super-secret-code-1234"
	}`)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := client.http.Do(setupReq)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201", setupResp.StatusCode)
	}
	var opCookie string
	for _, ck := range setupResp.Cookies() {
		if ck.Name == "agora_interface" {
			opCookie = ck.Name + "=" + ck.Value
		}
	}
	setupResp.Body.Close()
	if opCookie == "" {
		t.Fatal("missing agora_interface cookie")
	}

	enr := client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "workstation",
		"account": "owner",
		"kind":    "machine",
	}, http.StatusCreated)
	userCode := enr["user_code"].(string)
	deviceCode := enr["device_code"].(string)

	opHeaders := map[string]string{
		"Cookie":            opCookie,
		"X-Agora-Interface": "1",
	}
	client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", opHeaders, map[string]any{}, http.StatusOK)
	tokResp := client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": deviceCode,
	}, http.StatusOK)
	machToken := tokResp["token"].(string)
	machHeaders := map[string]string{"X-Agora-Token": machToken}

	// Fetch machine ID.
	var machineID, userID, teamID int64
	if err := pool.QueryRow(context.Background(), `SELECT id, owner_user_id FROM machines WHERE name = 'workstation'`).Scan(&machineID, &userID); err != nil {
		t.Fatalf("lookup machine: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `SELECT id FROM teams LIMIT 1`).Scan(&teamID); err != nil {
		t.Fatalf("lookup team: %v", err)
	}

	// 2. Declare two sessions (sender & receiver).
	s1Resp := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"agent_type": "gemini",
		"adapter":    "gemini",
		"name":       "sender",
		"repo":       "agora",
		"cwd":        "/workspace/agora",
		"wake_mode":  "push",
	}, http.StatusOK)
	s1ID := int64(s1Resp["session_id"].(float64))
	s1Code := s1Resp["code"].(string)
	s1Headers := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": strconv.FormatInt(s1ID, 10),
	}

	s2Resp := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"agent_type": "claude-code",
		"adapter":    "claude-code",
		"name":       "receiver",
		"repo":       "agora",
		"cwd":        "/workspace/agora",
		"wake_mode":  "push",
	}, http.StatusOK)
	s2ID := int64(s2Resp["session_id"].(float64))
	s2Code := s2Resp["code"].(string)
	s2Headers := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": strconv.FormatInt(s2ID, 10),
	}

	// Create a thread with both sessions.
	thResp := client.mustJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
		"subject":      "Connector delivery E2E",
		"participants": []string{"receiver@workstation"},
	}, http.StatusCreated)
	threadID := int64(thResp["id"].(float64))

	// 3. Claim delivery for s2, test long-poll wakeup on new message, then ack and verify no redelivery!
	t.Run("E2E_Wait_Wakeup_And_Ack", func(t *testing.T) {
		// Polling before claiming rejects with not_claimed.
		pre := client.mustJSON(http.MethodPost, "/api/v3/connector/wait", machHeaders, map[string]any{
			"wait": 0,
			"sessions": []map[string]any{
				{"session_id": s2ID, "listening": true, "state": "alive_idle"},
			},
		}, http.StatusOK)
		rej := pre["rejected"].([]any)
		if len(rej) != 1 || rej[0].(map[string]any)["code"] != "not_claimed" {
			t.Fatalf("expected not_claimed rejection before claim, got %v", rej)
		}

		// Claim delivery.
		claim := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", s2ID), machHeaders, map[string]any{
			"deliverer": "connector",
		}, http.StatusOK)
		if claim["deliverer"] != "connector" {
			t.Fatalf("unexpected claim response: %v", claim)
		}

		// Drain and ack initial thread-open / invitation items so the next wait blocks until a new message arrives.
		initPoll := client.mustJSON(http.MethodPost, "/api/v3/connector/wait", machHeaders, map[string]any{
			"wait": 0,
			"sessions": []map[string]any{
				{"session_id": s2ID, "listening": true, "state": "alive_idle"},
			},
		}, http.StatusOK)
		if initPages := initPoll["sessions"].([]any); len(initPages) > 0 {
			initItems := initPages[0].(map[string]any)["items"].([]any)
			if len(initItems) > 0 {
				lastCur := initItems[len(initItems)-1].(map[string]any)["cursor"].(string)
				client.mustJSON(http.MethodPost, "/api/v3/connector/acks", machHeaders, map[string]any{
					"acks": []map[string]any{{"session_id": s2ID, "up_to": lastCur}},
				}, http.StatusOK)
			}
		}

		// Start concurrent long-poll for s2.
		type waitRes struct {
			status int
			body   map[string]any
			dur    time.Duration
		}
		waitCh := make(chan waitRes, 1)
		go func() {
			start := time.Now()
			st, b := client.doJSON(http.MethodPost, "/api/v3/connector/wait", machHeaders, map[string]any{
				"wait": 8,
				"sessions": []map[string]any{
					{"session_id": s2ID, "listening": true, "state": "alive_idle"},
				},
			})
			waitCh <- waitRes{status: st, body: b, dur: time.Since(start)}
		}()

		// Give the long-poll a brief moment to subscribe on EventBus, then post a message from s1.
		time.Sleep(150 * time.Millisecond)
		posted := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Hello receiver via real PG EventBus!",
		}, http.StatusCreated)
		postedMsgID := int64(posted["message"].(map[string]any)["id"].(float64))

		wr := <-waitCh
		if wr.status != http.StatusOK {
			t.Fatalf("wait status = %d, want 200", wr.status)
		}
		if wr.dur > 4*time.Second {
			t.Fatalf("wait took %v, expected immediate wakeup", wr.dur)
		}
		pages := wr.body["sessions"].([]any)
		if len(pages) != 1 {
			t.Fatalf("expected 1 session page, got %v", pages)
		}
		items := pages[0].(map[string]any)["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("expected delivered items, got empty list")
		}
		var deliveredCursor string
		foundMsg := false
		for _, rawIt := range items {
			it := rawIt.(map[string]any)
			deliveredCursor = it["cursor"].(string)
			if it["kind"] == "message" {
				m := it["message"].(map[string]any)
				if int64(m["id"].(float64)) == postedMsgID {
					foundMsg = true
				}
			}
		}
		if !foundMsg {
			t.Fatalf("posted message %d not found in delivered items: %v", postedMsgID, items)
		}

		// Ack the cursor.
		ackResp := client.mustJSON(http.MethodPost, "/api/v3/connector/acks", machHeaders, map[string]any{
			"acks": []map[string]any{
				{"session_id": s2ID, "up_to": deliveredCursor},
			},
		}, http.StatusOK)
		ackItems := ackResp["acks"].([]any)
		if len(ackItems) != 1 || ackItems[0].(map[string]any)["taken"] != true {
			t.Fatalf("unexpected ack response: %v", ackResp)
		}

		// Poll again with wait=0: message must NOT be redelivered!
		afterAck := client.mustJSON(http.MethodPost, "/api/v3/connector/wait", machHeaders, map[string]any{
			"wait": 0,
			"sessions": []map[string]any{
				{"session_id": s2ID, "listening": true, "state": "alive_idle"},
			},
		}, http.StatusOK)
		if len(afterAck["sessions"].([]any)) != 0 {
			t.Fatalf("expected 0 items after ack, got %v", afterAck["sessions"])
		}

		// Test pending / delivered turn wait.
		pend := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/pending", s2ID), machHeaders, map[string]any{
			"message_ids": []int64{postedMsgID},
			"since":       time.Now().UTC().Format(time.RFC3339),
		}, http.StatusOK)
		lineID := int64(pend["line_id"].(float64))
		if lineID <= 0 {
			t.Fatalf("expected positive line_id, got %v", pend)
		}
		deliv := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/pending/%d/delivered", s2ID, lineID), machHeaders, map[string]any{}, http.StatusOK)
		if deliv["ok"] != true || deliv["placed"] != true {
			t.Fatalf("unexpected pending delivered response: %v", deliv)
		}

		// Test served welcome persistence.
		wel := client.mustJSON(http.MethodPut, fmt.Sprintf("/api/v3/connector/sessions/%d/welcome", s2ID), machHeaders, map[string]any{
			"tool":           "claude-code",
			"source":         "startup",
			"body":           "Welcome to Agora",
			"characters":     16,
			"bytes":          16,
			"max_characters": 10000,
			"max_bytes":      10000,
			"short":          false,
		}, http.StatusOK)
		if int64(wel["session_id"].(float64)) != s2ID {
			t.Fatalf("unexpected served welcome response: %v", wel)
		}

		// Test repository end-check (at-most-once). The session must work in a tracked repository.
		if _, err := pool.Exec(context.Background(), `
			WITH rep AS (
				INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, created_at, updated_at)
				VALUES ($1, 'forge.example/owner/agora', 'agora', 'active', now(), now())
				RETURNING id
			)
			UPDATE sessions SET repository_id = (SELECT id FROM rep) WHERE id = $2
		`, userID, s2ID); err != nil {
			t.Fatalf("link session to tracked repository: %v", err)
		}
		ec1 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/repository-end-check", s2ID), machHeaders, map[string]any{
			"merged_on_main": true,
			"main_branch":    "main",
			"commits_count":  2,
			"command_access": true,
		}, http.StatusOK)
		if ec1["ask"] != true || ec1["question"] == nil {
			t.Fatalf("expected ask=true on first end-check, got %v", ec1)
		}
		ec2 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/repository-end-check", s2ID), machHeaders, map[string]any{
			"merged_on_main": true,
			"main_branch":    "main",
			"commits_count":  2,
			"command_access": true,
		}, http.StatusOK)
		if ec2["ask"] != false {
			t.Fatalf("expected ask=false on second end-check, got %v", ec2)
		}

		// Release delivery.
		relCode, _ := client.doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", s2ID), machHeaders, nil)
		if relCode != http.StatusNoContent {
			t.Fatalf("release delivery status = %d, want 204", relCode)
		}
	})

	// 4. Config, folders, choices, metrics + auto-successor, activity, tool-accounts, tool-connections.
	t.Run("Config_Metrics_Accounts_Connections", func(t *testing.T) {
		client.mustJSON(http.MethodPut, "/api/v3/connector/choices", machHeaders, map[string]any{
			"tools":        map[string]string{"gemini": "confirmed", "claude-code": "confirmed"},
			"roots":        map[string]string{"/workspace": "confirmed"},
			"repositories": map[string]string{"/workspace/agora": "confirmed"},
		}, http.StatusOK)

		cfg := client.mustJSON(http.MethodGet, "/api/v3/connector/config", machHeaders, nil, http.StatusOK)
		toolsMap := cfg["tools"].(map[string]any)
		if toolsMap["gemini"] != "confirmed" {
			t.Fatalf("expected gemini confirmed in config, got %v", cfg)
		}
		folders := client.mustJSON(http.MethodGet, "/api/v3/connector/folders", machHeaders, nil, http.StatusOK)
		if len(folders["folders"].([]any)) == 0 {
			t.Fatalf("expected non-empty machine folders, got %v", folders)
		}

		// Enable auto-successor on user and seed a spawn action for s1ID so it qualifies for automatic handoff.
		if _, err := pool.Exec(context.Background(), `UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1`, userID); err != nil {
			t.Fatalf("enable auto_successor: %v", err)
		}
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES (
				'agora/host.session.spawn', $1, 'human', 'owner',
				1, 'done', jsonb_build_object('machine_id', $2::bigint), jsonb_build_object('session_id', $1::bigint), now()
			)
		`, s1ID, machineID); err != nil {
			t.Fatalf("seed spawn action for s1ID: %v", err)
		}
		met := client.mustJSON(http.MethodPut, "/api/v3/connector/sessions/metrics", machHeaders, map[string]any{
			"sessions": []map[string]any{
				{
					"session_id": s1ID,
					"tool":       "gemini",
					"version":    "1.2.3",
					"metrics": map[string]any{
						"model":        "gemini-4-neon",
						"context_used": 250000,
						"context_max":  1000000,
						"nature":       "fill",
						"state":        "ok",
					},
				},
			},
		}, http.StatusOK)
		mSessions := met["sessions"].([]any)
		if len(mSessions) != 1 || mSessions[0].(map[string]any)["taken"] != true || mSessions[0].(map[string]any)["auto_handoff_triggered"] != true {
			t.Fatalf("expected auto_handoff_triggered=true, got %v", met)
		}

		// Push activity.
		act := client.mustJSON(http.MethodPut, "/api/v3/connector/activity", machHeaders, map[string]any{
			"sessions": []map[string]any{
				{
					"session_id": s1ID,
					"activity":   map[string]any{"state": "working", "detail": "testing"},
					"tokens":     map[string]any{"input": 1000, "output": 500, "cache_read": 200, "cache_write": 50, "requests": 3},
				},
			},
		}, http.StatusOK)
		if act["sessions"].([]any)[0].(map[string]any)["taken"] != true {
			t.Fatalf("unexpected activity response: %v", act)
		}

		// Push tool accounts with quotas.
		ta := client.mustJSON(http.MethodPut, "/api/v3/connector/tool-accounts", machHeaders, map[string]any{
			"tool_accounts": []map[string]any{
				{
					"provider":    "google",
					"label":       "Google Pro",
					"type":        "subscription",
					"identifier":  "google:acct-123",
					"reliability": "official",
					"quotas": []map[string]any{
						{"scope": "", "window": "5h", "utilization": 32.5},
					},
				},
			},
		}, http.StatusOK)
		taList := ta["tool_accounts"].([]any)
		if len(taList) != 1 || taList[0].(map[string]any)["next_read_at"] == "" {
			t.Fatalf("unexpected tool-accounts response: %v", ta)
		}

		// Push tool connections.
		tc := client.mustJSON(http.MethodPut, "/api/v3/connector/tool-connections", machHeaders, map[string]any{
			"tool_connections": []map[string]any{
				{"tool": "gemini", "state": "connected", "reconnect": true},
			},
		}, http.StatusOK)
		if tc["ok"] != true {
			t.Fatalf("unexpected tool-connections response: %v", tc)
		}
	})

	// 5. Permissions long-poll & Reconnect long-poll.
	t.Run("Permissions_And_Reconnect_LongPoll", func(t *testing.T) {
		permID := "perm-test-1"
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machHeaders, map[string]any{
			"session_id":   s1ID,
			"request_id":   permID,
			"type":         "tool",
			"tool":         "bash",
			"input":        map[string]any{"cmd": "ls"},
			"input_sha256": "abc123",
			"options":      []string{"allow", "deny"},
			"expires_on":   time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339),
		}, http.StatusOK)

		type pollRes struct {
			code int
			body map[string]any
		}
		ansCh := make(chan pollRes, 1)
		go func() {
			code, body := client.doJSON(http.MethodGet, "/api/v3/connector/permissions/"+permID+"/answer?wait=8", machHeaders, nil)
			ansCh <- pollRes{code: code, body: body}
		}()
		time.Sleep(150 * time.Millisecond)
		client.mustJSON(http.MethodPost, "/api/v3/ui/permissions/"+permID+"/answer", opHeaders, map[string]any{
			"decision":     "allow",
			"reason":       "approved in test",
			"input_sha256": "abc123",
		}, http.StatusOK)

		ansRes := <-ansCh
		if ansRes.code != http.StatusOK {
			t.Fatalf("permission answer status = %d, want 200, body = %v", ansRes.code, ansRes.body)
		}
		ans := ansRes.body
		if ans["state"] != "allowed" || ans["decision"] != "allow" {
			t.Fatalf("unexpected permission answer: %v", ans)
		}

		// Also test DELETE permission.
		delCode, _ := client.doJSON(http.MethodDelete, "/api/v3/connector/permissions/"+permID+"?reason=expired", machHeaders, nil)
		if delCode != http.StatusNoContent {
			t.Fatalf("delete permission status = %d, want 204", delCode)
		}

		// Reconnect long-poll.
		rcCh := make(chan pollRes, 1)
		go func() {
			code, body := client.doJSON(http.MethodGet, "/api/v3/connector/reconnect?wait=8", machHeaders, nil)
			rcCh <- pollRes{code: code, body: body}
		}()
		time.Sleep(150 * time.Millisecond)
		started := client.mustJSON(http.MethodPost, "/api/v3/ui/reconnect", opHeaders, map[string]any{
			"machine_id": machineID,
			"tool":       "claude-code",
		}, http.StatusCreated)
		flowID := started["flow"].(map[string]any)["id"].(string)

		rcRes := <-rcCh
		if rcRes.code != http.StatusOK {
			t.Fatalf("reconnect poll status = %d, want 200, body = %v", rcRes.code, rcRes.body)
		}
		rc := rcRes.body
		flow := rc["flow"].(map[string]any)
		if flow["id"] != flowID || flow["step"] != "request" {
			t.Fatalf("unexpected reconnect poll result: %v", rc)
		}
		client.mustJSON(http.MethodPost, "/api/v3/connector/reconnect/"+flowID, machHeaders, map[string]any{
			"step":          "link",
			"url":           "https://claude.ai/oauth/authorize",
			"awaiting_code": false,
		}, http.StatusOK)
		doneFlow := client.mustJSON(http.MethodPost, "/api/v3/connector/reconnect/"+flowID, machHeaders, map[string]any{
			"step":    "done",
			"message": "reconnected",
		}, http.StatusOK)
		if doneFlow["flow"].(map[string]any)["step"] != "done" {
			t.Fatalf("unexpected reconnect done result: %v", doneFlow)
		}
	})

	// 6. Critical agent CLI routes: role, effort, handoff-note, breadcrumbs, leave, remove, withdraw, take/release, action terminate.
	t.Run("CLI_Routes", func(t *testing.T) {
		// PATCH session (role).
		patched := client.mustJSON(http.MethodPatch, fmt.Sprintf("/api/v3/sessions/%d", s1ID), s1Headers, map[string]any{
			"role": "Lead Builder",
		}, http.StatusOK)
		if patched["role"] != "Lead Builder" {
			t.Fatalf("expected role Lead Builder, got %v", patched)
		}

		// POST session effort.
		eff := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/effort", s1ID), s1Headers, map[string]any{
			"reasoning": "high",
		}, http.StatusOK)
		if eff["reasoning"] != "high" || int64(eff["action_id"].(float64)) <= 0 {
			t.Fatalf("unexpected effort response: %v", eff)
		}
		// The effort is the session's once the machine confirmed it, not before.
		reasoningOf := func() string {
			var got string
			if err := pool.QueryRow(context.Background(), `SELECT COALESCE(reasoning, '') FROM sessions WHERE id = $1`, s1ID).Scan(&got); err != nil {
				t.Fatalf("read session reasoning: %v", err)
			}
			return got
		}
		before := reasoningOf()
		report := func(act map[string]any, state string) {
			client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", int64(act["action_id"].(float64))), machHeaders,
				map[string]any{"state": state}, http.StatusOK)
		}
		refused := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/effort", s1ID), s1Headers, map[string]any{
			"reasoning": "refused-level",
		}, http.StatusOK)
		report(refused, "rejected")
		if got := reasoningOf(); got != before {
			t.Fatalf("a refused effort must leave %q, got %q", before, got)
		}
		confirmed := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/effort", s1ID), s1Headers, map[string]any{
			"reasoning": "confirmed-level",
		}, http.StatusOK)
		if got := reasoningOf(); got != before {
			t.Fatalf("an unconfirmed effort must leave %q, got %q", before, got)
		}
		report(confirmed, "done")
		if got := reasoningOf(); got != "confirmed-level" {
			t.Fatalf("a confirmed effort must be recorded, got %q", got)
		}

		// POST handoff-note (uses the auto-handoff triggered on s1 above!).
		hn := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoff-note", s1ID), s1Headers, map[string]any{
			"note": "Here is the complete handoff context for my successor.",
		}, http.StatusOK)
		if hn["handoff"].(map[string]any)["state"] != "launch" {
			t.Fatalf("expected handoff state=launch after note deposit, got %v", hn)
		}

		// POST breadcrumbs.
		bc := client.mustJSON(http.MethodPost, "/api/v3/breadcrumbs", s1Headers, map[string]any{
			"to":        "receiver@workstation#" + s2Code,
			"thread_id": threadID,
			"line":      "Please check the latest update.",
		}, http.StatusCreated)
		if bc["kind"] != "signal" || int64(bc["id"].(float64)) <= 0 {
			t.Fatalf("unexpected breadcrumb response: %v", bc)
		}

		// POST request + withdraw.
		reqMsg := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), s1Headers, map[string]any{
			"content":    "Please review this PR",
			"recipients": []string{"receiver@workstation"},
		}, http.StatusCreated)
		reqMsgID := int64(reqMsg["message"].(map[string]any)["id"].(float64))
		wd := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/withdraw", reqMsgID), s1Headers, map[string]any{
			"reason": "No longer needed",
		}, http.StatusOK)
		if int64(wd["request_id"].(float64)) != reqMsgID {
			t.Fatalf("unexpected withdraw response: %v", wd)
		}

		// Announcement take & release. A withdrawn request can no longer be
		// taken, so the announcement is a fresh, open request.
		annMsg := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), s1Headers, map[string]any{
			"content":    "Who can review this too?",
			"recipients": []string{"receiver@workstation"},
		}, http.StatusCreated)
		annMsgID := int64(annMsg["message"].(map[string]any)["id"].(float64))
		if _, err := pool.Exec(context.Background(), `INSERT INTO announcements (message_id, team_id) VALUES ($1, $2)`, annMsgID, teamID); err != nil {
			t.Fatalf("insert announcement: %v", err)
		}
		taken := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/take", annMsgID), s2Headers, map[string]any{}, http.StatusOK)
		if taken["announcement"].(map[string]any)["state"] != "taken" {
			t.Fatalf("unexpected take response: %v", taken)
		}
		// Second take must conflict (409).
		dupCode, _ := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/take", annMsgID), s1Headers, map[string]any{})
		if dupCode != http.StatusConflict {
			t.Fatalf("expected 409 on duplicate take, got %d", dupCode)
		}
		rel := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/release", annMsgID), s2Headers, map[string]any{}, http.StatusOK)
		if rel["announcement"].(map[string]any)["state"] != "open" {
			t.Fatalf("unexpected release response: %v", rel)
		}

		// Leave thread (s2 leaves), then invite s2 back and remove via participants/removal.
		leave := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/leave", threadID), s2Headers, map[string]any{
			"reason": "Done with my part",
		}, http.StatusOK)
		if leave["removed"] != "receiver@workstation" {
			t.Fatalf("unexpected leave response: %v", leave)
		}
		client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", threadID), s1Headers, map[string]any{
			"agent": "receiver@workstation",
		}, http.StatusCreated)
		rem := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants/removal", threadID), s1Headers, map[string]any{
			"agent": "receiver@workstation",
		}, http.StatusOK)
		if rem["removed"] != "receiver@workstation" {
			t.Fatalf("unexpected removal response: %v", rem)
		}

		// The take opened a team thread between the two sessions: out of it, s1 launches again.
		if _, err := pool.Exec(context.Background(), `
			DELETE FROM thread_participants tp USING threads t
			WHERE t.id = tp.thread_id AND t.scope = 'team' AND tp.session_id = $1
		`, s1ID); err != nil {
			t.Fatalf("leave the team thread: %v", err)
		}

		// Launch action + POST /api/v3/actions/{action_id}/terminate.
		launchResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", threadID), s1Headers, map[string]any{
			"machine": "workstation",
			"tool":    "gemini",
			"because": "test",
			"role":    "helper",
		}, http.StatusCreated)
		launchActionID := int64(launchResp["action"].(map[string]any)["id"].(float64))
		termResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/actions/%d/terminate", launchActionID), s1Headers, map[string]any{
			"reason": "no longer needed",
		}, http.StatusAccepted)
		if int64(termResp["launch"].(float64)) != launchActionID {
			t.Fatalf("unexpected terminate launch response: %v", termResp)
		}

		// DELETE /api/v3/sessions/{id} closes session cleanly.
		delSess := client.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v3/sessions/%d", s2ID), s2Headers, map[string]any{
			"reason": "detached",
		}, http.StatusOK)
		if delSess["end_reason"] != "detached" || delSess["ended_at"] == nil {
			t.Fatalf("unexpected delete session response: %v", delSess)
		}
		_ = s1Code
	})

	// 7. Regression tests for connector wire contract, reserved model guard, and multi-tenant isolation.
	t.Run("Connector_Wire_And_Security_Regressions", func(t *testing.T) {
		ctx := context.Background()
		// 7a. Agent session requesting rank-50 max model claude-fable-5-2 is refused
		// with 409 human_approval_required without a cited approval; human operator is allowed.
		fableCode, fableBody := client.doJSON(http.MethodPost, "/api/v3/sessions/launch", s1Headers, map[string]any{
			"machine": "workstation",
			"tool":    "claude-code",
			"model":   "claude-fable-5-2",
			"because": "test",
			"repo":    "agora",
			"brief":   "top-tier model request",
		})
		if fableCode != http.StatusConflict || fableBody["error"] != "human_approval_required" {
			t.Fatalf("expected 409 human_approval_required for agent requesting claude-fable-5-2, got %d (%v)", fableCode, fableBody)
		}
		opFableCode, opFableBody := client.doJSON(http.MethodPost, "/api/v3/sessions/launch", opHeaders, map[string]any{
			"machine": "workstation",
			"tool":    "claude-code",
			"model":   "claude-fable-5-2",
			"repo":    "agora",
			"brief":   "human operator top-tier model request",
		})
		if opFableCode != http.StatusCreated && opFableCode != http.StatusOK {
			t.Fatalf("expected 200/201 for operator requesting claude-fable-5-2, got %d (%v)", opFableCode, opFableBody)
		}

		// 7b. Connector action result accepts wire fields status/detail/data (and maps unsupported -> rejected).
		launchRes := client.mustJSON(http.MethodPost, "/api/v3/sessions/launch", opHeaders, map[string]any{
			"machine": "workstation",
			"tool":    "claude-code",
			"repo":    "agora",
			"cwd":     "/tmp/agora-repo",
			"brief":   "wire contract check",
		}, http.StatusCreated)
		actID := int64(launchRes["action_id"].(float64))
		actObj := launchRes["action"].(map[string]any)
		if actObj["type"] != "agora/host.session.spawn" {
			t.Fatalf("expected canonical action type agora/host.session.spawn, got %v", actObj["type"])
		}
		params := actObj["parameters"].(map[string]any)
		if params["repository"] != "agora" || params["folder"] != "/tmp/agora-repo" || params["instruction"] != "wire contract check" {
			t.Fatalf("expected connector launch params (repository/folder/instruction), got %v", params)
		}

		resWire := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", actID), machHeaders, map[string]any{
			"status": "done",
			"detail": "job 77",
			"data":   map[string]any{"job": "77", "via": "socket"},
		}, http.StatusOK)
		if resWire["action"].(map[string]any)["state"] != "done" {
			t.Fatalf("expected action state=done from status/detail/data wire payload, got %v", resWire)
		}

		// 7c. Out-of-credit accepts resumes_at alias.
		resumesAt := time.Now().UTC().Add(3 * time.Hour).Format(time.RFC3339)
		ooc := client.mustJSON(http.MethodPost, "/api/v3/connector/out-of-credit", machHeaders, map[string]any{
			"provider":   "anthropic",
			"window":     "5h",
			"resumes_at": resumesAt,
			"detail":     "429 rate limited",
		}, http.StatusOK)
		if ooc["recorded"] != true {
			t.Fatalf("expected out-of-credit recorded=true, got %v", ooc)
		}

		// 7d. Installations accepts connector present/missing/models payload.
		instResp := client.mustJSON(http.MethodPut, "/api/v3/connector/installations", machHeaders, map[string]any{
			"installations": []map[string]any{
				{
					"tool":    "claude-code",
					"version": "2.1.0",
					"present": map[string]any{"agora/host.session.spawn": map[string]any{"via": "cli"}},
					"missing": map[string]any{},
					"models":  []any{"claude-sonnet-5-5"},
				},
			},
		}, http.StatusOK)
		instItems := instResp["installations"].([]any)
		if len(instItems) != 1 || instItems[0].(map[string]any)["capabilities"] == nil {
			t.Fatalf("expected installation capabilities populated from present/missing/models, got %v", instResp)
		}

		// 7e. Multi-tenant isolation: create a second non-admin user and verify 403 on foreign permission & reconnect.
		otherUser, err := authRepo.CreateUser(ctx, domain.User{
			Login:         "other_op",
			DisplayName:   "Other Operator",
			Email:         "other_op@example.test",
			PlatformAdmin: false,
			State:         "active",
		})
		if err != nil {
			t.Fatalf("create second user: %v", err)
		}
		otherCookie := "other-ui-cookie-token-value-1234567890"
		if err := authRepo.CreateUISession(ctx, domain.UISession{
			TokenHash: app.SHA256Hex(otherCookie),
			UserID:    otherUser.ID,
			CreatedAt: time.Now().UTC(),
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		}); err != nil {
			t.Fatalf("create second ui session: %v", err)
		}
		otherUIHeaders := map[string]string{
			"Cookie":            "agora_interface=" + otherCookie,
			"X-Agora-Interface": "1",
		}

		// Foreign operator cannot decide permission request.
		client.mustJSON(http.MethodPut, "/api/v3/connector/permissions", machHeaders, map[string]any{
			"session_id": s1ID,
			"request_id": "perm-iso-1",
			"type":       "tool",
			"tool":       "Bash",
			"expires_on": time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339),
		}, http.StatusOK)
		permForbCode, _ := client.doJSON(http.MethodPost, "/api/v3/ui/permissions/perm-iso-1/answer", otherUIHeaders, map[string]any{
			"decision": "allow",
		})
		if permForbCode != http.StatusNotFound {
			t.Fatalf("expected 404 for foreign operator deciding permission, got %d", permForbCode)
		}
		// Clean up open permission.
		client.mustJSON(http.MethodDelete, "/api/v3/connector/permissions/perm-iso-1?reason=cancelled", machHeaders, nil, http.StatusNoContent)

		// Foreign operator cannot start reconnect on another user's machine.
		var machID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE name = 'workstation' LIMIT 1`).Scan(&machID); err != nil {
			t.Fatalf("lookup workstation id: %v", err)
		}
		rcForbCode, _ := client.doJSON(http.MethodPost, "/api/v3/ui/reconnect", otherUIHeaders, map[string]any{
			"machine_id": machID,
			"tool":       "claude-code",
		})
		if rcForbCode != http.StatusForbidden {
			t.Fatalf("expected 403 for foreign operator starting reconnect, got %d", rcForbCode)
		}
	})

	// 8. Token rotation (last, since it rotates machToken).
	t.Run("Token_Rotation", func(t *testing.T) {
		ctx := context.Background()
		noRot := client.mustJSON(http.MethodPost, "/api/v3/connector/rotation", machHeaders, map[string]any{}, http.StatusOK)
		if noRot["renewed"] != false {
			t.Fatalf("expected renewed=false for fresh token, got %v", noRot)
		}

		rot := client.mustJSON(http.MethodPost, "/api/v3/connector/rotation", machHeaders, map[string]any{"force": true}, http.StatusOK)
		if rot["renewed"] != true {
			t.Fatalf("expected renewed=true on forced rotation, got %v", rot)
		}
		newToken := rot["token"].(string)
		if !strings.HasPrefix(newToken, "agora2-") || newToken == machToken {
			t.Fatalf("unexpected rotated token: %q", newToken)
		}

		// During the rotation overlap grace window, both old and new tokens must succeed (200).
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", machHeaders, nil, http.StatusOK)
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", map[string]string{"X-Agora-Token": newToken}, nil, http.StatusOK)

		// Once the grace window has elapsed, the old rotated token must be rejected (401).
		if _, err := pool.Exec(ctx, `UPDATE machine_tokens SET revoked_at = now() - interval '6 minutes' WHERE token_hash = $1`, app.SHA256Hex(machToken)); err != nil {
			t.Fatalf("age rotated token: %v", err)
		}
		oldCode, _ := client.doJSON(http.MethodGet, "/api/v3/connector/config", machHeaders, nil)
		if oldCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for expired rotated token, got %d", oldCode)
		}
		client.mustJSON(http.MethodGet, "/api/v3/connector/config", map[string]string{"X-Agora-Token": newToken}, nil, http.StatusOK)
	})
}
