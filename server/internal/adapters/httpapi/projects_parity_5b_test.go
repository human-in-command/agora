package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/goleak"

	"agora/server/internal/adapters/httpapi"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestProjectsParity5BPG17(t *testing.T) {
	defer goleak.VerifyNone(t,
		goleak.IgnoreTopFunction("net/http.(*persistConn).readLoop"),
		goleak.IgnoreTopFunction("net/http.(*persistConn).writeLoop"),
		goleak.IgnoreTopFunction("internal/poll.runtime_pollWait"),
		goleak.IgnoreTopFunction("github.com/jackc/pgx/v5/pgxpool.(*Pool).backgroundHealthCheck"),
	)

	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	clk := ports.RealClock{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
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

	srv := httptest.NewServer(router)
	defer srv.Close()

	doReq := func(method, path string, body any, cookie string, headers map[string]string) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "agora_interface", Value: cookie})
			req.Header.Set("X-Agora-Interface", "1")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		if len(rawResp) > 0 {
			_ = json.Unmarshal(rawResp, &parsed)
		}
		return resp.StatusCode, parsed
	}

	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	// Seed two users, machines, sessions, and forge aliases.
	var ownerID, otherID int64
	must("owner user", pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('owner5b', 'Owner 5B', 'owner5b@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&ownerID))
	must("other user", pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('other5b', 'Other 5B', 'other5b@example.test', FALSE, $1) RETURNING id
	`, now).Scan(&otherID))

	ownerCookie := "ui-cookie-owner-5b"
	_, err = pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(ownerCookie), ownerID, now, now.Add(24*time.Hour))
	must("owner ui session", err)

	var ownerMachineID, otherMachineID int64
	must("owner machine", pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'owner-box', 'machine', TRUE, FALSE, $2) RETURNING id
	`, ownerID, now).Scan(&ownerMachineID))
	must("other machine", pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'other-box', 'machine', FALSE, FALSE, $2) RETURNING id
	`, otherID, now).Scan(&otherMachineID))

	ownerTok := "tok-owner-5b-secret"
	_, err = pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap')
	`, ownerMachineID, app.SHA256Hex(ownerTok), now)
	must("owner machine token", err)

	var ownerAgentID, liaisonAgentID int64
	must("owner agent", pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'worker', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&ownerAgentID))
	must("liaison agent", pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'liaison', 'agora', $2, $2) RETURNING id
	`, ownerMachineID, now).Scan(&liaisonAgentID))

	var ownerSessID, liaisonSessID int64
	must("owner session", pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'own5b', 'cli', 'poll', $2, $2) RETURNING id
	`, ownerAgentID, now).Scan(&ownerSessID))
	must("liaison session", pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'lia5b', 'cli', 'poll', $2, $2) RETURNING id
	`, liaisonAgentID, now).Scan(&liaisonSessID))

	// Mark liaisonSessID as a liaison session via availabilities.
	var orgID, teamID int64
	must("org", pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Org 5B', $1) RETURNING id
	`, now).Scan(&orgID))
	must("team", pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Team 5B', TRUE, $2) RETURNING id
	`, orgID, now).Scan(&teamID))
	_, err = pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5)
	`, liaisonAgentID, teamID, ownerID, now, liaisonSessID)
	must("availability", err)

	// Seed forge aliases for owner and other user.
	_, err = pool.Exec(ctx, `
		INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_at, created_by)
		VALUES
			($1, '10.0.0.12', 'git.example.com', $3, 'owner5b'),
			($1, 'git-mirror.local', 'alpha.example.com', $3, 'owner5b'),
			($2, '10.0.0.99', 'other.example.com', $3, 'other5b')
	`, ownerID, otherID, now)
	must("forge aliases", err)

	t.Run("GET /api/v3/forge-aliases agent and isolation parity", func(t *testing.T) {
		// Unauthenticated -> 401.
		code, _ := doReq(http.MethodGet, "/api/v3/forge-aliases", nil, "", nil)
		if code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated status = %d, want 401", code)
		}

		// Owner agent session -> 200 with owner's aliases ordered by canonical_host, alias_host.
		code, body := doReq(http.MethodGet, "/api/v3/forge-aliases", nil, "", map[string]string{
			"X-Agora-Token":   ownerTok,
			"X-Agora-Session": "own5b",
		})
		if code != http.StatusOK {
			t.Fatalf("agent session status = %d, want 200 (%v)", code, body)
		}
		items, ok := body["items"].([]any)
		if !ok || len(items) != 2 {
			t.Fatalf("agent session items = %v, want 2 items", body["items"])
		}
		first := items[0].(map[string]any)
		second := items[1].(map[string]any)
		if first["canonical_host"] != "alpha.example.com" || second["canonical_host"] != "git.example.com" {
			t.Fatalf("unexpected ordering/content: first=%v second=%v", first, second)
		}

		// Owner machine token without session -> 200 with owner's aliases.
		code, body = doReq(http.MethodGet, "/api/v3/forge-aliases", nil, "", map[string]string{
			"X-Agora-Token": ownerTok,
		})
		if code != http.StatusOK {
			t.Fatalf("machine token status = %d, want 200 (%v)", code, body)
		}
		if mItems, ok := body["items"].([]any); !ok || len(mItems) != 2 {
			t.Fatalf("machine token items = %v, want 2 items", body["items"])
		}

		// Liaison session -> 200 with empty list.
		code, body = doReq(http.MethodGet, "/api/v3/forge-aliases", nil, "", map[string]string{
			"X-Agora-Token":   ownerTok,
			"X-Agora-Session": "lia5b",
		})
		if code != http.StatusOK {
			t.Fatalf("liaison session status = %d, want 200 (%v)", code, body)
		}
		if lItems, ok := body["items"].([]any); !ok || len(lItems) != 0 {
			t.Fatalf("liaison session items = %v, want empty slice", body["items"])
		}

		// Operator UI session -> 200 with owner's aliases.
		code, body = doReq(http.MethodGet, "/api/v3/forge-aliases", nil, ownerCookie, nil)
		if code != http.StatusOK {
			t.Fatalf("operator ui status = %d, want 200 (%v)", code, body)
		}
		if uItems, ok := body["items"].([]any); !ok || len(uItems) != 2 {
			t.Fatalf("operator ui items = %v, want 2 items", body["items"])
		}
	})

	t.Run("ForYou lazy dispute_unanswered populates repository_key on first render", func(t *testing.T) {
		const repoKey = "git.example.com/owner5b/overdue-repo"
		disputedAt := now.Add(-8 * 24 * time.Hour)
		var repoID int64
		must("seed disputed repository", pool.QueryRow(ctx, `
			INSERT INTO repositories (
				owner_user_id, canonical_key, display_name, status,
				mark, mark_by, mark_reason, mark_at, current_version,
				created_at, updated_at
			)
			VALUES ($1, $2, 'Overdue Repo', 'active', 'disputed', 'worker@owner-box', 'Needs review', $3, 0, $3, $3)
			RETURNING id
		`, ownerID, repoKey, disputedAt).Scan(&repoID))

		// Verify no alert exists prior to the first /api/v3/ui/for-you call.
		var preCount int
		must("pre alert count", pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM repository_alerts WHERE repository_id = $1
		`, repoID).Scan(&preCount))
		if preCount != 0 {
			t.Fatalf("preCount = %d, want 0", preCount)
		}

		code, body := doReq(http.MethodGet, "/api/v3/ui/for-you", nil, ownerCookie, nil)
		if code != http.StatusOK {
			t.Fatalf("for-you status = %d, want 200 (%v)", code, body)
		}
		alerts, ok := body["project_alerts"].([]any)
		if !ok || len(alerts) != 1 {
			t.Fatalf("project_alerts = %v, want 1 alert", body["project_alerts"])
		}
		alert := alerts[0].(map[string]any)
		if alert["kind"] != "dispute_unanswered" {
			t.Fatalf("alert kind = %v, want dispute_unanswered", alert["kind"])
		}
		if int64(alert["repository_id"].(float64)) != repoID {
			t.Fatalf("alert repository_id = %v, want %d", alert["repository_id"], repoID)
		}
		if alert["repository_key"] != repoKey {
			t.Fatalf("alert repository_key = %q, want %q on first render", alert["repository_key"], repoKey)
		}
	})
}
