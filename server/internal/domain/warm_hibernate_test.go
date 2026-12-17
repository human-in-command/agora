package domain

import (
	"testing"
	"time"
)

func TestDefaultWarmHibernateSettings(t *testing.T) {
	s := DefaultWarmHibernateSettings()
	if s.Enabled {
		t.Fatal("WarmHibernate must be disabled by default")
	}
	if s.EffectiveIdleMinutes() != WarmHibernateDefaultIdleMinutes {
		t.Fatalf("default idle minutes = %d, want %d", s.EffectiveIdleMinutes(), WarmHibernateDefaultIdleMinutes)
	}
	if s.EffectiveContextMin() != WarmHibernateDefaultContextMin {
		t.Fatalf("default context min = %d, want %d", s.EffectiveContextMin(), WarmHibernateDefaultContextMin)
	}
	if s.EffectiveFallbackRequests() != WarmHibernateDefaultFallbackRequests {
		t.Fatalf("default fallback requests = %d, want %d", s.EffectiveFallbackRequests(), WarmHibernateDefaultFallbackRequests)
	}
	if s.EffectiveFallbackTokens() != WarmHibernateDefaultFallbackTokens {
		t.Fatalf("default fallback tokens = %d, want %d", s.EffectiveFallbackTokens(), WarmHibernateDefaultFallbackTokens)
	}
}

func TestEvaluateWarmHibernate_FillGaugeAndIdleDelay(t *testing.T) {
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{
		Enabled:     true,
		IdleMinutes: 45,
		ContextMin:  50000,
	}
	base := WarmHibernateCandidate{
		SessionID:       10,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-45 * time.Minute),
		MetricNature:    "fill",
		ContextUsed:     intPtr(50000),
	}

	// Exact boundary: idle == 45m and context == 50000 -> eligible.
	dec := EvaluateWarmHibernate(settings, base, now)
	if !dec.Eligible || dec.FloorKind != "fill" {
		t.Fatalf("expected eligible fill decision, got %+v", dec)
	}
	if dec.TriggerContext == nil || *dec.TriggerContext != 50000 || dec.TriggerThreshold == nil || *dec.TriggerThreshold != 50000 {
		t.Fatalf("unexpected trigger values: %+v", dec)
	}

	// Below idle delay (44m59s) -> skipped.
	notIdle := base
	notIdle.LastActivityAt = now.Add(-44*time.Minute - 59*time.Second)
	if got := EvaluateWarmHibernate(settings, notIdle, now); got.Eligible || got.SkipReason != "not_idle_enough" {
		t.Fatalf("expected not_idle_enough, got %+v", got)
	}

	// Reliable fill gauge below floor must NOT fall back to requests or cumulative tokens.
	belowFill := base
	belowFill.ContextUsed = intPtr(49999)
	belowFill.TokensRequestCount = intPtr(500)
	belowFill.ActivityCumulativeToks = 900000
	if got := EvaluateWarmHibernate(settings, belowFill, now); got.Eligible || got.SkipReason != "below_floor" {
		t.Fatalf("reliable fill gauge below floor must skip, got %+v", got)
	}
}

func TestEvaluateWarmHibernate_FallbackWithoutReliableFillGauge(t *testing.T) {
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{
		Enabled:          true,
		IdleMinutes:      30,
		ContextMin:       50000,
		FallbackRequests: intPtr(12),
		FallbackTokens:   int64Ptr(120000),
	}
	base := WarmHibernateCandidate{
		SessionID:       20,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-35 * time.Minute),
		MetricNature:    "cumulative", // not a reliable fill gauge (e.g. ZDR tool)
	}

	// Below both fallback floors -> skip.
	below := base
	below.TokensRequestCount = intPtr(11)
	below.ActivityCumulativeToks = 119999
	if got := EvaluateWarmHibernate(settings, below, now); got.Eligible || got.SkipReason != "below_floor" {
		t.Fatalf("expected below_floor, got %+v", got)
	}

	// Meets fallback_requests floor -> eligible.
	byReqs := base
	byReqs.TokensRequestCount = intPtr(12)
	if got := EvaluateWarmHibernate(settings, byReqs, now); !got.Eligible || got.FloorKind != "fallback_requests" {
		t.Fatalf("expected fallback_requests eligible, got %+v", got)
	}

	// Meets fallback_tokens floor (input + output + cache_write in activity_minutes) -> eligible.
	byToks := base
	byToks.MetricNature = ""
	byToks.ActivityCumulativeToks = 120000
	if got := EvaluateWarmHibernate(settings, byToks, now); !got.Eligible || got.FloorKind != "fallback_tokens" {
		t.Fatalf("expected fallback_tokens eligible, got %+v", got)
	}
}

