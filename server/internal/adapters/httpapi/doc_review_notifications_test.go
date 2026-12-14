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
	"strconv"
	"strings"
	"sync"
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

type docNotifyBusEvent struct {
	Channel string
	Type    string
	Payload []byte
}

type docNotifyTestBus struct {
	mu     sync.Mutex
	events []docNotifyBusEvent
}

func (b *docNotifyTestBus) Publish(_ context.Context, channel string, event ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, docNotifyBusEvent{
		Channel: channel,
		Type:    event.Type,
		Payload: append([]byte(nil), event.Payload...),
	})
	return nil
}

func (b *docNotifyTestBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, nil
}

func (b *docNotifyTestBus) take() []docNotifyBusEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.events
	b.events = nil
	return out
}

type docNotifyEnv struct {
	pool      *pgxpool.Pool
	router    http.Handler
	content   *app.ContentService
	bus       *docNotifyTestBus
	now       time.Time
	cookie    string
	userID    int64
	machineID int64
	authorID  int64
	humanID   int64
	authorSes int64
	threadID  int64
}

func newDocNotifyEnv(t *testing.T) *docNotifyEnv {
	t.Helper()
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &docNotifyTestBus{}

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
		t.Fatalf("secret keys: %v", err)
	}

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test")
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	contentSvc.SetEventBus(bus)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test", Logger: logger, Clock: clk, DB: pool, EventBus: bus,
		Auth: authSvc, Enrollment: enrollSvc, Machines: machineSvc, Sessions: sessionSvc,
		Messaging: messagingSvc, Content: contentSvc, Orchestration: orchSvc,
		Projects: projectsSvc, UI: uiSvc,
	})

	e := &docNotifyEnv{pool: pool, router: router, content: contentSvc, bus: bus, now: now}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	must("user", pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('notifyop', 'NotifyOp', 'notifyop@example.test', TRUE, $1) RETURNING id`, now).Scan(&e.userID))
	e.cookie = "tok-doc-notify"
	_, err = pool.Exec(ctx, `INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		app.SHA256Hex(e.cookie), e.userID, now, now.Add(24*time.Hour))
	must("ui session", err)
	must("machine", pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'notifybox', 'machine', TRUE, FALSE, $2) RETURNING id`, e.userID, now).Scan(&e.machineID))
	must("author", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author', 'agora', $2, $2) RETURNING id`, e.machineID, now).Scan(&e.authorID))
	must("human", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'notifyop', 'agora', $2, $3, $3) RETURNING id`, e.machineID, e.userID, now).Scan(&e.humanID))
	must("author session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'auth1', 'cli', 'poll', $2, $2) RETURNING id`, e.authorID, now).Scan(&e.authorSes))
	must("thread", pool.QueryRow(ctx, `INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Doc notifications', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id`, e.userID, e.authorID, e.authorSes, now).Scan(&e.threadID))
	_, err = pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at) VALUES ($1, $2, $3, 'member', $4)`,
		e.threadID, e.authorID, e.authorSes, now)
	must("participant", err)
	return e
}

func (e *docNotifyEnv) seedDeck(t *testing.T, threadID int64, title, nature, audience string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, state, ready_at)
		VALUES ($1, $2, $3, $4, $5::timestamptz, $6, $7, 'ready', $5::timestamptz) RETURNING id
	`, threadID, title, e.authorID, e.authorSes, e.now, nature, audience).Scan(&id); err != nil {
		t.Fatalf("seed deck %q: %v", title, err)
	}
	return id
}

