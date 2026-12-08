package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

type w5bSpyBus struct {
	mu     sync.Mutex
	events []ports.Event
}

func (b *w5bSpyBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	ev.Channel = channel
	b.events = append(b.events, ev)
	return nil
}

func (b *w5bSpyBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, fmt.Errorf("subscribe not implemented in spy")
}

func (b *w5bSpyBus) take() []ports.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := append([]ports.Event(nil), b.events...)
	b.events = nil
	return out
}

func TestWave5BThumbnailCacheNegativeAndDiskPersistence(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	diskDir := t.TempDir()

	cache1 := newThumbnailCache(1<<20, 32)
	cache1.SetDiskDir(diskDir)
	cache1.nowFn = func() time.Time { return now }

	// 1. Permanent failure (404) is negative-cached for TTL.
	builds := 0
	permErr := domain.NotFound("thumbnail_unavailable", "corrupt image", "download")
	_, err := cache1.GetOrBuild("sha1:m", func() (cachedThumbnail, error) {
		builds++
		return cachedThumbnail{}, permErr
	})
	if err == nil {
		t.Fatal("expected permanent error")
	}
	_, err = cache1.GetOrBuild("sha1:m", func() (cachedThumbnail, error) {
		builds++
		return cachedThumbnail{}, permErr
	})
	if err == nil || builds != 1 {
		t.Fatalf("expected negative cache hit with builds=1, got builds=%d err=%v", builds, err)
	}

	// After TTL expires, build runs again.
	now = now.Add(defaultThumbNegCacheTTL + time.Second)
	_, _ = cache1.GetOrBuild("sha1:m", func() (cachedThumbnail, error) {
		builds++
		return cachedThumbnail{}, permErr
	})
	if builds != 2 {
		t.Fatalf("expected rebuild after negative TTL expiry, got builds=%d", builds)
	}

	// 2. Transient / non-cacheable error is NOT negative-cached.
	transientBuilds := 0
	transientErr := nonCacheableThumbError{err: domain.NotFound("thumbnail_unavailable", "tool missing", "download")}
	for i := 0; i < 2; i++ {
		_, _ = cache1.GetOrBuild("sha2:m", func() (cachedThumbnail, error) {
			transientBuilds++
			return cachedThumbnail{}, transientErr
		})
	}
	if transientBuilds != 2 {
		t.Fatalf("non-cacheable error must not be negative-cached, builds=%d", transientBuilds)
	}

	// 3. Successful build persists to disk and survives a fresh cache instance.
	val, err := cache1.GetOrBuild("sha3:m-p1", func() (cachedThumbnail, error) {
		return cachedThumbnail{contentType: "image/jpeg", data: []byte("fake-jpeg-bytes")}, nil
	})
	if err != nil || string(val.data) != "fake-jpeg-bytes" {
		t.Fatalf("build failed: val=%+v err=%v", val, err)
	}

	cache2 := newThumbnailCache(1<<20, 32)
	cache2.SetDiskDir(diskDir)
	got, ok := cache2.Get("sha3:m-p1")
	if !ok || got.contentType != "image/jpeg" || string(got.data) != "fake-jpeg-bytes" {
		t.Fatalf("disk cache reload failed: ok=%v got=%+v", ok, got)
	}

	// 4. PurgePrefix clears RAM, negative, and disk entries.
	cache1.PurgePrefix("sha3:")
	if _, ok := cache2.Get("sha3:m-p1"); ok {
		// cache2 still had RAM copy; verify disk file was removed with a fresh cache3.
		cache3 := newThumbnailCache(1<<20, 32)
		cache3.SetDiskDir(diskDir)
		if _, diskHit := cache3.Get("sha3:m-p1"); diskHit {
			t.Fatal("PurgePrefix must delete matching files on disk")
		}
	}
}