func TestEvaluateWarmHibernate_Exclusions(t *testing.T) {
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{
		Enabled:     true,
		IdleMinutes: 45,
		ContextMin:  50000,
	}
	base := WarmHibernateCandidate{
		SessionID:       30,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-60 * time.Minute),
		MetricNature:    "fill",
		ContextUsed:     intPtr(80000),
	}

	cases := []struct {
		name   string
		mutate func(*WarmHibernateSettings, *WarmHibernateCandidate)
		want   string
	}{
		{"disabled", func(s *WarmHibernateSettings, _ *WarmHibernateCandidate) { s.Enabled = false }, "disabled"},
		{"ended", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.SessionEnded = true }, "session_ended"},
		{"excluded", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.AutoSuccessorExcluded = true }, "excluded"},
		{"not_launched_by_agora", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.LaunchedByAgora = false }, "not_launched_by_agora"},
		{"active_handoff", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.HasActiveHandoff = true }, "active_handoff"},
		{"already_relayed", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.AlreadyRelayed = true }, "already_relayed"},
		{"pending_terminate", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.HasPendingTerminate = true }, "pending_terminate"},
		{"no_open_thread", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.HasOpenThread = false }, "no_open_thread"},
		{"in_turn", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.InTurn = true }, "in_turn"},
		{"zero_activity", func(_ *WarmHibernateSettings, c *WarmHibernateCandidate) { c.LastActivityAt = time.Time{} }, "not_idle_enough"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := settings
			c := base
			tc.mutate(&s, &c)
			got := EvaluateWarmHibernate(s, c, now)
			if got.Eligible || got.SkipReason != tc.want {
				t.Fatalf("case %s: got %+v, want skip %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestValidateWarmHibernateSettingsUpdate(t *testing.T) {
	if err := ValidateWarmHibernateSettingsUpdate(intPtr(10), intPtr(10000), intPtr(1), int64Ptr(1000)); err != nil {
		t.Fatalf("valid lower bounds rejected: %v", err)
	}
	if err := ValidateWarmHibernateSettingsUpdate(intPtr(240), intPtr(500000), intPtr(10000), int64Ptr(100000000)); err != nil {
		t.Fatalf("valid upper bounds rejected: %v", err)
	}
	if err := ValidateWarmHibernateSettingsUpdate(intPtr(9), nil, nil, nil); err == nil {
		t.Fatal("expected error for idle_minutes < 10")
	}
	if err := ValidateWarmHibernateSettingsUpdate(intPtr(241), nil, nil, nil); err == nil {
		t.Fatal("expected error for idle_minutes > 240")
	}
	if err := ValidateWarmHibernateSettingsUpdate(nil, intPtr(9999), nil, nil); err == nil {
		t.Fatal("expected error for context_min < 10000")
	}
	if err := ValidateWarmHibernateSettingsUpdate(nil, intPtr(500001), nil, nil); err == nil {
		t.Fatal("expected error for context_min > 500000")
	}
	if err := ValidateWarmHibernateSettingsUpdate(nil, nil, intPtr(0), nil); err == nil {
		t.Fatal("expected error for fallback_requests < 1")
	}
	if err := ValidateWarmHibernateSettingsUpdate(nil, nil, nil, int64Ptr(999)); err == nil {
		t.Fatal("expected error for fallback_tokens < 1000")
	}
}

func TestEvaluateWarmHibernate_AbandonCooldownAndBreaker(t *testing.T) {
	now := time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{
		Enabled:     true,
		IdleMinutes: 45,
		ContextMin:  50000,
	}
	base := WarmHibernateCandidate{
		SessionID:       40,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-90 * time.Minute),
		MetricNature:    "fill",
		ContextUsed:     intPtr(80000),
	}

	// Single abandoned hibernate handoff 59m ago -> skipped by 1h cooldown.
	recent := now.Add(-59 * time.Minute)
	inCooldown := base
	inCooldown.AbandonedHibernateCount = 1
	inCooldown.LastAbandonedHibernateAt = &recent
	if got := EvaluateWarmHibernate(settings, inCooldown, now); got.Eligible || got.SkipReason != "hibernate_abandon_cooldown" {
		t.Fatalf("expected hibernate_abandon_cooldown at +59m, got %+v", got)
	}

	// Single abandoned hibernate handoff exactly 1h ago -> eligible again.
	expired := now.Add(-WarmHibernateAbandonCooldown)
	afterCooldown := base
	afterCooldown.AbandonedHibernateCount = 1
	afterCooldown.LastAbandonedHibernateAt = &expired
	if got := EvaluateWarmHibernate(settings, afterCooldown, now); !got.Eligible || got.FloorKind != "fill" {
		t.Fatalf("expected eligible after 1h cooldown, got %+v", got)
	}

	// Two abandoned hibernate handoffs even long ago -> circuit breaker tripped.
	longAgo := now.Add(-6 * time.Hour)
	tripped := base
	tripped.AbandonedHibernateCount = WarmHibernateMaxAbandons
	tripped.LastAbandonedHibernateAt = &longAgo
	if got := EvaluateWarmHibernate(settings, tripped, now); got.Eligible || got.SkipReason != "hibernate_breaker_tripped" {
		t.Fatalf("expected hibernate_breaker_tripped at %d abandons, got %+v", WarmHibernateMaxAbandons, got)
	}
}

func TestEvaluateWarmHibernate_WokenSessionHasNoLifetimeImmunity(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{
		Enabled:     true,
		IdleMinutes: 45,
		ContextMin:  50000,
	}
	// A session born from a wake of a hibernation 30 minutes earlier: it used
	// to be immune for life; only the normal idle threshold now decides.
	base := WarmHibernateCandidate{
		SessionID:       50,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-90 * time.Minute),
		MetricNature:    "fill",
		ContextUsed:     intPtr(80000),
	}
	if got := EvaluateWarmHibernate(settings, base, now); !got.Eligible {
		t.Fatalf("idle woken session must be eligible again, got %+v", got)
	}

	// Still actively working (last activity 5 minutes ago): not idle enough.
	active := base
	active.LastActivityAt = now.Add(-5 * time.Minute)
	if got := EvaluateWarmHibernate(settings, active, now); got.Eligible || got.SkipReason != "not_idle_enough" {
		t.Fatalf("active woken session must stay awake, got %+v", got)
	}

	// In turn: never hibernated either.
	inTurn := base
	inTurn.InTurn = true
	if got := EvaluateWarmHibernate(settings, inTurn, now); got.Eligible || got.SkipReason != "in_turn" {
		t.Fatalf("in-turn woken session must stay awake, got %+v", got)
	}
}

