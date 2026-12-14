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
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// hookBus runs a hook around each Subscribe, so that a test acts at a known
// point of a long poll instead of sleeping.
type hookBus struct {
	ports.EventBus
	beforeSubscribe, afterSubscribe atomic.Pointer[func()]
}

func (b *hookBus) Subscribe(ctx context.Context, channels ...string) (ports.Subscription, error) {
	if f := b.beforeSubscribe.Swap(nil); f != nil {
		(*f)()
	}
	sub, err := b.EventBus.Subscribe(ctx, channels...)
	if f := b.afterSubscribe.Swap(nil); f != nil {
		(*f)()
	}
	return sub, err
}

// w3Harness wires the full stack against PostgreSQL 17 with a controllable
// clock, an enrolled machine and a signed-in owner.
type w3Harness struct {
	pool        *pgxpool.Pool
	clk         *mutableClock
	srv         *httptest.Server
	opHeaders   map[string]string
	machHeaders map[string]string
	ownerUserID int64
	machineID   int64
	orch        *app.OrchestrationService
	worker      *app.WorkerService
	eph         ports.EphemeralStore
	bus         *hookBus
}

func setupW3Harness(t *testing.T) *w3Harness {
	t.Helper()
	pool, pgBus := startConnectorTestPG(t)
	bus := &hookBus{EventBus: pgBus}

	clk := &mutableClock{now: time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)}
	tx := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	workerRepo := postgres.NewWorkerRepo(pool)
	conductRepo := postgres.NewConductRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)
	uiSvc := app.NewUIService(postgres.NewUIRepo(pool), clk, "test-w3")

	ring, err := domain.NewSecretKeyRing("w3-test", bytes.Repeat([]byte{0x41}, domain.SecretKeySizeBytes))
	if err != nil {
		t.Fatalf("secret key ring: %v", err)
	}

	authSvc := app.NewAuthService(tx, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(tx, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-w3")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(tx, contentRepo, nil, clk, ring)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)
	orchSvc.SetSecretKeys(ring)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	workerSvc := app.NewWorkerService(tx, workerRepo, bus, eph, clk, logger, app.DefaultWorkerConfig())

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:          "test-w3",
		Clock:            clk,
		Logger:           logger,
		DB:               pool,
		Auth:             authSvc,
		Enrollment:       enrSvc,
		Machines:         machSvc,
		Sessions:         sessSvc,
		Messaging:        msgSvc,
		Content:          contentSvc,
		Orchestration:    orchSvc,
		Projects:         app.NewProjectsService(tx, postgres.NewProjectsRepo(pool), clk),
		UI:               uiSvc,
		Conduct:          conductRepo,
		CommandUsage:     postgres.NewCommandUsageRepo(pool),
		PublicAgentNames: msgRepo,
		EventBus:         bus,
		Ephemeral:        eph,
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
		"organization_name": "W3 Org",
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
	opHeaders := map[string]string{"Cookie": cookieHeader, "X-Agora-Interface": "1"}

	var ownerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("lookup owner: %v", err)
	}
	enrResp, enrBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation", "account": "owner", "kind": "machine",
	}, nil)
	if enrResp.StatusCode != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", enrResp.StatusCode, string(enrBody))
	}
	var enrOut struct {
		UserCode   string `json:"user_code"`
		DeviceCode string `json:"device_code"`
	}
	_ = json.Unmarshal(enrBody, &enrOut)
	if r, b := rtJSON(t, srv, http.MethodPost, "/api/v3/admin/enrollments/"+enrOut.UserCode+"/approve", map[string]any{}, opHeaders); r.StatusCode != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", r.StatusCode, string(b))
	}
	_, tokBody := rtJSON(t, srv, http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": enrOut.DeviceCode}, nil)
	var tokOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(tokBody, &tokOut)

	var machineID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND name = 'workstation'`, ownerUserID).Scan(&machineID); err != nil {
		t.Fatalf("lookup machine: %v", err)
	}
	return &w3Harness{
		pool: pool, clk: clk, srv: srv, opHeaders: opHeaders,
		machHeaders: map[string]string{"X-Agora-Token": tokOut.Token},
		ownerUserID: ownerUserID, machineID: machineID,
		orch: orchSvc, worker: workerSvc, eph: eph, bus: bus,
	}
}

func (h *w3Harness) machineActor() domain.Actor {
	return domain.Actor{Kind: domain.ActorMachine, MachineID: h.machineID, MachineName: "workstation", UserID: h.ownerUserID}
}

func (h *w3Harness) sessionHeaders(code string) map[string]string {
	return map[string]string{"X-Agora-Token": h.machHeaders["X-Agora-Token"], "X-Agora-Session": code}
}

// declareSession declares a session and returns its ID, code and agent ID.
func (h *w3Harness) declareSession(t *testing.T, name string) (sid int64, code string, agentID int64) {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/sessions", map[string]any{
		"agent_type": "claude-code", "name": name, "repo": "w3-repo", "cwd": "/home/dev/w3",
		"role": name, "adapter": "claude-code", "wake_mode": "push",
	}, h.machHeaders)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("declare %s status=%d body=%s", name, resp.StatusCode, string(raw))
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
	sid, code = out.SessionID, out.Code
	if sid == 0 {
		sid = out.ID
	}
	if sid == 0 {
		sid, code = out.Session.ID, out.Session.Code
	}
	if sid == 0 || code == "" {
		t.Fatalf("declare %s: bad payload %s", name, string(raw))
	}
	if err := h.pool.QueryRow(context.Background(), `SELECT agent_id FROM sessions WHERE id = $1`, sid).Scan(&agentID); err != nil {
		t.Fatalf("agent of session %d: %v", sid, err)
	}
	return sid, code, agentID
}

// openThread opens a thread as the owner with the given session handles.
func (h *w3Harness) openThread(t *testing.T, subject string, teamID int64, participants ...string) int64 {
	t.Helper()
	body := map[string]any{"subject": subject, "participants": participants}
	if teamID > 0 {
		body["team_id"] = teamID
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPost, "/api/v3/threads", body, h.opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("open thread status=%d body=%s", resp.StatusCode, string(raw))
	}
	var out struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.ID
}

func (h *w3Harness) teamID(t *testing.T) int64 {
	t.Helper()
	var id int64
	if err := h.pool.QueryRow(context.Background(), `SELECT id FROM teams ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatalf("lookup team: %v", err)
	}
	return id
}