func (e *docNotifyEnv) seedBlock(t *testing.T, threadID, deckID int64, content string, status *string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, created_session, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, (SELECT COALESCE(MAX(position), 0) + 1 FROM blocks WHERE deck_id = $1), 1, 'text', $3, $4, 1, $5, $6, $5, $5, $7, $7) RETURNING id
	`, deckID, threadID, content, status, e.authorID, e.authorSes, e.now).Scan(&id); err != nil {
		t.Fatalf("seed block: %v", err)
	}
	return id
}

func (e *docNotifyEnv) do(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Cookie", "agora_interface="+e.cookie)
	req.Header.Set("X-Agora-Interface", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

type docNotifyBreadcrumb struct {
	ThreadID int64
	Line     string
	Session  *int64
}

func (e *docNotifyEnv) breadcrumbsFor(t *testing.T, agentID int64) []docNotifyBreadcrumb {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT thread_id, line, to_session FROM breadcrumbs WHERE to_agent = $1 ORDER BY id`, agentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []docNotifyBreadcrumb
	for rows.Next() {
		var r docNotifyBreadcrumb
		if err := rows.Scan(&r.ThreadID, &r.Line, &r.Session); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func hasBusEvent(evs []docNotifyBusEvent, channel, evType string) bool {
	for _, ev := range evs {
		if ev.Channel == channel && (evType == "" || ev.Type == evType) {
			return true
		}
	}
	return false
}

func TestDocReviewNotify_ValidateReadWithAndWithoutRemark(t *testing.T) {
	e := newDocNotifyEnv(t)
	ctx := context.Background()
	tid := strconv.FormatInt(e.threadID, 10)
	wantThreadCh := fmt.Sprintf("thread_%d", e.threadID)
	wantMachineCh := fmt.Sprintf("machine_%d", e.machineID)

	// 1. Read deck + global remark + validate -> remark stays unresolved,
	//    system message carries summary, thread wakeup + author breadcrumb emitted.
	deckWithRem := e.seedDeck(t, e.threadID, "Spec to read", "read", "human")
	e.seedBlock(t, e.threadID, deckWithRem, "Section 1 body", nil)
	did := strconv.FormatInt(deckWithRem, 10)

	code, remResp := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/remarks", map[string]any{
		"body": "Please clarify section 1 before shipping.",
	})
	if code != http.StatusCreated {
		t.Fatalf("add global remark status=%d body=%v", code, remResp)
	}
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	e.bus.take()
	beforeCrumbs := len(e.breadcrumbsFor(t, e.authorID))
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/feedback", map[string]any{
		"action": "validate",
	})
	if code != http.StatusOK {
		t.Fatalf("validate read+remark status=%d body=%v", code, body)
	}
	if body["state"] != "filed" || body["message_id"] == nil {
		t.Fatalf("validate read+remark response = %v, want state=filed and message_id", body)
	}
	var resolvedAt *time.Time
	if err := e.pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt); err != nil {
		t.Fatalf("query remark resolved_at: %v", err)
	}
	if resolvedAt != nil {
		t.Fatalf("validate must not auto-resolve open remark %d; got resolved_at=%v", remID, *resolvedAt)
	}
	msgID := int64(body["message_id"].(float64))
	var content string
	var rawEventData []byte
	if err := e.pool.QueryRow(ctx, `SELECT content, event_data FROM messages WHERE id = $1`, msgID).Scan(&content, &rawEventData); err != nil {
		t.Fatalf("query system message %d: %v", msgID, err)
	}
	if !strings.Contains(content, "Please clarify section 1 before shipping.") {
		t.Fatalf("system message missing remark detail: %q", content)
	}
	var evData map[string]any
	if err := json.Unmarshal(rawEventData, &evData); err != nil {
		t.Fatalf("unmarshal event_data: %v", err)
	}
	if evData["retours"] != true || evData["fini"] != true {
		t.Fatalf("system message event_data missing retours/fini: %v", evData)
	}
	evs := e.bus.take()
	if !hasBusEvent(evs, wantThreadCh, "message_created") {
		t.Fatalf("expected thread wakeup on %q, got %+v", wantThreadCh, evs)
	}
	if !hasBusEvent(evs, wantMachineCh, "breadcrumb") {
		t.Fatalf("expected breadcrumb event on %q, got %+v", wantMachineCh, evs)
	}
	if crumbs := e.breadcrumbsFor(t, e.authorID); len(crumbs) != beforeCrumbs+1 {
		t.Fatalf("expected +1 breadcrumb for author, got %d (before=%d)", len(crumbs), beforeCrumbs)
	}

	// 2. Read deck WITHOUT remarks + validate -> no system message, WarnDeckEnd notifies author.
	deckNoRem := e.seedDeck(t, e.threadID, "Plain read note", "read", "human")
	e.seedBlock(t, e.threadID, deckNoRem, "FYI content", nil)
	did2 := strconv.FormatInt(deckNoRem, 10)

	var msgsBefore int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1`, e.threadID).Scan(&msgsBefore)
	e.bus.take()
	beforeCrumbs = len(e.breadcrumbsFor(t, e.authorID))

	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did2+"/feedback", map[string]any{
		"action": "validate",
	})
	if code != http.StatusOK {
		t.Fatalf("validate read-no-remark status=%d body=%v", code, body)
	}
	if body["message_id"] != nil {
		t.Fatalf("validate read without remarks should not emit a thread message, got %v", body["message_id"])
	}
	var msgsAfter int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1`, e.threadID).Scan(&msgsAfter)
	if msgsAfter != msgsBefore {
		t.Fatalf("thread message count changed from %d to %d on silent read validate", msgsBefore, msgsAfter)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("validate read without remarks woken = %v, want [author]", body["woken"])
	}
	crumbs := e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != beforeCrumbs+1 || !strings.Contains(crumbs[len(crumbs)-1].Line, "finished reading") {
		t.Fatalf("validate read without remarks breadcrumbs = %+v", crumbs)
	}
	if evs := e.bus.take(); !hasBusEvent(evs, wantMachineCh, "breadcrumb") {
		t.Fatalf("expected breadcrumb event on %q after read validate, got %+v", wantMachineCh, evs)
	}
}

