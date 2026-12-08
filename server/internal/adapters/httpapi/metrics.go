package httpapi

import (
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agora/server/internal/domain"
)

// DBPoolStats holds a point-in-time snapshot of database connection pool usage.
type DBPoolStats struct {
	AcquiredConns int32
	IdleConns     int32
	TotalConns    int32
}

// defaultDurationBuckets defines Prometheus histogram latency upper bounds in seconds.
var defaultDurationBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

type reqMetricKey struct {
	method      string
	route       string
	statusClass string
}

type histogramKey struct {
	routeFamily string
	statusClass string
}

type incidentMetricKey struct {
	kind     string
	severity string
}

type durationHistogram struct {
	buckets []uint64
	count   uint64
	sum     float64
}

// Metrics collects lightweight Prometheus / OpenMetrics counters, histograms,
// and gauges without external dependencies.
type Metrics struct {
	mu                 sync.Mutex
	version            string
	commit             string
	requests           map[reqMetricKey]uint64
	durations          map[histogramKey]*durationHistogram
	uiJSErrors         map[string]uint64
	connectorIncidents map[incidentMetricKey]uint64
	stuckSessions      map[string]uint64
	sseActiveStreams   atomic.Int64
	poolStatsFn        func() DBPoolStats
}

// NewMetrics creates a new Metrics registry. poolStatsFn is optional.
func NewMetrics(poolStatsFn func() DBPoolStats) *Metrics {
	return &Metrics{
		version:            "dev",
		commit:             "dev",
		requests:           make(map[reqMetricKey]uint64),
		durations:          make(map[histogramKey]*durationHistogram),
		uiJSErrors:         make(map[string]uint64),
		connectorIncidents: make(map[incidentMetricKey]uint64),
		stuckSessions:      make(map[string]uint64),
		poolStatsFn:        poolStatsFn,
	}
}

// SetBuildInfo sets the version and commit exposed via agora_build_info.
func (m *Metrics) SetBuildInfo(version, commit string) {
	if m == nil {
		return
	}
	v := strings.TrimSpace(version)
	if v == "" {
		v = "dev"
	}
	c := strings.TrimSpace(commit)
	if c == "" {
		c = "dev"
	}
	m.mu.Lock()
	m.version = v
	m.commit = c
	m.mu.Unlock()
}

// IncSSEStreams increments the active SSE stream gauge.
func (m *Metrics) IncSSEStreams() {
	if m == nil {
		return
	}
	m.sseActiveStreams.Add(1)
}

// DecSSEStreams decrements the active SSE stream gauge.
func (m *Metrics) DecSSEStreams() {
	if m == nil {
		return
	}
	m.sseActiveStreams.Add(-1)
}

// ActiveSSEStreams returns the current number of open SSE streams.
func (m *Metrics) ActiveSSEStreams() int64 {
	if m == nil {
		return 0
	}
	return m.sseActiveStreams.Load()
}

// IncUIJSError increments the bounded client JS error counter by error kind.
func (m *Metrics) IncUIJSError(kind string) {
	if m == nil {
		return
	}
	normalized := normalizeJSErrorKind(kind)
	m.mu.Lock()
	m.uiJSErrors[normalized]++
	m.mu.Unlock()
}

func normalizeJSErrorKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case "js_error":
		return "js_error"
	case "js_unhandled_rejection":
		return "js_unhandled_rejection"
	default:
		return "other"
	}
}

// IncConnectorIncident increments the bounded connector incident counter by kind and severity.
func (m *Metrics) IncConnectorIncident(kind, severity string) {
	if m == nil {
		return
	}
	key := incidentMetricKey{
		kind:     domain.NormalizeIncidentKind(kind),
		severity: domain.NormalizeIncidentSeverity(severity),
	}
	m.mu.Lock()
	m.connectorIncidents[key]++
	m.mu.Unlock()
}

// IncStuckSession increments the bounded stuck-session counter by trigger reason.
func (m *Metrics) IncStuckSession(reason string) {
	if m == nil {
		return
	}
	norm := domain.NormalizeStuckReason(reason)
	m.mu.Lock()
	m.stuckSessions[norm]++
	m.mu.Unlock()
}

