package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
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

func makeWave1TestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 140, B: 210, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func TestWave1Lot1CAttachmentMIMEDetectionUnit(t *testing.T) {
	mp4Header := append([]byte{0x00, 0x00, 0x00, 0x18}, []byte("ftypisom\x00\x00\x02\x00")...)
	m4aHeader := append([]byte{0x00, 0x00, 0x00, 0x18}, []byte("ftypM4A \x00\x00\x02\x00")...)
	webmHeader := []byte{
		0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 0x01,
		0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', 0x42, 0x87, 0x81, 0x02,
	}
	mkvHeader := []byte{
		0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 0x01,
		0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a',
	}

	detectCases := []struct {
		name string
		data []byte
		want string
	}{
		{name: "png", data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), want: "image/png"},
		{name: "jpeg", data: []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}, want: "image/jpeg"},
		{name: "gif89a", data: []byte("GIF89a\x01\x00\x01\x00"), want: "image/gif"},
		{name: "webp", data: []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), want: "image/webp"},
		{name: "pdf", data: []byte("%PDF-1.7\n1 0 obj\n"), want: "application/pdf"},
		{name: "zip", data: []byte("PK\x03\x04\x14\x00\x00\x00"), want: "application/zip"},
		{name: "mp4", data: mp4Header, want: "video/mp4"},
		{name: "webm", data: webmHeader, want: "video/webm"},
		{name: "mkv_generic", data: mkvHeader, want: "application/octet-stream"},
		{name: "m4a", data: m4aHeader, want: "audio/mp4"},
		{name: "ogg", data: []byte("OggS\x00\x02\x00\x00"), want: "audio/ogg"},
		{name: "flac", data: []byte("fLaC\x00\x00\x00\x22"), want: "audio/flac"},
		{name: "wav", data: []byte("RIFF\x24\x00\x00\x00WAVEfmt "), want: "audio/wav"},
		{name: "mp3_id3", data: []byte("ID3\x03\x00\x00\x00"), want: "audio/mpeg"},
		{name: "mp3_sync", data: []byte{0xff, 0xfb, 0x90, 0x00}, want: "audio/mpeg"},
		{name: "svg_as_text", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), want: "text/plain"},
		{name: "html_as_text", data: []byte(`<!doctype html><html><body><script>alert(1)</script></body></html>`), want: "text/plain"},
		{name: "utf8_text", data: []byte("hello world\nline two\tindented\n"), want: "text/plain"},
		{name: "elf_binary", data: []byte{0x7f, 'E', 'L', 'F', 0x02, 0x01, 0x01, 0x00}, want: "application/octet-stream"},
		{name: "nul_in_text", data: []byte("hello\x00world"), want: "application/octet-stream"},
	}
	for _, tc := range detectCases {
		t.Run("detect_"+tc.name, func(t *testing.T) {
			if got := domain.DetectAttachmentContentType(tc.data); got != tc.want {
				t.Fatalf("DetectAttachmentContentType(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	policyCases := []struct {
		stored   string
		wantCT   string
		wantMode string
	}{
		{stored: "image/png", wantCT: "image/png", wantMode: "inline"},
		{stored: "image/webp", wantCT: "image/webp", wantMode: "inline"},
		{stored: "video/mp4", wantCT: "video/mp4", wantMode: "inline"},
		{stored: "audio/mpeg", wantCT: "audio/mpeg", wantMode: "inline"},
		{stored: "text/plain", wantCT: "text/plain; charset=utf-8", wantMode: "inline"},
		{stored: "application/pdf", wantCT: "application/pdf", wantMode: "attachment"},
		{stored: "application/zip", wantCT: "application/zip", wantMode: "attachment"},
		{stored: "application/octet-stream", wantCT: "application/octet-stream", wantMode: "attachment"},
		{stored: "image/svg+xml", wantCT: "text/plain; charset=utf-8", wantMode: "attachment"},
		{stored: "text/html", wantCT: "text/plain; charset=utf-8", wantMode: "attachment"},
		{stored: "text/html; charset=utf-8", wantCT: "text/plain; charset=utf-8", wantMode: "attachment"},
		{stored: "application/xhtml+xml", wantCT: "text/plain; charset=utf-8", wantMode: "attachment"},
		{stored: "text/javascript", wantCT: "text/plain; charset=utf-8", wantMode: "attachment"},
		{stored: "application/x-msdownload", wantCT: "application/octet-stream", wantMode: "attachment"},
	}
	for _, tc := range policyCases {
		t.Run("policy_"+tc.stored, func(t *testing.T) {
			gotCT, gotMode := domain.AttachmentDownloadPolicy(tc.stored)
			if gotCT != tc.wantCT || gotMode != tc.wantMode {
				t.Fatalf("AttachmentDownloadPolicy(%q) = (%q, %q), want (%q, %q)",
					tc.stored, gotCT, gotMode, tc.wantCT, tc.wantMode)
			}
		})
	}
}

func TestWave1Lot1CContentSecurityIntegration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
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

	doRaw := func(method, reqPath string, body []byte, contentType string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, srv.URL+reqPath, rdr)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, reqPath, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	doJSON := func(method, reqPath string, body any, headers map[string]string) (*http.Response, map[string]any) {
		t.Helper()
		var rawBody []byte
		ct := ""
		if body != nil {
			var err error
			rawBody, err = json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			ct = "application/json"
		}
		resp, rawResp := doRaw(method, reqPath, rawBody, ct, headers)
		var parsed map[string]any
		_ = json.Unmarshal(rawResp, &parsed)
		return resp, parsed
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// Seed two independent users (userA and userB), machines, agents, sessions, and threads.
	var userAID, userBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('alpha-op', 'Alpha Operator', 'alpha@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&userAID); err != nil {
		t.Fatalf("seed userA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('beta-op', 'Beta Operator', 'beta@example.test', FALSE, 'active', $1)
		RETURNING id
	`, now).Scan(&userBID); err != nil {
		t.Fatalf("seed userB: %v", err)
	}

	tokA := "wave1-lot1c-ui-token-alpha"
	tokB := "wave1-lot1c-ui-token-beta"
	for _, u := range []struct {
		id  int64
		tok string
	}{{userAID, tokA}, {userBID, tokB}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, app.SHA256Hex(u.tok), u.id, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session: %v", err)
		}
	}
	opAHeaders := map[string]string{"Cookie": "agora_interface=" + tokA, "X-Agora-Interface": "1"}
	opBHeaders := map[string]string{"Cookie": "agora_interface=" + tokB, "X-Agora-Interface": "1"}

	var machAID, machBID int64
	machATok := "wave1-lot1c-machine-token-alpha"
	machBTok := "wave1-lot1c-machine-token-beta"
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('host-alpha', $1, 'machine', FALSE, $2)
		RETURNING id
	`, userAID, now).Scan(&machAID); err != nil {
		t.Fatalf("seed machA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('host-beta', $1, 'machine', FALSE, $2)
		RETURNING id
	`, userBID, now).Scan(&machBID); err != nil {
		t.Fatalf("seed machB: %v", err)
	}
	for _, mt := range []struct {
		id  int64
		tok string
	}{{machAID, machATok}, {machBID, machBTok}} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'bootstrap')
		`, mt.id, app.SHA256Hex(mt.tok), now); err != nil {
			t.Fatalf("seed machine_token %d: %v", mt.id, err)
		}
	}

	var humanAgentAID, humanAgentBID, workerAgentAID, workerAgentBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id, created_at)
		VALUES ('alpha-op', $1, 'human', '', $2, $3)
		RETURNING id
	`, machAID, userAID, now).Scan(&humanAgentAID); err != nil {
		t.Fatalf("seed humanAgentA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id, created_at)
		VALUES ('beta-op', $1, 'human', '', $2, $3)
		RETURNING id
	`, machBID, userBID, now).Scan(&humanAgentBID); err != nil {
		t.Fatalf("seed humanAgentB: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, created_at)
		VALUES ('worker-alpha', $1, 'agent', 'agora', $2)
		RETURNING id
	`, machAID, now).Scan(&workerAgentAID); err != nil {
		t.Fatalf("seed workerAgentA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, created_at)
		VALUES ('worker-beta', $1, 'agent', 'agora', $2)
		RETURNING id
	`, machBID, now).Scan(&workerAgentBID); err != nil {
		t.Fatalf("seed workerAgentB: %v", err)
	}

	var sessAID, sessBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'wa1a1', 'author', 'cli', 'poll', $2, $2)
		RETURNING id
	`, workerAgentAID, now).Scan(&sessAID); err != nil {
		t.Fatalf("seed sessA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'wb1b1', 'guest-worker', 'cli', 'poll', $2, $2)
		RETURNING id
	`, workerAgentBID, now).Scan(&sessBID); err != nil {
		t.Fatalf("seed sessB: %v", err)
	}
	sessAHeaders := map[string]string{
		"X-Agora-Token":   machATok,
		"X-Agora-Session": fmt.Sprintf("%d", sessAID),
	}
	sessBHeaders := map[string]string{
		"X-Agora-Token":   machBTok,
		"X-Agora-Session": fmt.Sprintf("%d", sessBID),
	}

	var threadAID, threadBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, owner_user_id, created_by, created_at, last_activity_at)
		VALUES ('Alpha Thread', 'open', 'personal', $1, $2, $3, $3)
		RETURNING id
	`, userAID, workerAgentAID, now).Scan(&threadAID); err != nil {
		t.Fatalf("seed threadA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, state, scope, owner_user_id, created_by, created_at, last_activity_at)
		VALUES ('Beta Thread', 'open', 'personal', $1, $2, $3, $3)
		RETURNING id
	`, userBID, workerAgentBID, now).Scan(&threadBID); err != nil {
		t.Fatalf("seed threadB: %v", err)
	}

	// Add participants: humanA, workerA, and workerB (different account!) participate in threadA;
	// humanB and workerB participate in threadB.
	for _, p := range []struct {
		tid int64
		aid int64
		sid *int64
	}{
		{threadAID, humanAgentAID, nil},
		{threadAID, workerAgentAID, &sessAID},
		{threadAID, workerAgentBID, &sessBID},
		{threadBID, humanAgentBID, nil},
		{threadBID, workerAgentBID, &sessBID},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'member', $4)
		`, p.tid, p.aid, p.sid, now); err != nil {
			t.Fatalf("seed participant (%d, %d): %v", p.tid, p.aid, err)
		}
	}

	// 1. SetBlockStatus AuthZ & Guards
	t.Run("SetBlockStatus_AuthZ_And_Guards", func(t *testing.T) {
		resp, deckA := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
			"title":  "Alpha Deck",
			"nature": "decide",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create deckA: status=%d body=%v", resp.StatusCode, deckA)
		}
		deckAID := int64(deckA["id"].(float64))

		resp, blkText := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckAID), map[string]any{
			"type":    "text",
			"content": "Review item one",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add text block: status=%d body=%v", resp.StatusCode, blkText)
		}
		textBlkID := int64(blkText["id"].(float64))

		resp, blkSec := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckAID), map[string]any{
			"type":    "section",
			"content": "## Chapter One",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add section block: status=%d body=%v", resp.StatusCode, blkSec)
		}
		secBlkID := int64(blkSec["id"].(float64))

		// Create a deck + block in threadB for cross-thread block IDOR check.
		resp, deckB := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadBID), map[string]any{
			"title":  "Beta Deck",
			"nature": "decide",
		}, sessBHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create deckB: status=%d body=%v", resp.StatusCode, deckB)
		}
		deckBID := int64(deckB["id"].(float64))
		resp, blkB := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadBID, deckBID), map[string]any{
			"type":    "text",
			"content": "Beta private block",
		}, sessBHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add blockB: status=%d body=%v", resp.StatusCode, blkB)
		}
		blkBID := int64(blkB["id"].(float64))

		// Agent cannot set status -> 403 human_only.
		resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "kept",
			"version": 1,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("agent SetBlockStatus: got %d (%v), want 403", resp.StatusCode, body)
		}

		// Outsider operator (userB) cannot set status on userA's thread -> 403 out_of_scope (IDOR blocked).
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "kept",
			"version": 1,
		}, opBHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("outsider operator SetBlockStatus: got %d (%v), want 403", resp.StatusCode, body)
		}

		// Cross-thread block IDOR: userA targets threadB's block via threadA URL -> 404.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blkBID), map[string]any{
			"status":  "kept",
			"version": 1,
		}, opAHeaders)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("cross-thread block SetBlockStatus: got %d (%v), want 404", resp.StatusCode, body)
		}

		// Section block cannot receive a status -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, secBlkID), map[string]any{
			"status":  "kept",
			"version": 1,
		}, opAHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("section SetBlockStatus: got %d (%v), want 422", resp.StatusCode, body)
		}

		// Unknown verdict key on default-choice deck -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "invented_verdict",
			"version": 1,
		}, opAHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("unknown verdict SetBlockStatus: got %d (%v), want 422", resp.StatusCode, body)
		}

		// Legitimate verdict by owning operator succeeds.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "kept",
			"version": 1,
		}, opAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("valid SetBlockStatus: got %d (%v), want 200", resp.StatusCode, body)
		}

		// Archived deck rejects status changes -> 409.
		resp, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/archive", threadAID, deckAID), nil, opAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("archive deckA: status=%d", resp.StatusCode)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "discarded",
			"version": 2,
		}, opAHeaders)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("archived deck SetBlockStatus: got %d (%v), want 409", resp.StatusCode, body)
		}
		// Restore deckA for subsequent tests.
		resp, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/restore", threadAID, deckAID), nil, opAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("restore deckA: status=%d", resp.StatusCode)
		}

		// Closed thread rejects status changes -> 409.
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'closed' WHERE id = $1`, threadAID); err != nil {
			t.Fatalf("close threadA: %v", err)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, textBlkID), map[string]any{
			"status":  "discarded",
			"version": 2,
		}, opAHeaders)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("closed thread SetBlockStatus: got %d (%v), want 409", resp.StatusCode, body)
		}
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'open' WHERE id = $1`, threadAID); err != nil {
			t.Fatalf("reopen threadA: %v", err)
		}
	})

	// 2. handleMoveBlock AuthZ (CanEditDeck) & with_blocks:true Section Move
	t.Run("MoveBlock_AuthZ_And_WithBlocks", func(t *testing.T) {
		resp, dk := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID), map[string]any{
			"title":  "Section Move Deck",
			"nature": "decide",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%v", resp.StatusCode, dk)
		}
		deckID := int64(dk["id"].(float64))

		addBlk := func(blkType, content string) int64 {
			t.Helper()
			r, b := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID), map[string]any{
				"type":    blkType,
				"content": content,
			}, sessAHeaders)
			if r.StatusCode != http.StatusCreated {
				t.Fatalf("add %s block: status=%d body=%v", blkType, r.StatusCode, b)
			}
			return int64(b["id"].(float64))
		}

		// Layout: [orphan1, sec1, b1a, archivedSec, b1b, sec2, b2a]
		orphan1 := addBlk("text", "Orphan intro block")
		sec1 := addBlk("section", "## Section One")
		b1a := addBlk("text", "Block 1A")
		archivedSec := addBlk("section", "## Archived Divider")
		b1b := addBlk("text", "Block 1B")
		sec2 := addBlk("section", "## Section Two")
		b2a := addBlk("text", "Block 2A")

		// Archive archivedSec so it no longer splits sec1.
		resp, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/archive", threadAID, archivedSec), map[string]any{"version": 1}, sessAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("archive section: status=%d", resp.StatusCode)
		}

		// Different-account participating agent (workerB) must be refused by CanEditDeck -> 403.
		resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, b1a), map[string]any{
			"version": 1,
			"after":   0,
		}, sessBHeaders)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("different-account agent move block: got %d (%v), want 403", resp.StatusCode, body)
		}

		// with_blocks:true on a non-section block -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, b1a), map[string]any{
			"version":     1,
			"after":       0,
			"with_blocks": true,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("with_blocks on non-section: got %d (%v), want 422", resp.StatusCode, body)
		}

		// with_blocks:true targeting a non-section block -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, sec2), map[string]any{
			"version":     1,
			"after":       b1a,
			"with_blocks": true,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("with_blocks after non-section: got %d (%v), want 422", resp.StatusCode, body)
		}

		// with_blocks:true targeting a block inside itself -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, sec1), map[string]any{
			"version":     1,
			"after":       b1b,
			"with_blocks": true,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("with_blocks inside itself: got %d (%v), want 422", resp.StatusCode, body)
		}

		getOrder := func() []int64 {
			t.Helper()
			r, d := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d?archived=true", threadAID, deckID), nil, opAHeaders)
			if r.StatusCode != http.StatusOK {
				t.Fatalf("get deck: status=%d body=%v", r.StatusCode, d)
			}
			rawBlocks := d["blocks"].([]any)
			ids := make([]int64, 0, len(rawBlocks))
			for _, item := range rawBlocks {
				ids = append(ids, int64(item.(map[string]any)["id"].(float64)))
			}
			return ids
		}

		// Move sec2 with its blocks to top (after: 0): orphan1 MUST stay in front!
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, sec2), map[string]any{
			"version":     1,
			"after":       0,
			"with_blocks": true,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("move sec2 to top: got %d (%v)", resp.StatusCode, body)
		}
		wantAfterTop := []int64{orphan1, sec2, b2a, sec1, b1a, archivedSec, b1b}
		if got := getOrder(); fmt.Sprint(got) != fmt.Sprint(wantAfterTop) {
			t.Fatalf("order after sec2->0 = %v, want %v", got, wantAfterTop)
		}

		// Move sec2 with its blocks after sec1: sec2+b2a MUST go AFTER sec1 and ALL its blocks (b1a, archivedSec, b1b),
		// NOT splitting sec1 from its blocks!
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/move", threadAID, sec2), map[string]any{
			"version":     2,
			"after":       sec1,
			"with_blocks": true,
		}, sessAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("move sec2 after sec1: got %d (%v)", resp.StatusCode, body)
		}
		wantAfterSec1 := []int64{orphan1, sec1, b1a, archivedSec, b1b, sec2, b2a}
		if got := getOrder(); fmt.Sprint(got) != fmt.Sprint(wantAfterSec1) {
			t.Fatalf("order after sec2->sec1 = %v, want %v", got, wantAfterSec1)
		}
	})

	// 3. Attachment MIME Spoofing & Download Neutralization
	t.Run("Attachment_MIME_Security", func(t *testing.T) {
		// Upload SVG with spoofed Content-Type: image/png -> must be stored as text/plain.
		svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script></svg>`)
		resp, raw := doRaw(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments?name=xss.svg", threadAID), svgPayload, "image/png", opAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload spoofed svg: status=%d body=%s", resp.StatusCode, string(raw))
		}
		var upSVG map[string]any
		_ = json.Unmarshal(raw, &upSVG)
		svgAtt := upSVG["attachment"].(map[string]any)
		svgID := int64(svgAtt["id"].(float64))
		if svgAtt["content_type"] != "text/plain" {
			t.Fatalf("spoofed svg stored content_type = %v, want text/plain", svgAtt["content_type"])
		}

		// Download SVG -> must be served text/plain; charset=utf-8 with nosniff and sandbox CSP.
		dlResp, _ := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d", threadAID, svgID), nil, "", opAHeaders)
		if dlResp.StatusCode != http.StatusOK {
			t.Fatalf("download svg: status=%d", dlResp.StatusCode)
		}
		if got := dlResp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Fatalf("download svg Content-Type = %q, want text/plain; charset=utf-8", got)
		}
		if got := dlResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("download svg X-Content-Type-Options = %q, want nosniff", got)
		}
		if got := dlResp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
			t.Fatalf("download svg CSP = %q, want sandbox", got)
		}

		// Upload HTML with spoofed Content-Type: image/jpeg -> stored as text/plain.
		htmlPayload := []byte(`<!doctype html><html><body><script>alert(1)</script></body></html>`)
		resp, raw = doRaw(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments?name=evil.html", threadAID), htmlPayload, "image/jpeg", opAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload spoofed html: status=%d body=%s", resp.StatusCode, string(raw))
		}
		var upHTML map[string]any
		_ = json.Unmarshal(raw, &upHTML)
		htmlAtt := upHTML["attachment"].(map[string]any)
		htmlID := int64(htmlAtt["id"].(float64))
		if htmlAtt["content_type"] != "text/plain" {
			t.Fatalf("spoofed html stored content_type = %v, want text/plain", htmlAtt["content_type"])
		}

		// Simulate a legacy row whose content_type was application/octet-stream with a .svg filename:
		// download must NEVER promote .svg to image/svg+xml.
		if _, err := pool.Exec(ctx, `UPDATE attachments SET content_type = 'application/octet-stream' WHERE id = $1`, svgID); err != nil {
			t.Fatalf("force legacy octet-stream on svg: %v", err)
		}
		dlLegacy, _ := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d", threadAID, svgID), nil, "", opAHeaders)
		if dlLegacy.StatusCode != http.StatusOK {
			t.Fatalf("download legacy svg: status=%d", dlLegacy.StatusCode)
		}
		if got := dlLegacy.Header.Get("Content-Type"); strings.Contains(got, "svg") || strings.Contains(got, "html") {
			t.Fatalf("legacy svg served with dangerous Content-Type = %q", got)
		}
		if got := dlLegacy.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
			t.Fatalf("legacy octet-stream svg Content-Disposition = %q, want attachment", got)
		}

		// Upload binary ELF with spoofed Content-Type: image/png -> stored as application/octet-stream.
		elfPayload := []byte{0x7f, 'E', 'L', 'F', 0x02, 0x01, 0x01, 0x00, 0x00, 0x00}
		resp, raw = doRaw(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments?name=payload.bin", threadAID), elfPayload, "image/png", opAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload elf: status=%d body=%s", resp.StatusCode, string(raw))
		}
		var upELF map[string]any
		_ = json.Unmarshal(raw, &upELF)
		elfAtt := upELF["attachment"].(map[string]any)
		if elfAtt["content_type"] != "application/octet-stream" {
			t.Fatalf("elf stored content_type = %v, want application/octet-stream", elfAtt["content_type"])
		}
		_ = htmlID
	})

	// 4. Secret Erasure Leaks (Document backing deck/blocks/versions + Attachment thumbnail cache & headers)
	t.Run("Secret_Erasure_Document_And_Attachment_Thumbnails", func(t *testing.T) {
		// 4a. Document erasure must purge backing decks, blocks, and block_versions completely.
		resp, doc := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadAID), map[string]any{
			"title":   "Secret Credentials Draft",
			"content": "TOP-SECRET-KEY-V1-DO-NOT-LEAK",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("deposit doc: status=%d body=%v", resp.StatusCode, doc)
		}
		docID := int64(doc["id"].(float64))

		resp, _ = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadAID, docID), map[string]any{
			"content": "TOP-SECRET-KEY-V2-DO-NOT-LEAK",
		}, sessAHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("replace doc version: status=%d", resp.StatusCode)
		}

		var deckID int64
		if err := pool.QueryRow(ctx, `SELECT deck_id FROM documents WHERE id = $1`, docID).Scan(&deckID); err != nil {
			t.Fatalf("lookup backing deck_id: %v", err)
		}

		resp, eraseDoc := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/documents/%d/erase", threadAID, docID), map[string]any{
			"reason": "contained secret credentials",
		}, opAHeaders)
		if resp.StatusCode != http.StatusOK || eraseDoc["deleted"] != true {
			t.Fatalf("erase document: status=%d body=%v", resp.StatusCode, eraseDoc)
		}

		var deckCount, blockCount, versionCount int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM decks WHERE id = $1`, deckID).Scan(&deckCount)
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM blocks WHERE deck_id = $1`, deckID).Scan(&blockCount)
		_ = pool.QueryRow(ctx, `
			SELECT count(*) FROM block_versions
			WHERE content LIKE '%TOP-SECRET-KEY%'
		`).Scan(&versionCount)
		if deckCount != 0 || blockCount != 0 || versionCount != 0 {
			t.Fatalf("erased document leaked rows: decks=%d blocks=%d secret_versions=%d",
				deckCount, blockCount, versionCount)
		}

		resp, _ = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d", threadAID, deckID), nil, opAHeaders)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET erased backing deck: got %d, want 404", resp.StatusCode)
		}

		// 4b. Attachment thumbnail cache-control & erasure purge.
		pngBytes := makeWave1TestPNG(t)
		resp, raw := doRaw(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments?name=secret-screen.png", threadAID), pngBytes, "application/octet-stream", opAHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload png: status=%d body=%s", resp.StatusCode, string(raw))
		}
		var upPNG map[string]any
		_ = json.Unmarshal(raw, &upPNG)
		attID := int64(upPNG["attachment"].(map[string]any)["id"].(float64))

		// Fetch thumbnail while live: must succeed with private, no-cache (never immutable / 24h).
		thumbResp, thumbBody := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s", threadAID, attID), nil, "", opAHeaders)
		if thumbResp.StatusCode != http.StatusOK || len(thumbBody) == 0 {
			t.Fatalf("live thumbnail: status=%d len=%d", thumbResp.StatusCode, len(thumbBody))
		}
		cc := thumbResp.Header.Get("Cache-Control")
		if cc != "private, no-cache" || strings.Contains(cc, "immutable") || strings.Contains(cc, "86400") {
			t.Fatalf("live thumbnail Cache-Control = %q, want \"private, no-cache\"", cc)
		}
		etag := thumbResp.Header.Get("ETag")
		if etag == "" {
			t.Fatalf("expected non-empty ETag on thumbnail")
		}

		// Conditional 304 must also carry private, no-cache.
		condHeaders := map[string]string{
			"Cookie":            opAHeaders["Cookie"],
			"X-Agora-Interface": "1",
			"If-None-Match":     etag,
		}
		condResp, _ := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s", threadAID, attID), nil, "", condHeaders)
		if condResp.StatusCode != http.StatusNotModified {
			t.Fatalf("conditional thumbnail: got %d, want 304", condResp.StatusCode)
		}
		if gotCC := condResp.Header.Get("Cache-Control"); gotCC != "private, no-cache" {
			t.Fatalf("304 thumbnail Cache-Control = %q, want \"private, no-cache\"", gotCC)
		}

		// Erase the attachment permanently.
		resp, eraseAtt := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/erase", threadAID, attID), map[string]any{
			"reason": "secret screenshot",
		}, opAHeaders)
		if resp.StatusCode != http.StatusOK || eraseAtt["deleted"] != true {
			t.Fatalf("erase attachment: status=%d body=%v", resp.StatusCode, eraseAtt)
		}

		// After erasure, thumbnail MUST return 410 Gone (both normal and conditional If-None-Match).
		afterResp, _ := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s", threadAID, attID), nil, "", opAHeaders)
		if afterResp.StatusCode != http.StatusGone {
			t.Fatalf("erased attachment thumbnail: got %d, want 410", afterResp.StatusCode)
		}
		afterCondResp, _ := doRaw(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s", threadAID, attID), nil, "", condHeaders)
		if afterCondResp.StatusCode != http.StatusGone {
			t.Fatalf("erased attachment conditional thumbnail: got %d, want 410", afterCondResp.StatusCode)
		}
	})
}
