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
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// TestWarmHibernateUIWakeAndParticipantVisibilityPG17 verifies end-to-end on
// real PostgreSQL 17 that:
//  1. Hibernated sessions (sessions.ended_at IS NOT NULL with an active
//     handoffs.state = 'hibernated') remain visible in GET /api/v3/ui/threads/{id}
//     participants with hibernated=true and handoff.state="hibernated".
//  2. Human messages posted via POST /api/v3/ui/message atomically wake the
//     hibernated handoff (state='launch', 1 session.spawn action, passive
//     launch_requested stage line).
//  3. Human question answers posted via POST /api/v3/ui/answer also wake
//     hibernated handoffs in that thread.
func TestWarmHibernateUIWakeAndParticipantVisibilityPG17(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-hib-ui")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	msgSvc.SetHibernatedHandoffWaker(orchSvc)
	uiSvc := app.NewUIService(uiRepo, clk, "test-hib-ui")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-hib-ui",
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
		"login":             "hibui",
		"email":             "hibui@example.test",
		"display_name":      "Hibernate UI Owner",
		"organization_name": "Org HibUI",
		"personal_code":     "hibui-secret-code-9999",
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

	var ownerID, machineID, humanAgentID, workerAgentID, toolAccountID, instID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'hibui'`).Scan(&ownerID); err != nil {
		t.Fatalf("load owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator)
		VALUES ($1, 'hibui-host', 'machine', TRUE)
		RETURNING id
	`, ownerID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human' LIMIT 1
	`, ownerID).Scan(&humanAgentID); err != nil {
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, user_id)
			VALUES ($1, 'human', 'hibui', '', $2)
			RETURNING id
		`, machineID, ownerID).Scan(&humanAgentID); err != nil {
			t.Fatalf("seed human agent: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO tool_accounts (owner_user_id, provider, label, type, key)
		VALUES ($1, 'anthropic', 'Claude Sub', 'subscription', 'anthropic:hibui-sub')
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
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude-code', 'hibui-worker', 'example/repo')
		RETURNING id
	`, machineID).Scan(&workerAgentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	seedHibernatedThread := func(code, role string) (sessID, threadID, handoffID int64) {
		startedAt := clk.Now().UTC().Add(-2 * time.Hour)
		endedAt := clk.Now().UTC().Add(-15 * time.Minute)
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (
				agent_id, code, role, session_key, adapter, wake_mode,
				started_at, last_seen_at, ended_at, end_reason,
				cwd, installation_id, tool_account_id
			) VALUES ($1, $2, $3, $4, 'claude-code', 'push', $5, $6, $6, 'detached', '/work/example-repo', $7, $8)
			RETURNING id
		`, workerAgentID, code, role, "sk-"+code, startedAt, endedAt, instID, toolAccountID).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Hib Thread ' || $1, $2, $3, $4, 'open', $4, 'personal', $5)
			RETURNING id
		`, code, workerAgentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, workerAgentID, sessID, startedAt, humanAgentID); err != nil {
			t.Fatalf("seed participants %s: %v", code, err)
		}
		paramsJSON, _ := json.Marshal(map[string]any{"tool": "claude-code"})
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (
				session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, parameters, handoff_note, reason,
				requested_at, deposited_at, trigger_kind
			) VALUES ($1, $2, 'hibernated', 'operator', 'hibui@agora', $3, $4, 'Preserved state.', 'warm hibernate', $5, $6, 'hibernate')
			RETURNING id
		`, sessID, workerAgentID, ownerID, paramsJSON, endedAt.Add(-time.Minute), endedAt).Scan(&handoffID); err != nil {
			t.Fatalf("seed hibernated handoff %s: %v", code, err)
		}
		return sessID, threadID, handoffID
	}

	sess1ID, thread1ID, handoff1ID := seedHibernatedThread("uiw01", "PO Example")

	// 1. GET /api/v3/ui/threads/{id} must still include the hibernated session participant.
	thResp, thRaw := rtJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d", thread1ID), nil, uiHeaders)
	if thResp.StatusCode != http.StatusOK {
		t.Fatalf("GET ui thread status=%d body=%s", thResp.StatusCode, thRaw)
	}
	var thBody struct {
		Participants []struct {
			SessionID  *int64 `json:"session_id"`
			Hibernated bool   `json:"hibernated"`
			Handoff    *struct {
				State string `json:"state"`
			} `json:"handoff"`
		} `json:"participants"`
	}
	if err := json.Unmarshal(thRaw, &thBody); err != nil {
		t.Fatalf("unmarshal ui thread: %v", err)
	}
	foundHib := false
	for _, p := range thBody.Participants {
		if p.SessionID != nil && *p.SessionID == sess1ID {
			if !p.Hibernated || p.Handoff == nil || p.Handoff.State != domain.HandoffStateHibernated {
				t.Fatalf("hibernated participant missing badge metadata: %+v", p)
			}
			foundHib = true
		}
	}
	if !foundHib {
		t.Fatalf("hibernated session %d missing from GET /api/v3/ui/threads/%d participants: %s", sess1ID, thread1ID, thRaw)
	}

	// 2. POST /api/v3/ui/message must wake the hibernated handoff.
	postResp, postRaw := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": thread1ID,
		"content":   "Hello from web UI!",
	}, uiHeaders)
	if postResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST ui message status=%d body=%s", postResp.StatusCode, postRaw)
	}
	var h1State string
	var h1ActID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, handoff1ID).Scan(&h1State, &h1ActID); err != nil {
		t.Fatalf("query handoff 1 after UI message: %v", err)
	}
	if h1State != domain.HandoffStateLaunch || h1ActID == nil || *h1ActID <= 0 {
		t.Fatalf("after UI message: handoff state=%q action_id=%v, want launch with valid action_id", h1State, h1ActID)
	}
	var launchLineCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM messages
		WHERE thread_id = $1 AND kind = 'system' AND event = 'invited'
		  AND event_data->>'by' = 'handoff' AND event_data->>'stage' = $2
	`, thread1ID, domain.HandoffLineStageLaunchRequested).Scan(&launchLineCount); err != nil {
		t.Fatalf("count launch_requested stage line: %v", err)
	}
	if launchLineCount != 1 {
		t.Fatalf("launch_requested stage lines = %d, want 1", launchLineCount)
	}

	// 3. POST /api/v3/ui/answer must also wake a hibernated handoff in that thread.
	sess2ID, thread2ID, handoff2ID := seedHibernatedThread("uiw02", "PO Answer")
	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (
			thread_id, owner_user_id, kind, author_agent, author_session,
			content, options, created_at
		) VALUES ($1, $2, 'request', $3, $4, 'Choose one', '["Option A","Option B"]'::jsonb, $5)
		RETURNING id
	`, thread2ID, ownerID, workerAgentID, sess2ID, clk.Now().UTC().Add(-20*time.Minute)).Scan(&reqMsgID); err != nil {
		t.Fatalf("seed question message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO request_statuses (message_id, agent_id)
		VALUES ($1, $2)
	`, reqMsgID, humanAgentID); err != nil {
		t.Fatalf("seed request_statuses: %v", err)
	}
	ansResp, ansRaw := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/answer", map[string]any{
		"request_id": reqMsgID,
		"options":    []int{1},
		"text":       "Go with Option A",
	}, uiHeaders)
	if ansResp.StatusCode != http.StatusOK {
		t.Fatalf("POST ui answer status=%d body=%s", ansResp.StatusCode, ansRaw)
	}
	var h2State string
	var h2ActID *int64
	if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, handoff2ID).Scan(&h2State, &h2ActID); err != nil {
		t.Fatalf("query handoff 2 after UI answer: %v", err)
	}
	if h2State != domain.HandoffStateLaunch || h2ActID == nil || *h2ActID <= 0 {
		t.Fatalf("after UI answer: handoff state=%q action_id=%v, want launch with valid action_id", h2State, h2ActID)
	}
}

// TestFileDocumentWithoutRemarksDoesNotWakeHibernated verifies on real
// PostgreSQL that POST /api/v3/ui/documents/file only wakes a hibernated
// handoff when filing actually emits feedback in the thread (open human
// remark): a silent "read/filed" classification leaves the session asleep.
func TestFileDocumentWithoutRemarksDoesNotWakeHibernated(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := &mutableClock{now: time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)
	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret keys: %v", err)
	}

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-hib-file")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(tx, contentRepo, s3.NewMemoryObjectStore(), clk, secretKeys)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	uiSvc := app.NewUIService(uiRepo, clk, "test-hib-file")

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test-hib-file", Clock: clk, Logger: logger, DB: pool,
		Auth: authSvc, Enrollment: enrSvc, Machines: machSvc, Sessions: sessSvc,
		Messaging: msgSvc, Content: contentSvc, Orchestration: orchSvc,
		UI: uiSvc, EventBus: bus, Ephemeral: eph,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	now := clk.Now().UTC()
	var ownerID, machineID, humanAgentID, workerAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('hibfile', 'Hib File Owner', 'hibfile@example.test', TRUE, $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	cookie := "tok-hib-file"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(cookie), ownerID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, created_at)
		VALUES ($1, 'hibfile-host', 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'hibfile', '', $2, $3, $3)
		RETURNING id
	`, machineID, ownerID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'hibfile-worker', 'example/repo', $2, $2)
		RETURNING id
	`, machineID, now).Scan(&workerAgentID); err != nil {
		t.Fatalf("seed worker agent: %v", err)
	}

	// seedHibernatedDeck seeds a hibernated session/thread plus one
	// human-audience deck with a block, returning the deck and handoff IDs.
	seedHibernatedDeck := func(code string) (deckID, threadID, handoffID int64) {
		startedAt := now.Add(-2 * time.Hour)
		endedAt := now.Add(-30 * time.Minute)
		var sessID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode,
				started_at, last_seen_at, ended_at, end_reason)
			VALUES ($1, $2, 'deck author', $3, 'claude-code', 'push', $4, $4, $5, 'detached')
			RETURNING id
		`, workerAgentID, code, "sk-"+code, startedAt, endedAt).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_session, created_at, state, scope, owner_user_id, last_activity_at)
			VALUES ('Deck Thread ' || $1, $2, $3, $4, 'open', 'personal', $5, $4)
			RETURNING id
		`, code, workerAgentID, sessID, startedAt, ownerID).Scan(&threadID); err != nil {
			t.Fatalf("seed thread %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'creator', $4), ($1, $5, NULL, 'member', $4)
		`, threadID, workerAgentID, sessID, startedAt, humanAgentID); err != nil {
			t.Fatalf("seed participants %s: %v", code, err)
		}
		paramsJSON, _ := json.Marshal(map[string]any{"tool": "claude-code"})
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle,
				owner_user_id, parameters, handoff_note, reason, requested_at, deposited_at, trigger_kind)
			VALUES ($1, $2, 'hibernated', 'operator', 'hibfile@agora', $3, $4, 'Preserved state.', 'warm hibernate', $5, $6, 'hibernate')
			RETURNING id
		`, sessID, workerAgentID, ownerID, paramsJSON, endedAt.Add(-time.Minute), endedAt).Scan(&handoffID); err != nil {
			t.Fatalf("seed hibernated handoff %s: %v", code, err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, state, ready_at)
			VALUES ($1, 'Deck ' || $2, $3, $4, $5, 'read', 'human', 'ready', $5)
			RETURNING id
		`, threadID, code, workerAgentID, sessID, endedAt.Add(-10*time.Minute)).Scan(&deckID); err != nil {
			t.Fatalf("seed deck %s: %v", code, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, created_session, owner_agent, updated_by, created_at, updated_at)
			VALUES ($1, $2, 1, 1, 'text', 'Deck body', NULL, 1, $3, $4, $3, $3, $5, $5)
		`, deckID, threadID, workerAgentID, sessID, now); err != nil {
			t.Fatalf("seed block %s: %v", code, err)
		}
		return deckID, threadID, handoffID
	}

	assertHandoffState := func(handoffID int64, wantState string) {
		t.Helper()
		var state string
		var actID *int64
		if err := pool.QueryRow(ctx, `SELECT state, action_id FROM handoffs WHERE id = $1`, handoffID).Scan(&state, &actID); err != nil {
			t.Fatalf("query handoff %d: %v", handoffID, err)
		}
		if state != wantState {
			t.Fatalf("handoff %d state=%q action_id=%v, want %q", handoffID, state, actID, wantState)
		}
	}

	headers := map[string]string{"X-Agora-Interface": "1", "Cookie": "odea_interface=" + cookie}

	// Case 1: filing without any remark is silent and must not wake the
	// hibernated handoff.
	deck1, _, handoff1 := seedHibernatedDeck("hfd01")
	resp1, raw1 := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/documents/file", map[string]any{"ids": []int64{deck1}}, headers)
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("file without remark status=%d body=%s", resp1.StatusCode, raw1)
	}
	assertHandoffState(handoff1, domain.HandoffStateHibernated)

	// Case 2: filing with an open human remark emits feedback and must wake
	// the hibernated handoff.
	deck2, thread2, handoff2 := seedHibernatedDeck("hfd02")
	var blockID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM blocks WHERE deck_id = $1`, deck2).Scan(&blockID); err != nil {
		t.Fatalf("load block: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO block_remarks (block_id, deck_id, thread_id, body, by_agent, at, anchor_version)
		VALUES ($1, $2, $3, 'Please tighten the summary.', $4, $5, 1)
	`, blockID, deck2, thread2, humanAgentID, now); err != nil {
		t.Fatalf("seed open human remark: %v", err)
	}
	resp2, raw2 := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/documents/file", map[string]any{"ids": []int64{deck2}}, headers)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("file with remark status=%d body=%s", resp2.StatusCode, raw2)
	}
	assertHandoffState(handoff2, domain.HandoffStateLaunch)
	var spawnActions int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM actions a JOIN handoffs h ON h.action_id = a.id
		WHERE h.id = $1 AND a.type = 'agora/host.session.spawn'
	`, handoff2).Scan(&spawnActions); err != nil {
		t.Fatalf("count spawn actions: %v", err)
	}
	if spawnActions != 1 {
		t.Fatalf("handoff %d spawn actions = %d, want 1", handoff2, spawnActions)
	}
}
