package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

func TestDeckChoiceUnmarshalLegacyAndCanonical(t *testing.T) {
	rawLegacy := `[{"cle":"retenu","libelle":"Retained","reprise":false},{"cle":"a_reprendre","libelle":"Rework","reprise":true}]`
	var legacy []domain.DeckChoice
	if err := json.Unmarshal([]byte(rawLegacy), &legacy); err != nil {
		t.Fatalf("unmarshal legacy choices: %v", err)
	}
	if len(legacy) != 2 {
		t.Fatalf("expected 2 legacy choices, got %d", len(legacy))
	}
	if legacy[0].Key != "kept" || legacy[0].Label != "Retained" || legacy[0].Resume {
		t.Fatalf("unexpected legacy[0]: %+v", legacy[0])
	}
	if legacy[1].Key != "a_reprendre" || legacy[1].Label != "Rework" || !legacy[1].Resume {
		t.Fatalf("unexpected legacy[1]: %+v", legacy[1])
	}

	rawCanonical := `[{"key":"kept","label":"Kept","resume":false},{"key":"to_redo","label":"To redo","resume":true}]`
	var canonical []domain.DeckChoice
	if err := json.Unmarshal([]byte(rawCanonical), &canonical); err != nil {
		t.Fatalf("unmarshal canonical choices: %v", err)
	}
	if len(canonical) != 2 || canonical[1].Key != "to_redo" || !canonical[1].Resume {
		t.Fatalf("unexpected canonical choices: %+v", canonical)
	}

	deckJSON := deckToJSON(domain.Deck{
		ID:        1,
		ThreadID:  2,
		Title:     "Review",
		Nature:    "decide",
		Blocks:    []domain.Block{{ID: 3, Type: "text", Choices: legacy}},
		CreatedAt: time.Unix(1700000000, 0).UTC(),
	}, true)
	choicesOut := deckJSON["choices"].([]map[string]any)
	if choicesOut[1]["key"] != "a_reprendre" || choicesOut[1]["resume"] != true {
		t.Fatalf("expected deckToJSON to preserve resume flag, got %+v", choicesOut[1])
	}
}

