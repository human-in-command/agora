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
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestOpusAuditP2CFixesIntegration(t *testing.T) {
	pool := startParityPG(t)
	clk := ports.NewFakeClock(time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC))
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

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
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
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawResp, _ := io.ReadAll(resp.Body)
		var parsed map[string]any
		_ = json.Unmarshal(rawResp, &parsed)
		return resp, parsed
	}

	ctx := context.Background()
	now := clk.Now().UTC()

	// Seed owner user, UI session, machine, machine token, human agent, and 3 worker agents/sessions.
	var ownerID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('p2c-owner', 'P2C Owner', 'p2c-owner@example.test', TRUE, 'active', $1)
		RETURNING id
	`, now).Scan(&ownerID); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	ownerTok := "p2c-owner-ui-token"
	if _, err := pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(ownerTok), ownerID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("seed ui_session: %v", err)
	}
	ownerHeaders := map[string]string{
		"Cookie":            "agora_interface=" + ownerTok,
		"X-Agora-Interface": "1",
	}

	var machineID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, owner_user_id, kind, is_operator, created_at)
		VALUES ('box-p2c', $1, 'machine', TRUE, $2)
		RETURNING id
	`, ownerID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	machineTok := "p2c-machine-token-secret"
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
		VALUES ($1, $2, $3, 'bootstrap')
	`, machineID, app.SHA256Hex(machineTok), now); err != nil {
		t.Fatalf("seed machine_token: %v", err)
	}

	var humanAgentID, alphaAgentID, betaAgentID, gammaAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, user_id, created_at)
		VALUES ($1, 'p2c-human', 'human', '', $2, $3) RETURNING id
	`, machineID, ownerID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at)
		VALUES ($1, 'alpha', 'claude', 'agora', $2) RETURNING id
	`, machineID, now).Scan(&alphaAgentID); err != nil {
		t.Fatalf("seed alpha agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at)
		VALUES ($1, 'beta', 'claude', 'agora', $2) RETURNING id
	`, machineID, now).Scan(&betaAgentID); err != nil {
		t.Fatalf("seed beta agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at)
		VALUES ($1, 'gamma', 'claude', 'agora', $2) RETURNING id
	`, machineID, now).Scan(&gammaAgentID); err != nil {
		t.Fatalf("seed gamma agent: %v", err)
	}

	var alphaSessID, betaSessID, gammaSessID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'alp01', 'lead', 'claude', 'poll', $2, $2) RETURNING id
	`, alphaAgentID, now).Scan(&alphaSessID); err != nil {
		t.Fatalf("seed alpha session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'bet01', 'worker', 'claude', 'poll', $2, $2) RETURNING id
	`, betaAgentID, now).Scan(&betaSessID); err != nil {
		t.Fatalf("seed beta session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'gam01', 'outsider', 'claude', 'poll', $2, $2) RETURNING id
	`, gammaAgentID, now).Scan(&gammaSessID); err != nil {
		t.Fatalf("seed gamma session: %v", err)
	}

	alphaHeaders := map[string]string{
		"X-Agora-Token":   machineTok,
		"X-Agora-Session": "alp01",
	}
	betaHeaders := map[string]string{
		"X-Agora-Token":   machineTok,
		"X-Agora-Session": "bet01",
	}
	gammaHeaders := map[string]string{
		"X-Agora-Token":   machineTok,
		"X-Agora-Session": "gam01",
	}

	// =========================================================================
	// 1. Erase attachment referenced by a deck block -> 200 OK (no CHECK 500)
	// =========================================================================
	t.Run("EraseAttachmentReferencedByDeckBlock", func(t *testing.T) {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (scope, owner_user_id, subject, state, access, created_by, created_at, last_activity_at)
			VALUES ('personal', $1, 'Deck Attachment Erase', 'open', 'free', $2, $3, $3)
			RETURNING id
		`, ownerID, humanAgentID, now).Scan(&threadID); err != nil {
			t.Fatalf("seed thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from)
			VALUES ($1, $2, 'creator', $3, 0)
		`, threadID, humanAgentID, now); err != nil {
			t.Fatalf("seed participant: %v", err)
		}

		var deckID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_at)
			VALUES ($1, 'Review Deck', $2, $3) RETURNING id
		`, threadID, humanAgentID, now).Scan(&deckID); err != nil {
			t.Fatalf("seed deck: %v", err)
		}

		blobKey := "threads/p2c/deck-secret.png"
		if _, err := objStore.Put(ctx, blobKey, "image/png", 14, bytes.NewReader([]byte("fake-png-bytes"))); err != nil {
			t.Fatalf("put blob: %v", err)
		}

		var attID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO attachments (thread_id, name, content_type, size_bytes, sha256, object_key, created_by, created_at)
			VALUES ($1, 'deck-secret.png', 'image/png', 14, $2, $3, $4, $5)
			RETURNING id
		`, threadID, strings.Repeat("b", 64), blobKey, humanAgentID, now).Scan(&attID); err != nil {
			t.Fatalf("seed attachment: %v", err)
		}

		var blockID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO blocks (deck_id, thread_id, position, type, attachment_id, caption, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
			VALUES ($1, $2, 1, 'attachment', $3, 'Secret screenshot', 'to_review', 1, $4, $4, $4, $5, $5)
			RETURNING id
		`, deckID, threadID, attID, humanAgentID, now).Scan(&blockID); err != nil {
			t.Fatalf("seed attachment block: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO block_versions (block_id, version, operation, attachment_id, caption, position, archived, status, by_agent, at)
			VALUES ($1, 1, 'add', $2, 'Secret screenshot', 1, FALSE, 'to_review', $3, $4)
		`, blockID, attID, humanAgentID, now); err != nil {
			t.Fatalf("seed block version: %v", err)
		}

		resp, body := doJSON(http.MethodPost,
			fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/erase", threadID, attID),
			map[string]any{"reason": "contained API key"},
			ownerHeaders,
		)
		if resp.StatusCode != http.StatusOK || body["deleted"] != true || body["file_removed"] != true {
			t.Fatalf("erase deck attachment: got %d %v", resp.StatusCode, body)
		}
		if _, err := objStore.Head(ctx, blobKey); err == nil {
			t.Fatalf("expected blob %q to be deleted from object store", blobKey)
		}
		var archivedAt *time.Time
		if err := pool.QueryRow(ctx, `SELECT archived_at FROM attachments WHERE id = $1`, attID).Scan(&archivedAt); err != nil {
			t.Fatalf("expected attachment row preserved for deck FK: %v", err)
		}
		if archivedAt == nil {
			t.Fatalf("expected attachment archived_at set after erase")
		}
		var blockAttID int64
		if err := pool.QueryRow(ctx, `SELECT attachment_id FROM blocks WHERE id = $1`, blockID).Scan(&blockAttID); err != nil || blockAttID != attID {
			t.Fatalf("expected blocks.attachment_id intact (%d), got %d err=%v", attID, blockAttID, err)
		}
	})

	// =========================================================================
	// 2. Availability liaison: "launch" dispatches real spawn action
	// =========================================================================
	t.Run("AvailabilityLiaisonLaunch", func(t *testing.T) {
		var orgID, teamID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO organizations (name, created_at)
			VALUES ('P2C Org', $1) RETURNING id
		`, now).Scan(&orgID); err != nil {
			t.Fatalf("seed org: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO memberships (organization_id, user_id, role, created_at)
			VALUES ($1, $2, 'owner', $3)
		`, orgID, ownerID, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO teams (organization_id, name, created_at)
			VALUES ($1, 'Platform', $2) RETURNING id
		`, orgID, now).Scan(&teamID); err != nil {
			t.Fatalf("seed team: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO team_members (team_id, user_id, created_at)
			VALUES ($1, $2, $3)
		`, teamID, ownerID, now); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}

		resp, body := doJSON(http.MethodPost, "/api/v3/ui/availabilities", map[string]any{
			"agent":     "alpha@box-p2c",
			"team_id":   teamID,
			"direction": "both",
			"liaison":   "launch",
		}, ownerHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create availability with liaison=launch: got %d %v", resp.StatusCode, body)
		}
		avObj, ok := body["availability"].(map[string]any)
		if !ok {
			t.Fatalf("missing availability object: %v", body)
		}
		avID := int64(avObj["id"].(float64))

		launchObj, ok := body["launch"].(map[string]any)
		if !ok || launchObj == nil {
			t.Fatalf("expected non-nil launch payload, got %#v", body["launch"])
		}
		actID := int64(launchObj["action_id"].(float64))
		if actID <= 0 || launchObj["state"] != "requested" {
			t.Fatalf("unexpected launch payload: %#v", launchObj)
		}

		var actType string
		var rawParams []byte
		if err := pool.QueryRow(ctx, `SELECT type, parameters FROM actions WHERE id = $1`, actID).Scan(&actType, &rawParams); err != nil {
			t.Fatalf("load spawn action %d: %v", actID, err)
		}
		if actType != domain.ActionTypeSessionSpawn {
			t.Fatalf("expected action type %q, got %q", domain.ActionTypeSessionSpawn, actType)
		}
		var params map[string]any
		_ = json.Unmarshal(rawParams, &params)
		if int64(params["availability_id"].(float64)) != avID {
			t.Fatalf("expected availability_id=%d in action parameters, got %#v", avID, params["availability_id"])
		}
	})

	// =========================================================================
	// 3. Read-only GET block and GET request succeed on archived threads
	// =========================================================================
	t.Run("ArchivedThreadReadBlocksAndRequests", func(t *testing.T) {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (scope, owner_user_id, subject, state, access, created_by, created_at, last_activity_at)
			VALUES ('personal', $1, 'Archived Reads', 'open', 'free', $2, $3, $3)
			RETURNING id
		`, ownerID, alphaAgentID, now).Scan(&threadID); err != nil {
			t.Fatalf("seed thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0)
		`, threadID, alphaAgentID, alphaSessID, now); err != nil {
			t.Fatalf("seed participant: %v", err)
		}

		var deckID, blockID, reqMsgID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, created_at)
			VALUES ($1, 'Archived Deck', $2, $3) RETURNING id
		`, threadID, alphaAgentID, now).Scan(&deckID); err != nil {
			t.Fatalf("seed deck: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO blocks (deck_id, thread_id, position, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
			VALUES ($1, $2, 1, 'text', 'Final archived note', 'kept', 1, $3, $3, $3, $4, $4)
			RETURNING id
		`, deckID, threadID, alphaAgentID, now).Scan(&blockID); err != nil {
			t.Fatalf("seed block: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'request', $3, $4, 'Please confirm deployment', $5)
			RETURNING id
		`, threadID, ownerID, alphaAgentID, alphaSessID, now).Scan(&reqMsgID); err != nil {
			t.Fatalf("seed request message: %v", err)
		}

		// Archive the thread.
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'archived', archived_at = $2 WHERE id = $1`, threadID, now); err != nil {
			t.Fatalf("archive thread: %v", err)
		}

		// GET block on archived thread -> 200 OK.
		resp, body := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), nil, alphaHeaders)
		if resp.StatusCode != http.StatusOK || int64(body["id"].(float64)) != blockID {
			t.Fatalf("GET archived block: got %d %v", resp.StatusCode, body)
		}

		// GET request on archived thread (agent + UI routes) -> 200 OK.
		resp, body = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/requests/%d", reqMsgID), nil, alphaHeaders)
		if resp.StatusCode != http.StatusOK || int64(body["id"].(float64)) != reqMsgID {
			t.Fatalf("GET archived request: got %d %v", resp.StatusCode, body)
		}
		resp, body = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/requests/%d", reqMsgID), nil, ownerHeaders)
		if resp.StatusCode != http.StatusOK || int64(body["id"].(float64)) != reqMsgID {
			t.Fatalf("GET archived UI request: got %d %v", resp.StatusCode, body)
		}
	})

	// =========================================================================
	// 4. Transactional mandate: participant guard, fixed mode, audit & event
	// =========================================================================
	t.Run("TransactionalMandateTake", func(t *testing.T) {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (scope, owner_user_id, subject, state, access, mandate_mode, mandate_holder, mandate_session, mandate_since, created_by, created_at, last_activity_at)
			VALUES ('personal', $1, 'Mandate Thread', 'open', 'free', 'floating', $2, $3, $4, $2, $4, $4)
			RETURNING id
		`, ownerID, alphaAgentID, alphaSessID, now).Scan(&threadID); err != nil {
			t.Fatalf("seed mandate thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0), ($1, $5, $6, 'member', $4, 0)
		`, threadID, alphaAgentID, alphaSessID, now, betaAgentID, betaSessID); err != nil {
			t.Fatalf("seed mandate participants: %v", err)
		}

		// Non-participant (gamma) -> 403 not_participant.
		resp, body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", threadID), map[string]any{
			"human_spoke_at": now.Format(time.RFC3339),
			"line":           "Outsider attempting takeover",
		}, gammaHeaders)
		if resp.StatusCode != http.StatusForbidden || body["error"] != "not_participant" {
			t.Fatalf("non-participant mandate: got %d %v", resp.StatusCode, body)
		}

		// Future human_spoke_at -> 422.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", threadID), map[string]any{
			"human_spoke_at": now.Add(10 * time.Minute).Format(time.RFC3339),
			"line":           "Future timestamp",
		}, betaHeaders)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("future human_spoke_at: got %d %v", resp.StatusCode, body)
		}

		// Fixed mandate mode -> 409 mandate_fixed.
		if _, err := pool.Exec(ctx, `UPDATE threads SET mandate_mode = 'fixed' WHERE id = $1`, threadID); err != nil {
			t.Fatalf("set mandate_mode fixed: %v", err)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", threadID), map[string]any{
			"human_spoke_at": now.Format(time.RFC3339),
			"line":           "Trying to take fixed mandate",
		}, betaHeaders)
		if resp.StatusCode != http.StatusConflict || body["error"] != "mandate_fixed" {
			t.Fatalf("fixed mandate: got %d %v", resp.StatusCode, body)
		}

		// Back to floating: beta takes the mandate -> 200 OK.
		if _, err := pool.Exec(ctx, `UPDATE threads SET mandate_mode = 'floating' WHERE id = $1`, threadID); err != nil {
			t.Fatalf("set mandate_mode floating: %v", err)
		}
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", threadID), map[string]any{
			"human_spoke_at": now.Format(time.RFC3339),
			"line":           "Human asked beta to coordinate release",
		}, betaHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("take floating mandate: got %d %v", resp.StatusCode, body)
		}
		sysMsgID := int64(body["system_message_id"].(float64))

		// Verify mandate_transfers audit row.
		var fromAgent *int64
		var toAgent, trSessID int64
		var trLine string
		if err := pool.QueryRow(ctx, `
			SELECT from_agent, to_agent, session_id, line
			FROM mandate_transfers
			WHERE thread_id = $1
			ORDER BY id DESC LIMIT 1
		`, threadID).Scan(&fromAgent, &toAgent, &trSessID, &trLine); err != nil {
			t.Fatalf("load mandate_transfers: %v", err)
		}
		if fromAgent == nil || *fromAgent != alphaAgentID || toAgent != betaAgentID || trSessID != betaSessID || trLine != "Human asked beta to coordinate release" {
			t.Fatalf("unexpected mandate_transfers row: from=%v to=%d sess=%d line=%q", fromAgent, toAgent, trSessID, trLine)
		}

		// Verify system message has event = 'mandate'.
		var msgEvent string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(event, '') FROM messages WHERE id = $1`, sysMsgID).Scan(&msgEvent); err != nil {
			t.Fatalf("load mandate system message: %v", err)
		}
		if msgEvent != "mandate" {
			t.Fatalf("expected system message event='mandate', got %q", msgEvent)
		}

		// Already holder (beta again) -> 409 already_holder.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/mandate", threadID), map[string]any{
			"human_spoke_at": now.Format(time.RFC3339),
			"line":           "Taking again",
		}, betaHeaders)
		if resp.StatusCode != http.StatusConflict || body["error"] != "already_holder" {
			t.Fatalf("already holder: got %d %v", resp.StatusCode, body)
		}
	})

	// =========================================================================
	// 5. Custom resume:true choice reset on PATCH block & request.replaces guard
	// =========================================================================
	t.Run("CustomResumeChoiceAndRequestReplacesGuard", func(t *testing.T) {
		var threadID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO threads (scope, owner_user_id, subject, state, access, created_by, created_at, last_activity_at)
			VALUES ('personal', $1, 'Resume & Replaces', 'open', 'free', $2, $3, $3)
			RETURNING id
		`, ownerID, alphaAgentID, now).Scan(&threadID); err != nil {
			t.Fatalf("seed thread: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, reads_from)
			VALUES ($1, $2, $3, 'creator', $4, 0), ($1, $5, $6, 'member', $4, 0)
		`, threadID, alphaAgentID, alphaSessID, now, betaAgentID, betaSessID); err != nil {
			t.Fatalf("seed participants: %v", err)
		}

		// Custom deck choice with resume: true in reviewed state (next round opens on edit).
		var deckID, blockID int64
		customChoices := `[{"key":"approved","label":"Approved","resume":false},{"key":"revise","label":"Revise","resume":true}]`
		if err := pool.QueryRow(ctx, `
			INSERT INTO decks (thread_id, title, owner_agent, choice, state, reviewed_at, created_at)
			VALUES ($1, 'Custom Choices Deck', $2, $3::jsonb, 'reviewed', $4, $4) RETURNING id
		`, threadID, alphaAgentID, customChoices, now).Scan(&deckID); err != nil {
			t.Fatalf("seed custom deck: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO blocks (deck_id, thread_id, position, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
			VALUES ($1, $2, 1, 'text', 'Draft v1', 'revise', 1, $3, $3, $3, $4, $4)
			RETURNING id
		`, deckID, threadID, alphaAgentID, now).Scan(&blockID); err != nil {
			t.Fatalf("seed custom-status block: %v", err)
		}

		resp, body := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, blockID), map[string]any{
			"version": 1,
			"content": "Draft v2 revised",
		}, alphaHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PATCH block with custom resume status: got %d %v", resp.StatusCode, body)
		}
		if body["status"] != "to_review" {
			t.Fatalf("expected status reset to 'to_review', got %#v", body["status"])
		}

		// Alpha posts a request.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "Original request from alpha",
			"request": map[string]any{
				"recipients": []string{"beta@box-p2c#bet01"},
			},
		}, alphaHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("alpha post request: got %d %v", resp.StatusCode, body)
		}
		var reqAlphaID int64
		if v, ok := body["id"].(float64); ok {
			reqAlphaID = int64(v)
		} else if v, ok := body["message_id"].(float64); ok {
			reqAlphaID = int64(v)
		} else if msgObj, ok := body["message"].(map[string]any); ok {
			reqAlphaID = int64(msgObj["id"].(float64))
		} else {
			t.Fatalf("could not extract request message id from %v", body)
		}

		// Beta catches up, then attempts to replace alpha's request -> 403 not_author.
		doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), nil, betaHeaders)
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "Beta trying to replace alpha's request",
			"request": map[string]any{
				"recipients": []string{"alpha@box-p2c#alp01"},
				"replaces":   []int64{reqAlphaID},
			},
		}, betaHeaders)
		if resp.StatusCode != http.StatusForbidden || body["error"] != "not_author" {
			t.Fatalf("beta replacing alpha's request: got %d %v", resp.StatusCode, body)
		}
		var withdrawnAt *time.Time
		if err := pool.QueryRow(ctx, `SELECT withdrawn_at FROM messages WHERE id = $1`, reqAlphaID).Scan(&withdrawnAt); err != nil {
			t.Fatalf("check alpha request withdrawn_at: %v", err)
		}
		if withdrawnAt != nil {
			t.Fatalf("expected alpha's request to remain open after forbidden replace")
		}

		// Alpha replaces own request -> 201 Created and original withdrawn.
		resp, body = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "Updated request from alpha",
			"request": map[string]any{
				"recipients": []string{"beta@box-p2c#bet01"},
				"replaces":   []int64{reqAlphaID},
			},
		}, alphaHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("alpha replacing own request: got %d %v", resp.StatusCode, body)
		}
		if err := pool.QueryRow(ctx, `SELECT withdrawn_at FROM messages WHERE id = $1`, reqAlphaID).Scan(&withdrawnAt); err != nil {
			t.Fatalf("check alpha request withdrawn_at after self-replace: %v", err)
		}
		if withdrawnAt == nil {
			t.Fatalf("expected alpha's original request to be withdrawn after self-replace")
		}
	})
}