func TestWave5BCheckGatewayHTTPS(t *testing.T) {
	// Bare public HTTP is rejected with 403 https_required.
	pubReq := httptest.NewRequest(http.MethodGet, "http://agora.example.com/api/v3/gateway/me", nil)
	pubReq.RemoteAddr = "203.0.113.42:54321"
	if err := checkGatewayHTTPS(pubReq); err == nil {
		t.Fatal("expected 403 for bare public HTTP")
	}

	// Public client behind TLS-terminating proxy (X-Forwarded-Proto: https) is allowed.
	proxied := httptest.NewRequest(http.MethodGet, "http://agora.example.com/api/v3/gateway/me", nil)
	proxied.RemoteAddr = "203.0.113.42:54321"
	proxied.Header.Set("X-Forwarded-Proto", "https")
	if err := checkGatewayHTTPS(proxied); err != nil {
		t.Fatalf("expected X-Forwarded-Proto: https to pass, got %v", err)
	}

	// Loopback and private LAN are allowed.
	for _, addr := range []string{"127.0.0.1:1234", "[::1]:1234", "192.168.1.50:1234", "10.0.0.5:1234"} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v3/gateway/me", nil)
		req.RemoteAddr = addr
		if err := checkGatewayHTTPS(req); err != nil {
			t.Fatalf("expected %s to pass, got %v", addr, err)
		}
	}
}

