package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

type wave4aEnv struct {
	pool      *pgxpool.Pool
	router    http.Handler
	content   *app.ContentService
	objects   *s3.MemoryObjectStore
	now       time.Time
	cookie    string
	userID    int64
	authorID  int64
	humanID   int64
	oldSess   int64
	newSess   int64
	threadID  int64
	operator  domain.Actor
	clock     *ports.FakeClock
}

func newWave4aEnv(t *testing.T) *wave4aEnv {
	t.Helper()
	pool := startParityPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	messagingSvc := app.NewMessagingService(txMgr, messagingRepo, authRepo, nil, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, secretKeys)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, messagingSvc, nil, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	projectsSvc := app.NewProjectsService(txMgr, projectsRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test")
	router := httpapi.NewRouter(httpapi.Dependencies{
		Version: "test", Logger: logger, Clock: clk, DB: pool,
		Auth: authSvc, Enrollment: enrollSvc, Machines: machineSvc, Sessions: sessionSvc,
		Messaging: messagingSvc, Content: contentSvc, Orchestration: orchSvc,
		Projects: projectsSvc, UI: uiSvc,
	})

	e := &wave4aEnv{pool: pool, router: router, content: contentSvc, objects: objStore, now: now, clock: clk}
	var machineID int64
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	must("user", pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('wave4a', 'Wave4A', 'wave4a@example.test', TRUE, $1) RETURNING id`, now).Scan(&e.userID))
	e.cookie = "tok-wave4a"
	_, err = pool.Exec(ctx, `INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		app.SHA256Hex(e.cookie), e.userID, now, now.Add(24*time.Hour))
	must("ui session", err)
	must("machine", pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'box', 'machine', TRUE, FALSE, $2) RETURNING id`, e.userID, now).Scan(&machineID))
	must("author", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author', 'agora', $2, $2) RETURNING id`, machineID, now).Scan(&e.authorID))
	must("human", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'wave4a', 'agora', $2, $3, $3) RETURNING id`, machineID, e.userID, now).Scan(&e.humanID))
	must("old session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'old4a', 'cli', 'poll', $2, $2, $2, 'restarted') RETURNING id`, e.authorID, now).Scan(&e.oldSess))
	must("new session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'new4a', 'cli', 'poll', $2, $2) RETURNING id`, e.authorID, now).Scan(&e.newSess))
	must("thread", pool.QueryRow(ctx, `INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Wave 4A decks', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id`, e.userID, e.authorID, e.oldSess, now).Scan(&e.threadID))
	_, err = pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at) VALUES ($1, $2, $3, 'member', $4)`,
		e.threadID, e.authorID, e.newSess, now)
	must("participant", err)
	_, err = pool.Exec(ctx, `INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, successor_session_id, handoff_note, done_at)
		VALUES ($1, $2, 'done', 'agent', 'author', $3, 'note', $4)`, e.oldSess, e.authorID, e.newSess, now)
	must("handoff", err)
	e.operator = domain.Actor{Kind: domain.ActorOperator, UserID: e.userID, UserLogin: "wave4a", PlatformAdmin: true}
	return e
}

func (e *wave4aEnv) seedDeck(t *testing.T, title, nature, state, audience string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, state, ready_at)
		VALUES ($1, $2, $3, $4, $5::timestamptz, $6, $7, $8::text, CASE WHEN $8::text = 'ready' THEN $5::timestamptz ELSE NULL END) RETURNING id
	`, e.threadID, title, e.authorID, e.oldSess, e.now, nature, audience, state).Scan(&id); err != nil {
		t.Fatalf("seed deck %q: %v", title, err)
	}
	return id
}

