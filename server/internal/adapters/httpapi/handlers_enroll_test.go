package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestEnrollRequestRateLimitedPerIP(t *testing.T) {
	t.Parallel()

	clk := ports.NewFakeClock(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	rt := &Router{
		deps: Dependencies{
			Clock:   clk,
			Logger:  logger,
			Metrics: NewMetrics(nil),
		},
		mux:              http.NewServeMux(),
		installMemLimits: make(map[string]ports.RateLimitState),
	}
	rt.registerRoutes()

	do := func(path, body string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := do("/api/v3/enroll", "{not json"); code != http.StatusUnprocessableEntity {
		t.Fatalf("first enroll request status = %d, want 422", code)
	}
	for i := 1; i < enrollRequestIPRateLimit; i++ {
		if code := do("/api/v3/enroll", "{not json"); code != http.StatusUnprocessableEntity {
			t.Fatalf("enroll request %d status = %d, want 422", i+1, code)
		}
	}

	if code := do("/api/v3/enroll", `{"machine":"laptop","account":"someone","kind":"machine"}`); code != http.StatusTooManyRequests {
		t.Fatalf("enroll request beyond budget status = %d, want 429", code)
	}

	if code := do("/api/v3/enroll/token", "{not json"); code == http.StatusTooManyRequests {
		t.Fatal("token exchange refused as rate-limited, want its own budget")
	}
}

type stubUIRepo struct {
	ports.UIRepository
	forYou ports.UIForYouData
}

func (s *stubUIRepo) GetForYou(context.Context, int64, bool, time.Time) (ports.UIForYouData, error) {
	return s.forYou, nil
}

func TestAdminListEnrollmentsHidesExpired(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	repo := &stubUIRepo{forYou: ports.UIForYouData{
		PendingEnrollments: []domain.Enrollment{
			{UserCode: "a1b2c3", MachineName: "laptop", State: "pending", RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(9 * time.Minute)},
			{UserCode: "d4e5f6", MachineName: "desk", State: "pending", RequestedAt: now.Add(-20 * time.Minute), ExpiresAt: now.Add(-time.Minute)},
			{UserCode: "g7h8i9", MachineName: "box", State: "approved", RequestedAt: now.Add(-30 * time.Minute), ExpiresAt: now.Add(-10 * time.Minute)},
		},
	}}
	rt := &Router{
		deps: Dependencies{
			Clock:   clk,
			Logger:  logger,
			Metrics: NewMetrics(nil),
			UI:      app.NewUIService(repo, clk, "test"),
		},
		mux: http.NewServeMux(),
	}
	rt.registerRoutes()

	admin := domain.Actor{Kind: domain.ActorOperator, UserID: 1, PlatformAdmin: true}
	listCodes := func(query string) []string {
		req := withActor(httptest.NewRequest(http.MethodGet, "/api/v3/admin/enrollments"+query, nil), admin)
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v3/admin/enrollments%s status = %d: %s", query, rec.Code, rec.Body.String())
		}
		var resp struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		codes := make([]string, 0, len(resp.Items))
		for _, item := range resp.Items {
			codes = append(codes, item["user_code"].(string))
		}
		return codes
	}

	if got := listCodes(""); len(got) != 1 || got[0] != "a1b2c3" {
		t.Errorf("default desk view lists %v, want [a1b2c3]", got)
	}
	if got := listCodes("?state=all"); len(got) != 1 || got[0] != "a1b2c3" {
		t.Errorf("state=all lists %v, want [a1b2c3]", got)
	}
	if got := listCodes("?state=approved"); len(got) != 0 {
		t.Errorf("state=approved lists %v, want none (the only approved enrollment has expired)", got)
	}
}
