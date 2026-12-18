package domain

import (
	"testing"
	"time"
)

func TestCreditExhaustedNeedsAFullRecentMeasure(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	win := func(scope string, util float64, age time.Duration, reset *time.Time) QuotaWindow {
		return QuotaWindow{Scope: scope, WindowName: "5h", Utilization: &util, MeasuredAt: now.Add(-age), ResetsAt: reset}
	}
	for name, tc := range map[string]struct {
		w    QuotaWindow
		want bool
	}{
		"full and recent":       {win("", 100, time.Minute, &future), true},
		"full, no reset known":  {win("", 100, time.Minute, nil), true},
		"nearly full":           {win("", 99.9, time.Minute, &future), false},
		"full but old":          {win("", 100, 2*time.Hour, &future), false},
		"full but reset since":  {win("", 100, time.Minute, &past), false},
		"full in another scope": {win("fable", 100, time.Minute, &future), false},
	} {
		windows := []QuotaWindow{win("", 10, time.Minute, &future), tc.w}
		if tc.w.Scope == "" {
			windows = windows[1:]
		}
		if got := CreditExhausted(windows, []string{"", "opus"}, now) != nil; got != tc.want {
			t.Errorf("%s: exhausted = %v, want %v", name, got, tc.want)
		}
	}
}

func TestCreditExhaustedMatchesOnlyApplicableScopes(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	win := func(scope string, util float64) QuotaWindow {
		return QuotaWindow{Scope: scope, WindowName: "week", Utilization: &util, MeasuredAt: now, ResetsAt: &future}
	}
	for name, tc := range map[string]struct {
		windows []QuotaWindow
		scopes  []string
		want    bool
	}{
		"exhausted other scope, no general window": {
			windows: []QuotaWindow{win("claude-gpt", 100)},
			scopes:  []string{"", "gemini"}, want: false,
		},
		"exhausted own scope, no general window": {
			windows: []QuotaWindow{win("claude-gpt", 100)},
			scopes:  []string{"", "claude-gpt"}, want: true,
		},
		"exhausted fable does not block sonnet": {
			windows: []QuotaWindow{win("fable", 100)},
			scopes:  []string{"", "sonnet"}, want: false,
		},
		"exhausted general window blocks any scope": {
			windows: []QuotaWindow{win("", 100)},
			scopes:  []string{"", "gemini"}, want: true,
		},
		"exhausted general window blocks scoped model without empty scope": {
			windows: []QuotaWindow{win("", 100)},
			scopes:  []string{"gemini"}, want: true,
		},
		"unscoped account window blocks": {
			windows: []QuotaWindow{win("", 100)},
			scopes:  []string{""}, want: true,
		},
	} {
		if got := CreditExhausted(tc.windows, tc.scopes, now) != nil; got != tc.want {
			t.Errorf("%s: exhausted = %v, want %v", name, got, tc.want)
		}
	}
	if CreditHasRoom([]QuotaWindow{win("claude-gpt", 10)}, []string{"", "gemini"}, now) {
		t.Error("room on another scope only: got true, want false (no applicable window measured)")
	}
}

func TestCreditHasRoom(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	win := func(name string, util float64, age time.Duration, reset *time.Time) QuotaWindow {
		return QuotaWindow{WindowName: name, Utilization: &util, MeasuredAt: now.Add(-age), ResetsAt: reset}
	}
	for name, tc := range map[string]struct {
		windows []QuotaWindow
		want    bool
	}{
		"at the limit":           {[]QuotaWindow{win("5h", 70, 0, nil)}, true},
		"just above":             {[]QuotaWindow{win("5h", 70.1, 0, nil)}, false},
		"one window too full":    {[]QuotaWindow{win("5h", 5, 0, nil), win("week", 90, 0, nil)}, false},
		"old measure":            {[]QuotaWindow{win("5h", 5, 2*time.Hour, nil)}, false},
		"full window reset":      {[]QuotaWindow{win("5h", 100, 2*time.Hour, &past), win("week", 20, 0, nil)}, true},
		"only a window reset":    {[]QuotaWindow{win("5h", 100, 2*time.Hour, &past)}, false},
		"never measured account": {nil, false},
	} {
		if got := CreditHasRoom(tc.windows, []string{""}, now); got != tc.want {
			t.Errorf("%s: room = %v, want %v", name, got, tc.want)
		}
	}
}

