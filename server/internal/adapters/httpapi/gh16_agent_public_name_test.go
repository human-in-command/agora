package httpapi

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

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

// TestGH16_HideFolderNameInPublicAgentNamesPG17 verifies owner vs. other-user
// views across threads, participants, messages, delivery, For You cards, team
// views, Network overview, documents, scoped agent:<id> / dispo:<n> addressing,
// and SSE payload hygiene (GitHub #16).
func TestGH16_HideFolderNameInPublicAgentNamesPG17(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	now := time.Now().UTC().Truncate(time.Second)
	clk := &mutableTestClock{now: now}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	gwRepo := postgres.NewGatewayRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	authSvc.SetEphemeralStore(ephemeral)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-gh16")
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-gh16")

	router := NewRouter(Dependencies{
		Version:       "test-gh16",
		Clock:         clk,
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projSvc,
		UI:               uiSvc,
		PublicAgentNames: msgRepo,
		EventBus:         bus,
		Ephemeral:        ephemeral,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new req %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawBytes, _ := io.ReadAll(resp.Body)
		rawStr := string(rawBytes)
		var out map[string]any
		_ = json.Unmarshal(rawBytes, &out)
		return resp, out, rawStr
	}

	seedUser := func(login, display string, admin bool) (int64, map[string]string) {
		var uid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, platform_admin, created_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id
		`, login, display, login+"@example.test", admin, now).Scan(&uid); err != nil {
			t.Fatalf("seed user %s: %v", login, err)
		}
		rawTok := "ui-gh16-" + login
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at)
			VALUES ($1, $2, $3, $4)
		`, app.SHA256Hex(rawTok), uid, now, now.Add(24*time.Hour)); err != nil {
			t.Fatalf("seed ui_session %s: %v", login, err)
		}
		return uid, map[string]string{
			"Cookie":            "agora_interface=" + rawTok,
			"X-Agora-Interface": "1",
		}
	}

	aliceID, uiAlice := seedUser("alice", "Alice", true)
	bobID, uiBob := seedUser("bob", "Bob", false)

	var orgID, teamID int64
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (name, created_at) VALUES ('Acme Org', $1) RETURNING id`, now).Scan(&orgID); err != nil {
		t.Fatalf("seed org: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (organization_id, name, is_default, created_at) VALUES ($1, 'Core Team', FALSE, $2) RETURNING id`, orgID, now).Scan(&teamID); err != nil {
		t.Fatalf("seed team: %v", err)
	}
	for _, uid := range []int64{aliceID, bobID} {
		if _, err := pool.Exec(ctx, `INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'member', $3)`, orgID, uid, now); err != nil {
			t.Fatalf("seed membership: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id, created_at) VALUES ($1, $2, $3)`, teamID, uid, now); err != nil {
			t.Fatalf("seed team_member: %v", err)
		}
	}

	seedMachine := func(name string, ownerID int64, rawTok string) int64 {
		var mid int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO machines (name, owner_user_id, kind, is_operator, is_interface, created_at)
			VALUES ($1, $2, 'machine', FALSE, FALSE, $3) RETURNING id
		`, name, ownerID, now).Scan(&mid); err != nil {
			t.Fatalf("seed machine %s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO machine_tokens (machine_id, token_hash, issued_at, issued_via)
			VALUES ($1, $2, $3, 'bootstrap')
		`, mid, app.SHA256Hex(rawTok), now); err != nil {
			t.Fatalf("seed token %s: %v", name, err)
		}
		return mid
	}

	tokAlice := "tok-gh16-alice"
	tokBob := "tok-gh16-bob"
	machAlice := seedMachine("alice-laptop", aliceID, tokAlice)
	machBob := seedMachine("bob-laptop", bobID, tokBob)

	// Human agents for Alice and Bob.
	var humanAliceID, humanBobID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'alice', 'human', 'aucun', $2, $3, $3) RETURNING id
	`, machAlice, aliceID, now).Scan(&humanAliceID); err != nil {
		t.Fatalf("seed humanAlice: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'bob', 'human', 'aucun', $2, $3, $3) RETURNING id
	`, machBob, bobID, now).Scan(&humanBobID); err != nil {
		t.Fatalf("seed humanBob: %v", err)
	}

	// Alice's projects:
	// 1. Merged repo ("secret-client-x") -> target repo ("core-billing") with sheet title "Billing Platform".
	// 2. Unwritten repo ("private-lab") with display_name="private-lab" and current_version=0 (no sheet title!).
	var billingTargetRepoID, mergedSourceRepoID, privateLabRepoID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, current_version, created_at, updated_at)
		VALUES ($1, 'github.com/acme/core-billing', 'core-billing', 'active', 1, $2, $2) RETURNING id
	`, aliceID, now).Scan(&billingTargetRepoID); err != nil {
		t.Fatalf("seed billing target repo: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO repository_sheet_versions (repository_id, version, title, mission, author_kind, author_label, created_at)
		VALUES ($1, 1, 'Billing Platform', 'Handles invoicing', 'human', 'alice', $2)
	`, billingTargetRepoID, now); err != nil {
		t.Fatalf("seed billing sheet: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, current_version, merged_into_id, created_at, updated_at)
		VALUES ($1, 'github.com/acme/secret-client-x', 'secret-client-x', 'active', 0, $2, $3, $3) RETURNING id
	`, aliceID, billingTargetRepoID, now).Scan(&mergedSourceRepoID); err != nil {
		t.Fatalf("seed merged source repo: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, current_version, created_at, updated_at)
		VALUES ($1, 'github.com/acme/private-lab', 'private-lab', 'active', 0, $2, $2) RETURNING id
	`, aliceID, now).Scan(&privateLabRepoID); err != nil {
		t.Fatalf("seed private lab repo: %v", err)
	}

	// Alice's two coding agents with sensitive local folder names in agents.name and agents.repo.
	var aliceSheetAgentID, aliceFallbackAgentID, bobAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'secret-client-x-claude', 'claude-code', 'secret-client-x', $2, $2) RETURNING id
	`, machAlice, now).Scan(&aliceSheetAgentID); err != nil {
		t.Fatalf("seed aliceSheetAgent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'private-lab-gemini', 'gemini', 'private-lab', $2, $2) RETURNING id
	`, machAlice, now).Scan(&aliceFallbackAgentID); err != nil {
		t.Fatalf("seed aliceFallbackAgent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
		VALUES ($1, 'bob-sandbox-codex', 'codex', 'bob-sandbox', $2, $2) RETURNING id
	`, machBob, now).Scan(&bobAgentID); err != nil {
		t.Fatalf("seed bobAgent: %v", err)
	}

	// Sessions for Alice's two agents (linked to repositories) and Bob's liaison session.
	var sessAliceSheetID, sessAliceFallbackID, sessBobID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, repository_id, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'as001', 'claude-code', 'Billing Liaison', $2, 'push', $3, $3) RETURNING id
	`, aliceSheetAgentID, mergedSourceRepoID, now).Scan(&sessAliceSheetID); err != nil {
		t.Fatalf("seed sessAliceSheet: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, repository_id, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'af001', 'gemini', NULL, $2, 'push', $3, $3) RETURNING id
	`, aliceFallbackAgentID, privateLabRepoID, now).Scan(&sessAliceFallbackID); err != nil {
		t.Fatalf("seed sessAliceFallback: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, role, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'bb001', 'codex', 'Bob Liaison', 'push', $2, $2) RETURNING id
	`, bobAgentID, now).Scan(&sessBobID); err != nil {
		t.Fatalf("seed sessBob: %v", err)
	}

	// Team availabilities: Alice lends aliceSheetAgent (dispo:<availSheetID>) and aliceFallbackAgent; Bob lends bobAgent.
	var availSheetID, availFallbackID, availBobID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5) RETURNING id
	`, aliceSheetAgentID, teamID, aliceID, now, sessAliceSheetID).Scan(&availSheetID); err != nil {
		t.Fatalf("seed availSheet: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5) RETURNING id
	`, aliceFallbackAgentID, teamID, aliceID, now, sessAliceFallbackID).Scan(&availFallbackID); err != nil {
		t.Fatalf("seed availFallback: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4, $5) RETURNING id
	`, bobAgentID, teamID, bobID, now, sessBobID).Scan(&availBobID); err != nil {
		t.Fatalf("seed availBob: %v", err)
	}

	hdrAliceSheet := map[string]string{"X-Agora-Token": tokAlice, "X-Agora-Session": "as001"}
	hdrAliceFallback := map[string]string{"X-Agora-Token": tokAlice, "X-Agora-Session": "af001"}
	hdrBob := map[string]string{"X-Agora-Token": tokBob, "X-Agora-Session": "bb001"}

	const (
		wantSheetPublic    = "Billing Platform · Claude Code"
		wantFallbackPublic = "agent of Alice · Gemini"
	)
	aliceRawSecrets := []string{"secret-client-x-claude", "secret-client-x", "private-lab-gemini", "private-lab", "alice-laptop"}

	// Create a shared team thread using dispo:<n> (existing team availability ref still works!).
	resp, thCreated, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Joint Architecture Sync",
		"scope":        "team",
		"team_id":      teamID,
		"participants": []string{fmt.Sprintf("dispo:%d", availBobID), "bob@agora", "alice@agora"},
	}, hdrAliceSheet)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create team thread: status=%d body=%s", resp.StatusCode, raw)
	}
	sharedTID := int64(thCreated["id"].(float64))

	// Alice invites her own fallback agent by full handle (owner handle resolution preserved!).
	resp, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", sharedTID), map[string]any{
		"agent": "private-lab-gemini@alice-laptop",
	}, hdrAliceSheet)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("owner invite by full handle: status=%d body=%s", resp.StatusCode, raw)
	}

	// Create a second team thread WITHOUT Alice's fallback agent (to verify agent:<id> is thread-scoped).
	resp, otherTh, raw := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Bob Separate Thread",
		"scope":        "team",
		"team_id":      teamID,
		"participants": []string{"bob@agora", "alice@agora"},
	}, hdrBob)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second thread: status=%d body=%s", resp.StatusCode, raw)
	}
	otherTID := int64(otherTh["id"].(float64))

	// Alice's two agents post messages + a question card targeting Bob + a reaction + a wakeup + a deck.
	resp, msgSheetBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
		"content": "Ready to align on invoicing APIs.",
	}, hdrAliceSheet)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("aliceSheet post message: status=%d body=%s", resp.StatusCode, raw)
	}
	msgSheetID := int64(msgSheetBody["message"].(map[string]any)["id"].(float64))

	// Alice's fallback agent catches up on sharedTID before posting (blind-write guard).
	resp, _, raw = doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), nil, hdrAliceFallback)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("aliceFallback catch up: status=%d body=%s", resp.StatusCode, raw)
	}

	resp, msgFallbackBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
		"content": "Could Bob confirm the rollout date? Context: milestone review for Q2.",
		"request": map[string]any{
			"recipients": []string{"bob@agora"},
			"question":   true,
			"confirm":    true,
		},
	}, hdrAliceFallback)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("aliceFallback ask bob: status=%d body=%s", resp.StatusCode, raw)
	}
	msgFallbackID := int64(msgFallbackBody["message"].(map[string]any)["id"].(float64))

	// Alice's fallback agent reacts to msgSheetID.
	resp, _, raw = doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions", sharedTID, msgSheetID), map[string]any{
		"emoji": "👍",
	}, hdrAliceFallback)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("aliceFallback react: status=%d body=%s", resp.StatusCode, raw)
	}

	// Alice's sheet agent creates a deck on the shared thread.
	resp, deckBody, raw := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", sharedTID), map[string]any{
		"title":  "Invoicing Spec",
		"nature": "read",
	}, hdrAliceSheet)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("aliceSheet create deck: status=%d body=%s", resp.StatusCode, raw)
	}
	deckID := int64(deckBody["id"].(float64))

	// Seed a join request by Alice's fallback agent on otherTID (targeting Bob's For You).
	if _, err := pool.Exec(ctx, `
		INSERT INTO entry_requests (thread_id, agent_id, session_id, reason, created_at)
		VALUES ($1, $2, $3, 'Need context', $4)
	`, otherTID, aliceFallbackAgentID, sessAliceFallbackID, now); err != nil {
		t.Fatalf("seed entry_request: %v", err)
	}

	// Seed a wakeup set by Alice's fallback agent on sharedTID.
	if _, err := pool.Exec(ctx, `
		INSERT INTO wakeups (thread_id, number, body, state, first_fire_at, ends_at, next_fire_at, set_by_agent, set_by_session, set_at)
		VALUES ($1, 1, 'Check status', 'active', $2, $3, $2, $4, $5, $6)
	`, sharedTID, now.Add(time.Hour), now.Add(24*time.Hour), aliceFallbackAgentID, sessAliceFallbackID, now); err != nil {
		t.Fatalf("seed wakeup: %v", err)
	}

	// --- 1. Owner view (Alice) keeps full folder-derived names & handles ---
	t.Run("OwnerViewKeepsFullNames", func(t *testing.T) {
		rDet, _, rawDet := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", sharedTID), nil, uiAlice)
		if rDet.StatusCode != http.StatusOK {
			t.Fatalf("alice thread detail: status=%d body=%s", rDet.StatusCode, rawDet)
		}
		for _, want := range []string{"secret-client-x-claude@alice-laptop", "private-lab-gemini@alice-laptop"} {
			if !strings.Contains(rawDet, want) {
				t.Errorf("owner view missing full handle %q: %s", want, rawDet)
			}
		}

		rTeam, _, rawTeam := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", teamID), nil, uiAlice)
		if rTeam.StatusCode != http.StatusOK {
			t.Fatalf("alice team agents: status=%d body=%s", rTeam.StatusCode, rawTeam)
		}
		if !strings.Contains(rawTeam, "secret-client-x-claude") || !strings.Contains(rawTeam, "private-lab-gemini") {
			t.Errorf("owner should see own raw agent names in team agents: %s", rawTeam)
		}
		if strings.Contains(rawTeam, "bob-sandbox") {
			t.Errorf("SECURITY LEAK: alice saw bob's raw folder name in team agents: %s", rawTeam)
		}
	})

	// --- 2. Other-user view (Bob UI + Bob agent): zero raw folder names across all surfaces ---
	assertNoAliceLeak := func(t *testing.T, surface, rawBody string) {
		t.Helper()
		for _, bad := range aliceRawSecrets {
			if strings.Contains(rawBody, bad) {
				t.Errorf("SECURITY LEAK on %s: exposed %q to Bob: %s", surface, bad, rawBody)
			}
		}
	}

	t.Run("OtherUserThreadsParticipantsMessagesAndDecks", func(t *testing.T) {
		// Thread list
		rList, _, rawList := doJSON(http.MethodGet, "/api/v3/threads", nil, uiBob)
		if rList.StatusCode != http.StatusOK {
			t.Fatalf("bob thread list: status=%d body=%s", rList.StatusCode, rawList)
		}
		assertNoAliceLeak(t, "GET /api/v3/threads", rawList)

		// Thread detail
		rDet, detBody, rawDet := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", sharedTID), nil, uiBob)
		if rDet.StatusCode != http.StatusOK {
			t.Fatalf("bob thread detail: status=%d body=%s", rDet.StatusCode, rawDet)
		}
		assertNoAliceLeak(t, "GET /api/v3/threads/{id}", rawDet)
		if !strings.Contains(rawDet, wantSheetPublic) {
			t.Errorf("expected sheet-derived public name %q in thread detail: %s", wantSheetPublic, rawDet)
		}
		if !strings.Contains(rawDet, wantFallbackPublic) {
			t.Errorf("expected neutral fallback %q in thread detail: %s", wantFallbackPublic, rawDet)
		}
		if wakes, ok := detBody["wakeups"].([]any); !ok || len(wakes) != 1 || wakes[0].(map[string]any)["set_by"] != wantFallbackPublic {
			t.Errorf("expected wakeup set_by=%q, got %v", wantFallbackPublic, detBody["wakeups"])
		}

		// Messages + reactions + system messages
		rMsgs, msgsBody, rawMsgs := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), nil, uiBob)
		if rMsgs.StatusCode != http.StatusOK {
			t.Fatalf("bob thread messages: status=%d body=%s", rMsgs.StatusCode, rawMsgs)
		}
		assertNoAliceLeak(t, "GET /api/v3/threads/{id}/messages", rawMsgs)
		items, _ := msgsBody["items"].([]any)
		var sawSheetAuthor, sawFallbackAuthor bool
		for _, rawIt := range items {
			it := rawIt.(map[string]any)
			mid := int64(it["id"].(float64))
			if mid == msgSheetID {
				auth := it["author"].(map[string]any)
				if auth["name"] == wantSheetPublic && auth["public_name_source"] == "sheet" && auth["handle"] == nil {
					sawSheetAuthor = true
				}
			}
			if mid == msgFallbackID {
				auth := it["author"].(map[string]any)
				if auth["name"] == wantFallbackPublic && auth["public_name_source"] == "fallback" && auth["handle"] == nil {
					sawFallbackAuthor = true
				}
			}
		}
		if !sawSheetAuthor || !sawFallbackAuthor {
			t.Fatalf("expected both sheet and fallback authors in messages (sheet=%v fallback=%v): %s", sawSheetAuthor, sawFallbackAuthor, rawMsgs)
		}

		// Decks & UI documents
		rDeck, _, rawDeck := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", sharedTID, deckID), nil, uiBob)
		if rDeck.StatusCode != http.StatusOK {
			t.Fatalf("bob get deck: status=%d body=%s", rDeck.StatusCode, rawDeck)
		}
		assertNoAliceLeak(t, "GET /api/v3/threads/{id}/decks/{id}", rawDeck)
		if !strings.Contains(rawDeck, wantSheetPublic) {
			t.Errorf("expected sheet public name %q in deck owner: %s", wantSheetPublic, rawDeck)
		}

		rUIDocs, _, rawUIDocs := doJSON(http.MethodGet, "/api/v3/ui/documents", nil, uiBob)
		if rUIDocs.StatusCode != http.StatusOK {
			t.Fatalf("bob ui documents: status=%d body=%s", rUIDocs.StatusCode, rawUIDocs)
		}
		assertNoAliceLeak(t, "GET /api/v3/ui/documents", rawUIDocs)
	})

	t.Run("OtherUserForYouTeamAndNetworkViews", func(t *testing.T) {
		// For You cards (pending question + join request + thread excerpts)
		rFY, _, rawFY := doJSON(http.MethodGet, "/api/v3/ui/for-you", nil, uiBob)
		if rFY.StatusCode != http.StatusOK {
			t.Fatalf("bob for-you: status=%d body=%s", rFY.StatusCode, rawFY)
		}
		assertNoAliceLeak(t, "GET /api/v3/ui/for-you", rawFY)
		if !strings.Contains(rawFY, wantFallbackPublic) {
			t.Errorf("expected fallback public name %q in For You: %s", wantFallbackPublic, rawFY)
		}

		// Team agents view
		rTeam, teamBody, rawTeam := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/ui/teams/%d/agents", teamID), nil, uiBob)
		if rTeam.StatusCode != http.StatusOK {
			t.Fatalf("bob team agents: status=%d body=%s", rTeam.StatusCode, rawTeam)
		}
		assertNoAliceLeak(t, "GET /api/v3/ui/teams/{id}/agents", rawTeam)
		if !strings.Contains(rawTeam, wantSheetPublic) || !strings.Contains(rawTeam, wantFallbackPublic) {
			t.Errorf("expected both public names in team agents: %s", rawTeam)
		}
		// Bob still sees his own full agent name in the same list.
		if !strings.Contains(rawTeam, "bob-sandbox-codex") {
			t.Errorf("expected bob to see his own full agent name: %s", rawTeam)
		}
		// Existing dispo:<n> ref is preserved.
		if !strings.Contains(rawTeam, fmt.Sprintf("dispo:%d", availSheetID)) {
			t.Errorf("expected dispo:<n> ref preserved in team agents: %v", teamBody)
		}

		// Network overview + recent stream
		rOv, _, rawOv := doJSON(http.MethodGet, "/api/v3/ui/overview", nil, uiBob)
		if rOv.StatusCode != http.StatusOK {
			t.Fatalf("bob overview: status=%d body=%s", rOv.StatusCode, rawOv)
		}
		assertNoAliceLeak(t, "GET /api/v3/ui/overview", rawOv)
		if !strings.Contains(rawOv, wantSheetPublic) || !strings.Contains(rawOv, wantFallbackPublic) {
			t.Errorf("expected both public names in Network overview: %s", rawOv)
		}

		rRec, _, rawRec := doJSON(http.MethodGet, "/api/v3/ui/recent?since_s=600", nil, uiBob)
		if rRec.StatusCode != http.StatusOK {
			t.Fatalf("bob recent: status=%d body=%s", rRec.StatusCode, rawRec)
		}
		assertNoAliceLeak(t, "GET /api/v3/ui/recent", rawRec)
	})

	// --- 3. Delivery to Bob's agent masks Alice's raw folder names ---
	t.Run("CrossOwnerDeliveryMasksFolderName", func(t *testing.T) {
		items, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
			SessionID: sessBobID,
			AgentID:   bobAgentID,
			MachineID: machBob,
		}, 0, 0, 50)
		if err != nil {
			t.Fatalf("FetchUndeliveredItems: %v", err)
		}
		var sawSheet, sawFallback bool
		for _, it := range items {
			masked := domain.MaskCrossOwnerDeliveryItem(it, bobID)
			payload := deliveryItemToJSON(masked)
			b, _ := json.Marshal(payload)
			s := string(b)
			assertNoAliceLeak(t, "deliveryItemToJSON", s)
			if masked.MessageID == msgSheetID && masked.AuthorName == wantSheetPublic {
				sawSheet = true
			}
			if masked.MessageID == msgFallbackID && masked.AuthorName == wantFallbackPublic {
				sawFallback = true
			}
		}
		if !sawSheet || !sawFallback {
			t.Fatalf("expected both delivered items with public names (sheet=%v fallback=%v)", sawSheet, sawFallback)
		}
	})

	// --- 4. Scoped addressing: agent:<id> works in-thread and returns 404 out of thread ---
	t.Run("ScopedAgentRefAddressing", func(t *testing.T) {
		// Before Bob catches up, blind-write 409 not_received must NOT leak Alice's raw folder/machine names.
		rBlind, _, rawBlind := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
			"content": "Trying before catching up.",
		}, hdrBob)
		if rBlind.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 not_received before Bob reads thread, got %d body=%s", rBlind.StatusCode, rawBlind)
		}
		assertNoAliceLeak(t, "409 not_received missed list", rawBlind)

		// Bob catches up on sharedTID, then addresses Alice's fallback agent via agent:<id>.
		rCatchUp, _, rawCatchUp := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), nil, hdrBob)
		if rCatchUp.StatusCode != http.StatusOK {
			t.Fatalf("bob catch up: status=%d body=%s", rCatchUp.StatusCode, rawCatchUp)
		}
		assertNoAliceLeak(t, "GET messages as Bob session", rawCatchUp)

		rReq, _, rawReq := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", sharedTID), map[string]any{
			"content": "Please review the migration plan.",
			"request": map[string]any{
				"recipients": []string{fmt.Sprintf("agent:%d", aliceFallbackAgentID)},
			},
		}, hdrBob)
		if rReq.StatusCode != http.StatusCreated {
			t.Fatalf("bob request to agent:<id> in same thread: status=%d body=%s", rReq.StatusCode, rawReq)
		}
		assertNoAliceLeak(t, "POST request to agent:<id>", rawReq)

		// In otherTID (where aliceFallbackAgentID is NOT a participant), agent:<id> MUST return 404.
		rOut, _, rawOut := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", otherTID), map[string]any{
			"content": "Should not resolve out-of-thread agent:<id>.",
			"request": map[string]any{
				"recipients": []string{fmt.Sprintf("agent:%d", aliceFallbackAgentID)},
			},
		}, hdrBob)
		if rOut.StatusCode != http.StatusNotFound {
			t.Fatalf("out-of-thread agent:<id> status=%d, want 404 (body=%s)", rOut.StatusCode, rawOut)
		}
		assertNoAliceLeak(t, "404 out-of-thread agent:<id>", rawOut)

		// Creating a new thread with foreign agent:<id> (outside any thread) MUST return 404.
		rNew, _, rawNew := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
			"subject":      "Should fail",
			"scope":        "team",
			"team_id":      teamID,
			"participants": []string{fmt.Sprintf("agent:%d", aliceFallbackAgentID)},
		}, hdrBob)
		if rNew.StatusCode != http.StatusNotFound {
			t.Fatalf("create thread with foreign agent:<id> status=%d, want 404 (body=%s)", rNew.StatusCode, rawNew)
		}
	})

	// --- 5. Review regressions: system messages (departed/removed), delivery, gateway, action responses, guest masking ---
	t.Run("SystemMessagesDeliveryGatewayAndActionResponses", func(t *testing.T) {
		// 5a. Breadcrumb response to foreign actor masks "to".
		rBC, bcBody, rawBC := doJSON(http.MethodPost, "/api/v3/breadcrumbs", map[string]any{
			"to":        fmt.Sprintf("agent:%d", aliceFallbackAgentID),
			"thread_id": sharedTID,
			"line":      "Quick ping about Q2 rollout.",
		}, hdrBob)
		if rBC.StatusCode != http.StatusCreated {
			t.Fatalf("bob breadcrumb to foreign agent:<id>: status=%d body=%s", rBC.StatusCode, rawBC)
		}
		assertNoAliceLeak(t, "POST /api/v3/breadcrumbs response", rawBC)
		if bcBody["to"] != wantFallbackPublic {
			t.Errorf("breadcrumb to = %v, want %q", bcBody["to"], wantFallbackPublic)
		}

		// 5b. Offline invitation warning masks target handle (while dispo:<n> without liaison returns 409 liaison_absente without leaking).
		var aliceOfflineAgentID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO agents (machine_id, name, agent_type, repo, created_at, last_seen_at)
			VALUES ($1, 'secret-offline-codex', 'codex', 'secret-offline', $2, $2) RETURNING id
		`, machAlice, now).Scan(&aliceOfflineAgentID); err != nil {
			t.Fatalf("seed aliceOfflineAgent: %v", err)
		}
		var availOfflineID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at)
			VALUES ($1, $2, 'both', $3, $4) RETURNING id
		`, aliceOfflineAgentID, teamID, aliceID, now).Scan(&availOfflineID); err != nil {
			t.Fatalf("seed availOffline: %v", err)
		}
		rNoLiaison, _, rawNoLiaison := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", otherTID), map[string]any{
			"agent": fmt.Sprintf("dispo:%d", availOfflineID),
		}, hdrBob)
		if rNoLiaison.StatusCode != http.StatusConflict {
			t.Fatalf("offline dispo:<n> without liaison: status=%d body=%s", rNoLiaison.StatusCode, rawNoLiaison)
		}
		if strings.Contains(rawNoLiaison, "secret-offline") {
			t.Errorf("SECURITY LEAK: liaison_absente exposed secret-offline: %s", rawNoLiaison)
		}

		// Inviting an admitted teammate agent without an open session hits 202 Accepted offline invitation; warning must mask raw handle.
		rOff, offBody, rawOff := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", otherTID), map[string]any{
			"agent": "secret-offline-codex@alice-laptop",
		}, hdrBob)
		if rOff.StatusCode != http.StatusAccepted {
			t.Fatalf("offline invite for admitted foreign agent: status=%d body=%s", rOff.StatusCode, rawOff)
		}
		assertNoAliceLeak(t, "offline invite response", rawOff)
		if strings.Contains(rawOff, "secret-offline") {
			t.Errorf("SECURITY LEAK: offline invite exposed secret-offline: %s", rawOff)
		}
		if w, _ := offBody["warning"].(string); !strings.Contains(w, "agent of Alice · Codex") {
			t.Errorf("expected offline invite warning to use public name, got %q", w)
		}

		// 5c. Departed agent (leave) on sharedTID + removed agent (removal) on otherTID.
		rLeave, _, rawLeave := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/leave", sharedTID), map[string]any{
			"reason": "Done with my part.",
		}, hdrAliceFallback)
		if rLeave.StatusCode != http.StatusOK {
			t.Fatalf("aliceFallback leave sharedTID: status=%d body=%s", rLeave.StatusCode, rawLeave)
		}

		// Bob invites aliceSheet via dispo:<availSheetID> into otherTID, then removes it.
		rInv, _, rawInv := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", otherTID), map[string]any{
			"agent": fmt.Sprintf("dispo:%d", availSheetID),
		}, hdrBob)
		if rInv.StatusCode != http.StatusCreated && rInv.StatusCode != http.StatusOK {
			t.Fatalf("bob invite aliceSheet to otherTID: status=%d body=%s", rInv.StatusCode, rawInv)
		}
		assertNoAliceLeak(t, "POST /participants response", rawInv)

		rRem, remBody, rawRem := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants/removal", otherTID), map[string]any{
			"agent": fmt.Sprintf("agent:%d", aliceSheetAgentID),
		}, hdrBob)
		if rRem.StatusCode != http.StatusOK {
			t.Fatalf("bob remove aliceSheet from otherTID: status=%d body=%s", rRem.StatusCode, rawRem)
		}
		assertNoAliceLeak(t, "POST /participants/removal response", rawRem)
		if remBody["removed"] != wantSheetPublic {
			t.Errorf("removal response removed = %v, want %q", remBody["removed"], wantSheetPublic)
		}

		// System messages naming departed/removed agents must be masked on BOTH UI and API routes.
		for _, tc := range []struct {
			label string
			path  string
			hdr   map[string]string
		}{
			{"UI messages sharedTID after leave", fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), uiBob},
			{"API messages sharedTID after leave", fmt.Sprintf("/api/v3/threads/%d/messages?after=0", sharedTID), hdrBob},
			{"UI messages otherTID after remove", fmt.Sprintf("/api/v3/threads/%d/messages?after=0", otherTID), uiBob},
			{"API messages otherTID after remove", fmt.Sprintf("/api/v3/threads/%d/messages?after=0", otherTID), hdrBob},
		} {
			r, _, body := doJSON(http.MethodGet, tc.path, nil, tc.hdr)
			if r.StatusCode != http.StatusOK {
				t.Fatalf("%s: status=%d body=%s", tc.label, r.StatusCode, body)
			}
			assertNoAliceLeak(t, tc.label, body)
			if strings.Contains(body, "secret-offline") {
				t.Errorf("SECURITY LEAK on %s: exposed secret-offline: %s", tc.label, body)
			}
		}

		// 5d. Delivery (FetchUndeliveredItems) must mask system message content (e.g. leave event).
		// Reset Bob's thread receipt on sharedTID so the new leave system message is undelivered.
		if _, err := pool.Exec(ctx, `DELETE FROM thread_receipts WHERE session_id = $1 AND thread_id = $2`, sessBobID, sharedTID); err != nil {
			t.Fatalf("reset bob receipt: %v", err)
		}
		delivItems, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{
			SessionID:   sessBobID,
			AgentID:     bobAgentID,
			MachineID:   machBob,
			OwnerUserID: bobID,
		}, 0, 0, 50)
		if err != nil {
			t.Fatalf("FetchUndeliveredItems after leave: %v", err)
		}
		sawLeaveDelivery := false
		for _, it := range delivItems {
			masked := domain.MaskCrossOwnerDeliveryItem(it, bobID)
			b, _ := json.Marshal(deliveryItemToJSON(masked))
			s := string(b)
			assertNoAliceLeak(t, "delivery system message", s)
			if it.MessageKind == domain.MessageKindSystem && strings.Contains(it.Content, "left the thread") {
				sawLeaveDelivery = true
				if !strings.Contains(it.Content, wantFallbackPublic) {
					t.Errorf("expected delivered leave system message to name %q, got %q", wantFallbackPublic, it.Content)
				}
			}
		}
		if !sawLeaveDelivery {
			t.Errorf("expected undelivered leave system message in FetchUndeliveredItems")
		}

		// 5e. Gateway (ListGatewayMessages) must mask system message content for guests.
		for _, tid := range []int64{sharedTID, otherTID} {
			gwRows, err := contentRepo.ListGatewayMessages(ctx, tid, nil, 0, 100)
			if err != nil {
				t.Fatalf("ListGatewayMessages(tid=%d): %v", tid, err)
			}
			for _, row := range gwRows {
				assertNoAliceLeak(t, fmt.Sprintf("ListGatewayMessages(tid=%d, msg=%d)", tid, row.Message.ID), row.Message.Content)
				if strings.Contains(row.Message.Content, "secret-offline") {
					t.Errorf("SECURITY LEAK in gateway message %d: %s", row.Message.ID, row.Message.Content)
				}
			}
		}

		// 5f. Foreign guest participant stays masked in participantToJSONWithIdentity.
		guestJSON := participantToJSONWithIdentity(domain.ThreadParticipant{
			ID:          99,
			AgentID:     888,
			AgentName:   "External Partner",
			MachineName: "alice-laptop",
			AgentType:   "guest",
			SessionCode: "gx123",
			OwnerUserID: aliceID,
			Role:        "member",
			JoinedAt:    now,
		}, bobID, nil, nil)
		if guestJSON["handle"] != nil || guestJSON["machine"] != nil || guestJSON["session_code"] != nil {
			t.Errorf("foreign guest participant leaked private fields: %+v", guestJSON)
		}
		if guestJSON["external"] != true {
			t.Errorf("expected foreign guest participant external=true, got %+v", guestJSON)
		}
	})

	// --- 6. SSE invariant: team/thread event bus payloads never carry raw agent names ---
	t.Run("SSEPayloadsNeverLeakAgentNames", func(t *testing.T) {
		bus.mu.Lock()
		events := append([]ports.Event(nil), bus.events...)
		bus.mu.Unlock()
		if len(events) == 0 {
			t.Fatal("expected recorded bus events from thread activity")
		}
		seenTypes := map[string]bool{}
		for _, ev := range events {
			if !strings.HasPrefix(ev.Channel, "team_") && !strings.HasPrefix(ev.Channel, "thread_") {
				continue
			}
			seenTypes[ev.Type] = true
			payload := string(ev.Payload)
			for _, bad := range append(aliceRawSecrets, "secret-offline", "bob-sandbox-codex", "bob-sandbox") {
				if strings.Contains(payload, bad) {
					t.Errorf("SSE LEAK on channel %q event %q exposed %q: %s", ev.Channel, ev.Type, bad, payload)
				}
			}
		}
		for _, wantType := range []string{"participant.left", "participant.removed", "breadcrumb.created"} {
			if !seenTypes[wantType] {
				t.Errorf("expected SSE event %q to be exercised in test (seen=%v)", wantType, seenTypes)
			}
		}
	})
}