func TestWave5BGatewayWaitLoopGuardAndListeningPresence(t *testing.T) {
	const gwID int64 = 999881
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	// Guest presence toggling.
	if isGuestListening(gwID) {
		t.Fatal("guest should not be listening initially")
	}
	leave := enterGuestListening(gwID)
	if !isGuestListening(gwID) {
		t.Fatal("guest should be listening while wait is active")
	}
	leave()
	if isGuestListening(gwID) {
		t.Fatal("guest should not be listening after leave")
	}

	// Tight-loop guard: 5 stale hits allowed, 6th triggers 429 stale_after.
	for i := 1; i <= gatewayLoopMax; i++ {
		if err := checkGatewayWaitLoop(gwID, 10, 15, now); err != nil {
			t.Fatalf("hit %d unexpectedly failed: %v", i, err)
		}
	}
	err := checkGatewayWaitLoop(gwID, 10, 15, now)
	if err == nil {
		t.Fatal("expected 429 on 6th tight-loop hit with stale after")
	}
	var ref *domain.Refusal
	if !strings.Contains(err.Error(), "stale") {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok := func() bool {
		if r, ok := err.(*domain.Refusal); ok {
			ref = r
			return true
		}
		return false
	}(); !ok || ref.Status != http.StatusTooManyRequests {
		t.Fatalf("want 429 refusal, got %+v", err)
	}

	// Advancing after resets the guard.
	if err := checkGatewayWaitLoop(gwID, 15, 15, now); err != nil {
		t.Fatalf("expected reset when after catches up, got %v", err)
	}
}

func TestWave5BPDFInfoParserAndMediaRenderers(t *testing.T) {
	parsed := parsePDFInfoOutput("Title: Sample\nPages:          4\nPage size:      595.28 x 841.89 pts (A4)\n")
	if parsed.Pages != 4 || !parsed.HasFormat || parsed.FormatPt != [2]int{595, 842} {
		t.Fatalf("parsePDFInfoOutput = %+v, want pages=4 format=[595 842]", parsed)
	}

	// WebP real decode + resize test (generated via ffmpeg if installed).
	if ffmpegBin, err := exec.LookPath("ffmpeg"); err == nil {
		tmpDir := t.TempDir()
		srcJPG := filepath.Join(tmpDir, "src.jpg")
		img := image.NewRGBA(image.Rect(0, 0, 800, 600))
		for y := 0; y < 600; y++ {
			for x := 0; x < 800; x++ {
				img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
			}
		}
		var jpgBuf bytes.Buffer
		if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatalf("encode sample jpg: %v", err)
		}
		if err := os.WriteFile(srcJPG, jpgBuf.Bytes(), 0o600); err != nil {
			t.Fatalf("write sample jpg: %v", err)
		}

		// Generate a 2-second test video and verify probeVideoMetadata + renderVideoThumbnail.
		vidPath := filepath.Join(tmpDir, "sample.mp4")
		cmd := exec.Command(ffmpegBin, "-y", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=320x240:d=2", "-c:v", "mpeg4", vidPath)
		if out, err := cmd.CombinedOutput(); err == nil {
			vidBytes, rerr := os.ReadFile(vidPath)
			if rerr != nil {
				t.Fatalf("read sample video: %v", rerr)
			}
			if _, fpErr := exec.LookPath("ffprobe"); fpErr == nil {
				vmeta, ok := probeVideoMetadata(context.Background(), bytes.NewReader(vidBytes))
				if !ok || vmeta.Width != 320 || vmeta.Height != 240 || vmeta.DurationS <= 0 {
					t.Fatalf("probeVideoMetadata = (%+v, %v), want 320x240 duration>0", vmeta, ok)
				}
			}
			poster, terr := renderVideoThumbnail(context.Background(), bytes.NewReader(vidBytes), 240)
			if terr != nil || poster.contentType != "image/jpeg" || len(poster.data) == 0 {
				t.Fatalf("renderVideoThumbnail = (%s, %d bytes, %v)", poster.contentType, len(poster.data), terr)
			}
			cfg, _, derr := image.DecodeConfig(bytes.NewReader(poster.data))
			if derr != nil || cfg.Width > 240 || cfg.Height > 240 {
				t.Fatalf("poster dimensions = %dx%d err=%v, want <=240", cfg.Width, cfg.Height, derr)
			}
		} else {
			t.Logf("skipping ffmpeg video generation (codec unavailable): %v (%s)", err, string(out))
		}
	}

	// Real PDF page rendering via pdftoppm if installed.
	if _, err := exec.LookPath("pdftoppm"); err == nil {
		minimalPDF := minimalValidSinglePagePDF()
		if _, piErr := exec.LookPath("pdfinfo"); piErr == nil {
			meta := probePDFMetadata(context.Background(), bytes.NewReader(minimalPDF))
			if meta.Protected || meta.Pages != 1 || !meta.HasFormat || meta.FormatPt != [2]int{612, 792} {
				t.Fatalf("probePDFMetadata = %+v, want pages=1 format=[612 792]", meta)
			}
		}
		thumb, terr := renderPDFThumbnail(context.Background(), bytes.NewReader(minimalPDF), 240, 1)
		if terr != nil || thumb.contentType != "image/jpeg" || len(thumb.data) == 0 {
			t.Fatalf("renderPDFThumbnail = (%s, %d bytes, %v)", thumb.contentType, len(thumb.data), terr)
		}
		cfg, _, derr := image.DecodeConfig(bytes.NewReader(thumb.data))
		if derr != nil || cfg.Width > 240 || cfg.Height > 240 {
			t.Fatalf("pdf thumb dimensions = %dx%d err=%v, want <=240", cfg.Width, cfg.Height, derr)
		}
	}
}

// minimalValidSinglePagePDF returns a tiny valid 1-page Letter (612x792 pt) PDF
// with exact xref offsets so poppler pdfinfo/pdftoppm accept it cleanly.
func minimalValidSinglePagePDF() []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n",
		"4 0 obj\n<< /Length 0 >>\nstream\n\nendstream\nendobj\n",
	}
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = buf.Len()
		buf.WriteString(o)
	}
	xrefOffset := buf.Len()
	buf.WriteString(fmt.Sprintf("xref\n0 %d\n", len(objs)+1))
	buf.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		buf.WriteString(fmt.Sprintf("%010d 00000 n \n", off))
	}
	buf.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefOffset))
	return buf.Bytes()
}

