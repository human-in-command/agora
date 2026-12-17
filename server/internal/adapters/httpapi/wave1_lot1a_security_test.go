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

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type lot1aPGHarness struct {
	pool        *pgxpool.Pool
	clk         *mutableClock
	srv         *httptest.Server
	opHeaders   map[string]string
	machHeaders map[string]string
	ownerUserID int64
	machineID   int64
}

func setupLot1APGHarness(t *testing.T) *lot1aPGHarness {
	t.Helper()
	pool, bus := startConnectorTestPG(t)

	clk := &mutableClock{now: time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-lot1a")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-lot1a",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		UI:            app.NewUIService(postgres.NewUIRepo(pool), clk, "test-lot1a"),
		EventBus:      bus,
		Ephemeral:     eph,
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})

	ctx := context.Background()
	setupResp, setupBody := rtJSON(t, srv, http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "owner",
		"email":             "owner@example.test",
		"display_name":      "Owner",
		"organization_name": "Sec Org",
		"personal_code":     "owner-secret-code-1234",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d body=%s", setupResp.StatusCode, string(setupBody))
	}
	var cookieHeader string
	for _, c := range setupResp.Cookies() {
		if strings.Contains(c.Name, "odea_interface") {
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
		"machine": "workstation",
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
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'workstation'`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("lookup machine id: %v", err)
	}

	return &lot1aPGHarness{
		pool:        pool,
		clk:         clk,
		srv:         srv,
		opHeaders:   opHeaders,
		machHeaders: machHeaders,
		ownerUserID: ownerUserID,
		machineID:   machineID,
	}
}

func (h *lot1aPGHarness) declareSession(t *testing.T, agentType, name, repo, cwd, role string) (int64, string) {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type": agentType,
		"name":       name,
		"repo":       repo,
		"cwd":        cwd,
		"role":       role,
		"adapter":    agentType,
		"wake_mode":  "push",
	}, h.machHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("declare session %s status=%d body=%s", name, resp.StatusCode, string(raw))
	}
	var out struct {
		SessionID int64  `json:"session_id"`
		ID        int64  `json:"id"`
		Code      string `json:"code"`
		Session   struct {
			ID   int64  `json:"id"`
			Code string `json:"code"`
		} `json:"session"`
	}
	_ = json.Unmarshal(raw, &out)
	sid := out.SessionID
	if sid == 0 {
		sid = out.ID
	}
	code := out.Code
	if sid == 0 {
		sid = out.Session.ID
		code = out.Session.Code
	}
	if sid == 0 || code == "" {
		t.Fatalf("declare session returned invalid payload: %s", string(raw))
	}
	return sid, code
}

func (h *lot1aPGHarness) sessionHeaders(code string) map[string]string {
	return map[string]string{
		"X-Agora-Token":   h.machHeaders["X-Agora-Token"],
		"X-Agora-Session": code,
	}
}

func assertHTTPCode(t *testing.T, resp *http.Response, body []byte, wantStatus int, wantErrCode apiv3.RefusalCode) {
	t.Helper()
	if resp.StatusCode != wantStatus {
		t.Fatalf("status=%d want %d; body=%s", resp.StatusCode, wantStatus, string(body))
	}
	if wantErrCode != "" {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errBody)
		if errBody.Error != string(wantErrCode) {
			t.Fatalf("error code=%q want %q; body=%s", errBody.Error, wantErrCode, string(body))
		}
	}
}

func TestWave1Lot1A_ZDRLaunchHandoffDepositMetrics(t *testing.T) {
	h := setupLot1APGHarness(t)
	ctx := context.Background()

	repos := []map[string]any{
		{"name": "private-app", "path": "/home/dev/private-app", "source": "session"},
		{"name": "public-oss", "path": "/home/dev/public-oss", "source": "session"},
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{"tool": "codex", "capabilities": map[string]any{"repositories": repos}},
			{"tool": "claude-code", "capabilities": map[string]any{"repositories": repos}},
		},
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	resp, raw = rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
		"repositories": map[string]string{
			"/home/dev/private-app": "confirmed",
			"/home/dev/public-oss":  "confirmed",
		},
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	// Mark private-app as client_zdr=TRUE, public-oss as client_zdr=FALSE, and mark anthropic as ZDR (codex/openai left unmarked -> fail-closed).
	var privRepoID, pubRepoID, anthAccID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, client_zdr, no_supervised)
		VALUES ($1, 'private-app', 'private-app', TRUE, FALSE)
		RETURNING id
	`, h.ownerUserID).Scan(&privRepoID); err != nil {
		t.Fatalf("insert private-app repository: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, client_zdr, no_supervised)
		VALUES ($1, 'public-oss', 'public-oss', FALSE, FALSE)
		RETURNING id
	`, h.ownerUserID).Scan(&pubRepoID); err != nil {
		t.Fatalf("insert public-oss repository: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO repository_presences (repository_id, machine_id, path, updated_by)
		VALUES ($1, $3, '/home/dev/private-app', 'owner'),
		       ($2, $3, '/home/dev/public-oss', 'owner')
	`, privRepoID, pubRepoID, h.machineID); err != nil {
		t.Fatalf("insert repository presences: %v", err)
	}
	// Mark the existing anthropic account (auto-created by PUT /connector/installations) as ZDR via the owner marks endpoint.
	if err := h.pool.QueryRow(ctx, `
		SELECT id FROM tool_accounts WHERE owner_user_id = $1 AND provider = 'anthropic' ORDER BY id ASC LIMIT 1
	`, h.ownerUserID).Scan(&anthAccID); err != nil {
		t.Fatalf("lookup anthropic tool account: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/tool-accounts/%d/marks", anthAccID), map[string]any{
		"zdr": "yes",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	// Launch codex (unmarked) on private-app (client_zdr=true) -> 409 client_zdr_required.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/sessions/launch", map[string]any{
		"machine": "workstation", "tool": "codex", "repo": "private-app", "role": "worker",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusConflict, apiv3.RefusalCode("client_zdr_required"))

	// Launch codex on public-oss -> 201 Created.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/sessions/launch", map[string]any{
		"machine": "workstation", "tool": "codex", "repo": "public-oss", "role": "worker",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")

	// Launch claude-code (ZDR-marked anthropic) on private-app -> 201 Created.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/sessions/launch", map[string]any{
		"machine": "workstation", "tool": "claude-code", "repo": "private-app", "role": "worker",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")

	// Declare sessions for handoff + deposit + metrics ZDR checks.
	privSID, _ := h.declareSession(t, "codex", "codex-priv", "private-app", "/home/dev/private-app", "priv")
	pubSID, pubCode := h.declareSession(t, "codex", "codex-pub", "public-oss", "/home/dev/public-oss", "pub")

	// RequestHandoff on private-app with codex -> 409 client_zdr_required.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/handoffs", privSID), map[string]any{
		"tool": "codex", "reason": "relay",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusConflict, apiv3.RefusalCode("client_zdr_required"))

	// RequestHandoff on public-oss with codex -> 201 Created.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/handoffs", pubSID), map[string]any{
		"tool": "codex", "reason": "relay",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")

	// Flip public-oss client_zdr to TRUE -> DepositHandoffNote must refuse 409 client_zdr_required.
	if _, err := h.pool.Exec(ctx, `
		UPDATE repositories SET client_zdr = TRUE WHERE id = $1
	`, pubRepoID); err != nil {
		t.Fatalf("enable client_zdr on public-oss: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoff-note", pubSID), map[string]any{
		"note": "handing over work",
	}, h.sessionHeaders(pubCode))
	assertHTTPCode(t, resp, raw, http.StatusConflict, apiv3.RefusalCode("client_zdr_required"))

	// Restore client_zdr = FALSE -> DepositHandoffNote succeeds.
	if _, err := h.pool.Exec(ctx, `
		UPDATE repositories SET client_zdr = FALSE WHERE id = $1
	`, pubRepoID); err != nil {
		t.Fatalf("restore client_zdr on public-oss: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoff-note", pubSID), map[string]any{
		"note": "handing over work",
	}, h.sessionHeaders(pubCode))
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	// Enable auto-successor on owner, exclude claude-code so only non-ZDR codex remains,
	// and attach a spawn action to privSID: metrics crossing threshold must NOT trigger
	// auto-handoff because codex is non-ZDR on private-app and no ZDR tool is available.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO inventory_choices (machine_id, kind, key, state, decided_by)
		VALUES ($1, 'tool', 'claude-code', 'excluded', 'owner')
	`, h.machineID); err != nil {
		t.Fatalf("exclude claude-code tool: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		UPDATE users SET auto_successor = TRUE, auto_successor_threshold = 200000 WHERE id = $1
	`, h.ownerUserID); err != nil {
		t.Fatalf("enable auto successor: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO actions (type, target_session_id, requester_kind, requester_handle, depth, state, requested_at)
		VALUES ('agora/host.session.spawn', $1, 'human', 'owner@agora', 1, 'done', $2)
	`, privSID, h.clk.now); err != nil {
		t.Fatalf("seed spawn action for privSID: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/sessions/metrics", map[string]any{
		"sessions": []map[string]any{
			{
				"session_id": privSID,
				"tool":       "codex",
				"metrics": map[string]any{
					"context_used": 250000,
					"in_turn":      false,
					"nature":       "fill",
					"state":        "ok",
				},
			},
		},
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	var mOut struct {
		Sessions []struct {
			SessionID            int64 `json:"session_id"`
			Taken                bool  `json:"taken"`
			AutoHandoffTriggered bool  `json:"auto_handoff_triggered"`
		} `json:"sessions"`
	}
	_ = json.Unmarshal(raw, &mOut)
	if len(mOut.Sessions) != 1 || !mOut.Sessions[0].Taken || mOut.Sessions[0].AutoHandoffTriggered {
		t.Fatalf("expected metric taken with auto_handoff_triggered=false, got %s", string(raw))
	}
}

func TestWave1Lot1A_LaunchAuthZGuards(t *testing.T) {
	h := setupLot1APGHarness(t)
	ctx := context.Background()

	resp, raw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{
				"tool": "claude-code",
				"capabilities": map[string]any{
					"repositories": []map[string]any{
						{"name": "locked-repo", "path": "/home/dev/locked-repo", "source": "session"},
					},
				},
			},
		},
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	memberSID, memberCode := h.declareSession(t, "claude-code", "member-a", "locked-repo", "/home/dev/locked-repo", "member")
	_, outsiderCode := h.declareSession(t, "claude-code", "outsider-b", "locked-repo", "/home/dev/locked-repo", "outsider")
	liaisonSID, liaisonCode := h.declareSession(t, "claude-code", "liaison-c", "locked-repo", "/home/dev/locked-repo", "liaison")

	// Lookup team and mark liaisonSID as an active availability liaison.
	var teamID, liaisonAgentID int64
	if err := h.pool.QueryRow(ctx, `SELECT id FROM teams LIMIT 1`).Scan(&teamID); err != nil {
		t.Fatalf("lookup team: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, liaisonSID).Scan(&liaisonAgentID); err != nil {
		t.Fatalf("lookup liaison agent: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4)
	`, liaisonAgentID, teamID, h.ownerUserID, liaisonSID); err != nil {
		t.Fatalf("insert availability: %v", err)
	}

	// Create a personal open thread with member-a, an archived thread, and a team thread.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Personal thread",
		"participants": []string{"member-a@workstation#" + memberCode},
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	var thOut struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &thOut)
	personalTID := thOut.ID

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Archived thread",
		"participants": []string{"member-a@workstation#" + memberCode},
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	_ = json.Unmarshal(raw, &thOut)
	archivedTID := thOut.ID
	if _, err := h.pool.Exec(ctx, `UPDATE threads SET state = 'archived', archived_at = $2 WHERE id = $1`, archivedTID, h.clk.now); err != nil {
		t.Fatalf("archive thread: %v", err)
	}

	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Team thread",
		"team_id":      teamID,
		"participants": []string{"liaison-c@workstation#" + liaisonCode},
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	_ = json.Unmarshal(raw, &thOut)
	teamTID := thOut.ID

	// 1. Liaison session tries to launch -> 403 liaison_cannot_launch.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub",
	}, h.sessionHeaders(liaisonCode))
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeLiaisonCannotLaunch)

	// 2. Archived thread -> 409 thread_archived.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/sessions", archivedTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusConflict, apiv3.CodeThreadArchived)

	// 3. Team thread: an agent is refused, its owner launches from the interface.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", teamTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub", "because": "test",
	}, h.sessionHeaders(liaisonCode))
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeLiaisonCannotLaunch)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/launch", teamTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub", "brief": "words for the agent alone",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	var launched struct {
		ActionID int64 `json:"action_id"`
	}
	_ = json.Unmarshal(raw, &launched)
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type": "claude-code", "name": "team-worker", "repo": "locked-repo", "adapter": "claude-code", "wake_mode": "push",
		"action_id": launched.ActionID,
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	var declared struct {
		SessionID int64  `json:"session_id"`
		Code      string `json:"code"`
	}
	_ = json.Unmarshal(raw, &declared)

	// It reads the thread, where the team does not see its brief.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", teamTID), nil, h.sessionHeaders(declared.Code))
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	var briefs int
	if err := h.pool.QueryRow(ctx, `
		SELECT count(*) FROM messages WHERE thread_id = $1 AND content LIKE '%words for the agent alone%'
	`, teamTID).Scan(&briefs); err != nil || briefs != 0 {
		t.Fatalf("brief in the team thread: %d (%v)", briefs, err)
	}

	// It launches nothing there. Elsewhere it does, like a session added to the thread, and
	// the team thread says nothing of it.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/participants", teamTID), map[string]any{
		"reason":      "why this test brings the participant in",
		"participant": "member-a@workstation#" + memberCode, "history": true,
	}, h.opHeaders)
	if resp.StatusCode >= 300 {
		t.Fatalf("add own session to the team thread: %d %s", resp.StatusCode, raw)
	}
	teamState := func() (out string) {
		t.Helper()
		if err := h.pool.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM messages WHERE thread_id = $1) || ' messages, ' ||
			       (SELECT count(*) FROM thread_participants WHERE thread_id = $1) || ' participants'
		`, teamTID).Scan(&out); err != nil {
			t.Fatalf("read team thread: %v", err)
		}
		return out
	}
	before := teamState()
	for i, code := range []string{declared.Code, memberCode} {
		resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", teamTID), map[string]any{
			"machine": "workstation", "tool": "claude-code", "role": "sub", "because": "test",
		}, h.sessionHeaders(code))
		assertHTTPCode(t, resp, raw, http.StatusConflict, domain.CodeTeamThreadLaunch)

		// One launch that fails, then one that comes in.
		for _, outcome := range []string{"failed", "declared"} {
			resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions/launch", map[string]any{
				"machine": "workstation", "tool": "claude-code", "role": "sub", "because": "test",
				"brief": "words for elsewhere", "origin_thread_id": teamTID,
			}, h.sessionHeaders(code))
			assertHTTPCode(t, resp, raw, http.StatusCreated, "")
			_ = json.Unmarshal(raw, &launched)
			if outcome == "failed" {
				resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", launched.ActionID), map[string]any{
					"status": "failed", "detail": "boom on workstation",
				}, h.machHeaders)
			} else {
				resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions", map[string]any{
					"agent_type": "claude-code", "name": fmt.Sprintf("elsewhere-%d", i), "repo": "locked-repo", "adapter": "claude-code", "wake_mode": "push",
					"action_id": launched.ActionID,
				}, h.machHeaders)
			}
			assertHTTPCode(t, resp, raw, http.StatusOK, "")
		}
	}
	if after := teamState(); after != before {
		t.Fatalf("a launch elsewhere changed the team thread: %s, then %s", before, after)
	}

	// The owner is out of the team: refused too.
	if _, err := h.pool.Exec(ctx, `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, teamID, h.ownerUserID); err != nil {
		t.Fatalf("leave team: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/sessions", teamTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub",
	}, h.opHeaders)
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
		t.Fatalf("launch by someone out of the team: %d %s", resp.StatusCode, raw)
	}

	// 4. Non-participant agent session -> 403 not_participant.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", personalTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "role": "sub",
	}, h.sessionHeaders(outsiderCode))
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 403/404 for non-participant launch, got %d: %s", resp.StatusCode, string(raw))
	}

	// 5. Unapproved repository -> 409 repository_needs_approval for operator, 403 repository_not_approved for agent.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/sessions", personalTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "repo": "locked-repo", "role": "sub",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusConflict, apiv3.CodeRepositoryNeedsApproval)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", personalTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "repo": "locked-repo", "role": "sub", "because": "test",
	}, h.sessionHeaders(memberCode))
	assertHTTPCode(t, resp, raw, http.StatusForbidden, apiv3.CodeRepositoryNotApproved)

	// Confirm repo -> participant session succeeds (201 Created).
	resp, raw = rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/choices", map[string]any{
		"repositories": map[string]string{"/home/dev/locked-repo": "confirmed"},
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", personalTID), map[string]any{
		"machine": "workstation", "tool": "claude-code", "repo": "locked-repo", "role": "sub", "because": "test",
	}, h.sessionHeaders(memberCode))
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	_ = memberSID
}