// RouteFamily maps an HTTP request path to a strictly bounded Prometheus label
// value so dynamic IDs never cause label cardinality explosion.
func RouteFamily(path string) string {
	p := strings.TrimSpace(path)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	// Strip optional Go ServeMux method prefix (e.g., "GET /api/v3/threads/{id}").
	if sp := strings.IndexByte(p, ' '); sp >= 0 {
		p = strings.TrimSpace(p[sp+1:])
	}
	switch {
	case p == "/healthz" || p == "/readyz" || p == "/metrics" || p == "/api/v3/health":
		return "health"
	case p == "/api/v3/ui/events":
		return "events"
	case p == "/api/v3/connector" || strings.HasPrefix(p, "/api/v3/connector/"):
		return "connector"
	case p == "/api/v3/gateway" || strings.HasPrefix(p, "/api/v3/gateway/") ||
		p == "/gateway" || strings.HasPrefix(p, "/gateway/") ||
		p == "/passerelle" || strings.HasPrefix(p, "/passerelle/") ||
		p == "/guest" || strings.HasPrefix(p, "/guest/"):
		return "gateway"
	case strings.Contains(p, "/attachments"):
		return "attachments"
	case strings.Contains(p, "/decks"):
		return "decks"
	case strings.Contains(p, "/documents") || strings.Contains(p, "/sheets"):
		return "documents"
	case strings.HasPrefix(p, "/api/v3/threads") || strings.HasPrefix(p, "/api/v3/ui/threads"):
		return "threads"
	case p == "/" || p == "/sw.js" || p == "/favicon.ico" ||
		strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/api/v3/ui/"):
		return "ui"
	default:
		return "other"
	}
}

func statusClassLabel(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	case status >= 500 && status < 600:
		return "5xx"
	default:
		return "other"
	}
}

// Observe records one completed HTTP request.
func (m *Metrics) Observe(method, route, path string, status int, d time.Duration) {
	if m == nil {
		return
	}
	if route == "" {
		route = "unmatched"
	}
	class := statusClassLabel(status)
	familySource := path
	if familySource == "" {
		familySource = route
	}
	family := RouteFamily(familySource)
	secs := d.Seconds()
	if secs < 0 {
		secs = 0
	}

	m.mu.Lock()
	m.requests[reqMetricKey{method: method, route: route, statusClass: class}]++

	hk := histogramKey{routeFamily: family, statusClass: class}
	h, ok := m.durations[hk]
	if !ok {
		h = &durationHistogram{buckets: make([]uint64, len(defaultDurationBuckets))}
		m.durations[hk] = h
	}
	for i, bound := range defaultDurationBuckets {
		if secs <= bound {
			h.buckets[i]++
		}
	}
	h.count++
	h.sum += secs
	m.mu.Unlock()
}