func (h *w3Harness) grantAvailability(t *testing.T, agentID, teamID int64, direction string, sessionID int64) {
	t.Helper()
	if _, err := h.pool.Exec(context.Background(), `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id)
		VALUES ($1, $2, $3, $4, $5)`, agentID, teamID, direction, h.ownerUserID, sessionID); err != nil {
		t.Fatalf("grant availability: %v", err)
	}
}

// deliver returns the contents of the message items delivered to a session
// after the given cursor, and the last cursor.
func (h *w3Harness) deliver(t *testing.T, sessionID int64, after string) (items []domain.DeliveryItem, cursor string) {
	t.Helper()
	if resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", sessionID),
		map[string]any{"deliverer": "connector"}, h.machHeaders); resp.StatusCode >= 300 {
		t.Fatalf("claim delivery status=%d body=%s", resp.StatusCode, string(raw))
	}
	res, err := h.orch.WaitConnectorDelivery(context.Background(), h.machineActor(), app.ConnectorDeliveryWaitInput{
		Wait:     0,
		Limit:    100,
		Sessions: []app.ConnectorWaitSessionInput{{SessionID: sessionID, After: after, Listening: true}},
	})
	if err != nil {
		t.Fatalf("wait delivery: %v", err)
	}
	for _, p := range res.Sessions {
		if p.SessionID == sessionID {
			items = p.Items
		}
	}
	if len(items) > 0 {
		cursor = items[len(items)-1].Cursor
	}
	return items, cursor
}

func (h *w3Harness) ack(t *testing.T, sessionID int64, cursor string) {
	t.Helper()
	res, err := h.orch.AckConnectorDelivery(context.Background(), h.machineActor(), []app.ConnectorAckInput{{SessionID: sessionID, UpTo: cursor}})
	if err != nil || len(res) != 1 || !res[0].Taken {
		t.Fatalf("ack session %d at %s: res=%+v err=%v", sessionID, cursor, res, err)
	}
}

func (h *w3Harness) putActivity(t *testing.T, sessionID int64, activity map[string]any) {
	t.Helper()
	resp, raw := rtJSON(t, h.srv, http.MethodPut, "/api/v3/connector/activity", map[string]any{
		"sessions": []map[string]any{{"session_id": sessionID, "activity": activity}},
	}, h.machHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put activity status=%d body=%s", resp.StatusCode, string(raw))
	}
}

func (h *w3Harness) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func mustStatus(t *testing.T, resp *http.Response, raw []byte, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status=%d want %d; body=%s", resp.StatusCode, want, string(raw))
	}
}

func errCode(raw []byte) string {
	var e struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Code != "" {
		return e.Code
	}
	return e.Error
}

var _ = fmt.Sprintf

func waitInput(waitSeconds int) app.ConnectorDeliveryWaitInput {
	return app.ConnectorDeliveryWaitInput{Wait: time.Duration(waitSeconds) * time.Second, Limit: 10}
}