func TestDocReviewNotify_ValidateDecideWithRemark(t *testing.T) {
	e := newDocNotifyEnv(t)
	ctx := context.Background()
	tid := strconv.FormatInt(e.threadID, 10)
	kept := "kept"
	deckID := e.seedDeck(t, e.threadID, "Decision deck", "decide", "human")
	blockID := e.seedBlock(t, e.threadID, deckID, "Option Alpha", &kept)
	did := strconv.FormatInt(deckID, 10)
	bid := strconv.FormatInt(blockID, 10)

	code, remResp := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/blocks/"+bid+"/remarks", map[string]any{
		"body": "Keep Alpha but tighten the timeout.",
	})
	if code != http.StatusCreated {
		t.Fatalf("add block remark status=%d body=%v", code, remResp)
	}
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	e.bus.take()
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/feedback", map[string]any{
		"action": "validate",
	})
	if code != http.StatusOK {
		t.Fatalf("validate decide+remark status=%d body=%v", code, body)
	}
	var resolvedAt *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt)
	if resolvedAt != nil {
		t.Fatalf("validate on decide deck must not auto-resolve remark %d", remID)
	}
	if body["message_id"] == nil {
		t.Fatalf("expected system message_id on decide+remark validate, got %v", body)
	}
	var content string
	_ = e.pool.QueryRow(ctx, `SELECT content FROM messages WHERE id = $1`, int64(body["message_id"].(float64))).Scan(&content)
	if !strings.Contains(content, "Keep Alpha but tighten the timeout.") || !strings.Contains(content, "- **Decisions**:") {
		t.Fatalf("decide+remark system message missing decision or remark: %q", content)
	}
	if evs := e.bus.take(); !hasBusEvent(evs, fmt.Sprintf("thread_%d", e.threadID), "message_created") {
		t.Fatalf("expected thread wakeup on decide+remark validate, got %+v", evs)
	}
}