// ServeHTTP renders collected metrics in Prometheus text exposition format.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	var b strings.Builder

	m.mu.Lock()
	ver := m.version
	commit := m.commit

	reqKeys := make([]reqMetricKey, 0, len(m.requests))
	for k := range m.requests {
		reqKeys = append(reqKeys, k)
	}
	sort.Slice(reqKeys, func(i, j int) bool {
		if reqKeys[i].route != reqKeys[j].route {
			return reqKeys[i].route < reqKeys[j].route
		}
		if reqKeys[i].method != reqKeys[j].method {
			return reqKeys[i].method < reqKeys[j].method
		}
		return reqKeys[i].statusClass < reqKeys[j].statusClass
	})

	b.WriteString("# HELP agora_build_info Build and runtime identity of the Agora server.\n")
	b.WriteString("# TYPE agora_build_info gauge\n")
	fmt.Fprintf(&b, "agora_build_info{version=%q,commit=%q,go_version=%q} 1\n", ver, commit, runtime.Version())

	b.WriteString("# HELP agora_http_requests_total Total number of HTTP requests handled.\n")
	b.WriteString("# TYPE agora_http_requests_total counter\n")
	for _, k := range reqKeys {
		fmt.Fprintf(&b, "agora_http_requests_total{method=%q,route=%q,status_class=%q} %d\n",
			k.method, k.route, k.statusClass, m.requests[k])
	}

	histKeys := make([]histogramKey, 0, len(m.durations))
	for k := range m.durations {
		histKeys = append(histKeys, k)
	}
	sort.Slice(histKeys, func(i, j int) bool {
		if histKeys[i].routeFamily != histKeys[j].routeFamily {
			return histKeys[i].routeFamily < histKeys[j].routeFamily
		}
		return histKeys[i].statusClass < histKeys[j].statusClass
	})

	b.WriteString("# HELP agora_http_request_duration_seconds HTTP request latency histogram.\n")
	b.WriteString("# TYPE agora_http_request_duration_seconds histogram\n")
	for _, k := range histKeys {
		h := m.durations[k]
		for i, bound := range defaultDurationBuckets {
			le := strconv.FormatFloat(bound, 'f', -1, 64)
			fmt.Fprintf(&b, "agora_http_request_duration_seconds_bucket{route_family=%q,status_class=%q,le=%q} %d\n",
				k.routeFamily, k.statusClass, le, h.buckets[i])
		}
		fmt.Fprintf(&b, "agora_http_request_duration_seconds_bucket{route_family=%q,status_class=%q,le=\"+Inf\"} %d\n",
			k.routeFamily, k.statusClass, h.count)
		fmt.Fprintf(&b, "agora_http_request_duration_seconds_sum{route_family=%q,status_class=%q} %.6f\n",
			k.routeFamily, k.statusClass, h.sum)
		fmt.Fprintf(&b, "agora_http_request_duration_seconds_count{route_family=%q,status_class=%q} %d\n",
			k.routeFamily, k.statusClass, h.count)
	}

	jsKinds := make([]string, 0, len(m.uiJSErrors))
	for k := range m.uiJSErrors {
		jsKinds = append(jsKinds, k)
	}
	sort.Strings(jsKinds)
	b.WriteString("# HELP agora_ui_js_errors_total Total number of client-side JavaScript errors reported via UI telemetry.\n")
	b.WriteString("# TYPE agora_ui_js_errors_total counter\n")
	for _, k := range jsKinds {
		fmt.Fprintf(&b, "agora_ui_js_errors_total{kind=%q} %d\n", k, m.uiJSErrors[k])
	}

	incKeys := make([]incidentMetricKey, 0, len(m.connectorIncidents))
	for k := range m.connectorIncidents {
		incKeys = append(incKeys, k)
	}
	sort.Slice(incKeys, func(i, j int) bool {
		if incKeys[i].kind != incKeys[j].kind {
			return incKeys[i].kind < incKeys[j].kind
		}
		return incKeys[i].severity < incKeys[j].severity
	})
	b.WriteString("# HELP agora_connector_incidents_total Total number of connector and hook incidents recorded.\n")
	b.WriteString("# TYPE agora_connector_incidents_total counter\n")
	for _, k := range incKeys {
		fmt.Fprintf(&b, "agora_connector_incidents_total{kind=%q,severity=%q} %d\n",
			k.kind, k.severity, m.connectorIncidents[k])
	}

	stuckReasons := make([]string, 0, len(m.stuckSessions))
	for k := range m.stuckSessions {
		stuckReasons = append(stuckReasons, k)
	}
	sort.Strings(stuckReasons)
	b.WriteString("# HELP agora_stuck_sessions_total Total number of stuck agent sessions detected.\n")
	b.WriteString("# TYPE agora_stuck_sessions_total counter\n")
	for _, k := range stuckReasons {
		fmt.Fprintf(&b, "agora_stuck_sessions_total{reason=%q} %d\n", k, m.stuckSessions[k])
	}
	m.mu.Unlock()

	b.WriteString("# HELP agora_sse_active_streams Number of currently open SSE event streams.\n")
	b.WriteString("# TYPE agora_sse_active_streams gauge\n")
	fmt.Fprintf(&b, "agora_sse_active_streams %d\n", m.sseActiveStreams.Load())

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	b.WriteString("# HELP go_goroutines Number of goroutines that currently exist.\n")
	b.WriteString("# TYPE go_goroutines gauge\n")
	fmt.Fprintf(&b, "go_goroutines %d\n", runtime.NumGoroutine())
	b.WriteString("# HELP go_memstats_alloc_bytes Number of bytes allocated and still in use.\n")
	b.WriteString("# TYPE go_memstats_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "go_memstats_alloc_bytes %d\n", ms.Alloc)
	b.WriteString("# HELP go_memstats_heap_inuse_bytes Number of heap bytes that are in use.\n")
	b.WriteString("# TYPE go_memstats_heap_inuse_bytes gauge\n")
	fmt.Fprintf(&b, "go_memstats_heap_inuse_bytes %d\n", ms.HeapInuse)
	b.WriteString("# HELP go_memstats_sys_bytes Number of bytes obtained from system.\n")
	b.WriteString("# TYPE go_memstats_sys_bytes gauge\n")
	fmt.Fprintf(&b, "go_memstats_sys_bytes %d\n", ms.Sys)
	b.WriteString("# HELP go_gc_completed_cycles_total Total number of completed GC cycles.\n")
	b.WriteString("# TYPE go_gc_completed_cycles_total counter\n")
	fmt.Fprintf(&b, "go_gc_completed_cycles_total %d\n", ms.NumGC)

	if m.poolStatsFn != nil {
		st := m.poolStatsFn()
		b.WriteString("# HELP agora_db_pool_acquired_conns Currently acquired PostgreSQL connections.\n")
		b.WriteString("# TYPE agora_db_pool_acquired_conns gauge\n")
		fmt.Fprintf(&b, "agora_db_pool_acquired_conns %d\n", st.AcquiredConns)
		b.WriteString("# HELP agora_db_pool_idle_conns Currently idle PostgreSQL connections.\n")
		b.WriteString("# TYPE agora_db_pool_idle_conns gauge\n")
		fmt.Fprintf(&b, "agora_db_pool_idle_conns %d\n", st.IdleConns)
		b.WriteString("# HELP agora_db_pool_total_conns Total PostgreSQL connections in pool.\n")
		b.WriteString("# TYPE agora_db_pool_total_conns gauge\n")
		fmt.Fprintf(&b, "agora_db_pool_total_conns %d\n", st.TotalConns)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	// Best-effort write on the HTTP response stream.
	_, _ = w.Write([]byte(b.String()))
}
