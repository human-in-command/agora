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
	"agora/server/internal/testpg"
)

const samplePNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func startContentTestInfra(t *testing.T) (*pgxpool.Pool, *s3.ObjectStore) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping content integration test in -short mode")
	}

	pool := testpg.NewDatabase(t)

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping content integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping content integration test: docker daemon unavailable: %v", err)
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
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-fv", minioContainer).Run() })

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
	messagingRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	secretRing, err := domain.NewSecretKeyRing("test-v1", bytes.Repeat([]byte{0x42}, domain.SecretKeySizeBytes))
	if err != nil {
		t.Fatalf("NewSecretKeyRing: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test-v3")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretRing)
	uiSvc := app.NewUIService(uiRepo, clk, "test-v3")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:    "test-v3",
		Clock:      clk,
		Logger:     logger,
		DB:         pool,
		Auth:       authSvc,
		Enrollment: enrollSvc,
		Machines:   machineSvc,
		Sessions:   sessionSvc,
		Messaging:  messagingSvc,
		Content:    contentSvc,
		UI:         uiSvc,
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
			"choices": []string{"Kept", "To redo*", "Discarded"},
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

		// A panel's own choices are preserved in JSON output.
		respCustom, customJSON, rawCustom := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID), map[string]any{
			"type":    "text",
			"content": "Ship this release?",
			"choices": []map[string]string{
				{"key": "ship", "label": "Ship it"},
				{"key": "revise", "label": "Revise"},
			},
		}, aliceHdr)
		if respCustom.StatusCode != http.StatusCreated {
			t.Fatalf("add panel with choices status = %d, body = %s", respCustom.StatusCode, string(rawCustom))
		}
		customChoices := customJSON["block"].(map[string]any)["choices"].([]any)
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
		docLink, _ := gwJSON["doc_link"].(string)
		if !strings.HasSuffix(docLink, "/gateway/doc") {
			t.Fatalf("new gateway doc_link = %q, want suffix /gateway/doc", docLink)
		}
		toSend, _ := gwJSON["to_send"].(string)
		if !strings.Contains(toSend, docLink) {
			t.Fatalf("new gateway to_send = %q, want it to contain doc_link %q", toSend, docLink)
		}
		docMD, _ := gwJSON["doc"].(string)
		if !strings.Contains(docMD, "/api/v3/gateway/activate") || !strings.Contains(docMD, "X-Agora-Passerelle") || !strings.Contains(docMD, "wait_s") || strings.Contains(docMD, "/api/passerelle/") {
			t.Fatalf("new gateway doc field invalid or outdated: %q", docMD)
		}

		// Public guest gateway documentation routes require no auth and reflect v3 routes.
		for _, docPath := range []string{"/gateway/doc", "/passerelle/doc", "/gateway/doc.md"} {
			docResp, err := http.Get(srv.URL + docPath)
			if err != nil {
				t.Fatalf("GET %s: %v", docPath, err)
			}
			docBodyBytes, _ := io.ReadAll(docResp.Body)
			_ = docResp.Body.Close()
			docBody := string(docBodyBytes)
			if docResp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", docPath, docResp.StatusCode)
			}
			for _, needle := range []string{"/api/v3/gateway/activate", "X-Agora-Passerelle", "wait_s"} {
				if !strings.Contains(docBody, needle) {
					t.Fatalf("GET %s missing %q", docPath, needle)
				}
			}
			if strings.Contains(docBody, "/api/passerelle/") {
				t.Fatalf("GET %s unexpectedly contains legacy /api/passerelle/ path", docPath)
			}
		}

		// GET /gateways exposes state=to_activate, code, link, doc_link, doc, and to_send for pending gateways.
		respListGW, listGWJSON, rawListGW := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, opHeaders)
		if respListGW.StatusCode != http.StatusOK {
			t.Fatalf("list gateways status = %d, body = %s", respListGW.StatusCode, string(rawListGW))
		}
		gwList := listGWJSON["gateways"].([]any)
		if len(gwList) != 1 {
			t.Fatalf("expected 1 gateway, got %d", len(gwList))
		}
		gwItem := gwList[0].(map[string]any)
		if gwItem["state"] != "to_activate" || gwItem["code"] != code || gwItem["to_send"] == nil || gwItem["doc"] == nil {
			t.Fatalf("expected to_activate with recomputed code/to_send/doc, got %v", gwItem)
		}
		if itemDocLink, _ := gwItem["doc_link"].(string); !strings.HasSuffix(itemDocLink, "/gateway/doc") {
			t.Fatalf("unexpected gateway item doc_link %q", itemDocLink)
		} else if itemToSend, _ := gwItem["to_send"].(string); !strings.Contains(itemToSend, itemDocLink) {
			t.Fatalf("gateway item to_send %q missing doc_link %q", itemToSend, itemDocLink)
		}
		if link, _ := gwItem["link"].(string); !strings.HasSuffix(link, "/guest#"+code) {
			t.Fatalf("unexpected gateway link %q", link)
		}

		// Owner's personal agent participant CAN read pending code, link, to_send, and doc.
		respOwnerAgentGW, ownerAgentGWJSON, rawOwnerAgentGW := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, aliceHdr)
		if respOwnerAgentGW.StatusCode != http.StatusOK {
			t.Fatalf("owner agent list gateways status = %d, body = %s", respOwnerAgentGW.StatusCode, string(rawOwnerAgentGW))
		}
		ownerAgentGWs := ownerAgentGWJSON["gateways"].([]any)
		if len(ownerAgentGWs) != 1 {
			t.Fatalf("expected 1 gateway for owner agent, got %d", len(ownerAgentGWs))
		}
		ownerAgentGWItem := ownerAgentGWs[0].(map[string]any)
		if ownerAgentGWItem["state"] != "to_activate" || ownerAgentGWItem["code"] != code || ownerAgentGWItem["to_send"] == nil || ownerAgentGWItem["doc"] == nil {
			t.Fatalf("expected owner personal agent to read pending code/link/to_send/doc, got %v", ownerAgentGWItem)
		}
		if link, _ := ownerAgentGWItem["link"].(string); !strings.HasSuffix(link, "/guest#"+code) {
			t.Fatalf("unexpected owner agent gateway link %q", link)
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

		// Re-using code is rejected with uniform 401 (anti-oracle).
		respReuse, _, _ := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{"code": code}, nil)
		if respReuse.StatusCode != http.StatusUnauthorized {
			t.Fatalf("code reuse status = %d, want 401", respReuse.StatusCode)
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

		// Operator thread detail exposes the guest under `guests` and never duplicates
		// the technical `guest-*@gateway` agent in `participants`.
		respDetail, detailJSON, rawDetail := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadAID), nil, opHeaders)
		if respDetail.StatusCode != http.StatusOK {
			t.Fatalf("GET operator thread detail status = %d, body = %s", respDetail.StatusCode, string(rawDetail))
		}
		for _, rawP := range detailJSON["participants"].([]any) {
			pm := rawP.(map[string]any)
			h, _ := pm["handle"].(string)
			at, _ := pm["agent_type"].(string)
			if strings.HasSuffix(h, "@gateway") || at == "guest" || at == "invite" || at == "gateway" {
				t.Fatalf("technical gateway agent leaked into thread participants: %v", pm)
			}
		}
		foundInGuests := false
		for _, rawG := range detailJSON["guests"].([]any) {
			gm := rawG.(map[string]any)
			if gm["name"] == "External Reviewer" {
				foundInGuests = true
				break
			}
		}
		if !foundInGuests {
			t.Fatalf("External Reviewer missing from thread guests: %v", detailJSON["guests"])
		}

		// Gateway token MUST be refused outside /api/v3/gateway/* with 401.
		respOutGateways, outErrGW, _ := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, gwHdr)
		if respOutGateways.StatusCode != http.StatusUnauthorized || outErrGW["error"] == "" {
			t.Fatalf("gateway on thread gateways list status=%d body=%v, want 401 envelope", respOutGateways.StatusCode, outErrGW)
		}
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

	// 5a. Guest gateway pagination reports more_remaining accurately when >50 messages exist.
	t.Run("GuestGatewayMoreRemainingPagination", func(t *testing.T) {
		respPagThread, pagThreadJSON, rawPagThread := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject": "Gateway pagination test thread",
		}, opHeaders)
		if respPagThread.StatusCode != http.StatusCreated {
			t.Fatalf("create pagination thread status = %d, body = %s", respPagThread.StatusCode, string(rawPagThread))
		}
		pagThreadID := int64(pagThreadJSON["id"].(float64))

		respPagGW, pagGWJSON, rawPagGW := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", pagThreadID), map[string]any{
			"name":       "Pagination Guest",
			"duration_h": 2,
			"history":    true,
		}, opHeaders)
		if respPagGW.StatusCode != http.StatusCreated {
			t.Fatalf("create pagination gateway status = %d, body = %s", respPagGW.StatusCode, string(rawPagGW))
		}
		pagCode := pagGWJSON["code"].(string)
		respPagAct, pagActJSON, rawPagAct := doJSON(http.MethodPost, "/api/v3/gateway/activate", map[string]any{
			"code": pagCode,
		}, nil)
		if respPagAct.StatusCode != http.StatusOK {
			t.Fatalf("activate pagination gateway status = %d, body = %s", respPagAct.StatusCode, string(rawPagAct))
		}
		pagHdr := map[string]string{"X-Agora-Passerelle": pagActJSON["token"].(string)}

		for i := 1; i <= 52; i++ {
			rMsg, _, rawM := doJSON(http.MethodPost, "/api/v3/gateway/messages", map[string]any{
				"content": fmt.Sprintf("Pagination message %02d", i),
			}, pagHdr)
			if rMsg.StatusCode != http.StatusCreated {
				t.Fatalf("post pagination message %d status = %d, body = %s", i, rMsg.StatusCode, string(rawM))
			}
		}

		respPage1, page1JSON, rawPage1 := doJSON(http.MethodGet, "/api/v3/gateway/thread", nil, pagHdr)
		if respPage1.StatusCode != http.StatusOK {
			t.Fatalf("GET gateway page 1 status = %d, body = %s", respPage1.StatusCode, string(rawPage1))
		}
		page1Msgs := page1JSON["messages"].([]any)
		if len(page1Msgs) != 50 {
			t.Fatalf("page 1 message count = %d, want 50", len(page1Msgs))
		}
		if more, _ := page1JSON["more_remaining"].(bool); !more {
			t.Fatalf("page 1 more_remaining = %v, want true", page1JSON["more_remaining"])
		}
		lastID := int64(page1JSON["last"].(float64))
		if lastID <= 0 {
			t.Fatalf("page 1 last = %d, want > 0", lastID)
		}

		respPage2, page2JSON, rawPage2 := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/gateway/thread?after=%d", lastID), nil, pagHdr)
		if respPage2.StatusCode != http.StatusOK {
			t.Fatalf("GET gateway page 2 status = %d, body = %s", respPage2.StatusCode, string(rawPage2))
		}
		page2Msgs := page2JSON["messages"].([]any)
		if len(page2Msgs) < 2 {
			t.Fatalf("page 2 message count = %d, want >= 2", len(page2Msgs))
		}
		if more, _ := page2JSON["more_remaining"].(bool); more {
			t.Fatalf("page 2 more_remaining = %v, want false", page2JSON["more_remaining"])
		}
	})

	// 5b. An agent session proposes a gateway; the operator approves or rejects.
	t.Run("GatewayProposalByAgent", func(t *testing.T) {
		countGateways := func() int {
			var n int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM gateways WHERE thread_id = $1`, threadAID).Scan(&n); err != nil {
				t.Fatalf("count gateways: %v", err)
			}
			return n
		}
		before := countGateways()
		resp, body, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), map[string]any{
			"name": "Agent Guest", "duration_h": 168,
		}, bobHdr)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("propose status = %d, body = %s", resp.StatusCode, string(raw))
		}
		if body["state"] != "pending_approval" || body["name"] != "Agent Guest" || body["duration_h"] != float64(168) || body["message"] == "" {
			t.Fatalf("unexpected proposal body: %v", body)
		}
		if _, leaked := body["code"]; leaked {
			t.Fatalf("proposal must not carry a code: %v", body)
		}
		if countGateways() != before {
			t.Fatalf("a gateway row exists before approval")
		}
		propID := int64(body["id"].(float64))

		// A session cannot approve its own proposal.
		respSelf, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", propID), map[string]any{}, bobHdr)
		if respSelf.StatusCode != http.StatusForbidden {
			t.Fatalf("session approve status = %d, want 403", respSelf.StatusCode)
		}

		respApprove, appJSON, rawApprove := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", propID), map[string]any{}, opHeaders)
		if respApprove.StatusCode != http.StatusOK {
			t.Fatalf("approve status = %d, body = %s", respApprove.StatusCode, string(rawApprove))
		}
		gw := appJSON["gateway"].(map[string]any)
		if gw["code"] == "" || gw["code"] == nil || gw["link"] == nil || gw["to_send"] == nil || gw["state"] != "to_activate" {
			t.Fatalf("approved gateway incomplete: %v", gw)
		}
		if countGateways() != before+1 {
			t.Fatalf("approval must create exactly one gateway")
		}
		// The code is never posted in the thread.
		var leaks int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE thread_id = $1 AND content LIKE '%' || $2 || '%'`, threadAID, gw["code"]).Scan(&leaks); err != nil || leaks != 0 {
			t.Fatalf("code leaked in thread messages: n=%d err=%v", leaks, err)
		}
		respTwice, _, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", propID), map[string]any{}, opHeaders)
		if respTwice.StatusCode != http.StatusConflict {
			t.Fatalf("second approve status = %d, want 409", respTwice.StatusCode)
		}

		// Rejection creates nothing.
		_, body2, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), map[string]any{"name": "Other Guest"}, bobHdr)
		rejID := int64(body2["id"].(float64))
		respRej, _, rawRej := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/reject", rejID), map[string]any{"reason": "not now"}, opHeaders)
		if respRej.StatusCode != http.StatusOK {
			t.Fatalf("reject status = %d, body = %s", respRej.StatusCode, string(rawRej))
		}
		if countGateways() != before+1 {
			t.Fatalf("rejection must not create a gateway")
		}

		// Record a read cursor on the approved gateway and verify owner's personal agent
		// participant can read the pending activation code, link, to_send, and doc.
		gwID := int64(gw["id"].(float64))
		approvedCode := gw["code"].(string)
		var origAgentID int64
		if err := pool.QueryRow(ctx, `UPDATE gateways SET read_up_to = 1234 WHERE id = $1 RETURNING agent_id`, gwID).Scan(&origAgentID); err != nil {
			t.Fatalf("set read_up_to: %v", err)
		}
		respListAgent, listAgentJSON, rawListAgent := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, bobHdr)
		if respListAgent.StatusCode != http.StatusOK {
			t.Fatalf("agent list gateways status = %d, body = %s", respListAgent.StatusCode, string(rawListAgent))
		}
		gws := listAgentJSON["gateways"].([]any)
		var foundAgentGW map[string]any
		for _, item := range gws {
			m := item.(map[string]any)
			if int64(m["id"].(float64)) == gwID {
				foundAgentGW = m
				break
			}
		}
		if foundAgentGW == nil {
			t.Fatalf("gateway %d missing from agent list: %v", gwID, gws)
		}
		if foundAgentGW["read_up_to"] != float64(1234) || foundAgentGW["state"] != "to_activate" {
			t.Fatalf("unexpected agent gateway metadata: %v", foundAgentGW)
		}
		if foundAgentGW["code"] != approvedCode || foundAgentGW["link"] == nil || foundAgentGW["to_send"] == nil || foundAgentGW["doc"] == nil {
			t.Fatalf("owner personal agent must see pending gateway code/link/to_send/doc, got %v", foundAgentGW)
		}
		if link, _ := foundAgentGW["link"].(string); !strings.HasSuffix(link, "/guest#"+approvedCode) {
			t.Fatalf("unexpected agent gateway link %q", link)
		}

		// Cross-tenant participating agent session MUST NOT see code, link, to_send, or doc.
		nowSeed := time.Now().UTC()
		var otherUserID, otherMachineID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
			VALUES ('other-tenant', 'Other Tenant', 'other-tenant@example.com', FALSE, 'active', $1)
			RETURNING id
		`, nowSeed).Scan(&otherUserID); err != nil {
			t.Fatalf("seed other tenant user: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
			VALUES ('other-workstation', $1, 'machine', FALSE, $2)
			RETURNING id
		`, otherUserID, nowSeed).Scan(&otherMachineID); err != nil {
			t.Fatalf("seed other tenant machine: %v", err)
		}
		otherMachineTok := "other-tenant-machine-token-secret"
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'bootstrap')
		`, otherMachineID, app.SHA256Hex(otherMachineTok), nowSeed); err != nil {
			t.Fatalf("seed other tenant machine_token: %v", err)
		}
		otherSessResp, otherSessJSON, otherSessRaw := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
			"agent_type": "codex",
			"name":       "outsider",
			"repo":       "agora",
			"role":       "guest-collab",
		}, map[string]string{"X-Agora-Token": otherMachineTok})
		if otherSessResp.StatusCode != http.StatusOK {
			t.Fatalf("declare other tenant session status = %d, body = %s", otherSessResp.StatusCode, string(otherSessRaw))
		}
		otherSessID := int64(otherSessJSON["session_id"].(float64))
		var otherAgentID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, otherSessID).Scan(&otherAgentID); err != nil {
			t.Fatalf("lookup other agent: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
			VALUES ($1, $2, $3, 'member')
		`, threadAID, otherAgentID, otherSessID); err != nil {
			t.Fatalf("add cross-tenant participant: %v", err)
		}
		otherHdr := map[string]string{
			"X-Agora-Token":   otherMachineTok,
			"X-Agora-Session": strconv.FormatInt(otherSessID, 10),
		}
		respListOther, listOtherJSON, rawListOther := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, otherHdr)
		if respListOther.StatusCode != http.StatusOK {
			t.Fatalf("cross-tenant agent list gateways status = %d, body = %s", respListOther.StatusCode, string(rawListOther))
		}
		var foundOtherGW map[string]any
		for _, item := range listOtherJSON["gateways"].([]any) {
			m := item.(map[string]any)
			if int64(m["id"].(float64)) == gwID {
				foundOtherGW = m
				break
			}
		}
		if foundOtherGW == nil {
			t.Fatalf("gateway %d missing from cross-tenant list: %v", gwID, listOtherJSON["gateways"])
		}
		for _, secretKey := range []string{"code", "link", "to_send", "doc"} {
			if foundOtherGW[secretKey] != nil {
				t.Fatalf("cross-tenant agent leaked %s: %v", secretKey, foundOtherGW[secretKey])
			}
		}

		// Agent proposes rearm with updated history scope; operator approves; agent_id & read_up_to preserved.
		respRearmProp, rearmPropJSON, rawRearmProp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/rearm", threadAID, gwID), map[string]any{
			"duration_h": 72, "history": false,
		}, bobHdr)
		if respRearmProp.StatusCode != http.StatusAccepted {
			t.Fatalf("agent rearm propose status = %d, body = %s", respRearmProp.StatusCode, string(rawRearmProp))
		}
		if rearmPropJSON["state"] != "pending_approval" || rearmPropJSON["action"] != "rearm" || int64(rearmPropJSON["target_gateway_id"].(float64)) != gwID {
			t.Fatalf("unexpected rearm proposal body: %v", rearmPropJSON)
		}
		rearmPropID := int64(rearmPropJSON["id"].(float64))
		respRearmApp, rearmAppJSON, rawRearmApp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", rearmPropID), map[string]any{}, opHeaders)
		if respRearmApp.StatusCode != http.StatusOK {
			t.Fatalf("approve rearm status = %d, body = %s", respRearmApp.StatusCode, string(rawRearmApp))
		}
		rearmedGW := rearmAppJSON["gateway"].(map[string]any)
		if rearmedGW["code"] == nil || rearmedGW["code"] == "" || rearmedGW["link"] == nil || rearmedGW["to_send"] == nil {
			t.Fatalf("approved rearm missing code/link/to_send: %v", rearmedGW)
		}
		if rearmedGW["history_scope"] != "since_creation" || rearmedGW["read_up_to"] != float64(1234) {
			t.Fatalf("approved rearm did not update history_scope or preserve read_up_to: %v", rearmedGW)
		}
		var afterAgentID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM gateways WHERE id = $1`, gwID).Scan(&afterAgentID); err != nil || afterAgentID != origAgentID {
			t.Fatalf("rearm changed agent_id: got %d want %d (err=%v)", afterAgentID, origAgentID, err)
		}

		// After rearm approval, owner's personal agent sees the new pending code; cross-tenant agent still does not.
		rearmedCode := rearmedGW["code"].(string)
		respListRearmOwner, listRearmOwnerJSON, rawListRearmOwner := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, bobHdr)
		if respListRearmOwner.StatusCode != http.StatusOK {
			t.Fatalf("owner agent list after rearm status = %d, body = %s", respListRearmOwner.StatusCode, string(rawListRearmOwner))
		}
		var foundRearmOwner map[string]any
		for _, item := range listRearmOwnerJSON["gateways"].([]any) {
			m := item.(map[string]any)
			if int64(m["id"].(float64)) == gwID {
				foundRearmOwner = m
				break
			}
		}
		if foundRearmOwner == nil || foundRearmOwner["code"] != rearmedCode || foundRearmOwner["link"] == nil || foundRearmOwner["to_send"] == nil || foundRearmOwner["doc"] == nil {
			t.Fatalf("owner personal agent missing rearmed gateway secrets: %v", foundRearmOwner)
		}
		respListRearmOther, listRearmOtherJSON, rawListRearmOther := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID), nil, otherHdr)
		if respListRearmOther.StatusCode != http.StatusOK {
			t.Fatalf("cross-tenant agent list after rearm status = %d, body = %s", respListRearmOther.StatusCode, string(rawListRearmOther))
		}
		for _, item := range listRearmOtherJSON["gateways"].([]any) {
			m := item.(map[string]any)
			if int64(m["id"].(float64)) == gwID {
				for _, secretKey := range []string{"code", "link", "to_send", "doc"} {
					if m[secretKey] != nil {
						t.Fatalf("cross-tenant agent leaked rearmed %s: %v", secretKey, m[secretKey])
					}
				}
			}
		}

		// Agent proposes extend; operator approves; read_up_to preserved and no new code returned.
		respExtProp, extPropJSON, rawExtProp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/extend", threadAID, gwID), map[string]any{
			"duration_h": 48,
		}, bobHdr)
		if respExtProp.StatusCode != http.StatusAccepted {
			t.Fatalf("agent extend propose status = %d, body = %s", respExtProp.StatusCode, string(rawExtProp))
		}
		if extPropJSON["state"] != "pending_approval" || extPropJSON["action"] != "extend" || int64(extPropJSON["target_gateway_id"].(float64)) != gwID {
			t.Fatalf("unexpected extend proposal body: %v", extPropJSON)
		}
		extPropID := int64(extPropJSON["id"].(float64))
		respExtApp, extAppJSON, rawExtApp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", extPropID), map[string]any{}, opHeaders)
		if respExtApp.StatusCode != http.StatusOK {
			t.Fatalf("approve extend status = %d, body = %s", respExtApp.StatusCode, string(rawExtApp))
		}
		extendedGW := extAppJSON["gateway"].(map[string]any)
		if extendedGW["read_up_to"] != float64(1234) || extendedGW["code"] != nil {
			t.Fatalf("unexpected extended gateway: %v", extendedGW)
		}

		// Agent proposes revoke; verify For You exposes action="revoke", then operator rejects (gateway stays active).
		respRevRejProp, revRejPropJSON, rawRevRejProp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/revoke", threadAID, gwID), nil, bobHdr)
		if respRevRejProp.StatusCode != http.StatusAccepted {
			t.Fatalf("agent revoke propose status = %d, body = %s", respRevRejProp.StatusCode, string(rawRevRejProp))
		}
		if revRejPropJSON["state"] != "pending_approval" || revRejPropJSON["action"] != "revoke" || int64(revRejPropJSON["target_gateway_id"].(float64)) != gwID {
			t.Fatalf("unexpected revoke proposal body: %v", revRejPropJSON)
		}
		revRejPropID := int64(revRejPropJSON["id"].(float64))

		// Verify For You exposes the pending revoke proposal.
		respFY, fyJSON, rawFY := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, opHeaders)
		if respFY.StatusCode != http.StatusOK {
			t.Fatalf("for-you status = %d, body = %s", respFY.StatusCode, string(rawFY))
		}
		var foundRevokeInFY bool
		if gps, ok := fyJSON["gateway_proposals"].([]any); ok {
			for _, item := range gps {
				m := item.(map[string]any)
				if int64(m["id"].(float64)) == revRejPropID && m["action"] == "revoke" && int64(m["target_gateway_id"].(float64)) == gwID {
					foundRevokeInFY = true
					break
				}
			}
		}
		if !foundRevokeInFY {
			t.Fatalf("revoke proposal %d not found in for-you: %v", revRejPropID, fyJSON["gateway_proposals"])
		}

		respRevRej, revRejJSON, rawRevRej := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/reject", revRejPropID), map[string]any{"reason": "still needed"}, opHeaders)
		if respRevRej.StatusCode != http.StatusOK {
			t.Fatalf("reject revoke status = %d, body = %s", respRevRej.StatusCode, string(rawRevRej))
		}
		if rejProp := revRejJSON["proposal"].(map[string]any); rejProp["action"] != "revoke" || rejProp["state"] != "rejected" {
			t.Fatalf("unexpected rejected revoke proposal: %v", rejProp)
		}

		// Agent proposes revoke again; operator approves -> gateway becomes revoked, no code returned.
		respRevProp, revPropJSON, rawRevProp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/revoke", threadAID, gwID), nil, bobHdr)
		if respRevProp.StatusCode != http.StatusAccepted {
			t.Fatalf("agent revoke propose #2 status = %d, body = %s", respRevProp.StatusCode, string(rawRevProp))
		}
		revPropID := int64(revPropJSON["id"].(float64))
		respRevApp, revAppJSON, rawRevApp := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/gateway-proposals/%d/approve", revPropID), map[string]any{}, opHeaders)
		if respRevApp.StatusCode != http.StatusOK {
			t.Fatalf("approve revoke status = %d, body = %s", respRevApp.StatusCode, string(rawRevApp))
		}
		if revAppJSON["action"] != "revoke" {
			t.Fatalf("unexpected approve revoke action: %v", revAppJSON)
		}
		revokedGW := revAppJSON["gateway"].(map[string]any)
		if revokedGW["state"] != "revoked" || revokedGW["code"] != nil {
			t.Fatalf("unexpected revoked gateway: %v", revokedGW)
		}

		// Proposing revoke on an already-revoked gateway must fail with 404.
		respRevAgain, _, rawRevAgain := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/revoke", threadAID, gwID), nil, bobHdr)
		if respRevAgain.StatusCode != http.StatusNotFound {
			t.Fatalf("propose revoke on already-revoked gateway status = %d, want 404, body = %s", respRevAgain.StatusCode, string(rawRevAgain))
		}

		// Approving/rejecting proposals must NOT post duplicate operator chat messages;
		// only structured `gateway_proposal_decided` system events should be recorded.
		var dupChatCount int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM messages
			WHERE thread_id = $1 AND kind != 'system' AND content LIKE 'Gateway proposal #%'
		`, threadAID).Scan(&dupChatCount); err != nil || dupChatCount != 0 {
			t.Fatalf("duplicate operator chat messages found for gateway proposals: n=%d err=%v", dupChatCount, err)
		}
		var decidedSysCount int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM messages
			WHERE thread_id = $1 AND kind = 'system' AND event = 'gateway_proposal_decided'
			  AND event_data->>'name' != '' AND event_data->>'decided_by' != ''
		`, threadAID).Scan(&decidedSysCount); err != nil || decidedSysCount < 6 {
			t.Fatalf("expected >=6 structured gateway_proposal_decided system events, got n=%d err=%v", decidedSysCount, err)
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
		if _, err := pool.Exec(ctx, `UPDATE sessions SET deliverer = 'connector' WHERE id IN ($1, $2)`, aliceSessID, bobSessID); err != nil {
			t.Fatalf("mark connector deliverer: %v", err)
		}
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