func (e *wave4aEnv) seedBlock(t *testing.T, deckID int64, content string, status *string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, created_session, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, (SELECT COALESCE(MAX(position), 0) + 1 FROM blocks WHERE deck_id = $1), 1, 'text', $3, $4, 1, $5, $6, $5, $5, $7, $7) RETURNING id
	`, deckID, e.threadID, content, status, e.authorID, e.oldSess, e.now).Scan(&id); err != nil {
		t.Fatalf("seed block: %v", err)
	}
	return id
}

func (e *wave4aEnv) do(t *testing.T, method, path string, body any) (int, map[string]any) {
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

func idsOf(list any) map[int64]bool {
	out := map[int64]bool{}
	arr, _ := list.([]any)
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			if f, ok := m["id"].(float64); ok {
				out[int64(f)] = true
			}
		}
	}
	return out
}

func TestWave4AAddBlockWithChoicesAppearsForYou(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	deckID := e.seedDeck(t, "Text deck", "read", "ready", "human")

	text, err := e.content.AddBlock(ctx, e.operator, e.threadID, deckID, app.AddBlockInput{
		Type: "text", Content: "Please decide on this.", Choices: domain.DefaultDeckChoices(),
	})
	if err != nil {
		t.Fatalf("AddBlock text: %v", err)
	}
	if text.Status == nil || *text.Status != "to_review" {
		t.Fatalf("text block status = %v, want to_review", text.Status)
	}
	section, err := e.content.AddBlock(ctx, e.operator, e.threadID, deckID, app.AddBlockInput{Type: "section", Content: "A section"})
	if err != nil {
		t.Fatalf("AddBlock section: %v", err)
	}
	if section.Status != nil {
		t.Fatalf("section status = %q, want NULL", *section.Status)
	}

	code, payload := e.do(t, http.MethodGet, "/api/v3/ui/for-you", nil)
	if code != http.StatusOK {
		t.Fatalf("for-you status = %d", code)
	}
	if !idsOf(payload["decks"])[deckID] {
		t.Fatalf("text decide deck %d missing from For You decks: %v", deckID, payload["decks"])
	}
}

func TestWave4AForYouRoutesThroughDeckInbox(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	review := "to_review"

	readyDecide := e.seedDeck(t, "Ready decide", "decide", "ready", "human")
	e.seedBlock(t, readyDecide, "Option A", &review)
	draftDecide := e.seedDeck(t, "Draft decide", "decide", "draft", "human")
	e.seedBlock(t, draftDecide, "Option A", &review)
	agentsDecide := e.seedDeck(t, "Agents note", "read", "ready", "agents")
	e.seedBlock(t, agentsDecide, "Note", nil)
	reviewed := e.seedDeck(t, "Reviewed", "decide", "reviewed", "human")
	e.seedBlock(t, reviewed, "Option A", &review)
	archived := e.seedDeck(t, "Archived", "decide", "ready", "human")
	e.seedBlock(t, archived, "Option A", &review)
	if _, err := e.pool.Exec(ctx, `UPDATE decks SET archived_at = $2 WHERE id = $1`, archived, e.now); err != nil {
		t.Fatal(err)
	}
	readDoc := e.seedDeck(t, "Read me", "read", "ready", "human")
	e.seedBlock(t, readDoc, "Body", nil)
	filedDecide := e.seedDeck(t, "Filed decide", "decide", "ready", "human")
	e.seedBlock(t, filedDecide, "Option A", &review)
	reentry := e.seedDeck(t, "Re-entered decide", "decide", "ready", "human")
	e.seedBlock(t, reentry, "Option A", &review)
	for _, id := range []int64{filedDecide, reentry} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment, max_block_id)
			VALUES ($1, $2, $3, $3, $3, 'read', (SELECT COALESCE(MAX(id), 0) FROM blocks WHERE deck_id = $2))`, e.userID, id, e.now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	// The re-entered deck was delivered again after its filing.
	if _, err := e.pool.Exec(ctx, `UPDATE decks SET ready_at = $2 WHERE id = $1`, reentry, e.now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(e.now.Add(3 * time.Hour))

	code, payload := e.do(t, http.MethodGet, "/api/v3/ui/for-you", nil)
	if code != http.StatusOK {
		t.Fatalf("for-you status = %d", code)
	}
	decks, docs := idsOf(payload["decks"]), idsOf(payload["documents"])
	for _, id := range []int64{readyDecide, reentry} {
		if !decks[id] {
			t.Errorf("deck %d should be in For You decks, got %v", id, payload["decks"])
		}
	}
	for name, id := range map[string]int64{"draft": draftDecide, "agents": agentsDecide, "reviewed": reviewed, "archived": archived, "filed": filedDecide} {
		if decks[id] || docs[id] {
			t.Errorf("%s deck %d must not be in For You", name, id)
		}
	}
	if !docs[readDoc] {
		t.Errorf("read document %d should be in For You documents, got %v", readDoc, payload["documents"])
	}
	for _, d := range payload["decks"].([]any) {
		m := d.(map[string]any)
		if st, _ := m["state"].(string); st != "new" && st != "modified" && st != "open" {
			t.Errorf("unexpected deck state %q", st)
		}
	}

	// Draft decks are excluded from the human inbox and its counts as well.
	code, inbox := e.do(t, http.MethodGet, "/api/v3/ui/documents?view=all", nil)
	if code != http.StatusOK {
		t.Fatalf("documents status = %d", code)
	}
	if idsOf(inbox["items"])[draftDecide] {
		t.Errorf("draft deck must not be listed in the documents inbox")
	}
}