func TestDocReviewNotify_DocumentsFileWithAndWithoutRemark(t *testing.T) {
	e := newDocNotifyEnv(t)
	ctx := context.Background()
	tid := strconv.FormatInt(e.threadID, 10)
	wantThreadCh := fmt.Sprintf("thread_%d", e.threadID)
	wantMachineCh := fmt.Sprintf("machine_%d", e.machineID)

	// Deck A: open human doc WITH open remark -> summary system message + wakeup + WarnDeckEnd.
	deckWithRem := e.seedDeck(t, e.threadID, "Filed with remark", "read", "human")
	e.seedBlock(t, e.threadID, deckWithRem, "Draft body", nil)
	code, remResp := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+strconv.FormatInt(deckWithRem, 10)+"/remarks", map[string]any{
		"body": "Held remark before filing.",
	})
	if code != http.StatusCreated {
		t.Fatalf("add remark before file status=%d body=%v", code, remResp)
	}
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	e.bus.take()
	beforeCrumbs := len(e.breadcrumbsFor(t, e.authorID))
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/documents/file", map[string]any{
		"ids": []int64{deckWithRem},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /documents/file (with remark) status=%d body=%v", code, body)
	}
	var resolvedAt *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt)
	if resolvedAt != nil {
		t.Fatalf("documents/file must not auto-resolve remark %d", remID)
	}
	var matchedMsgs int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND kind = 'system' AND content LIKE '%Held remark before filing.%'`, e.threadID).Scan(&matchedMsgs)
	if matchedMsgs != 1 {
		t.Fatalf("expected 1 system message with remark summary on documents/file, got %d", matchedMsgs)
	}
	var signalledAt *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT signalled_at FROM deck_reads WHERE user_id = $1 AND deck_id = $2`, e.userID, deckWithRem).Scan(&signalledAt)
	if signalledAt == nil {
		t.Fatalf("expected signalled_at to be set after immediate notification on documents/file")
	}
	evs := e.bus.take()
	if !hasBusEvent(evs, wantThreadCh, "message_created") {
		t.Fatalf("expected thread wakeup on %q after documents/file with remark, got %+v", wantThreadCh, evs)
	}
	withRemark := e.breadcrumbsFor(t, e.authorID)
	if len(withRemark) != beforeCrumbs+1 || !strings.Contains(withRemark[len(withRemark)-1].Line, "1 remark") {
		t.Fatalf("expected breadcrumb counting the remark on documents/file, got %+v", withRemark)
	}

	// Deck B: open human doc WITHOUT remarks -> WarnDeckEnd ("finished reading"), no system message.
	deckNoRem := e.seedDeck(t, e.threadID, "Filed silently", "read", "human")
	e.seedBlock(t, e.threadID, deckNoRem, "Simple update", nil)
	var msgsBefore int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1`, e.threadID).Scan(&msgsBefore)
	e.bus.take()
	beforeCrumbs = len(e.breadcrumbsFor(t, e.authorID))

	code, body = e.do(t, http.MethodPost, "/api/v3/ui/documents/file", map[string]any{
		"ids": []int64{deckNoRem},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /documents/file (no remark) status=%d body=%v", code, body)
	}
	var msgsAfter int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1`, e.threadID).Scan(&msgsAfter)
	if msgsAfter != msgsBefore {
		t.Fatalf("documents/file without remarks should not insert a thread message (%d -> %d)", msgsBefore, msgsAfter)
	}
	crumbs := e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != beforeCrumbs+1 || !strings.Contains(crumbs[len(crumbs)-1].Line, "finished reading") {
		t.Fatalf("expected finished reading breadcrumb on documents/file without remarks, got %+v", crumbs)
	}
	if evs := e.bus.take(); !hasBusEvent(evs, wantMachineCh, "breadcrumb") {
		t.Fatalf("expected breadcrumb event on %q after documents/file without remarks, got %+v", wantMachineCh, evs)
	}
}

