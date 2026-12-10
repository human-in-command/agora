package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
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
	"agora/server/internal/ports"
)

func TestWave1Lot2CGatewayIsolationIntegration(t *testing.T) {
	pool := startParityPG(t)
	now := time.Now().UTC().Truncate(time.Second)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &o2SpyEventBus{}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	projectsRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	objStore := s3.NewMemoryObjectStore()

	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		EventBus:      bus,
		Ephemeral:     ephemeral,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     messagingSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projectsSvc,
		UI:            uiSvc,
		PasskeyRPID:   "localhost",
		PasskeyOrigin: "https://localhost",
	})

	doReq := func(rtr http.Handler, method, reqPath string, payload any, headers map[string]string, remoteAddr string) (*http.Response, map[string]any, []byte) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			body = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "https://agora.test"+reqPath, body)
		req.RemoteAddr = "127.0.0.1:1234"
		if remoteAddr != "" {
			req.RemoteAddr = remoteAddr
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		rtr.ServeHTTP(rec, req)
		resp := rec.Result()
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		return resp, parsed, raw
	}

	ctx := context.Background()

	// Seed users: userA (owner/participant), userB (non-participating teammate), userC (liaison owner).
	createUserAndSession := func(login, displayName string) (int64, string) {
		t.Helper()
		var uid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
			VALUES ($1, $2, $3, FALSE, 'active', $4)
			RETURNING id
		`, login, displayName, login+"@example.test", now).Scan(&uid); err != nil {
			t.Fatalf("insert user %s: %v", login, err)
		}
		rawTok := fmt.Sprintf("ui-tok-%s-%d", login, uid)
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(rawTok), uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("insert ui_session %s: %v", login, err)
		}
		return uid, rawTok
	}

	userAID, uiTokA := createUserAndSession("owner_a", "Owner A")
	userBID, uiTokB := createUserAndSession("member_b", "Member B")
	userCID, uiTokC := createUserAndSession("liaison_c", "Liaison C")

	hdrA := map[string]string{"Cookie": "agora_interface=" + uiTokA, "X-Agora-Interface": "1"}
	hdrB := map[string]string{"Cookie": "agora_interface=" + uiTokB, "X-Agora-Interface": "1"}
	hdrC := map[string]string{"Cookie": "agora_interface=" + uiTokC, "X-Agora-Interface": "1"}

	// Create human agent for userA and an agent + session on an internal machine.
	humanAgentA, err := contentRepo.EnsureHumanAgent(ctx, userAID, "owner_a", now)
	if err != nil {
		t.Fatalf("ensure human agent A: %v", err)
	}
	var machineAID, agentAID, sessionAID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'secret-workstation', 'machine', FALSE, FALSE, $2)
		RETURNING id
	`, userAID, now).Scan(&machineAID); err != nil {
		t.Fatalf("insert machine A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude', 'secret-project', 'agora', $2, $2)
		RETURNING id
	`, machineAID, now).Scan(&agentAID); err != nil {
		t.Fatalf("insert agent A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'x9182', 'Builder', 'claude', 'push', $2, $2)
		RETURNING id
	`, agentAID, now).Scan(&sessionAID); err != nil {
		t.Fatalf("insert session A: %v", err)
	}

	// Create personal thread for gateway isolation & anti-oracle tests.
	var gwThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('Gateway Isolation Thread', $1, $2, 'open', $2, 'personal', $3)
		RETURNING id
	`, humanAgentA, now, userAID).Scan(&gwThreadID); err != nil {
		t.Fatalf("insert gateway thread: %v", err)
	}
	if err := contentRepo.AddThreadParticipant(ctx, gwThreadID, humanAgentA, nil, "member", now); err != nil {
		t.Fatalf("add human participant: %v", err)
	}
	if err := contentRepo.AddThreadParticipant(ctx, gwThreadID, agentAID, &sessionAID, "member", now); err != nil {
		t.Fatalf("add agent participant: %v", err)
	}

	// Post a human message and an agent message (with internal machine + session code).
	var humanMsgID, agentMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'Hello from human', $4)
		RETURNING id
	`, gwThreadID, userAID, humanAgentA, now).Scan(&humanMsgID); err != nil {
		t.Fatalf("insert human message: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'Hello from internal agent', $5)
		RETURNING id
	`, gwThreadID, userAID, agentAID, sessionAID, now).Scan(&agentMsgID); err != nil {
		t.Fatalf("insert agent message: %v", err)
	}

	// A message and a document of a session that lost its role in a handoff.
	var oldSessionID, docID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'x8271', 'claude', 'push', $2, $2, $2, 'detached')
		RETURNING id
	`, agentAID, now).Scan(&oldSessionID); err != nil {
		t.Fatalf("insert earlier session: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
		VALUES ($1, $2, 'message', $3, $4, 'Hello from an earlier session', $5)
	`, gwThreadID, userAID, agentAID, oldSessionID, now); err != nil {
		t.Fatalf("insert earlier message: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO documents (thread_id, title, content, created_by, created_session, created_at)
		VALUES ($1, 'Shared notes', 'Notes', $2, $3, $4)
		RETURNING id
	`, gwThreadID, agentAID, oldSessionID, now).Scan(&docID); err != nil {
		t.Fatalf("insert document: %v", err)
	}

	// Create two gateways in the same thread: AlphaGuest and BetaGuest.
	createGW := func(threadID int64, name string) (int64, string) {
		t.Helper()
		resp, body, raw := doReq(router, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways", threadID), map[string]any{
			"name":            name,
			"duration_hours":  24,
			"include_history": true,
			"permissions":     "read_write",
		}, hdrA, "10.0.0.1:12345")
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create gateway %s status=%d raw=%s", name, resp.StatusCode, string(raw))
		}
		return int64(body["id"].(float64)), body["code"].(string)
	}

	gwAID, gwACode := createGW(gwThreadID, "AlphaGuest")
	gwBID, gwBCode := createGW(gwThreadID, "BetaGuest")

	// Activate AlphaGuest and BetaGuest from distinct IPs.
	respActA, actABody, rawActA := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": gwACode}, nil, "198.51.100.1:40001")
	if respActA.StatusCode != http.StatusOK {
		t.Fatalf("activate AlphaGuest status=%d raw=%s", respActA.StatusCode, string(rawActA))
	}
	tokA := actABody["token"].(string)
	gwHdrA := map[string]string{"X-Agora-Passerelle": tokA}

	respActB, actBBody, rawActB := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": gwBCode}, nil, "198.51.100.2:40002")
	if respActB.StatusCode != http.StatusOK {
		t.Fatalf("activate BetaGuest status=%d raw=%s", respActB.StatusCode, string(rawActB))
	}
	tokB := actBBody["token"].(string)
	gwHdrB := map[string]string{"X-Agora-Passerelle": tokB}

	// Have AlphaGuest post a message so guest author_handle is also tested.
	respGuestPost, _, rawGuestPost := doReq(router, http.MethodPost, "/api/v3/gateway/messages", map[string]any{
		"content": "Hello from AlphaGuest",
	}, gwHdrA, "198.51.100.1:40003")
	if respGuestPost.StatusCode != http.StatusCreated {
		t.Fatalf("guest post status=%d raw=%s", respGuestPost.StatusCode, string(rawGuestPost))
	}

	// Insert system lines covering:
	// 1. AlphaGuest's own lifecycle event (par: passerelle, passerelle: gwAID) -> visible to A, hidden from B.
	// 2. BetaGuest's lifecycle event (par: passerelle, passerelle: gwBID) -> hidden from A, visible to B.
	// 3. BetaGuest's English lifecycle event (by: gateway, gateway_id: gwBID) -> hidden from A.
	// 4. Legacy name-only lifecycle event for BetaGuest (par: passerelle, qui: BetaGuest) -> hidden from A.
	// 5. Internal gateway_proposal system line -> hidden from both guests.
	// 6. Internal lines (rename, handoff) -> hidden from both guests.
	// 7. An arrival -> a neutral line for both guests.
	insertSysMsg := func(content, event string, eventData map[string]any) int64 {
		t.Helper()
		rawED, _ := json.Marshal(eventData)
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, content, event, event_data, created_at)
			VALUES ($1, $2, 'system', $3, $4, $5::jsonb, $6)
			RETURNING id
		`, gwThreadID, userAID, content, event, string(rawED), now).Scan(&id); err != nil {
			t.Fatalf("insert system message %q: %v", content, err)
		}
		if _, err := pool.Exec(ctx, `UPDATE threads SET last_message_id = $1 WHERE id = $2`, id, gwThreadID); err != nil {
			t.Fatalf("update last_message_id: %v", err)
		}
		return id
	}

	ownAlphaSysID := insertSysMsg("AlphaGuest joined via gateway", "joined", map[string]any{
		"par": "passerelle", "etape": "entree", "qui": "AlphaGuest", "passerelle": gwAID,
	})
	arrivalSysID := insertSysMsg("joined: session spawned by builder@secret-workstation#x9182", "joined", map[string]any{
		"by": "launch", "who": "builder@secret-workstation#x9182",
	})
	regularSysID := insertSysMsg("Topic updated", "renamed", map[string]any{
		"by": "human", "who": "owner_a",
	})
	otherBetaSysID1 := insertSysMsg("BetaGuest joined via gateway", "joined", map[string]any{
		"par": "passerelle", "etape": "entree", "qui": "BetaGuest", "passerelle": gwBID,
	})
	otherBetaSysID2 := insertSysMsg("BetaGuest extended", "invited", map[string]any{
		"by": "gateway", "stage": "extended", "who": "BetaGuest", "gateway_id": gwBID,
	})
	otherBetaLegacyID := insertSysMsg("BetaGuest legacy notice", "invited", map[string]any{
		"par": "passerelle", "qui": "BetaGuest",
	})
	handoffSysID := insertSysMsg("handoff: builder@secret-workstation#x9182 handed over to builder@secret-workstation#y1234", "invited", map[string]any{
		"by": "handoff", "handoff_id": 12, "invited": "builder@secret-workstation#y1234",
	})
	proposalSysID := insertSysMsg("builder@secret-workstation#x9182 proposed a guest gateway", "gateway_proposal", map[string]any{
		"proposal_id": 999, "action": "create", "name": "SecretGuest", "requester": "builder@secret-workstation#x9182",
	})

	// --- Subtest 1: System-Line Isolation, Cursor Advancement & Handle Isolation ---
	t.Run("SystemLineAndHandleIsolation", func(t *testing.T) {
		for _, path := range []string{"/api/v3/gateway/thread", "/api/v3/gateway/wait?after=0&wait_s=0"} {
			resp, body, raw := doReq(router, http.MethodGet, path, nil, gwHdrA, "198.51.100.1:40010")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s status=%d raw=%s", path, resp.StatusCode, string(raw))
			}

			// Cursor MUST advance to the latest hidden message ID (proposalSysID).
			lastID := int64(body["last"].(float64))
			if lastID != proposalSysID {
				t.Fatalf("GET %s last=%d, want %d (must advance past hidden system lines)", path, lastID, proposalSysID)
			}

			msgs := body["messages"].([]any)
			seenIDs := make(map[int64]bool, len(msgs))
			var sawAgent, sawGuest, sawHuman bool
			for _, item := range msgs {
				m := item.(map[string]any)
				id := int64(m["id"].(float64))
				seenIDs[id] = true
				kind, _ := m["kind"].(string)
				author, _ := m["author"].(string)
				handle, _ := m["author_handle"].(string)

				switch kind {
				case "agent":
					sawAgent = true
					if strings.Contains(handle, "@") || strings.Contains(handle, "#") || strings.Contains(handle, "secret-workstation") || strings.Contains(handle, "x9182") {
						t.Fatalf("GET %s leaked internal machine/session in agent author_handle=%q", path, handle)
					}
					if strings.Contains(author, "@") || strings.Contains(author, "#") || strings.Contains(author, "secret-workstation") || strings.Contains(author, "x9182") {
						t.Fatalf("GET %s leaked internal machine/session in agent author=%q", path, author)
					}
					if handle == "" {
						t.Fatalf("GET %s agent author_handle is empty", path)
					}
				case "guest":
					sawGuest = true
					if strings.Contains(handle, "@") || strings.Contains(handle, "#") {
						t.Fatalf("GET %s guest author_handle=%q must not expose @machine or #code", path, handle)
					}
				case "human":
					sawHuman = true
					if strings.Contains(handle, "secret-workstation") || strings.Contains(handle, "#") {
						t.Fatalf("GET %s human author_handle=%q leaked internal details", path, handle)
					}
				}
			}
			if !sawAgent || !sawGuest || !sawHuman {
				t.Fatalf("GET %s missing expected message kinds: human=%v agent=%v guest=%v", path, sawHuman, sawAgent, sawGuest)
			}
			if !seenIDs[ownAlphaSysID] {
				t.Fatalf("GET %s missing AlphaGuest's own system line %d", path, ownAlphaSysID)
			}
			if !seenIDs[arrivalSysID] || !strings.Contains(string(raw), domain.GuestLineJoined) {
				t.Fatalf("GET %s missing the neutral arrival line %d: %s", path, arrivalSysID, string(raw))
			}
			for _, internal := range []string{"secret-workstation", "secret-project", "x9182", "x8271"} {
				if strings.Contains(string(raw), internal) {
					t.Fatalf("GET %s shows the internal name %q: %s", path, internal, string(raw))
				}
			}
			if !strings.Contains(string(raw), "Shared notes") {
				t.Fatalf("GET %s misses the shared document: %s", path, string(raw))
			}
			for _, forbiddenID := range []int64{regularSysID, handoffSysID, otherBetaSysID1, otherBetaSysID2, otherBetaLegacyID, proposalSysID} {
				if seenIDs[forbiddenID] {
					t.Fatalf("GET %s leaked forbidden system line %d to AlphaGuest", path, forbiddenID)
				}
			}
		}

		docPath := fmt.Sprintf("/api/v3/gateway/documents/%d", docID)
		if resp, _, raw := doReq(router, http.MethodGet, docPath, nil, gwHdrA, "198.51.100.1:40014"); resp.StatusCode != http.StatusOK || strings.Contains(string(raw), "secret-project") {
			t.Fatalf("GET %s status=%d raw=%s", docPath, resp.StatusCode, string(raw))
		}

		// Long-poll wait starting right before hidden lines with wait_s=0:
		// MUST return empty messages AND advance `last` past all hidden lines.
		waitPath := fmt.Sprintf("/api/v3/gateway/wait?after=%d&wait_s=0", regularSysID)
		respWait, waitBody, rawWait := doReq(router, http.MethodGet, waitPath, nil, gwHdrA, "198.51.100.1:40011")
		if respWait.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d raw=%s", waitPath, respWait.StatusCode, string(rawWait))
		}
		waitMsgs := waitBody["messages"].([]any)
		if len(waitMsgs) != 0 {
			t.Fatalf("GET %s expected 0 messages after filtering other-guest lines, got %d: %s", waitPath, len(waitMsgs), string(rawWait))
		}
		if gotLast := int64(waitBody["last"].(float64)); gotLast != proposalSysID {
			t.Fatalf("GET %s last=%d, want %d (cursor must advance past hidden lines)", waitPath, gotLast, proposalSysID)
		}

		// A run of hidden lines longer than a page never hides what follows it.
		var lastHiddenID int64
		for range 130 {
			lastHiddenID = insertSysMsg("Wake-up #1", "wake", map[string]any{"number": 1})
		}
		departureID := insertSysMsg("builder@secret-workstation#x9182 left", "left", nil)
		longPath := fmt.Sprintf("/api/v3/gateway/wait?after=%d&wait_s=0", proposalSysID)
		respLong, longBody, rawLong := doReq(router, http.MethodGet, longPath, nil, gwHdrA, "198.51.100.1:40013")
		if respLong.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d raw=%s", longPath, respLong.StatusCode, string(rawLong))
		}
		longMsgs := longBody["messages"].([]any)
		if len(longMsgs) != 1 || int64(longMsgs[0].(map[string]any)["id"].(float64)) != departureID || departureID <= lastHiddenID {
			t.Fatalf("GET %s must reach the departure %d past the hidden lines: %s", longPath, departureID, string(rawLong))
		}

		// Cross-check: BetaGuest sees BetaGuest's system line and NOT AlphaGuest's.
		respB, bodyB, rawB := doReq(router, http.MethodGet, "/api/v3/gateway/thread", nil, gwHdrB, "198.51.100.2:40012")
		if respB.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/gateway/thread (Beta) status=%d raw=%s", respB.StatusCode, string(rawB))
		}
		seenB := make(map[int64]bool)
		for _, item := range bodyB["messages"].([]any) {
			seenB[int64(item.(map[string]any)["id"].(float64))] = true
		}
		if !seenB[otherBetaSysID1] {
			t.Fatalf("BetaGuest missing its own system line %d", otherBetaSysID1)
		}
		if seenB[ownAlphaSysID] {
			t.Fatalf("BetaGuest saw AlphaGuest's system line %d", ownAlphaSysID)
		}
	})

	// --- Subtest 2: Activation Anti-Oracle (Uniform 401 across all invalid states) ---
	t.Run("ActivationAntiOracleUniform401", func(t *testing.T) {
		// Prepare an expired gateway code.
		expGWID, expCode := createGW(gwThreadID, "ExpiredGuest")
		if _, err := pool.Exec(ctx, `UPDATE gateways SET expires_at = $1 WHERE id = $2`, now.Add(-1*time.Hour), expGWID); err != nil {
			t.Fatalf("expire gateway: %v", err)
		}

		// Prepare a revoked gateway code.
		revGWID, revCode := createGW(gwThreadID, "RevokedGuest")
		respRev, _, rawRev := doReq(router, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/gateways/%d/revoke", gwThreadID, revGWID), nil, hdrA, "10.0.0.1:12345")
		if respRev.StatusCode != http.StatusOK {
			t.Fatalf("revoke gateway status=%d raw=%s", respRev.StatusCode, string(rawRev))
		}

		// Prepare a closed thread + gateway code.
		var closedThreadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Closed GW Thread', $1, $2, 'open', $2, 'personal', $3)
			RETURNING id
		`, humanAgentA, now, userAID).Scan(&closedThreadID); err != nil {
			t.Fatalf("insert closed thread: %v", err)
		}
		closedGWID, closedCode := createGW(closedThreadID, "ClosedThreadGuest")
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'closed', closed_at = $1 WHERE id = $2`, now, closedThreadID); err != nil {
			t.Fatalf("close thread: %v", err)
		}

		// Prepare an archived thread + gateway code.
		var archivedThreadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
			VALUES ('Archived GW Thread', $1, $2, 'open', $2, 'personal', $3)
			RETURNING id
		`, humanAgentA, now, userAID).Scan(&archivedThreadID); err != nil {
			t.Fatalf("insert archived thread: %v", err)
		}
		_, archivedCode := createGW(archivedThreadID, "ArchivedThreadGuest")
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'archived', archived_at = $1 WHERE id = $2`, now, archivedThreadID); err != nil {
			t.Fatalf("archive thread: %v", err)
		}

		cases := []struct {
			name string
			code string
			ip   string
		}{
			{"malformed_empty", "", "203.0.113.10:1001"},
			{"malformed_whitespace", "   ", "203.0.113.11:1002"},
			{"unknown_code", "agp-doesnotexist0000000000000", "203.0.113.12:1003"},
			{"already_used", gwACode, "203.0.113.13:1004"},
			{"expired_code", expCode, "203.0.113.14:1005"},
			{"revoked_code", revCode, "203.0.113.15:1006"},
			{"closed_thread", closedCode, "203.0.113.16:1007"},
			{"archived_thread", archivedCode, "203.0.113.17:1008"},
		}

		var baselineCode, baselineWhy, baselineWhat string
		for i, tc := range cases {
			resp, body, raw := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": tc.code}, nil, tc.ip)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("case %s: status=%d want 401; body=%s", tc.name, resp.StatusCode, string(raw))
			}
			errCode, _ := body["error"].(string)
			why, _ := body["why"].(string)
			what, _ := body["what_to_do"].(string)
			if errCode != "gateway_closed" {
				t.Fatalf("case %s: error=%q want %q; body=%s", tc.name, errCode, "gateway_closed", string(raw))
			}
			if why == "" || what == "" {
				t.Fatalf("case %s: missing why/what_to_do in %s", tc.name, string(raw))
			}
			if i == 0 {
				baselineCode, baselineWhy, baselineWhat = errCode, why, what
			} else if errCode != baselineCode || why != baselineWhy || what != baselineWhat {
				t.Fatalf("case %s: response differs from baseline (oracle leak): got (%q, %q, %q), want (%q, %q, %q)",
					tc.name, errCode, why, what, baselineCode, baselineWhy, baselineWhat)
			}
		}

		// Verify closed-thread gateway code was NOT consumed.
		var activatedAt *time.Time
		if err := pool.QueryRow(ctx, `SELECT activated_at FROM gateways WHERE id = $1`, closedGWID).Scan(&activatedAt); err != nil {
			t.Fatalf("query closed gateway: %v", err)
		}
		if activatedAt != nil {
			t.Fatalf("closed-thread gateway code should not have been consumed")
		}
	})

	// --- Subtest 3: Per-IP Rate Limit on POST /api/v3/gateway/activate ---
	t.Run("ActivationIPRateLimitEphemeralAndFallback", func(t *testing.T) {
		const ipA = "198.51.100.55:50001"
		const ipB = "198.51.100.56:50002"

		// With EphemeralStore configured: first 10 attempts return 401, 11th returns 429.
		for i := 1; i <= 10; i++ {
			resp, _, raw := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipA)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("ephemeral attempt %d: status=%d want 401; body=%s", i, resp.StatusCode, string(raw))
			}
		}
		resp429, body429, raw429 := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipA)
		if resp429.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("ephemeral 11th attempt: status=%d want 429; body=%s", resp429.StatusCode, string(raw429))
		}
		if body429["error"] != "too_many_requests" {
			t.Fatalf("ephemeral 429 error=%v want too_many_requests", body429["error"])
		}
		// Distinct IP is not blocked.
		respOther, _, rawOther := doReq(router, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipB)
		if respOther.StatusCode != http.StatusUnauthorized {
			t.Fatalf("ephemeral distinct IP: status=%d want 401; body=%s", respOther.StatusCode, string(rawOther))
		}

		// With Ephemeral == nil (in-process fallback limiter): first 10 return 401, 11th returns 429.
		fallbackRouter := httpapi.NewRouter(httpapi.Dependencies{
			Version: "test",
			Clock:   clk,
			Logger:  logger,
			DB:      pool,
			Auth:    authSvc,
			Content: contentSvc,
		})
		const ipC = "198.51.100.77:60001"
		const ipD = "198.51.100.78:60002"
		for i := 1; i <= 10; i++ {
			resp, _, raw := doReq(fallbackRouter, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipC)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("fallback attempt %d: status=%d want 401; body=%s", i, resp.StatusCode, string(raw))
			}
		}
		respFB429, _, rawFB429 := doReq(fallbackRouter, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipC)
		if respFB429.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("fallback 11th attempt: status=%d want 429; body=%s", respFB429.StatusCode, string(rawFB429))
		}
		respFBOther, _, rawFBOther := doReq(fallbackRouter, http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": "agp-invalidguess0000000000"}, nil, ipD)
		if respFBOther.StatusCode != http.StatusUnauthorized {
			t.Fatalf("fallback distinct IP: status=%d want 401; body=%s", respFBOther.StatusCode, string(rawFBOther))
		}
	})

	// --- Subtest 4: team_visibility='participants' in Content/Documents + Rule 12 ---
	t.Run("TeamVisibilityParticipantsContentEnforcement", func(t *testing.T) {
		var orgID, teamID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO organizations (name, created_at)
			VALUES ('Lot2C Org', $1)
			RETURNING id
		`, now).Scan(&orgID); err != nil {
			t.Fatalf("insert org: %v", err)
		}
		for _, uid := range []int64{userAID, userBID, userCID} {
			if _, err := pool.Exec(ctx, `
				INSERT INTO memberships (organization_id, user_id, role, created_at)
				VALUES ($1, $2, 'member', $3)
			`, orgID, uid, now); err != nil {
				t.Fatalf("insert membership uid=%d: %v", uid, err)
			}
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO teams (organization_id, name, created_at)
			VALUES ($1, 'Lot2C Team', $2)
			RETURNING id
		`, orgID, now).Scan(&teamID); err != nil {
			t.Fatalf("insert team: %v", err)
		}
		for _, uid := range []int64{userAID, userBID, userCID} {
			if _, err := pool.Exec(ctx, `
				INSERT INTO team_members (team_id, user_id, created_at)
				VALUES ($1, $2, $3)
			`, teamID, uid, now); err != nil {
				t.Fatalf("insert team_member uid=%d: %v", uid, err)
			}
		}

		// Create private team thread (team_visibility='participants') and open team thread (team_visibility='team').
		var privateThreadID, openTeamThreadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, team_id, team_visibility)
			VALUES ('Private Team Thread', $1, $2, 'open', $2, 'team', $3, 'participants')
			RETURNING id
		`, humanAgentA, now, teamID).Scan(&privateThreadID); err != nil {
			t.Fatalf("insert private team thread: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, team_id, team_visibility)
			VALUES ('Open Team Thread', $1, $2, 'open', $2, 'team', $3, 'team')
			RETURNING id
		`, humanAgentA, now, teamID).Scan(&openTeamThreadID); err != nil {
			t.Fatalf("insert open team thread: %v", err)
		}

		// Add userA as human participant in privateThreadID.
		if err := contentRepo.AddThreadParticipant(ctx, privateThreadID, humanAgentA, nil, "member", now); err != nil {
			t.Fatalf("add humanAgentA to private thread: %v", err)
		}

		// Add userC's agent + liaison session with active availability (Rule 12).
		var machineCID, agentCID, sessionCID, availCID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
			VALUES ($1, 'liaison-box', 'machine', FALSE, FALSE, $2)
			RETURNING id
		`, userCID, now).Scan(&machineCID); err != nil {
			t.Fatalf("insert machine C: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES ($1, 'gemini', 'liaison-agent', 'agora', $2, $2)
			RETURNING id
		`, machineCID, now).Scan(&agentCID); err != nil {
			t.Fatalf("insert agent C: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
			VALUES ($1, 'l7701', 'Liaison', 'gemini', 'push', $2, $2)
			RETURNING id
		`, agentCID, now).Scan(&sessionCID); err != nil {
			t.Fatalf("insert session C: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, 'both', $3, $4, $5)
			RETURNING id
		`, agentCID, teamID, userCID, now, sessionCID).Scan(&availCID); err != nil {
			t.Fatalf("insert availability C: %v", err)
		}
		if err := contentRepo.AddThreadParticipant(ctx, privateThreadID, agentCID, &sessionCID, "member", now); err != nil {
			t.Fatalf("add agentC liaison to private thread: %v", err)
		}

		// Seed a document, a deck, and an attachment in privateThreadID (and a control doc in openTeamThreadID).
		privDoc, err := contentRepo.CreateDocument(ctx, domain.Document{
			ThreadID:  privateThreadID,
			Title:     "Confidential Plan",
			Content:   "# Secret content\nOnly for participants.",
			CreatedBy: humanAgentA,
			Audience:  "human",
		}, false, "owner_a", now)
		if err != nil {
			t.Fatalf("seed private doc: %v", err)
		}
		docID := privDoc.ID

		privDeck, err := contentRepo.CreateDeck(ctx, domain.Deck{
			ThreadID:   privateThreadID,
			Title:      "Private Review Deck",
			OwnerAgent: humanAgentA,
			Audience:   "human",
			State:      "ready",
			Round:      1,
		}, false, "owner_a", now)
		if err != nil {
			t.Fatalf("seed private deck: %v", err)
		}
		deckID := privDeck.ID

		uploadAttachment := func(headers map[string]string) (*http.Response, map[string]any, []byte) {
			t.Helper()
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			part, err := mw.CreateFormFile("file", "notes.txt")
			if err != nil {
				t.Fatalf("create form file: %v", err)
			}
			_, _ = part.Write([]byte("confidential attachment"))
			_ = mw.Close()
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("https://agora.test/api/v3/ui/threads/%d/attachments", privateThreadID), &buf)
			req.RemoteAddr = "127.0.0.1:1234"
			req.Header.Set("Content-Type", mw.FormDataContentType())
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			resp := rec.Result()
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			var parsed map[string]any
			_ = json.Unmarshal(raw, &parsed)
			return resp, parsed, raw
		}

		respAttA, attABody, rawAttA := uploadAttachment(hdrA)
		if respAttA.StatusCode != http.StatusCreated {
			t.Fatalf("userA upload attachment status=%d raw=%s", respAttA.StatusCode, string(rawAttA))
		}
		attObj, ok := attABody["attachment"].(map[string]any)
		if !ok {
			t.Fatalf("userA upload attachment missing attachment object: %s", string(rawAttA))
		}
		attID := int64(attObj["id"].(float64))

		// Seed a document in openTeamThreadID as control.
		if _, err := contentRepo.CreateDocument(ctx, domain.Document{
			ThreadID:  openTeamThreadID,
			Title:     "Team Public Doc",
			Content:   "# Visible to whole team",
			CreatedBy: humanAgentA,
			Audience:  "human",
		}, false, "owner_a", now); err != nil {
			t.Fatalf("seed open team doc: %v", err)
		}

		// 1. userB (non-participating team member) MUST be denied (403) on ALL reads & mutations of privateThreadID.
		deniedChecks := []struct {
			name    string
			method  string
			path    string
			payload any
		}{
			{"list_docs", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents", privateThreadID), nil},
			{"get_doc", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d", privateThreadID, docID), nil},
			{"archive_doc", http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/archive", privateThreadID, docID), nil},
			{"pin_doc", http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/pin", privateThreadID, docID), nil},
			{"list_decks", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks", privateThreadID), nil},
			{"get_deck", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d", privateThreadID, deckID), nil},
			{"list_attachments", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments", privateThreadID), nil},
			{"get_attachment", http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d", privateThreadID, attID), nil},
		}
		for _, dc := range deniedChecks {
			resp, _, raw := doReq(router, dc.method, dc.path, dc.payload, hdrB, "10.0.0.2:20001")
			if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
				t.Fatalf("userB %s on private team thread: status=%d want 403 or 404; body=%s", dc.name, resp.StatusCode, string(raw))
			}
		}
		respAttB, _, rawAttB := uploadAttachment(hdrB)
		if respAttB.StatusCode != http.StatusNotFound {
			t.Fatalf("userB upload attachment on private team thread: status=%d want 404; body=%s", respAttB.StatusCode, string(rawAttB))
		}

		// 2. Control: userB CAN read openTeamThreadID (team_visibility='team').
		respOpenB, _, rawOpenB := doReq(router, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents", openTeamThreadID), nil, hdrB, "10.0.0.2:20002")
		if respOpenB.StatusCode != http.StatusOK {
			t.Fatalf("userB list docs on open team thread: status=%d want 200; body=%s", respOpenB.StatusCode, string(rawOpenB))
		}

		// 3. Rule 12: userC (owns admitted participating liaison agent) CAN read privateThreadID documents & attachments.
		respDocC, _, rawDocC := doReq(router, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d", privateThreadID, docID), nil, hdrC, "10.0.0.3:30001")
		if respDocC.StatusCode != http.StatusOK {
			t.Fatalf("userC (Rule 12 liaison owner) get doc: status=%d want 200; body=%s", respDocC.StatusCode, string(rawDocC))
		}
		respAttC, _, rawAttC := doReq(router, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d", privateThreadID, attID), nil, hdrC, "10.0.0.3:30002")
		if respAttC.StatusCode != http.StatusOK {
			t.Fatalf("userC (Rule 12 liaison owner) get attachment: status=%d want 200; body=%s", respAttC.StatusCode, string(rawAttC))
		}

		// 4. Negative Rule 12: once userC's liaison availability is revoked, userC is DENIED (403).
		if _, err := pool.Exec(ctx, `UPDATE availabilities SET revoked_at = $1, revoked_by = $2 WHERE id = $3`, now, userCID, availCID); err != nil {
			t.Fatalf("revoke availability C: %v", err)
		}
		respDocCRevoked, _, rawDocCRevoked := doReq(router, http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d", privateThreadID, docID), nil, hdrC, "10.0.0.3:30003")
		if respDocCRevoked.StatusCode != http.StatusNotFound {
			t.Fatalf("userC after revoking liaison availability: status=%d want 404; body=%s", respDocCRevoked.StatusCode, string(rawDocCRevoked))
		}
	})
}
