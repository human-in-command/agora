package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
)

type mutableTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *mutableTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *mutableTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func makeSamplePNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeSampleWebPBytes() []byte {
	webp := make([]byte, 30)
	copy(webp[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webp[4:8], 22)
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	binary.LittleEndian.PutUint32(webp[16:20], 10)
	webp[20] = 0x00
	// width - 1 = 31, height - 1 = 23
	webp[24] = 31
	webp[27] = 23
	return webp
}

func makeSamplePDFBytes() []byte {
	return []byte("%PDF-1.4\n1 0 obj\n<< /Type /Pages /Count 2 /Kids [] >>\nendobj\n")
}

func TestAttachmentMIMEDetectionUnit(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "capture.png", raw: "application/octet-stream", want: "image/png"},
		{name: "banner.webp", raw: "application/octet-stream", want: "image/webp"},
		{name: "report.pdf", raw: "application/octet-stream", want: "application/pdf"},
		{name: "UPPER.PNG", raw: "application/octet-stream; charset=binary", want: "image/png"},
		{name: "doc.PDF", raw: "", want: "application/pdf"},
	}

	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		if got := resolveAttachmentContentType(tc.name, tc.raw, nil); got != tc.want {
			t.Errorf("resolveAttachmentContentType(%q, %q) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}

		attJSON := attachmentToJSON(domain.Attachment{
			ID:          1,
			ThreadID:    2,
			Name:        tc.name,
			ContentType: tc.raw,
			SizeBytes:   128,
			CreatedAt:   now,
		})
		if attJSON["content_type"] != tc.want || attJSON["type"] != tc.want {
			t.Errorf("attachmentToJSON(%q, %q) = (content_type=%v, type=%v), want %q",
				tc.name, tc.raw, attJSON["content_type"], attJSON["type"], tc.want)
		}

		attID := int64(1)
		blkJSON := blockToJSON(domain.Block{
			ID:           10,
			DeckID:       5,
			ThreadID:     2,
			Type:         "attachment",
			AttachmentID: &attID,
			Attachment: &domain.BlockAttachment{
				ID:          attID,
				Name:        tc.name,
				ContentType: tc.raw,
				SizeBytes:   128,
			},
			Version:   1,
			CreatedAt: now,
			UpdatedAt: now,
		})
		attObj, ok := blkJSON["attachment"].(map[string]any)
		if !ok {
			t.Fatalf("blockToJSON(%q): expected attachment map, got %T", tc.name, blkJSON["attachment"])
		}
		if attObj["type"] != tc.want {
			t.Errorf("blockToJSON(%q, %q) attachment.type = %v, want %q", tc.name, tc.raw, attObj["type"], tc.want)
		}
	}
}

