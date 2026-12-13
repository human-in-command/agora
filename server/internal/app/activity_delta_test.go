package app

import (
	"testing"
	"time"

	"agora/server/internal/domain"
)

func intPtr(v int) *int { return &v }

func TestComputeTokenDelta(t *testing.T) {
	// First send credits full cumulative snapshot.
	first := computeTokenDelta(nil, domain.SessionTokenBaseline{
		Input:      1000,
		Output:     200,
		CacheRead:  5000,
		CacheWrite: 300,
		Requests:   intPtr(4),
	})
	if first == nil {
		t.Fatal("expected non-nil delta on first send")
	}
	if first.Input != 1000 || first.Output != 200 || first.CacheRead != 5000 || first.CacheWrite != 300 {
		t.Fatalf("unexpected first delta: %+v", first)
	}
	if first.Requests == nil || *first.Requests != 4 {
		t.Fatalf("expected requests delta 4, got %+v", first.Requests)
	}

	// Incremental send computes exact difference.
	prev := &domain.SessionTokenBaseline{
		Input:      1000,
		Output:     200,
		CacheRead:  5000,
		CacheWrite: 300,
		Requests:   intPtr(4),
	}
	inc := computeTokenDelta(prev, domain.SessionTokenBaseline{
		Input:      1250,
		Output:     260,
		CacheRead:  5400,
		CacheWrite: 300,
		Requests:   intPtr(6),
	})
	if inc == nil {
		t.Fatal("expected non-nil delta on incremental send")
	}
	if inc.Input != 250 || inc.Output != 60 || inc.CacheRead != 400 || inc.CacheWrite != 0 {
		t.Fatalf("unexpected incremental delta: %+v", inc)
	}
	if inc.Requests == nil || *inc.Requests != 2 {
		t.Fatalf("expected requests delta 2, got %+v", inc.Requests)
	}

	// Counter going backwards resets baseline without crediting anything.
	reset := computeTokenDelta(prev, domain.SessionTokenBaseline{
		Input:      900,
		Output:     200,
		CacheRead:  5000,
		CacheWrite: 300,
		Requests:   intPtr(4),
	})
	if reset != nil {
		t.Fatalf("expected nil delta on counter decrease, got %+v", reset)
	}

	// Requests going backwards also resets baseline.
	reqReset := computeTokenDelta(prev, domain.SessionTokenBaseline{
		Input:      1000,
		Output:     200,
		CacheRead:  5000,
		CacheWrite: 300,
		Requests:   intPtr(2),
	})
	if reqReset != nil {
		t.Fatalf("expected nil delta on request decrease, got %+v", reqReset)
	}
}

func TestDistributeWorkingSeconds(t *testing.T) {
	base := time.Date(2026, 12, 2, 15, 0, 40, 0, time.UTC)

	// Non-working previous state credits nothing.
	if got := distributeWorkingSeconds("idle", &base, base.Add(30*time.Second)); len(got) != 0 {
		t.Fatalf("expected empty map for idle state, got %v", got)
	}

	// Working state splits across minute boundary (20s in 15:00, 30s in 15:01).
	now := base.Add(50 * time.Second)
	got := distributeWorkingSeconds("working", &base, now)
	m0 := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	m1 := time.Date(2026, 12, 2, 15, 1, 0, 0, time.UTC)
	if got[m0] != 20 || got[m1] != 30 {
		t.Fatalf("expected {15:00: 20, 15:01: 30}, got %v", got)
	}

	// Elapsed longer than activityWorkMaxDuration (150s) is capped at 150s.
	capped := distributeWorkingSeconds("working", &base, base.Add(10*time.Minute))
	total := 0
	for _, s := range capped {
		total += s
	}
	if total != 150 {
		t.Fatalf("expected capped total 150s, got %d (%v)", total, capped)
	}
}

func TestBuildActivityMinuteRecords(t *testing.T) {
	m0 := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	m1 := time.Date(2026, 12, 2, 15, 1, 0, 0, time.UTC)

	// All zero inputs produce no records.
	if recs := buildActivityMinuteRecords(42, m1, nil, &domain.SessionTokenBaseline{}, "high"); len(recs) != 0 {
		t.Fatalf("expected empty records for zero delta, got %+v", recs)
	}

	recs := buildActivityMinuteRecords(
		42,
		m1,
		map[time.Time]int{m0: 20, m1: 30},
		&domain.SessionTokenBaseline{Input: 100, Output: 25, Requests: intPtr(1)},
		"HIGH",
	)
	if len(recs) != 2 {
		t.Fatalf("expected 2 records, got %d", len(recs))
	}
	if !recs[0].Minute.Equal(m0) || recs[0].WorkingSeconds != 20 || recs[0].InputTokens != 0 || recs[0].Reasoning != "high" {
		t.Fatalf("unexpected first record: %+v", recs[0])
	}
	if !recs[1].Minute.Equal(m1) || recs[1].WorkingSeconds != 30 || recs[1].InputTokens != 100 || recs[1].OutputTokens != 25 || recs[1].Requests != 1 || recs[1].Reasoning != "high" {
		t.Fatalf("unexpected second record: %+v", recs[1])
	}
}