func TestMessageAwaitsSession(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent, old := now.Add(-time.Minute), now.Add(-2*time.Hour)
	if MessageAwaitsSession(nil, now) || MessageAwaitsSession(&old, now) || !MessageAwaitsSession(&recent, now) {
		t.Fatal("only a recent unanswered message awaits the session")
	}
}

func TestCreditSwitchAllowed(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	recent, old := now.Add(-20*time.Minute), now.Add(-2*time.Hour)
	for name, tc := range map[string]struct {
		h    CreditSwitchHistory
		want bool
	}{
		"never switched":       {CreditSwitchHistory{LaunchedByAgora: true}, true},
		"not launched by Odea": {CreditSwitchHistory{}, false},
		"already relayed":      {CreditSwitchHistory{LaunchedByAgora: true, AlreadyRelayed: true}, false},
		"breaker tripped":      {CreditSwitchHistory{LaunchedByAgora: true, AbandonedAutoCount: AutoHandoffMaxAbandons, LastAbandonedAt: &old}, false},
		"abandoned just now":   {CreditSwitchHistory{LaunchedByAgora: true, LastAbandonedAt: &recent}, false},
		"abandoned long ago":   {CreditSwitchHistory{LaunchedByAgora: true, LastAbandonedAt: &old}, true},
	} {
		if got := CreditSwitchAllowed(tc.h, now); got != tc.want {
			t.Errorf("%s: allowed = %v, want %v", name, got, tc.want)
		}
	}
}

func TestChooseCreditSwitchTargetKeepsTheLevel(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	windows := func(util float64) []QuotaWindow {
		return []QuotaWindow{{WindowName: "5h", Utilization: &util, MeasuredAt: now}}
	}
	arb := NewDefaultArbiter()
	arb.Unknown = map[string]bool{"openai": true}
	others := func(choices []LevelModelChoice, legacy []UserLevelOverride) []AvailableModel {
		var out []AvailableModel
		for _, m := range ApplyLevelChoices(ShippedModels(), choices, legacy) {
			if m.Account != "anthropic" {
				out = append(out, m)
			}
		}
		return out
	}
	pick := func(rank int, google, zai float64, choices []LevelModelChoice, legacy []UserLevelOverride) string {
		c := arb.ChooseCreditSwitchTarget(others(choices, legacy), nil, map[string][]QuotaWindow{
			"google": windows(google), "zai": windows(zai), "openai": windows(0),
		}, nil, rank, UnavailableCauseExhausted, now)
		if c == nil {
			return ""
		}
		return c.Model.ID
	}
	if got := pick(ExpertRank, 20, 20, nil, nil); got != "gemini-4-neon-high" {
		t.Errorf("expert target = %q, want gemini-4-neon-high", got)
	}
	// Only a weaker model has room: the session stays where it is.
	if got := pick(ExpertRank, 95, 5, nil, nil); got != "" {
		t.Errorf("expert target with only a basic model free = %q, want none", got)
	}
	if got := pick(MaxRank, 5, 5, nil, nil); got != "" {
		t.Errorf("max target = %q, want none", got)
	}
	if got := pick(0, 5, 5, nil, nil); got != "" {
		t.Errorf("target of an unknown level = %q, want none", got)
	}
	// A model the owner disabled is never taken; one they chose for the level is.
	var off []UserLevelOverride
	for _, id := range []string{"gemini-4-neon-high", "gemini-4-neon-medium", "gemini-4-hydrogen-xhigh", "gemini-4-carbon-high", "gemini-4-neon-xhigh"} {
		off = append(off, UserLevelOverride{Tool: "gemini", ModelID: id, Rank: 0})
	}
	if got := pick(ExpertRank, 5, 5, nil, off); got != "" {
		t.Errorf("expert target once disabled = %q, want none", got)
	}
	chosen := []LevelModelChoice{{Tool: "zcode", Provider: "zai", LevelRank: ExpertRank, ModelID: "glm-5.3"}}
	if got := pick(ExpertRank, 5, 5, chosen, off); got != "glm-5.3" {
		t.Errorf("expert target chosen by the owner = %q, want glm-5.3", got)
	}
}