func TestWave1Lot1A_TerminateAuthZAndAgoraSeul(t *testing.T) {
	h := setupLot1APGHarness(t)
	ctx := context.Background()

	coordSID, coordCode := h.declareSession(t, "claude-code", "coord", "app", "/home/dev/app", "coordinator")
	workerSID, workerCode := h.declareSession(t, "claude-code", "worker", "app", "/home/dev/app", "worker")
	_, outsiderCode := h.declareSession(t, "claude-code", "outsider", "app", "/home/dev/app", "outsider")
	deadSID, deadCode := h.declareSession(t, "claude-code", "stale", "app", "/home/dev/app", "stale")

	// Record that coordSID spawned workerSID.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO actions (
			type, target_session_id, requester_kind, requester_session_id, requester_handle,
			depth, state, requested_at
		) VALUES (
			'agora/host.session.spawn', $1, 'agent', $2, 'coord@workstation',
			1, 'done', $3
		)
	`, workerSID, coordSID, h.clk.now); err != nil {
		t.Fatalf("seed spawn action: %v", err)
	}

	// Outsider cannot terminate worker or coordinator -> 403 not_launcher.
	resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/terminate", workerSID), map[string]any{
		"reason": "unauthorized",
	}, h.sessionHeaders(outsiderCode))
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeNotLauncher)

	// Worker cannot terminate coordinator -> 403 not_launcher.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/terminate", coordSID), map[string]any{
		"reason": "mutiny",
	}, h.sessionHeaders(workerCode))
	assertHTTPCode(t, resp, raw, http.StatusForbidden, domain.CodeNotLauncher)

	// Coordinator CAN terminate worker -> 202 Accepted (mode: process).
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/terminate", workerSID), map[string]any{
		"reason": "done",
	}, h.sessionHeaders(coordCode))
	assertHTTPCode(t, resp, raw, http.StatusAccepted, "")
	var termOut struct {
		Mode   string `json:"mode"`
		Action struct {
			State string `json:"state"`
		} `json:"action"`
	}
	_ = json.Unmarshal(raw, &termOut)
	if termOut.Mode != domain.TerminateModeProcess || termOut.Action.State != domain.ActionStateRequested {
		t.Fatalf("expected process/requested termination, got %s", string(raw))
	}

	// Dead-session agora_seul mode: put deadSID in an open thread and age last_seen_at by 30m.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Dead session thread",
		"participants": []string{"stale@workstation#" + deadCode},
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	var thOut struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &thOut)
	// Advance clock by 30 minutes so both session last_seen_at and ephemeral presence expire.
	h.clk.now = h.clk.now.Add(30 * time.Minute)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/sessions/%d/terminate", deadSID), map[string]any{
		"reason": "dead cleanup",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusAccepted, "")
	_ = json.Unmarshal(raw, &termOut)
	if termOut.Mode != domain.TerminateModeAgoraOnly || termOut.Action.State != domain.ActionStateDone {
		t.Fatalf("expected agora_seul/done termination, got %s", string(raw))
	}
	var endedAt *time.Time
	if err := h.pool.QueryRow(ctx, `SELECT ended_at FROM sessions WHERE id = $1`, deadSID).Scan(&endedAt); err != nil || endedAt == nil {
		t.Fatalf("expected dead session ended_at set, got err=%v endedAt=%v", err, endedAt)
	}
	var partCount int
	if err := h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, thOut.ID, deadSID).Scan(&partCount); err != nil || partCount != 0 {
		t.Fatalf("expected dead session removed from open thread, got count=%d err=%v", partCount, err)
	}
}

func TestWave1Lot1A_TurnWaitAuthZ(t *testing.T) {
	h := setupLot1APGHarness(t)

	memberSID, memberCode := h.declareSession(t, "claude-code", "member", "app", "/home/dev/app", "member")
	outsiderSID, _ := h.declareSession(t, "claude-code", "outsider", "app", "/home/dev/app", "outsider")

	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Turn wait thread",
		"participants": []string{"member@workstation#" + memberCode},
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	var thOut struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &thOut)

	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", thOut.ID), map[string]any{
		"content": "hello member",
	}, h.opHeaders)
	assertHTTPCode(t, resp, raw, http.StatusCreated, "")
	var msgOut struct {
		ID        int64 `json:"id"`
		MessageID int64 `json:"message_id"`
		Message   struct {
			ID int64 `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(raw, &msgOut)
	mid := msgOut.ID
	if mid == 0 {
		mid = msgOut.MessageID
	}
	if mid == 0 {
		mid = msgOut.Message.ID
	}
	if mid <= 0 {
		t.Fatalf("create message returned no id: %s", string(raw))
	}

	// Outsider session cannot announce turn wait in thread it does not participate in -> 403 not_participant.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/pending", outsiderSID), map[string]any{
		"message_ids": []int64{mid},
		"since":       h.clk.now.Format(time.RFC3339),
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusForbidden, apiv3.CodeNotParticipant)

	// Participant session succeeds -> 200 OK with line_id > 0.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/pending", memberSID), map[string]any{
		"message_ids": []int64{mid},
		"since":       h.clk.now.Format(time.RFC3339),
	}, h.machHeaders)
	assertHTTPCode(t, resp, raw, http.StatusOK, "")
	var pendOut struct {
		LineID int64 `json:"line_id"`
	}
	_ = json.Unmarshal(raw, &pendOut)
	if pendOut.LineID <= 0 {
		t.Fatalf("expected positive line_id, got %s", string(raw))
	}
}