func TestWave5BContentMediaGatewayIntegration(t *testing.T) {
	pool := startWave5BPG(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := &w5bSpyBus{}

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

	router := NewRouter(Dependencies{
		Version: "test", Logger: logger, Clock: clk, DB: pool, EventBus: bus,
		Auth: authSvc, Enrollment: enrollSvc, Machines: machineSvc, Sessions: sessionSvc,
		Messaging: messagingSvc, Content: contentSvc, Orchestration: orchSvc,
		Projects: projectsSvc, UI: uiSvc,
	})

	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	var userID, otherUserID, machineID, otherMachineID, authorID, humanID, foreignAgentID int64
	must("user", pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('w5buser', 'W5B', 'w5b@example.test', TRUE, $1) RETURNING id`, now).Scan(&userID))
	must("other user", pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('w5bother', 'W5BOther', 'w5bother@example.test', FALSE, $1) RETURNING id`, now).Scan(&otherUserID))
	cookie := "tok-w5b"
	_, err = pool.Exec(ctx, `INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		app.SHA256Hex(cookie), userID, now, now.Add(24*time.Hour))
	must("ui session", err)

	must("machine", pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'box5b', 'machine', TRUE, FALSE, $2) RETURNING id`, userID, now).Scan(&machineID))
	must("other machine", pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'otherbox', 'machine', FALSE, FALSE, $2) RETURNING id`, otherUserID, now).Scan(&otherMachineID))

	must("author", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author5b', 'agora', $2, $2) RETURNING id`, machineID, now).Scan(&authorID))
	must("human", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'w5buser', 'agora', $2, $3, $3) RETURNING id`, machineID, userID, now).Scan(&humanID))
	must("foreign agent", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'foreign5b', 'agora', $2, $2) RETURNING id`, otherMachineID, now).Scan(&foreignAgentID))

	var connSessID, cliSessID, humanSessID, foreignSessID int64
	must("conn session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, deliverer, started_at, last_seen_at)
		VALUES ($1, 'conn1', 'cli', 'push', 'connector', $2, $2) RETURNING id`, authorID, now).Scan(&connSessID))
	must("cli session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'cli01', 'cli', 'poll', $2, $2) RETURNING id`, authorID, now).Scan(&cliSessID))
	must("human session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, deliverer, started_at, last_seen_at)
		VALUES ($1, 'hum01', 'ui', 'push', 'connector', $2, $2) RETURNING id`, humanID, now).Scan(&humanSessID))
	must("foreign session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, deliverer, started_at, last_seen_at)
		VALUES ($1, 'for01', 'cli', 'push', 'connector', $2, $2) RETURNING id`, foreignAgentID, now).Scan(&foreignSessID))

	var threadID int64
	must("thread", pool.QueryRow(ctx, `INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('W5B integration', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id`, userID, authorID, connSessID, now).Scan(&threadID))
	for _, p := range []struct {
		aid int64
		sid int64
	}{
		{authorID, connSessID},
		{authorID, cliSessID},
		{humanID, humanSessID},
		{foreignAgentID, foreignSessID},
	} {
		_, err = pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at) VALUES ($1, $2, $3, 'member', $4)`,
			threadID, p.aid, p.sid, now)
		must("participant", err)
	}

	doUI := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agora-Interface", "1")
		req.AddCookie(&http.Cookie{Name: "agora_interface", Value: cookie})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// --- P1-08: ListActiveParticipantSessionIDs restricts to non-human connector sessions in scope ---
	rcps, err := contentRepo.ListActiveParticipantSessionIDs(ctx, threadID)
	must("list secret recipients", err)
	if len(rcps) != 1 || rcps[0] != connSessID {
		t.Fatalf("P1-08 recipients = %v, want [%d] (only in-scope non-human connector session)", rcps, connSessID)
	}

	// --- P1-06 + P2-14 + P2-15: EventBus publish on final gesture, no mid-review wakeup, 3-state anchors ---
	var deckID, blockID int64
	must("deck", pool.QueryRow(ctx, `INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, state, ready_at)
		VALUES ($1, 'Review deck', $2, $3, $4, 'decide', 'human', 'ready', $4) RETURNING id`,
		threadID, authorID, connSessID, now).Scan(&deckID))
	must("block", pool.QueryRow(ctx, `INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, created_session, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, 1, 1, 'text', 'Alpha **quoted phrase** omega.', 'to_review', 1, $3, $4, $3, $3, $5, $5) RETURNING id`,
		deckID, threadID, authorID, connSessID, now).Scan(&blockID))

	tid, did, bid := strconv.FormatInt(threadID, 10), strconv.FormatInt(deckID, 10), strconv.FormatInt(blockID, 10)
	bus.take() // clear

	// P2-14 helper: read anchor_state of the first remark on blockID.
	anchorStateOfBlock := func() string {
		t.Helper()
		c, b := doUI(http.MethodGet, "/api/v3/ui/threads/"+tid+"/blocks/"+bid, nil)
		if c != http.StatusOK {
			t.Fatalf("get block status=%d body=%v", c, b)
		}
		blk, _ := b["block"].(map[string]any)
		if blk == nil {
			blk = b
		}
		rms, _ := blk["remarks"].([]any)
		if len(rms) == 0 {
			t.Fatalf("expected at least 1 remark: %v", blk)
		}
		st, _ := rms[0].(map[string]any)["anchor_state"].(string)
		return st
	}

	// Human adds anchored block remark -> intact at v1, 0 wakeups.
	code, body := doUI(http.MethodPost, "/api/v3/ui/threads/"+tid+"/blocks/"+bid+"/remarks", map[string]any{
		"body":           "keep this phrase",
		"anchor":         map[string]any{"quote": "quoted phrase"},
		"anchor_version": 1,
	})
	if code != http.StatusCreated {
		t.Fatalf("add block remark status=%d body=%v", code, body)
	}
	if got := anchorStateOfBlock(); got != domain.AnchorStateIntact {
		t.Fatalf("P2-14 v1 anchor_state = %q, want %q", got, domain.AnchorStateIntact)
	}

	// Verdict + global deck remark -> 0 wakeups, 0 EventBus events.
	code, body = doUI(http.MethodPost, "/api/v3/ui/threads/"+tid+"/blocks/"+bid+"/status", map[string]any{"status": "kept", "version": 1})
	if code != http.StatusOK {
		t.Fatalf("set block status=%d body=%v", code, body)
	}
	code, body = doUI(http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/remarks", map[string]any{"body": "global note"})
	if code != http.StatusCreated {
		t.Fatalf("add deck remark status=%d body=%v", code, body)
	}
	if _, hasWoke := body["woke"]; hasWoke {
		t.Fatalf("P2-15: response must not contain 'woke': %v", body)
	}
	if woken, _ := body["woken"].([]any); len(woken) != 0 {
		t.Fatalf("P1-06: mid-review deck remark woken=%v, want []", body["woken"])
	}
	if evs := bus.take(); len(evs) != 0 {
		t.Fatalf("P1-06: mid-review human gestures must not publish EventBus events, got %+v", evs)
	}

	// P2-14: Verify 3-state anchor transitions (found after content edit keeping quote -> modified when quote removed).
	_, err = pool.Exec(ctx, `UPDATE blocks SET version = 3, content = 'Intro changed. Alpha **quoted phrase** tail changed.' WHERE id = $1`, blockID)
	must("edit block keeping quote", err)
	if got := anchorStateOfBlock(); got != domain.AnchorStateFound {
		t.Fatalf("P2-14 v3 (quote kept) anchor_state = %q, want %q", got, domain.AnchorStateFound)
	}
	_, err = pool.Exec(ctx, `UPDATE blocks SET version = 4, content = 'Completely rewritten body.' WHERE id = $1`, blockID)
	must("edit block removing quote", err)
	if got := anchorStateOfBlock(); got != domain.AnchorStateModified {
		t.Fatalf("P2-14 v4 (quote removed) anchor_state = %q, want %q", got, domain.AnchorStateModified)
	}

	// P1-06: Final feedback gesture publishes immediately on machine_<id>!
	bus.take()
	code, body = doUI(http.MethodPost, "/api/v3/ui/threads/"+tid+"/decks/"+did+"/feedback", map[string]any{"action": "validate"})
	if code != http.StatusOK {
		t.Fatalf("feedback validate status=%d body=%v", code, body)
	}
	evs := bus.take()
	wantCh := fmt.Sprintf("machine_%d", machineID)
	foundMachineEv := false
	for _, ev := range evs {
		if ev.Channel == wantCh && ev.Type == "breadcrumb" {
			foundMachineEv = true
		}
	}
	if !foundMachineEv {
		t.Fatalf("P1-06: expected EventBus breadcrumb publish on %q after feedback validate, got %+v", wantCh, evs)
	}

	// --- P1-11: Gateway POST /api/v3/gateway/messages accepts reply_to and reponse_a ---
	var seedMsgID int64
	must("seed msg", pool.QueryRow(ctx, `INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at)
		VALUES ($1, $2, 'message', $3, 'hello guest', $4) RETURNING id`, threadID, userID, authorID, now).Scan(&seedMsgID))
	code, gwCreate := doUI(http.MethodPost, "/api/v3/ui/threads/"+tid+"/gateways", map[string]any{
		"name":        "Guest1",
		"duration_h":  24,
		"permissions": "read_write",
	})
	if code != http.StatusCreated {
		t.Fatalf("create gateway status=%d body=%v", code, gwCreate)
	}
	gwCode, _ := gwCreate["code"].(string)
	if gwCode == "" {
		t.Fatalf("expected gateway activation code, got %v", gwCreate)
	}
	actReq := httptest.NewRequest(http.MethodPost, "/api/v3/gateway/activate", strings.NewReader(fmt.Sprintf(`{"code":%q}`, gwCode)))
	actReq.Header.Set("Content-Type", "application/json")
	actRec := httptest.NewRecorder()
	router.ServeHTTP(actRec, actReq)
	if actRec.Code != http.StatusOK {
		t.Fatalf("activate gateway status=%d body=%s", actRec.Code, actRec.Body.String())
	}
	var actOut map[string]any
	_ = json.Unmarshal(actRec.Body.Bytes(), &actOut)
	gwTok, _ := actOut["token"].(string)

	for _, key := range []string{"reply_to", "reponse_a"} {
		payload := fmt.Sprintf(`{"content":"reply via %s", %q: %d}`, key, key, seedMsgID)
		req := httptest.NewRequest(http.MethodPost, "/api/v3/gateway/messages", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agora-Passerelle", gwTok)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("gateway message (%s) status=%d body=%s", key, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		msgID := int64(out["id"].(float64))
		var storedReply *int64
		must("check stored reply_to", pool.QueryRow(ctx, `SELECT reply_to FROM messages WHERE id = $1`, msgID).Scan(&storedReply))
		if storedReply == nil || *storedReply != seedMsgID {
			t.Fatalf("P1-11 (%s): stored reply_to = %v, want %d", key, storedReply, seedMsgID)
		}
	}

	// --- P1-09: PDF thumbnail ?page=1 on non-PDF returns 422 ---
	imgBytes := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 32))
	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "w5buser", PlatformAdmin: true}
	att, err := contentSvc.UploadAttachment(ctx, opActor, threadID, app.UploadAttachmentInput{
		Name:        "pic.png",
		ContentType: "image/png",
		Body:        bytes.NewReader(imgBytes),
	})
	must("upload png att", err)
	code, _ = doUI(http.MethodGet, fmt.Sprintf("/api/v3/ui/threads/%d/attachments/%d/thumbnail?size=s&page=1", threadID, att.ID), nil)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("page param on non-PDF status = %d, want 422", code)
	}
}

func startWave5BPG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testpg.NewDatabase(t)
}
