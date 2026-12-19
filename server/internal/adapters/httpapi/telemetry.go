package httpapi

import (
	"encoding/json"
	"log/slog"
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

type frontTelemetryEntry struct {
	receivedAt time.Time
	fields     map[string]json.RawMessage
}

// uiTelemetryEmptyObject encodes as {}.
type uiTelemetryEmptyObject struct{}

// uiTelemetryRouteStat is one route's latency summary in GET /api/v3/ui/telemetry.
// All fields are always present.
type uiTelemetryRouteStat struct {
	AvgMs  float64 `json:"avg_ms"`
	Count  int64   `json:"count"`
	Errors int64   `json:"errors"`
	MaxMs  float64 `json:"max_ms"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	Route  string  `json:"route"`
}

// uiTelemetryBack is the server-side latency section of GET /api/v3/ui/telemetry.
// routes is always [] (never null); total_errors and total_requests are absent
// when the collector is nil.
type uiTelemetryBack struct {
	Routes        []uiTelemetryRouteStat `json:"routes"`
	TotalErrors   *int64                 `json:"total_errors,omitempty"`
	TotalRequests *int64                 `json:"total_requests,omitempty"`
}

// uiTelemetryKindViewCount is one (kind, view) counter in GET /api/v3/ui/telemetry.
// All fields are always present.
type uiTelemetryKindViewCount struct {
	Count int64  `json:"count"`
	Kind  string `json:"kind"`
	View  string `json:"view"`
}

// uiTelemetryFrontServer is the front-end beacon section of GET /api/v3/ui/telemetry.
// par_genre_vue and recents are always [] (never null); each entry in recents is
// free-form JSON by nature.
type uiTelemetryFrontServer struct {
	ByKindView  []uiTelemetryKindViewCount   `json:"par_genre_vue"`
	Recents     []map[string]json.RawMessage `json:"recents"`
	TotalEvents int64                        `json:"total_evenements"`
}

// uiTelemetrySnapshot is GET /api/v3/ui/telemetry and POST /api/v3/ui/telemetry/reset.
// journal, seuils and systeme are absent when the collector is nil, and empty
// string / {} otherwise.
type uiTelemetrySnapshot struct {
	Back        uiTelemetryBack         `json:"back"`
	FrontServer uiTelemetryFrontServer  `json:"front_serveur"`
	Journal     *string                 `json:"journal,omitempty"`
	ServerTime  string                  `json:"server_time"`
	Thresholds  *uiTelemetryEmptyObject `json:"seuils,omitempty"`
	System      *uiTelemetryEmptyObject `json:"systeme,omitempty"`
	UptimeS     float64                 `json:"uptime_s"`
}

// uiTelemetryCollector keeps a lightweight bounded in-memory snapshot of
// per-route server latencies and front-end anomaly beacons.
type uiTelemetryCollector struct {
	mu              sync.Mutex
	startedAt       time.Time
	routes          map[string]*routeLatencyStats
	frontTotal      int64
	frontByKindView map[frontKindViewKey]int64
	frontRecent     []frontTelemetryEntry
}

func newUITelemetryCollector(now time.Time) *uiTelemetryCollector {
	return &uiTelemetryCollector{
		startedAt:       now.UTC(),
		routes:          make(map[string]*routeLatencyStats),
		frontByKindView: make(map[frontKindViewKey]int64),
		frontRecent:     make([]frontTelemetryEntry, 0, telemetryMaxFrontRecent),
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
func (c *uiTelemetryCollector) RecordFront(events []map[string]json.RawMessage, now time.Time) int {
	if c == nil || len(events) == 0 {
		return 0
	}
	if len(events) > telemetryMaxFrontBatch {
		events = events[:telemetryMaxFrontBatch]
	}
	nowUTC := now.UTC()
	ts := nowUTC.Format(time.RFC3339Nano)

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
		rawEntry := make(map[string]json.RawMessage, len(ev)+1)
		for k, v := range ev {
			rawEntry[k] = truncateFrontEventField(kind, k, v)
		}
		rawEntry["received_at"] = unescapedJSON(ts)
		entry := frontTelemetryEntry{
			receivedAt: nowUTC,
			fields:     canonicalRawMap(rawEntry),
		}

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

func truncateFrontEventField(kind, key string, raw json.RawMessage) json.RawMessage {
	if (kind != "js_error" && kind != "js_unhandled_rejection") ||
		(key != "detail" && key != "details" && key != "message") {
		return raw
	}
	var s *string
	if json.Unmarshal(raw, &s) == nil && s != nil {
		return unescapedJSON(truncateRunes(strings.TrimSpace(*s), telemetryMaxJSErrorLen))
	}
	return raw
}

// Snapshot returns the current in-memory telemetry view.
func (c *uiTelemetryCollector) Snapshot(now time.Time) uiTelemetrySnapshot {
	nowUTC := now.UTC()
	if c == nil {
		return uiTelemetrySnapshot{
			ServerTime: nowUTC.Format(time.RFC3339Nano),
			UptimeS:    0.0,
			Back: uiTelemetryBack{
				Routes: make([]uiTelemetryRouteStat, 0),
			},
			FrontServer: uiTelemetryFrontServer{
				TotalEvents: 0,
				ByKindView:  make([]uiTelemetryKindViewCount, 0),
				Recents:     make([]map[string]json.RawMessage, 0),
			},
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	uptime := nowUTC.Sub(c.startedAt).Seconds()
	if uptime < 0 {
		uptime = 0
	}

	routeList := make([]uiTelemetryRouteStat, 0, len(c.routes))
	var totalReqs, totalErrs int64
	for key, st := range c.routes {
		totalReqs += st.count
		totalErrs += st.errors
		avg := 0.0
		if st.count > 0 {
			avg = round2(st.sumMs / float64(st.count))
		}
		routeList = append(routeList, uiTelemetryRouteStat{
			Route:  key,
			Count:  st.count,
			Errors: st.errors,
			AvgMs:  avg,
			P50Ms:  percentileMs(st.samples, 0.50),
			P95Ms:  percentileMs(st.samples, 0.95),
			MaxMs:  round2(st.maxMs),
		})
	}
	sort.Slice(routeList, func(i, j int) bool {
		if routeList[i].P95Ms != routeList[j].P95Ms {
			return routeList[i].P95Ms > routeList[j].P95Ms
		}
		return routeList[i].Route < routeList[j].Route
	})

	byKindView := make([]uiTelemetryKindViewCount, 0, len(c.frontByKindView))
	for k, n := range c.frontByKindView {
		byKindView = append(byKindView, uiTelemetryKindViewCount{
			Kind:  k.kind,
			View:  k.view,
			Count: n,
		})
	}
	sort.Slice(byKindView, func(i, j int) bool {
		if byKindView[i].Count != byKindView[j].Count {
			return byKindView[i].Count > byKindView[j].Count
		}
		if byKindView[i].Kind != byKindView[j].Kind {
			return byKindView[i].Kind < byKindView[j].Kind
		}
		return byKindView[i].View < byKindView[j].View
	})

	recents := make([]map[string]json.RawMessage, 0, len(c.frontRecent))
	for _, ev := range c.frontRecent {
		recents = append(recents, ev.fields)
	}

	emptyJournal := ""
	return uiTelemetrySnapshot{
		ServerTime: nowUTC.Format(time.RFC3339Nano),
		UptimeS:    round2(uptime),
		Journal:    &emptyJournal,
		Thresholds: &uiTelemetryEmptyObject{},
		System:     &uiTelemetryEmptyObject{},
		Back: uiTelemetryBack{
			TotalRequests: &totalReqs,
			TotalErrors:   &totalErrs,
			Routes:        routeList,
		},
		FrontServer: uiTelemetryFrontServer{
			TotalEvents: c.frontTotal,
			ByKindView:  byKindView,
			Recents:     recents,
		},
	}
}

// Reset clears all in-memory telemetry counters and returns the fresh snapshot.
func (c *uiTelemetryCollector) Reset(now time.Time) uiTelemetrySnapshot {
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

func firstStringField(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			s = strings.TrimSpace(s)
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func firstRawSlogAttr(slogKey string, m map[string]json.RawMessage, keys ...string) slog.Attr {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || trimmed == "null" {
			continue
		}
		var n int64
		if json.Unmarshal(raw, &n) == nil {
			return slog.Int64(slogKey, n)
		}
		var f float64
		if json.Unmarshal(raw, &f) == nil {
			return slog.Float64(slogKey, f)
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return slog.String(slogKey, s)
		}
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			return slog.Bool(slogKey, b)
		}
		return slog.String(slogKey, trimmed)
	}
	return slog.Any(slogKey, nil)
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