func TestSwitchingSuspensions(t *testing.T) {
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	got := SwitchingSuspensions([]ToolAccount{
		{Provider: "Anthropic", Suspended: true, SwitchesSessionsSince: &later},
		{Provider: "anthropic", Suspended: true, SwitchesSessionsSince: &at},
		{Provider: "google", Suspended: true},
		{Provider: "zai", Suspended: true, SwitchesSessionsSince: &at},
		{Provider: "zai", Suspended: true},
		{Provider: "openai"},
	})
	if len(got) != 1 || !got["anthropic"].Equal(at) {
		t.Fatalf("switching suspensions = %v, want anthropic since %v only", got, at)
	}
}

func TestCreditHasRoomForCause(t *testing.T) {
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	win := func(name string, util float64, age time.Duration) QuotaWindow {
		return QuotaWindow{WindowName: name, Utilization: &util, MeasuredAt: now.Add(-age)}
	}
	for name, tc := range map[string]struct {
		cause   UnavailableCause
		windows []QuotaWindow
		want    bool
	}{
		"exhausted rejects 85%":           {UnavailableCauseExhausted, []QuotaWindow{win("5h", 3, 0), win("week", 85, 0)}, false},
		"suspended accepts 85%":           {UnavailableCauseSuspended, []QuotaWindow{win("5h", 3, 0), win("week", 85, 0)}, true},
		"suspended accepts 95%":           {UnavailableCauseSuspended, []QuotaWindow{win("5h", 3, 0), win("week", 95, 0)}, true},
		"suspended accepts 99.9%":         {UnavailableCauseSuspended, []QuotaWindow{win("5h", 3, 0), win("week", 99.9, 0)}, true},
		"suspended rejects wall (100%)":   {UnavailableCauseSuspended, []QuotaWindow{win("5h", 3, 0), win("week", 100, 0)}, false},
		"launch failures accepts 85%":     {UnavailableCauseLaunchFailures, []QuotaWindow{win("5h", 3, 0), win("week", 85, 0)}, true},
		"launch failures rejects 85.1%":   {UnavailableCauseLaunchFailures, []QuotaWindow{win("5h", 3, 0), win("week", 85.1, 0)}, false},
		"launch failures rejects 95%":     {UnavailableCauseLaunchFailures, []QuotaWindow{win("5h", 3, 0), win("week", 95, 0)}, false},
		"launch failures rejects wall":    {UnavailableCauseLaunchFailures, []QuotaWindow{win("5h", 3, 0), win("week", 100, 0)}, false},
		"suspended rejects stale measure": {UnavailableCauseSuspended, []QuotaWindow{win("week", 50, 2*time.Hour)}, false},
		"suspended rejects unmeasured":    {UnavailableCauseSuspended, nil, false},
	} {
		if got := CreditHasRoomForCause(tc.windows, []string{""}, tc.cause, now); got != tc.want {
			t.Errorf("%s: room = %v, want %v", name, got, tc.want)
		}
	}
}

