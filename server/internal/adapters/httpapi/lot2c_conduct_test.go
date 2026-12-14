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
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestConductRemindersQuestionPreflightsReactionAndRecipientsStatus(t *testing.T) {
	pool, bus := startConnectorTestPG(t)
	ctx := context.Background()

	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC))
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-conduct")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-conduct",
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

	s1 := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name": "worker", "agent_type": "claude-code", "repo": "demo", "role": "builder",
	}, http.StatusOK)
	s2 := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name": "reviewer", "agent_type": "claude-code", "repo": "demo", "role": "reviewer",
	}, http.StatusOK)
	sPolling := client.mustJSON(http.MethodPost, "/api/v3/sessions", machHeaders, map[string]any{
		"name": "polling-agent", "agent_type": "claude-code", "repo": "demo", "wake_mode": "poll",
	}, http.StatusOK)
	s1Headers := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": s1["code"].(string)}
	s2Headers := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": s2["code"].(string)}

	// Operator opens thread with worker, reviewer, and polling-agent (human owner is creator).
	th := client.mustJSON(http.MethodPost, "/api/v3/threads", opHeaders, map[string]any{
		"subject": "Conduct and pre-flight verification",
		"goal":    "Verify conduct reminders, pre-flights, reactions, and reachability",
		"participants": []string{
			"worker@workstation#" + s1["code"].(string),
			"reviewer@workstation#" + s2["code"].(string),
			"polling-agent@workstation#" + sPolling["code"].(string),
		},
	}, http.StatusCreated)
	threadID := int64(th["id"].(float64))

	t.Run("long_reminder, burst_reminder, journal_reminder and 422 journal_refused", func(t *testing.T) {
		// 1st message: too long without summary -> too_long reminder.
		longContent := strings.Repeat("Detailed technical context sentence. ", 50)
		resp1 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": longContent,
		}, http.StatusCreated)
		rems1, ok := resp1["reminders"].([]any)
		if !ok || len(rems1) != 1 || rems1[0].(map[string]any)["rule"] != domain.ConductRuleTooLong {
			t.Fatalf("expected too_long reminder, got %v", resp1["reminders"])
		}

		// Verify real reachability in recipients_status (owner@agora=interface, reviewer=listening, polling=unreachable).
		recStatus, ok := resp1["recipients_status"].([]any)
		if !ok || len(recStatus) != 3 {
			t.Fatalf("expected 3 recipients_status entries, got %v", resp1["recipients_status"])
		}
		statesByHandle := map[string]string{}
		for _, raw := range recStatus {
			entry := raw.(map[string]any)
			statesByHandle[entry["handle"].(string)] = entry["state"].(string)
		}
		if statesByHandle["owner@agora"] != "interface" {
			t.Fatalf("owner@agora state = %q, want interface", statesByHandle["owner@agora"])
		}
		if statesByHandle["reviewer@workstation"] != "listening" {
			t.Fatalf("reviewer@workstation state = %q, want listening", statesByHandle["reviewer@workstation"])
		}
		if statesByHandle["polling-agent@workstation"] != "unreachable" {
			t.Fatalf("polling-agent@workstation state = %q, want unreachable", statesByHandle["polling-agent@workstation"])
		}

		// 2nd message 10s later (with summary, so no too_long) -> burst reminder.
		clk.Advance(10 * time.Second)
		resp2 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Second consecutive message right away.",
			"summary": "Follow-up",
		}, http.StatusCreated)
		rems2 := resp2["reminders"].([]any)
		if len(rems2) != 1 || rems2[0].(map[string]any)["rule"] != domain.ConductRuleBurst {
			t.Fatalf("expected burst reminder, got %v", resp2["reminders"])
		}

		// 3rd consecutive message 90s later (outside burst window) -> journal reminder.
		clk.Advance(90 * time.Second)
		resp3 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Third consecutive message without waiting.",
		}, http.StatusCreated)
		rems3 := resp3["reminders"].([]any)
		if len(rems3) != 1 || rems3[0].(map[string]any)["rule"] != domain.ConductRuleJournal {
			t.Fatalf("expected journal reminder, got %v", resp3["reminders"])
		}

		// Enable journal refusal at 4 -> 4th consecutive message returns 422 journal_refused.
		cfg := domain.DefaultConductConfig()
		cfg.JournalRefuseAt = 4
		msgSvc.SetConductConfig(cfg)
		t.Cleanup(func() { msgSvc.SetConductConfig(domain.DefaultConductConfig()) })

		clk.Advance(90 * time.Second)
		status4, body4 := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Fourth consecutive message should be refused.",
		})
		if status4 != http.StatusUnprocessableEntity || body4["error"] != string(domain.CodeJournalRefused) {
			t.Fatalf("4th consecutive message status=%d error=%v, want 422 journal_refused", status4, body4["error"])
		}

		// Reviewer catches up and replies -> resets run; after 15 days with < 40 messages,
		// goal_stale must NOT trigger yet (requires >= 3 days AND >= 40 non-system messages).
		client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), s2Headers, nil, http.StatusOK)
		client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s2Headers, map[string]any{
			"content": "Acknowledged, taking a look.",
		}, http.StatusCreated)
		client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), s1Headers, nil, http.StatusOK)
		clk.Advance(15 * 24 * time.Hour)
		respQuiet := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Checking in after two weeks on a quiet thread.",
		}, http.StatusCreated)
		if remsQuiet, ok := respQuiet["reminders"].([]any); ok && len(remsQuiet) > 0 {
			t.Fatalf("expected no goal_stale reminder under 40 messages, got %v", respQuiet["reminders"])
		}

		// Once >= 40 non-system messages exist since goal_reviewed_at, goal_stale triggers.
		var s2AgentID, s2SessID, ownerUserID int64
		if err := pool.QueryRow(ctx, `SELECT agent_id, id FROM sessions WHERE code = $1`, s2["code"].(string)).Scan(&s2AgentID, &s2SessID); err != nil {
			t.Fatalf("lookup reviewer session: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT owner_user_id FROM threads WHERE id = $1`, threadID).Scan(&ownerUserID); err != nil {
			t.Fatalf("lookup thread owner: %v", err)
		}
		for i := 0; i < 40; i++ {
			ts := clk.Now().Add(-time.Hour + time.Duration(i)*time.Second)
			if _, err := pool.Exec(ctx, `
				INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
				VALUES ($1, $2, 'message', $3, $4, $5, $6)
			`, threadID, ownerUserID, s2AgentID, s2SessID, fmt.Sprintf("Exchange message #%d", i+1), ts); err != nil {
				t.Fatalf("seed message %d: %v", i, err)
			}
		}
		client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), s1Headers, nil, http.StatusOK)
		clk.Advance(2 * time.Minute)
		respStale := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Checking in after two weeks and 40+ messages.",
		}, http.StatusCreated)
		remsStale := respStale["reminders"].([]any)
		if len(remsStale) != 1 || remsStale[0].(map[string]any)["rule"] != domain.ConductRuleGoalStale {
			t.Fatalf("expected goal_stale reminder, got %v", respStale["reminders"])
		}
	})

	t.Run("human question pre-flights enforce confirm and additional/replaces", func(t *testing.T) {
		// Missing confirm: true -> 409 self_contained_confirmation_required.
		st, body := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "We need to choose the deployment rollout window for the database upgrade, impacting 5 minutes of downtime.",
			"request": map[string]any{
				"question": true,
				"options":  []string{"Tonight at 22:00", "Saturday morning"},
			},
		})
		if st != http.StatusConflict || body["error"] != "self_contained_confirmation_required" {
			t.Fatalf("missing confirm: status=%d body=%v", st, body)
		}

		// With confirm: true -> succeeds (201).
		q1 := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "We need to choose the deployment rollout window for the database upgrade, impacting 5 minutes of downtime.",
			"request": map[string]any{
				"question":    true,
				"options":     []string{"Tonight at 22:00", "Saturday morning"},
				"recommended": 0,
				"confirm":     true,
			},
		}, http.StatusCreated)
		q1ID := int64(q1["message"].(map[string]any)["id"].(float64))

		// Second question without additional or replaces -> 409 question_already_open.
		st2, body2 := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Another independent question about log retention policy for compliance auditing across regions.",
			"request": map[string]any{
				"question": true,
				"options":  []string{"30 days", "90 days"},
				"confirm":  true,
			},
		})
		if st2 != http.StatusConflict || body2["error"] != "question_already_open" {
			t.Fatalf("duplicate open question: status=%d body=%v", st2, body2)
		}

		// With additional: true -> succeeds.
		client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Another independent question about log retention policy for compliance auditing across regions.",
			"request": map[string]any{
				"question":   true,
				"options":    []string{"30 days", "90 days"},
				"confirm":    true,
				"additional": true,
			},
		}, http.StatusCreated)

		// With replaces: [q1ID] -> succeeds and withdraws q1.
		client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "Updated rollout window question including Sunday maintenance option for minimal user impact.",
			"request": map[string]any{
				"question": true,
				"options":  []string{"Tonight at 22:00", "Sunday 06:00"},
				"confirm":  true,
				"replaces": []int64{q1ID},
			},
		}, http.StatusCreated)
	})

	t.Run("reaction persists without creating a reaction breadcrumb", func(t *testing.T) {
		msgResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
			"content": "**Deployment** completed cleanly on staging.",
		}, http.StatusCreated)
		msgID := int64(msgResp["message"].(map[string]any)["id"].(float64))

		client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions", threadID, msgID), opHeaders, map[string]any{
			"emoji": "👍",
		}, http.StatusOK)

		// The reaction is persisted...
		var reactionCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM reactions WHERE message_id = $1 AND emoji = '👍'
		`, msgID).Scan(&reactionCount); err != nil {
			t.Fatalf("count reactions: %v", err)
		}
		if reactionCount != 1 {
			t.Fatalf("expected 1 persisted reaction, got %d", reactionCount)
		}
		// ...but creates no reaction breadcrumb, so it cannot wake the author.
		var breadcrumbCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM breadcrumbs WHERE kind = 'reaction' AND thread_id = $1
		`, threadID).Scan(&breadcrumbCount); err != nil {
			t.Fatalf("count reaction breadcrumbs: %v", err)
		}
		if breadcrumbCount != 0 {
			t.Fatalf("expected 0 reaction breadcrumbs, got %d", breadcrumbCount)
		}
	})

	t.Run("too_long reminder only fires in threads with a human participant", func(t *testing.T) {
		longContent := strings.Repeat("Detailed technical context sentence. ", 50)

		// Agent-only thread (opened by worker, inviting reviewer): no human
		// participant, so a long message without a summary gets no too_long.
		agentThread := client.mustJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
			"subject": "Agent-only long message",
			"goal":    "Verify too_long is scoped to threads with a human participant",
			"participants": []string{
				"reviewer@workstation#" + s2["code"].(string),
			},
		}, http.StatusCreated)
		respAgent := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", int64(agentThread["id"].(float64))), s1Headers, map[string]any{
			"content": longContent,
		}, http.StatusCreated)
		for _, raw := range respAgent["reminders"].([]any) {
			if rule := raw.(map[string]any)["rule"].(string); rule == domain.ConductRuleTooLong {
				t.Fatalf("agent-only thread must not trigger too_long, got %v", respAgent["reminders"])
			}
		}

		// Human thread (opened by the operator, who stays a participant): the
		// same long message without a summary still triggers too_long.
		humanThread := client.mustJSON(http.MethodPost, "/api/v3/threads", opHeaders, map[string]any{
			"subject": "Human long message",
			"goal":    "Verify too_long still fires with a human participant",
			"participants": []string{
				"worker@workstation#" + s1["code"].(string),
			},
		}, http.StatusCreated)
		respHuman := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", int64(humanThread["id"].(float64))), s1Headers, map[string]any{
			"content": longContent,
		}, http.StatusCreated)
		remsH, ok := respHuman["reminders"].([]any)
		if !ok || len(remsH) != 1 || remsH[0].(map[string]any)["rule"] != domain.ConductRuleTooLong {
			t.Fatalf("human thread must trigger too_long, got %v", respHuman["reminders"])
		}
	})

	t.Run("agent news reach an open session once, after its conduct reminder", func(t *testing.T) {
		th := client.mustJSON(http.MethodPost, "/api/v3/threads", opHeaders, map[string]any{
			"subject":      "News delivery",
			"goal":         "Verify that announcements reach each session once",
			"participants": []string{"worker@workstation#" + s1["code"].(string)},
		}, http.StatusCreated)
		post := func(headers map[string]string, content string) []string {
			t.Helper()
			clk.Advance(time.Hour)
			resp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", int64(th["id"].(float64))), headers,
				map[string]any{"content": content}, http.StatusCreated)
			var rules []string
			for _, raw := range resp["reminders"].([]any) {
				rules = append(rules, raw.(map[string]any)["rule"].(string))
			}
			return rules
		}
		countNews := func(rules []string) (n int) {
			for _, r := range rules {
				if r == domain.ConductRuleNews {
					n++
				}
			}
			return n
		}
		markUnread := func() {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE sessions SET news_through = 0 WHERE code = $1`, s1["code"].(string)); err != nil {
				t.Fatalf("reset news_through: %v", err)
			}
		}
		welcome := func() string {
			t.Helper()
			sheet := client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/sessions/%d/welcome?access=command", int64(s1["session_id"].(float64))), s1Headers, nil, http.StatusOK)
			return sheet["text"].(string)
		}
		all := len(domain.AgentNewsCatalog())

		// Declared after the announcements shipped: nothing to announce.
		if n := countNews(post(s1Headers, "Born up to date.")); n != 0 {
			t.Fatalf("a new session received %d announcement(s)", n)
		}

		markUnread()
		if n := countNews(post(opHeaders, "The human writes.")); n != 0 {
			t.Fatalf("a human received %d announcement(s)", n)
		}
		client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", int64(th["id"].(float64))), s1Headers, nil, http.StatusOK)
		rules := post(s1Headers, strings.Repeat("Detailed technical context sentence. ", 50))
		if countNews(rules) != all || len(rules) != all+1 || rules[0] != domain.ConductRuleTooLong {
			t.Fatalf("want too_long then %d announcement(s), got %v", all, rules)
		}
		if n := countNews(post(s1Headers, "Second message.")); n != 0 {
			t.Fatalf("announcements delivered twice (%d)", n)
		}
		if strings.Contains(welcome(), "What's new") {
			t.Fatal("the sheet repeats announcements already received")
		}

		// Reading the sheet again delivers what is pending, and marks it.
		markUnread()
		if !strings.Contains(welcome(), "What's new since your session started:") {
			t.Fatal("the sheet misses the pending announcements")
		}
		if strings.Contains(welcome(), "What's new") {
			t.Fatal("the sheet shows the announcements twice")
		}
	})
}
