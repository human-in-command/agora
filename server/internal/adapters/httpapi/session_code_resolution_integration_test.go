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
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestSessionCodeResolutionAndPayloads covers strict #code resolution of bare
// agent handles, live-session refusals and the session_code payload fields.
func TestSessionCodeResolutionAndPayloads(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-codes")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-codes",
		Clock:         clk,
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		DB:            pool,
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
	client := &testClient{t: t, baseURL: srv.URL, http: &http.Client{Timeout: 15 * time.Second}}

	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", bytes.NewReader([]byte(`{
		"login": "owner", "email": "owner@example.test", "display_name": "Owner",
		"organization_name": "Test Org", "personal_code": "super-secret-code-1234"
	}`)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := client.http.Do(setupReq)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	setupResp.Body.Close()
	var opCookie string
	for _, ck := range setupResp.Cookies() {
		if ck.Name == "agora_interface" || ck.Name == "__Host-agora_interface" {
			opCookie = ck.Name + "=" + ck.Value
		}
	}
	if opCookie == "" {
		t.Fatal("missing interface cookie")
	}
	opHeaders := map[string]string{"Cookie": opCookie, "X-Agora-Interface": "1"}

	enr := client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "workstation", "account": "owner", "kind": "machine",
	}, http.StatusCreated)
	client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+enr["user_code"].(string)+"/approve", opHeaders, nil, http.StatusOK)
	tok := client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": enr["device_code"].(string),
	}, http.StatusOK)
	machHeaders := map[string]string{"X-Agora-Token": tok["token"].(string)}

	declare := func(name, role, cwd string) (string, map[string]string) {
		t.Helper()
		res := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": name, "agent_type": "claude-code", "repo": "demo", "role": role, "cwd": cwd,
		}, http.StatusOK)
		code := res["code"].(string)
		return code, map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": code}
	}
	callerCode, callerHeaders := declare("caller", "coordinator", "/w/caller")
	w1Code, _ := declare("worker", "reviewer", "/w/one")
	w2Code, _ := declare("worker", "builder", "/w/two")

	errText := func(body map[string]any) string {
		b, _ := json.Marshal(body)
		return string(b)
	}

	t.Run("bare handle with two live sessions is ambiguous", func(t *testing.T) {
		status, body := client.doJSON(http.MethodPost, "/api/v3/threads", callerHeaders, map[string]any{
			"subject": "ambiguous", "participants": []string{"worker@workstation"},
		})
		raw := errText(body)
		if status < 400 || !strings.Contains(raw, "ambiguous_target") {
			t.Fatalf("status=%d want ambiguous_target refusal, body=%s", status, raw)
		}
		for _, code := range []string{w1Code, w2Code} {
			if !strings.Contains(raw, "worker@workstation#"+code) {
				t.Fatalf("refusal does not list #%s: %s", code, raw)
			}
		}
	})

	t.Run("numeric suffix is an unreadable address", func(t *testing.T) {
		status, body := client.doJSON(http.MethodPost, "/api/v3/threads", callerHeaders, map[string]any{
			"subject": "numeric", "participants": []string{"worker@workstation#4935"},
		})
		raw := errText(body)
		if status < 400 || !strings.Contains(raw, "unreadable_address") || !strings.Contains(raw, "agora pulse") {
			t.Fatalf("status=%d body=%s", status, raw)
		}
	})

	th := client.mustJSON(http.MethodPost, "/api/v3/threads", callerHeaders, map[string]any{
		"subject": "strict resolution", "participants": []string{"worker@workstation#" + w1Code},
	}, http.StatusCreated)
	threadID := int64(th["id"].(float64))

	t.Run("participants expose session_code and session_role", func(t *testing.T) {
		got := client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadID), callerHeaders, nil, http.StatusOK)
		raw := errText(got)
		if !strings.Contains(raw, `"session_code":"`+w1Code+`"`) || !strings.Contains(raw, `"session_role":"reviewer"`) {
			t.Fatalf("participants lack session identity: %s", raw)
		}
	})

	t.Run("recipient outside the thread lists sibling sessions", func(t *testing.T) {
		status, body := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), callerHeaders, map[string]any{
			"content": "who?", "recipients": []string{"worker@workstation#" + w2Code},
		})
		raw := errText(body)
		if status < 400 || !strings.Contains(raw, "recipient_not_participant") || !strings.Contains(raw, "#"+w1Code) {
			t.Fatalf("status=%d body=%s", status, raw)
		}
	})

	var requestID int64
	t.Run("request status and card carry session identity", func(t *testing.T) {
		posted := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), callerHeaders, map[string]any{
			"content": "Please review", "recipients": []string{"#" + w1Code},
		}, http.StatusCreated)
		msg := posted["message"].(map[string]any)
		requestID = int64(msg["id"].(float64))
		raw := errText(msg)
		if !strings.Contains(raw, `"recipient":"worker@workstation#`+w1Code+`"`) {
			t.Fatalf("recipient not qualified with session code: %s", raw)
		}

		card := client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/requests/%d", requestID), callerHeaders, nil, http.StatusOK)
		author, ok := card["author"].(map[string]any)
		if !ok {
			t.Fatalf("author is not an identity object: %v", card["author"])
		}
		if author["handle"] != "caller@workstation" || author["session_code"] != callerCode || author["session_role"] != "coordinator" {
			t.Fatalf("unexpected author identity: %v", author)
		}
		if card["text"] != "Please review" {
			t.Fatalf("text = %v", card["text"])
		}
		wantReqText := "worker@workstation#" + w1Code + ": pending"
		if reqObj, _ := card["request"].(map[string]any); reqObj["text"] != wantReqText {
			t.Fatalf("request.text = %v, want %q", reqObj, wantReqText)
		}
	})

	t.Run("FetchUndeliveredItems reports the author session code", func(t *testing.T) {
		var agentID, sessionID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id, id FROM sessions WHERE code = $1`, w1Code).Scan(&agentID, &sessionID); err != nil {
			t.Fatalf("lookup worker session: %v", err)
		}
		items, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{AgentID: agentID, SessionID: sessionID}, 0, 0, 50)
		if err != nil {
			t.Fatalf("fetch undelivered: %v", err)
		}
		found := false
		for _, it := range items {
			if it.Kind == "message" && it.MessageID == requestID {
				found = true
				if it.AuthorCode != callerCode {
					t.Fatalf("AuthorCode = %q, want %q", it.AuthorCode, callerCode)
				}
			}
		}
		if !found {
			t.Fatalf("request message %d not delivered: %+v", requestID, items)
		}
	})

	t.Run("duplicate role is refused and #code is accepted", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `UPDATE sessions SET role = 'builder' WHERE code = $1`, w1Code); err != nil {
			t.Fatalf("duplicate role: %v", err)
		}
		status, body := client.doJSON(http.MethodPost, "/api/v3/sessions/builder/terminate", opHeaders, map[string]any{})
		raw := errText(body)
		if status != http.StatusConflict || !strings.Contains(raw, "session_ambiguous") ||
			!strings.Contains(raw, "#"+w1Code) || !strings.Contains(raw, "#"+w2Code) {
			t.Fatalf("status=%d body=%s", status, raw)
		}
		status, body = client.doJSON(http.MethodPost, "/api/v3/sessions/worker@workstation%23"+w2Code+"/terminate", opHeaders, map[string]any{})
		if strings.Contains(errText(body), "session_ambiguous") || status == http.StatusNotFound {
			t.Fatalf("qualified handle#code was not resolved: status=%d body=%s", status, errText(body))
		}
		status, body = client.doJSON(http.MethodPost, "/api/v3/sessions/%23"+w1Code+"/terminate", opHeaders, map[string]any{})
		if strings.Contains(errText(body), "session_ambiguous") || status == http.StatusNotFound {
			t.Fatalf("#code was not resolved: status=%d body=%s", status, errText(body))
		}
	})

	t.Run("single live session resolves without a broadcast row", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `UPDATE sessions SET ended_at = now(), end_reason = 'detached' WHERE code = $1`, w2Code); err != nil {
			t.Fatalf("end session: %v", err)
		}
		th2 := client.mustJSON(http.MethodPost, "/api/v3/threads", callerHeaders, map[string]any{
			"subject": "single live", "participants": []string{"worker@workstation"},
		}, http.StatusCreated)
		id2 := int64(th2["id"].(float64))
		var nullRows int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM thread_participants tp
			JOIN agents a ON a.id = tp.agent_id
			WHERE tp.thread_id = $1 AND a.name = 'worker' AND tp.session_id IS NULL
		`, id2).Scan(&nullRows); err != nil {
			t.Fatalf("count participants: %v", err)
		}
		if nullRows != 0 {
			t.Fatalf("bare handle created %d broadcast participant rows", nullRows)
		}
		var code string
		if err := pool.QueryRow(ctx, `
			SELECT s.code FROM thread_participants tp JOIN sessions s ON s.id = tp.session_id
			WHERE tp.thread_id = $1 AND s.role = 'builder'
		`, id2).Scan(&code); err != nil || code != w1Code {
			t.Fatalf("participant session = %q (err %v), want %q", code, err, w1Code)
		}

		status, body := client.doJSON(http.MethodPost, "/api/v3/threads", callerHeaders, map[string]any{
			"subject": "ended", "participants": []string{"worker@workstation#" + w2Code},
		})
		raw := errText(body)
		if status < 400 || !strings.Contains(raw, "ended") || !strings.Contains(raw, "#"+w1Code) {
			t.Fatalf("ended session refusal: status=%d body=%s", status, raw)
		}
	})

	t.Run("all-digit 5-character session code resolves by code before numeric id", func(t *testing.T) {
		numCode, _ := declare("digitworker", "digit-role", "/w/digits")
		var digitSessID int64
		if err := pool.QueryRow(ctx, `
			UPDATE sessions SET code = '23456' WHERE code = $1 RETURNING id
		`, numCode).Scan(&digitSessID); err != nil {
			t.Fatalf("assign all-digit code: %v", err)
		}
		if digitSessID == 23456 {
			t.Fatalf("unexpected collision with sequential test id")
		}

		// 1. Authenticate via X-Agora-Session with the all-digit code.
		digitHeaders := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": "23456"}
		me := client.mustJSON(http.MethodGet, "/api/v3/me", digitHeaders, nil, http.StatusOK)
		if me["code"] != "23456" || int64(me["session_id"].(float64)) != digitSessID {
			t.Fatalf("GET /me with all-digit X-Agora-Session: got %v, want code=23456 session_id=%d", me, digitSessID)
		}

		// 2. Fallback to numeric ID still works when no session has that code.
		idHeaders := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": fmt.Sprintf("%d", digitSessID)}
		meByID := client.mustJSON(http.MethodGet, "/api/v3/me", idHeaders, nil, http.StatusOK)
		if meByID["code"] != "23456" || int64(meByID["session_id"].(float64)) != digitSessID {
			t.Fatalf("GET /me with numeric session id: got %v, want code=23456 session_id=%d", meByID, digitSessID)
		}

		// 3. Path resolution (/sessions/23456/terminate) resolves by code before numeric ID.
		status, body := client.doJSON(http.MethodPost, "/api/v3/sessions/23456/terminate", opHeaders, map[string]any{})
		if status == http.StatusNotFound || strings.Contains(errText(body), "unknown_session") {
			t.Fatalf("POST /sessions/23456/terminate failed to resolve all-digit code: status=%d body=%s", status, errText(body))
		}
	})
}
