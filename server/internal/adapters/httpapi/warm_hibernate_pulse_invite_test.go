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
	"agora/server/internal/domain"
)

// TestWarmHibernatePulseVisibilityAndInviteWakePG17 verifies end-to-end on
// real PostgreSQL 17 that:
//  1. GET /api/v3/pulse includes warm-hibernated sessions with
//     state="hibernated", hibernated=true, handoff.state="hibernated", and
//     does not count them in sessions_ended or machine listening counts. The
//     session slept in an open thread; one that sleeps in none leaves the pulse
//     (#1000), which is why only the first agent is expected there.
//  2. POST /api/v3/threads with a hibernated session code resolves it (instead
//     of returning 409 session_ended) and wakes the hibernated handoff.
//  3. POST /api/v3/threads/{id}/participants targeting a bare agent@machine
//     handle with one hibernated session resolves to that session (instead of
//     creating an offline invitation) and wakes the hibernated handoff.
//  4. Truly ended sessions without a hibernated handoff still fail with
//     409 session_ended.
func TestWarmHibernatePulseVisibilityAndInviteWakePG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-hib-pulse")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)
	uiSvc := app.NewUIService(uiRepo, clk, "test-hib-pulse")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-hib-pulse",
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

	setupResp, _ := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "hibp",
		"email":             "hibp@example.test",
		"display_name":      "Hibernate Pulse Owner",
		"organization_name": "Org HibPulse",
		"personal_code":     "hibp-secret-code-9999",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d", setupResp.StatusCode)
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "odea_interface") {
			cookieHeader = c.Name + "=" + c.Value
		}
	}
	uiHeaders := map[string]string{
		"X-Agora-Interface": "1",
		"Cookie":            cookieHeader,
	}

	var ownerID, machineID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'hibp'`).Scan(&ownerID); err != nil {
		t.Fatalf("load owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hibp-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:hibp-sub')
		RETURNING id
	`, ownerID).Scan(&toolAccountID); err != nil {
		t.Fatalf("seed tool account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO installations (machine_id, tool, version, tool_account_id, compat_status)
		VALUES ($1, 'claude-code', '1.0.0', $2, 'supported')
		RETURNING id
	`, machineID, toolAccountID).Scan(&instID); err != nil {
		t.Fatalf("seed installation: %v", err)
	}

	seedAgent := func(name string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			VALUES ($1, 'claude-code', $2, 'example/repo')
			RETURNING id
		`, machineID, name).Scan(&id); err != nil {
			t.Fatalf("seed agent %s: %v", name, err)
		}
		return id
	}
	worker1ID := seedAgent("hibp-worker1")
	worker2ID := seedAgent("hibp-worker2")
	endedAgentID := seedAgent("hibp-ended")

	seedHibernated := func(agentID int64, code, role string) (sessID, handoffID int64) {
		startedAt := clk.Now().UTC().Add(-2 * time.Hour)
		endedAt := clk.Now().UTC().Add(-10 * time.Minute)
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (
				agent_id, code, role, session_key, adapter, wake_mode,
				started_at, last_seen_at, ended_at, end_reason,
				cwd, installation_id, tool_account_id
			) VALUES ($1, $2, $3, $4, 'claude-code', 'push', $5, $6, $6, 'detached', '/work/example-repo', $7, $8)
			RETURNING id
		`, agentID, code, role, "sk-"+code, startedAt, endedAt, instID, toolAccountID).Scan(&sessID); err != nil {
			t.Fatalf("seed hibernated session %s: %v", code, err)
		}
		paramsJSON, _ := json.Marshal(map[string]any{"tool": "claude-code"})
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, parameters, handoff_note, reason,
				requested_at, deposited_at, trigger_kind
			) VALUES ($1, $2, 'hibernated', 'operator', 'hibp@agora', $3, $4, 'Preserved context.', 'warm hibernate', $5, $6, 'hibernate')
			RETURNING id
		`, sessID, agentID, ownerID, paramsJSON, endedAt.Add(-time.Minute), endedAt).Scan(&handoffID); err != nil {
			t.Fatalf("seed hibernated handoff %s: %v", code, err)
		}
		return sessID, handoffID
	}

	sess1ID, handoff1ID := seedHibernated(worker1ID, "hp001", "Product Owner")
	_, handoff2ID := seedHibernated(worker2ID, "hp002", "Reviewer")

	// One open thread holds worker1's session: a sleeping session is listed while one
	// of its threads is open, so it stays in the pulse. worker2's sleeps in none and
	// leaves it, yet an invitation by its code still wakes it — part 3 proves that, and
	// it is why "no open thread" means "not listed", never "cannot be woken".
	var openThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, state, scope, owner_user_id, last_activity_at)
		VALUES ('Where worker1 wakes', $1, $2, 'open', 'personal', $3, $4)
		RETURNING id
	`, worker1ID, sess1ID, ownerID, clk.Now().UTC()).Scan(&openThreadID); err != nil {
		t.Fatalf("seed open thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'creator', $4)
	`, openThreadID, worker1ID, sess1ID, clk.Now().UTC()); err != nil {
		t.Fatalf("seed participant: %v", err)
	}

	// Seed a truly ended session (no hibernated handoff) to verify 409 session_ended stays intact.
	startedAt := clk.Now().UTC().Add(-2 * time.Hour)
	endedAt := clk.Now().UTC().Add(-20 * time.Minute)
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (
			agent_id, code, role, session_key, adapter, wake_mode,
			started_at, last_seen_at, ended_at, end_reason,
			cwd, installation_id, tool_account_id
		) VALUES ($1, 'end99', 'Retired', 'sk-end99', 'claude-code', 'push', $2, $3, $3, 'detached', '/work/example-repo', $4, $5)
	`, endedAgentID, startedAt, endedAt, instID, toolAccountID); err != nil {
		t.Fatalf("seed ended session: %v", err)
	}

	// 1. GET /api/v3/pulse must expose hibernated sessions cleanly without inflating listening or sessions_ended.
	pulseResp, pulseRaw := rtJSON(t, srv, http.MethodGet, "/api/v3/pulse", nil, uiHeaders)
	if pulseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/pulse status=%d body=%s", pulseResp.StatusCode, pulseRaw)
	}
	var pulseBody struct {
		Items []struct {
			Handle        string `json:"handle"`
			State         string `json:"state"`
			SessionsEnded int    `json:"sessions_ended"`
			Sessions      []struct {
				SessionID  int64  `json:"session_id"`
				Code       string `json:"code"`
				State      string `json:"state"`
				Hibernated bool   `json:"hibernated"`
				Wakeup     struct {
					Yes bool `json:"yes"`
				} `json:"wakeup"`
				Handoff *struct {
					State string `json:"state"`
				} `json:"handoff"`
			} `json:"sessions"`
		} `json:"items"`
		Machines []struct {
			Machine   string `json:"machine"`
			Listening int    `json:"listening"`
		} `json:"machines"`
	}
	if err := json.Unmarshal(pulseRaw, &pulseBody); err != nil {
		t.Fatalf("unmarshal pulse: %v", err)
	}
	foundWorker1 := false
	for _, it := range pulseBody.Items {
		if it.Handle == "hibp-worker1@hibp-host" {
			foundWorker1 = true
			if it.State != "hibernated" {
				t.Fatalf("worker1 pulse agent state=%q, want hibernated", it.State)
			}
			if it.SessionsEnded != 0 {
				t.Fatalf("worker1 sessions_ended=%d, want 0 (hibernated must not double-count)", it.SessionsEnded)
			}
			if len(it.Sessions) != 1 {
				t.Fatalf("worker1 sessions len=%d, want 1", len(it.Sessions))
			}
			s := it.Sessions[0]
			if s.SessionID != sess1ID || s.Code != "hp001" || s.State != "hibernated" || !s.Hibernated || !s.Wakeup.Yes {
				t.Fatalf("unexpected hibernated pulse session: %+v", s)
			}
			if s.Handoff == nil || s.Handoff.State != domain.HandoffStateHibernated {
				t.Fatalf("missing hibernated handoff metadata: %+v", s.Handoff)
			}
		}
	}
	if !foundWorker1 {
		t.Fatalf("hibp-worker1@hibp-host missing from pulse: %s", pulseRaw)
	}
	for _, m := range pulseBody.Machines {
		if m.Machine == "hibp-host" && m.Listening != 0 {
			t.Fatalf("hibp-host listening=%d, want 0 for hibernated-only host", m.Listening)
		}
	}

	// 2. POST /api/v3/threads targeting #hp001 must succeed and wake handoff1.
	openResp, openRaw := rtJSON(t, srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Wake on thread creation",
		"participants": []string{"hibp-worker1@hibp-host#hp001"},
	}, uiHeaders)
	if openResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/threads status=%d body=%s", openResp.StatusCode, openRaw)
	}
	var openBody struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(openRaw, &openBody); err != nil || openBody.ID <= 0 {
		t.Fatalf("parse created thread id: %v body=%s", err, openRaw)
	}

	var h1State string
	var h1ActionID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, handoff1ID).Scan(&h1State, &h1ActionID); err != nil {
		t.Fatalf("read handoff1: %v", err)
	}
	if h1State != domain.HandoffStateLaunch || h1ActionID == nil || *h1ActionID <= 0 {
		t.Fatalf("handoff1 after CreateThread: state=%q action_id=%v, want launch with spawn action", h1State, h1ActionID)
	}

	// 3. POST /api/v3/threads/{id}/participants targeting bare handle hibp-worker2@hibp-host
	// must resolve to hibernated session #hp002 and wake handoff2 (not create an offline invite).
	invResp, invRaw := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", openBody.ID), map[string]any{
		"reason": "why this test brings the participant in",
		"agent":  "hibp-worker2@hibp-host",
	}, uiHeaders)
	if invResp.StatusCode != http.StatusCreated && invResp.StatusCode != http.StatusOK {
		t.Fatalf("POST participants (hibernated bare handle) status=%d body=%s", invResp.StatusCode, invRaw)
	}
	var invBody struct {
		Offline bool `json:"offline"`
	}
	if err := json.Unmarshal(invRaw, &invBody); err != nil {
		t.Fatalf("unmarshal invite resp: %v", err)
	}
	if invBody.Offline {
		t.Fatalf("bare handle with hibernated session created offline invitation instead of waking: %s", invRaw)
	}
	var h2State string
	var h2ActionID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, handoff2ID).Scan(&h2State, &h2ActionID); err != nil {
		t.Fatalf("read handoff2: %v", err)
	}
	if h2State != domain.HandoffStateLaunch || h2ActionID == nil || *h2ActionID <= 0 {
		t.Fatalf("handoff2 after InviteParticipant: state=%q action_id=%v, want launch with spawn action", h2State, h2ActionID)
	}

	// 4. Truly ended session without hibernated handoff still returns 409 session_ended.
	endResp, endRaw := rtJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", openBody.ID), map[string]any{
		"reason": "why this test brings the participant in",
		"agent":  "#end99",
	}, uiHeaders)
	if endResp.StatusCode != http.StatusConflict {
		t.Fatalf("POST participants (#end99) status=%d want 409 body=%s", endResp.StatusCode, endRaw)
	}
}
