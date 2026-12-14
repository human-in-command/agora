package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agora/server/db/migrations"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type memIncidentRepo struct {
	mu    sync.Mutex
	next  int64
	items []domain.ConnectorIncident
}

func (m *memIncidentRepo) InsertIncidents(_ context.Context, incidents []domain.ConnectorIncident) ([]domain.ConnectorIncident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.ConnectorIncident, 0, len(incidents))
	for _, inc := range incidents {
		m.next++
		inc.ID = m.next
		m.items = append(m.items, inc)
		out = append(out, inc)
	}
	return out, nil
}

func (m *memIncidentRepo) InsertIncidentIfAbsentForSession(_ context.Context, inc domain.ConnectorIncident) (*domain.ConnectorIncident, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.items {
		if existing.SessionCode == inc.SessionCode && existing.Kind == inc.Kind {
			return nil, false, nil
		}
	}
	m.next++
	inc.ID = m.next
	m.items = append(m.items, inc)
	saved := inc
	return &saved, true, nil
}

func (m *memIncidentRepo) ListIncidents(_ context.Context, filter domain.IncidentFilter) ([]domain.ConnectorIncident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var filtered []domain.ConnectorIncident
	for _, inc := range m.items {
		if filter.Since != nil && inc.CreatedAt.Before(*filter.Since) {
			continue
		}
		if filter.Kind != "" && inc.Kind != filter.Kind {
			continue
		}
		if filter.Severity != "" && inc.Severity != filter.Severity {
			continue
		}
		if filter.SessionCode != "" && inc.SessionCode != filter.SessionCode {
			continue
		}
		if filter.OwnerUserID != nil && (inc.OwnerUserID == nil || *inc.OwnerUserID != *filter.OwnerUserID) {
			continue
		}
		filtered = append(filtered, inc)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if !filtered[i].CreatedAt.Equal(filtered[j].CreatedAt) {
			return filtered[i].CreatedAt.After(filtered[j].CreatedAt)
		}
		return filtered[i].ID > filtered[j].ID
	})
	limit := domain.NormalizeIncidentLimit(filter.Limit)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	return filtered, nil
}

func (m *memIncidentRepo) CountRecentSessionIncidents(_ context.Context, since time.Time, kinds []string) ([]domain.SessionIncidentCount, error) {
	return nil, nil
}

func (m *memIncidentRepo) HasRecentStuckAlert(_ context.Context, sessionCode, reason string, since time.Time) (bool, error) {
	return false, nil
}

func TestMigration000014Embedded(t *testing.T) {
	t.Parallel()

	raw, err := fs.ReadFile(migrations.FS, "000014_connector_incidents.sql")
	if err != nil {
		t.Fatalf("read 000014_connector_incidents.sql: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS connector_incidents",
		"id BIGSERIAL PRIMARY KEY",
		"kind TEXT NOT NULL",
		"severity TEXT NOT NULL DEFAULT 'warning'",
		"details JSONB NOT NULL DEFAULT '{}'::jsonb",
		"CREATE INDEX IF NOT EXISTS idx_connector_incidents_created_at",
		"CREATE INDEX IF NOT EXISTS idx_connector_incidents_session_kind_created_at",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("migration 000014 missing %q", want)
		}
	}
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		if strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Errorf("migration 000014 must not use CONCURRENTLY in SQL: %s", trimmed)
		}
	}
}

func newIncidentTestRouter(t *testing.T, clk *ports.FakeClock) (*Router, *Metrics, *memIncidentRepo) {
	t.Helper()
	repo := &memIncidentRepo{}
	metrics := NewMetrics(nil)
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	svc := app.NewIncidentService(repo, clk, logger, metrics)
	rt := &Router{
		deps: Dependencies{
			Clock:     clk,
			Logger:    logger,
			Metrics:   metrics,
			Incidents: svc,
		},
		mux: http.NewServeMux(),
	}
	rt.registerRoutes()
	return rt, metrics, repo
}

func withActor(r *http.Request, actor domain.Actor) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), actorContextKey{}, actor))
}

