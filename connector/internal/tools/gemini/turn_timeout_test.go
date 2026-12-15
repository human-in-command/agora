package gemini

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// stubACPEngine: an acpEngine whose only live behavior is LastProgress.
type stubACPEngine struct {
	progress time.Time
}

func (s *stubACPEngine) Call(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func (s *stubACPEngine) Prompt(int64, string, string, func()) (<-chan acpPromptResponse, error) {
	return nil, nil
}

func (s *stubACPEngine) WatchAdoptedPrompt(int64, func()) <-chan acpPromptResponse { return nil }

func (s *stubACPEngine) LastContext() (int64, string) {
	if s.progress.IsZero() {
		return 0, ""
	}
	return 1, s.progress.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func (s *stubACPEngine) LastError() string { return "" }

func (s *stubACPEngine) LastProgress() time.Time { return s.progress }

func (s *stubACPEngine) Alive() bool { return true }

func (s *stubACPEngine) Detached() bool { return false }

func (s *stubACPEngine) Close() {}

func TestIsACPTurnStalled(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	turnSince := now.Add(-40 * time.Minute)
	timeout := 30 * time.Minute

	cases := map[string]struct {
		turnSince, lastProgress, transcriptMod time.Time
		transcriptAdvanced                     bool
		want                                   bool
	}{
		"below threshold":       {turnSince: now.Add(-20 * time.Minute), want: false},
		"above threshold":       {turnSince: turnSince, want: true},
		"recent acp progress":   {turnSince: turnSince, lastProgress: now.Add(-5 * time.Minute), want: false},
		"stale acp progress":    {turnSince: turnSince, lastProgress: now.Add(-35 * time.Minute), want: true},
		"recent transcript":     {turnSince: turnSince, transcriptMod: now.Add(-5 * time.Minute), transcriptAdvanced: true, want: false},
		"stale transcript":      {turnSince: turnSince, transcriptMod: now.Add(-35 * time.Minute), transcriptAdvanced: true, want: true},
		"stale transcript kept": {turnSince: turnSince, transcriptMod: now.Add(-35 * time.Minute), transcriptAdvanced: false, want: true},
		"no signal at all":      {want: false},
	}
	for name, tc := range cases {
		if got := isACPTurnStalled(now, tc.turnSince, tc.lastProgress, tc.transcriptMod, tc.transcriptAdvanced, timeout); got != tc.want {
			t.Errorf("%s: isACPTurnStalled = %v, want %v", name, got, tc.want)
		}
	}
	if isACPTurnStalled(now, turnSince, time.Time{}, time.Time{}, false, 0) {
		t.Error("disabled timeout must never stall")
	}
}

// timeoutAgent: a trial agent on a fake clock with one in-ACP-turn conversation
// whose turn started at turnSince and whose engine last progressed at progress.
func timeoutAgent(t *testing.T, now, turnSince, progress time.Time) (*Agent, *conversation) {
	t.Helper()
	a := trialAgent(t)
	a.clock = func() time.Time { return now }
	c := &conversation{
		Key:           "zomb",
		Conversation:  "conv-zomb",
		Code:          "zomb1",
		inACPTurn:     true,
		promptIDACP:   7,
		acpStepBefore: -1,
		TurnSince:     turnSince.UTC().Format(time.RFC3339Nano),
		acp:           &stubACPEngine{progress: progress},
	}
	a.mu.Lock()
	a.convs["zomb"] = c
	a.mu.Unlock()
	return a, c
}

func TestExpireStalledACPTurnZombieAndHealthy(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	// Healthy long turn: ACP progress 5 minutes ago keeps it busy.
	a, c := timeoutAgent(t, now, now.Add(-40*time.Minute), now.Add(-5*time.Minute))
	if !a.busyForDelivery(c) {
		t.Fatal("healthy long turn must stay busy")
	}
	if !c.inACPTurn || c.stalledPromptID != 0 {
		t.Fatal("healthy long turn must keep its in-flight turn state")
	}

	// Zombie turn: 35 minutes of silence on every signal.
	az, cz := timeoutAgent(t, now, now.Add(-35*time.Minute), time.Time{})
	if az.busyForDelivery(cz) {
		t.Fatal("zombie turn must not stay busy")
	}
	if cz.inACPTurn {
		t.Fatal("zombie turn must clear inACPTurn")
	}
	if cz.TurnEnd == "" {
		t.Fatal("zombie turn must record TurnEnd")
	}
	if cz.stalledPromptID != 7 {
		t.Fatal("zombie turn must mark its prompt as the stalled one")
	}

	// ReadActivity now reports idle, and a second pass changes nothing.
	act, _, err := az.ReadActivity(&contract.LocalSession{Key: "zomb"})
	if err != nil || act.State != contract.ActivityIdle {
		t.Fatalf("expired turn activity = %+v err=%v, want idle", act, err)
	}
	if az.busyForDelivery(cz) || cz.inACPTurn || cz.stalledPromptID != 7 {
		t.Fatal("second pass must leave the expired turn idle and unreported")
	}
}

func TestExpireStalledACPTurnRespectsTranscriptAndOverride(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	// A transcript that advanced 5 minutes ago is progress: the turn survives.
	a, c := timeoutAgent(t, now, now.Add(-40*time.Minute), time.Time{})
	c.acpStepBefore = 2
	path := a.transcriptPath(c.Conversation)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"step_index": 5, "type": "PLANNER_RESPONSE", "tool_calls": [{"id": "t1"}], "created_at": "` +
		now.UTC().Format(time.RFC3339Nano) + `"}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now.Add(-5*time.Minute), now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !a.busyForDelivery(c) {
		t.Fatal("turn with recent transcript advance must stay busy")
	}
	if c.stalledPromptID != 0 {
		t.Fatal("turn with recent transcript advance must not be expired")
	}

	// An explicit shorter override expires the same 20-minute-old silence.
	ao, co := timeoutAgent(t, now, now.Add(-20*time.Minute), time.Time{})
	ao.acpTurnIdleTimeout = 15 * time.Minute
	if ao.busyForDelivery(co) {
		t.Fatal("20m-old silent turn must expire under a 15m override")
	}
	if co.inACPTurn {
		t.Fatal("overridden expiry must clear inACPTurn")
	}

	// A first turn not finished yet (awaitsFirst) is never expired.
	af, cf := timeoutAgent(t, now, now.Add(-40*time.Minute), time.Time{})
	cf.awaitsFirst = true
	if !af.busyForDelivery(cf) {
		t.Fatal("awaitsFirst conversation must stay busy")
	}
	if !cf.inACPTurn {
		t.Fatal("awaitsFirst conversation must keep inACPTurn")
	}
}