func TestWave4ABlockJSONIsComplete(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	review := "to_review"
	deckID := e.seedDeck(t, "Detail deck", "decide", "ready", "human")
	var sectionID int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO blocks (deck_id, thread_id, position, round, type, content, version, created_by, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, 1, 1, 'section', 'Part one', 1, $3, $3, $3, $4, $4) RETURNING id`, deckID, e.threadID, e.authorID, e.now).Scan(&sectionID); err != nil {
		t.Fatal(err)
	}
	blockID := e.seedBlock(t, deckID, "Body", &review)
	if _, err := e.pool.Exec(ctx, `INSERT INTO block_remarks (block_id, deck_id, thread_id, body, by_agent, at) VALUES ($1, $2, $3, 'please rework', $4, $5)`,
		blockID, deckID, e.threadID, e.humanID, e.now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO block_proposals (block_id, deck_id, thread_id, operation, content, version_base, state, by_agent, at)
		VALUES ($1, $2, $3, 'edit', 'Better body', 1, 'open', $4, $5)`, blockID, deckID, e.threadID, e.authorID, e.now); err != nil {
		t.Fatal(err)
	}

	path := "/api/v3/ui/threads/" + strconv.FormatInt(e.threadID, 10) + "/blocks/" + strconv.FormatInt(blockID, 10)
	code, body := e.do(t, http.MethodGet, path, nil)
	if code != http.StatusOK {
		t.Fatalf("GET block status = %d body=%v", code, body)
	}
	blk, _ := body["block"].(map[string]any)
	if blk == nil {
		blk = body
	}
	remarks, _ := blk["remarks"].([]any)
	if len(remarks) != 1 {
		t.Fatalf("remarks = %v, want 1", blk["remarks"])
	}
	props, _ := blk["open_proposals"].([]any)
	if len(props) != 1 {
		t.Fatalf("open_proposals = %v, want 1", blk["open_proposals"])
	}
	if got, _ := blk["section"].(float64); int64(got) != sectionID {
		t.Fatalf("section = %v, want %d", blk["section"], sectionID)
	}
	author, _ := blk["author"].(map[string]any)
	if author == nil || author["name"] != "author" {
		t.Fatalf("author = %v, want name=author", blk["author"])
	}
}

