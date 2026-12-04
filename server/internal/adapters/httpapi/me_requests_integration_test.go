package httpapi_test

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

func TestMeRequestsIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)

	clk := ports.RealClock{}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-requests")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-requests",
		Clock:      clk,
		Logger:     logger,
		Auth:       authSvc,
		Enrollment: enrSvc,
		Machines:   machSvc,
		Sessions:   sessSvc,
		Messaging:  msgSvc,
		EventBus:   bus,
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

	// 1. Setup operator account and enroll workstation machine.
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
	defer setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(setupResp.Body)
		t.Fatalf("setup status = %d, want 201 (%s)", setupResp.StatusCode, string(body))
	}
	var opCookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			opCookie = c.Name + "=" + c.Value
			break
		}
	}
	if opCookie == "" {
		t.Fatalf("missing interface cookie from setup")
	}
	opHeaders := map[string]string{
		"Cookie":            opCookie,
		"X-Agora-Interface": "1",
	}

	enr := client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "workstation",
		"account": "owner",
		"kind":    "machine",
	}, http.StatusCreated)
	userCode := enr["user_code"].(string)
	deviceCode := enr["device_code"].(string)
	client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", opHeaders, nil, http.StatusOK)

	tokRes := client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": deviceCode,
	}, http.StatusOK)
	machineToken := tokRes["token"].(string)

	// 2. Declare two sessions: sender and receiver.
	s1 := client.mustJSON(http.MethodPost, "/api/v3/sessions", map[string]string{"X-Agora-Token": machineToken}, map[string]any{
		"name":       "sender",
		"agent_type": "claude-code",
		"repo":       "demo",
		"role":       "coordinator",
	}, http.StatusOK)
	s1Code := s1["code"].(string)
	s1Headers := map[string]string{"X-Agora-Token": machineToken, "X-Agora-Session": s1Code}

	s2 := client.mustJSON(http.MethodPost, "/api/v3/sessions", map[string]string{"X-Agora-Token": machineToken}, map[string]any{
		"name":       "receiver",
		"agent_type": "claude-code",
		"repo":       "demo",
		"role":       "worker",
	}, http.StatusOK)
	s2Code := s2["code"].(string)
	s2Headers := map[string]string{"X-Agora-Token": machineToken, "X-Agora-Session": s2Code}

	// Unauthenticated request -> 401.
	client.mustJSON(http.MethodGet, "/api/v3/me/requests", nil, nil, http.StatusUnauthorized)
	// Bare machine token without session -> 403 session_required.
	client.mustJSON(http.MethodGet, "/api/v3/me/requests", map[string]string{"X-Agora-Token": machineToken}, nil, http.StatusForbidden)
	// Invalid state filter -> 422.
	client.mustJSON(http.MethodGet, "/api/v3/me/requests?state=invalid", s2Headers, nil, http.StatusUnprocessableEntity)

	// 3. Create thread with sender, receiver, and operator.
	th := client.mustJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
		"subject":      "Request parity thread",
		"participants": []string{"receiver@workstation", "owner@agora"},
	}, http.StatusCreated)
	threadID := int64(th["id"].(float64))

	// Post a request targeting receiver.
	reqMsg1 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), s1Headers, map[string]any{
		"content":    "Please verify build pipeline",
		"recipients": []string{"receiver@workstation"},
	}, http.StatusCreated)
	req1ID := int64(reqMsg1["message"].(map[string]any)["id"].(float64))

	// Post a second request targeting the human operator.
	reqMsg2 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), s1Headers, map[string]any{
		"content":    "Please approve release window",
		"recipients": []string{"owner@agora"},
	}, http.StatusCreated)
	req2ID := int64(reqMsg2["message"].(map[string]any)["id"].(float64))

	// 4. Receiver sees req1 (not req2), with thread metadata and `mine` populated.
	myReqs := client.mustJSON(http.MethodGet, "/api/v3/me/requests?state=open&limit=200", s2Headers, nil, http.StatusOK)
	items := myReqs["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("receiver open requests = %d, want 1 (%v)", len(items), items)
	}
	first := items[0].(map[string]any)
	if int64(first["id"].(float64)) != req1ID {
		t.Fatalf("item id = %v, want %d", first["id"], req1ID)
	}
	threadObj := first["thread"].(map[string]any)
	if int64(threadObj["id"].(float64)) != threadID || threadObj["subject"] != "Request parity thread" {
		t.Fatalf("unexpected thread ref: %+v", threadObj)
	}
	mineObj := first["mine"].(map[string]any)
	if mineObj["state"] != "pending" {
		t.Fatalf("mine.state = %v, want pending", mineObj["state"])
	}
	reqBlock := first["request"].(map[string]any)
	if int(reqBlock["open"].(float64)) != 1 || reqBlock["for_me"] != true {
		t.Fatalf("unexpected request block: %+v", reqBlock)
	}

	// Sender has 0 requests targeting them.
	senderReqs := client.mustJSON(http.MethodGet, "/api/v3/me/requests", s1Headers, nil, http.StatusOK)
	if len(senderReqs["items"].([]any)) != 0 {
		t.Fatalf("sender open requests = %d, want 0", len(senderReqs["items"].([]any)))
	}

	// Operator sees req2 via ActorOperator auth.
	opReqs := client.mustJSON(http.MethodGet, "/api/v3/me/requests", opHeaders, nil, http.StatusOK)
	opItems := opReqs["items"].([]any)
	if len(opItems) != 1 || int64(opItems[0].(map[string]any)["id"].(float64)) != req2ID {
		t.Fatalf("operator open requests = %v, want [%d]", opItems, req2ID)
	}

	// 5. Mark req1 done -> disappears from state=open, still returned by state=all.
	client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/status", req1ID), s2Headers, map[string]any{
		"state":  "done",
		"result": "Pipeline verified green",
	}, http.StatusOK)

	afterDoneOpen := client.mustJSON(http.MethodGet, "/api/v3/me/requests?state=open", s2Headers, nil, http.StatusOK)
	if len(afterDoneOpen["items"].([]any)) != 0 {
		t.Fatalf("receiver open requests after done = %d, want 0", len(afterDoneOpen["items"].([]any)))
	}

	afterDoneAll := client.mustJSON(http.MethodGet, "/api/v3/me/requests?state=all", s2Headers, nil, http.StatusOK)
	allItems := afterDoneAll["items"].([]any)
	if len(allItems) != 1 {
		t.Fatalf("receiver all requests after done = %d, want 1", len(allItems))
	}
	if allItems[0].(map[string]any)["mine"].(map[string]any)["state"] != "done" {
		t.Fatalf("expected mine.state=done in state=all, got %v", allItems[0].(map[string]any)["mine"])
	}
}
