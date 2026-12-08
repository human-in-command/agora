package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestRouteFamilyBounded(t *testing.T) {
	t.Parallel()

	cases := []struct {
		path string
		want string
	}{
		{"/healthz", "health"},
		{"/readyz", "health"},
		{"/metrics", "health"},
		{"/api/v3/health", "health"},
		{"/api/v3/ui/events", "events"},
		{"/api/v3/connector/sessions", "connector"},
		{"/api/v3/connector/sessions/metrics", "connector"},
		{"/api/v3/threads/987654321/messages", "threads"},
		{"/api/v3/ui/threads/987654321", "threads"},
		{"/api/v3/threads/42/attachments/99/preview", "attachments"},
		{"/api/v3/ui/threads/42/attachments/99", "attachments"},
		{"/api/v3/decks/123", "decks"},
		{"/api/v3/ui/decks/123/cards", "decks"},
		{"/api/v3/documents/555", "documents"},
		{"/api/v3/threads/42/sheets", "documents"},
		{"/api/v3/gateway/thread", "gateway"},
		{"/passerelle/doc", "gateway"},
		{"/guest", "gateway"},
		{"/api/v3/ui/telemetry", "ui"},
		{"/static/js/app.js", "ui"},
		{"/", "ui"},
		{"/api/v3/sessions/777", "other"},
		{"/api/v3/machines", "other"},
		{"GET /api/v3/threads/{thread_id}", "threads"},
	}

	allowed := map[string]bool{
		"connector": true, "threads": true, "decks": true, "documents": true,
		"attachments": true, "gateway": true, "ui": true, "events": true,
		"health": true, "other": true,
	}
	for _, tc := range cases {
		got := RouteFamily(tc.path)
		if got != tc.want {
			t.Errorf("RouteFamily(%q) = %q, want %q", tc.path, got, tc.want)
		}
		if !allowed[got] {
			t.Errorf("RouteFamily(%q) = %q is outside bounded set", tc.path, got)
		}
	}
}

func TestHealthzAndEnrichedMetrics(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 13, 30, 0, 0, time.UTC))
	metrics := NewMetrics(func() DBPoolStats {
		return DBPoolStats{AcquiredConns: 2, IdleConns: 4, TotalConns: 6}
	})
	handler := NewRouter(Dependencies{
		Version: "0.9.5",
		Commit:  "deadbeef",
		Clock:   clk,
		Metrics: metrics,
	})

	// 1. /healthz exposes status, version, and commit.
	hzRec := httptest.NewRecorder()
	handler.ServeHTTP(hzRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if hzRec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", hzRec.Code)
	}
	var hz map[string]string
	if err := json.Unmarshal(hzRec.Body.Bytes(), &hz); err != nil {
		t.Fatalf("decode /healthz: %v", err)
	}
	if hz["status"] != "ok" || hz["version"] != "0.9.5" || hz["commit"] != "deadbeef" {
		t.Fatalf("unexpected /healthz body: %+v", hz)
	}

	// 2. Observe requests with raw numeric IDs and verify bounded labels.
	metrics.Observe(http.MethodGet, "GET /api/v3/threads/{thread_id}", "/api/v3/threads/987654321", http.StatusOK, 12*time.Millisecond)
	metrics.Observe(http.MethodPost, "POST /api/v3/connector/sessions", "/api/v3/connector/sessions", http.StatusCreated, 80*time.Millisecond)
	metrics.Observe(http.MethodGet, "/api/v3/*", "/api/v3/threads/11223344/attachments/5566", http.StatusNotFound, 5*time.Millisecond)
	metrics.IncSSEStreams()
	metrics.IncSSEStreams()
	metrics.DecSSEStreams()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()

	expectedSnippets := []string{
		`agora_build_info{version="0.9.5",commit="deadbeef",go_version="` + runtime.Version() + `"} 1`,
		`# TYPE agora_http_request_duration_seconds histogram`,
		`agora_http_request_duration_seconds_bucket{route_family="threads",status_class="2xx",le="0.025"} 1`,
		`agora_http_request_duration_seconds_bucket{route_family="threads",status_class="2xx",le="+Inf"} 1`,
		`agora_http_request_duration_seconds_count{route_family="threads",status_class="2xx"} 1`,
		`agora_http_request_duration_seconds_count{route_family="connector",status_class="2xx"} 1`,
		`agora_http_request_duration_seconds_count{route_family="attachments",status_class="4xx"} 1`,
		`agora_sse_active_streams 1`,
		`go_goroutines `,
		`go_memstats_alloc_bytes `,
		`go_memstats_heap_inuse_bytes `,
		`go_memstats_sys_bytes `,
		`go_gc_completed_cycles_total `,
		`agora_db_pool_acquired_conns 2`,
	}
	for _, want := range expectedSnippets {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
	}

	for _, forbidden := range []string{"987654321", "11223344", "5566"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("raw ID %q leaked into /metrics output:\n%s", forbidden, body)
		}
	}
}

