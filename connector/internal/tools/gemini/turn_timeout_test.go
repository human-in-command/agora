package gemini

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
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

// goneACPEngine: an acpEngine whose Prompt fails the way a withdrawn model
// does — synchronously (promptErr) or on the response channel (respErr).
type goneACPEngine struct {
	promptErr error
	respErr   error
}

func (s *goneACPEngine) Call(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func (s *goneACPEngine) Prompt(int64, string, string, func()) (<-chan acpPromptResponse, error) {
	if s.promptErr != nil {
		return nil, s.promptErr
	}
	ch := make(chan acpPromptResponse, 1)
	ch <- acpPromptResponse{Err: s.respErr}
	return ch, nil
}

func (s *goneACPEngine) WatchAdoptedPrompt(int64, func()) <-chan acpPromptResponse { return nil }
func (s *goneACPEngine) LastContext() (int64, string)                              { return 0, "" }
func (s *goneACPEngine) LastError() string                                         { return "" }
func (s *goneACPEngine) LastProgress() time.Time                                   { return time.Time{} }
func (s *goneACPEngine) Alive() bool                                               { return true }
func (s *goneACPEngine) Detached() bool                                            { return false }
func (s *goneACPEngine) Close()                                                    {}

// TestACPTurnWithdrawnModelGivesUp: the real 404 sentence through the ACP
// resume path — the prompt send failing, and the failure arriving later in
// the background. Both give up at once and drop the batch (one attempt, no
// second one).
func TestACPTurnWithdrawnModelGivesUp(t *testing.T) {
	gone := "Not Found: The requested model demo/some-1.1:free does not exist (HTTP 404)"
	batch := []entry{{id: "m1", text: "ping"}}

	setup := func(engine acpEngine) (*Agent, *conversation, *agentDelivery, func() []contract.TurnResult) {
		a := trialAgent(t)
		var mu sync.Mutex
		var events []contract.TurnResult
		a.OnTurn(func(r contract.TurnResult) {
			mu.Lock()
			events = append(events, r)
			mu.Unlock()
		})
		c := &conversation{
			Key: "kgone", Job: "kgone", Conversation: "conv-gone0042", Code: "cgone",
			Folder: t.TempDir(), acp: engine,
		}
		a.retain(c)
		return a, c, &agentDelivery{tool: a, key: c.Key}, func() []contract.TurnResult {
			mu.Lock()
			defer mu.Unlock()
			return append([]contract.TurnResult(nil), events...)
		}
	}

	// the prompt send itself fails with the withdrawn-model sentence
	_, c, ld, events := setup(&goneACPEngine{promptErr: errors.New(gone)})
	if r := ld.acpTurn(c, "bin", c.Folder, "", "ping", []string{"m1"}, batch); r != turnAbandon {
		t.Fatalf("prompt-send failure on a withdrawn model: res = %d, want turnAbandon (batch dropped)", r)
	}
	if ev := events(); len(ev) != 1 || !ev[0].GaveUp || ev[0].First || ev[0].Key != "kgone" {
		t.Fatalf("events = %+v, want one gave-up non-first event for kgone", ev)
	}

	// the failure arrives in the background (resp.Err after the prompt went out)
	a2, c2, ld2, events2 := setup(&goneACPEngine{respErr: errors.New(gone)})
	if r := ld2.acpTurn(c2, "bin", c2.Folder, "", "ping", []string{"m1"}, batch); r != turnInFlight {
		t.Fatalf("background failure setup: res = %d, want turnInFlight", r)
	}
	a2.jobs.Wait()
	if ev := events2(); len(ev) != 1 || !ev[0].GaveUp || ev[0].First {
		t.Fatalf("background events = %+v, want one gave-up non-first event", ev)
	}
	ld2.mu.Lock()
	requeued, inFlight := len(ld2.file), len(ld2.inFlight)
	ld2.mu.Unlock()
	if requeued != 0 || inFlight != 0 {
		t.Fatalf("the batch must be dropped, not requeued: file=%d inFlight=%d", requeued, inFlight)
	}
}
