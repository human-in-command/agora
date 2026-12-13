package domain

import (
	"math"
	"testing"
	"time"
)

var shareModels = []AvailableModel{
	{ID: "a", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
	{ID: "g", Rank: StandardRank, Account: "google", Tool: "gemini"},
	{ID: "z", Rank: StandardRank, Account: "zai", Tool: "zcode"},
	{ID: "c", Rank: StandardRank, Account: "cursor", Tool: "cursor-agent"},
}

func filled(week float64) QuotaAccount {
	return QuotaAccount{Quotas: map[string]float64{"5h": week / 2, "week": week}}
}

func paced(now time.Time, win string, used float64, reset time.Time) QuotaAccount {
	return QuotaAccount{
		Quotas: map[string]float64{win: used},
		Resets: map[string]*time.Time{win: &reset},
		Now:    now,
	}
}

func assertNear(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s = %.4f, want %.4f (±%.4f)", label, got, want, tol)
	}
}

func TestLaunchesGoToTheHighestPaceForItsWeight(t *testing.T) {
	unread := QuotaAccount{}
	for name, tc := range map[string]struct {
		accounts map[string]QuotaAccount
		weights  map[string]LaunchWeight
		want     string
	}{
		"the highest pace without resets":     {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, nil, "google"},
		"twice as often":                      {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, map[string]LaunchWeight{"anthropic": WeightMore}, "anthropic"},
		"half as often":                       {map[string]QuotaAccount{"anthropic": filled(58), "google": filled(30)}, map[string]LaunchWeight{"google": WeightLess}, "anthropic"},
		"a month without reset uses share":    {map[string]QuotaAccount{"anthropic": filled(40), "google": {Quotas: map[string]float64{"month": 50}}}, nil, "anthropic"},
		"nearly full, whatever the weight":    {map[string]QuotaAccount{"anthropic": filled(90), "google": filled(89)}, map[string]LaunchWeight{"anthropic": WeightMore, "google": WeightLess}, "google"},
		"nearly full rather than full":        {map[string]QuotaAccount{"anthropic": filled(99), "google": filled(100)}, map[string]LaunchWeight{"google": WeightMore}, "anthropic"},
		"never read: after those read":        {map[string]QuotaAccount{"anthropic": unread, "google": filled(80)}, nil, "google"},
		"never read rather than nearly full":  {map[string]QuotaAccount{"anthropic": unread, "google": filled(95)}, nil, "anthropic"},
		"never read, alone":                   {map[string]QuotaAccount{"anthropic": unread}, nil, "anthropic"},
		"equal pace: the order of the lines":  {map[string]QuotaAccount{"anthropic": filled(40), "google": filled(40)}, nil, "anthropic"},
	} {
		var models []AvailableModel
		for _, m := range shareModels {
			if _, ok := tc.accounts[m.Account]; ok {
				models = append(models, m)
			}
		}
		arb := NewDefaultArbiter()
		arb.Weights = tc.weights
		if c := arb.Choose(models, tc.accounts, StandardRank, nil); c == nil || c.Model.Account != tc.want {
			t.Errorf("%s: picked %+v, want %s", name, c, tc.want)
		}
	}
}

