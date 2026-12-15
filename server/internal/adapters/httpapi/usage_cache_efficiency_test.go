package httpapi_test

import (
	"context"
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
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestUsageCacheEfficiencyEndpoint verifies on real PostgreSQL that
// GET /api/v3/ui/usage?window=24h exposes per-session cache efficiency and the
// per-tool aggregation: a claude-code session with a 1-hour cache expiry after
// a >60m pause, and a gemini session without cache_write whose post-pause
// input spike is flagged as a cold reload.
func TestUsageCacheEfficiencyEndpoint(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clk := ports.RealClock{}
	txMgr := postgres.NewTxManager(pool)
	bus := postgres.NewEventBus(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)

	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, eph, clk, "test-usage-cache")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test-usage-cache", Logger: logger, Clock: clk, DB: pool, EventBus: bus,
		Auth: authSvc, Enrollment: enrollSvc, Machines: machSvc, Sessions: sessSvc,
	})
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)

	now := time.Now().UTC().Truncate(time.Minute)
	var ownerID, machineID, claudeAgent, geminiAgent int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('usagecache', 'Usage Cache', 'usagecache@example.test', TRUE, $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	cookie := "tok-usage-cache"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, app.SHA256Hex(cookie), ownerID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, created_at)
		VALUES ($1, 'usagebox', 'machine', $2) RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'usage-claude', 'example/repo', $2, $2) RETURNING id
	`, machineID, now).Scan(&claudeAgent); err != nil {
		t.Fatalf("seed claude agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'gemini', 'usage-gemini', 'example/repo', $2, $2) RETURNING id
	`, machineID, now).Scan(&geminiAgent); err != nil {
		t.Fatalf("seed gemini agent: %v", err)
	}

	seedSession := func(agentID int64, code string) int64 {
		var sessID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
			VALUES ($1, $2, 'cli', 'poll', $3, $3) RETURNING id
		`, agentID, code, now.Add(-3*time.Hour)).Scan(&sessID); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return sessID
	}
	seedMinute := func(sessID int64, minute time.Time, in, cr, cw int64) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO activity_minutes (session_id, minute, working_seconds, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, requests)
			VALUES ($1, $2, 30, $3, 0, $4, $5, 1)
		`, sessID, minute, in, cr, cw); err != nil {
			t.Fatalf("seed activity minute: %v", err)
		}
	}

	// claude-code: active start, then a 65-minute pause and a fully uncached
	// reload (the 1-hour prompt cache expired).
	claudeSess := seedSession(claudeAgent, "uclc1")
	activeAt := now.Add(-2 * time.Hour)
	seedMinute(claudeSess, activeAt, 2_000, 40_000, 1_000)
	seedMinute(claudeSess, activeAt.Add(time.Minute), 2_000, 40_000, 1_000)
	seedMinute(claudeSess, activeAt.Add(2*time.Minute), 2_000, 40_000, 1_000)
	seedMinute(claudeSess, activeAt.Add(67*time.Minute), 80_000, 0, 2_000)

	// gemini: no cache_write, an active start and a post-pause input spike.
	geminiSess := seedSession(geminiAgent, "uglm1")
	seedMinute(geminiSess, activeAt, 2_000, 20_000, 0)
	seedMinute(geminiSess, activeAt.Add(time.Minute), 2_000, 20_000, 0)
	seedMinute(geminiSess, activeAt.Add(2*time.Minute), 2_000, 20_000, 0)
	seedMinute(geminiSess, activeAt.Add(67*time.Minute), 70_000, 0, 0)

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v3/ui/usage?window=24h", nil)
	req.AddCookie(&http.Cookie{Name: "odea_interface", Value: cookie})
	req.Header.Set("X-Agora-Interface", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get ui/usage: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get ui/usage status=%d body=%s", resp.StatusCode, raw)
	}
	var out struct {
		Sessions []struct {
			ID              int64                          `json:"id"`
			CacheEfficiency *domain.SessionCacheEfficiency `json:"cache_efficiency"`
		} `json:"sessions"`
		CacheEfficiency []domain.ToolCacheEfficiency `json:"cache_efficiency"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal usage: %v", err)
	}

	byID := map[int64]*domain.SessionCacheEfficiency{}
	for _, s := range out.Sessions {
		byID[s.ID] = s.CacheEfficiency
	}
	if eff := byID[claudeSess]; eff == nil || eff.ColdReloadEvents != 1 || eff.ColdReloadTokens < domain.CacheColdReloadMinExcess {
		t.Fatalf("claude session cache efficiency wrong: %+v", eff)
	}
	if eff := byID[geminiSess]; eff == nil || eff.ColdReloadEvents != 1 || eff.ColdReloadTokens < domain.CacheColdReloadMinExcess {
		t.Fatalf("gemini session cache efficiency wrong: %+v", eff)
	}

	if len(out.CacheEfficiency) != 2 {
		t.Fatalf("expected 2 tool cache rows, got %d (%+v)", len(out.CacheEfficiency), out.CacheEfficiency)
	}
	tools := map[string]domain.ToolCacheEfficiency{}
	for _, tce := range out.CacheEfficiency {
		tools[tce.Tool] = tce
		if tce.HitRatePct == nil {
			t.Fatalf("tool row without hit rate: %+v", tce)
		}
	}
	if tools["claude-code"].Sessions != 1 || tools["claude-code"].ColdReloadSessions != 1 {
		t.Fatalf("unexpected claude-code tool row: %+v", tools["claude-code"])
	}
	if tools["gemini"].Sessions != 1 || tools["gemini"].ColdReloadSessions != 1 {
		t.Fatalf("unexpected gemini tool row: %+v", tools["gemini"])
	}
	// Sorted by cold reload volume; both are single events so just confirm both present.
	if fmt.Sprint(tools["claude-code"].ColdReloadTokens) == "0" && fmt.Sprint(tools["gemini"].ColdReloadTokens) == "0" {
		t.Fatalf("expected at least one tool with cold reload tokens")
	}
}