// Reproduces a suspended source subscription when Google has 3% on its 5h window
// and 85% or 95% on its weekly window: Google must still be picked up to WallThreshold.
func TestChooseCreditSwitchTargetSuspendedUsesTargetUpToWall(t *testing.T) {
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	u5h, uWeek85, uWeek95, uWall := 3.0, 85.0, 95.0, 100.0
	resets5h, resetsWeek := now.Add(4*time.Hour), now.Add(20*time.Hour)

	arb := NewDefaultArbiter()
	arb.Suspended = map[string]bool{"anthropic": true}
	arb.Unknown = map[string]bool{"openai": true}

	var available []AvailableModel
	for _, m := range ShippedModels() {
		if m.Account != "anthropic" {
			available = append(available, m)
		}
	}

	pickGoogle := func(weekUtil *float64, cause UnavailableCause) *ArbitrationChoice {
		googleWindows := []QuotaWindow{
			{Scope: "gemini", WindowName: "5h", Utilization: &u5h, ResetsAt: &resets5h, MeasuredAt: now},
			{Scope: "gemini", WindowName: "week", Utilization: weekUtil, ResetsAt: &resetsWeek, MeasuredAt: now},
		}
		accounts := map[string]QuotaAccount{
			"google": {
				Provider: "google",
				Now:      now,
				Scopes: map[string]QuotaAccount{
					"gemini": {
						Provider: "google",
						Quotas:   map[string]float64{"5h": u5h, "week": *weekUtil},
						Resets:   map[string]*time.Time{"5h": &resets5h, "week": &resetsWeek},
						Now:      now,
					},
				},
			},
		}
		return arb.ChooseCreditSwitchTarget(available, accounts, map[string][]QuotaWindow{
			"google": googleWindows,
		}, nil, AdvancedRank, cause, now)
	}

	if c := pickGoogle(&uWeek85, UnavailableCauseSuspended); c == nil || c.Model.Account != "google" || c.Model.ID != "gemini-4-hydrogen-high" {
		t.Fatalf("suspended with Google 3%% 5h / 85%% week = %+v, want google/gemini-4-hydrogen-high", c)
	}
	if c := pickGoogle(&uWeek95, UnavailableCauseSuspended); c == nil || c.Model.Account != "google" || c.Model.ID != "gemini-4-hydrogen-high" {
		t.Fatalf("suspended with Google 3%% 5h / 95%% week = %+v, want google/gemini-4-hydrogen-high", c)
	}
	if c := pickGoogle(&uWeek85, UnavailableCauseLaunchFailures); c == nil || c.Model.Account != "google" || c.Model.ID != "gemini-4-hydrogen-high" {
		t.Fatalf("launch failures with Google 3%% 5h / 85%% week = %+v, want google/gemini-4-hydrogen-high", c)
	}
	if c := pickGoogle(&uWeek95, UnavailableCauseLaunchFailures); c != nil {
		t.Fatalf("launch failures with Google 3%% 5h / 95%% week = %+v, want nil (85%% margin applies)", c)
	}
	if c := pickGoogle(&uWeek95, UnavailableCauseExhausted); c != nil {
		t.Fatalf("exhausted with Google at 95%% week = %+v, want nil (70%% margin applies)", c)
	}
	if c := pickGoogle(&uWall, UnavailableCauseSuspended); c != nil {
		t.Fatalf("suspended with Google at 100%% wall = %+v, want nil", c)
	}
}

func TestProviderRepeatedLaunchFailures(t *testing.T) {
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	out := func(prov string, ok bool, ago time.Duration) ProviderLaunchOutcome {
		return ProviderLaunchOutcome{Provider: prov, Succeeded: ok, FinishedAt: now.Add(-ago)}
	}

	t.Run("three consecutive failures within window trigger", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("Anthropic", false, 20*time.Minute),
			out("anthropic", false, 5*time.Minute),
			out("anthropic", false, 10*time.Minute),
		}, now)
		if at, ok := got["anthropic"]; !ok || !at.Equal(now.Add(-5*time.Minute)) {
			t.Fatalf("got = %v, want anthropic at -5m", got)
		}
	})

	t.Run("fewer than three failures do not trigger", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("anthropic", false, 5*time.Minute),
			out("anthropic", false, 10*time.Minute),
		}, now)
		if len(got) != 0 {
			t.Fatalf("got = %v, want empty", got)
		}
	})

	t.Run("a success after failures resets the streak", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("anthropic", false, 30*time.Minute),
			out("anthropic", false, 20*time.Minute),
			out("anthropic", false, 10*time.Minute),
			out("anthropic", true, 5*time.Minute),
		}, now)
		if len(got) != 0 {
			t.Fatalf("got = %v, want empty after recovery", got)
		}
	})

	t.Run("failures older than window are ignored", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("anthropic", false, 65*time.Minute),
			out("anthropic", false, 10*time.Minute),
			out("anthropic", false, 5*time.Minute),
		}, now)
		if len(got) != 0 {
			t.Fatalf("got = %v, want empty with stale third failure", got)
		}
	})

	t.Run("simultaneous success breaks streak conservatively", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("anthropic", false, 20*time.Minute),
			out("anthropic", false, 10*time.Minute),
			out("anthropic", false, 5*time.Minute),
			out("anthropic", true, 5*time.Minute),
		}, now)
		if len(got) != 0 {
			t.Fatalf("got = %v, want empty when success shares latest timestamp", got)
		}
	})

	t.Run("providers are tracked independently", func(t *testing.T) {
		got := ProviderRepeatedLaunchFailures([]ProviderLaunchOutcome{
			out("anthropic", false, 30*time.Minute),
			out("anthropic", false, 20*time.Minute),
			out("anthropic", false, 10*time.Minute),
			out("google", false, 15*time.Minute),
			out("google", true, 10*time.Minute),
			out("google", false, 5*time.Minute),
		}, now)
		if len(got) != 1 || got["anthropic"].IsZero() {
			t.Fatalf("got = %v, want only anthropic", got)
		}
	})
}