func TestWarmHibernateDeliverySkipReason(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)
	ended := now
	held := now
	cases := map[string]struct {
		st   DeliverySessionState
		want string
	}{
		"deliverable":   {st: DeliverySessionState{Deliverer: "connector"}, want: ""},
		"session ended": {st: DeliverySessionState{Deliverer: "connector", EndedAt: &ended}, want: "session_ended"},
		"credit paused": {st: DeliverySessionState{Deliverer: "connector", CreditPaused: true}, want: "delivery_credit_paused"},
		"suspended":     {st: DeliverySessionState{Deliverer: "connector", Suspended: true}, want: "delivery_suspended"},
		"held":          {st: DeliverySessionState{Deliverer: "connector", HeldAt: &held}, want: "delivery_held"},
		"blocked":       {st: DeliverySessionState{Deliverer: "connector", DeliveryBlocked: " quota "}, want: "delivery_blocked"},
		"no connector":  {st: DeliverySessionState{}, want: "delivery_unavailable"},
	}
	for name, tc := range cases {
		if got := WarmHibernateDeliverySkipReason(tc.st); got != tc.want {
			t.Errorf("%s: skip reason = %q, want %q", name, got, tc.want)
		}
	}
}

func TestEvaluateWarmHibernateSkipsUndeliverableSessions(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	settings := WarmHibernateSettings{Enabled: true, IdleMinutes: 45, ContextMin: 50000}
	base := WarmHibernateCandidate{
		SessionID:       60,
		LaunchedByAgora: true,
		HasOpenThread:   true,
		LastActivityAt:  now.Add(-90 * time.Minute),
		MetricNature:    "fill",
		ContextUsed:     intPtr(80000),
	}
	if got := EvaluateWarmHibernate(settings, base, now); !got.Eligible {
		t.Fatalf("deliverable session must be eligible, got %+v", got)
	}
	for _, reason := range []string{
		"session_ended", "delivery_credit_paused", "delivery_suspended",
		"delivery_held", "delivery_blocked", "delivery_unavailable",
	} {
		cand := base
		cand.DeliverySkipReason = reason
		if got := EvaluateWarmHibernate(settings, cand, now); got.Eligible || got.SkipReason != reason {
			t.Fatalf("skip reason %q must block hibernation, got %+v", reason, got)
		}
	}
}
