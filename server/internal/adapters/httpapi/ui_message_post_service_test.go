package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// uiPostRecordingBus records every published event so a test can count the
// events fanned out on each channel.
type uiPostRecordingBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *uiPostRecordingBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	ev.Channel = channel
	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()
	return nil
}

func (b *uiPostRecordingBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return &uiPostRecordingSub{ch: make(chan ports.Event)}, nil
}

func (b *uiPostRecordingBus) snapshot() []ports.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]ports.Event(nil), b.events...)
}

type uiPostRecordingSub struct{ ch chan ports.Event }

func (s *uiPostRecordingSub) Events() <-chan ports.Event { return s.ch }
func (s *uiPostRecordingSub) Close() error               { return nil }

// TestUIPostMessageThroughMessagingServicePG17 verifies on real PostgreSQL 17
// that POST /api/v3/ui/message now delegated to MessagingService.PostMessage
// keeps the interface contract:
//   - a 'for' address naming an agent with several live sessions, or a finished
//     session, is still accepted and stored in for_agent / for_session;
//   - viewing_doc is still stored;
//   - a platform admin outside the team still gets 404 on a team thread;
//   - exactly one event per channel is published (message_created only);
//   - the author participation is added once across several posts;
//   - a message over 32000 characters is refused.
func TestUIPostMessageThroughMessagingServicePG17(t *testing.T) {
	pool := startParityPG(t)
	ctx := context.Background()
	clk := ports.NewFakeClock(time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &uiPostRecordingBus{}

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	messagingRepo := postgres.NewMessagingRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:   "test-ui-post",
		Clock:     clk,
		Logger:    logger,
		DB:        pool,
		Auth:      authSvc,
		Messaging: messagingSvc,
		EventBus:  bus,
		Ephemeral: ephemeral,
	})
	srv := httptest.NewServer(router)
	defer srv.Close()

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any, string) {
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
			t.Fatalf("new request %s %s: %v", method, path, err)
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
		return resp, parsed, string(rawResp)
	}

	newUIUser := func(login, displayName string, platformAdmin bool) (domain.User, map[string]string) {
		t.Helper()
		user, err := authRepo.CreateUser(ctx, domain.User{
			Login:         login,
			DisplayName:   displayName,
			Email:         login + "@example.test",
			PlatformAdmin: platformAdmin,
			State:         "active",
			CreatedAt:     clk.Now(),
		})
		if err != nil {
			t.Fatalf("create user %s: %v", login, err)
		}
		token := login + "-ui-session-token-0001"
		sum := sha256.Sum256([]byte(token))
		if _, err := pool.Exec(ctx, `
			INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
			VALUES ($1, $2, FALSE, $3, $4)
		`, hex.EncodeToString(sum[:]), user.ID, clk.Now(), clk.Now().Add(24*time.Hour)); err != nil {
			t.Fatalf("insert ui session for %s: %v", login, err)
		}
		return user, map[string]string{
			"Cookie":            "odea_interface=" + token,
			"X-Agora-Interface": "1",
		}
	}

	owner, ownerHeaders := newUIUser("post-owner", "Post Owner", false)
	_, adminHeaders := newUIUser("post-admin", "Post Admin", true)

	var ownerMachineID, workerAgentID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface)
		VALUES ($1, 'post-workstation', 'machine', FALSE, FALSE)
		RETURNING id
	`, owner.ID).Scan(&ownerMachineID); err != nil {
		t.Fatalf("insert owner machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo)
		VALUES ($1, 'claude', 'post-worker', 'example/repo')
		RETURNING id
	`, ownerMachineID).Scan(&workerAgentID); err != nil {
		t.Fatalf("insert worker agent: %v", err)
	}

	insertSession := func(code string, ended bool) int64 {
		t.Helper()
		var id int64
		var err error
		if ended {
			err = pool.QueryRow(ctx, `
				INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
				VALUES ($1, $2, 'worker', 'claude', 'push', $3, $3, $3, 'detached')
				RETURNING id
			`, workerAgentID, code, clk.Now().Add(-time.Hour)).Scan(&id)
		} else {
			err = pool.QueryRow(ctx, `
				INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at)
				VALUES ($1, $2, 'worker', 'claude', 'push', $3, $3)
				RETURNING id
			`, workerAgentID, code, clk.Now()).Scan(&id)
		}
		if err != nil {
			t.Fatalf("insert session %s: %v", code, err)
		}
		return id
	}
	liveSess1ID := insertSession("liv01", false)
	liveSess2ID := insertSession("liv02", false)
	finishedSessID := insertSession("fin99", true)

	// Personal thread of the owner, with the worker agent present through two
	// live sessions and one finished session.
	var personalThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id)
		VALUES ('Post Service Personal Thread', $1, $2, 'open', $2, 'personal', $3)
		RETURNING id
	`, workerAgentID, clk.Now(), owner.ID).Scan(&personalThreadID); err != nil {
		t.Fatalf("insert personal thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4), ($1, $2, $5, 'member', $4), ($1, $2, $6, 'member', $4)
	`, personalThreadID, workerAgentID, liveSess1ID, clk.Now(), liveSess2ID, finishedSessID); err != nil {
		t.Fatalf("insert thread participants: %v", err)
	}

	// A document of the thread, to exercise viewing_doc.
	var docID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO documents (thread_id, title, content, created_by, created_at)
		VALUES ($1, 'Post Service Doc', 'Doc content for the post test.', $2, $3)
		RETURNING id
	`, personalThreadID, workerAgentID, clk.Now()).Scan(&docID); err != nil {
		t.Fatalf("insert document: %v", err)
	}

	// A message authored by the worker agent: a UI post without reply_to must
	// not default to it.
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'Worker note before the human posts.', $4)
	`, personalThreadID, owner.ID, workerAgentID, clk.Now()); err != nil {
		t.Fatalf("insert worker message: %v", err)
	}

	// Team thread: the owner is a member, the platform admin is not.
	var orgID, teamID, teamThreadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO organizations (name, created_at) VALUES ('Post Org', $1) RETURNING id
	`, clk.Now()).Scan(&orgID); err != nil {
		t.Fatalf("insert org: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO teams (organization_id, name, is_default, created_at)
		VALUES ($1, 'Post Team', FALSE, $2)
		RETURNING id
	`, orgID, clk.Now()).Scan(&teamID); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, teamID, owner.ID); err != nil {
		t.Fatalf("insert owner team membership: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, created_by, created_at, state, last_activity_at, scope, owner_user_id, team_id)
		VALUES ('Post Service Team Thread', $1, $2, 'open', $2, 'team', $3, $4)
		RETURNING id
	`, workerAgentID, clk.Now(), owner.ID, teamID).Scan(&teamThreadID); err != nil {
		t.Fatalf("insert team thread: %v", err)
	}

	// 1. 'for' naming an agent with several live sessions is still accepted.
	before := len(bus.snapshot())
	resp, body, raw := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": personalThreadID,
		"content":   "Hello worker, this is for you.",
		"for":       fmt.Sprintf("agent:%d", workerAgentID),
	}, ownerHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post for agent with several sessions status=%d body=%s", resp.StatusCode, raw)
	}
	msgMap, _ := body["message"].(map[string]any)
	msgID := int64(msgMap["id"].(float64))
	if msgID <= 0 {
		t.Fatalf("posted message id = %v, want positive: %s", msgMap["id"], raw)
	}
	if got := msgMap["content"]; got != "Hello worker, this is for you." {
		t.Fatalf("response content = %v", got)
	}
	if got := msgMap["kind"]; got != "message" {
		t.Fatalf("response kind = %v", got)
	}
	if got := msgMap["reply_to"]; got != nil {
		t.Fatalf("response reply_to = %v, want null (no defaulting from the UI)", got)
	}
	author, _ := msgMap["author"].(map[string]any)
	if got := author["handle"]; got != "post-owner@agora" {
		t.Fatalf("response author.handle = %v, want post-owner@agora", got)
	}
	if got := author["name"]; got != "Post Owner" {
		t.Fatalf("response author.name = %v, want Post Owner", got)
	}
	var forAgent, forSession *int64
	if err := pool.QueryRow(ctx, `SELECT for_agent, for_session FROM messages WHERE id = $1`, msgID).Scan(&forAgent, &forSession); err != nil {
		t.Fatalf("load posted message: %v", err)
	}
	if forAgent == nil || *forAgent != workerAgentID {
		t.Fatalf("for_agent = %v, want %d", forAgent, workerAgentID)
	}
	if forSession == nil || (*forSession != liveSess1ID && *forSession != liveSess2ID) {
		t.Fatalf("for_session = %v, want one of the live sessions %d/%d", forSession, liveSess1ID, liveSess2ID)
	}

	// 2. Exactly one event per channel, message_created only.
	events := bus.snapshot()[before:]
	if len(events) == 0 {
		t.Fatalf("no event published for the UI post")
	}
	perChannel := make(map[string][]string)
	for _, ev := range events {
		if ev.Type == "message.created" {
			t.Fatalf("legacy message.created event still published on %s", ev.Channel)
		}
		perChannel[ev.Channel] = append(perChannel[ev.Channel], ev.Type)
	}
	for ch, types := range perChannel {
		if len(types) != 1 || types[0] != "message_created" {
			t.Fatalf("channel %s received events %v, want exactly one message_created", ch, types)
		}
	}
	if _, ok := perChannel[fmt.Sprintf("thread_%d", personalThreadID)]; !ok {
		t.Fatalf("no event on the thread channel, got %v", perChannel)
	}
	if _, ok := perChannel[fmt.Sprintf("user_%d", owner.ID)]; !ok {
		t.Fatalf("no event on the owner user channel, got %v", perChannel)
	}

	// 3. 'for' naming a finished session is still accepted, and reply_to is
	// not defaulted even though another author messaged in between.
	resp2, body2, raw2 := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": personalThreadID,
		"content":   "Following up on the finished session.",
		"for":       "#fin99",
	}, ownerHeaders)
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("post for finished session status=%d body=%s", resp2.StatusCode, raw2)
	}
	msg2Map, _ := body2["message"].(map[string]any)
	msg2ID := int64(msg2Map["id"].(float64))
	var forAgent2, forSession2 *int64
	var replyTo2 *int64
	if err := pool.QueryRow(ctx, `SELECT for_agent, for_session, reply_to FROM messages WHERE id = $1`, msg2ID).Scan(&forAgent2, &forSession2, &replyTo2); err != nil {
		t.Fatalf("load second posted message: %v", err)
	}
	if forAgent2 == nil || *forAgent2 != workerAgentID {
		t.Fatalf("second for_agent = %v, want %d", forAgent2, workerAgentID)
	}
	if forSession2 == nil || *forSession2 != finishedSessID {
		t.Fatalf("second for_session = %v, want the finished session %d", forSession2, finishedSessID)
	}
	if replyTo2 != nil {
		t.Fatalf("second reply_to = %v, want NULL (the UI never defaults reply_to)", *replyTo2)
	}

	// 4. viewing_doc is still stored.
	resp3, body3, raw3 := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id":   personalThreadID,
		"content":     "Posted while reading the doc.",
		"viewing_doc": docID,
	}, ownerHeaders)
	if resp3.StatusCode != http.StatusCreated {
		t.Fatalf("post with viewing_doc status=%d body=%s", resp3.StatusCode, raw3)
	}
	msg3Map, _ := body3["message"].(map[string]any)
	msg3ID := int64(msg3Map["id"].(float64))
	var viewingDoc *int64
	if err := pool.QueryRow(ctx, `SELECT viewing_doc FROM messages WHERE id = $1`, msg3ID).Scan(&viewingDoc); err != nil {
		t.Fatalf("load third posted message: %v", err)
	}
	if viewingDoc == nil || *viewingDoc != docID {
		t.Fatalf("viewing_doc = %v, want %d", viewingDoc, docID)
	}

	// 5. The author participation is added once across the three posts.
	var humanAgentID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM agents WHERE user_id = $1 AND agent_type = 'human'`, owner.ID).Scan(&humanAgentID); err != nil {
		t.Fatalf("load owner human agent: %v", err)
	}
	var partCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM thread_participants WHERE thread_id = $1 AND agent_id = $2`, personalThreadID, humanAgentID).Scan(&partCount); err != nil {
		t.Fatalf("count author participations: %v", err)
	}
	if partCount != 1 {
		t.Fatalf("author participations = %d, want exactly 1", partCount)
	}

	// 6. A platform admin outside the team still gets 404 on the team thread,
	// while the team member can post.
	resp4, _, raw4 := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": teamThreadID,
		"content":   "Admin outside the team must not post here.",
	}, adminHeaders)
	if resp4.StatusCode != http.StatusNotFound {
		t.Fatalf("platform admin outside the team status=%d, want 404; body=%s", resp4.StatusCode, raw4)
	}
	resp5, _, raw5 := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": teamThreadID,
		"content":   "Hello team from the member.",
	}, ownerHeaders)
	if resp5.StatusCode != http.StatusCreated {
		t.Fatalf("team member post status=%d body=%s", resp5.StatusCode, raw5)
	}

	// 7. A message over 32000 characters is refused.
	resp6, body6, raw6 := doJSON(http.MethodPost, "/api/v3/ui/message", map[string]any{
		"thread_id": personalThreadID,
		"content":   strings.Repeat("x", 32001),
	}, ownerHeaders)
	if resp6.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("over-long message status=%d, want 422; body=%s", resp6.StatusCode, raw6)
	}
	if got := body6["error"]; got != "invalid_field" {
		t.Fatalf("over-long message error code = %v, want invalid_field; body=%s", got, raw6)
	}
}
