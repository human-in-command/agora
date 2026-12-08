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
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type spyEventBus struct {
	inner ports.EventBus
	mu    sync.Mutex
	evs   []ports.Event
}

func (s *spyEventBus) Publish(ctx context.Context, channel string, event ports.Event) error {
	s.mu.Lock()
	event.Channel = channel
	s.evs = append(s.evs, event)
	s.mu.Unlock()
	if s.inner != nil {
		return s.inner.Publish(ctx, channel, event)
	}
	return nil
}

func (s *spyEventBus) Subscribe(ctx context.Context, channels ...string) (ports.Subscription, error) {
	return s.inner.Subscribe(ctx, channels...)
}

func (s *spyEventBus) reset() {
	s.mu.Lock()
	s.evs = nil
	s.mu.Unlock()
}

func (s *spyEventBus) hasMessageCreated(threadID, messageID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range s.evs {
		if ev.Type != "message.created" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ev.Payload, &payload) != nil {
			continue
		}
		tid, _ := payload["thread_id"].(float64)
		mid, _ := payload["message_id"].(float64)
		if int64(tid) == threadID && int64(mid) == messageID {
			return true
		}
	}
	return false
}

func TestThreadGoalStalenessAndConfirmAcrossAllSurfaces(t *testing.T) {
	pool, innerBus := startConnectorTestPG(t)
	ctx := context.Background()

	bus := &spyEventBus{inner: innerBus}
	clk := ports.NewFakeClock(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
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
	sessSvc := app.NewSessionService(tx, sessRepo, eph, clk, "test-goal")
	msgSvc := app.NewMessagingService(tx, msgRepo, authRepo, bus, clk)
	orchSvc := app.NewOrchestrationService(tx, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(eph)

	handler := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-goal",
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
	s1Headers := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": s1["code"].(string)}
	s2Headers := map[string]string{"X-Agora-Token": tok["token"].(string), "X-Agora-Session": s2["code"].(string)}
	s1ID := int64(s1["session_id"].(float64))
	s2ID := int64(s2["session_id"].(float64))

	var s1AgentID, s1MachineID, s2AgentID int64
	if err := pool.QueryRow(ctx, `
		SELECT s.agent_id, a.machine_id
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		WHERE s.id = $1
	`, s1ID).Scan(&s1AgentID, &s1MachineID); err != nil {
		t.Fatalf("lookup s1 agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM sessions WHERE id = $1`, s2ID).Scan(&s2AgentID); err != nil {
		t.Fatalf("lookup s2 agent: %v", err)
	}
	s1Actor := domain.Actor{
		Kind:        domain.ActorSession,
		SessionID:   s1ID,
		SessionCode: s1["code"].(string),
		AgentID:     s1AgentID,
		AgentName:   "worker",
		MachineID:   s1MachineID,
		MachineName: "workstation",
	}

	// 1. Open thread with a goal: CreateThread must set goal_reviewed_at immediately.
	th := client.mustJSON(http.MethodPost, "/api/v3/threads", s1Headers, map[string]any{
		"subject": "Unified goal freshness",
		"goal":    "Keep one canonical goal staleness rule across every surface",
		"participants": []string{
			"reviewer@workstation#" + s2["code"].(string),
		},
	}, http.StatusCreated)
	threadID := int64(th["id"].(float64))
	if th["goal_stale"] != false {
		t.Fatalf("newly opened thread should not be stale, got %v", th["goal_stale"])
	}
	if th["goal_reviewed_at"] == nil || th["goal_reviewed_at"] == "" {
		t.Fatalf("CreateThread did not record goal_reviewed_at: %v", th)
	}
	if th["goal_date"] != "01/12" {
		t.Fatalf("CreateThread goal_date = %v, want 01/12", th["goal_date"])
	}

	// Helper to assert all 4 read surfaces agree on staleness, goal_date, and count.
	assertReadSurfaces := func(label string, wantStale bool, wantDate string, minMsgs int) {
		t.Helper()
		// Surface A: GET /api/v3/threads/{id}
		detail := client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadID), s1Headers, nil, http.StatusOK)
		if detail["goal_stale"] != wantStale {
			t.Fatalf("%s: GET /threads/{id} goal_stale = %v, want %v", label, detail["goal_stale"], wantStale)
		}
		if detail["goal_date"] != wantDate {
			t.Fatalf("%s: GET /threads/{id} goal_date = %v, want %q", label, detail["goal_date"], wantDate)
		}
		gotMsgs := int(detail["goal_messages_since"].(float64))
		if minMsgs == 0 && gotMsgs != 0 {
			t.Fatalf("%s: GET /threads/{id} goal_messages_since = %d, want 0", label, gotMsgs)
		}
		if minMsgs > 0 && gotMsgs < minMsgs {
			t.Fatalf("%s: GET /threads/{id} goal_messages_since = %d, want >= %d", label, gotMsgs, minMsgs)
		}

		// Surface B: GET /api/v3/threads
		listResp := client.mustJSON(http.MethodGet, "/api/v3/threads", s1Headers, nil, http.StatusOK)
		items := listResp["items"].([]any)
		var found map[string]any
		for _, raw := range items {
			m := raw.(map[string]any)
			if int64(m["id"].(float64)) == threadID {
				found = m
				break
			}
		}
		if found == nil {
			t.Fatalf("%s: thread %d missing from GET /threads", label, threadID)
		}
		if found["goal_stale"] != wantStale || found["goal_date"] != wantDate {
			t.Fatalf("%s: GET /threads goal_stale=%v goal_date=%v, want stale=%v date=%q",
				label, found["goal_stale"], found["goal_date"], wantStale, wantDate)
		}

		// Surface C: Welcome sheet
		sheet, err := sessSvc.GetWelcome(ctx, s1Actor, s1ID)
		if err != nil {
			t.Fatalf("%s: GetWelcome: %v", label, err)
		}
		var wFound *domain.WelcomeFreshThread
		for i := range sheet.Data.Threads.Items {
			if sheet.Data.Threads.Items[i].ID == threadID {
				wFound = &sheet.Data.Threads.Items[i]
				break
			}
		}
		if wFound == nil {
			t.Fatalf("%s: thread %d missing from welcome sheet", label, threadID)
		}
		if wFound.GoalStale != wantStale {
			t.Fatalf("%s: welcome sheet GoalStale = %v, want %v", label, wFound.GoalStale, wantStale)
		}
		if wFound.GoalDate == nil || *wFound.GoalDate != wantDate {
			t.Fatalf("%s: welcome sheet GoalDate = %v, want %q", label, wFound.GoalDate, wantDate)
		}

		// Surface D: Handoff inventory
		inv, err := orchRepo.BuildSessionThreadInventory(ctx, s1ID, s1AgentID, clk.Now().UTC())
		if err != nil {
			t.Fatalf("%s: BuildSessionThreadInventory: %v", label, err)
		}
		var hFound *domain.HandoffThreadInventory
		for i := range inv {
			if inv[i].ID == threadID {
				hFound = &inv[i]
				break
			}
		}
		if hFound == nil {
			t.Fatalf("%s: thread %d missing from handoff inventory", label, threadID)
		}
		if hFound.GoalStale != wantStale || hFound.GoalDate != wantDate {
			t.Fatalf("%s: handoff inventory GoalStale=%v GoalDate=%q, want stale=%v date=%q",
				label, hFound.GoalStale, hFound.GoalDate, wantStale, wantDate)
		}
	}

	var threadOwnerUserID int64
	if err := pool.QueryRow(ctx, `SELECT owner_user_id FROM threads WHERE id = $1`, threadID).Scan(&threadOwnerUserID); err != nil {
		t.Fatalf("lookup thread owner: %v", err)
	}

	seedMessages := func(n int) {
		t.Helper()
		var lastTS time.Time
		base := clk.Now().Add(-10 * time.Minute)
		for i := 0; i < n; i++ {
			ts := base.Add(time.Duration(i+1) * time.Second)
			lastTS = ts
			if _, err := pool.Exec(ctx, `
				INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
				VALUES ($1, $2, 'message', $3, $4, $5, $6)
			`, threadID, threadOwnerUserID, s2AgentID, s2ID, fmt.Sprintf("Work turn %d", i+1), ts); err != nil {
				t.Fatalf("seed message %d: %v", i, err)
			}
		}
		if !lastTS.IsZero() {
			if _, err := pool.Exec(ctx, `UPDATE threads SET last_activity_at = $1 WHERE id = $2`, lastTS, threadID); err != nil {
				t.Fatalf("update thread last_activity_at: %v", err)
			}
		}
		client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), s1Headers, nil, http.StatusOK)
	}

	// 2. Age >= 3 days with < 40 messages: ALL 5 surfaces must stay fresh.
	clk.Advance(4 * 24 * time.Hour)
	seedMessages(10)
	assertReadSurfaces("4 days, 10 msgs", false, "01/12", 10)
	writeQuiet := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
		"content": "Quiet check-in under 40 messages.",
	}, http.StatusCreated)
	if rems, _ := writeQuiet["reminders"].([]any); len(rems) != 0 {
		t.Fatalf("expected no goal_stale reminder under 40 messages, got %v", rems)
	}

	// 3. Push over 40 messages since review + >= 3 days: ALL 5 surfaces turn stale.
	seedMessages(35)
	clk.Advance(2 * time.Minute)
	assertReadSurfaces("4 days, 46 msgs", true, "01/12", 40)

	writeStale := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
		"content": "Posting while goal is stale.",
	}, http.StatusCreated)
	remsStale, _ := writeStale["reminders"].([]any)
	if len(remsStale) != 1 || remsStale[0].(map[string]any)["rule"] != domain.ConductRuleGoalStale {
		t.Fatalf("expected goal_stale reminder, got %v", writeStale["reminders"])
	}
	remLine := remsStale[0].(map[string]any)["line"].(string)
	if !strings.Contains(remLine, fmt.Sprintf("agora goal %d --confirm", threadID)) ||
		strings.Contains(strings.ToLower(remLine), "leave it as is") {
		t.Fatalf("unexpected goal_stale reminder line: %q", remLine)
	}

	// 4. Confirm via POST /api/v3/threads/{id}/goal/confirm:
	//    resets all 5 surfaces, records author, emits silent system line, publishes SSE,
	//    and does NOT bump last_activity_at.
	bus.reset()
	client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0", threadID), s2Headers, nil, http.StatusOK)
	var activityBeforeConfirm time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadID).Scan(&activityBeforeConfirm); err != nil {
		t.Fatalf("read last_activity_at before confirm: %v", err)
	}
	clk.Advance(18 * time.Hour) // 06/12 04:02 UTC (still within 24h of activity, new calendar day)
	confirmResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal/confirm", threadID), s1Headers, nil, http.StatusOK)
	if confirmResp["confirmed"] != true || confirmResp["goal_stale"] != false || confirmResp["goal_date"] != "06/12" {
		t.Fatalf("unexpected confirm response: %v", confirmResp)
	}
	var activityAfterConfirm time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadID).Scan(&activityAfterConfirm); err != nil {
		t.Fatalf("read last_activity_at after confirm: %v", err)
	}
	if !activityAfterConfirm.UTC().Equal(activityBeforeConfirm.UTC()) {
		t.Fatalf("silent confirm bumped last_activity_at from %v to %v", activityBeforeConfirm, activityAfterConfirm)
	}
	confirmMsgID := int64(confirmResp["system_message_id"].(float64))
	if !bus.hasMessageCreated(threadID, confirmMsgID) {
		t.Fatalf("expected SSE message.created for confirm msg %d", confirmMsgID)
	}
	// Reload safety + no spurious "new" badge: last_message_id includes confirmMsgID
	// (so page reloads fetch the trace line), while last_visible_message_id stays
	// strictly before confirmMsgID and last_message_silent is true.
	detailAfterConfirm := client.mustJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadID), s1Headers, nil, http.StatusOK)
	if gotLast := int64(detailAfterConfirm["last_message_id"].(float64)); gotLast != confirmMsgID {
		t.Fatalf("after confirm GET /threads/{id} last_message_id = %d, want %d", gotLast, confirmMsgID)
	}
	listAfterConfirm := client.mustJSON(http.MethodGet, "/api/v3/threads", s1Headers, nil, http.StatusOK)
	for _, raw := range listAfterConfirm["items"].([]any) {
		m := raw.(map[string]any)
		if int64(m["id"].(float64)) == threadID {
			if gotLast := int64(m["last_message_id"].(float64)); gotLast != confirmMsgID {
				t.Fatalf("after confirm GET /threads last_message_id = %d, want %d", gotLast, confirmMsgID)
			}
			if gotVis := int64(m["last_visible_message_id"].(float64)); gotVis >= confirmMsgID {
				t.Fatalf("after confirm GET /threads last_visible_message_id = %d, want < %d", gotVis, confirmMsgID)
			}
			if m["last_message_silent"] != true {
				t.Fatalf("after confirm GET /threads last_message_silent = %v, want true", m["last_message_silent"])
			}
			break
		}
	}
	var causedByAgent, causedBySession *int64
	if err := pool.QueryRow(ctx, `SELECT caused_by_agent, caused_by_session FROM messages WHERE id = $1`, confirmMsgID).Scan(&causedByAgent, &causedBySession); err != nil {
		t.Fatalf("query confirm system message: %v", err)
	}
	if causedByAgent == nil || *causedByAgent != s1AgentID || causedBySession == nil || *causedBySession != s1ID {
		t.Fatalf("confirm system message author = (%v, %v), want (%d, %d)", causedByAgent, causedBySession, s1AgentID, s1ID)
	}
	undelivered, err := orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{SessionID: s2ID, AgentID: s2AgentID}, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems: %v", err)
	}
	for _, it := range undelivered {
		if it.Kind == "message" && it.MessageID == confirmMsgID {
			t.Fatalf("goal confirm system line %d must be silent, but was delivered to peer", confirmMsgID)
		}
	}
	assertReadSurfaces("after confirm", false, "06/12", 0)
	clk.Advance(2 * time.Minute)
	writeAfterConfirm := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), s1Headers, map[string]any{
		"content": "Fresh right after confirm.",
	}, http.StatusCreated)
	if rems, _ := writeAfterConfirm["reminders"].([]any); len(rems) != 0 {
		t.Fatalf("expected no reminder after confirm, got %v", rems)
	}

	// 5. Make it stale again (4 days + 40 msgs), then verify close/reopen report
	//    goal_stale=true (not hardcoded false), and resubmit the EXACT SAME goal via PUT:
	//    must behave identically to confirm (confirmed: true, silent line, SSE, no
	//    last_activity_at bump, resets all 5 surfaces).
	clk.Advance(4 * 24 * time.Hour) // 10/12
	seedMessages(40)
	assertReadSurfaces("stale again before identical PUT", true, "06/12", 40)

	closedResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", threadID), s1Headers, map[string]any{
		"conclusion": "Checking goal_stale on close response",
	}, http.StatusOK)
	if closedResp["goal_stale"] != true {
		t.Fatalf("POST /close on stale thread returned goal_stale = %v, want true", closedResp["goal_stale"])
	}
	reopenedResp := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/reopen", threadID), s1Headers, map[string]any{
		"reason": "Checking goal_stale on reopen response",
	}, http.StatusOK)
	if reopenedResp["goal_stale"] != true {
		t.Fatalf("POST /reopen on stale thread returned goal_stale = %v, want true", reopenedResp["goal_stale"])
	}

	var activityBeforeSame time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadID).Scan(&activityBeforeSame); err != nil {
		t.Fatalf("read last_activity_at before identical PUT: %v", err)
	}
	clk.Advance(10 * time.Minute)
	bus.reset()
	sameResp := client.mustJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), s1Headers, map[string]any{
		"goal": "Keep one canonical goal staleness rule across every surface",
	}, http.StatusOK)
	if sameResp["confirmed"] != true || sameResp["goal_date"] != "10/12" {
		t.Fatalf("resubmitting identical goal should confirm it: %v", sameResp)
	}
	var activityAfterSame time.Time
	if err := pool.QueryRow(ctx, `SELECT last_activity_at FROM threads WHERE id = $1`, threadID).Scan(&activityAfterSame); err != nil {
		t.Fatalf("read last_activity_at after identical PUT: %v", err)
	}
	if !activityAfterSame.UTC().Equal(activityBeforeSame.UTC()) {
		t.Fatalf("identical PUT confirm bumped last_activity_at from %v to %v", activityBeforeSame, activityAfterSame)
	}
	sameMsgID := int64(sameResp["system_message_id"].(float64))
	if !bus.hasMessageCreated(threadID, sameMsgID) {
		t.Fatalf("expected SSE message.created for identical PUT msg %d", sameMsgID)
	}
	undelivered, err = orchRepo.FetchUndeliveredItems(ctx, domain.DeliverySessionState{SessionID: s2ID, AgentID: s2AgentID}, 0, 0, 50)
	if err != nil {
		t.Fatalf("FetchUndeliveredItems after identical PUT: %v", err)
	}
	for _, it := range undelivered {
		if it.Kind == "message" && it.MessageID == sameMsgID {
			t.Fatalf("identical goal resubmission msg %d must be silent, but was delivered to peer", sameMsgID)
		}
	}
	assertReadSurfaces("after identical PUT", false, "10/12", 0)

	// 6. Make it stale a third time, then UPDATE goal text via PUT:
	//    must reset all 5 surfaces (even though thread is now > 7 days old!), publish SSE, and deliver non-silent line.
	clk.Advance(4 * 24 * time.Hour) // 14/12 (> 7 days after 01/12 creation!)
	seedMessages(40)
	assertReadSurfaces("stale after >7d before update", true, "10/12", 40)
	bus.reset()
	updResp := client.mustJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), s1Headers, map[string]any{
		"goal": "Maintain single-source goal freshness and one-click confirmation",
	}, http.StatusOK)
	if updResp["confirmed"] != false || updResp["goal_date"] != "14/12" {
		t.Fatalf("unexpected goal update response: %v", updResp)
	}
	updMsgID := int64(updResp["system_message_id"].(float64))
	if !bus.hasMessageCreated(threadID, updMsgID) {
		t.Fatalf("expected SSE message.created for goal update msg %d", updMsgID)
	}
	assertReadSurfaces("after update on >7d thread", false, "14/12", 0)

	// 7. Operator UI confirm route: succeeds on thread with goal (without bumping
	//    last_activity_at), returns 409 no_goal on thread without goal.
	clk.Advance(20 * time.Hour) // 15/12 00:14 UTC (within 24h of step 6 update, new day in both UTC and Paris)
	opConfirm := client.mustJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/threads/%d/goal/confirm", threadID), opHeaders, map[string]any{}, http.StatusOK)
	if opConfirm["confirmed"] != true || opConfirm["goal_date"] != "15/12" {
		t.Fatalf("unexpected operator confirm response: %v", opConfirm)
	}
	assertReadSurfaces("after operator confirm", false, "15/12", 0)

	noGoalTh := client.mustJSON(http.MethodPost, "/api/v3/threads", opHeaders, map[string]any{
		"subject": "Thread without goal",
		"participants": []string{
			"worker@workstation#" + s1["code"].(string),
		},
	}, http.StatusCreated)
	noGoalID := int64(noGoalTh["id"].(float64))
	st, errBody := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/admin/threads/%d/goal/confirm", noGoalID), opHeaders, map[string]any{})
	if st != http.StatusConflict || errBody["error"] != "no_goal" {
		t.Fatalf("operator confirm without goal: status=%d body=%v, want 409 no_goal", st, errBody)
	}
	st2, errBody2 := client.doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/goal/confirm", noGoalID), s1Headers, nil)
	if st2 != http.StatusConflict || errBody2["error"] != "no_goal" {
		t.Fatalf("agent confirm without goal: status=%d body=%v, want 409 no_goal", st2, errBody2)
	}
}
