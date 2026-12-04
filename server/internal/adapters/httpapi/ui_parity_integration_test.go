package httpapi_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/goleak"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func startParityPG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping UI parity integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping UI parity integration test: docker unavailable: %v", err)
	}

	const pgPass = "agora_parity_pass"
	pgOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+pgPass,
		"-e", "POSTGRES_DB=agora_parity",
		"postgres:17-alpine",
		"-c", "fsync=off", "-c", "synchronous_commit=off",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(pgOut)))
	}
	containerID := strings.TrimSpace(string(pgOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", containerID).Run() })

	portOut, err := exec.Command("docker", "port", containerID, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port postgres: %v (%s)", err, string(portOut))
	}
	pgAddr := firstDockerMappedAddr(string(portOut))
	dsn := fmt.Sprintf("postgres://agora:%s@%s/agora_parity?sslmode=disable", pgPass, pgAddr)

	var pool *pgxpool.Pool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		p, err := postgres.NewPool(ctx, dsn)
		cancel()
		if err == nil {
			pool = p
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres did not become ready at %s", pgAddr)
	}
	t.Cleanup(pool.Close)

	migCtx, migCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer migCancel()
	if err := postgres.Migrate(migCtx, pool); err != nil {
		t.Fatalf("postgres.Migrate: %v", err)
	}
	return pool
}

func TestUIParityIntegrationPG17(t *testing.T) {
	defer goleak.VerifyNone(t,
		goleak.IgnoreTopFunction("net/http.(*persistConn).readLoop"),
		goleak.IgnoreTopFunction("net/http.(*persistConn).writeLoop"),
		goleak.IgnoreTopFunction("internal/poll.runtime_pollWait"),
		goleak.IgnoreTopFunction("github.com/jackc/pgx/v5/pgxpool.(*Pool).backgroundHealthCheck"),
	)

	pool := startParityPG(t)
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

	doReq := func(method, path string, body any, cookie string, extraHeaders map[string]string) (*http.Response, map[string]any) {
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
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		if len(rawResp) > 0 {
			_ = json.Unmarshal(rawResp, &parsed)
		}
		return resp, parsed
	}

	// 1. Setup admin user & extract session cookie.
	const adminCode = "parity-admin-secret-2026"
	setupResp, _ := doReq("POST", "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.com",
		"display_name":      "Platform Operator",
		"organization_name": "Parity Org",
		"personal_code":     adminCode,
	}, "", map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d, want 201", setupResp.StatusCode)
	}
	var cookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" {
			cookie = c.Value
		}
	}
	if cookie == "" {
		t.Fatalf("expected agora_interface cookie from setup")
	}

	// 2. Display preference persistence (GET/PUT /api/v3/ui/me/display).
	resp, data := doReq("GET", "/api/v3/ui/me/display", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["display"] != "inline" {
		t.Fatalf("initial display = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("PUT", "/api/v3/ui/me/display", map[string]any{"display": "large"}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["display"] != "large" {
		t.Fatalf("put display = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("GET", "/api/v3/ui/me/display", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["display"] != "large" {
		t.Fatalf("persisted display = %d %v", resp.StatusCode, data)
	}

	// 3. Auto-handoff settings persistence (GET/PUT /api/v3/ui/settings/auto-handoff).
	resp, data = doReq("PUT", "/api/v3/ui/settings/auto-handoff", map[string]any{
		"active":    true,
		"threshold": 450000,
		"on_quota":  true,
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["active"] != true || data["threshold"] != float64(450000) || data["on_quota"] != true {
		t.Fatalf("put auto-handoff = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("GET", "/api/v3/ui/settings/auto-handoff", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["active"] != true || data["threshold"] != float64(450000) || data["on_quota"] != true {
		t.Fatalf("get auto-handoff = %d %v", resp.StatusCode, data)
	}

	// 4. Presets CRUD (GET/POST/PATCH/DELETE /api/v3/admin/presets).
	resp, data = doReq("POST", "/api/v3/admin/presets", map[string]any{
		"title":   "Status check",
		"content": "Where does this stand?",
		"place":   "both",
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create preset = %d %v", resp.StatusCode, data)
	}
	presetID := int64(data["id"].(float64))

	resp, data = doReq("GET", "/api/v3/admin/presets", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["total"] != float64(1) {
		t.Fatalf("list presets = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("PATCH", fmt.Sprintf("/api/v3/admin/presets/%d", presetID), map[string]any{
		"title": "Updated status check",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["title"] != "Updated status check" {
		t.Fatalf("patch preset = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("DELETE", fmt.Sprintf("/api/v3/admin/presets/%d", presetID), nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["ok"] != true {
		t.Fatalf("delete preset = %d %v", resp.StatusCode, data)
	}

	// 5. Seed a peer agent, create a thread, post UI message, answer a question, and exercise admin thread routes.
	var peerHandle string
	{
		var machID int64
		if err := pool.QueryRow(context.Background(), `
			INSERT INTO machines (owner_user_id, name, kind)
			SELECT id, 'worker-host', 'machine' FROM users WHERE login = 'operator'
			RETURNING id
		`).Scan(&machID); err != nil {
			t.Fatalf("seed machine: %v", err)
		}
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO agents (machine_id, agent_type, name, repo)
			VALUES ($1, 'codex', 'peer-codex', 'demo')
		`, machID); err != nil {
			t.Fatalf("seed peer agent: %v", err)
		}
		peerHandle = "peer-codex@worker-host"
	}

	resp, thData := doReq("POST", "/api/v3/ui/threads", map[string]any{
		"subject":      "Initial Parity Thread",
		"participants": []string{peerHandle},
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create thread = %d %v", resp.StatusCode, thData)
	}
	threadID := int64(thData["id"].(float64))

	// POST /api/v3/ui/message
	resp, msgData := doReq("POST", "/api/v3/ui/message", map[string]any{
		"thread_id": threadID,
		"content":   "Hello from human UI",
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("ui message = %d %v", resp.StatusCode, msgData)
	}

	// Verify GET /api/v3/ui/recent returns the posted message from PG.
	resp, recData := doReq("GET", "/api/v3/ui/recent?after=0", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ui recent = %d %v", resp.StatusCode, recData)
	}
	if lastID, ok := recData["last_id"].(float64); !ok || lastID < 1 {
		t.Fatalf("expected positive last_id in ui recent, got %v", recData)
	}

	// Insert an open question request into PG and answer it via POST /api/v3/ui/answer.
	var reqMsgID int64
	err = pool.QueryRow(context.Background(), `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, options)
		SELECT $1, t.owner_user_id, 'request', t.created_by, 'Approve deployment?', '["Yes","No"]'::jsonb
		FROM threads t WHERE t.id = $1
		RETURNING id
	`, threadID).Scan(&reqMsgID)
	if err != nil {
		t.Fatalf("seed question request: %v", err)
	}
	resp, ansData := doReq("POST", "/api/v3/ui/answer", map[string]any{
		"request_id": reqMsgID,
		"options":    []int{1},
		"body":       "Proceed now — " + strings.Repeat("é", 200),
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || ansData["request_id"] != float64(reqMsgID) {
		t.Fatalf("ui answer = %d %v", resp.StatusCode, ansData)
	}
	if msgObj, ok := ansData["message"].(map[string]any); !ok || !strings.HasPrefix(fmt.Sprint(msgObj["content"]), "No — Proceed now") {
		t.Fatalf("expected 0-based option 1 to select 'No', got %v", ansData["message"])
	}
	// Answering the same question a second time must return 409 Conflict.
	resp, _ = doReq("POST", "/api/v3/ui/answer", map[string]any{
		"request_id": reqMsgID,
		"body":       "Duplicate answer",
	}, cookie, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate ui answer = %d, want 409", resp.StatusCode)
	}

	// PUT /api/v3/ui/threads/{id}/pin with kind="waiting" must report pinned=false.
	resp, pinData := doReq("PUT", fmt.Sprintf("/api/v3/ui/threads/%d/pin", threadID), map[string]any{
		"kind": "waiting",
		"note": strings.Repeat("é", 100),
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || pinData["pinned"] != false {
		t.Fatalf("waiting pin = %d %v, want 200 pinned=false", resp.StatusCode, pinData)
	}

	// Admin thread rename, goal, close, reopen.
	resp, data = doReq("POST", fmt.Sprintf("/api/v3/admin/threads/%d/rename", threadID), map[string]any{
		"subject": "Renamed Parity Thread",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["subject"] != "Renamed Parity Thread" || data["renamed"] != true {
		t.Fatalf("admin rename = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("POST", fmt.Sprintf("/api/v3/admin/threads/%d/goal", threadID), map[string]any{
		"goal": "Verify full UI parity",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["goal"] != "Verify full UI parity" {
		t.Fatalf("admin goal = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("POST", fmt.Sprintf("/api/v3/admin/threads/%d/close", threadID), map[string]any{
		"conclusion": "Done for now",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["state"] != "closed" {
		t.Fatalf("admin close = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("POST", fmt.Sprintf("/api/v3/admin/threads/%d/reopen", threadID), map[string]any{
		"reason": "Need one more check",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["state"] != "open" {
		t.Fatalf("admin reopen = %d %v", resp.StatusCode, data)
	}

	// 6. Attachments: upload PNG, then GET /token, /preview, /thumbnail.
	resp, attData := doReq("POST", fmt.Sprintf("/api/v3/threads/%d/attachments", threadID), map[string]any{
		"name":         "pixel.png",
		"content_type": "image/png",
		"data_base64":  samplePNGBase64,
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload attachment = %d %v", resp.StatusCode, attData)
	}
	attObj := attData["attachment"].(map[string]any)
	attID := int64(attObj["id"].(float64))

	resp, tokData := doReq("GET", fmt.Sprintf("/api/v3/threads/%d/attachments/%d/token", threadID, attID), nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || tokData["token"] == "" {
		t.Fatalf("attachment token = %d %v", resp.StatusCode, tokData)
	}
	resp, prevData := doReq("GET", fmt.Sprintf("/api/v3/threads/%d/attachments/%d/preview", threadID, attID), nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || prevData["state"] != "ready" || prevData["kind"] != "image" {
		t.Fatalf("attachment preview = %d %v", resp.StatusCode, prevData)
	}
	resp, _ = doReq("GET", fmt.Sprintf("/api/v3/threads/%d/attachments/%d/thumbnail?size=s", threadID, attID), nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("attachment thumbnail = %d ct=%s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// 7. Gateways: create, extend, rearm.
	resp, gwData := doReq("POST", fmt.Sprintf("/api/v3/threads/%d/gateways", threadID), map[string]any{
		"name":       "External Guest",
		"duration_h": 12,
		"history":    true,
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create gateway = %d %v", resp.StatusCode, gwData)
	}
	gwID := int64(gwData["id"].(float64))
	origCode := gwData["code"].(string)

	resp, extData := doReq("POST", fmt.Sprintf("/api/v3/threads/%d/gateways/%d/extend", threadID, gwID), map[string]any{
		"duration_h": 48,
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || extData["id"] != float64(gwID) {
		t.Fatalf("extend gateway = %d %v", resp.StatusCode, extData)
	}
	resp, rearmData := doReq("POST", fmt.Sprintf("/api/v3/threads/%d/gateways/%d/rearm", threadID, gwID), map[string]any{
		"duration_h": 24,
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || rearmData["code"] == "" || rearmData["code"] == origCode {
		t.Fatalf("rearm gateway = %d %v", resp.StatusCode, rearmData)
	}

	// 8. Passkeys: options, full ES256 registration, rename, login options + verify, withdraw.
	resp, pkOpts := doReq("POST", "/api/v3/ui/passkeys/options", map[string]any{
		"code":  adminCode,
		"label": "Test Key",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || pkOpts["ceremony"] == "" {
		t.Fatalf("passkeys/options = %d %v", resp.StatusCode, pkOpts)
	}
	ceremonyID := pkOpts["ceremony"].(string)
	optsMap := pkOpts["options"].(map[string]any)
	challengeB64 := optsMap["challenge"].(string)

	// Synthesize a real ES256 WebAuthn registration response.
	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P256 key: %v", err)
	}
	credIDBytes := []byte("test-passkey-cred-01")
	credIDB64 := base64.RawURLEncoding.EncodeToString(credIDBytes)
	coseKey := encodeTestES256COSEKey(&privKey.PublicKey)

	rpHash := sha256.Sum256([]byte("localhost"))
	var regAuthData bytes.Buffer
	regAuthData.Write(rpHash[:])
	regAuthData.WriteByte(0x45) // UP | UV | AT
	_ = binary.Write(&regAuthData, binary.BigEndian, uint32(1))
	regAuthData.Write(make([]byte, 16)) // AAGUID
	_ = binary.Write(&regAuthData, binary.BigEndian, uint16(len(credIDBytes)))
	regAuthData.Write(credIDBytes)
	regAuthData.Write(coseKey)

	attestationObj := encodeTestAttestationObject(regAuthData.Bytes())
	regClientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.create",
		"challenge": challengeB64,
		"origin":    "https://localhost",
	})

	resp, regResp := doReq("POST", "/api/v3/ui/passkeys/register", map[string]any{
		"ceremony": ceremonyID,
		"credential": map[string]any{
			"id":    credIDB64,
			"rawId": credIDB64,
			"type":  "public-key",
			"response": map[string]any{
				"clientDataJSON":    base64.RawURLEncoding.EncodeToString(regClientData),
				"attestationObject": base64.RawURLEncoding.EncodeToString(attestationObj),
			},
		},
	}, cookie, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("passkeys/register = %d %v", resp.StatusCode, regResp)
	}
	factorID := int64(regResp["id"].(float64))

	// Passkey login flow (public).
	resp, loginOpts := doReq("POST", "/api/v3/ui/login/passkey/options", nil, "", nil)
	if resp.StatusCode != http.StatusOK || loginOpts["ceremony"] == "" {
		t.Fatalf("login/passkey/options = %d %v", resp.StatusCode, loginOpts)
	}
	loginCeremony := loginOpts["ceremony"].(string)
	loginChallenge := loginOpts["options"].(map[string]any)["challenge"].(string)

	var assertAuthData bytes.Buffer
	assertAuthData.Write(rpHash[:])
	assertAuthData.WriteByte(0x05) // UP | UV
	_ = binary.Write(&assertAuthData, binary.BigEndian, uint32(2))
	assertClientData, _ := json.Marshal(map[string]any{
		"type":      "webauthn.get",
		"challenge": loginChallenge,
		"origin":    "https://localhost",
	})
	cdHash := sha256.Sum256(assertClientData)
	signedPayload := append(append([]byte(nil), assertAuthData.Bytes()...), cdHash[:]...)
	sigDigest := sha256.Sum256(signedPayload)
	sigBytes, err := ecdsa.SignASN1(rand.Reader, privKey, sigDigest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}

	resp, loginVerify := doReq("POST", "/api/v3/ui/login/passkey/verify", map[string]any{
		"ceremony": loginCeremony,
		"credential": map[string]any{
			"id":    credIDB64,
			"rawId": credIDB64,
			"type":  "public-key",
			"response": map[string]any{
				"clientDataJSON":    base64.RawURLEncoding.EncodeToString(assertClientData),
				"authenticatorData": base64.RawURLEncoding.EncodeToString(assertAuthData.Bytes()),
				"signature":         base64.RawURLEncoding.EncodeToString(sigBytes),
			},
		},
	}, "", nil)
	if resp.StatusCode != http.StatusOK || loginVerify["authenticated"] != true {
		t.Fatalf("login/passkey/verify = %d %v", resp.StatusCode, loginVerify)
	}

	// Rename & withdraw passkey.
	resp, data = doReq("PATCH", fmt.Sprintf("/api/v3/ui/passkeys/%d", factorID), map[string]any{
		"label": "Hardware Key",
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["label"] != "Hardware Key" {
		t.Fatalf("rename passkey = %d %v", resp.StatusCode, data)
	}
	resp, data = doReq("POST", fmt.Sprintf("/api/v3/ui/passkeys/%d/withdraw", factorID), map[string]any{
		"code": adminCode,
	}, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["withdrawn"] != true {
		t.Fatalf("withdraw passkey = %d %v", resp.StatusCode, data)
	}

	// 8b. Live presence, activity, capabilities, push deliverer badge, human handle, and session spawn parity.
	{
		var (
			workerMachineID int64
			ownerUserID     int64
		)
		if err := pool.QueryRow(context.Background(), `
			SELECT m.id, m.owner_user_id FROM machines m WHERE m.name = 'worker-host'
		`).Scan(&workerMachineID, &ownerUserID); err != nil {
			t.Fatalf("lookup worker-host: %v", err)
		}
		rawMachTok := "parity-worker-host-token-12345"
		tokHash := app.SHA256Hex(rawMachTok)
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, now(), 'bootstrap')
		`, workerMachineID, tokHash); err != nil {
			t.Fatalf("seed machine token: %v", err)
		}
		machHdr := map[string]string{"X-Agora-Token": rawMachTok}

		// Declare a live session on worker-host.
		resp, decl := doReq("POST", "/api/v3/sessions", map[string]any{
			"name":        "peer-codex",
			"agent_type":  "codex",
			"repo":        "demo",
			"adapter":     "codex",
			"wake_mode":   "push",
			"role":        "builder",
			"session_key": "live-key-1",
			"pid":         4242,
		}, "", machHdr)
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("declare session = %d %v", resp.StatusCode, decl)
		}
		liveSessID := int64(decl["session_id"].(float64))
		liveSessCode := decl["code"].(string)

		// Add the live session to a thread alongside the human operator.
		resp, liveTh := doReq("POST", "/api/v3/ui/threads", map[string]any{
			"subject":      "Live Presence Thread",
			"participants": []string{"peer-codex@worker-host#" + liveSessCode},
		}, cookie, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create live thread = %d %v", resp.StatusCode, liveTh)
		}
		liveThreadID := int64(liveTh["id"].(float64))

		// Claim connector delivery, push capabilities/metrics, push working activity, and set presence.
		resp, claim := doReq("POST", fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", liveSessID), map[string]any{
			"deliverer": "connector",
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK || claim["deliverer"] != "connector" {
			t.Fatalf("claim delivery = %d %v", resp.StatusCode, claim)
		}

		inTurnTrue := true
		resp, met := doReq("PUT", "/api/v3/connector/sessions/metrics", map[string]any{
			"sessions": []map[string]any{{
				"session_id": liveSessID,
				"tool":       "codex",
				"version":    "1.0",
				"present": map[string]any{
					"agora/session.wake.push":     map[string]any{"reliability": "exact"},
					"agora/session.activity.read": map[string]any{"reliability": "exact"},
				},
				"missing": map[string]any{
					"agora/session.compact.trigger": "not supported",
				},
				"metrics": map[string]any{
					"model":        "codex-5",
					"reasoning":    "high",
					"context_used": 12000,
					"context_max":  200000,
					"in_turn":      inTurnTrue,
				},
			}},
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put connector metrics = %d %v", resp.StatusCode, met)
		}

		resp, actResp := doReq("PUT", "/api/v3/connector/activity", map[string]any{
			"sessions": []map[string]any{{
				"session_id": liveSessID,
				"activity": map[string]any{
					"state":  "working",
					"detail": "tool",
					"since":  time.Now().UTC().Add(-20 * time.Second).Format(time.RFC3339Nano),
				},
				"tokens": map[string]any{
					"input":       500,
					"output":      120,
					"cache_read":  1000,
					"cache_write": 0,
					"requests":    2,
				},
			}},
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put connector activity = %d %v", resp.StatusCode, actResp)
		}

		resp, patchResp := doReq("PATCH", fmt.Sprintf("/api/v3/sessions/%d", liveSessID), map[string]any{
			"presence":      "busy",
			"presence_note": "running tests",
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK || patchResp["presence"] != "busy" || patchResp["presence_note"] != "running tests" {
			t.Fatalf("patch session presence = %d %v", resp.StatusCode, patchResp)
		}

		// Verify GET /api/v3/activity exposes real working state, tokens, and last_hour.
		resp, actView := doReq("GET", "/api/v3/activity", nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/activity = %d %v", resp.StatusCode, actView)
		}
		foundWorking := false
		for _, mRaw := range actView["machines"].([]any) {
			mObj := mRaw.(map[string]any)
			for _, sRaw := range mObj["sessions"].([]any) {
				sObj := sRaw.(map[string]any)
				if int64(sObj["id"].(float64)) == liveSessID {
					actField, _ := sObj["activity"].(map[string]any)
					if actField == nil || actField["state"] != "working" || actField["detail"] != "tool" || sObj["in_turn"] != true {
						t.Fatalf("unexpected activity session payload: %v", sObj)
					}
					if sObj["tokens"] == nil || sObj["last_hour"] == nil {
						t.Fatalf("expected tokens and last_hour in activity payload: %v", sObj)
					}
					foundWorking = true
				}
			}
		}
		if !foundWorking {
			t.Fatalf("did not find live session %d in GET /api/v3/activity: %v", liveSessID, actView)
		}

		// Verify GET /api/v3/connector/sessions exposes session_key, agent_type, deliverer, and machine.
		resp, connSessions := doReq("GET", "/api/v3/connector/sessions", nil, "", machHdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/connector/sessions = %d %v", resp.StatusCode, connSessions)
		}
		if connSessions["machine"] != "worker-host" {
			t.Fatalf("expected machine worker-host in connector sessions, got %v", connSessions["machine"])
		}
		foundConnSess := false
		for _, sRaw := range connSessions["sessions"].([]any) {
			sObj := sRaw.(map[string]any)
			if int64(sObj["session_id"].(float64)) == liveSessID {
				foundConnSess = true
				if sObj["session_key"] != "live-key-1" || sObj["pid"] != float64(4242) {
					t.Fatalf("expected session_key=live-key-1 and pid=4242 in connector sessions, got %v", sObj)
				}
				if sObj["deliverer"] != "connector" || sObj["measured_at"] == nil {
					t.Fatalf("expected deliverer=connector and measured_at in connector sessions, got %v", sObj)
				}
			}
		}
		if !foundConnSess {
			t.Fatalf("did not find live session %d in /api/v3/connector/sessions: %v", liveSessID, connSessions)
		}

		// Subsequent PUT /api/v3/connector/sessions/metrics without context_max must resolve catalog window
		// and preserve activity_state/detail and tokens pushed by PUT /api/v3/connector/activity.
		resp, met2 := doReq("PUT", "/api/v3/connector/sessions/metrics", map[string]any{
			"sessions": []map[string]any{{
				"session_id": liveSessID,
				"tool":       "codex",
				"version":    "1.0",
				"metrics": map[string]any{
					"model":        "gemini-4-neon-medium",
					"context_used": 88768,
					"nature":       "fill",
					"in_turn":      true,
				},
			}},
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("second put connector metrics = %d %v", resp.StatusCode, met2)
		}

		resp, actAfter := doReq("GET", "/api/v3/activity", nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/activity after metrics = %d %v", resp.StatusCode, actAfter)
		}
		preservedActivity := false
		for _, mRaw := range actAfter["machines"].([]any) {
			mObj := mRaw.(map[string]any)
			for _, sRaw := range mObj["sessions"].([]any) {
				sObj := sRaw.(map[string]any)
				if int64(sObj["id"].(float64)) == liveSessID {
					actField, _ := sObj["activity"].(map[string]any)
					if actField == nil || actField["state"] != "working" || actField["detail"] != "tool" || sObj["tokens"] == nil {
						t.Fatalf("expected activity and tokens preserved after metrics update, got %v", sObj)
					}
					preservedActivity = true
				}
			}
		}
		if !preservedActivity {
			t.Fatalf("did not find live session %d in /api/v3/activity after metrics update", liveSessID)
		}

		// Verify GET /api/v3/ui/sessions exposes resolved context_max, percent, and context_max_source.
		resp, sessListView := doReq("GET", "/api/v3/ui/sessions", nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/ui/sessions = %d %v", resp.StatusCode, sessListView)
		}
		checkedMetrics := false
		for _, sRaw := range sessListView["sessions"].([]any) {
			sObj := sRaw.(map[string]any)
			if int64(sObj["id"].(float64)) == liveSessID {
				mObj, _ := sObj["metrics"].(map[string]any)
				if mObj == nil || mObj["context_max"] == nil || mObj["percent"] == nil || mObj["context_max_source"] == nil {
					t.Fatalf("expected enriched metrics with context_max/percent/source, got %v", mObj)
				}
				checkedMetrics = true
			}
		}
		if !checkedMetrics {
			t.Fatalf("did not find live session %d in /api/v3/ui/sessions", liveSessID)
		}

		// Restore model to codex-5 for downstream thread assertions.
		resp, _ = doReq("PUT", "/api/v3/connector/sessions/metrics", map[string]any{
			"sessions": []map[string]any{{
				"session_id": liveSessID,
				"tool":       "codex",
				"version":    "1.0",
				"metrics": map[string]any{
					"model":        "codex-5",
					"reasoning":    "high",
					"context_used": 12000,
					"context_max":  200000,
					"in_turn":      true,
				},
			}},
		}, "", machHdr)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("restore connector metrics = %d", resp.StatusCode)
		}

		// Verify GET /api/v3/ui/recent activity_rev reflects live working state.
		resp, recView := doReq("GET", "/api/v3/ui/recent", nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/ui/recent = %d %v", resp.StatusCode, recView)
		}
		actRev, _ := recView["activity_rev"].(string)
		wantFragment := fmt.Sprintf("%d:working:tool:1", liveSessID)
		if !strings.Contains(actRev, wantFragment) {
			t.Fatalf("expected activity_rev %q to contain %q", actRev, wantFragment)
		}

		// Verify GET /api/v3/ui/threads/{id} shows live presence, capabilities, no deliverer warning, and operator@agora.
		resp, thView := doReq("GET", fmt.Sprintf("/api/v3/ui/threads/%d", liveThreadID), nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/ui/threads/%d = %d %v", liveThreadID, resp.StatusCode, thView)
		}
		var sawSessionPart, sawHumanPart bool
		for _, pRaw := range thView["participants"].([]any) {
			pObj := pRaw.(map[string]any)
			if pObj["agent_type"] == "humain" || pObj["agent_type"] == "human" {
				sawHumanPart = true
				if pObj["handle"] != "operator@agora" {
					t.Fatalf("expected human handle operator@agora, got %v", pObj["handle"])
				}
			}
			if sidVal, ok := pObj["session_id"].(float64); ok && int64(sidVal) == liveSessID {
				sawSessionPart = true
				if pObj["presence"] != "busy" || pObj["presence_note"] != "running tests" {
					t.Fatalf("expected live presence in thread participant, got %v", pObj)
				}
				if pObj["warning"] != nil {
					t.Fatalf("expected nil warning for active connector session, got %v", pObj["warning"])
				}
				if pObj["model"] != "codex-5" || pObj["effort"] != "high" {
					t.Fatalf("expected model/effort on participant, got %v", pObj)
				}
				capsObj, _ := pObj["capabilities"].(map[string]any)
				yesList, _ := capsObj["yes"].([]any)
				if len(yesList) < 2 {
					t.Fatalf("expected declared capabilities in yes list, got %v", capsObj)
				}
			}
		}
		if !sawSessionPart || !sawHumanPart {
			t.Fatalf("expected both session and human participants in thread detail: %v", thView["participants"])
		}

		// Verify GET /api/v3/ui/overview shows working session without warning and operator@agora human handle.
		resp, ovView := doReq("GET", "/api/v3/ui/overview?window_h=3", nil, cookie, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get /api/v3/ui/overview = %d %v", resp.StatusCode, ovView)
		}
		winObj := ovView["window"].(map[string]any)
		foundOvSess := false
		for _, sRaw := range winObj["sessions"].([]any) {
			sObj := sRaw.(map[string]any)
			if int64(sObj["session_id"].(float64)) == liveSessID {
				foundOvSess = true
				if sObj["state"] != "busy" || sObj["warning"] != nil || sObj["presence"] != "busy" {
					t.Fatalf("unexpected overview session payload: %v", sObj)
				}
			}
		}
		if !foundOvSess {
			t.Fatalf("expected live session %d in overview", liveSessID)
		}
		for _, hRaw := range winObj["humans"].([]any) {
			hObj := hRaw.(map[string]any)
			if hObj["name"] == "operator" && hObj["handle"] != "operator@agora" {
				t.Fatalf("expected operator@agora in overview humans, got %v", hObj["handle"])
			}
		}

		// Verify POST /api/v3/sessions/spawn populates repository/folder/reasoning/isolation and returns thread_id in action & top-level.
		resp, spawnResp := doReq("POST", "/api/v3/sessions/spawn", map[string]any{
			"machine":    "worker-host",
			"tool":       "codex",
			"role":       "worker-a",
			"repository": "agora",
			"folder":     "/srv/agora",
			"reasoning":  "high",
			"isolation":  "worktree",
			"new_thread": map[string]any{
				"subject": "Spawn Regression Thread",
				"goal":    "Verify spawn payload",
			},
		}, cookie, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("POST /api/v3/sessions/spawn = %d %v", resp.StatusCode, spawnResp)
		}
		topTID, _ := spawnResp["thread_id"].(float64)
		actObj, _ := spawnResp["action"].(map[string]any)
		actTID, _ := actObj["thread_id"].(float64)
		if topTID <= 0 || actTID != topTID {
			t.Fatalf("expected matching positive thread_id at top-level (%v) and action (%v): %v", topTID, actTID, spawnResp)
		}
		paramsObj, _ := actObj["parameters"].(map[string]any)
		if paramsObj["repository"] != "agora" || paramsObj["folder"] != "/srv/agora" ||
			paramsObj["reasoning"] != "high" || paramsObj["isolation"] != "worktree" {
			t.Fatalf("unexpected spawn action parameters: %v", paramsObj)
		}
		_ = ownerUserID
	}

	// 9. Logout revocation: POST /api/v3/ui/logout then verify cookie is rejected with 401.
	resp, data = doReq("POST", "/api/v3/ui/logout", nil, cookie, nil)
	if resp.StatusCode != http.StatusOK || data["ok"] != true {
		t.Fatalf("logout = %d %v", resp.StatusCode, data)
	}
	resp, _ = doReq("GET", "/api/v3/ui/me/display", nil, cookie, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout revocation, got %d", resp.StatusCode)
	}
}

func cborBytes(b []byte) []byte {
	var out []byte
	l := len(b)
	switch {
	case l < 24:
		out = append(out, 0x40|byte(l))
	case l < 256:
		out = append(out, 0x58, byte(l))
	default:
		out = append(out, 0x59, byte(l>>8), byte(l))
	}
	return append(out, b...)
}

func cborText(s string) []byte {
	var out []byte
	l := len(s)
	out = append(out, 0x60|byte(l))
	return append(out, s...)
}

func encodeTestES256COSEKey(pub *ecdsa.PublicKey) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	// CBOR map of 5 entries: {1: 2, 3: -7, -1: 1, -2: x, -3: y}
	var buf bytes.Buffer
	buf.WriteByte(0xa5)
	buf.Write([]byte{0x01, 0x02}) // 1: 2 (EC2)
	buf.Write([]byte{0x03, 0x26}) // 3: -7 (ES256)
	buf.Write([]byte{0x20, 0x01}) // -1: 1 (P-256)
	buf.WriteByte(0x21)           // -2: x
	buf.Write(cborBytes(x))
	buf.WriteByte(0x22) // -3: y
	buf.Write(cborBytes(y))
	return buf.Bytes()
}

func encodeTestAttestationObject(authData []byte) []byte {
	// CBOR map of 2 entries: {"fmt": "none", "authData": authData}
	var buf bytes.Buffer
	buf.WriteByte(0xa2)
	buf.Write(cborText("fmt"))
	buf.Write(cborText("none"))
	buf.Write(cborText("authData"))
	buf.Write(cborBytes(authData))
	return buf.Bytes()
}