func TestPaceExamplesFromSpec(t *testing.T) {
	t.Run("imminent reset beats lower raw filling", func(t *testing.T) {
		now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
		resetA := now.Add(36 * time.Hour)  // 1.5d left of 7d -> time_left = 36/168
		resetB := now.Add(24 * time.Hour)  // 1.0d left of 7d -> time_left = 24/168
		resetC := now.Add(120 * time.Hour) // 5.0d left of 7d -> time_left = 120/168

		// Include an empty 5h window (no resets_at) on account A: the longest window (week) decides pace.
		accA := QuotaAccount{
			Quotas: map[string]float64{"5h": 0, "week": 40},
			Resets: map[string]*time.Time{"week": &resetA},
			Now:    now,
		}
		accB := QuotaAccount{
			Now: now,
			Scopes: map[string]QuotaAccount{
				"gemini": paced(now, "week", 80, resetB),
			},
		}
		accC := paced(now, "week", 70, resetC)

		pA, ok := accA.Pace()
		if !ok {
			t.Fatal("account A pace unknown")
		}
		assertNear(t, "account A pace", pA, 2.8, 0.02)

		pB, ok := accB.PaceFor([]string{"", "gemini"})
		if !ok {
			t.Fatal("account B pace unknown")
		}
		assertNear(t, "account B pace", pB, 1.4, 0.02)

		pC, ok := accC.Pace()
		if !ok {
			t.Fatal("account C pace unknown")
		}
		assertNear(t, "account C pace", pC, 0.42, 0.02)

		arb := NewDefaultArbiter()
		accounts := map[string]QuotaAccount{"anthropic": accC, "google": accB, "zai": accA}
		models := []AvailableModel{
			{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
			{ID: "gemini-4-neon-medium", Rank: StandardRank, Account: "google", Tool: "gemini"},
			{ID: "glm-5.3", Rank: StandardRank, Account: "zai", Tool: "zcode"},
		}
		if c := arb.Choose(models, accounts, StandardRank, nil); c == nil || c.Model.Account != "zai" || c.Pace == nil {
			t.Fatalf("first pick = %+v, want zai with pace", c)
		}
		// Without A, B (80% used, resets in 1d, pace 1.4) still beats C (70% used, resets in 5d, pace 0.42).
		if c := arb.Choose(models[:2], accounts, StandardRank, nil); c == nil || c.Model.Account != "google" {
			t.Fatalf("second pick = %+v, want google", c)
		}
	})

	t.Run("Claude week vs Cursor month across the calendar", func(t *testing.T) {
		arb := NewDefaultArbiter()
		models := []AvailableModel{shareModels[0], shareModels[3]} // anthropic, cursor

		// Both mid-window: Claude week 30% (pace 1.4) vs Cursor month 20% (pace 1.6) -> Cursor.
		nowMid := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)
		claudeMid := paced(nowMid, "week", 30, nowMid.Add(84*time.Hour))
		cursorMid := paced(nowMid, "month", 20, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
		pC, _ := claudeMid.Pace()
		pCur, _ := cursorMid.Pace()
		assertNear(t, "Claude mid-week pace", pC, 1.4, 0.02)
		assertNear(t, "Cursor mid-month pace", pCur, 1.6, 0.02)
		if c := arb.Choose(models, map[string]QuotaAccount{"anthropic": claudeMid, "cursor": cursorMid}, StandardRank, nil); c == nil || c.Model.Account != "cursor" {
			t.Fatalf("mid-window: picked %+v, want cursor", c)
		}

		// Cursor on the 25th (5 days left of 30 -> pace 4.8), Claude on Tuesday (5 days left of 7 -> pace ~0.98) -> Cursor.
		now25 := time.Date(2026, 6, 26, 0, 0, 0, 0, time.UTC)
		claudeTue := paced(now25, "week", 30, now25.Add(5*24*time.Hour))
		cursor25 := paced(now25, "month", 20, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
		pC, _ = claudeTue.Pace()
		pCur, _ = cursor25.Pace()
		assertNear(t, "Claude Tuesday pace", pC, 0.98, 0.05)
		assertNear(t, "Cursor 25th pace", pCur, 4.8, 0.05)
		if c := arb.Choose(models, map[string]QuotaAccount{"anthropic": claudeTue, "cursor": cursor25}, StandardRank, nil); c == nil || c.Model.Account != "cursor" {
			t.Fatalf("25th vs Tuesday: picked %+v, want cursor", c)
		}

		// Cursor on the 3rd (27 days left of 30 -> pace ~0.89), Claude on Saturday (2 days left of 7 -> pace 2.45) -> Claude.
		now3 := time.Date(2026, 6, 4, 0, 0, 0, 0, time.UTC)
		claudeSat := paced(now3, "week", 30, now3.Add(2*24*time.Hour))
		cursor3 := paced(now3, "month", 20, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
		pC, _ = claudeSat.Pace()
		pCur, _ = cursor3.Pace()
		assertNear(t, "Claude Saturday pace", pC, 2.45, 0.05)
		assertNear(t, "Cursor 3rd pace", pCur, 0.89, 0.05)
		if c := arb.Choose(models, map[string]QuotaAccount{"anthropic": claudeSat, "cursor": cursor3}, StandardRank, nil); c == nil || c.Model.Account != "anthropic" {
			t.Fatalf("3rd vs Saturday: picked %+v, want anthropic", c)
		}
	})

	t.Run("5h at 98% holds subscription back by nearly-full tier, not pace", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		reset5h := now.Add(4 * time.Hour)
		resetWeek := now.Add(84 * time.Hour)
		claude := QuotaAccount{
			Quotas: map[string]float64{"5h": 98, "week": 50},
			Resets: map[string]*time.Time{"5h": &reset5h, "week": &resetWeek},
			Now:    now,
		}
		google := paced(now, "week", 75, resetWeek) // pace = 0.25 / 0.5 = 0.5

		// Pace comes from the longest window (week = 1.0), while tier comes from 5h (98% -> nearlyFull).
		pClaude, ok := claude.Pace()
		if !ok {
			t.Fatal("Claude pace unknown")
		}
		assertNear(t, "Claude longest-window pace", pClaude, 1.0, 0.01)

		arb := NewDefaultArbiter()
		if c := arb.Choose(shareModels[:2], map[string]QuotaAccount{"anthropic": claude, "google": google}, StandardRank, nil); c == nil || c.Model.Account != "google" {
			t.Fatalf("5h at 98%%: picked %+v, want google", c)
		}
	})

	t.Run("weight more multiplies pace", func(t *testing.T) {
		now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
		reset := now.Add(84 * time.Hour) // mid-week: time_left = 0.5
		claude := paced(now, "week", 70, reset) // pace = 0.3 / 0.5 = 0.6
		google := paced(now, "week", 50, reset) // pace = 0.5 / 0.5 = 1.0

		arb := NewDefaultArbiter()
		arb.Weights = map[string]LaunchWeight{"anthropic": WeightMore} // 0.6 * 2 = 1.2 > 1.0
		if c := arb.Choose(shareModels[:2], map[string]QuotaAccount{"anthropic": claude, "google": google}, StandardRank, nil); c == nil || c.Model.Account != "anthropic" {
			t.Fatalf("weight more: picked %+v, want anthropic", c)
		}
	})
}

func TestPaceEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	// Last-hour clamp: 10 minutes left on a 7-day week clamps time_left to 1h / 168h.
	soon := now.Add(10 * time.Minute)
	accSoon := paced(now, "week", 50, soon)
	p, ok := accSoon.Pace()
	if !ok {
		t.Fatal("expected known pace")
	}
	assertNear(t, "clamped week pace", p, 0.5/(1.0/168.0), 0.01)

	// Day and legacy localized names ("semaine", "jour", "mois").
	dayReset := now.Add(12 * time.Hour)
	pDay, ok := paced(now, "jour", 40, dayReset).Pace()
	if !ok {
		t.Fatal("expected known day pace")
	}
	assertNear(t, "jour pace", pDay, 0.6/0.5, 0.01)

	// Calendar month clamping on March 31 (previous month Feb has 28 days in 2026 -> 31 days).
	mar31 := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	if got := calendarMonthLength(mar31); got != 31*24*time.Hour {
		t.Fatalf("calendarMonthLength(2026-03-31) = %v, want 31d", got)
	}
	mar1 := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if got := calendarMonthLength(mar1); got != 28*24*time.Hour {
		t.Fatalf("calendarMonthLength(2026-03-01) = %v, want 28d", got)
	}

	// Unknown window name uses time_left = 1 (pace = share left).
	unkReset := now.Add(2 * time.Hour)
	pUnk, ok := paced(now, "custom", 25, unkReset).Pace()
	if !ok {
		t.Fatal("expected known pace for unknown window")
	}
	assertNear(t, "unknown window pace", pUnk, 0.75, 0.001)
}

func TestAReadingHoldsUntilItsReset(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	acc := QuotaAccount{Quotas: map[string]float64{"week": 60}, Resets: map[string]*time.Time{"week": &reset}, Now: now}
	if f, known := acc.Filling(); !known || f != 60 {
		t.Fatalf("before the reset: %v (%v), want 60", f, known)
	}
	acc.Now = reset.Add(time.Minute)
	if _, known := acc.Filling(); known {
		t.Fatal("after the reset, the last reading says nothing")
	}
	acc.Quotas["5h"] = 10
	if f, known := acc.Filling(); !known || f != 10 {
		t.Fatalf("with another window: %v (%v), want 10", f, known)
	}
}

func TestSupervisedSubscriptionsNeedAKnownProject(t *testing.T) {
	accounts := []ToolAccount{{Provider: "anthropic"}, {Provider: "google", Supervised: true}}
	quotas := map[string]QuotaAccount{"anthropic": filled(80), "google": filled(5)}
	pick := func(arb Arbiter) string {
		if c := arb.Choose(shareModels[:2], quotas, StandardRank, nil); c != nil {
			return c.Model.Account
		}
		return ""
	}
	if got := pick(NewDefaultArbiter().ForProject(ProjectMarks{Name: "Site"}, accounts)); got != "google" {
		t.Errorf("known project: picked %q, want google", got)
	}
	unknown := NewDefaultArbiter().ForProject(ProjectMarks{NoProject: true}, accounts)
	if got := pick(unknown); got != "anthropic" {
		t.Errorf("no project: picked %q, want anthropic", got)
	}
	if got := pick(unknown.ToolNamed()); got != "google" {
		t.Errorf("no project, tool named: picked %q, want google", got)
	}
	if c := unknown.Fallback(shareModels[1:2], quotas, ExpertRank, nil); c != nil {
		t.Errorf("no project: fell back on %+v, want nothing", c)
	}
	windows := map[string][]QuotaWindow{}
	low := 5.0
	for _, prov := range []string{"anthropic", "google"} {
		windows[prov] = []QuotaWindow{{WindowName: "week", Utilization: &low, MeasuredAt: time.Now()}}
	}
	if c := unknown.ChooseCreditSwitchTarget(shareModels[:2], quotas, windows, nil, StandardRank, UnavailableCauseExhausted, time.Now()); c == nil || c.Model.Account != "anthropic" {
		t.Errorf("no project: switched to %+v, want anthropic", c)
	}
}

func TestParseLaunchWeight(t *testing.T) {
	for _, w := range []LaunchWeight{WeightLess, WeightNormal, WeightMore} {
		if got, refusal := ParseLaunchWeight(string(w)); refusal != nil || got != w {
			t.Errorf("%q = %q (%v)", w, got, refusal)
		}
	}
	for _, raw := range []string{"", "2", "MORE"} {
		if _, refusal := ParseLaunchWeight(raw); refusal == nil {
			t.Errorf("%q must be refused", raw)
		}
	}
}

func TestPlaceOfScopedAccountWithNoApplicableScopeIsUnread(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	accounts := map[string]QuotaAccount{
		"google": {
			Provider: "google",
			Now:      now,
			Scopes: map[string]QuotaAccount{
				"scope-a": paced(now, "week", 100, reset),
				"scope-b": paced(now, "week", 6, reset),
			},
		},
		"anthropic": filled(95),
	}
	arb := NewDefaultArbiter()

	// Unmatched scope on a scoped account with no default scope -> tierUnread (not tierFull).
	place := arb.PlaceOf("google", []string{"", "other"}, accounts)
	if place.tier != tierUnread {
		t.Fatalf("PlaceOf(unmatched scope) tier = %d, want tierUnread (%d)", place.tier, tierUnread)
	}

	// Matched saturated scope -> tierFull; matched low scope -> tierRoom.
	if got := arb.PlaceOf("google", []string{"", "scope-a"}, accounts); got.tier != tierFull {
		t.Fatalf("PlaceOf(scope-a) tier = %d, want tierFull (%d)", got.tier, tierFull)
	}
	if got := arb.PlaceOf("google", []string{"", "scope-b"}, accounts); got.tier != tierRoom {
		t.Fatalf("PlaceOf(scope-b) tier = %d, want tierRoom (%d)", got.tier, tierRoom)
	}

	// Because unmatched scope is tierUnread, it is preferred over a nearly-full (95%) competitor.
	models := []AvailableModel{
		{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
		{ID: "gemini-4-neon-medium", Rank: StandardRank, Account: "google", Tool: "gemini"},
	}
	if c := arb.Choose(models, accounts, StandardRank, nil); c == nil || c.Model.Account != "google" {
		t.Fatalf("expected google (tierUnread for gemini scope) over anthropic (95%% nearly full), got %+v", c)
	}
}