func TestConnectorIncidentsIngestNormalizationTruncationAndMetrics(t *testing.T) {
	t.Parallel()

	baseTime := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(baseTime)
	rt, metrics, repo := newIncidentTestRouter(t, clk)

	machineActor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      1,
		MachineID:   42,
		MachineName: "box-1",
	}

	// 1. Single incident with unknown kind/severity, >500-rune UTF-8 message, and >4096-byte details.
	longMsg := strings.Repeat("é", 600)
	longDetails := map[string]any{
		"blob": strings.Repeat("x", 5000),
	}
	bodyBytes, _ := json.Marshal(map[string]any{
		"kind":         "totally_unbounded_user_kind_9999",
		"severity":     "super_duper_sev",
		"session_code": "abc12",
		"agent":        "claude",
		"tool":         "claude",
		"message":      longMsg,
		"details":      longDetails,
	})
	req := withActor(httptest.NewRequest(http.MethodPost, "/api/v3/connector/incidents", bytes.NewReader(bodyBytes)), machineActor)
	rec := httptest.NewRecorder()
	rt.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST single incident status = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	var singleResp struct {
		Accepted  int                        `json:"accepted"`
		Incidents []domain.ConnectorIncident `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &singleResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if singleResp.Accepted != 1 || len(singleResp.Incidents) != 1 {
		t.Fatalf("unexpected accepted=%d len=%d", singleResp.Accepted, len(singleResp.Incidents))
	}
	got := singleResp.Incidents[0]
	if got.Kind != domain.IncidentKindOther {
		t.Errorf("kind = %q, want %q", got.Kind, domain.IncidentKindOther)
	}
	if got.Severity != domain.IncidentSeverityWarning {
		t.Errorf("severity = %q, want %q", got.Severity, domain.IncidentSeverityWarning)
	}
	if got.Machine != "box-1" {
		t.Errorf("machine = %q, want box-1", got.Machine)
	}
	if utf8.RuneCountInString(got.Message) != domain.MaxIncidentMessageRunes {
		t.Errorf("message rune count = %d, want %d", utf8.RuneCountInString(got.Message), domain.MaxIncidentMessageRunes)
	}
	if len(got.Details) > domain.MaxIncidentDetailsBytes {
		t.Errorf("details bytes = %d, want <= %d", len(got.Details), domain.MaxIncidentDetailsBytes)
	}
	if !json.Valid(got.Details) {
		t.Errorf("details is not valid JSON: %s", string(got.Details))
	}
	if !strings.Contains(string(got.Details), `"truncated":true`) {
		t.Errorf("expected truncated marker in details: %s", string(got.Details))
	}
	if len(repo.items) != 1 || repo.items[0].OwnerUserID == nil || *repo.items[0].OwnerUserID != 1 {
		t.Fatalf("stored incident owner_user_id = %v, want 1", repo.items[0].OwnerUserID)
	}

	// 2. Batch ingestion with valid kinds at a later timestamp.
	clk.Advance(2 * time.Minute)
	batchPayload := `{"incidents":[
		{"kind":"shim_error","severity":"error","session_code":"s1","tool":"claude","message":"shim failed"},
		{"kind":"empty_turn","severity":"warning","session_code":"s2","tool":"zcode","message":"usage=0"}
	]}`
	req2 := withActor(httptest.NewRequest(http.MethodPost, "/api/v3/connector/incidents", strings.NewReader(batchPayload)), machineActor)
	rec2 := httptest.NewRecorder()
	rt.mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("POST batch status = %d, want 201: %s", rec2.Code, rec2.Body.String())
	}

	// 3. Verify GET filters (kind, severity, session_code, since relative minutes, limit) and ordering.
	reqList := withActor(httptest.NewRequest(http.MethodGet, "/api/v3/connector/incidents?limit=10", nil), machineActor)
	recList := httptest.NewRecorder()
	rt.mux.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET incidents status = %d, want 200", recList.Code)
	}
	var listResp struct {
		Incidents []domain.ConnectorIncident `json:"incidents"`
	}
	if err := json.Unmarshal(recList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Incidents) != 3 {
		t.Fatalf("len(incidents) = %d, want 3", len(listResp.Incidents))
	}
	if listResp.Incidents[0].Kind != "empty_turn" || listResp.Incidents[2].Kind != "other" {
		t.Errorf("unexpected order: %+v", listResp.Incidents)
	}

	// Filter by kind + session_code + relative since=1 (1 minute -> excludes the 2m-old incident).
	reqFilt := withActor(httptest.NewRequest(http.MethodGet, "/api/v3/connector/incidents?since=1&kind=shim_error&session_code=s1", nil), machineActor)
	recFilt := httptest.NewRecorder()
	rt.mux.ServeHTTP(recFilt, reqFilt)
	if recFilt.Code != http.StatusOK {
		t.Fatalf("GET filtered status = %d, want 200", recFilt.Code)
	}
	var filtResp struct {
		Incidents []domain.ConnectorIncident `json:"incidents"`
	}
	_ = json.Unmarshal(recFilt.Body.Bytes(), &filtResp)
	if len(filtResp.Incidents) != 1 || filtResp.Incidents[0].SessionCode != "s1" {
		t.Fatalf("unexpected filtered incidents: %+v", filtResp.Incidents)
	}

	// Operator can query /api/v3/ui/incidents; machine cannot.
	reqUIMachine := withActor(httptest.NewRequest(http.MethodGet, "/api/v3/ui/incidents", nil), machineActor)
	recUIMachine := httptest.NewRecorder()
	rt.mux.ServeHTTP(recUIMachine, reqUIMachine)
	if recUIMachine.Code != http.StatusForbidden {
		t.Fatalf("GET /api/v3/ui/incidents as machine = %d, want 403", recUIMachine.Code)
	}

	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	reqUIOp := withActor(httptest.NewRequest(http.MethodGet, "/api/v3/ui/incidents?severity=error", nil), opActor)
	recUIOp := httptest.NewRecorder()
	rt.mux.ServeHTTP(recUIOp, reqUIOp)
	if recUIOp.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/incidents as operator = %d, want 200", recUIOp.Code)
	}

	// 4. Verify Prometheus /metrics counters and cardinality safety.
	metrics.IncStuckSession(domain.StuckReasonBusyTimeout)
	metrics.IncStuckSession(domain.StuckReasonRepeatedFailures)

	recMetrics := httptest.NewRecorder()
	rt.mux.ServeHTTP(recMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recMetrics.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", recMetrics.Code)
	}
	body := recMetrics.Body.String()
	for _, want := range []string{
		`# TYPE agora_connector_incidents_total counter`,
		`agora_connector_incidents_total{kind="other",severity="warning"} 1`,
		`agora_connector_incidents_total{kind="shim_error",severity="error"} 1`,
		`agora_connector_incidents_total{kind="empty_turn",severity="warning"} 1`,
		`# TYPE agora_stuck_sessions_total counter`,
		`agora_stuck_sessions_total{reason="busy_timeout"} 1`,
		`agora_stuck_sessions_total{reason="repeated_failures"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in /metrics output:\n%s", want, body)
		}
	}
	if strings.Contains(body, "totally_unbounded_user_kind_9999") {
		t.Errorf("unbounded kind leaked into /metrics output")
	}
}

func TestConnectorIncidentsListIsScopedToOwner(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC))
	rt, _, repo := newIncidentTestRouter(t, clk)

	aliceMachine := domain.Actor{Kind: domain.ActorMachine, UserID: 101, MachineID: 11, MachineName: "laptop"}
	bobMachine := domain.Actor{Kind: domain.ActorMachine, UserID: 202, MachineID: 22, MachineName: "laptop"}

	aliceOwner, bobOwner := int64(101), int64(202)
	seed := []domain.ConnectorIncident{
		{Kind: domain.IncidentKindShimError, Severity: domain.IncidentSeverityError, Machine: "laptop", OwnerUserID: &aliceOwner, Message: "m1", OccurredAt: clk.Now(), CreatedAt: clk.Now()},
		{Kind: domain.IncidentKindEmptyTurn, Severity: domain.IncidentSeverityInfo, Machine: "laptop", OwnerUserID: &bobOwner, Message: "m2", OccurredAt: clk.Now(), CreatedAt: clk.Now()},
		{Kind: domain.IncidentKindOther, Severity: domain.IncidentSeverityWarning, Machine: "laptop", Message: "m3", OccurredAt: clk.Now(), CreatedAt: clk.Now()},
	}
	if _, err := repo.InsertIncidents(context.Background(), seed); err != nil {
		t.Fatal(err)
	}

	listAs := func(path string, actor domain.Actor) []domain.ConnectorIncident {
		req := withActor(httptest.NewRequest(http.MethodGet, path, nil), actor)
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s as actor %d = %d: %s", path, actor.UserID, rec.Code, rec.Body.String())
		}
		var resp struct {
			Incidents []domain.ConnectorIncident `json:"incidents"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		return resp.Incidents
	}
	messagesOf := func(incs []domain.ConnectorIncident) []string {
		out := make([]string, 0, len(incs))
		for _, inc := range incs {
			out = append(out, inc.Message)
		}
		sort.Strings(out)
		return out
	}

	if got := messagesOf(listAs("/api/v3/connector/incidents", bobMachine)); len(got) != 1 || got[0] != "m2" {
		t.Errorf("bob's machine sees %v, want [m2]", got)
	}

	if got := messagesOf(listAs("/api/v3/connector/incidents", aliceMachine)); len(got) != 1 || got[0] != "m1" {
		t.Errorf("alice's machine sees %v, want [m1]", got)
	}

	aliceOp := domain.Actor{Kind: domain.ActorOperator, UserID: 101}
	if got := messagesOf(listAs("/api/v3/ui/incidents", aliceOp)); len(got) != 1 || got[0] != "m1" {
		t.Errorf("alice as operator sees %v, want [m1]", got)
	}

	admin := domain.Actor{Kind: domain.ActorOperator, UserID: 999, PlatformAdmin: true}
	if got := listAs("/api/v3/ui/incidents", admin); len(got) != 3 {
		t.Errorf("platform admin sees %d incidents, want 3", len(got))
	}
	if got := listAs("/api/v3/connector/incidents", admin); len(got) != 3 {
		t.Errorf("platform admin via connector route sees %d incidents, want 3", len(got))
	}
}
