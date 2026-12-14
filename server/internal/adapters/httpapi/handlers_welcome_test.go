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
	"agora/server/internal/ports"
)

func TestWelcomeSheetPGIntegration(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-welcome")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-welcome",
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

	httpClient := &http.Client{Timeout: 15 * time.Second}

	// 1. Setup operator account & enroll machine.
	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", bytes.NewReader([]byte(`{
		"login": "owner",
		"email": "owner@example.test",
		"display_name": "Owner",
		"organization_name": "Test Org",
		"personal_code": "super-secret-code-1234"
	}`)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := httpClient.Do(setupReq)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	var uiCookie *http.Cookie
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" || c.Name == "__Host-agora_interface" {
			uiCookie = c
			break
		}
	}
	setupResp.Body.Close()
	if setupResp.StatusCode != http.StatusCreated || uiCookie == nil {
		t.Fatalf("setup failed: status=%d cookie=%v", setupResp.StatusCode, uiCookie)
	}

	// Enroll machine.
	enrReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/enroll", bytes.NewReader([]byte(`{
		"machine": "devbox",
		"account": "owner",
		"kind": "machine"
	}`)))
	enrReq.Header.Set("Content-Type", "application/json")
	enrResp, err := httpClient.Do(enrReq)
	if err != nil {
		t.Fatalf("enroll request: %v", err)
	}
	var enrData struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	_ = json.NewDecoder(enrResp.Body).Decode(&enrData)
	enrResp.Body.Close()

	appReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/admin/enrollments/"+enrData.UserCode+"/approve", bytes.NewReader([]byte(`{}`)))
	appReq.Header.Set("Content-Type", "application/json")
	appReq.Header.Set("X-Agora-Interface", "1")
	appReq.AddCookie(uiCookie)
	appResp, err := httpClient.Do(appReq)
	if err != nil {
		t.Fatalf("approve enrollment: %v", err)
	}
	appResp.Body.Close()
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve status = %d, want 200", appResp.StatusCode)
	}

	pollReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/enroll/token",
		bytes.NewReader([]byte(fmt.Sprintf(`{"device_code": %q}`, enrData.DeviceCode))))
	pollReq.Header.Set("Content-Type", "application/json")
	pollResp, err := httpClient.Do(pollReq)
	if err != nil {
		t.Fatalf("poll enrollment: %v", err)
	}
	var pollData struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(pollResp.Body).Decode(&pollData)
	pollResp.Body.Close()
	if pollData.Token == "" {
		t.Fatalf("expected non-empty machine token")
	}

	// 2. Declare two sessions (target session + peer session).
	declare := func(name, role string) (int64, string) {
		body := fmt.Sprintf(`{"agent_type":"claude-code","name":%q,"repo":"demo-repo","role":%q,"cwd":"/home/dev/projects/demo-repo"}`, name, role)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/sessions", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agora-Token", pollData.Token)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("declare %s: %v", name, err)
		}
		defer resp.Body.Close()
		var out struct {
			ID        int64  `json:"id"`
			SessionID int64  `json:"session_id"`
			Code      string `json:"code"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("declare %s status = %d", name, resp.StatusCode)
		}
		sid := out.SessionID
		if sid == 0 {
			sid = out.ID
		}
		return sid, out.Code
	}
	sess1ID, sess1Code := declare("claude", "Backend")
	sess2ID, sess2Code := declare("peer", "Reviewer")

	// Seed rich state directly in PostgreSQL for full welcome sheet coverage:
	// - installation capabilities (gaps + stale)
	// - repository + sheet + drift
	// - open thread with goal, unread message, waiting request, and breadcrumb
	var ownerID, machineID, agent1ID, agent2ID, teamID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerID); err != nil {
		t.Fatalf("lookup owner: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE name = 'devbox'`).Scan(&machineID); err != nil {
		t.Fatalf("lookup machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sess1ID).Scan(&agent1ID); err != nil {
		t.Fatalf("lookup agent1: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, sess2ID).Scan(&agent2ID); err != nil {
		t.Fatalf("lookup agent2: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM teams LIMIT 1`).Scan(&teamID); err != nil {
		t.Fatalf("lookup team: %v", err)
	}

	// Four distinct padded gaps (290 chars per field, under the 300-rune field max)
	// add ~2,350 chars so the full sheet exceeds WelcomeSheetMax=8000 at every bound
	// above 0 (forcing bound=0 compaction), while the short sheet (which omits the
	// main command block, repo summary, and finishing footer) stays under 8000.
	padGap := func(prefix string) string {
		return (prefix + strings.Repeat(" extra welcome sheet budget padding text", 8))[:290]
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, capabilities)
		VALUES ($1, 'claude-code', $2::jsonb)
	`, machineID, fmt.Sprintf(`{
		"gaps": [
			{"instruction":"Tool says commit","reading":"Follow Agora brief","when":"always"},
			{"instruction":%q,"reading":%q,"when":"always"},
			{"instruction":%q,"reading":%q,"when":"always"},
			{"instruction":%q,"reading":%q,"when":"always"},
			{"instruction":%q,"reading":%q,"when":"always"}
		],
		"stale": [{"kind":"skill","path":"/home/dev/.claude/skills/old-agora.md","reasons":["old CLI"]}]
	}`,
		padGap("gap-1-instr"), padGap("gap-1-read"),
		padGap("gap-2-instr"), padGap("gap-2-read"),
		padGap("gap-3-instr"), padGap("gap-3-read"),
		padGap("gap-4-instr"), padGap("gap-4-read"),
	)); err != nil {
		t.Fatalf("insert installation: %v", err)
	}

	var repoID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, current_version)
		VALUES ($1, 'demo-repo', 'demo-repo', 'active', 1)
		RETURNING id
	`, ownerID).Scan(&repoID); err != nil {
		t.Fatalf("insert repository: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repository_sheet_versions (repository_id, version, title, mission, author_kind, author_label)
		VALUES ($1, 1, 'Demo Repo', 'Core demo backend', 'human', 'Owner')
	`, repoID); err != nil {
		t.Fatalf("insert sheet version: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repository_drifts (owner_user_id, repository_id, machine_id, fingerprint, kind, subject, summary, detected_at)
		VALUES ($1, $2, $3, 'unit:demo.service', 'systemd_unit', 'demo.service', 'new systemd unit demo.service', now())
	`, ownerID, repoID, machineID); err != nil {
		t.Fatalf("insert drift: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET repository_id = $2 WHERE id = $1`, sess1ID, repoID); err != nil {
		t.Fatalf("link session repository: %v", err)
	}

	// Create a team thread (so it also triggers external-thread confidentiality notice).
	var threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, state, scope, team_id, goal, mandate_holder, mandate_session, mandate_mode)
		VALUES ('Integration thread', $1, $2, 'open', 'team', $3, 'Deliver welcome parity', $4, $5, 'floating')
		RETURNING id
	`, agent2ID, sess2ID, teamID, agent1ID, sess1ID).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
		VALUES ($1, $2, $3, 'creator'), ($1, $4, $5, 'member')
	`, threadID, agent2ID, sess2ID, agent1ID, sess1ID); err != nil {
		t.Fatalf("insert participants: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_agent_grants (thread_id, agent_id, granted_by)
		VALUES ($1, $2, $3)
	`, threadID, agent1ID, ownerID); err != nil {
		t.Fatalf("insert thread agent grant: %v", err)
	}

	// Post a request message from peer to sess1 (also counts as unread).
	var reqMsgID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, team_id, kind, author_agent, author_session, content)
		VALUES ($1, $2, 'request', $3, $4, 'Please verify welcome sheet parity')
		RETURNING id
	`, threadID, teamID, agent2ID, sess2ID).Scan(&reqMsgID); err != nil {
		t.Fatalf("insert request message: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO request_statuses (message_id, agent_id, session_id)
		VALUES ($1, $2, $3)
	`, reqMsgID, agent1ID, sess1ID); err != nil {
		t.Fatalf("insert request status: %v", err)
	}

	// Insert an unreceived breadcrumb for sess1.
	var bcID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, from_agent)
		VALUES ($1, $2, $3, 'signal', 'peer@devbox pinged you in thread', $4)
		RETURNING id
	`, agent1ID, sess1ID, threadID, agent2ID).Scan(&bcID); err != nil {
		t.Fatalf("insert breadcrumb: %v", err)
	}

	// Attach a canonical Go spawn action so _birth detects spawned sessions.
	if _, err := pool.Exec(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_agent_id, requester_session_id,
			requester_handle, origin_thread_id, depth, state, parameters
		)
		VALUES (
			'agora/host.session.spawn', $1, 'agent', $2, $3,
			'peer@devbox', $4, 1, 'done', '{"model":"claude-sonnet-4-5","model_source":"requested"}'::jsonb
		)
	`, sess1ID, agent2ID, sess2ID, threadID); err != nil {
		t.Fatalf("insert spawn action: %v", err)
	}

	var msgCursorBefore int64
	if err := pool.QueryRow(ctx, `SELECT inbox_msg_cursor FROM sessions WHERE id = $1`, sess1ID).Scan(&msgCursorBefore); err != nil {
		t.Fatalf("read msg cursor before: %v", err)
	}

	// 3. Call GET /welcome?format=text&access=command WITHOUT Accept: text/plain.
	textReq, _ := http.NewRequest(http.MethodGet,
		fmt.Sprintf("%s/api/v3/sessions/%d/welcome?format=text&access=command", srv.URL, sess1ID), nil)
	textReq.Header.Set("X-Agora-Token", pollData.Token)
	textReq.Header.Set("X-Agora-Session", sess1Code)
	textResp, err := httpClient.Do(textReq)
	if err != nil {
		t.Fatalf("GET welcome text: %v", err)
	}
	textBodyBytes, _ := io.ReadAll(textResp.Body)
	textResp.Body.Close()
	if textResp.StatusCode != http.StatusOK {
		t.Fatalf("welcome text status = %d, want 200 (%s)", textResp.StatusCode, string(textBodyBytes))
	}
	if ct := textResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain", ct)
	}
	textBody := string(textBodyBytes)
	// When all non-tightenable blocks are present simultaneously, progressive tightening compacts lists to bound=0.
	if !strings.Contains(textBody, `Open threads: +1 more: agora threads`) {
		t.Errorf("expected progressive tightening of threads list when exceeding 8000 chars\nfull text:\n%s", textBody)
	}
	for _, want := range []string{
		`Agora — you are claude@devbox (Claude Code, repository demo-repo), session "` + sess1Code + `" · Backend`,
		fmt.Sprintf(`Origin: spawned by peer@devbox from thread %d "Integration thread", where you already are, model claude-sonnet-4-5 (requested). Your brief follows this sheet.`, threadID),
		`Who commands, in order:`,
		`Where Claude Code instructions differ from Agora:`,
		`Tool says commit → Follow Agora brief`,
		`Your repository (demo-repo): Core demo backend`,
		`new systemd unit demo.service`,
		fmt.Sprintf(`Internal project directory (#%d):`, threadID),
		`What not to believe here:`,
		`Ask Owner, only in a thread they are in (else via your parent session) — your card lands alone in "For you"`,
		fmt.Sprintf(`Waiting on you (1): request #%d from peer@devbox in #%d`, reqMsgID, threadID),
		`Ariane thread (1): peer@devbox pinged you in thread`,
		`Agora rules:`,
		`Main commands (all of them: agora help):`,
	} {
		if !strings.Contains(textBody, want) {
			t.Errorf("welcome text missing %q\nfull text:\n%s", want, textBody)
		}
	}

	// Verify short sheet renders fresh threads + unread in full (under budget without command list).
	shortReq, _ := http.NewRequest(http.MethodGet,
		fmt.Sprintf("%s/api/v3/sessions/%d/welcome?format=text&short=true&access=command", srv.URL, sess1ID), nil)
	shortReq.Header.Set("X-Agora-Token", pollData.Token)
	shortReq.Header.Set("X-Agora-Session", sess1Code)
	shortResp, err := httpClient.Do(shortReq)
	if err != nil {
		t.Fatalf("GET welcome short text: %v", err)
	}
	shortBodyBytes, _ := io.ReadAll(shortResp.Body)
	shortResp.Body.Close()
	shortBody := string(shortBodyBytes)
	for _, want := range []string{
		fmt.Sprintf(`Fresh threads (1): #%d "Integration thread" — mandate: you (floating) [goal: Deliver welcome parity]`, threadID),
		fmt.Sprintf(`To read: 1 message in #%d "Integration thread"`, threadID),
	} {
		if !strings.Contains(shortBody, want) {
			t.Errorf("short welcome text missing %q\nshort text:\n%s", want, shortBody)
		}
	}

	// 4. Verify side effects in PostgreSQL:
	// - request_statuses.received_at set, received_mode = 'poll', received_session = sess1ID
	var (
		reqRecvAt   *time.Time
		reqRecvMode *string
		reqRecvSess *int64
	)
	if err := pool.QueryRow(ctx, `
		SELECT received_at, received_mode, received_session
		FROM request_statuses
		WHERE message_id = $1 AND agent_id = $2
	`, reqMsgID, agent1ID).Scan(&reqRecvAt, &reqRecvMode, &reqRecvSess); err != nil {
		t.Fatalf("check request_statuses: %v", err)
	}
	if reqRecvAt == nil || reqRecvMode == nil || *reqRecvMode != "poll" || reqRecvSess == nil || *reqRecvSess != sess1ID {
		t.Errorf("request receipt side effect mismatch: at=%v mode=%v sess=%v", reqRecvAt, reqRecvMode, reqRecvSess)
	}

	// - breadcrumbs.received_at set AND inbox_bc_cursor advanced to bcID while inbox_msg_cursor untouched.
	var (
		bcRecvAt       *time.Time
		msgCursorAfter int64
		bcCursorAfter  int64
	)
	if err := pool.QueryRow(ctx, `SELECT received_at FROM breadcrumbs WHERE id = $1`, bcID).Scan(&bcRecvAt); err != nil {
		t.Fatalf("check breadcrumb: %v", err)
	}
	if bcRecvAt == nil {
		t.Errorf("expected breadcrumb %d received_at to be set", bcID)
	}
	if err := pool.QueryRow(ctx, `SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = $1`, sess1ID).Scan(&msgCursorAfter, &bcCursorAfter); err != nil {
		t.Fatalf("check cursors: %v", err)
	}
	if bcCursorAfter < bcID {
		t.Errorf("inbox_bc_cursor = %d, want >= %d", bcCursorAfter, bcID)
	}
	if msgCursorAfter != msgCursorBefore {
		t.Errorf("inbox_msg_cursor changed from %d to %d, must remain untouched", msgCursorBefore, msgCursorAfter)
	}

	// 5. Call GET /welcome?format=json&short=1&access=command and check backward-compatible + structured keys.
	jsonReq, _ := http.NewRequest(http.MethodGet,
		fmt.Sprintf("%s/api/v3/sessions/%d/welcome?format=json&short=1&access=command", srv.URL, sess1ID), nil)
	jsonReq.Header.Set("X-Agora-Token", pollData.Token)
	jsonReq.Header.Set("X-Agora-Session", sess1Code)
	jsonResp, err := httpClient.Do(jsonReq)
	if err != nil {
		t.Fatalf("GET welcome json: %v", err)
	}
	var payload map[string]any
	_ = json.NewDecoder(jsonResp.Body).Decode(&payload)
	jsonResp.Body.Close()
	if jsonResp.StatusCode != http.StatusOK {
		t.Fatalf("welcome json status = %d, want 200", jsonResp.StatusCode)
	}
	for _, key := range []string{
		"session_id", "code", "handle", "machine", "repo", "role", "text", "welcome",
		"lang", "identity", "session", "birth", "invitations", "threads", "requests",
		"breadcrumbs", "stale", "gaps", "repository", "shared_external_threads",
		"rules", "base_rules", "commands", "short", "access", "base_url",
		"inbox_pending", "waiting", "question_human",
	} {
		if _, ok := payload[key]; !ok {
			t.Errorf("welcome json missing key %q", key)
		}
	}
	if shortVal, _ := payload["short"].(bool); !shortVal {
		t.Errorf("expected short=true in json payload")
	}
	if birthObj, ok := payload["birth"].(map[string]any); !ok || birthObj["kind"] != "launched" {
		t.Errorf("expected birth.kind == 'launched', got %+v", payload["birth"])
	}

	// 6. Foreign session cannot read sess1's welcome sheet.
	forbReq, _ := http.NewRequest(http.MethodGet,
		fmt.Sprintf("%s/api/v3/sessions/%d/welcome?format=text", srv.URL, sess1ID), nil)
	forbReq.Header.Set("X-Agora-Token", pollData.Token)
	forbReq.Header.Set("X-Agora-Session", sess2Code)
	forbResp, err := httpClient.Do(forbReq)
	if err != nil {
		t.Fatalf("GET foreign welcome: %v", err)
	}
	forbResp.Body.Close()
	if forbResp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign session welcome status = %d, want 403", forbResp.StatusCode)
	}
}