func (e *wave4aEnv) breadcrumbsFor(t *testing.T, agentID int64) []struct {
	Line    string
	Session *int64
} {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT line, to_session FROM breadcrumbs WHERE to_agent = $1 ORDER BY id`, agentID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []struct {
		Line    string
		Session *int64
	}
	for rows.Next() {
		var r struct {
			Line    string
			Session *int64
		}
		if err := rows.Scan(&r.Line, &r.Session); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestWave4ATargetedBreadcrumbsOnVerdictRemarkAudienceAndFeedback(t *testing.T) {
	e := newWave4aEnv(t)
	review := "to_review"
	deckID := e.seedDeck(t, "Breadcrumb deck", "decide", "ready", "human")
	blockID := e.seedBlock(t, deckID, "Option A", &review)
	tid, bid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(blockID, 10), strconv.FormatInt(deckID, 10)

	// Mid-review verdict on a human-targeted deck must NOT wake the agent before
	// final feedback is sent.
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/blocks/"+bid+"/status", map[string]any{"status": "kept", "version": 1})
	if code != http.StatusOK {
		t.Fatalf("verdict status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 0 {
		t.Fatalf("mid-review verdict woken = %v, want []", body["woken"])
	}
	if crumbs := e.breadcrumbsFor(t, e.authorID); len(crumbs) != 0 {
		t.Fatalf("mid-review verdict must not emit breadcrumbs, got %+v", crumbs)
	}

	// Mid-review block remark on a human-targeted deck must NOT wake the agent.
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/blocks/"+bid+"/remarks", map[string]any{"body": "rework this"})
	if code != http.StatusCreated {
		t.Fatalf("remark status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 0 {
		t.Fatalf("mid-review remark woken = %v, want []", body["woken"])
	}

	// Mid-review global deck remark on a human-targeted deck must NOT wake the
	// agent and must use the uniform "woken" JSON key.
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/remarks", map[string]any{"body": "overall remark"})
	if code != http.StatusCreated {
		t.Fatalf("deck remark status = %d body=%v", code, body)
	}
	if _, hasOldKey := body["woke"]; hasOldKey {
		t.Fatalf("deck remark must use 'woken', not 'woke': %v", body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 0 {
		t.Fatalf("mid-review deck remark woken = %v, want []", body["woken"])
	}
	if crumbs := e.breadcrumbsFor(t, e.authorID); len(crumbs) != 0 {
		t.Fatalf("mid-review remarks must not emit breadcrumbs, got %+v", crumbs)
	}

	// Audience change on a read deck notifies the owner's last live successor;
	// an unchanged value does not.
	readDeck := e.seedDeck(t, "Notes", "read", "ready", "human")
	rid := strconv.FormatInt(readDeck, 10)
	before := len(e.breadcrumbsFor(t, e.authorID))
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+rid+"/audience", map[string]any{"audience": "agents"})
	if code != http.StatusOK {
		t.Fatalf("audience status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 {
		t.Fatalf("audience woken = %v", body["woken"])
	}
	crumbs := e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != before+1 || crumbs[len(crumbs)-1].Session == nil || *crumbs[len(crumbs)-1].Session != e.newSess || len(crumbs[len(crumbs)-1].Line) > domain.BreadcrumbLineMax {
		t.Fatalf("audience breadcrumbs = %+v", crumbs)
	}
	e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+rid+"/audience", map[string]any{"audience": "agents"})
	if got := len(e.breadcrumbsFor(t, e.authorID)); got != before+1 {
		t.Fatalf("breadcrumb count after audience = %d, want %d", got, before+1)
	}

	// Validate on a decide deck reports the tally to the owner and block authors (once per agent).
	before = len(e.breadcrumbsFor(t, e.authorID))
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/feedback", map[string]any{"action": "validate"})
	if code != http.StatusOK {
		t.Fatalf("validate status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("validate woken = %v", body["woken"])
	}
	crumbs = e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != before+1 || !strings.Contains(crumbs[len(crumbs)-1].Line, "finished with") {
		t.Fatalf("validate breadcrumbs = %+v", crumbs)
	}
	if !strings.Contains(crumbs[len(crumbs)-1].Line, "1 kept") {
		t.Fatalf("validate line lacks the tally: %q", crumbs[len(crumbs)-1].Line)
	}
}

func TestWave4AFeedbackSendPublishesThreadWakeup(t *testing.T) {
	e := newWave4aEnv(t)
	review := "to_review"
	deckID := e.seedDeck(t, "Feedback deck", "decide", "ready", "human")
	e.seedBlock(t, deckID, "Option A", &review)
	tid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(deckID, 10)
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/feedback", map[string]any{"action": "send"})
	if code != http.StatusOK {
		t.Fatalf("send status = %d body=%v", code, body)
	}
	if body["message_id"] == nil {
		t.Fatalf("send must post a thread message carrying the wakeup: %v", body)
	}
	if body["resuming"] != true {
		t.Fatalf("send must mark the deck as resuming: %v", body)
	}
	if body["state"] != "open" {
		t.Fatalf("send must keep the deck open: %v", body)
	}
}

// deckFiledFor reports whether the operator's read of the deck is filed.
func (e *wave4aEnv) deckFiledFor(t *testing.T, deckID int64) bool {
	t.Helper()
	var filed bool
	if err := e.pool.QueryRow(context.Background(), `
		SELECT COALESCE(bool_or(filed_at IS NOT NULL), false) FROM deck_reads WHERE user_id = $1 AND deck_id = $2
	`, e.userID, deckID).Scan(&filed); err != nil {
		t.Fatal(err)
	}
	return filed
}

// #123: "Send my feedback" and "Let's discuss in the thread" (both the send action)
// keep the deck open for the human, even one filed before; only "I'm done" files it.
func TestWave4AFeedbackSendKeepsDeckOpenValidateFiles(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	review := "to_review"
	deckID := e.seedDeck(t, "Revision deck", "read", "ready", "human")
	e.seedBlock(t, deckID, "Draft", &review)
	tid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(deckID, 10)
	path := "/api/v3/ui/threads/" + tid + "/decks/" + did + "/feedback"

	code, body := e.do(t, http.MethodPost, path, map[string]any{"action": "send"})
	if code != http.StatusOK {
		t.Fatalf("send status = %d body=%v", code, body)
	}
	if e.deckFiledFor(t, deckID) {
		t.Fatal("send filed the deck")
	}
	// A deck filed earlier comes back open when feedback is sent on it.
	if _, err := e.pool.Exec(ctx, `UPDATE deck_reads SET filed_at = $3, filed_comment = 'read' WHERE user_id = $1 AND deck_id = $2`,
		e.userID, deckID, e.now); err != nil {
		t.Fatal(err)
	}
	if code, body = e.do(t, http.MethodPost, path, map[string]any{"action": "send"}); code != http.StatusOK {
		t.Fatalf("second send status = %d body=%v", code, body)
	}
	if e.deckFiledFor(t, deckID) {
		t.Fatal("send left a previously filed deck filed")
	}

	code, body = e.do(t, http.MethodPost, path, map[string]any{"action": "validate"})
	if code != http.StatusOK {
		t.Fatalf("validate status = %d body=%v", code, body)
	}
	if body["state"] != "filed" || !e.deckFiledFor(t, deckID) {
		t.Fatalf("validate must file the deck: %v", body)
	}
}

type countingReader struct {
	r    io.Reader
	read int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

func TestWave4AStreamedUploadAndCeiling(t *testing.T) {
	e := newWave4aEnv(t)
	ctx := context.Background()
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x42}, 4096)...)

	// Streamed body: the type is sniffed from the header, never trusted from the caller.
	att, err := e.content.UploadAttachment(ctx, e.operator, e.threadID, app.UploadAttachmentInput{
		Name: "shot.png", ContentType: "text/html", Body: bytes.NewReader(png), Size: int64(len(png)), SkipCarrierMessage: true,
	})
	if err != nil {
		t.Fatalf("streamed upload: %v", err)
	}
	if att.ContentType != "image/png" || att.SizeBytes != int64(len(png)) {
		t.Fatalf("attachment = %s %d bytes, want image/png %d", att.ContentType, att.SizeBytes, len(png))
	}
	rc, err := e.content.OpenAttachmentObject(ctx, att)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, png) {
		t.Fatalf("stored payload differs from the streamed one (%d vs %d bytes)", len(got), len(png))
	}

	// A declared size above the ceiling is refused without reading the body.
	src := &countingReader{r: bytes.NewReader(png)}
	_, err = e.content.UploadAttachment(ctx, e.operator, e.threadID, app.UploadAttachmentInput{
		Name: "huge.bin", Body: src, Size: 101 << 20, SkipCarrierMessage: true,
	})
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize declared upload err = %v, want 413 refusal", err)
	}
	if src.read != 0 {
		t.Fatalf("oversize upload consumed %d bytes before refusal", src.read)
	}

	// An empty stream is refused.
	if _, err := e.content.UploadAttachment(ctx, e.operator, e.threadID, app.UploadAttachmentInput{
		Name: "empty.bin", Body: bytes.NewReader(nil), Size: 0, SkipCarrierMessage: true,
	}); err == nil {
		t.Fatal("empty streamed upload must be refused")
	}

	// Raw HTTP body upload goes through the same streaming path.
	req := httptest.NewRequest(http.MethodPost, "/api/v3/ui/threads/"+strconv.FormatInt(e.threadID, 10)+"/attachments?name=raw.png&carrier=false", bytes.NewReader(png))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Cookie", "agora_interface="+e.cookie)
	req.Header.Set("X-Agora-Interface", "1")
	req.Header.Set("Content-Type", "application/octet-stream")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("raw upload status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "image/png") {
		t.Fatalf("raw upload response lacks sniffed type: %s", rec.Body.String())
	}
}

func TestWave4AArchiveDoneWarnsDeckAuthors(t *testing.T) {
	e := newWave4aEnv(t)
	review := "to_review"
	deckID := e.seedDeck(t, "Done deck", "decide", "ready", "human")
	e.seedBlock(t, deckID, "Option A", &review)
	tid, did := strconv.FormatInt(e.threadID, 10), strconv.FormatInt(deckID, 10)

	before := len(e.breadcrumbsFor(t, e.authorID))
	code, body := e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/archive", map[string]any{"done": true})
	if code != http.StatusOK {
		t.Fatalf("archive done status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 1 || woken[0] != "author" {
		t.Fatalf("archive done woken = %v, want [author]", body["woken"])
	}
	crumbs := e.breadcrumbsFor(t, e.authorID)
	if len(crumbs) != before+1 || !strings.Contains(crumbs[len(crumbs)-1].Line, "finished with") ||
		crumbs[len(crumbs)-1].Session == nil || *crumbs[len(crumbs)-1].Session != e.newSess {
		t.Fatalf("archive done breadcrumbs = %+v", crumbs)
	}

	// A plain archive (done=false) wakes nobody through breadcrumbs.
	other := e.seedDeck(t, "Plain archive", "decide", "ready", "human")
	e.seedBlock(t, other, "Option A", &review)
	before = len(e.breadcrumbsFor(t, e.authorID))
	code, body = e.do(t, http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+strconv.FormatInt(other, 10)+"/archive", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("plain archive status = %d body=%v", code, body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 0 || len(e.breadcrumbsFor(t, e.authorID)) != before {
		t.Fatalf("plain archive must not warn: woken=%v", body["woken"])
	}
}