func TestCreditTargetCooldownAndPostSwitchConfirmation(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	win := func(name string, util float64, measuredAt time.Time) QuotaWindow {
		return QuotaWindow{WindowName: name, Utilization: &util, MeasuredAt: measuredAt}
	}

	switched2mAgo := now.Add(-2 * time.Minute)
	switched5mAgo := now.Add(-5 * time.Minute)

	t.Run("latest switches filter by cooldown window", func(t *testing.T) {
		got := LatestCreditSwitchByProvider([]RecentCreditSwitch{
			{TargetProvider: "Google", SwitchedAt: now.Add(-4 * time.Minute)},
			{TargetProvider: "google", SwitchedAt: switched2mAgo},
			{TargetProvider: "openai", SwitchedAt: switched5mAgo}, // exactly 5m ago -> expired
			{TargetProvider: "zai", SwitchedAt: now.Add(-10 * time.Minute)},
		}, now)
		if len(got) != 1 || !got["google"].Equal(switched2mAgo) {
			t.Fatalf("latest switches = %v, want google at -2m only", got)
		}
	})

	t.Run("target readiness inside and outside cooldown", func(t *testing.T) {
		for name, tc := range map[string]struct {
			windows      []QuotaWindow
			lastSwitchAt time.Time
			want         bool
		}{
			"no recent switch": {
				[]QuotaWindow{win("5h", 40, now.Add(-10*time.Minute))},
				time.Time{},
				true,
			},
			"5 minutes elapsed": {
				[]QuotaWindow{win("5h", 60, now.Add(-10*time.Minute))},
				switched5mAgo,
				true,
			},
			"within 5m without post-switch measure": {
				[]QuotaWindow{win("5h", 20, now.Add(-3*time.Minute))},
				switched2mAgo,
				false,
			},
			"within 5m with measure equal to switch timestamp": {
				[]QuotaWindow{win("5h", 20, switched2mAgo)},
				switched2mAgo,
				false,
			},
			"within 5m confirmed <= 70% after switch": {
				[]QuotaWindow{win("5h", 70, now.Add(-time.Minute)), win("week", 50, now.Add(-time.Minute))},
				switched2mAgo,
				true,
			},
			"within 5m post-switch measure above 70%": {
				[]QuotaWindow{win("5h", 70.1, now.Add(-time.Minute))},
				switched2mAgo,
				false,
			},
			"within 5m only one of two windows re-measured after switch": {
				[]QuotaWindow{win("5h", 30, now.Add(-time.Minute)), win("week", 30, now.Add(-3*time.Minute))},
				switched2mAgo,
				false,
			},
		} {
			if got := CreditTargetReady(tc.windows, []string{""}, tc.lastSwitchAt, now); got != tc.want {
				t.Errorf("%s: CreditTargetReady = %v, want %v", name, got, tc.want)
			}
		}
	})

	t.Run("ChooseCreditSwitchTarget skips cooled-down provider until confirmed or expired", func(t *testing.T) {
		arb := NewDefaultArbiter()
		arb.Unknown = map[string]bool{"openai": true}
		var available []AvailableModel
		for _, m := range ShippedModels() {
			if m.Account != "anthropic" {
				available = append(available, m)
			}
		}
		u20 := 20.0
		preSwitch := map[string][]QuotaWindow{
			"google": {{WindowName: "5h", Utilization: &u20, MeasuredAt: now.Add(-3 * time.Minute)}},
		}
		postSwitch := map[string][]QuotaWindow{
			"google": {{WindowName: "5h", Utilization: &u20, MeasuredAt: now.Add(-time.Minute)}},
		}
		last := map[string]time.Time{"google": switched2mAgo}

		if c := arb.ChooseCreditSwitchTarget(available, nil, preSwitch, last, ExpertRank, UnavailableCauseExhausted, now); c != nil {
			t.Fatalf("inside cooldown without post-switch measure = %+v, want nil", c)
		}
		if c := arb.ChooseCreditSwitchTarget(available, nil, postSwitch, last, ExpertRank, UnavailableCauseExhausted, now); c == nil || c.Model.Account != "google" {
			t.Fatalf("inside cooldown with post-switch <=70%% measure = %+v, want google", c)
		}
		if c := arb.ChooseCreditSwitchTarget(available, nil, preSwitch, map[string]time.Time{"google": switched5mAgo}, ExpertRank, UnavailableCauseExhausted, now); c == nil || c.Model.Account != "google" {
			t.Fatalf("after 5m cooldown = %+v, want google", c)
		}
	})
}

