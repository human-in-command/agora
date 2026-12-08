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

func TestWorkflowsBrainHandoffReturnAndIdleHTTPPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-wf")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-wf")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-wf",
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

	// Setup owner & enroll machine.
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
		"machine": "host-one",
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
	decResp, decBody := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, opHeaders)
	if decResp.StatusCode != http.StatusOK {
		t.Fatalf("approve enrollment status=%d body=%s", decResp.StatusCode, string(decBody))
	}
	tokResp, tokBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{
		"device_code": enrOut.DeviceCode,
	}, nil)
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("enroll token status=%d body=%s", tokResp.StatusCode, string(tokBody))
	}
	var tokOut struct {
		Token     string `json:"token"`
		MachineID int64  `json:"machine_id"`
	}
	_ = json.Unmarshal(tokBody, &tokOut)
	machHeaders := map[string]string{"X-Agora-Token": tokOut.Token}

	// Declare two sessions on host-one.
	declResp, declBody := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker-one",
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"repo":        "agora",
		"session_key": "wf-pred-1",
	}, machHeaders)
	if declResp.StatusCode != http.StatusCreated && declResp.StatusCode != http.StatusOK {
		t.Fatalf("declare pred status=%d body=%s", declResp.StatusCode, string(declBody))
	}
	var predOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declBody, &predOut)
	var predAgentID int64
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, predOut.SessionID).Scan(&predAgentID); err != nil {
		t.Fatalf("lookup pred agent_id: %v", err)
	}

	declResp2, declBody2 := rtJSON(t, srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker-one",
		"agent_type":  "gemini",
		"adapter":     "gemini",
		"repo":        "agora",
		"session_key": "wf-succ-2",
	}, machHeaders)
	if declResp2.StatusCode != http.StatusCreated && declResp2.StatusCode != http.StatusOK {
		t.Fatalf("declare succ status=%d body=%s", declResp2.StatusCode, string(declBody2))
	}
	var succOut struct {
		SessionID int64 `json:"session_id"`
	}
	_ = json.Unmarshal(declBody2, &succOut)

	// 1. P0-01 via HTTP: manual compaction action must never be returned by connector actions poll.
	t.Run("ConnectorActionsPollNeverClaimsCompact", func(t *testing.T) {
		var compactID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, parameters, requested_at)
			VALUES ('agora/session.compact', $1, 'operator', 'owner', 1, 'requested', '{"lane":"human"}'::jsonb, $2)
			RETURNING id
		`, predOut.SessionID, clk.now).Scan(&compactID); err != nil {
			t.Fatalf("insert compact action: %v", err)
		}

		pollResp, pollBody := rtJSON(t, srv, http.MethodGet, "/api/v3/connector/actions?wait=1", nil, machHeaders)
		if pollResp.StatusCode != http.StatusOK {
			t.Fatalf("poll actions status=%d body=%s", pollResp.StatusCode, string(pollBody))
		}
		var pollOut struct {
			Actions []map[string]any `json:"actions"`
		}
		_ = json.Unmarshal(pollBody, &pollOut)
		for _, a := range pollOut.Actions {
			if a["type"] == "agora/session.compact" {
				t.Fatalf("connector actions poll claimed compact action: %+v", a)
			}
		}
		var st string
		if err := pool.QueryRow(ctx, `SELECT state FROM actions WHERE id = $1`, compactID).Scan(&st); err != nil {
			t.Fatalf("read compact state: %v", err)
		}
		if st != "requested" {
			t.Fatalf("compact action state = %q, want 'requested'", st)
		}
	})

	// 2. P0-06: handoffToJSON emits feedback (silent), and idle metrics trigger FinishHandoffIfIdle.
	t.Run("HandoffFeedbackAndFinishOnIdleTransition", func(t *testing.T) {
		var handoffID int64
		doneAt := clk.now.Add(-15 * time.Minute)
		waitAt := clk.now.Add(-1 * time.Minute)
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, owner_user_id,
			                      successor_session_id, handoff_note, trigger_kind, requested_at, done_at, wait_ends_at)
			VALUES ($1, $2, 'done', 'operator', 'owner', $3, $4, 'handoff note', 'manual', $5, $6, $7)
			RETURNING id
		`, predOut.SessionID, predAgentID, ownerUserID, succOut.SessionID,
			clk.now.Add(-20*time.Minute), doneAt, waitAt).Scan(&handoffID); err != nil {
			t.Fatalf("insert done pending-end handoff: %v", err)
		}

		// GET /api/v3/ui/handoffs should include feedback.state == "silent".
		listResp, listBody := rtJSON(t, srv, http.MethodGet, "/api/v3/ui/handoffs", nil, opHeaders)
		if listResp.StatusCode != http.StatusOK {
			t.Fatalf("list ui handoffs status=%d body=%s", listResp.StatusCode, string(listBody))
		}
		var listOut struct {
			Handoffs []map[string]any `json:"handoffs"`
		}
		_ = json.Unmarshal(listBody, &listOut)
		foundSilent := false
		for _, h := range listOut.Handoffs {
			if int64(h["id"].(float64)) == handoffID {
				fb, _ := h["feedback"].(map[string]any)
				if fb != nil && fb["state"] == "silent" {
					foundSilent = true
				}
			}
		}
		if !foundSilent {
			t.Fatalf("expected handoff %d with feedback.state=silent in %s", handoffID, string(listBody))
		}

		// POST /api/v3/connector/sessions/metrics with in_turn=false triggers FinishHandoffIfIdle.
		inTurnFalse := false
		metResp, metBody := rtJSON(t, srv, http.MethodPut, "/api/v3/connector/sessions/metrics", map[string]any{
			"sessions": []map[string]any{
				{
					"session_id": predOut.SessionID,
					"tool":       "gemini",
					"metrics": map[string]any{
						"in_turn": inTurnFalse,
					},
				},
			},
		}, machHeaders)
		if metResp.StatusCode != http.StatusOK {
			t.Fatalf("connector metrics status=%d body=%s", metResp.StatusCode, string(metBody))
		}

		var endMode string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(end_mode, '') FROM handoffs WHERE id = $1`, handoffID).Scan(&endMode); err != nil {
			t.Fatalf("read handoff end_mode: %v", err)
		}
		if endMode == "pending" || endMode == "" {
			t.Fatalf("expected FinishHandoffIfIdle to finalize end_mode on idle transition, got %q", endMode)
		}

		// POST /api/v3/ui/handoffs/{id}/seen also emits feedback.
		seenResp, seenBody := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/handoffs/%d/seen", handoffID), map[string]any{}, opHeaders)
		if seenResp.StatusCode != http.StatusOK {
			t.Fatalf("mark seen status=%d body=%s", seenResp.StatusCode, string(seenBody))
		}
		var seenOut struct {
			Handoff map[string]any `json:"handoff"`
		}
		_ = json.Unmarshal(seenBody, &seenOut)
		fb, _ := seenOut.Handoff["feedback"].(map[string]any)
		if fb == nil || fb["state"] != "silent" {
			t.Fatalf("expected feedback.state=silent on mark seen response, got %s", string(seenBody))
		}
	})
}