func TestReactionAliasResolutionUnit(t *testing.T) {
	cases := map[string]string{
		"d-accord":  "👍",
		"D-ACCORD":  "👍",
		"bien-joue": "🎉",
		"merci":     "🙏",
		"vas-y":     "🚀",
		"🔥":         "🔥",
	}
	for raw, want := range cases {
		if got := resolveReactionAlias(raw); got != want {
			t.Errorf("resolveReactionAlias(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDeckChoiceBareStringAndMixedUnmarshal(t *testing.T) {
	raw := `["Yes", {"label": "No", "resume": true}]`
	var choices []domain.DeckChoice
	if err := json.Unmarshal([]byte(raw), &choices); err != nil {
		t.Fatalf("unmarshal mixed choices: %v", err)
	}
	if len(choices) != 2 {
		t.Fatalf("expected 2 choices, got %d", len(choices))
	}
	if choices[0].Key != "yes" || choices[0].Label != "Yes" || choices[0].Resume {
		t.Fatalf("unexpected choices[0]: %+v", choices[0])
	}
	if choices[1].Key != "no" || choices[1].Label != "No" || !choices[1].Resume {
		t.Fatalf("unexpected choices[1]: %+v", choices[1])
	}
}

func TestPostCutoverNonRegIntegration(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping post-cutover integration test: docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping post-cutover integration test: docker daemon unavailable: %v", err)
	}

	const pgPass = "agora_nonreg_pass"
	pgOut, err := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+pgPass,
		"-e", "POSTGRES_DB=agora_nonreg",
		"postgres:17-alpine",
		"-c", "fsync=off", "-c", "synchronous_commit=off",
	).CombinedOutput()
	if err != nil {
		t.Skipf("failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(pgOut)))
	}
	pgContainer := strings.TrimSpace(string(pgOut))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", pgContainer).Run() })

	pgPortOut, err := exec.Command("docker", "port", pgContainer, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port postgres: %v", err)
	}
	_, pgPort, err := net.SplitHostPort(strings.TrimSpace(strings.Split(string(pgPortOut), "\n")[0]))
	if err != nil {
		t.Fatalf("parse postgres port: %v", err)
	}
	dsn := fmt.Sprintf("postgres://agora:%s@127.0.0.1:%s/agora_nonreg?sslmode=disable", pgPass, pgPort)

	ctx := context.Background()
	var pool *pgxpool.Pool
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		p, pErr := postgres.NewPool(ctx, dsn)
		if pErr == nil {
			pool = p
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres container did not become ready in time")
	}
	t.Cleanup(pool.Close)

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate: %v", err)
	}

	clk := &mutableTestClock{now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)

	// Seed baseline user, machine, agent, session, and thread.
	var userID, machineID, agentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, auto_successor, auto_successor_threshold)
		VALUES ('operator', 'Operator', 'operator@example.test', true, true, 200000)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id)
		VALUES ('build-host', 'machine', $1)
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ('builder', $1, 'claude-code', 'workspace')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (code, agent_id, role, adapter, wake_mode, cwd)
		VALUES ('bld01', $1, NULL, 'claude-code', 'push', '/srv/workspace')
		RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, owner_user_id, created_by, state)
		VALUES ('Non-Regression Thread', 'personal', $1, $2, 'open')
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

	opActor := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        userID,
		UserLogin:     "operator",
		PlatformAdmin: true,
	}
	agentActor := domain.Actor{
		Kind:        domain.ActorSession,
		UserID:      userID,
		AgentID:     agentID,
		SessionID:   sessionID,
		SessionCode: "bld01",
		AgentName:   "builder",
	}
	machineActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      userID,
		MachineID:   machineID,
		MachineName: "build-host",
	}

	var logBuf bytes.Buffer
	rt := &Router{
		deps: Dependencies{
			DB:            pool,
			Messaging:     msgSvc,
			Content:       contentSvc,
			Orchestration: orchSvc,
			Ephemeral:     ephemeral,
			EventBus:      bus,
			Clock:         clk,
			Logger:        slog.New(slog.NewTextHandler(&logBuf, nil)),
		},
		mux: http.NewServeMux(),
	}
	rt.registerMessagingRoutes()
	rt.registerContentRoutes()
	rt.registerOrchestrationRoutes()
	t.Cleanup(func() {
		if t.Failed() && logBuf.Len() > 0 {
			t.Logf("server logs:\n%s", logBuf.String())
		}
	})

	doReq := func(actor domain.Actor, method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, body)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, actor))
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		return rec
	}

	doJSON := func(actor domain.Actor, method, target string, payload any) (int, map[string]any) {
		t.Helper()
		var body io.Reader
		ct := ""
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			body = bytes.NewReader(raw)
			ct = "application/json"
		}
		rec := doReq(actor, method, target, body, ct)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	t.Run("attachment_mime_detection", func(t *testing.T) {
		uploadOctetStream := func(filename string, payload []byte) (int64, map[string]any) {
			t.Helper()
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
			h.Set("Content-Type", "application/octet-stream")
			part, err := mw.CreatePart(h)
			if err != nil {
				t.Fatalf("create multipart part: %v", err)
			}
			if _, err := part.Write(payload); err != nil {
				t.Fatalf("write multipart payload: %v", err)
			}
			if err := mw.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}

			rec := doReq(
				agentActor,
				http.MethodPost,
				fmt.Sprintf("/api/v3/threads/%d/attachments", threadID),
				&buf,
				mw.FormDataContentType(),
			)
			if rec.Code != http.StatusCreated {
				t.Fatalf("upload %s: status=%d body=%s", filename, rec.Code, rec.Body.String())
			}
			var resp map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode upload %s response: %v", filename, err)
			}
			attObj, ok := resp["attachment"].(map[string]any)
			if !ok {
				t.Fatalf("upload %s: missing attachment object in %v", filename, resp)
			}
			attID := int64(attObj["id"].(float64))
			return attID, attObj
		}

		samples := []struct {
			filename string
			data     []byte
			wantMIME string
			isImage  bool
		}{
			{filename: "diagram.png", data: makeSamplePNGBytes(t), wantMIME: "image/png", isImage: true},
			{filename: "preview.webp", data: makeSampleWebPBytes(), wantMIME: "image/webp", isImage: true},
			{filename: "spec.pdf", data: makeSamplePDFBytes(), wantMIME: "application/pdf", isImage: false},
		}

		uploadedIDs := make(map[string]int64, len(samples))
		for _, s := range samples {
			attID, attObj := uploadOctetStream(s.filename, s.data)
			uploadedIDs[s.filename] = attID
			if attObj["content_type"] != s.wantMIME || attObj["type"] != s.wantMIME {
				t.Fatalf("upload %s: got content_type=%v type=%v, want %q",
					s.filename, attObj["content_type"], attObj["type"], s.wantMIME)
			}
		}

		// Simulate pre-existing rows stored as application/octet-stream to verify read-path fallback.
		for _, attID := range uploadedIDs {
			if _, err := pool.Exec(ctx, `UPDATE attachments SET content_type = 'application/octet-stream' WHERE id = $1`, attID); err != nil {
				t.Fatalf("force legacy octet-stream on attachment %d: %v", attID, err)
			}
		}

		// Verify attachmentToJSON via list endpoint.
		listCode, listOut := doJSON(opActor, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments", threadID), nil)
		if listCode != http.StatusOK {
			t.Fatalf("list attachments: status=%d body=%v", listCode, listOut)
		}
		listedByName := make(map[string]string)
		for _, rawItem := range listOut["items"].([]any) {
			item := rawItem.(map[string]any)
			listedByName[item["name"].(string)] = item["content_type"].(string)
		}
		for _, s := range samples {
			if got := listedByName[s.filename]; got != s.wantMIME {
				t.Fatalf("list attachmentToJSON(%s): content_type=%q, want %q", s.filename, got, s.wantMIME)
			}
		}

		// Verify blockToJSON via deck + attachment block.
		dkCode, dkOut := doJSON(agentActor, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
			"title":  "MIME Block Check",
			"nature": "read",
		})
		if dkCode != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%v", dkCode, dkOut)
		}
		deckID := int64(dkOut["id"].(float64))
		blkCode, blkOut := doJSON(agentActor, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
			"type":       "attachment",
			"attachment": uploadedIDs["diagram.png"],
		})
		if blkCode != http.StatusCreated {
			t.Fatalf("create attachment block: status=%d body=%v", blkCode, blkOut)
		}
		blkObj := blkOut["block"].(map[string]any)
		blkAtt := blkObj["attachment"].(map[string]any)
		if blkAtt["type"] != "image/png" {
			t.Fatalf("blockToJSON attachment.type = %v, want image/png", blkAtt["type"])
		}

		// Verify downloadAttachmentForRequest, HTTP download, preview, and thumbnail.
		for _, s := range samples {
			attID := uploadedIDs[s.filename]
			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadID, attID), nil)
			req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, opActor))
			att, rc, err := rt.downloadAttachmentForRequest(req, opActor, threadID, attID)
			if err != nil {
				t.Fatalf("downloadAttachmentForRequest(%s): %v", s.filename, err)
			}
			_ = rc.Close()
			if att.ContentType != s.wantMIME {
				t.Fatalf("downloadAttachmentForRequest(%s) ContentType = %q, want %q", s.filename, att.ContentType, s.wantMIME)
			}

			dlRec := doReq(opActor, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadID, attID), nil, "")
			if dlRec.Code != http.StatusOK {
				t.Fatalf("download %s: status=%d body=%s", s.filename, dlRec.Code, dlRec.Body.String())
			}
			if gotCT := dlRec.Header().Get("Content-Type"); !strings.HasPrefix(gotCT, s.wantMIME) {
				t.Fatalf("download %s Content-Type = %q, want prefix %q", s.filename, gotCT, s.wantMIME)
			}

			prevCode, prevOut := doJSON(opActor, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d/preview", threadID, attID), nil)
			if prevCode != http.StatusOK {
				t.Fatalf("preview %s: status=%d body=%v", s.filename, prevCode, prevOut)
			}
			if prevOut["content_type"] != s.wantMIME || prevOut["state"] != "ready" {
				t.Fatalf("preview %s: got state=%v content_type=%v, want ready / %q",
					s.filename, prevOut["state"], prevOut["content_type"], s.wantMIME)
			}

			if s.isImage {
				thumbRec := doReq(opActor, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d/thumbnail?size=s", threadID, attID), nil, "")
				if thumbRec.Code != http.StatusOK {
					t.Fatalf("thumbnail %s: status=%d body=%s", s.filename, thumbRec.Code, thumbRec.Body.String())
				}
				if gotCT := thumbRec.Header().Get("Content-Type"); !strings.HasPrefix(gotCT, "image/") {
					t.Fatalf("thumbnail %s Content-Type = %q, want image/*", s.filename, gotCT)
				}
			}
		}
	})

	t.Run("reaction_aliases", func(t *testing.T) {
		msgCode, msgOut := doJSON(agentActor, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
			"content": "Testing reaction aliases.",
		})
		if msgCode != http.StatusCreated {
			t.Fatalf("post message: status=%d body=%v", msgCode, msgOut)
		}
		msgObj := msgOut["message"].(map[string]any)
		msgID := int64(msgObj["id"].(float64))

		aliasTests := []struct {
			slug  string
			emoji string
		}{
			{slug: "d-accord", emoji: "👍"},
			{slug: "bien-joue", emoji: "🎉"},
			{slug: "merci", emoji: "🙏"},
			{slug: "vas-y", emoji: "🚀"},
		}
		for _, tc := range aliasTests {
			code, out := doJSON(
				opActor,
				http.MethodPut,
				fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions/%s", threadID, msgID, tc.slug),
				nil,
			)
			if code != http.StatusOK {
				t.Fatalf("PUT reaction %s: status=%d body=%v", tc.slug, code, out)
			}
			if out["emoji"] != tc.emoji {
				t.Fatalf("PUT reaction %s: response emoji=%v, want %q", tc.slug, out["emoji"], tc.emoji)
			}
		}

		// Verify stored emojis in PostgreSQL.
		rows, err := pool.Query(ctx, `SELECT emoji FROM reactions WHERE message_id = $1 ORDER BY emoji`, msgID)
		if err != nil {
			t.Fatalf("query reactions: %v", err)
		}
		var stored []string
		for rows.Next() {
			var em string
			if err := rows.Scan(&em); err != nil {
				t.Fatalf("scan reaction: %v", err)
			}
			stored = append(stored, em)
		}
		rows.Close()
		storedSet := make(map[string]bool, len(stored))
		for _, em := range stored {
			storedSet[em] = true
		}
		for _, tc := range aliasTests {
			if !storedSet[tc.emoji] {
				t.Fatalf("expected stored emoji %q for alias %q; got %v", tc.emoji, tc.slug, stored)
			}
			if storedSet[tc.slug] {
				t.Fatalf("raw alias slug %q must not be stored directly; got %v", tc.slug, stored)
			}
		}

		// DELETE /reactions/d-accord must remove 👍.
		delCode, delOut := doJSON(
			opActor,
			http.MethodDelete,
			fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions/d-accord", threadID, msgID),
			nil,
		)
		if delCode != http.StatusOK {
			t.Fatalf("DELETE reaction d-accord: status=%d body=%v", delCode, delOut)
		}
		var thumbsCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reactions WHERE message_id = $1 AND emoji = '👍'`, msgID).Scan(&thumbsCount); err != nil {
			t.Fatalf("count 👍 reactions: %v", err)
		}
		if thumbsCount != 0 {
			t.Fatalf("expected 👍 to be deleted via d-accord alias, still have count=%d", thumbsCount)
		}
		var remainingCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reactions WHERE message_id = $1`, msgID).Scan(&remainingCount); err != nil {
			t.Fatalf("count remaining reactions: %v", err)
		}
		if remainingCount != 3 {
			t.Fatalf("expected 3 remaining reactions, got %d", remainingCount)
		}
	})

	t.Run("deck_display_large_and_bare_string_choices", func(t *testing.T) {
		rawBody := `{"title":"Release Sign-off","nature":"decide","display":"large","choices":["Yes",{"label":"No","resume":true}]}`
		rec := doReq(
			agentActor,
			http.MethodPost,
			fmt.Sprintf("/api/v3/threads/%d/decks", threadID),
			strings.NewReader(rawBody),
			"application/json",
		)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /decks with display=large and bare string choice: status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode deck response: %v", err)
		}
		choices, ok := out["choices"].([]any)
		if !ok || len(choices) != 2 {
			t.Fatalf("expected 2 choices, got %#v", out["choices"])
		}
		c0 := choices[0].(map[string]any)
		c1 := choices[1].(map[string]any)
		if c0["key"] != "yes" || c0["label"] != "Yes" || c0["resume"] != false {
			t.Fatalf("unexpected choices[0]: %+v", c0)
		}
		if c1["key"] != "no" || c1["label"] != "No" || c1["resume"] != true {
			t.Fatalf("unexpected choices[1]: %+v", c1)
		}
	})

	t.Run("handoff_successor_name_and_auto_cooldown", func(t *testing.T) {
		// Helper to inspect the spawn action parameters for a handoff.
		getActionParams := func(actionID int64) (string, map[string]any) {
			t.Helper()
			var actType string
			var rawParams []byte
			if err := pool.QueryRow(ctx, `SELECT type, parameters FROM actions WHERE id = $1`, actionID).Scan(&actType, &rawParams); err != nil {
				t.Fatalf("query action %d: %v", actionID, err)
			}
			var params map[string]any
			if err := json.Unmarshal(rawParams, &params); err != nil {
				t.Fatalf("unmarshal action %d params: %v", actionID, err)
			}
			return actType, params
		}

		// 1. RequestHandoff with immediate note on session with empty role -> falls back to AgentName ("builder").
		h1, err := orchSvc.RequestHandoff(ctx, opActor, sessionID, app.RequestHandoffInput{
			HandoffNote: "Immediate relay note for successor.",
			Reason:      "manual test",
		})
		if err != nil {
			t.Fatalf("RequestHandoff with note: %v", err)
		}
		if h1.ActionID == nil {
			t.Fatalf("expected RequestHandoff with immediate note to create launch action")
		}
		actType, params := getActionParams(*h1.ActionID)
		if actType != domain.ActionTypeSessionSpawn {
			t.Fatalf("action type = %q, want %q", actType, domain.ActionTypeSessionSpawn)
		}
		if gotName, _ := params["name"].(string); strings.TrimSpace(gotName) != "builder" {
			t.Fatalf("RequestHandoff spawn action name = %q, want %q (params=%v)", gotName, "builder", params)
		}

		// 2. Two-step RequestHandoff + DepositHandoffNote on a second session with explicit role.
		var session2ID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (code, agent_id, role, adapter, wake_mode, cwd)
			VALUES ('rev02', $1, 'reviewer', 'claude-code', 'push', '/srv/workspace')
			RETURNING id
		`, agentID).Scan(&session2ID); err != nil {
			t.Fatalf("seed session 2: %v", err)
		}
		session2Actor := domain.Actor{
			Kind:        domain.ActorSession,
			UserID:      userID,
			AgentID:     agentID,
			SessionID:   session2ID,
			SessionCode: "rev02",
			AgentName:   "builder",
		}
		if _, err := orchSvc.RequestHandoff(ctx, opActor, session2ID, app.RequestHandoffInput{
			Reason: "two-step relay",
		}); err != nil {
			t.Fatalf("RequestHandoff (two-step): %v", err)
		}
		_, act2, err := orchSvc.DepositHandoffNote(ctx, session2Actor, session2ID, "Deposited handoff note.")
		if err != nil {
			t.Fatalf("DepositHandoffNote: %v", err)
		}
		actType2, params2 := getActionParams(act2.ID)
		if actType2 != domain.ActionTypeSessionSpawn {
			t.Fatalf("DepositHandoffNote action type = %q, want %q", actType2, domain.ActionTypeSessionSpawn)
		}
		if gotName, _ := params2["name"].(string); strings.TrimSpace(gotName) != "reviewer" {
			t.Fatalf("DepositHandoffNote spawn action name = %q, want %q (params=%v)", gotName, "reviewer", params2)
		}

		// 3. Auto-handoff 1-hour cooldown guard in PutConnectorSessionMetrics.
		var session3ID int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (code, agent_id, role, adapter, wake_mode, cwd)
			VALUES ('aut03', $1, 'worker', 'claude-code', 'push', '/srv/workspace')
			RETURNING id
		`, agentID).Scan(&session3ID); err != nil {
			t.Fatalf("seed session 3: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO actions (
				type, target_session_id, requester_kind, requester_handle,
				depth, state, parameters, result, requested_at
			)
			VALUES (
				'agora/host.session.spawn', $1, 'human', 'owner',
				1, 'done', jsonb_build_object('machine_id', $2::bigint), jsonb_build_object('session_id', $1::bigint), $3
			)
		`, session3ID, machineID, clk.Now()); err != nil {
			t.Fatalf("seed spawn action for session 3: %v", err)
		}

		used1 := 220000
		maxCtx := 300000
		acks1, err := orchSvc.PutConnectorSessionMetrics(ctx, machineActor, []app.ConnectorSessionMetricInput{
			{
				SessionID:   session3ID,
				ContextUsed: &used1,
				ContextMax:  &maxCtx,
				Nature:      "fill",
				MetricState: "ok",
			},
		})
		if err != nil {
			t.Fatalf("PutConnectorSessionMetrics #1: %v", err)
		}
		if len(acks1) != 1 || !acks1[0].AutoHandoffTriggered {
			t.Fatalf("expected first high-context metric to trigger auto-handoff, got %+v", acks1)
		}

		cooldownKey := fmt.Sprintf("auto_handoff_cooldown:%d", session3ID)
		if v, ok, err := ephemeral.GetKV(ctx, cooldownKey); err != nil || !ok || len(v) == 0 {
			t.Fatalf("expected %s KV guard to be set (ok=%v, val=%q, err=%v)", cooldownKey, ok, string(v), err)
		}

		// Mark the first handoff as abandoned so no active handoff exists.
		if _, err := pool.Exec(ctx, `
			UPDATE handoffs SET state = 'abandoned', abandoned_at = $2, due_at = NULL
			WHERE session_id = $1 AND state IN ('handoff_note', 'launch')
		`, session3ID, clk.Now()); err != nil {
			t.Fatalf("abandon auto handoff: %v", err)
		}

		// 10 minutes later: cooldown MUST block a repeated auto-handoff.
		clk.Advance(10 * time.Minute)
		used2 := 225000
		acks2, err := orchSvc.PutConnectorSessionMetrics(ctx, machineActor, []app.ConnectorSessionMetricInput{
			{
				SessionID:   session3ID,
				ContextUsed: &used2,
				ContextMax:  &maxCtx,
				Nature:      "fill",
				MetricState: "ok",
			},
		})
		if err != nil {
			t.Fatalf("PutConnectorSessionMetrics #2: %v", err)
		}
		if len(acks2) != 1 || acks2[0].AutoHandoffTriggered {
			t.Fatalf("expected 1h cooldown to block auto-handoff after 10m, got %+v", acks2)
		}

		// 55 more minutes later (65m total > 1h): cooldown expired, auto-handoff may trigger again.
		clk.Advance(55 * time.Minute)
		used3 := 230000
		acks3, err := orchSvc.PutConnectorSessionMetrics(ctx, machineActor, []app.ConnectorSessionMetricInput{
			{
				SessionID:   session3ID,
				ContextUsed: &used3,
				ContextMax:  &maxCtx,
				Nature:      "fill",
				MetricState: "ok",
			},
		})
		if err != nil {
			t.Fatalf("PutConnectorSessionMetrics #3: %v", err)
		}
		if len(acks3) != 1 || !acks3[0].AutoHandoffTriggered {
			t.Fatalf("expected auto-handoff to trigger again after 1h cooldown elapsed, got %+v", acks3)
		}
	})
}