func TestDecideCreditSwitchActionBreaker(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	choice := &ArbitrationChoice{Model: AvailableModel{ID: "gemini-4-neon-xhigh", Account: "google"}}
	allowed := CreditSwitchHistory{LaunchedByAgora: true}

	if got := DecideCreditSwitchAction(allowed, choice, now); got != CreditSwitchActionSwitch {
		t.Fatalf("allowed with target = %q, want switch", got)
	}
	if got := DecideCreditSwitchAction(allowed, nil, now); got != CreditSwitchActionPause {
		t.Fatalf("no healthy target = %q, want pause", got)
	}
	if got := DecideCreditSwitchAction(CreditSwitchHistory{LaunchedByAgora: true, AlreadyRelayed: true}, choice, now); got != CreditSwitchActionPause {
		t.Fatalf("already relayed = %q, want pause", got)
	}
}

func TestQuotaDroppedBelowResumeAndResetWake(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	u100, u95, u94, u20 := 100.0, 95.0, 94.9, 20.0

	prev := []QuotaWindow{{ToolAccountID: 7, Scope: "", WindowName: "5h", Utilization: &u100, MeasuredAt: now.Add(-10 * time.Minute)}}
	if QuotaDroppedBelowResume(prev, []QuotaWindow{{ToolAccountID: 7, Scope: "", WindowName: "5h", Utilization: &u95, MeasuredAt: now}}) {
		t.Fatal("95% must not trigger resume wake (strictly below 95%)")
	}
	if !QuotaDroppedBelowResume(prev, []QuotaWindow{{ToolAccountID: 7, Scope: "", WindowName: "5h", Utilization: &u94, MeasuredAt: now}}) {
		t.Fatal("94.9% must trigger resume wake")
	}
	if QuotaDroppedBelowResume([]QuotaWindow{{ToolAccountID: 7, Scope: "", WindowName: "5h", Utilization: &u94}}, []QuotaWindow{{ToolAccountID: 7, Scope: "", WindowName: "5h", Utilization: &u20}}) {
		t.Fatal("non-exhausted previous window must not trigger resume wake")
	}

	resetAt := now.Add(-30 * time.Second)
	notYetAt := now.Add(-29 * time.Second)
	tooOldAt := now.Add(-61 * time.Minute)
	if w := CreditResetDueForWakeWindow([]QuotaWindow{
		{Scope: "", WindowName: "5h", Utilization: &u100, MeasuredAt: now.Add(-10 * time.Minute), ResetsAt: &notYetAt},
	}, []string{""}, now); w != nil {
		t.Fatalf("resets_at + 29s = %+v, want nil", w)
	}
	if w := CreditResetDueForWakeWindow([]QuotaWindow{
		{Scope: "", WindowName: "5h", Utilization: &u100, MeasuredAt: now.Add(-10 * time.Minute), ResetsAt: &resetAt},
	}, []string{""}, now); w == nil {
		t.Fatal("resets_at + 30s must be due for wake")
	}
	if w := CreditResetDueForWakeWindow([]QuotaWindow{
		{Scope: "", WindowName: "5h", Utilization: &u100, MeasuredAt: now.Add(-90 * time.Minute), ResetsAt: &tooOldAt},
	}, []string{""}, now); w != nil {
		t.Fatalf("resets_at older than 1h = %+v, want nil", w)
	}

	floor := now.Add(CreditRefusalRearmDelay)
	if got := OutOfCreditResetsAt(nil, now); !got.Equal(floor) {
		t.Fatalf("OutOfCreditResetsAt(nil) = %v, want %v", got, floor)
	}
	soon := now.Add(time.Minute)
	if got := OutOfCreditResetsAt(&soon, now); !got.Equal(floor) {
		t.Fatalf("OutOfCreditResetsAt(+1m) = %v, want %v", got, floor)
	}
	later := now.Add(2 * time.Hour)
	if got := OutOfCreditResetsAt(&later, now); !got.Equal(later) {
		t.Fatalf("OutOfCreditResetsAt(+2h) = %v, want %v", got, later)
	}
}

