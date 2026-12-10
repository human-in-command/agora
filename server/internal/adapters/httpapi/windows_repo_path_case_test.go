package httpapi_test

import (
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
)

// TestWindowsRepoPathCaseInsensitiveLaunchPG17: an approval recorded under the
// canonical Windows key (`c:\users\…`, as the To decide banner writes it) must
// cover a repository the connector declares as `C:/Users/…`: the launch passes
// the approval check and the Machines view shows one checked row.
func TestWindowsRepoPathCaseInsensitiveLaunchPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-winpath")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-winpath")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-winpath",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     eph,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	// 1. Setup owner user and enroll machine.
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Org One",
		"personal_code":     "owner-secret-code-9999",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "agora_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	opHeaders := map[string]string{
		"Cookie":            cookieHeader,
		"X-Agora-Interface": "1",
	}

	var ownerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("lookup owner user id: %v", err)
	}

	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "alien",
		"account": "owner",
		"kind":    "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", enrResp.StatusCode, string(enrBody))
	}
	var enrOut struct {
		UserCode   string `json:"user_code"`
		DeviceCode string `json:"device_code"`
	}
	_ = json.Unmarshal(enrBody, &enrOut)
	appResp, appBody := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, opHeaders)
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", appResp.StatusCode, string(appBody))
	}
	_, tokBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{
		"device_code": enrOut.DeviceCode,
	}, nil)
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(tokBody, &tokOut)
	machHeaders := map[string]string{"X-Agora-Token": tokOut.Token}

	var machineID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'alien'`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("lookup machine id: %v", err)
	}

	// Declare an agent session on alien.
	declResp, declBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type":  "claude-code",
		"name":        "dev-agent",
		"repo":        "demo",
		"adapter":     "claude-code",
		"session_key": "sess-key-1",
	}, machHeaders)
	if declResp.StatusCode != http.StatusCreated && declResp.StatusCode != http.StatusOK {
		t.Fatalf("declare session status=%d body=%s", declResp.StatusCode, string(declBody))
	}
	var declOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declBody, &declOut)
	agentHeaders := map[string]string{
		"X-Agora-Token":   tokOut.Token,
		"X-Agora-Session": fmt.Sprintf("%d", declOut.SessionID),
	}

	resp, raw := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{{
			"tool":     "claude-code",
			"provider": "anthropic",
			"capabilities": map[string]any{
				"state": "confirmed",
				"repositories": []map[string]any{
					{"name": "alien-control", "path": "C:/Users/dev/alien-control", "source": "root"},
				},
			},
		}},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put installations status=%d body=%s", resp.StatusCode, string(raw))
	}
	resp, raw = rtJSON(t, srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
		"tools": map[string]string{"claude-code": "confirmed"},
	}, machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("confirm tool status=%d body=%s", resp.StatusCode, string(raw))
	}

	launch := map[string]any{"machine": "alien", "tool": "claude-code", "repository": "alien-control", "role": "Agent Worker", "because": "test"}
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", launch, agentHeaders)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(raw), "repository_not_approved") {
		t.Fatalf("before approval status=%d body=%s, want 403 repository_not_approved", resp.StatusCode, string(raw))
	}

	// Approve from the interface with another spelling than the declaration.
	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/ui/machines/choices", map[string]any{
		"machine_id": machineID, "kind": "repository", "key": `c:\users\dev\alien-control`, "state": "confirmed",
	}, opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", resp.StatusCode, string(raw))
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT key FROM inventory_choices WHERE machine_id = $1 AND kind = 'repository'`, machineID).Scan(&stored); err != nil {
		t.Fatalf("read stored key: %v", err)
	}
	if stored != `c:\users\dev\alien-control` {
		t.Fatalf("stored key = %q, want the canonical key", stored)
	}

	resp, raw = rtJSON(t, srv, http.MethodPost, "/api/v3/sessions/launch", launch, agentHeaders)
	if strings.Contains(string(raw), "repository_not_approved") || resp.StatusCode == http.StatusForbidden {
		t.Fatalf("after approval status=%d body=%s, want the approval check to pass", resp.StatusCode, string(raw))
	}

	resp, raw = rtJSON(t, srv, http.MethodGet, "/api/v3/machines", nil, opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("machines status=%d body=%s", resp.StatusCode, string(raw))
	}
	var view struct {
		Machines []struct {
			Machine             string `json:"machine"`
			RepositoriesToCheck int    `json:"repositories_to_check"`
			Repositories        []struct {
				Key      string `json:"key"`
				Path     string `json:"path"`
				State    string `json:"state"`
				Checked  bool   `json:"checked"`
				Declared bool   `json:"declared"`
			} `json:"repositories"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("decode machines: %v", err)
	}
	for _, m := range view.Machines {
		if m.Machine != "alien" {
			continue
		}
		if len(m.Repositories) != 1 {
			t.Fatalf("alien repositories = %+v, want one row", m.Repositories)
		}
		r := m.Repositories[0]
		if !r.Checked || !r.Declared || r.State != "confirmed" || r.Path != "C:/Users/dev/alien-control" || m.RepositoriesToCheck != 0 {
			t.Fatalf("alien row = %+v (to check %d), want one declared, confirmed row showing the declared path", r, m.RepositoriesToCheck)
		}
		return
	}
	t.Fatal("machine alien missing from /api/v3/machines")
}