type fakeEventSub struct {
	ch chan ports.Event
}

func (s *fakeEventSub) Events() <-chan ports.Event { return s.ch }
func (s *fakeEventSub) Close() error               { return nil }

type fakeEventBus struct {
	subscribed chan struct{}
}

func (b *fakeEventBus) Publish(context.Context, string, ports.Event) error { return nil }
func (b *fakeEventBus) Subscribe(context.Context, ...string) (ports.Subscription, error) {
	select {
	case b.subscribed <- struct{}{}:
	default:
	}
	return &fakeEventSub{ch: make(chan ports.Event)}, nil
}

func TestSSEActiveStreamsGaugeLifecycle(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 13, 35, 0, 0, time.UTC))
	metrics := NewMetrics(nil)
	bus := &fakeEventBus{subscribed: make(chan struct{}, 1)}
	rt := &Router{
		deps: Dependencies{
			Version:              "test",
			Commit:               "c0ffee",
			Clock:                clk,
			Metrics:              metrics,
			EventBus:             bus,
			SSEHeartbeatInterval: time.Hour,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	actor := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        42,
		PlatformAdmin: true,
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/events", nil).
		WithContext(context.WithValue(ctx, actorContextKey{}, actor))
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		rt.handleUIEvents(rec, req)
		close(done)
	}()

	select {
	case <-bus.subscribed:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for SSE subscription")
	}

	// Poll briefly until IncSSEStreams executes right after Subscribe returns.
	deadline := time.Now().Add(2 * time.Second)
	for metrics.sseActiveStreams.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := metrics.sseActiveStreams.Load(); got != 1 {
		cancel()
		t.Fatalf("agora_sse_active_streams while open = %d, want 1", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE handler exit")
	}

	if got := metrics.sseActiveStreams.Load(); got != 0 {
		t.Fatalf("agora_sse_active_streams after close = %d, want 0", got)
	}
}

func TestUITelemetryJSErrorIngestionAndMetrics(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 7, 13, 40, 0, 0, time.UTC))
	metrics := NewMetrics(nil)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	rt := &Router{
		deps: Dependencies{
			Version: "test",
			Commit:  "1234abc",
			Clock:   clk,
			Logger:  logger,
			Metrics: metrics,
		},
		telemetry: newUITelemetryCollector(clk.Now().UTC()),
	}

	longMsg := strings.Repeat("x", 650)
	payload := map[string]any{
		"events": []map[string]any{
			{
				"kind":     "js_error",
				"vue":      "threads/12",
				"detail":   longMsg,
				"filename": "/static/js/app.js",
				"lineno":   42,
				"colno":    7,
			},
			{
				"genre":  "js_unhandled_rejection",
				"vue":    "for-you",
				"detail": "NetworkError: failed to fetch",
			},
		},
	}
	raw, _ := json.Marshal(payload)
	actor := domain.Actor{
		Kind:          domain.ActorOperator,
		UserID:        1,
		PlatformAdmin: true,
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v3/ui/telemetry", bytes.NewReader(raw)).
		WithContext(context.WithValue(context.Background(), actorContextKey{}, actor))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agora-Interface", "1")
	rec := httptest.NewRecorder()

	rt.handleUITelemetry(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/v3/ui/telemetry status = %d, want 202 body=%s", rec.Code, rec.Body.String())
	}

	logged := logBuf.String()
	for _, want := range []string{
		`"kind":"js_error"`,
		`"filename":"/static/js/app.js"`,
		`"lineno":42`,
		`"colno":7`,
		`"kind":"js_unhandled_rejection"`,
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected slog output to contain %s, got:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, strings.Repeat("x", 501)) {
		t.Fatal("expected js_error detail to be truncated to 500 runes in log output")
	}

	// Verify /metrics exposes agora_ui_js_errors_total counters.
	mRec := httptest.NewRecorder()
	metrics.ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	mBody := mRec.Body.String()
	for _, want := range []string{
		`agora_ui_js_errors_total{kind="js_error"} 1`,
		`agora_ui_js_errors_total{kind="js_unhandled_rejection"} 1`,
	} {
		if !strings.Contains(mBody, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, mBody)
		}
	}
}
