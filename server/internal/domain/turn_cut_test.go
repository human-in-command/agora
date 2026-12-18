package domain

import (
	"testing"
	"time"
)

// cutWindow: "stated" is a window whose reset the tool gave, "default" one Odea
// defaulted after a refusal, "backoff" a pause curve; any other is a connector reading.
func cutWindow(kind string, resets time.Time, now time.Time) QuotaWindow {
	full := 100.0
	w := QuotaWindow{ToolAccountID: 1, WindowName: "5h", Utilization: &full, ResetsAt: &resets, MeasuredAt: now, Source: "connector"}
	switch kind {
	case "stated":
		w.Source, w.Reliability = QuotaSourceOutOfCredit, QuotaReliabilityOfficial
	case "default":
		w.Source, w.Reliability = QuotaSourceOutOfCredit, QuotaReliabilityObserved
	case "backoff":
		w.Source, w.Reliability = QuotaSourceBackoff, QuotaReliabilityObserved
	}
	return w
}

func TestTurnCutResetsAtOnlyTrustsAStatedTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	soon := now.Add(5 * time.Minute)
	if got := TurnCutResetsAt([]QuotaWindow{cutWindow("stated", soon, now)}, nil, now); got == nil || !got.Equal(soon) {
		t.Fatalf("a stated reset must be returned, got %v", got)
	}
	// The default Odea writes after a refusal is "in 5 minutes": not a statement.
	if got := TurnCutResetsAt([]QuotaWindow{cutWindow("default", soon, now)}, nil, now); got != nil {
		t.Fatalf("Odea's own default must not count, got %v", got)
	}
	if got := TurnCutResetsAt([]QuotaWindow{cutWindow("backoff", soon, now)}, nil, now); got != nil {
		t.Fatalf("a pause curve must not count, got %v", got)
	}
	// One blocking window without a stated time makes the whole time unknown.
	mixed := []QuotaWindow{cutWindow("stated", soon, now), cutWindow("backoff", soon, now)}
	if got := TurnCutResetsAt(mixed, nil, now); got != nil {
		t.Fatalf("mixed windows: got %v, want unknown", got)
	}
	// The latest of several stated resets: the session is free when all are.
	later := now.Add(8 * time.Minute)
	two := []QuotaWindow{cutWindow("connector", soon, now), cutWindow("connector", later, now)}
	if got := TurnCutResetsAt(two, nil, now); got == nil || !got.Equal(later) {
		t.Fatalf("got %v, want the latest %v", got, later)
	}
	if got := TurnCutResetsAt(nil, nil, now); got != nil {
		t.Fatalf("no window: got %v", got)
	}
}

func TestDecideTurnCut(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	cases := []struct {
		name      string
		waitUntil *time.Time
		limitOn   bool
		resetsAt  *time.Time
		want      TurnCutAction
	}{
		{"unknown reset: move now", nil, true, nil, TurnCutSwitch},
		{"stated reset in 5 min: wait", nil, true, at(5 * time.Minute), TurnCutWait},
		{"stated reset in exactly 10 min: wait", nil, true, at(10 * time.Minute), TurnCutWait},
		{"stated reset in 40 min: move", nil, true, at(40 * time.Minute), TurnCutSwitch},
		{"reset already past, nothing waited: move", nil, true, at(-time.Minute), TurnCutSwitch},
		{"waiting, time not reached: hold", at(2 * time.Minute), true, nil, TurnCutHold},
		{"waiting, time passed but within the grace delay: hold", at(-10 * time.Second), true, nil, TurnCutHold},
		{"waiting, limit gone: resume", at(-time.Minute), false, nil, TurnCutResume},
		{"waiting, limit holds: move, no second wait", at(-time.Minute), true, at(5 * time.Minute), TurnCutSwitch},
	}
	for _, c := range cases {
		if got, _ := DecideTurnCut(c.waitUntil, c.limitOn, c.resetsAt, now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLeftAccountsTriedHoldsTheLastDayOnly(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	got := LeftAccountsTried([]LeftAccount{
		{AccountID: 1, LeftAt: now.Add(-time.Hour)},
		{AccountID: 2, LeftAt: now.Add(-23 * time.Hour)},
		{AccountID: 3, LeftAt: now.Add(-25 * time.Hour)},
		{AccountID: 0, LeftAt: now},
	}, now)
	if len(got) != 2 || got[0].Account != 1 || got[1].Account != 2 || got[0].Model != "" {
		t.Fatalf("got %+v, want whole accounts 1 and 2", got)
	}
	// Many accounts left: no cap, each one is out.
	var many []LeftAccount
	for i := int64(1); i <= 6; i++ {
		many = append(many, LeftAccount{AccountID: i, LeftAt: now.Add(-time.Minute)})
	}
	if n := len(LeftAccountsTried(many, now)); n != 6 {
		t.Fatalf("got %d excluded, want 6", n)
	}
}

func TestTurnCutAwaitsSession(t *testing.T) {
	t.Parallel()
	at := time.Now()
	if !TurnCutAwaitsSession(&at, false) || TurnCutAwaitsSession(nil, false) || TurnCutAwaitsSession(&at, true) {
		t.Fatal("only a session that worked and whose turn was cut awaits")
	}
}
