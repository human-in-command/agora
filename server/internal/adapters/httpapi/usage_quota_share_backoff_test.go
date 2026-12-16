package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestResolveUsageRangePresetsAndCustom(t *testing.T) {
	t.Parallel()
	rt := &Router{}
	now := time.Date(2026, 12, 14, 10, 45, 22, 0, time.UTC)

	req := httptest.NewRequest(http.MethodGet, "/api/v3/ui/usage?window=30d", nil)
	since, until, win, custom, err := rt.resolveUsageRange(req, now)
	if err != nil || custom || win.Name != "30d" || win.Bars() != 60 || until.Sub(since) != 30*24*time.Hour {
		t.Fatalf("30d range = since=%v until=%v win=%+v custom=%v err=%v", since, until, win, custom, err)
	}

	reqCustom := httptest.NewRequest(http.MethodGet, "/api/v3/ui/usage?from=2026-12-13T22:00:00Z&to=2026-12-14T10:00:00Z", nil)
	since, until, win, custom, err = rt.resolveUsageRange(reqCustom, now)
	if err != nil || !custom || win.Name != "custom" || until.Sub(since) != 12*time.Hour {
		t.Fatalf("custom range = since=%v until=%v win=%+v custom=%v err=%v", since, until, win, custom, err)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "/api/v3/ui/usage?from=2026-12-14T10:00:00Z&to=2026-12-13T22:00:00Z", nil)
	if _, _, _, _, err = rt.resolveUsageRange(reqBad, now); err == nil {
		t.Fatalf("expected error when from >= to")
	}
}

func TestEnrichQuotaAccountEntryBackoffAndUsageSummaries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	st := domain.AdvanceAccountBackoff(nil, "HTTP 503", now.Add(-2*time.Minute), nil)
	caps := domain.WriteAccountBackoff([]byte(`{"plan":"free"}`), &st)

	summary := ports.OwnerAccountUsageSummary{
		ByAccount: map[int64]ports.AccountUsageSummary{
			5: {
				Last24h: ports.AccountUsageBucket{Tokens: 308000, Requests: 32, Sessions: 4},
				Last7d:  ports.AccountUsageBucket{Tokens: 1120000, Requests: 118, Sessions: 15},
				Daily7d: [7]int64{10, 20, 30, 40, 50, 60, 308000},
			},
		},
		ByProvider: map[string]ports.AccountUsageSummary{},
	}

	entry := &uiQuotaAccountItem{}
	enrichQuotaAccountEntry(entry, 5, "opencode", caps, summary, now)

	if entry.RetryAt == nil || entry.RetryAttempt != 1 || entry.RetryReason == nil || *entry.RetryReason != "HTTP 503" {
		t.Fatalf("unexpected retry fields: %+v", entry)
	}
	if entry.Usage24h.Tokens != 308000 || entry.Usage24h.Requests != 32 {
		t.Fatalf("unexpected usage_24h: %+v", entry.Usage24h)
	}
	if entry.Usage7d.Tokens != 1120000 {
		t.Fatalf("unexpected usage_7d: %+v", entry.Usage7d)
	}
	if len(entry.Usage7d.Daily) != 7 || entry.Usage7d.Daily[6] != 308000 {
		t.Fatalf("unexpected usage_7d.daily: %+v", entry.Usage7d.Daily)
	}
}