func TestDuplicateRelaunch(t *testing.T) {
	if DuplicateRelaunch(0, true) {
		t.Error("DuplicateRelaunch(0, neverWorked) = true, want false")
	}
	if !DuplicateRelaunch(1, true) {
		t.Error("DuplicateRelaunch(1, neverWorked) = false, want true")
	}
	// A session with real work (wrote or finished a turn) is never ended this way.
	if DuplicateRelaunch(1, false) {
		t.Error("DuplicateRelaunch(1, worked) = true, want false")
	}
}

// A relay never puts a paid subscription ahead of a free or local one that cannot be
// measured, and its cooldown only chooses between subscriptions of the same tier.
func TestCreditSwitchTargetFreeAndLocalUnmeasured(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	u20, u95 := 20.0, 95.0
	paidRoom := map[string][]QuotaWindow{"openai": {{WindowName: "5h", Utilization: &u20, MeasuredAt: now}}}
	cooling := map[string]time.Time{"google": now.Add(-2 * time.Minute)}
	arb := func(tiers map[string]BillingTier) Arbiter {
		a := NewDefaultArbiter()
		a.AccountTiers = tiers
		return a
	}
	var available []AvailableModel
	for _, m := range ShippedModels() {
		if m.Account != "anthropic" {
			available = append(available, m)
		}
	}
	pick := func(a Arbiter, windows map[string][]QuotaWindow, last map[string]time.Time) string {
		c := a.ChooseCreditSwitchTarget(available, nil, windows, last, ExpertRank, UnavailableCauseTurnCut, now)
		if c == nil {
			return ""
		}
		return c.Model.Account
	}
	freeGoogle := map[string]BillingTier{"google": BillingTierFree, "openai": BillingTierPaid}

	if got := pick(arb(freeGoogle), paidRoom, nil); got != "google" {
		t.Fatalf("an unmeasured free subscription must come before a paid one, got %q", got)
	}
	if got := pick(arb(freeGoogle), paidRoom, cooling); got != "google" {
		t.Fatalf("the cooldown must never put a paid subscription ahead of the only free one, got %q", got)
	}
	bothFree := map[string]BillingTier{"google": BillingTierFree, "openai": BillingTierFree}
	if got := pick(arb(bothFree), nil, cooling); got != "openai" {
		t.Fatalf("within a tier the cooldown picks the ready subscription, got %q", got)
	}
	// Paid keeps today's cooldown.
	if got := pick(arb(map[string]BillingTier{"google": BillingTierPaid, "openai": BillingTierPaid}),
		map[string][]QuotaWindow{"google": {{WindowName: "5h", Utilization: &u20, MeasuredAt: now.Add(-3 * time.Minute)}}},
		cooling); got != "" {
		t.Fatalf("a paid subscription inside its cooldown must wait, got %q", got)
	}
	// Not accepted when paused, or when its own measure says it is nearly full.
	paused := arb(freeGoogle)
	paused.QuotaPaused = map[string]bool{"google": true}
	if got := pick(paused, paidRoom, nil); got != "openai" {
		t.Fatalf("a paused free subscription is no target, got %q", got)
	}
	full := map[string][]QuotaWindow{
		"google": {{Scope: "gemini", WindowName: "5h", Utilization: &u95, MeasuredAt: now, ResetsAt: ptrTime(now.Add(time.Hour))}},
		"openai": paidRoom["openai"],
	}
	if got := pick(arb(freeGoogle), full, nil); got != "openai" {
		t.Fatalf("a measured free subscription keeps the room rule, got %q", got)
	}
}