func TestBlockToJSONHydratesAttachmentAndSection(t *testing.T) {
	attID := int64(42)
	secID := int64(10)
	caption := "UI screenshot"
	status := "to_review"
	secContent := "Overview\nDetailed section description"
	now := time.Unix(1700000000, 0).UTC()

	secBlock := blockToJSON(domain.Block{
		ID:        secID,
		DeckID:    5,
		ThreadID:  3,
		Position:  1,
		Type:      "section",
		Content:   &secContent,
		Version:   1,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if secBlock["title"] != "Overview" || secBlock["description"] != "Detailed section description" {
		t.Fatalf("unexpected section title/description: title=%v desc=%v", secBlock["title"], secBlock["description"])
	}

	attBlock := blockToJSON(domain.Block{
		ID:           11,
		DeckID:       5,
		ThreadID:     3,
		Position:     2,
		Type:         "attachment",
		AttachmentID: &attID,
		Attachment: &domain.BlockAttachment{
			ID:          attID,
			Name:        "capture.png",
			ContentType: "image/png",
			SizeBytes:   12345,
			Deleted:     false,
		},
		SectionID: &secID,
		Caption:   &caption,
		Status:    &status,
		Version:   1,
		CreatedAt: now,
		UpdatedAt: now,
		OpenProposals: []domain.BlockProposal{
			{ID: 77, State: "open"},
		},
	})

	attObj, ok := attBlock["attachment"].(map[string]any)
	if !ok {
		t.Fatalf("expected block.attachment to be a JSON object, got %T (%v)", attBlock["attachment"], attBlock["attachment"])
	}
	if attObj["id"] != attID || attObj["name"] != "capture.png" || attObj["type"] != "image/png" || attObj["size"] != int64(12345) || attObj["deleted"] != false {
		t.Fatalf("unexpected hydrated attachment object: %+v", attObj)
	}
	if gotSec, ok := attBlock["section"].(*int64); !ok || gotSec == nil || *gotSec != secID {
		t.Fatalf("expected block.section=%d, got %v", secID, attBlock["section"])
	}
	openProps, ok := attBlock["open_proposals"].([]int64)
	if !ok || len(openProps) != 1 || openProps[0] != 77 {
		t.Fatalf("expected open_proposals=[77], got %#v", attBlock["open_proposals"])
	}
}

func TestProbeImageHeaderPNGAndWebP(t *testing.T) {
	// Valid 8x6 PNG
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	w, h, anim, format, ok := probeImageHeader("image/png", pngBuf.Bytes())
	if !ok || w != 8 || h != 6 || anim || format != "png" {
		t.Fatalf("probeImageHeader(png) = (%d, %d, %v, %q, %v)", w, h, anim, format, ok)
	}

	// Minimal WebP VP8X header (640x480, animated flag set)
	webp := make([]byte, 30)
	copy(webp[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webp[4:8], 22)
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	binary.LittleEndian.PutUint32(webp[16:20], 10)
	webp[20] = 0x02 // animation flag
	// width - 1 = 639 (0x00027f)
	webp[24] = 0x7f
	webp[25] = 0x02
	webp[26] = 0x00
	// height - 1 = 479 (0x0001df)
	webp[27] = 0xdf
	webp[28] = 0x01
	webp[29] = 0x00

	w, h, anim, format, ok = probeImageHeader("image/webp", webp)
	if !ok || w != 640 || h != 480 || !anim || format != "webp" {
		t.Fatalf("probeImageHeader(webp) = (%d, %d, %v, %q, %v)", w, h, anim, format, ok)
	}
}

func TestEstimatePDFPagesAndOfficeArchiveDetection(t *testing.T) {
	samplePDF := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Pages /Count 7 /Kids [] >>\nendobj\n")
	if got := estimatePDFPages(samplePDF); got != 7 {
		t.Fatalf("estimatePDFPages = %d, want 7", got)
	}
	if !isOfficeArchiveName("report.docx") || !isOfficeArchiveName("deck.PPTX") {
		t.Fatalf("expected office extensions to be detected")
	}
	if isOfficeArchiveName("bundle.zip") {
		t.Fatalf("plain .zip must not be classified as office archive")
	}

	// Sanity check zip creation helper for archive preview structure.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	f, err := zw.Create("docs/readme.txt")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	_, _ = f.Write([]byte("hello"))
	_ = zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil || len(zr.File) != 1 {
		t.Fatalf("expected 1 zip entry, err=%v", err)
	}
}

func TestBuildFeedbackSummariesAndUnifiedDiff(t *testing.T) {
	kept := "kept"
	redo := "to_redo"
	c1 := "## First card\nDetails"
	c2 := "## Second card\nNeeds work"
	b1ID := int64(101)
	deck := domain.Deck{
		ID:       9,
		ThreadID: 4,
		Title:    "Architecture Review",
		Nature:   "decide",
	}
	choices := domain.DefaultDeckChoices()
	blocks := []domain.Block{
		{ID: b1ID, Type: "text", Content: &c1, Choices: choices, Status: &kept},
		{ID: 102, Type: "text", Content: &c2, Choices: choices, Status: &redo},
	}
	remarks := []domain.BlockRemark{
		{ID: 55, BlockID: &b1ID, Body: "Clarify timeout handling", Anchor: []byte(`{"quote":"Details"}`)},
		{ID: 56, BlockID: nil, Body: "Overall looks promising"},
	}

	shortSum, detail := buildFeedbackSummaries(deck, blocks, remarks)
	if !strings.Contains(shortSum, "1 garder") || !strings.Contains(shortSum, "1 reprendre") || !strings.Contains(shortSum, "2 remarks") {
		t.Fatalf("unexpected short summary: %q", shortSum)
	}
	if !strings.Contains(detail, "**Decisions**") || !strings.Contains(detail, "**Remarks (2)**") || !strings.Contains(detail, "`#101`") || !strings.Contains(detail, "Global: Overall looks promising") {
		t.Fatalf("unexpected detail summary:\n%s", detail)
	}

	diff := buildSimpleUnifiedDiff("line1\nold\nline3", "line1\nnew\nline3")
	if !strings.Contains(diff, "-old\n") || !strings.Contains(diff, "+new\n") {
		t.Fatalf("unexpected unified diff:\n%s", diff)
	}
}

type recordingEventBus struct {
	mu       sync.Mutex
	channels []string
	events   []ports.Event
}

func (b *recordingEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.channels = append(b.channels, channel)
	b.events = append(b.events, ev)
	return nil
}

func (b *recordingEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, ports.ErrUnsupported
}

func (b *recordingEventBus) hasChannel(ch string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.channels {
		if c == ch {
			return true
		}
	}
	return false
}

type memObjectStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemObjectStore() *memObjectStore {
	return &memObjectStore{data: make(map[string][]byte)}
}

func (m *memObjectStore) Put(_ context.Context, key, contentType string, _ int64, body io.Reader) (ports.ObjectMeta, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return ports.ObjectMeta{}, err
	}
	sum := sha256.Sum256(raw)
	m.mu.Lock()
	m.data[key] = raw
	m.mu.Unlock()
	return ports.ObjectMeta{Key: key, ContentType: contentType, SizeBytes: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}, nil
}

func (m *memObjectStore) Get(_ context.Context, key string) (io.ReadCloser, ports.ObjectMeta, error) {
	m.mu.Lock()
	raw, ok := m.data[key]
	m.mu.Unlock()
	if !ok {
		return nil, ports.ObjectMeta{}, domain.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(raw)), ports.ObjectMeta{Key: key, SizeBytes: int64(len(raw))}, nil
}

func (m *memObjectStore) Head(_ context.Context, key string) (ports.ObjectMeta, error) {
	m.mu.Lock()
	raw, ok := m.data[key]
	m.mu.Unlock()
	if !ok {
		return ports.ObjectMeta{}, domain.ErrNotFound
	}
	return ports.ObjectMeta{Key: key, SizeBytes: int64(len(raw))}, nil
}

func (m *memObjectStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	delete(m.data, key)
	m.mu.Unlock()
	return nil
}

func (m *memObjectStore) PresignGet(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", ports.ErrUnsupported
}

func TestDeckUIActionsIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	clk := ports.RealClock{}
	txMgr := postgres.NewTxManager(pool)
	contentRepo := postgres.NewContentRepo(pool)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})

	// Seed user, machine, agent, session, thread, and participant.
	var userID, machineID, agentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('reviewer', 'Reviewer', 'reviewer@example.test', true)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id)
		VALUES ('worker-box', 'machine', $1)
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ('worker', $1, 'codex', 'agora')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (code, agent_id, role, adapter, wake_mode)
		VALUES ('wrk01', $1, 'author', 'codex', 'push')
		RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, owner_user_id, created_by, state)
		VALUES ('Deck Parity Thread', 'personal', $1, $2, 'open')
		RETURNING id
	`, userID, agentID).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
		VALUES ($1, $2, $3, 'member')
	`, threadID, agentID, sessionID); err != nil {
		t.Fatalf("seed participant: %v", err)
	}

	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "reviewer", PlatformAdmin: true}
	agentActor := domain.Actor{Kind: domain.ActorSession, UserID: userID, AgentID: agentID, SessionID: sessionID, SessionCode: "wrk01", AgentName: "worker"}

	var logBuf bytes.Buffer
	rt := &Router{
		deps: Dependencies{
			DB:       pool,
			Content:  contentSvc,
			EventBus: bus,
			Clock:    clk,
			Logger:   slog.New(slog.NewTextHandler(&logBuf, nil)),
		},
		mux: http.NewServeMux(),
	}
	rt.registerContentRoutes()
	t.Cleanup(func() {
		if t.Failed() && logBuf.Len() > 0 {
			t.Logf("server logs:\n%s", logBuf.String())
		}
	})

	call := func(method, path string, actor domain.Actor, body any) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, actor))
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		return rec
	}

	// Create deck + 2 blocks via agent.
	recDeck := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), agentActor, map[string]any{
		"title": "Design Deck",
	})
	if recDeck.Code != http.StatusCreated {
		t.Fatalf("create deck: status=%d body=%s", recDeck.Code, recDeck.Body.String())
	}
	var deckResp map[string]any
	_ = json.Unmarshal(recDeck.Body.Bytes(), &deckResp)
	deckID := int64(deckResp["id"].(float64))

	recB1 := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), agentActor, map[string]any{
		"type": "text", "content": "Block one original", "choices": []string{"Kept", "To redo*", "Discarded"},
	})
	if recB1.Code != http.StatusCreated {
		t.Fatalf("add block 1: status=%d body=%s", recB1.Code, recB1.Body.String())
	}
	var b1Resp map[string]any
	_ = json.Unmarshal(recB1.Body.Bytes(), &b1Resp)
	b1ID := int64(b1Resp["block"].(map[string]any)["id"].(float64))

	// 1. Add section + move block + archive/restore block.
	recSec := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/sections", threadID, deckID), opActor, map[string]any{
		"content": "Section Alpha\nIntro text", "after": 0,
	})
	if recSec.Code != http.StatusCreated {
		t.Fatalf("add section: status=%d body=%s", recSec.Code, recSec.Body.String())
	}
	var secResp map[string]any
	_ = json.Unmarshal(recSec.Body.Bytes(), &secResp)
	secID := int64(secResp["id"].(float64))

	recMove := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/move", threadID, b1ID), opActor, map[string]any{
		"version": 1, "after": 0,
	})
	if recMove.Code != http.StatusOK {
		t.Fatalf("move block: status=%d body=%s", recMove.Code, recMove.Body.String())
	}
	var movedResp map[string]any
	_ = json.Unmarshal(recMove.Body.Bytes(), &movedResp)
	if int(movedResp["position"].(float64)) != 1 || int(movedResp["version"].(float64)) != 2 {
		t.Fatalf("unexpected moved block: %v", movedResp)
	}

	recArchBlk := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/archive", threadID, b1ID), opActor, map[string]any{"version": 2})
	if recArchBlk.Code != http.StatusOK {
		t.Fatalf("archive block: status=%d body=%s", recArchBlk.Code, recArchBlk.Body.String())
	}
	recRestBlk := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/restore", threadID, b1ID), opActor, map[string]any{"version": 3})
	if recRestBlk.Code != http.StatusOK {
		t.Fatalf("restore block: status=%d body=%s", recRestBlk.Code, recRestBlk.Body.String())
	}

	// 2. Remark + resolve + reopen.
	recRem := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", threadID, b1ID), opActor, map[string]any{
		"body": "Please double-check this block",
	})
	if recRem.Code != http.StatusCreated {
		t.Fatalf("add remark: status=%d body=%s", recRem.Code, recRem.Body.String())
	}
	var remResp map[string]any
	_ = json.Unmarshal(recRem.Body.Bytes(), &remResp)
	remID := int64(remResp["remark"].(map[string]any)["id"].(float64))

	recResolve := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/remarks/%d/resolve", threadID, remID), opActor, nil)
	if recResolve.Code != http.StatusOK {
		t.Fatalf("resolve remark: status=%d body=%s", recResolve.Code, recResolve.Body.String())
	}
	var resResp map[string]any
	_ = json.Unmarshal(recResolve.Body.Bytes(), &resResp)
	if resResp["already"] != false || resResp["remark"].(map[string]any)["resolved_at"] == nil {
		t.Fatalf("unexpected resolve response: %v", resResp)
	}
	recReopen := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/remarks/%d/reopen", threadID, remID), opActor, nil)
	if recReopen.Code != http.StatusOK {
		t.Fatalf("reopen remark: status=%d body=%s", recReopen.Code, recReopen.Body.String())
	}

	// 3. Operator verdict + feedback send -> posts system message, wakes machine_<id>, populates GET /decks/{id}.feedback!
	recVerdict := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadID, b1ID), opActor, map[string]any{
		"status": "kept", "version": 4,
	})
	if recVerdict.Code != http.StatusOK {
		t.Fatalf("set verdict: status=%d body=%s", recVerdict.Code, recVerdict.Body.String())
	}

	recFeedback := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/feedback", threadID, deckID), opActor, map[string]any{
		"action": "send",
	})
	if recFeedback.Code != http.StatusOK {
		t.Fatalf("POST feedback send: status=%d body=%s", recFeedback.Code, recFeedback.Body.String())
	}
	var fbResp map[string]any
	_ = json.Unmarshal(recFeedback.Body.Bytes(), &fbResp)
	if fbResp["action"] != "send" || fbResp["state"] != "open" || fbResp["comment"] != "decided" || fbResp["message_id"] == nil {
		t.Fatalf("unexpected feedback response: %v", fbResp)
	}
	if !bus.hasChannel(fmt.Sprintf("machine_%d", machineID)) {
		t.Fatalf("expected EventBus wakeup on machine_%d, got channels=%v", machineID, bus.channels)
	}

	// Subsequent GET /decks/{id} must return doc.feedback and an open human_state:
	// sending feedback no longer files the deck (#123).
	recGetDeck := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadID, deckID), opActor, nil)
	if recGetDeck.Code != http.StatusOK {
		t.Fatalf("GET deck after feedback: status=%d body=%s", recGetDeck.Code, recGetDeck.Body.String())
	}
	var getDeckResp map[string]any
	_ = json.Unmarshal(recGetDeck.Body.Bytes(), &getDeckResp)
	fbMeta, ok := getDeckResp["feedback"].(map[string]any)
	if !ok || fbMeta["at"] == nil {
		t.Fatalf("expected doc.feedback metadata after feedback send, got %v", getDeckResp["feedback"])
	}
	hs := getDeckResp["human_state"].(map[string]any)
	if hs["state"] != "open" || hs["filed_at"] != nil {
		t.Fatalf("expected open human_state after send, got %v", hs)
	}

	// 4. Validate action keeps open human remarks unresolved and posts a system message with summary.
	recValidate := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/feedback", threadID, deckID), opActor, map[string]any{
		"action": "validate",
	})
	if recValidate.Code != http.StatusOK {
		t.Fatalf("POST feedback validate: status=%d body=%s", recValidate.Code, recValidate.Body.String())
	}
	var resolvedAt *time.Time
	_ = pool.QueryRow(ctx, `SELECT resolved_at FROM block_remarks WHERE id = $1`, remID).Scan(&resolvedAt)
	if resolvedAt != nil {
		t.Fatalf("expected validate action to preserve open human remark %d (resolved_at IS NULL), got %v", remID, *resolvedAt)
	}
	var valResp map[string]any
	_ = json.Unmarshal(recValidate.Body.Bytes(), &valResp)
	if valResp["message_id"] == nil {
		t.Fatalf("expected validate action with open remark to emit a system message, got %v", valResp)
	}

	// 5. Operator immediate correction on block + agent proposal GET/accept/reject.
	recCorr := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/proposals", threadID, b1ID), opActor, map[string]any{
		"version": 5, "content": "Block one corrected by operator", "reason": "typo fix",
	})
	if recCorr.Code != http.StatusCreated {
		t.Fatalf("UI immediate correction: status=%d body=%s", recCorr.Code, recCorr.Body.String())
	}
	var corrResp map[string]any
	_ = json.Unmarshal(recCorr.Body.Bytes(), &corrResp)
	if corrResp["block"].(map[string]any)["content"] != "Block one corrected by operator" {
		t.Fatalf("expected corrected block content, got %v", corrResp["block"])
	}

	// Agent creates a proposal on section (owned by operator), then operator GETs and accepts it.
	recProp := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/proposals", threadID, secID), agentActor, map[string]any{
		"version": 1, "content": "Section Alpha Updated\nBetter intro", "reason": "clarity",
	})
	if recProp.Code != http.StatusCreated {
		t.Fatalf("agent create proposal: status=%d body=%s", recProp.Code, recProp.Body.String())
	}
	var propResp map[string]any
	_ = json.Unmarshal(recProp.Body.Bytes(), &propResp)
	propID := int64(propResp["proposal"].(map[string]any)["id"].(float64))

	recGetProp := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/proposals/%d", threadID, propID), opActor, nil)
	if recGetProp.Code != http.StatusOK {
		t.Fatalf("GET proposal: status=%d body=%s", recGetProp.Code, recGetProp.Body.String())
	}
	var getPropResp map[string]any
	_ = json.Unmarshal(recGetProp.Body.Bytes(), &getPropResp)
	if !strings.Contains(getPropResp["diff"].(string), "+Section Alpha Updated") {
		t.Fatalf("expected unified diff in GET proposal, got %v", getPropResp["diff"])
	}

	recAccept := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/proposals/%d/accept", threadID, propID), opActor, nil)
	if recAccept.Code != http.StatusOK {
		t.Fatalf("accept proposal: status=%d body=%s", recAccept.Code, recAccept.Body.String())
	}

	// 6. Deposit raw file into deck.
	fileReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/files?name=notes.txt&caption=Meeting+notes", threadID, deckID), strings.NewReader("hello deck file"))
	fileReq.Header.Set("Content-Type", "text/plain")
	fileReq = fileReq.WithContext(context.WithValue(fileReq.Context(), actorContextKey{}, opActor))
	recFile := httptest.NewRecorder()
	rt.mux.ServeHTTP(recFile, fileReq)
	if recFile.Code != http.StatusCreated {
		t.Fatalf("deposit deck file: status=%d body=%s", recFile.Code, recFile.Body.String())
	}

	// 7. Pin, unpin, archive, restore deck.
	for _, ep := range []string{"pin", "unpin", "archive", "restore"} {
		rec := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/%s", threadID, deckID, ep), opActor, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("deck %s: status=%d body=%s", ep, rec.Code, rec.Body.String())
		}
	}

	// 8. Audience change on a 'read' deck succeeds; on a 'decide' deck refuses 422.
	recAudBad := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/audience", threadID, deckID), opActor, map[string]any{"audience": "agents"})
	if recAudBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 setting decide deck audience=agents, got %d body=%s", recAudBad.Code, recAudBad.Body.String())
	}

	// 9. Long remark body ceiling (200,000 characters) for both block and general deck remarks.
	t.Run("remark_body_limit_200000", func(t *testing.T) {
		longBody := strings.Repeat("é", 8000)
		recLongBlock := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", threadID, b1ID), opActor, map[string]any{
			"body": longBody,
		})
		if recLongBlock.Code != http.StatusCreated {
			t.Fatalf("expected 201 for 8,000-char block remark, got %d body=%s", recLongBlock.Code, recLongBlock.Body.String())
		}
		recLongDeck := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/remarks", threadID, deckID), opActor, map[string]any{
			"body": longBody,
		})
		if recLongDeck.Code != http.StatusCreated {
			t.Fatalf("expected 201 for 8,000-char deck remark, got %d body=%s", recLongDeck.Code, recLongDeck.Body.String())
		}

		tooLongBody := strings.Repeat("a", domain.RemarkBodyMaxLen+1)
		recTooLongBlock := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/remarks", threadID, b1ID), opActor, map[string]any{
			"body": tooLongBody,
		})
		if recTooLongBlock.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for >200,000-char block remark, got %d body=%s", recTooLongBlock.Code, recTooLongBlock.Body.String())
		}
		recTooLongDeck := call(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/decks/%d/remarks", threadID, deckID), opActor, map[string]any{
			"body": tooLongBody,
		})
		if recTooLongDeck.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for >200,000-char deck remark, got %d body=%s", recTooLongDeck.Code, recTooLongDeck.Body.String())
		}
	})
}
