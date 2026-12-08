package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	functionalMaxEndpoints          = 512
	functionalLatencyReservoirSize  = 256
	functionalMaxRefusalsPerRoute   = 64
	functionalTopRefusalsLimit      = 5
	functionalMaxRefusalCodeRunes   = 80
	functionalMaxErrorSniffBytes    = 1024
)

type functionalEndpointKey struct {
	method string
	route  string
}

type functionalEndpointStats struct {
	count    int64
	okCount  int64
	err4xx   int64
	err5xx   int64
	samples  []float64
	cursor   int
	refusals map[string]int64
}

// RefusalCount represents one refusal code frequency for an endpoint.
type RefusalCount struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}

// FunctionalEndpointStat is the JSON representation of one tracked endpoint.
type FunctionalEndpointStat struct {
	Route       string         `json:"route"`
	Method      string         `json:"method"`
	Count       int64          `json:"count"`
	OKCount     int64          `json:"ok_count"`
	Err4xx      int64          `json:"err_4xx"`
	Err5xx      int64          `json:"err_5xx"`
	P50Ms       float64        `json:"p50_ms"`
	P95Ms       float64        `json:"p95_ms"`
	TopRefusals []RefusalCount `json:"top_refusals"`
}

// functionalMetricsTracker maintains bounded in-memory counts, status classes,
// refusal code tallies, and latency reservoirs per normalized route and method.
// It never performs database writes on the HTTP hot path.
type functionalMetricsTracker struct {
	mu        sync.Mutex
	endpoints map[functionalEndpointKey]*functionalEndpointStats
}

func newFunctionalMetricsTracker() *functionalMetricsTracker {
	return &functionalMetricsTracker{
		endpoints: make(map[functionalEndpointKey]*functionalEndpointStats),
	}
}

func isFunctionalMetricsExcluded(path string) bool {
	return path == "/healthz" ||
		path == "/readyz" ||
		path == "/metrics" ||
		strings.HasPrefix(path, "/static/")
}

// normalizeFunctionalRoute strips any leading HTTP method prefix from Go 1.22+
// ServeMux patterns (e.g. "GET /api/v3/threads/{id}" -> "/api/v3/threads/{id}").
func normalizeFunctionalRoute(pattern, path string) string {
	p := strings.TrimSpace(pattern)
	if p != "" {
		if idx := strings.IndexByte(p, ' '); idx > 0 && idx+1 < len(p) {
			p = strings.TrimSpace(p[idx+1:])
		}
		if p != "" {
			return p
		}
	}
	return normalizedRouteLabel(path)
}

func sanitizeRefusalCode(code string) string {
	c := strings.TrimSpace(code)
	if c == "" {
		return ""
	}
	if len(c) > functionalMaxRefusalCodeRunes {
		c = truncateRunes(c, functionalMaxRefusalCodeRunes)
	}
	return c
}

// extractRefusalCodeFromBody inspects a small JSON error body for "error" or "code".
func extractRefusalCodeFromBody(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	if c := sanitizeRefusalCode(payload.Error); c != "" {
		return c
	}
	return sanitizeRefusalCode(payload.Code)
}

// Observe records one completed HTTP request in memory.
func (t *functionalMetricsTracker) Observe(method, pattern, path string, status int, refusalCode string, dur time.Duration) {
	if t == nil || isFunctionalMetricsExcluded(path) {
		return
	}
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		m = http.MethodGet
	}
	route := normalizeFunctionalRoute(pattern, path)
	key := functionalEndpointKey{method: m, route: route}
	durMs := float64(dur.Microseconds()) / 1000.0
	if durMs < 0 {
		durMs = 0
	}
	refCode := sanitizeRefusalCode(refusalCode)

	t.mu.Lock()
	defer t.mu.Unlock()

	st, ok := t.endpoints[key]
	if !ok {
		if len(t.endpoints) >= functionalMaxEndpoints {
			key = functionalEndpointKey{method: m, route: "/other"}
			st, ok = t.endpoints[key]
			if !ok {
				st = &functionalEndpointStats{
					samples: make([]float64, 0, 16),
				}
				t.endpoints[key] = st
			}
		} else {
			st = &functionalEndpointStats{
				samples: make([]float64, 0, 16),
			}
			t.endpoints[key] = st
		}
	}

	st.count++
	switch {
	case status >= 200 && status < 400:
		st.okCount++
	case status >= 400 && status < 500:
		st.err4xx++
	case status >= 500:
		st.err5xx++
	}

	if len(st.samples) < functionalLatencyReservoirSize {
		st.samples = append(st.samples, durMs)
	} else {
		st.samples[st.cursor] = durMs
		st.cursor = (st.cursor + 1) % functionalLatencyReservoirSize
	}

	if status >= 400 && refCode != "" {
		if st.refusals == nil {
			st.refusals = make(map[string]int64)
		}
		if _, exists := st.refusals[refCode]; !exists && len(st.refusals) >= functionalMaxRefusalsPerRoute {
			refCode = "other"
		}
		st.refusals[refCode]++
	}
}

// Snapshot returns all tracked endpoints sorted by request count descending.
func (t *functionalMetricsTracker) Snapshot() []FunctionalEndpointStat {
	if t == nil {
		return []FunctionalEndpointStat{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	out := make([]FunctionalEndpointStat, 0, len(t.endpoints))
	for key, st := range t.endpoints {
		topRefusals := make([]RefusalCount, 0, len(st.refusals))
		for code, n := range st.refusals {
			topRefusals = append(topRefusals, RefusalCount{Code: code, Count: n})
		}
		sort.Slice(topRefusals, func(i, j int) bool {
			if topRefusals[i].Count != topRefusals[j].Count {
				return topRefusals[i].Count > topRefusals[j].Count
			}
			return topRefusals[i].Code < topRefusals[j].Code
		})
		if len(topRefusals) > functionalTopRefusalsLimit {
			topRefusals = topRefusals[:functionalTopRefusalsLimit]
		}
		out = append(out, FunctionalEndpointStat{
			Route:       key.route,
			Method:      key.method,
			Count:       st.count,
			OKCount:     st.okCount,
			Err4xx:      st.err4xx,
			Err5xx:      st.err5xx,
			P50Ms:       percentileMs(st.samples, 0.50),
			P95Ms:       percentileMs(st.samples, 0.95),
			TopRefusals: topRefusals,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].Route != out[j].Route {
			return out[i].Route < out[j].Route
		}
		return out[i].Method < out[j].Method
	})
	return out
}

type refusalCodeSetter interface {
	SetRefusalCode(code string)
}

type routePatternSetter interface {
	SetRoutePattern(pattern string)
}

func recordRoutePattern(w http.ResponseWriter, pattern string) {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return
	}
	for cur := w; cur != nil; {
		if setter, ok := cur.(routePatternSetter); ok {
			setter.SetRoutePattern(p)
			return
		}
		unwrapper, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		cur = unwrapper.Unwrap()
	}
}

func recordRefusalCode(w http.ResponseWriter, code string) {
	c := sanitizeRefusalCode(code)
	if c == "" {
		return
	}
	for cur := w; cur != nil; {
		if setter, ok := cur.(refusalCodeSetter); ok {
			setter.SetRefusalCode(c)
			return
		}
		unwrapper, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		cur = unwrapper.Unwrap()
	}
}