func TestDocReviewNotify_MultiThreadNotifiesOriginAuthor(t *testing.T) {
	e := newDocNotifyEnv(t)
	ctx := context.Background()
	wantMachineCh := fmt.Sprintf("machine_%d", e.machineID)

	// Create a second thread where author is NOT a participant.
	var attachedThreadID int64
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, state, scope, created_at, last_activity_at)
		VALUES ('Attached review thread', $1, $2, 'open', 'personal', $3, $3) RETURNING id
	`, e.userID, e.humanID, e.now).Scan(&attachedThreadID); err != nil {
		t.Fatalf("seed attached thread: %v", err)
	}

	// Deck originates in e.threadID (owned by e.authorID), attached to attachedThreadID.
	deckID := e.seedDeck(t, e.threadID, "Cross-thread brief", "read", "human")
	e.seedBlock(t, e.threadID, deckID, "Shared proposal text", nil)
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO deck_threads (deck_id, thread_id, is_origin, access_mode, attached_at, attached_by_agent)
		VALUES ($1, $2, FALSE, 'edit', $3, $4)
	`, deckID, attachedThreadID, e.now, e.humanID); err != nil {
		t.Fatalf("attach deck to second thread: %v", err)
	}

	attTID := strconv.FormatInt(attachedThreadID, 10)
	did := strconv.FormatInt(deckID, 10)

	// Post a remark in the attached thread.
	code, remResp := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+attTID+"/decks/"+did+"/remarks", map[string]any{
		"body": "Feedback from attached thread.",
	})
	if code != http.StatusCreated {
		t.Fatalf("add remark in attached thread status=%d body=%v", code, remResp)
	}
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	// 1. action: "send" on !is_origin -> wakes origin author absent from attached thread.
	e.bus.take()
	beforeCrumbs := len(e.breadcrumbsFor(t, e.authorID))
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+attTID+"/decks/"+did+"/feedback", map[string]any{
		"action": "send",
	})
	if code != http.StatusOK {
		t.Fatalf("send on attached deck status=%d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("send on !is_origin woken = %v, want [author]", body["woken"])
	}
	crumbs := e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != beforeCrumbs+1 {
		t.Fatalf("expected +1 breadcrumb for origin author on send, got %+v", crumbs)
	}
	last := crumbs[len(crumbs)-1]
	if last.ThreadID != e.threadID || !strings.Contains(last.Line, "sent feedback") {
		t.Fatalf("unexpected origin author breadcrumb on send: %+v", last)
	}
	if evs := e.bus.take(); !hasBusEvent(evs, wantMachineCh, "breadcrumb") {
		t.Fatalf("expected breadcrumb event on %q for origin author on send, got %+v", wantMachineCh, evs)
	}

	// 2. action: "validate" on !is_origin -> remark stays unresolved, origin author notified via WarnDeckEnd.
	e.bus.take()
	beforeCrumbs = len(e.breadcrumbsFor(t, e.authorID))
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+attTID+"/decks/"+did+"/feedback", map[string]any{
		"action": "validate",
	})
	if code != http.StatusOK {
		t.Fatalf("validate on attached deck status=%d body=%v", code, body)
	}
	var resolvedAt *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt)
	if resolvedAt != nil {
		t.Fatalf("validate on !is_origin must not auto-resolve remark %d", remID)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("validate on !is_origin woken = %v, want [author]", body["woken"])
	}
	crumbs = e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != beforeCrumbs+1 {
		t.Fatalf("expected +1 breadcrumb for origin author on validate, got %+v", crumbs)
	}
	last = crumbs[len(crumbs)-1]
	if last.ThreadID != e.threadID || !strings.Contains(last.Line, "finished reading") {
		t.Fatalf("unexpected origin author breadcrumb on validate: %+v", last)
	}
	if evs := e.bus.take(); !hasBusEvent(evs, wantMachineCh, "breadcrumb") {
		t.Fatalf("expected breadcrumb event on %q for origin author on validate, got %+v", wantMachineCh, evs)
	}
}

func TestDocReviewNotify_ArchiveDonePreservesRemarksAndNotifies(t *testing.T) {
	e := newDocNotifyEnv(t)
	ctx := context.Background()
	tid := strconv.FormatInt(e.threadID, 10)
	wantThreadCh := fmt.Sprintf("thread_%d", e.threadID)

	deckID := e.seedDeck(t, e.threadID, "Archive-done read deck", "read", "human")
	e.seedBlock(t, e.threadID, deckID, "Report content", nil)
	did := strconv.FormatInt(deckID, 10)

	code, remResp := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/remarks", map[string]any{
		"body": "Important follow-up before done.",
	})
	if code != http.StatusCreated {
		t.Fatalf("add remark before archive done status=%d body=%v", code, remResp)
	}
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	e.bus.take()
	beforeCrumbs := len(e.breadcrumbsFor(t, e.authorID))
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/archive", map[string]any{
		"done": true,
	})
	if code != http.StatusOK {
		t.Fatalf("archive(done=true) status=%d body=%v", code, body)
	}
	var resolvedAt *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt)
	if resolvedAt != nil {
		t.Fatalf("archive(done=true) must not auto-resolve remark %d", remID)
	}
	var matchedMsgs int
	_ = e.pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND kind = 'system' AND content LIKE '%Important follow-up before done.%'`, e.threadID).Scan(&matchedMsgs)
	if matchedMsgs != 1 {
		t.Fatalf("expected 1 system message with remark summary on archive(done=true), got %d", matchedMsgs)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("archive(done=true) woken = %v, want [author]", body["woken"])
	}
	if len(e.breadcrumbsFor(t, e.authorID)) != beforeCrumbs+1 {
		t.Fatalf("expected +1 breadcrumb for author on archive(done=true)")
	}
	if evs := e.bus.take(); !hasBusEvent(evs, wantThreadCh, "message_created") {
		t.Fatalf("expected thread wakeup on %q after archive(done=true) with remark, got %+v", wantThreadCh, evs)
	}
}
