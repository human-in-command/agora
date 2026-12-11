package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestContractParityP0Batch2(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clk := ports.RealClock{}
	txMgr := postgres.NewTxManager(pool)
	bus := postgres.NewEventBus(pool)
	eph := postgres.NewEphemeralStore(pool, clk)
	objStore := s3.NewMemoryObjectStore()

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)

	secretKeys, err := domain.NewEphemeralSecretKeyRing("v1")
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, eph, clk, "test")
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Logger:        logger,
		Clock:         clk,
		DB:            pool,
		EventBus:      bus,
		Auth:          authSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Enrollment:    enrollSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		Content:       contentSvc,
		Projects:      projSvc,
		UI:            uiSvc,
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	doReq := func(method, path string, body any, cookie *http.Cookie, headers map[string]string) (*http.Response, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-Agora-Interface", "1")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp, out
	}

	// Setup admin user and interface cookie.
	setupResp, setupOut := doReq(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Platform Operator",
		"organization_name": "Parity Org",
		"personal_code":     "parity-secret-code-2026",
	}, nil, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%v", setupResp.StatusCode, setupOut)
	}
	var opCookie *http.Cookie
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" {
			opCookie = c
		}
	}
	if opCookie == nil {
		t.Fatalf("missing agora_interface cookie")
	}

	var adminUserID, orgID, teamID int64
	var teamName, orgName string
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'operator'`).Scan(&adminUserID); err != nil {
		t.Fatalf("lookup operator user id: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT t.id, t.name, o.id, o.name
		FROM teams t
		JOIN organizations o ON o.id = t.organization_id
		ORDER BY t.id ASC LIMIT 1
	`).Scan(&teamID, &teamName, &orgID, &orgName); err != nil {
		t.Fatalf("lookup default team: %v", err)
	}

	// Create a regular machine with an active token, plus an operator machine with token,
	// plus a retired machine merged into the regular machine.
	var machID, opMachID, retiredMachID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, 'worker-host', 'machine', FALSE, FALSE)
		RETURNING id
	`, adminUserID).Scan(&machID); err != nil {
		t.Fatalf("insert worker machine: %v", err)
	}
	workerToken := "worker-token-parity-123"
	workerHash := sha256.Sum256([]byte(workerToken))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via, uses_count, last_ip)
		VALUES ($1, $2, 'enrollment', 7, '127.0.0.1')
	`, machID, hex.EncodeToString(workerHash[:])); err != nil {
		t.Fatalf("insert worker token: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, 'operateur', 'machine', TRUE, FALSE)
		RETURNING id
	`, adminUserID).Scan(&opMachID); err != nil {
		t.Fatalf("insert operator machine: %v", err)
	}
	opToken := "operator-token-parity-456"
	opHash := sha256.Sum256([]byte(opToken))
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via, uses_count, last_ip)
		VALUES ($1, $2, 'bootstrap', 3, '127.0.0.1')
	`, opMachID, hex.EncodeToString(opHash[:])); err != nil {
		t.Fatalf("insert operator token: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, retired_at, merged_into_machine_id)
		VALUES ($1, 'old-host', 'machine', FALSE, FALSE, now(), $2)
		RETURNING id
	`, adminUserID, machID).Scan(&retiredMachID); err != nil {
		t.Fatalf("insert retired machine: %v", err)
	}

	// Create human agent and tool agents for tests.
	var humanAgentID, zcodeAgentID, claudeAgentID, codexAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, user_id, name, agent_type, repo)
		VALUES ($1, $2, 'operator', 'human', '')
		RETURNING id
	`, opMachID, adminUserID).Scan(&humanAgentID); err != nil {
		t.Fatalf("insert human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'zcode-dev', 'zcode', 'agora')
		RETURNING id
	`, machID).Scan(&zcodeAgentID); err != nil {
		t.Fatalf("insert zcode agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'claude-dev', 'claude', 'agora')
		RETURNING id
	`, machID).Scan(&claudeAgentID); err != nil {
		t.Fatalf("insert claude agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo)
		VALUES ($1, 'codex-dev', 'codex', 'agora')
		RETURNING id
	`, machID).Scan(&codexAgentID); err != nil {
		t.Fatalf("insert codex agent: %v", err)
	}

	// 1. P0-2: Team metadata populated on team threads (list + detail), nil on personal threads.
	var teamThreadID, personalThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, type, state, scope, team_id, team_visibility, access, created_by)
		VALUES ('Team Sync', 'closed', 'open', 'team', $1, 'team', 'free', $2)
		RETURNING id
	`, teamID, humanAgentID).Scan(&teamThreadID); err != nil {
		t.Fatalf("insert team thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, type, state, scope, owner_user_id, access, created_by)
		VALUES ('Personal Note', 'closed', 'open', 'personal', $1, 'free', $2)
		RETURNING id
	`, adminUserID, humanAgentID).Scan(&personalThreadID); err != nil {
		t.Fatalf("insert personal thread: %v", err)
	}
	for _, tid := range []int64{teamThreadID, personalThreadID} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, role)
			VALUES ($1, $2, 'creator')
		`, tid, humanAgentID); err != nil {
			t.Fatalf("insert participant for thread %d: %v", tid, err)
		}
	}

	t.Run("P0-2 team metadata on list and detail", func(t *testing.T) {
		resp, out := doReq(http.MethodGet, "/api/v3/threads", nil, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/threads status=%d body=%v", resp.StatusCode, out)
		}
		items, _ := out["items"].([]any)
		var foundTeam, foundPersonal bool
		for _, raw := range items {
			m, _ := raw.(map[string]any)
			id := int64(m["id"].(float64))
			if id == teamThreadID {
				foundTeam = true
				teamObj, ok := m["team"].(map[string]any)
				if !ok || teamObj == nil {
					t.Fatalf("team thread in list missing team object: %v", m)
				}
				if int64(teamObj["id"].(float64)) != teamID || teamObj["name"] != teamName || teamObj["organization"] != orgName || int64(teamObj["org_id"].(float64)) != orgID || teamObj["org_name"] != orgName {
					t.Fatalf("unexpected team object in list: %v", teamObj)
				}
			}
			if id == personalThreadID {
				foundPersonal = true
				if m["team"] != nil {
					t.Fatalf("personal thread should have nil team, got %v", m["team"])
				}
			}
		}
		if !foundTeam || !foundPersonal {
			t.Fatalf("expected both team and personal threads in list, foundTeam=%v foundPersonal=%v", foundTeam, foundPersonal)
		}

		detailResp, detailOut := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", teamThreadID), nil, opCookie, nil)
		if detailResp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/threads/%d status=%d body=%v", teamThreadID, detailResp.StatusCode, detailOut)
		}
		teamObj, ok := detailOut["team"].(map[string]any)
		if !ok || teamObj == nil {
			t.Fatalf("team thread detail missing team object: %v", detailOut)
		}
		if int64(teamObj["id"].(float64)) != teamID || teamObj["name"] != teamName || teamObj["organization"] != orgName {
			t.Fatalf("unexpected team object in detail: %v", teamObj)
		}
	})

	// 2. P0-3: Announcement take/release returns full announcement object and messages include taken_by + mine.
	t.Run("P0-3 announcement take and release contract", func(t *testing.T) {
		var reqMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, team_id, kind, author_agent, content)
			VALUES ($1, $2, 'request', $3, 'Who can review this deployment?')
			RETURNING id
		`, teamThreadID, teamID, zcodeAgentID).Scan(&reqMsgID); err != nil {
			t.Fatalf("insert announcement request message: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO announcements (message_id, team_id)
			VALUES ($1, $2)
		`, reqMsgID, teamID); err != nil {
			t.Fatalf("insert announcement: %v", err)
		}

		takeResp, takeOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/ui/requests/%d/take", reqMsgID), map[string]any{}, opCookie, nil)
		if takeResp.StatusCode != http.StatusOK {
			t.Fatalf("POST take status=%d body=%v", takeResp.StatusCode, takeOut)
		}
		ann, ok := takeOut["announcement"].(map[string]any)
		if !ok || ann == nil {
			t.Fatalf("take response missing announcement object: %v", takeOut)
		}
		if ann["state"] != "taken" {
			t.Fatalf("expected state=taken, got %v", ann["state"])
		}
		if ann["mine"] != true {
			t.Fatalf("expected mine=true, got %v", ann["mine"])
		}
		if ann["taken_by"] == nil {
			t.Fatalf("expected taken_by in take response, got %v", ann)
		}

		// Verify GET messages reflects taken_by identity object and mine.
		msgsResp, msgsOut := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", teamThreadID), nil, opCookie, nil)
		if msgsResp.StatusCode != http.StatusOK {
			t.Fatalf("GET messages status=%d body=%v", msgsResp.StatusCode, msgsOut)
		}
		var msgAnn map[string]any
		for _, raw := range msgsOut["items"].([]any) {
			m := raw.(map[string]any)
			if int64(m["id"].(float64)) == reqMsgID {
				reqObj, _ := m["request"].(map[string]any)
				msgAnn, _ = reqObj["announcement"].(map[string]any)
			}
		}
		if msgAnn == nil || msgAnn["state"] != "taken" || msgAnn["mine"] != true {
			t.Fatalf("message announcement missing state/mine: %v", msgAnn)
		}
		takenBy, ok := msgAnn["taken_by"].(map[string]any)
		if !ok || takenBy == nil || takenBy["display_name"] != "Platform Operator" {
			t.Fatalf("message announcement expected taken_by identity with display_name, got %v", msgAnn["taken_by"])
		}

		// Release announcement and verify returned announcement object.
		relResp, relOut := doReq(http.MethodPost, fmt.Sprintf("/api/v3/ui/requests/%d/release", reqMsgID), map[string]any{}, opCookie, nil)
		if relResp.StatusCode != http.StatusOK {
			t.Fatalf("POST release status=%d body=%v", relResp.StatusCode, relOut)
		}
		relAnn, ok := relOut["announcement"].(map[string]any)
		if !ok || relAnn == nil {
			t.Fatalf("release response missing announcement object: %v", relOut)
		}
		if relAnn["state"] != "open" || relAnn["mine"] != false || relAnn["taken_by"] != nil {
			t.Fatalf("expected open announcement after release, got %v", relAnn)
		}
	})

	// 3. P0-4: Decisions pagination honors after / cursor without duplicating page 1.
	t.Run("P0-4 decisions pagination cursor", func(t *testing.T) {
		for i := 1; i <= 5; i++ {
			if _, err := pool.Exec(ctx, `
				INSERT INTO decisions (thread_id, kind, text, author_agent)
				VALUES ($1, 'decision', $2, $3)
			`, teamThreadID, fmt.Sprintf("Decision #%d", i), humanAgentID); err != nil {
				t.Fatalf("insert decision %d: %v", i, err)
			}
		}

		seenIDs := make(map[int64]bool)
		// Page 1
		r1, o1 := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decisions?limit=2", teamThreadID), nil, opCookie, nil)
		if r1.StatusCode != http.StatusOK {
			t.Fatalf("decisions page 1 status=%d body=%v", r1.StatusCode, o1)
		}
		if o1["has_more"] != true || o1["next_cursor"] == nil {
			t.Fatalf("page 1 expected has_more=true and next_cursor, got %v", o1)
		}
		items1 := o1["items"].([]any)
		if len(items1) != 2 {
			t.Fatalf("page 1 expected 2 items, got %d", len(items1))
		}
		for _, it := range items1 {
			seenIDs[int64(it.(map[string]any)["id"].(float64))] = true
		}

		// Page 2 using ?after=
		c1 := o1["next_cursor"].(string)
		r2, o2 := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decisions?limit=2&after=%s", teamThreadID, c1), nil, opCookie, nil)
		if r2.StatusCode != http.StatusOK {
			t.Fatalf("decisions page 2 status=%d body=%v", r2.StatusCode, o2)
		}
		if o2["has_more"] != true || o2["next_cursor"] == nil {
			t.Fatalf("page 2 expected has_more=true and next_cursor, got %v", o2)
		}
		items2 := o2["items"].([]any)
		if len(items2) != 2 {
			t.Fatalf("page 2 expected 2 items, got %d", len(items2))
		}
		for _, it := range items2 {
			id := int64(it.(map[string]any)["id"].(float64))
			if seenIDs[id] {
				t.Fatalf("duplicate decision id %d on page 2", id)
			}
			seenIDs[id] = true
		}

		// Page 3 using ?cursor=
		c2 := o2["next_cursor"].(string)
		r3, o3 := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decisions?limit=2&cursor=%s", teamThreadID, c2), nil, opCookie, nil)
		if r3.StatusCode != http.StatusOK {
			t.Fatalf("decisions page 3 status=%d body=%v", r3.StatusCode, o3)
		}
		if o3["has_more"] != false || o3["next_cursor"] != nil {
			t.Fatalf("page 3 expected has_more=false and nil next_cursor, got %v", o3)
		}
		items3 := o3["items"].([]any)
		if len(items3) != 1 {
			t.Fatalf("page 3 expected 1 item, got %d", len(items3))
		}
		id3 := int64(items3[0].(map[string]any)["id"].(float64))
		if seenIDs[id3] {
			t.Fatalf("duplicate decision id %d on page 3", id3)
		}
		seenIDs[id3] = true
		if len(seenIDs) != 5 {
			t.Fatalf("expected 5 unique decisions across 3 pages, got %d", len(seenIDs))
		}
	})

	// 4. P0-5: Tool reconnect accepts "<machID>:<tool>" string or integer card and emits step="request".
	t.Run("P0-5 tool reconnect card parsing and step", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO tool_connections (machine_id, tool, state, since, reason, reconnect)
			VALUES ($1, 'claude', 'disconnected', now(), 'token expired', TRUE)
		`, machID); err != nil {
			t.Fatalf("insert tool_connections: %v", err)
		}

		fyResp, fyOut := doReq(http.MethodGet, "/api/v3/ui/for-you", nil, opCookie, nil)
		if fyResp.StatusCode != http.StatusOK {
			t.Fatalf("GET for-you status=%d body=%v", fyResp.StatusCode, fyOut)
		}
		discos, _ := fyOut["disconnections"].([]any)
		if len(discos) == 0 {
			t.Fatalf("expected disconnection card in for-you, got %v", fyOut["disconnections"])
		}
		card := discos[0].(map[string]any)
		cardIDStr, _ := card["id"].(string)
		expectedID := fmt.Sprintf("%d:claude", machID)
		if cardIDStr != expectedID {
			t.Fatalf("expected disconnection id %q, got %q", expectedID, cardIDStr)
		}

		// Start reconnect using the composite "<machID>:<tool>" card ID from For You.
		recResp, recOut := doReq(http.MethodPost, "/api/v3/ui/reconnects", map[string]any{
			"card": cardIDStr,
		}, opCookie, nil)
		if recResp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/v3/ui/reconnects with composite card status=%d body=%v", recResp.StatusCode, recOut)
		}
		if recOut["step"] != "request" {
			t.Fatalf("expected step=request, got %v", recOut["step"])
		}
		if recOut["tool"] != "claude" {
			t.Fatalf("expected tool=claude, got %v", recOut["tool"])
		}

		// Integer card with explicit machine_id and tool also works.
		intResp, intOut := doReq(http.MethodPost, "/api/v3/ui/reconnects", map[string]any{
			"card":       42,
			"machine_id": machID,
			"tool":       "codex",
		}, opCookie, nil)
		if intResp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/v3/ui/reconnects with integer card status=%d body=%v", intResp.StatusCode, intOut)
		}
		if intOut["step"] != "request" {
			t.Fatalf("expected step=request for integer card, got %v", intOut["step"])
		}

		// Invalid composite card returns 422.
		badResp, _ := doReq(http.MethodPost, "/api/v3/ui/reconnects", map[string]any{
			"card": "notanumber:claude",
		}, opCookie, nil)
		if badResp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for invalid card, got %d", badResp.StatusCode)
		}
	})

	// 5. P0-9: GET /api/v3/admin/machines includes items, machines, identities[], active_token, retired_at, merged_into.
	t.Run("P0-9 admin machines response shape", func(t *testing.T) {
		resp, out := doReq(http.MethodGet, "/api/v3/admin/machines?retired=true", nil, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/admin/machines status=%d body=%v", resp.StatusCode, out)
		}
		items, ok := out["items"].([]any)
		if !ok {
			t.Fatalf("expected items array in admin/machines response, got %v", out)
		}
		machines, ok := out["machines"].([]any)
		if !ok || len(machines) != len(items) {
			t.Fatalf("expected machines array matching items, got items=%d machines=%v", len(items), out["machines"])
		}
		if op, ok := out["operator"]; ok {
			t.Fatalf("admin/machines still carries an operator object: %v", op)
		}

		var foundWorker, foundRetired bool
		for _, raw := range items {
			m := raw.(map[string]any)
			if m["is_operator"] == true {
				t.Fatalf("operator row must not appear in items: %v", m)
			}
			idents, ok := m["identities"].([]any)
			if !ok {
				t.Fatalf("machine %v identities must be an array, got %T (%v)", m["name"], m["identities"], m["identities"])
			}
			if m["name"] == "worker-host" {
				foundWorker = true
				if m["active_token"] == nil {
					t.Fatalf("worker-host missing active_token: %v", m)
				}
				if len(idents) < 3 {
					t.Fatalf("worker-host expected >=3 identities, got %d", len(idents))
				}
				if m["retired_at"] != nil {
					t.Fatalf("worker-host should have nil retired_at, got %v", m["retired_at"])
				}
			}
			if m["name"] == "old-host" {
				foundRetired = true
				if m["retired_at"] == nil {
					t.Fatalf("old-host missing retired_at: %v", m)
				}
				if m["merged_into"] != "worker-host" {
					t.Fatalf("old-host expected merged_into=worker-host, got %v", m["merged_into"])
				}
			}
		}
		if !foundWorker || !foundRetired {
			t.Fatalf("expected worker-host and old-host in items, foundWorker=%v foundRetired=%v", foundWorker, foundRetired)
		}
	})

	// 6. P0-10: hot_effort follows the connector's declarations, not the name of the tool.
	t.Run("P0-10 dynamic hot_effort computation", func(t *testing.T) {
		now := time.Now().UTC()
		if _, err := pool.Exec(ctx, `
			INSERT INTO sessions (agent_id, adapter, code, role, wake_mode, started_at, last_seen_at)
			VALUES ($1, 'cli', 'zc001', 'zcode worker', 'push', $2, $2)
		`, zcodeAgentID, now); err != nil {
			t.Fatalf("insert zcode session: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO sessions (agent_id, adapter, code, role, wake_mode, started_at, last_seen_at)
			VALUES ($1, 'cli', 'cl001', 'claude worker', 'push', $2, $2)
		`, claudeAgentID, now); err != nil {
			t.Fatalf("insert claude session: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO sessions (agent_id, adapter, code, role, wake_mode, started_at, last_seen_at, capabilities)
			VALUES ($1, 'cli', 'cx001', 'codex worker', 'push', $2, $2, '{"present":{"agora/session.effort.set":{"via":"daemon"}}}'::jsonb)
		`, codexAgentID, now); err != nil {
			t.Fatalf("insert codex session: %v", err)
		}

		if _, err := pool.Exec(ctx, `
			INSERT INTO installations (machine_id, tool, capabilities)
			SELECT a.machine_id, a.agent_type, '{"present":{"agora/session.effort.set":{"via":"engine"}}}'::jsonb
			FROM agents a WHERE a.id = $1
			ON CONFLICT (machine_id, tool) DO UPDATE SET capabilities = EXCLUDED.capabilities
		`, zcodeAgentID); err != nil {
			t.Fatalf("declare zcode effort: %v", err)
		}

		resp, out := doReq(http.MethodGet, "/api/v3/ui/sessions", nil, opCookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v3/ui/sessions status=%d body=%v", resp.StatusCode, out)
		}
		got := make(map[string]bool)
		for _, raw := range out["sessions"].([]any) {
			s := raw.(map[string]any)
			code, _ := s["code"].(string)
			he, _ := s["hot_effort"].(bool)
			got[code] = he
		}
		if !got["zc001"] {
			t.Fatalf("expected zcode session zc001 hot_effort=true, got %v", got)
		}
		if got["cl001"] {
			t.Fatalf("expected claude session cl001 hot_effort=false, got %v", got)
		}
		if !got["cx001"] {
			t.Fatalf("expected capability-backed codex session cx001 hot_effort=true, got %v", got)
		}
	})
}
