package httpapi_test

import (
	"bytes"
	"context"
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

func TestSessionLifecycleDeclarationResumeAndClose(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := ports.RealClock{}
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-lifecycle")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-lifecycle",
		Clock:         clk,
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Orchestration: orchSvc,
		EventBus:      bus,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	client := &testClient{t: t, baseURL: srv.URL, http: &http.Client{Timeout: 15 * time.Second}}

	setupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v3/ui/setup", bytes.NewReader([]byte(`{
		"login": "owner", "email": "owner@example.test", "display_name": "Owner",
		"organization_name": "Test Org", "personal_code": "super-secret-code-1234"
	}`)))
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Agora-Interface", "1")
	setupResp, err := client.http.Do(setupReq)
	if err != nil {
		t.Fatalf("setup request: %v", err)
	}
	setupResp.Body.Close()
	var opCookie string
	for _, ck := range setupResp.Cookies() {
		if ck.Name == "agora_interface" || ck.Name == "__Host-agora_interface" {
			opCookie = ck.Name + "=" + ck.Value
		}
	}
	opHeaders := map[string]string{"Cookie": opCookie, "X-Agora-Interface": "1"}

	enr := client.mustJSON(http.MethodPost, "/api/v3/enroll", nil, map[string]any{
		"machine": "workstation", "account": "owner", "kind": "machine",
	}, http.StatusCreated)
	client.mustJSON(http.MethodPost, "/api/v3/admin/enrollments/"+enr["user_code"].(string)+"/approve", opHeaders, map[string]any{}, http.StatusOK)
	tok := client.mustJSON(http.MethodPost, "/api/v3/enroll/token", nil, map[string]any{
		"device_code": enr["device_code"].(string),
	}, http.StatusOK)
	machHeaders := map[string]string{"X-Agora-Token": tok["token"].(string)}

	var ownerUserID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE login = 'owner'`).Scan(&ownerUserID); err != nil {
		t.Fatalf("query owner: %v", err)
	}

	// Seed a repository in the directory so session declaration links repository_id.
	var repoID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status)
		VALUES ($1, 'forge.example/org/my-app', 'my-app', 'active')
		RETURNING id
	`, ownerUserID).Scan(&repoID); err != nil {
		t.Fatalf("seed repository: %v", err)
	}

	t.Run("derived name, credential stripping, repository_id, ignored push_paused, and name_taken_on_machine", func(t *testing.T) {
		decl := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"agent_type":  "claude-code",
			"repo":        "My_App",
			"push_paused": true, // still sent by a connector not yet updated
			"remote":      "https://user:supersecret@forge.example:8443/org/my-app.git",
			"repo_root":   "/home/dev/my-app",
			"session_key": "key-resume-1",
			"role":        "Révision",
		}, http.StatusOK)

		ident := decl["identity"].(map[string]any)
		if ident["name"] != "my-app-claude" {
			t.Fatalf("derived name = %v, want my-app-claude", ident["name"])
		}
		if _, ok := decl["push_paused"]; ok {
			t.Fatalf("push_paused must no longer be served: %v", decl)
		}
		if gotRepoID, ok := decl["repository_id"].(float64); !ok || int64(gotRepoID) != repoID {
			t.Fatalf("repository_id = %v, want %d", decl["repository_id"], repoID)
		}

		sid := int64(decl["session_id"].(float64))
		var storedRemote string
		if err := pool.QueryRow(ctx, `SELECT repo_remote FROM sessions WHERE id = $1`, sid).Scan(&storedRemote); err != nil {
			t.Fatalf("query stored remote: %v", err)
		}
		if storedRemote != "forge.example/org/my-app" || strings.Contains(storedRemote, "supersecret") {
			t.Fatalf("stored repo_remote = %q, want stripped forge.example/org/my-app", storedRemote)
		}

		// Same name with a different agent_type -> 409 name_taken_on_machine.
		st, conflictBody := client.doJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name":       "my-app-claude",
			"agent_type": "gemini",
			"repo":       "my-app",
		})
		if st != http.StatusConflict || conflictBody["error"] != "name_taken_on_machine" {
			t.Fatalf("name conflict: status=%d body=%v", st, conflictBody)
		}

		// Duplicate role on POST -> accepted with role in ignored (case/accent insensitive).
		decl2 := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"agent_type": "claude-code",
			"repo":       "my-app",
			"role":       "revision",
		}, http.StatusOK)
		if decl2["role"] != "" {
			t.Fatalf("expected taken role to be left empty on POST, got %q", decl2["role"])
		}
		ignored, ok := decl2["ignored"].([]any)
		if !ok || len(ignored) == 0 || ignored[0].(map[string]any)["field"] != "role" {
			t.Fatalf("expected role in ignored, got %v", decl2["ignored"])
		}

		// Duplicate role on PATCH -> 409 role_taken.
		sid2 := int64(decl2["session_id"].(float64))
		stPatch, patchBody := client.doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/sessions/%d", sid2), machHeaders, map[string]any{
			"role": "REVISION",
		})
		if stPatch != http.StatusConflict || patchBody["error"] != "role_taken" {
			t.Fatalf("PATCH duplicate role: status=%d body=%v", stPatch, patchBody)
		}

		// Rune-safe role validation: 60 multi-byte runes allowed, 61 rejected with 422.
		role60 := strings.Repeat("é", 60)
		client.mustJSON(http.MethodPatch, fmt.Sprintf("/api/v3/sessions/%d", sid2), machHeaders, map[string]any{
			"role": role60,
		}, http.StatusOK)
		stLong, _ := client.doJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"agent_type": "claude-code",
			"repo":       "my-app",
			"role":       strings.Repeat("é", 61),
		})
		if stLong != http.StatusUnprocessableEntity {
			t.Fatalf("61-rune role status=%d, want 422", stLong)
		}

		// Advance cursor on sid, close sid, then re-declare with same session_key -> outcome=resumed.
		if _, err := pool.Exec(ctx, `UPDATE sessions SET inbox_msg_cursor = 42, inbox_bc_cursor = 7 WHERE id = $1`, sid); err != nil {
			t.Fatalf("set cursors: %v", err)
		}
		client.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v3/sessions/%d", sid), machHeaders, map[string]any{
			"reason": "detached",
		}, http.StatusOK)

		resumed := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"agent_type":  "claude-code",
			"repo":        "my-app",
			"session_key": "key-resume-1",
		}, http.StatusOK)
		if resumed["outcome"] != "resumed" {
			t.Fatalf("resumed outcome = %v, want resumed", resumed["outcome"])
		}
		if resumed["relaunch_state"] != "restarted" {
			t.Fatalf("resumed relaunch_state = %v, want restarted", resumed["relaunch_state"])
		}
		if gotOf, ok := resumed["relaunch_of"].(float64); !ok || int64(gotOf) != sid {
			t.Fatalf("resumed relaunch_of = %v, want %d", resumed["relaunch_of"], sid)
		}
		newSID := int64(resumed["session_id"].(float64))
		var msgCur, bcCur int64
		if err := pool.QueryRow(ctx, `SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = $1`, newSID).Scan(&msgCur, &bcCur); err != nil {
			t.Fatalf("query resumed cursors: %v", err)
		}
		if msgCur != 42 || bcCur != 7 {
			t.Fatalf("resumed cursors = (%d, %d), want (42, 7)", msgCur, bcCur)
		}
	})

	t.Run("accept pending_invitations on session declaration", func(t *testing.T) {
		// Create a starter session and thread, plus a target agent with a pending invitation.
		starter := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "starter", "agent_type": "claude-code", "repo": "demo",
		}, http.StatusOK)
		starterHeaders := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": starter["code"].(string)}
		th := client.mustJSON(http.MethodPost, "/api/v3/threads", opHeaders, map[string]any{
			"subject":      "Pending invitation thread",
			"participants": []string{"starter@workstation#" + starter["code"].(string)},
		}, http.StatusCreated)
		threadID := int64(th["id"].(float64))

		// Declare and immediately close target agent so it exists in agents table.
		tmpTarget := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "offline-worker", "agent_type": "gemini", "repo": "demo",
		}, http.StatusOK)
		tmpSID := int64(tmpTarget["session_id"].(float64))
		var targetAgentID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, tmpSID).Scan(&targetAgentID); err != nil {
			t.Fatalf("query target agent: %v", err)
		}
		client.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v3/sessions/%d", tmpSID), machHeaders, map[string]any{}, http.StatusOK)

		var invID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO pending_invitations (thread_id, agent_id, invited_by_kind, invited_by_label, include_history, reads_from, expires_at, state)
			VALUES ($1, $2, 'human', 'owner@agora', true, 0, now() + interval '1 day', 'pending')
			RETURNING id
		`, threadID, targetAgentID).Scan(&invID); err != nil {
			t.Fatalf("seed pending_invitation: %v", err)
		}

		// Target agent comes online -> pending invitation accepted automatically!
		reborn := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "offline-worker", "agent_type": "gemini", "repo": "demo",
		}, http.StatusOK)
		rebornSID := int64(reborn["session_id"].(float64))

		var invState string
		var invSess *int64
		if err := pool.QueryRow(ctx, `SELECT state, session_id FROM pending_invitations WHERE id = $1`, invID).Scan(&invState, &invSess); err != nil {
			t.Fatalf("query invitation state: %v", err)
		}
		if invState != "accepted" || invSess == nil || *invSess != rebornSID {
			t.Fatalf("pending_invitation state=%q session_id=%v, want accepted/%d", invState, invSess, rebornSID)
		}
		var partCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, threadID, rebornSID).Scan(&partCount); err != nil {
			t.Fatalf("count participant: %v", err)
		}
		if partCount != 1 {
			t.Fatalf("expected reborn session to be added as participant, count=%d", partCount)
		}
		_ = starterHeaders
	})

	t.Run("CloseSession preserves archived threads and launch handoffs, transfers creator, lifts mandate, emits removed", func(t *testing.T) {
		creator := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "departing", "agent_type": "claude-code", "repo": "demo", "role": "lead",
		}, http.StatusOK)
		peer := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "successor", "agent_type": "claude-code", "repo": "demo", "role": "backup",
		}, http.StatusOK)
		creatorSID := int64(creator["session_id"].(float64))
		peerSID := int64(peer["session_id"].(float64))
		creatorHeaders := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": creator["code"].(string)}

		var creatorAgentID, peerAgentID int64
		_ = pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, creatorSID).Scan(&creatorAgentID)
		_ = pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, peerSID).Scan(&peerAgentID)

		// Open thread where departing session is creator AND holds the mandate.
		openTh := client.mustJSON(http.MethodPost, "/api/v3/threads", creatorHeaders, map[string]any{
			"subject":      "Open thread for close cleanup",
			"participants": []string{"successor@workstation#" + peer["code"].(string)},
		}, http.StatusCreated)
		openTID := int64(openTh["id"].(float64))
		if _, err := pool.Exec(ctx, `
			UPDATE threads
			SET mandate_mode = 'fixed', mandate_holder = $2, mandate_session = $3, mandate_since = now()
			WHERE id = $1
		`, openTID, creatorAgentID, creatorSID); err != nil {
			t.Fatalf("set mandate: %v", err)
		}

		// Archived thread where departing session participates -> MUST NOT be mutated!
		archTh := client.mustJSON(http.MethodPost, "/api/v3/threads", creatorHeaders, map[string]any{
			"subject":      "Archived thread immutable",
			"participants": []string{"successor@workstation#" + peer["code"].(string)},
		}, http.StatusCreated)
		archTID := int64(archTh["id"].(float64))
		if _, err := pool.Exec(ctx, `UPDATE threads SET state = 'archived', archived_at = now() WHERE id = $1`, archTID); err != nil {
			t.Fatalf("archive thread: %v", err)
		}

		// Seed a 'launch' handoff on creatorSID (MUST stay 'launch' on close),
		// and a 'handoff_note' handoff on a separate closing session (MUST become 'abandoned').
		noteSess := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
			"name": "departing-note", "agent_type": "claude-code", "repo": "demo",
		}, http.StatusOK)
		noteSID := int64(noteSess["session_id"].(float64))
		var noteAgentID int64
		_ = pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, noteSID).Scan(&noteAgentID)

		var launchHandoffID, noteHandoffID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, handoff_note, due_at)
			VALUES ($1, $2, 'launch', 'agent', 'departing@workstation', 'handoff note ready', now() + interval '10 min')
			RETURNING id
		`, creatorSID, creatorAgentID).Scan(&launchHandoffID); err != nil {
			t.Fatalf("seed launch handoff: %v", err)
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, due_at)
			VALUES ($1, $2, 'handoff_note', 'agent', 'departing-note@workstation', now() + interval '10 min')
			RETURNING id
		`, noteSID, noteAgentID).Scan(&noteHandoffID); err != nil {
			t.Fatalf("seed note handoff: %v", err)
		}

		// Close both departing sessions.
		client.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v3/sessions/%d", creatorSID), creatorHeaders, map[string]any{
			"reason": "detached",
		}, http.StatusOK)
		client.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v3/sessions/%d", noteSID), machHeaders, map[string]any{
			"reason": "detached",
		}, http.StatusOK)

		// 1) Archived thread still has the departing session participant row.
		var archPartCount int
		_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND session_id = $2`, archTID, creatorSID).Scan(&archPartCount)
		if archPartCount != 1 {
			t.Fatalf("archived thread was mutated: participant count = %d, want 1", archPartCount)
		}

		// 2) Launch handoff stayed 'launch', handoff_note became 'abandoned'.
		var launchState, noteState string
		_ = pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, launchHandoffID).Scan(&launchState)
		_ = pool.QueryRow(ctx, `SELECT state FROM handoffs WHERE id = $1`, noteHandoffID).Scan(&noteState)
		if launchState != "launch" {
			t.Fatalf("launch handoff state = %q, want launch", launchState)
		}
		if noteState != "abandoned" {
			t.Fatalf("handoff_note state = %q, want abandoned", noteState)
		}

		// 3) Open thread transferred creator to peer, lifted mandate, removed departing session, and emitted 'removed' message.
		var newCreatorAgent int64
		var newCreatorSess *int64
		var mandateMode string
		var mandateHolder, mandateSess *int64
		if err := pool.QueryRow(ctx, `
			SELECT created_by, created_session, mandate_mode, mandate_holder, mandate_session
			FROM threads WHERE id = $1
		`, openTID).Scan(&newCreatorAgent, &newCreatorSess, &mandateMode, &mandateHolder, &mandateSess); err != nil {
			t.Fatalf("query open thread after close: %v", err)
		}
		if newCreatorAgent != peerAgentID || newCreatorSess == nil || *newCreatorSess != peerSID {
			t.Fatalf("creator = (%d, %v), want (%d, %d)", newCreatorAgent, newCreatorSess, peerAgentID, peerSID)
		}
		if mandateMode != "floating" || mandateHolder != nil || mandateSess != nil {
			t.Fatalf("mandate not lifted: mode=%q holder=%v sess=%v", mandateMode, mandateHolder, mandateSess)
		}

		var removedContent string
		if err := pool.QueryRow(ctx, `
			SELECT content FROM messages
			WHERE thread_id = $1 AND kind = 'system' AND event = 'removed'
			ORDER BY id DESC LIMIT 1
		`, openTID).Scan(&removedContent); err != nil {
			t.Fatalf("query removed system message: %v", err)
		}
		if !strings.Contains(removedContent, "creator role passes to") || !strings.Contains(removedContent, "mandate, which is lifted") {
			t.Fatalf("unexpected removed system message: %q", removedContent)
		}
	})
}
