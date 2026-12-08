package httpapi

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
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/testpg"
)

func TestBuildDeckExcerpt(t *testing.T) {
	t.Run("strips leading markdown headings and collapses whitespace", func(t *testing.T) {
		raw := "  ##   Executive Summary\r\n\r\nFirst   paragraph\twith\nmultiple   lines.\n### Details\n#tag stays"
		got := buildDeckExcerpt(raw)
		want := "Executive Summary First paragraph with multiple lines. Details #tag stays"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("caps at 160 runes on multibyte text with ellipsis", func(t *testing.T) {
		raw := "# En-tête\n\n" + strings.Repeat("Résumé détaillé ", 20)
		got := buildDeckExcerpt(raw)
		if n := utf8.RuneCountInString(got); n > deckPreviewMaxRunes {
			t.Fatalf("expected <= %d runes, got %d (%q)", deckPreviewMaxRunes, n, got)
		}
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("expected ellipsis suffix, got %q", got)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("excerpt is not valid UTF-8: %q", got)
		}
	})

	t.Run("empty or heading-only hashes", func(t *testing.T) {
		if got := buildDeckExcerpt("   \n\t  "); got != "" {
			t.Fatalf("expected empty excerpt for whitespace, got %q", got)
		}
		if got := buildDeckExcerpt("###"); got != "" {
			t.Fatalf("expected empty excerpt for bare hashes, got %q", got)
		}
		if got := buildDeckExcerpt("| --- | --- |\n---"); got != "" {
			t.Fatalf("expected empty excerpt for table separator and rule, got %q", got)
		}
	})

	t.Run("strips tables emphasis links code and blockquotes", func(t *testing.T) {
		raw := "*Prepared from Q3 finance export*\n\n" +
			"> **Note**: check _this_ and __that__ with `snake_case_var` in [the spec](https://example.com).\n\n" +
			"| Vendor | Annual Spend | Status |\n" +
			"| :--- | ---: | :---: |\n" +
			"| **Acme Cloud** | `$42,000` | [Renew](https://example.com/renew) |\n"
		got := buildDeckExcerpt(raw)
		for _, forbidden := range []string{"*", "|", "`", "](", ">"} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("excerpt still contains %q: %q", forbidden, got)
			}
		}
		if !strings.Contains(got, "Prepared from Q3 finance export") {
			t.Fatalf("missing intro text: %q", got)
		}
		if !strings.Contains(got, "Note: check this and that with snake_case_var in the spec.") {
			t.Fatalf("unexpected inline markdown stripping: %q", got)
		}
		if !strings.Contains(got, "Vendor · Annual Spend · Status") {
			t.Fatalf("unexpected table formatting: %q", got)
		}
		if !strings.Contains(got, "Acme Cloud · $42,000 · Renew") {
			t.Fatalf("missing table row content: %q", got)
		}
	})

	t.Run("table cells and inline pipe stripped cleanly", func(t *testing.T) {
		raw := "*Prepared from export* | Vendor | Annual Spend |\n|---|---|\n| CloudCo | $12k |"
		got := buildDeckExcerpt(raw)
		want := "Prepared from export · Vendor · Annual Spend CloudCo · $12k"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func makeTinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestDocumentPreviewsAndAttachmentParentBadges(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	clk := &controllableDeckClock{now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	contentRepo := postgres.NewContentRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	authRepo := postgres.NewAuthRepo(pool)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)

	var userID, machineID, agentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('operator', 'Operator', 'operator@example.test', true)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id)
		VALUES ('dev-box', 'machine', $1)
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ('writer', $1, 'codex', 'agora')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (code, agent_id, role, adapter, wake_mode)
		VALUES ('wrt01', $1, 'author', 'codex', 'push')
		RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, owner_user_id, created_by, state)
		VALUES ('Preview Thread', 'personal', $1, $2, 'open')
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

	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "operator", PlatformAdmin: true}
	agentActor := domain.Actor{Kind: domain.ActorSession, UserID: userID, AgentID: agentID, SessionID: sessionID, SessionCode: "wrt01", AgentName: "writer"}

	var logBuf bytes.Buffer
	rt := &Router{
		deps: Dependencies{
			DB:        pool,
			Content:   contentSvc,
			Messaging: msgSvc,
			EventBus:  bus,
			Clock:     clk,
			Logger:    slog.New(slog.NewTextHandler(&logBuf, nil)),
		},
		mux: http.NewServeMux(),
	}
	rt.registerContentRoutes()
	rt.mux.HandleFunc("GET /api/v3/ui/documents", rt.handleUIListDocumentsParity)
	t.Cleanup(func() {
		if t.Failed() && logBuf.Len() > 0 {
			t.Logf("server logs:\n%s", logBuf.String())
		}
	})

	callJSON := func(method, path string, actor domain.Actor, body any) *httptest.ResponseRecorder {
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

	postBinary := func(path string, actor domain.Actor, contentType string, data []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", contentType)
		req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, actor))
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		return rec
	}

	createDeck := func(title string) int64 {
		rec := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), agentActor, map[string]any{
			"title": title,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create deck %q: status=%d body=%s", title, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return int64(out["id"].(float64))
	}

	depositDeckFile := func(deckID int64, name, ct string, data []byte) (blockID, attID int64) {
		rec := postBinary(fmt.Sprintf("/api/v3/threads/%d/decks/%d/files?name=%s", threadID, deckID, name), agentActor, ct, data)
		if rec.Code != http.StatusCreated {
			t.Fatalf("deposit deck file %q: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if blk, ok := out["block"].(map[string]any); ok {
			blockID = int64(blk["id"].(float64))
			if att, ok := blk["attachment"].(map[string]any); ok {
				if v, ok := att["id"].(float64); ok {
					attID = int64(v)
				}
			}
		}
		if attID == 0 {
			if att, ok := out["attachment"].(map[string]any); ok {
				attID = int64(att["id"].(float64))
			}
		}
		if blockID == 0 || attID == 0 {
			t.Fatalf("unexpected deposit response for %q: %s", name, rec.Body.String())
		}
		return blockID, attID
	}

	pngBytes := makeTinyPNGBytes(t)
	pdfBytes := []byte("%PDF-1.4\n%test\n")

	// Deck A: archived text, section, live text (>160 runes with markdown headings),
	// 7 live images, 1 live PDF, and 1 archived image.
	deckA := createDeck("Visual Report")

	// Add an archived text block first; it must not be used for excerpt.
	recArchText := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckA), agentActor, map[string]any{
		"type":    "text",
		"content": "Archived text that must never appear in excerpt",
	})
	if recArchText.Code != http.StatusCreated {
		t.Fatalf("add archived text block: status=%d body=%s", recArchText.Code, recArchText.Body.String())
	}
	var archTextOut map[string]any
	_ = json.Unmarshal(recArchText.Body.Bytes(), &archTextOut)
	archTextBlockID := int64(archTextOut["id"].(float64))
	if rec := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/archive", threadID, archTextBlockID), agentActor, nil); rec.Code != http.StatusOK {
		t.Fatalf("archive text block: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Add a section block; it must not be used for excerpt or has_text.
	if rec := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckA), agentActor, map[string]any{
		"type":    "section",
		"content": "Section Header",
	}); rec.Code != http.StatusCreated {
		t.Fatalf("add section block: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Add a live text block with leading markdown heading and >160 runes.
	longBody := "# Quarterly   Overview\n\n" + strings.Repeat("Detailed findings with spacing.  ", 8)
	if rec := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckA), agentActor, map[string]any{
		"type":    "text",
		"content": longBody,
	}); rec.Code != http.StatusCreated {
		t.Fatalf("add live text block: status=%d body=%s", rec.Code, rec.Body.String())
	}
	wantExcerptA := buildDeckExcerpt(longBody)

	// Deposit 1 archived image block; must be excluded from preview_attachment_ids and attachment deck_id.
	archImgBlockID, archImgAttID := depositDeckFile(deckA, "archived.png", "image/png", pngBytes)
	if rec := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/archive", threadID, archImgBlockID), agentActor, nil); rec.Code != http.StatusOK {
		t.Fatalf("archive image block: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Deposit 1 PDF and 7 PNGs into Deck A.
	_, pdfAttA := depositDeckFile(deckA, "brief.pdf", "application/pdf", pdfBytes)
	liveImgIDs := make([]int64, 0, 7)
	for i := 1; i <= 7; i++ {
		_, attID := depositDeckFile(deckA, fmt.Sprintf("img%d.png", i), "image/png", pngBytes)
		liveImgIDs = append(liveImgIDs, attID)
	}

	// Deck B: only a PDF file, no text, no images.
	deckB := createDeck("PDF Bundle")
	_, pdfAttB := depositDeckFile(deckB, "specs.pdf", "application/pdf", pdfBytes)

	// Deck C: empty deck (0 blocks).
	deckC := createDeck("Empty Draft")

	// Standalone attachment not linked to any deck.
	recStandalone := postBinary(fmt.Sprintf("/api/v3/threads/%d/attachments?name=standalone.txt", threadID), agentActor, "text/plain", []byte("plain file"))
	if recStandalone.Code != http.StatusCreated {
		t.Fatalf("upload standalone attachment: status=%d body=%s", recStandalone.Code, recStandalone.Body.String())
	}
	var standaloneOut map[string]any
	_ = json.Unmarshal(recStandalone.Body.Bytes(), &standaloneOut)
	standaloneAttID := int64(standaloneOut["attachment"].(map[string]any)["id"].(float64))

	assertPreviewFields := func(endpoint string, items []any) {
		t.Helper()
		byID := make(map[int64]map[string]any, len(items))
		for _, raw := range items {
			m := raw.(map[string]any)
			byID[int64(m["id"].(float64))] = m
		}

		toInt64Slice := func(v any) []int64 {
			arr, ok := v.([]any)
			if !ok {
				t.Fatalf("%s: preview_attachment_ids is not an array: %#v", endpoint, v)
			}
			out := make([]int64, 0, len(arr))
			for _, x := range arr {
				out = append(out, int64(x.(float64)))
			}
			return out
		}

		// Deck A assertions.
		mA, ok := byID[deckA]
		if !ok {
			t.Fatalf("%s: deckA (%d) missing from response", endpoint, deckA)
		}
		gotImgA := toInt64Slice(mA["preview_attachment_ids"])
		if !reflect.DeepEqual(gotImgA, liveImgIDs[:6]) {
			t.Fatalf("%s: deckA preview_attachment_ids = %v, want %v", endpoint, gotImgA, liveImgIDs[:6])
		}
		if gotExcerpt, _ := mA["excerpt"].(string); gotExcerpt != wantExcerptA {
			t.Fatalf("%s: deckA excerpt = %q, want %q", endpoint, gotExcerpt, wantExcerptA)
		}
		if mA["has_images"] != true || mA["has_text"] != true || mA["has_files"] != true {
			t.Fatalf("%s: deckA flags mismatch: has_images=%v has_text=%v has_files=%v",
				endpoint, mA["has_images"], mA["has_text"], mA["has_files"])
		}

		// Deck B assertions.
		mB, ok := byID[deckB]
		if !ok {
			t.Fatalf("%s: deckB (%d) missing from response", endpoint, deckB)
		}
		if gotImgB := toInt64Slice(mB["preview_attachment_ids"]); len(gotImgB) != 0 {
			t.Fatalf("%s: deckB preview_attachment_ids = %v, want []", endpoint, gotImgB)
		}
		if gotExcerpt, _ := mB["excerpt"].(string); gotExcerpt != "" {
			t.Fatalf("%s: deckB excerpt = %q, want empty", endpoint, gotExcerpt)
		}
		if mB["has_images"] != false || mB["has_text"] != false || mB["has_files"] != true {
			t.Fatalf("%s: deckB flags mismatch: has_images=%v has_text=%v has_files=%v",
				endpoint, mB["has_images"], mB["has_text"], mB["has_files"])
		}

		// Deck C assertions.
		mC, ok := byID[deckC]
		if !ok {
			t.Fatalf("%s: deckC (%d) missing from response", endpoint, deckC)
		}
		if gotImgC := toInt64Slice(mC["preview_attachment_ids"]); len(gotImgC) != 0 {
			t.Fatalf("%s: deckC preview_attachment_ids = %v, want []", endpoint, gotImgC)
		}
		if gotExcerpt, _ := mC["excerpt"].(string); gotExcerpt != "" {
			t.Fatalf("%s: deckC excerpt = %q, want empty", endpoint, gotExcerpt)
		}
		if mC["has_images"] != false || mC["has_text"] != false || mC["has_files"] != false {
			t.Fatalf("%s: deckC flags mismatch: has_images=%v has_text=%v has_files=%v",
				endpoint, mC["has_images"], mC["has_text"], mC["has_files"])
		}
	}

	// 1. Verify GET /api/v3/ui/documents.
	recUIDocs := callJSON(http.MethodGet, "/api/v3/ui/documents?view=all", opActor, nil)
	if recUIDocs.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/documents: status=%d body=%s", recUIDocs.Code, recUIDocs.Body.String())
	}
	var uiDocsOut map[string]any
	_ = json.Unmarshal(recUIDocs.Body.Bytes(), &uiDocsOut)
	assertPreviewFields("GET /api/v3/ui/documents", uiDocsOut["items"].([]any))

	// 2. Verify GET /api/v3/threads/{t}/decks and GET /api/v3/ui/threads/{t}/decks.
	for _, path := range []string{
		fmt.Sprintf("/api/v3/threads/%d/decks", threadID),
		fmt.Sprintf("/api/v3/ui/threads/%d/decks", threadID),
	} {
		recDecks := callJSON(http.MethodGet, path, opActor, nil)
		if recDecks.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d body=%s", path, recDecks.Code, recDecks.Body.String())
		}
		var decksOut map[string]any
		_ = json.Unmarshal(recDecks.Body.Bytes(), &decksOut)
		assertPreviewFields("GET "+path, decksOut["items"].([]any))
	}

	// 3. Verify GET /api/v3/threads/{t}/attachments and GET /api/v3/ui/threads/{t}/attachments.
	for _, path := range []string{
		fmt.Sprintf("/api/v3/threads/%d/attachments", threadID),
		fmt.Sprintf("/api/v3/ui/threads/%d/attachments", threadID),
	} {
		recAtts := callJSON(http.MethodGet, path, opActor, nil)
		if recAtts.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d body=%s", path, recAtts.Code, recAtts.Body.String())
		}
		var attsOut map[string]any
		_ = json.Unmarshal(recAtts.Body.Bytes(), &attsOut)
		attByID := make(map[int64]map[string]any)
		for _, raw := range attsOut["items"].([]any) {
			m := raw.(map[string]any)
			attByID[int64(m["id"].(float64))] = m
		}

		// Live attachment in Deck A (both PDF and images) must carry deck_id and document_title.
		for _, attID := range []int64{pdfAttA, liveImgIDs[0], liveImgIDs[6]} {
			m, ok := attByID[attID]
			if !ok {
				t.Fatalf("GET %s: attachment %d missing", path, attID)
			}
			if gotDeckID, ok := m["deck_id"].(float64); !ok || int64(gotDeckID) != deckA {
				t.Fatalf("GET %s: attachment %d deck_id = %#v, want %d", path, attID, m["deck_id"], deckA)
			}
			if gotTitle, _ := m["document_title"].(string); gotTitle != "Visual Report" {
				t.Fatalf("GET %s: attachment %d document_title = %#v, want %q", path, attID, m["document_title"], "Visual Report")
			}
		}

		// Live attachment in Deck B.
		mPdfB := attByID[pdfAttB]
		if gotDeckID, ok := mPdfB["deck_id"].(float64); !ok || int64(gotDeckID) != deckB {
			t.Fatalf("GET %s: attachment %d deck_id = %#v, want %d", path, pdfAttB, mPdfB["deck_id"], deckB)
		}
		if gotTitle, _ := mPdfB["document_title"].(string); gotTitle != "PDF Bundle" {
			t.Fatalf("GET %s: attachment %d document_title = %#v, want %q", path, pdfAttB, mPdfB["document_title"], "PDF Bundle")
		}

		// Archived block's attachment must omit deck_id and document_title.
		if mArch, ok := attByID[archImgAttID]; ok {
			if _, exists := mArch["deck_id"]; exists {
				t.Fatalf("GET %s: archived-block attachment %d must omit deck_id, got %#v", path, archImgAttID, mArch["deck_id"])
			}
			if _, exists := mArch["document_title"]; exists {
				t.Fatalf("GET %s: archived-block attachment %d must omit document_title, got %#v", path, archImgAttID, mArch["document_title"])
			}
		}

		// Standalone attachment must omit deck_id and document_title.
		mStand, ok := attByID[standaloneAttID]
		if !ok {
			t.Fatalf("GET %s: standalone attachment %d missing", path, standaloneAttID)
		}
		if _, exists := mStand["deck_id"]; exists {
			t.Fatalf("GET %s: standalone attachment %d must omit deck_id, got %#v", path, standaloneAttID, mStand["deck_id"])
		}
		if _, exists := mStand["document_title"]; exists {
			t.Fatalf("GET %s: standalone attachment %d must omit document_title, got %#v", path, standaloneAttID, mStand["document_title"])
		}
	}

	// 4. Verify GET /api/v3/threads/{t}/documents and GET /api/v3/ui/threads/{t}/documents
	// consistently populate preview_attachment_ids and excerpt.
	recDepDoc := callJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID), agentActor, map[string]any{
		"title":   "Release Notes",
		"content": "# Summary\n\nUnified **document** previews with `clean` excerpts.",
	})
	if recDepDoc.Code != http.StatusCreated {
		t.Fatalf("POST /documents: status=%d body=%s", recDepDoc.Code, recDepDoc.Body.String())
	}
	var depDocOut map[string]any
	_ = json.Unmarshal(recDepDoc.Body.Bytes(), &depDocOut)
	docID := int64(depDocOut["id"].(float64))

	for _, path := range []string{
		fmt.Sprintf("/api/v3/threads/%d/documents", threadID),
		fmt.Sprintf("/api/v3/ui/threads/%d/documents", threadID),
	} {
		recDocs := callJSON(http.MethodGet, path, opActor, nil)
		if recDocs.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d body=%s", path, recDocs.Code, recDocs.Body.String())
		}
		var docsOut map[string]any
		_ = json.Unmarshal(recDocs.Body.Bytes(), &docsOut)
		var found map[string]any
		for _, raw := range docsOut["items"].([]any) {
			m := raw.(map[string]any)
			if int64(m["id"].(float64)) == docID {
				found = m
				break
			}
		}
		if found == nil {
			t.Fatalf("GET %s: deposited document %d missing", path, docID)
		}
		if _, ok := found["preview_attachment_ids"].([]any); !ok {
			t.Fatalf("GET %s: preview_attachment_ids is not an array: %#v", path, found["preview_attachment_ids"])
		}
		wantExcerpt := "Summary Unified document previews with clean excerpts."
		if gotExcerpt, _ := found["excerpt"].(string); gotExcerpt != wantExcerpt {
			t.Fatalf("GET %s: excerpt = %q, want %q", path, gotExcerpt, wantExcerpt)
		}
		if found["has_text"] != true || found["has_images"] != false || found["has_files"] != false {
			t.Fatalf("GET %s: flags mismatch: has_text=%v has_images=%v has_files=%v",
				path, found["has_text"], found["has_images"], found["has_files"])
		}
	}
}
