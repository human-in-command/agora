package httpapi

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	telemetryMaxRouteSamples = 128
	telemetryMaxFrontRecent  = 100
	telemetryMaxFrontBatch   = 50
	telemetryMaxJSErrorLen   = 500
)

type routeLatencyStats struct {
	count   int64
	errors  int64
	sumMs   float64
	maxMs   float64
	samples []float64
	cursor  int
}

func (s *routeLatencyStats) add(durMs float64, isErr bool) {
	s.count++
	if isErr {
		s.errors++
	}
	s.sumMs += durMs
	if durMs > s.maxMs {
		s.maxMs = durMs
	}
	if len(s.samples) < telemetryMaxRouteSamples {
		s.samples = append(s.samples, durMs)
	} else {
		s.samples[s.cursor] = durMs
		s.cursor = (s.cursor + 1) % telemetryMaxRouteSamples
	}
}

func percentileMs(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := make([]float64, len(samples))
	copy(cp, samples)
	sort.Float64s(cp)
	idx := int(math.Ceil(p*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return round2(cp[idx])
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

type frontKindViewKey struct {
	kind string
	view string
}

// uiTelemetryCollector keeps a lightweight bounded in-memory snapshot of
// per-route server latencies and front-end anomaly beacons.
type uiTelemetryCollector struct {
	mu              sync.Mutex
	startedAt       time.Time
	routes          map[string]*routeLatencyStats
	frontTotal      int64
	frontByKindView map[frontKindViewKey]int64
	frontRecent     []map[string]any
}

func newUITelemetryCollector(now time.Time) *uiTelemetryCollector {
	return &uiTelemetryCollector{
		startedAt:       now.UTC(),
		routes:          make(map[string]*routeLatencyStats),
		frontByKindView: make(map[frontKindViewKey]int64),
		frontRecent:     make([]map[string]any, 0, telemetryMaxFrontRecent),
	}
}

func isTelemetryExcludedPath(path string) bool {
	return path == "/healthz" ||
		path == "/metrics" ||
		strings.HasPrefix(path, "/api/v3/ui/telemetry")
}

// RecordHTTP records one completed HTTP request duration and status.
func (c *uiTelemetryCollector) RecordHTTP(method, route, path string, status int, dur time.Duration) {
	if c == nil || isTelemetryExcludedPath(path) {
		return
	}
	key := method + " " + route
	durMs := float64(dur.Microseconds()) / 1000.0
	isErr := status >= 500

	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.routes[key]
	if !ok {
		st = &routeLatencyStats{samples: make([]float64, 0, 16)}
		c.routes[key] = st
	}
	st.add(durMs, isErr)
}

// RecordFront ingests a bounded batch of front-end anomaly events.
func (c *uiTelemetryCollector) RecordFront(events []map[string]any, now time.Time) int {
	if c == nil || len(events) == 0 {
		return 0
	}
	if len(events) > telemetryMaxFrontBatch {
		events = events[:telemetryMaxFrontBatch]
	}
	ts := now.UTC().Format(time.RFC3339Nano)

	c.mu.Lock()
	defer c.mu.Unlock()

	kept := 0
	for _, ev := range events {
		if ev == nil {
			continue
		}
		kind := firstStringField(ev, "kind", "genre", "type")
		if kind == "" {
			kind = "unknown"
		}
		view := firstStringField(ev, "view", "vue")
		if view == "" {
			view = "unknown"
		}
		entry := make(map[string]any, len(ev)+1)
		for k, v := range ev {
			if (kind == "js_error" || kind == "js_unhandled_rejection") && (k == "detail" || k == "details" || k == "message") {
				if s, ok := v.(string); ok {
					entry[k] = truncateRunes(strings.TrimSpace(s), telemetryMaxJSErrorLen)
					continue
				}
			}
			entry[k] = v
		}
		entry["received_at"] = ts

		c.frontTotal++
		c.frontByKindView[frontKindViewKey{kind: kind, view: view}]++
		if len(c.frontRecent) >= telemetryMaxFrontRecent {
			copy(c.frontRecent, c.frontRecent[1:])
			c.frontRecent[len(c.frontRecent)-1] = entry
		} else {
			c.frontRecent = append(c.frontRecent, entry)
		}
		kept++
	}
	return kept
}

// Snapshot returns the current in-memory telemetry view.
func (c *uiTelemetryCollector) Snapshot(now time.Time) map[string]any {
	nowUTC := now.UTC()
	if c == nil {
		return map[string]any{
			"server_time": nowUTC.Format(time.RFC3339Nano),
			"uptime_s":    0.0,
			"back":        map[string]any{"routes": []any{}},
			"front_serveur": map[string]any{
				"total_evenements": 0,
				"par_genre_vue":    []any{},
				"recents":          []any{},
			},
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	uptime := nowUTC.Sub(c.startedAt).Seconds()
	if uptime < 0 {
		uptime = 0
	}

	routeList := make([]map[string]any, 0, len(c.routes))
	var totalReqs, totalErrs int64
	for key, st := range c.routes {
		totalReqs += st.count
		totalErrs += st.errors
		avg := 0.0
		if st.count > 0 {
			avg = round2(st.sumMs / float64(st.count))
		}
		routeList = append(routeList, map[string]any{
			"route":  key,
			"count":  st.count,
			"errors": st.errors,
			"avg_ms": avg,
			"p50_ms": percentileMs(st.samples, 0.50),
			"p95_ms": percentileMs(st.samples, 0.95),
			"max_ms": round2(st.maxMs),
		})
	}
	sort.Slice(routeList, func(i, j int) bool {
		pi := routeList[i]["p95_ms"].(float64)
		pj := routeList[j]["p95_ms"].(float64)
		if pi != pj {
			return pi > pj
		}
		return routeList[i]["route"].(string) < routeList[j]["route"].(string)
	})

	byKindView := make([]map[string]any, 0, len(c.frontByKindView))
	for k, n := range c.frontByKindView {
		byKindView = append(byKindView, map[string]any{
			"kind":  k.kind,
			"view":  k.view,
			"count": n,
		})
	}
	sort.Slice(byKindView, func(i, j int) bool {
		ci := byKindView[i]["count"].(int64)
		cj := byKindView[j]["count"].(int64)
		if ci != cj {
			return ci > cj
		}
		return byKindView[i]["kind"].(string) < byKindView[j]["kind"].(string)
	})

	recents := make([]map[string]any, len(c.frontRecent))
	copy(recents, c.frontRecent)

	return map[string]any{
		"server_time": nowUTC.Format(time.RFC3339Nano),
		"uptime_s":    round2(uptime),
		"journal":     "",
		"seuils":      map[string]any{},
		"systeme":     map[string]any{},
		"back": map[string]any{
			"total_requests": totalReqs,
			"total_errors":   totalErrs,
			"routes":         routeList,
		},
		"front_serveur": map[string]any{
			"total_evenements": c.frontTotal,
			"par_genre_vue":    byKindView,
			"recents":          recents,
		},
	}
}

// Reset clears all in-memory telemetry counters and returns the fresh snapshot.
func (c *uiTelemetryCollector) Reset(now time.Time) map[string]any {
	if c != nil {
		c.mu.Lock()
		c.startedAt = now.UTC()
		c.routes = make(map[string]*routeLatencyStats)
		c.frontTotal = 0
		c.frontByKindView = make(map[frontKindViewKey]int64)
		c.frontRecent = c.frontRecent[:0]
		c.mu.Unlock()
	}
	return c.Snapshot(now)
}

func firstStringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func firstAnyField(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}
