package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// DBPoolStats holds a point-in-time snapshot of database connection pool usage.
type DBPoolStats struct {
	AcquiredConns int32
	IdleConns     int32
	TotalConns    int32
}

type reqMetricKey struct {
	method      string
	route       string
	statusClass string
}

type routeKey struct {
	method string
	route  string
}

type durationAccum struct {
	count uint64
	sum   float64
}

// Metrics collects lightweight Prometheus / OpenMetrics counters and latency
// sums without external dependencies.
type Metrics struct {
	mu          sync.Mutex
	requests    map[reqMetricKey]uint64
	durations   map[routeKey]*durationAccum
	poolStatsFn func() DBPoolStats
}

// NewMetrics creates a new Metrics registry. poolStatsFn is optional.
func NewMetrics(poolStatsFn func() DBPoolStats) *Metrics {
	return &Metrics{
		requests:    make(map[reqMetricKey]uint64),
		durations:   make(map[routeKey]*durationAccum),
		poolStatsFn: poolStatsFn,
	}
}

// Observe records one completed HTTP request.
func (m *Metrics) Observe(method, route string, status int, d time.Duration) {
	if m == nil {
		return
	}
	if route == "" {
		route = "unmatched"
	}
	class := fmt.Sprintf("%dxx", status/100)

	m.mu.Lock()
	m.requests[reqMetricKey{method: method, route: route, statusClass: class}]++
	rk := routeKey{method: method, route: route}
	acc, ok := m.durations[rk]
	if !ok {
		acc = &durationAccum{}
		m.durations[rk] = acc
	}
	acc.count++
	acc.sum += d.Seconds()
	m.mu.Unlock()
}

// ServeHTTP renders collected metrics in Prometheus text exposition format.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	var b strings.Builder

	m.mu.Lock()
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

	b.WriteString("# HELP agora_http_requests_total Total number of HTTP requests handled.\n")
	b.WriteString("# TYPE agora_http_requests_total counter\n")
	for _, k := range reqKeys {
		fmt.Fprintf(&b, "agora_http_requests_total{method=%q,route=%q,status_class=%q} %d\n",
			k.method, k.route, k.statusClass, m.requests[k])
	}

	durKeys := make([]routeKey, 0, len(m.durations))
	for k := range m.durations {
		durKeys = append(durKeys, k)
	}
	sort.Slice(durKeys, func(i, j int) bool {
		if durKeys[i].route != durKeys[j].route {
			return durKeys[i].route < durKeys[j].route
		}
		return durKeys[i].method < durKeys[j].method
	})

	b.WriteString("# HELP agora_http_request_duration_seconds HTTP request latency summary.\n")
	b.WriteString("# TYPE agora_http_request_duration_seconds summary\n")
	for _, k := range durKeys {
		acc := m.durations[k]
		fmt.Fprintf(&b, "agora_http_request_duration_seconds_sum{method=%q,route=%q} %.6f\n",
			k.method, k.route, acc.sum)
		fmt.Fprintf(&b, "agora_http_request_duration_seconds_count{method=%q,route=%q} %d\n",
			k.method, k.route, acc.count)
	}
	m.mu.Unlock()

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
