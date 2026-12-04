package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const samplePNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func startContentTestInfra(t *testing.T) (*pgxpool.Pool, *s3.ObjectStore) {
	t.Helper()

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping content integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping content integration test: docker daemon unavailable: %v", err)
	}

	// Start PostgreSQL 17 container.
	const pgPass = "agora_b3_pass"
	pgOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+pgPass,
		"-e", "POSTGRES_DB=agora_b3",
		"postgres:17-alpine",
		"-c", "fsync=off", "-c", "synchronous_commit=off",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(pgOut)))
	}
	pgContainer := strings.TrimSpace(string(pgOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", pgContainer).Run() })

	pgPortOut, err := exec.Command("docker", "port", pgContainer, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port postgres: %v (%s)", err, string(pgPortOut))
	}
	pgAddr := firstDockerMappedAddr(string(pgPortOut))
	dsn := fmt.Sprintf("postgres://agora:%s@%s/agora_b3?sslmode=disable", pgPass, pgAddr)

	var pool *pgxpool.Pool
	pgDeadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(pgDeadline) {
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

	// Start MinIO container.
	const (
		minioUser = "minioadmin"
		minioPass = "minioadmin123"
	)
	minioOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "MINIO_ROOT_USER="+minioUser,
		"-e", "MINIO_ROOT_PASSWORD="+minioPass,
		"quay.io/minio/minio:latest",
		"server", "/data",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start minio container: %v (%s)", err, strings.TrimSpace(string(minioOut)))
	}
	minioContainer := strings.TrimSpace(string(minioOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", minioContainer).Run() })

	minioPortOut, err := exec.Command("docker", "port", minioContainer, "9000/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port minio: %v (%s)", err, string(minioPortOut))
	}
	minioAddr := firstDockerMappedAddr(string(minioPortOut))

	store, err := s3.NewObjectStore(s3.Config{
		Endpoint:       minioAddr,
		AccessKey:      minioUser,
		SecretKey:      minioPass,
		Bucket:         "agora-b3-test",
		RequestTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("s3.NewObjectStore: %v", err)
	}
	t.Cleanup(store.CloseIdleConnections)

	minioDeadline := time.Now().Add(30 * time.Second)
	var bucketReady bool
	for time.Now().Before(minioDeadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := store.EnsureBucket(ctx)
		cancel()
		if err == nil {
			bucketReady = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !bucketReady {
		t.Fatalf("minio did not become ready at %s", minioAddr)
	}

	return pool, store
}

func firstDockerMappedAddr(portOutput string) string {
	for _, line := range strings.Split(portOutput, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if host, port, err := net.SplitHostPort(line); err == nil {
			if host == "0.0.0.0" || host == "::" {
				host = "127.0.0.1"
			}
			return net.JoinHostPort(host, port)
		}
	}
	return ""
}

func TestContentAndAccessIntegration(t *testing.T) {
	pool, objStore := startContentTestInfra(t)

	clk := ports.RealClock{}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	secretRing, err := domain.NewSecretKeyRing("test-v1", bytes.Repeat([]byte{0x42}, domain.SecretKeySizeBytes))
	if err != nil {
		t.Fatalf("NewSecretKeyRing: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test-v3")
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretRing)

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-v3",
		Clock:      clk,
		Logger:     logger,
		Auth:       authSvc,
		Enrollment: enrollSvc,
		Machines:   machineSvc,
		Sessions:   sessionSvc,
		Content:    contentSvc,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	httpClient := srv.Client()

	doReq := func(method, path string, body []byte, contentType string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new request %s %s: %v", method, path, err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read body %s %s: %v", method, path, err)
		}
		return resp, raw
	}

	doJSON := func(method, path string, payload any, headers map[string]string) (*http.Response, map[string]any, []byte) {
		t.Helper()
		var body []byte
		ct := ""
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			ct = "application/json"
		}
		resp, raw := doReq(method, path, body, ct, headers)
		var out map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &out)
		}
		return resp, out, raw
	}

	// 1. Setup operator + enroll machine + declare alice & bob sessions.
	setupResp, setupJSON, setupRaw := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.com",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "operator-secret-code-2026",
	}, map[string]string{"X-Agora-Interface": "1"})
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d, body = %s", setupResp.StatusCode, string(setupRaw))
	}
	var opCookie string
	for _, c := range setupResp.Cookies() {
		if c.Name == "agora_interface" {
			opCookie = c.Value
		}
	}
	if opCookie == "" {
		t.Fatal("missing agora_interface cookie from setup")
	}
	opUserID := int64(setupJSON["user"].(map[string]any)["id"].(float64))
	opHeaders := map[string]string{
		"Cookie":            "agora_interface=" + opCookie,
		"X-Agora-Interface": "1",
	}

	_, enrJSON, enrRaw := doJSON(http.MethodPost, "/api/v3/enroll", map[string]any{
		"machine": "workstation",
		"account": "operator",
	}, nil)
	userCode, _ := enrJSON["user_code"].(string)
	deviceCode, _ := enrJSON["device_code"].(string)
	if userCode == "" || deviceCode == "" {
		t.Fatalf("invalid enroll response: %s", string(enrRaw))
	}
	appResp, _, appRaw := doJSON(http.MethodPost, "/api/v3/admin/enrollments/"+userCode+"/approve", map[string]any{}, opHeaders)
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("approve status = %d, body = %s", appResp.StatusCode, string(appRaw))
	}
	tokResp, tokJSON, tokRaw := doJSON(http.MethodPost, "/api/v3/enroll/token", map[string]any{"device_code": deviceCode}, nil)
	if tokResp.StatusCode != http.StatusOK {
		t.Fatalf("enroll token status = %d, body = %s", tokResp.StatusCode, string(tokRaw))
	}
	machineToken := tokJSON["token"].(string)

	declareSession := func(agentType, name, role string) (int64, map[string]string) {
		resp, out, raw := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
			"agent_type": agentType,
			"name":       name,
			"repo":       "agora",
			"role":       role,
		}, map[string]string{"X-Agora-Token": machineToken})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("declare session %s: status = %d, body = %s", name, resp.StatusCode, string(raw))
		}
		sid := int64(out["session_id"].(float64))
		return sid, map[string]string{
			"X-Agora-Token":   machineToken,
			"X-Agora-Session": strconv.FormatInt(sid, 10),
		}
	}

	aliceSessID, aliceHdr := declareSession("gemini", "alice", "author")
	bobSessID, bobHdr := declareSession("codex", "bob", "reviewer")

	// Insert Thread A (alice & bob participating) and Thread B directly in PG.
	ctx := context.Background()
	var aliceAgentID, bobAgentID int64
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, aliceSessID).Scan(&aliceAgentID); err != nil {
		t.Fatalf("lookup alice agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, bobSessID).Scan(&bobAgentID); err != nil {
		t.Fatalf("lookup bob agent: %v", err)
	}

	var threadAID, threadBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		VALUES ('Content Thread A', $1, $2, 'personal', $3)
		RETURNING id
	`, aliceAgentID, aliceSessID, opUserID).Scan(&threadAID); err != nil {
		t.Fatalf("insert thread A: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_session, scope, owner_user_id)
		VALUES ('Private Thread B', $1, $2, 'personal', $3)
		RETURNING id
	`, aliceAgentID, aliceSessID, opUserID).Scan(&threadBID); err != nil {
		t.Fatalf("insert thread B: %v", err)
	}
	for _, pair := range [][2]int64{{aliceAgentID, aliceSessID}, {bobAgentID, bobSessID}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
			VALUES ($1, $2, $3, 'member')
		`, threadAID, pair[0], pair[1]); err != nil {
			t.Fatalf("add participant: %v", err)
		}
	}

	// 2. Documents & Versions
	t.Run("DocumentsAndVersions", func(t *testing.T) {
		resp, docJSON, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadAID), map[string]any{
			"title":   "Architecture Spec",
			"content": "# Version 1\n\nInitial draft.",
		}, aliceHdr)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("deposit doc status = %d, body = %s", resp.StatusCode, string(raw))
		}
		docID := int64(docJSON["id"].(float64))
		if v := int64(docJSON["version"].(float64)); v != 1 {
			t.Fatalf("version = %d, want 1", v)
		}

		// List via agent and UI routes.
		respList, listJSON, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/documents", threadAID), nil, opHeaders)
		if respList.StatusCode != http.StatusOK || int(listJSON["total"].(float64)) != 1 {
			t.Fatalf("UI list docs status=%d body=%v", respList.StatusCode, listJSON)
		}

		// Read v1 by bob.
		respGet1, _, rawGet1 := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadAID, docID), nil, bobHdr)
		if respGet1.StatusCode != http.StatusOK || !strings.Contains(string(rawGet1), "Initial draft.") {
			t.Fatalf("GET doc v1 status=%d body=%s", respGet1.StatusCode, string(rawGet1))
		}

		// Same-account participant bob can collaboratively deposit v2.
		respV2Bob, v2BobJSON, rawV2Bob := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadAID, docID), map[string]any{
			"content": "# Version 2\n\nCollaborative edit by bob.",
		}, bobHdr)
		if respV2Bob.StatusCode != http.StatusOK {
			t.Fatalf("same-account version status = %d, body = %s, want 200", respV2Bob.StatusCode, string(rawV2Bob))
		}
		if v := int64(v2BobJSON["version"].(float64)); v != 2 {
			t.Fatalf("v2 version = %d, want 2", v)
		}

		// Author deposits v3.
		respV2, v2JSON, rawV2 := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadAID, docID), map[string]any{
			"title":   "Architecture Spec",
			"content": "# Version 3\n\nUpdated specification.",
		}, aliceHdr)
		if respV2.StatusCode != http.StatusOK {
			t.Fatalf("POST doc v3 status = %d, body = %s", respV2.StatusCode, string(rawV2))
		}
		if v := int64(v2JSON["version"].(float64)); v != 3 {
			t.Fatalf("v3 version = %d, want 3", v)
		}

		// Read v2 by bob.
		respGet2, _, rawGet2 := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadAID, docID), nil, bobHdr)
		if respGet2.StatusCode != http.StatusOK || !strings.Contains(string(rawGet2), "Updated specification.") {
			t.Fatalf("GET doc v2 status=%d body=%s", respGet2.StatusCode, string(rawGet2))
		}
	})

	// 3. Attachments on real MinIO S3 (raw binary, multipart, base64 JSON)
	t.Run("AttachmentsMinIO", func(t *testing.T) {
		pngBytes, err := base64.StdEncoding.DecodeString(samplePNGBase64)
		if err != nil {
			t.Fatalf("decode sample png: %v", err)
		}

		// Raw binary upload (exact contract harness style).
		upPath := fmt.Sprintf("/api/v3/threads/%d/attachments?name=%s", threadAID, url.QueryEscape("pixel.png"))
		respUp, rawUp := doReq(http.MethodPost, upPath, pngBytes, "image/png", aliceHdr)
		if respUp.StatusCode != http.StatusCreated {
			t.Fatalf("raw upload status = %d, body = %s", respUp.StatusCode, string(rawUp))
		}
		var upMap map[string]any
		_ = json.Unmarshal(rawUp, &upMap)
		attObj := upMap["attachment"].(map[string]any)
		attID := int64(attObj["id"].(float64))
		if sha, _ := attObj["sha256"].(string); len(sha) != 64 {
			t.Fatalf("expected 64-char sha256, got %q", sha)
		}

		// Multipart upload.
		var mpBuf bytes.Buffer
		mpWriter := multipart.NewWriter(&mpBuf)
		part, err := mpWriter.CreateFormFile("file", "note.txt")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = part.Write([]byte("hello multipart"))
		_ = mpWriter.Close()
		respMP, rawMP := doReq(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments", threadAID), mpBuf.Bytes(), mpWriter.FormDataContentType(), aliceHdr)
		if respMP.StatusCode != http.StatusCreated {
			t.Fatalf("multipart upload status = %d, body = %s", respMP.StatusCode, string(rawMP))
		}

		// Base64 JSON upload.
		respB64, _, rawB64 := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments", threadAID), map[string]any{
			"name":         "inline.png",
			"content_type": "image/png",
			"data_base64":  samplePNGBase64,
		}, aliceHdr)
		if respB64.StatusCode != http.StatusCreated {
			t.Fatalf("base64 upload status = %d, body = %s", respB64.StatusCode, string(rawB64))
		}

		// List attachments.
		respList, listJSON, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments", threadAID), nil, bobHdr)
		if respList.StatusCode != http.StatusOK {
			t.Fatalf("list attachments status = %d", respList.StatusCode)
		}
		items := listJSON["items"].([]any)
		if len(items) < 3 {
			t.Fatalf("expected at least 3 attachments, got %d", len(items))
		}

		// Download and verify byte-for-byte integrity from MinIO.
		respDown, rawDown := doReq(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadAID, attID), nil, "", bobHdr)
		if respDown.StatusCode != http.StatusOK {
			t.Fatalf("download status = %d", respDown.StatusCode)
		}
		if !bytes.Equal(rawDown, pngBytes) {
			t.Fatalf("downloaded bytes mismatch: got %d, want %d", len(rawDown), len(pngBytes))
		}

		// Issue signed ?token= and download with browser session cookie ONLY (no X-Agora-Interface header),
		// mimicking <img>/<a> subresource requests.
		respTok, tokJSON, rawTok := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/token", threadAID, attID), nil, opHeaders)
		if respTok.StatusCode != http.StatusOK {
			t.Fatalf("attachment token status = %d, body = %s", respTok.StatusCode, string(rawTok))
		}
		signedTok, _ := tokJSON["token"].(string)
		if signedTok == "" {
			t.Fatalf("expected non-empty signed attachment token, got %v", tokJSON)
		}
		cookieOnlyHdr := map[string]string{"Cookie": "agora_interface=" + opCookie}
		respSignedDown, rawSignedDown := doReq(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d?token=%s", threadAID, attID, url.QueryEscape(signedTok)), nil, "", cookieOnlyHdr)
		if respSignedDown.StatusCode != http.StatusOK {
			t.Fatalf("signed download with browser cookie status = %d, body = %s", respSignedDown.StatusCode, string(rawSignedDown))
		}
		if !bytes.Equal(rawSignedDown, pngBytes) {
			t.Fatalf("signed download bytes mismatch")
		}
		respSignedThumb, rawSignedThumb := doReq(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s&token=%s", threadAID, attID, url.QueryEscape(signedTok)), nil, "", cookieOnlyHdr)
		if respSignedThumb.StatusCode != http.StatusOK || len(rawSignedThumb) == 0 {
			t.Fatalf("signed thumbnail with browser cookie status = %d, len = %d", respSignedThumb.StatusCode, len(rawSignedThumb))
		}
		respBadTok, _ := doReq(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d?token=invalid-token", threadAID, attID), nil, "", cookieOnlyHdr)
		if respBadTok.StatusCode != http.StatusUnauthorized {
			t.Fatalf("invalid signed token with cookie status = %d, want 401", respBadTok.StatusCode)
		}
	})

	// 4. Review Decks, Blocks, Verdicts (403 agent vs 200 operator), Remarks, Proposals
	t.Run("ReviewDecksVerdictsRemarksProposals", func(t *testing.T) {
		respDeck, deckJSON, rawDeck := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
			"title": "Design Review Deck",
		}, aliceHdr)
		if respDeck.StatusCode != http.StatusCreated {
			t.Fatalf("create deck status = %d, body = %s", respDeck.StatusCode, string(rawDeck))
		}
		deckID := int64(deckJSON["id"].(float64))

		respBlk, blkJSON, rawBlk := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID), map[string]any{
			"type":    "texte",
			"content": "## Proposal A\n\nUse clean hexagonal ports.",
		}, aliceHdr)
		if respBlk.StatusCode != http.StatusCreated {
			t.Fatalf("add block status = %d, body = %s", respBlk.StatusCode, string(rawBlk))
		}
		blkObj := blkJSON["block"].(map[string]any)
		blockID := int64(blkObj["id"].(float64))
		blockVer := int64(blkObj["version"].(float64))

		// GET deck contains the block.
		respGetDeck, getDeckJSON, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, deckID), nil, bobHdr)
		if respGetDeck.StatusCode != http.StatusOK || len(getDeckJSON["blocks"].([]any)) != 1 {
			t.Fatalf("GET deck status=%d body=%v", respGetDeck.StatusCode, getDeckJSON)
		}

		// Agent cannot set block verdict: strict 403.
		respAgentVerdict, agentErrJSON, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadAID, blockID), map[string]any{
			"status":  "kept",
			"version": blockVer,
		}, bobHdr)
		if respAgentVerdict.StatusCode != http.StatusForbidden || agentErrJSON["error"] != "human_only" {
			t.Fatalf("agent verdict status=%d body=%v, want 403 human_only", respAgentVerdict.StatusCode, agentErrJSON)
		}

		// Operator sets verdict: 200 OK.
		respOpVerdict, opVerdictJSON, rawOpVerdict := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blockID), map[string]any{
			"status":  "kept",
			"version": blockVer,
		}, opHeaders)
		if respOpVerdict.StatusCode != http.StatusOK {
			t.Fatalf("operator verdict status=%d body=%s", respOpVerdict.StatusCode, string(rawOpVerdict))
		}
		updatedBlk := opVerdictJSON["block"].(map[string]any)
		if updatedBlk["status"] != "kept" || int64(updatedBlk["version"].(float64)) != blockVer+1 {
			t.Fatalf("unexpected updated block: %v", updatedBlk)
		}

		// Stale version rejected with 409.
		respStale, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blockID), map[string]any{
			"status":  "discarded",
			"version": blockVer,
		}, opHeaders)
		if respStale.StatusCode != http.StatusConflict {
			t.Fatalf("stale version status = %d, want 409", respStale.StatusCode)
		}

		// Operator sets verdict "a_refaire" (legacy alias normalized to "to_redo"): 200 OK.
		respRedo, redoJSON, rawRedo := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blockID), map[string]any{
			"status":  "a_refaire",
			"version": blockVer + 1,
		}, opHeaders)
		if respRedo.StatusCode != http.StatusOK {
			t.Fatalf("operator a_refaire verdict status=%d body=%s", respRedo.StatusCode, string(rawRedo))
		}
		if redoJSON["block"].(map[string]any)["status"] != "to_redo" {
			t.Fatalf("expected status to_redo, got %v", redoJSON["block"])
		}

		// Custom choices on a decide deck are preserved in JSON output.
		respCustomDeck, customDeckJSON, rawCustomDeck := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
			"title": "Custom Choices Deck",
			"choices": []map[string]string{
				{"key": "ship", "label": "Ship it"},
				{"key": "revise", "label": "Revise"},
			},
		}, aliceHdr)
		if respCustomDeck.StatusCode != http.StatusCreated {
			t.Fatalf("create custom deck status = %d, body = %s", respCustomDeck.StatusCode, string(rawCustomDeck))
		}
		customChoices := customDeckJSON["choices"].([]any)
		if len(customChoices) != 2 || customChoices[0].(map[string]any)["key"] != "ship" {
			t.Fatalf("expected custom choice 'ship' to be preserved, got %v", customChoices)
		}

		// Adding an attachment block referencing a missing attachment returns 404 (not 500).
		respMissingAtt, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID), map[string]any{
			"type":       "attachment",
			"attachment": 999999,
		}, aliceHdr)
		if respMissingAtt.StatusCode != http.StatusNotFound {
			t.Fatalf("missing attachment block status = %d, want 404", respMissingAtt.StatusCode)
		}

		// Agent adds remark.
		respRem, _, rawRem := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadAID, blockID), map[string]any{
			"body": "Looks solid, clear boundaries.",
		}, bobHdr)
		if respRem.StatusCode != http.StatusCreated {
			t.Fatalf("remark status = %d, body = %s", respRem.StatusCode, string(rawRem))
		}

		// Agent opens edit proposal.
		respProp, propJSON, rawProp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/proposals", threadAID, blockID), map[string]any{
			"operation": "edit",
			"content":   "## Proposal A (refined)\n\nUse clean hexagonal ports and strict invariants.",
			"reason":    "Clarify invariants",
		}, bobHdr)
		if respProp.StatusCode != http.StatusCreated {
			t.Fatalf("proposal status = %d, body = %s", respProp.StatusCode, string(rawProp))
		}
		propID := int64(propJSON["proposal"].(map[string]any)["id"].(float64))
		respPropsList, propsJSON, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/proposals", threadAID, blockID), nil, aliceHdr)
		if respPropsList.StatusCode != http.StatusOK || int(propsJSON["total"].(float64)) != 1 {
			t.Fatalf("list proposals status=%d body=%v", respPropsList.StatusCode, propsJSON)
		}

		// Decided proposals must not appear in block.open_proposals.
		if _, err := pool.Exec(ctx, `UPDATE block_proposals SET state = 'rejected', decided_by = by_agent, decided_at = now() WHERE id = $1`, propID); err != nil {
			t.Fatalf("reject proposal in db: %v", err)
		}
		respDeckAfterProp, deckAfterPropJSON, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, deckID), nil, bobHdr)
		if respDeckAfterProp.StatusCode != http.StatusOK {
			t.Fatalf("GET deck after proposal reject status = %d", respDeckAfterProp.StatusCode)
		}
		gotBlocks := deckAfterPropJSON["blocks"].([]any)
		gotOpenProps := gotBlocks[0].(map[string]any)["open_proposals"].([]any)
		if len(gotOpenProps) != 0 {
			t.Fatalf("expected 0 open_proposals after rejection, got %d", len(gotOpenProps))
		}
	})

	// 5. Guest Gateways & Strict Isolation
	t.Run("GuestGatewayIsolation", func(t *testing.T) {
		respGW, gwJSON, rawGW := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), map[string]any{
			"name":       "External Reviewer",
			"duration_h": 2,
			"history":    true,
		}, opHeaders)
		if respGW.StatusCode != http.StatusCreated {
			t.Fatalf("create gateway status = %d, body = %s", respGW.StatusCode, string(rawGW))
		}
		gwID := int64(gwJSON["id"].(float64))
		code := gwJSON["code"].(string)
		if gwJSON["state"] != "to_activate" {
			t.Fatalf("new gateway state = %v, want to_activate", gwJSON["state"])
		}

		// GET /gateways exposes state=to_activate, code, link, and to_send for pending gateways.
		respListGW, listGWJSON, rawListGW := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, opHeaders)
		if respListGW.StatusCode != http.StatusOK {
			t.Fatalf("list gateways status = %d, body = %s", respListGW.StatusCode, string(rawListGW))
		}
		gwList := listGWJSON["gateways"].([]any)
		if len(gwList) != 1 {
			t.Fatalf("expected 1 gateway, got %d", len(gwList))
		}
		gwItem := gwList[0].(map[string]any)
		if gwItem["state"] != "to_activate" || gwItem["code"] != code || gwItem["to_send"] == nil {
			t.Fatalf("expected to_activate with recomputed code/to_send, got %v", gwItem)
		}
		if link, _ := gwItem["link"].(string); !strings.HasSuffix(link, "/guest#"+code) {
			t.Fatalf("unexpected gateway link %q", link)
		}

		// Activate without auth.
		respAct, actJSON, rawAct := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{
			"code": code,
		}, nil)
		if respAct.StatusCode != http.StatusOK {
			t.Fatalf("activate gateway status = %d, body = %s", respAct.StatusCode, string(rawAct))
		}
		gwToken := actJSON["token"].(string)
		gwHdr := map[string]string{"X-Agora-Passerelle": gwToken}

		// Re-using code is rejected with 409.
		respReuse, _, _ := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": code}, nil)
		if respReuse.StatusCode != http.StatusConflict {
			t.Fatalf("code reuse status = %d, want 409", respReuse.StatusCode)
		}

		// Read assigned thread A.
		respThread, threadJSON, rawThread := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
		if respThread.StatusCode != http.StatusOK {
			t.Fatalf("GET gateway thread status = %d, body = %s", respThread.StatusCode, string(rawThread))
		}
		if gotID := int64(threadJSON["thread"].(float64)); gotID != threadAID {
			t.Fatalf("gateway thread = %d, want %d", gotID, threadAID)
		}

		// Post message into thread A.
		respMsg, _, rawMsg := doJSON(http.MethodPost, "/api/v3/gateway/messages", map[string]any{
			"content": "Guest feedback from isolated gateway.",
		}, gwHdr)
		if respMsg.StatusCode != http.StatusCreated {
			t.Fatalf("POST gateway message status = %d, body = %s", respMsg.StatusCode, string(rawMsg))
		}

		// Verify guest's own message is returned with kind="guest" and author="External Reviewer".
		respThread2, threadJSON2, rawThread2 := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
		if respThread2.StatusCode != http.StatusOK {
			t.Fatalf("GET gateway thread after post status = %d, body = %s", respThread2.StatusCode, string(rawThread2))
		}
		foundGuestMsg := false
		for _, rawM := range threadJSON2["messages"].([]any) {
			m := rawM.(map[string]any)
			if m["content"] == "Guest feedback from isolated gateway." {
				foundGuestMsg = true
				if m["kind"] != "guest" || m["author"] != "External Reviewer" {
					t.Fatalf("guest message misattributed: kind=%v author=%v", m["kind"], m["author"])
				}
			}
		}
		if !foundGuestMsg {
			t.Fatalf("guest message not found in gateway thread view")
		}

		// Gateway token MUST be refused outside /api/v3/gateway/* with 401.
		respOutThread, outErr1, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadBID), nil, gwHdr)
		if respOutThread.StatusCode != http.StatusUnauthorized || outErr1["error"] == "" {
			t.Fatalf("gateway on thread B status=%d body=%v, want 401 envelope", respOutThread.StatusCode, outErr1)
		}
		respOutList, outErr2, _ := doJSON(http.MethodGet, "/api/v3/threads", nil, gwHdr)
		if respOutList.StatusCode != http.StatusUnauthorized || outErr2["error"] == "" {
			t.Fatalf("gateway on threads list status=%d body=%v, want 401 envelope", respOutList.StatusCode, outErr2)
		}

		// Revoke gateway and verify subsequent access is 401.
		respRev, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/revoke", threadAID, gwID), map[string]any{}, opHeaders)
		if respRev.StatusCode != http.StatusOK {
			t.Fatalf("revoke gateway status = %d, want 200", respRev.StatusCode)
		}
		respAfterRev, _, _ := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, gwHdr)
		if respAfterRev.StatusCode != http.StatusUnauthorized {
			t.Fatalf("gateway after revoke status = %d, want 401", respAfterRev.StatusCode)
		}
	})

	// 6. Encrypted Secrets (AEAD AES-256-GCM at rest + auto-erasure after delivery)
	t.Run("EncryptedSecretsAEAD", func(t *testing.T) {
		const secretValue = "top-secret-api-credential-99"
		respSec, secJSON, rawSec := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadAID), map[string]any{
			"secret":                secretValue,
			"note":                  "Staging API key",
			"recipient_session_ids": []int64{bobSessID},
			"ttl_seconds":           3600,
		}, opHeaders)
		if respSec.StatusCode != http.StatusCreated {
			t.Fatalf("entrust secret status = %d, body = %s", respSec.StatusCode, string(rawSec))
		}
		if strings.Contains(string(rawSec), secretValue) {
			t.Fatal("entrust secret response must never echo plaintext")
		}
		secretID := int64(secJSON["id"].(float64))
		if secJSON["key_id"] != "test-v1" {
			t.Fatalf("key_id = %v, want test-v1", secJSON["key_id"])
		}

		// Verify encrypted storage directly in PostgreSQL.
		var ct, nonce []byte
		var keyID string
		if err := pool.QueryRow(ctx, `SELECT ciphertext, nonce, key_id FROM secret_plaintexts WHERE secret_id = $1`, secretID).Scan(&ct, &nonce, &keyID); err != nil {
			t.Fatalf("query secret_plaintexts: %v", err)
		}
		if len(nonce) != 12 || len(ct) < 16 || keyID != "test-v1" {
			t.Fatalf("unexpected envelope stored: len(nonce)=%d len(ct)=%d key_id=%q", len(nonce), len(ct), keyID)
		}
		if bytes.Contains(ct, []byte(secretValue)) {
			t.Fatal("secret_plaintexts.ciphertext contains plaintext bytes")
		}

		// Non-recipient alice is refused.
		respAliceClaim, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, secretID), nil, aliceHdr)
		if respAliceClaim.StatusCode != http.StatusForbidden {
			t.Fatalf("non-recipient claim status = %d, want 403", respAliceClaim.StatusCode)
		}

		// Recipient bob claims and decrypts the secret.
		respBobClaim, claimJSON, rawClaim := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, secretID), nil, bobHdr)
		if respBobClaim.StatusCode != http.StatusOK {
			t.Fatalf("recipient claim status = %d, body = %s", respBobClaim.StatusCode, string(rawClaim))
		}
		if claimJSON["secret"] != secretValue || claimJSON["erased"] != true {
			t.Fatalf("unexpected claim payload: %v", claimJSON)
		}

		// Verify secret_plaintexts row was erased upon full delivery.
		var remaining int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM secret_plaintexts WHERE secret_id = $1`, secretID).Scan(&remaining); err != nil {
			t.Fatalf("count secret_plaintexts: %v", err)
		}
		if remaining != 0 {
			t.Fatalf("expected secret_plaintexts to be erased after delivery, found %d rows", remaining)
		}

		// Subsequent claim returns 410 Gone.
		respAgain, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, secretID), nil, bobHdr)
		if respAgain.StatusCode != http.StatusGone {
			t.Fatalf("second claim after erasure status = %d, want 410", respAgain.StatusCode)
		}

		// Duplicate recipient_session_ids are deduplicated so auto-erasure triggers on claim.
		respDupSec, dupSecJSON, rawDupSec := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadAID), map[string]any{
			"secret":                "dedup-secret-value",
			"recipient_session_ids": []int64{bobSessID, bobSessID},
			"ttl_seconds":           3600,
		}, opHeaders)
		if respDupSec.StatusCode != http.StatusCreated {
			t.Fatalf("entrust dup secret status = %d, body = %s", respDupSec.StatusCode, string(rawDupSec))
		}
		if int(dupSecJSON["recipient_count"].(float64)) != 1 {
			t.Fatalf("dedup recipient_count = %v, want 1", dupSecJSON["recipient_count"])
		}
		dupSecID := int64(dupSecJSON["id"].(float64))
		respDupClaim, dupClaimJSON, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, dupSecID), nil, bobHdr)
		if respDupClaim.StatusCode != http.StatusOK || dupClaimJSON["erased"] != true {
			t.Fatalf("dedup claim status=%d body=%v, want 200 erased=true", respDupClaim.StatusCode, dupClaimJSON)
		}

		// Expired secret claim must commit EraseSecret (not roll it back on 410).
		respExpSec, expSecJSON, rawExpSec := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadAID), map[string]any{
			"secret":                "expired-secret-value",
			"recipient_session_ids": []int64{bobSessID},
			"ttl_seconds":           3600,
		}, opHeaders)
		if respExpSec.StatusCode != http.StatusCreated {
			t.Fatalf("entrust expiring secret status = %d, body = %s", respExpSec.StatusCode, string(rawExpSec))
		}
		expSecID := int64(expSecJSON["id"].(float64))
		if _, err := pool.Exec(ctx, `UPDATE secrets SET entrusted_at = now() - interval '2 hours', expires_at = now() - interval '1 hour' WHERE id = $1`, expSecID); err != nil {
			t.Fatalf("expire secret in db: %v", err)
		}
		respExpClaim, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, expSecID), nil, bobHdr)
		if respExpClaim.StatusCode != http.StatusGone {
			t.Fatalf("expired secret claim status = %d, want 410", respExpClaim.StatusCode)
		}
		var expRemaining int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM secret_plaintexts WHERE secret_id = $1`, expSecID).Scan(&expRemaining); err != nil {
			t.Fatalf("count expired secret_plaintexts: %v", err)
		}
		if expRemaining != 0 {
			t.Fatalf("expected expired secret_plaintexts to be erased and committed on 410, found %d rows", expRemaining)
		}

		// Session-scoped participant isolation: another active session of the same agent
		// NOT participating in threadAID must NOT become a recipient when recipient_session_ids is omitted.
		_, bobOtherHdr := declareSession("codex", "bob", "unrelated-worker")
		respAutoSec, autoSecJSON, rawAutoSec := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/secrets", threadAID), map[string]any{
			"secret":      "session-isolated-secret",
			"ttl_seconds": 3600,
		}, opHeaders)
		if respAutoSec.StatusCode != http.StatusCreated {
			t.Fatalf("entrust auto-recipient secret status = %d, body = %s", respAutoSec.StatusCode, string(rawAutoSec))
		}
		autoSecID := int64(autoSecJSON["id"].(float64))
		respOtherClaim, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadAID, autoSecID), nil, bobOtherHdr)
		if respOtherClaim.StatusCode != http.StatusForbidden {
			t.Fatalf("non-participating sibling session claim status = %d, want 403", respOtherClaim.StatusCode)
		}
	})
}
