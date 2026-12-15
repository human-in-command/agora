package gemini

// The turn state, activity, context and tokens of a Gemini conversation held by
// `agy acp`.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// geminiTokens: the persisted total of a conversation.
type geminiTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Turns      int64 `json:"turns"`
	// Context: the context fill (`usage_update` of agy acp), and ContextAt the
	// moment it was taken.
	Context   int64  `json:"context,omitempty"`
	ContextAt string `json:"context_at,omitempty"`
}

// geminiStepTokens: the counters carried by one completed step of a turn,
// as agy writes them in transcript.jsonl.
type geminiStepTokens struct {
	Input     int64
	CacheRead int64
	Output    int64
}

// transcriptStepTokens (pure): reads the tail of transcript.jsonl and returns
// the counters of each step observed as a PLANNER_RESPONSE (indexed by
// step_index), plus whether anything could be read at all. Steps without
// counters contribute nothing.
func transcriptStepTokens(queue string) (map[int]geminiStepTokens, bool) {
	type transcriptLine struct {
		StepIndex       *int   `json:"step_index"`
		Type            string `json:"type"`
		InputTokens     int64  `json:"input_tokens"`
		CacheReadTokens int64  `json:"cache_read_tokens"`
		OutputTokens    int64  `json:"output_tokens"`
	}
	out := map[int]geminiStepTokens{}
	known := false
	for _, raw := range strings.Split(queue, "\n") {
		s := strings.TrimSpace(raw)
		if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
			continue
		}
		var l transcriptLine
		if json.Unmarshal([]byte(s), &l) != nil || l.StepIndex == nil || l.Type != "PLANNER_RESPONSE" {
			continue
		}
		known = true
		out[*l.StepIndex] = geminiStepTokens{
			Input:     l.InputTokens,
			CacheRead: l.CacheReadTokens,
			Output:    l.OutputTokens,
		}
	}
	return out, known
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000Z") }

// saidReply: what the log says of a turn's reply.
func (a *Agent) saidReply(c *conversation, text string) string {
	a.mu.Lock()
	since := c.TurnSince
	a.mu.Unlock()
	return contract.JournalReply(text, since, time.Now())
}

// TranscriptActivityAndStep (pure): reads the tail of Antigravity CLI's
// `transcript.jsonl`
// (`brain/<conv>/.system_generated/logs/transcript.jsonl`) to detect a turn in
// progress — in particular an internal wake-up triggered by the end of a
// `run_command` background task, of a subagent or of a timer under `agy acp` — and
// also returns the last complete `step_index` observed (`-1` if none) to tell a
// `session/prompt` that has just started from a `session/prompt` whose model has
// already finished speaking (`PLANNER_RESPONSE` without `tool_calls`) but that
// `agy acp` holds while waiting for a `run_command` background task.
func TranscriptActivityAndStep(queue string) (working bool, since string, lastStep int, known bool) {
	type transcriptLine struct {
		StepIndex *int              `json:"step_index"`
		Type      string            `json:"type"`
		CreatedAt string            `json:"created_at"`
		ToolCalls []json.RawMessage `json:"tool_calls"`
	}
	lastStep = -1
	var turnStart, endAt string
	inProgress := false
	for _, raw := range strings.Split(queue, "\n") {
		s := strings.TrimSpace(raw)
		if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
			continue
		}
		var l transcriptLine
		if json.Unmarshal([]byte(s), &l) != nil || l.StepIndex == nil || l.Type == "" {
			continue
		}
		known = true
		if *l.StepIndex > lastStep {
			lastStep = *l.StepIndex
		}
		end := (l.Type == "PLANNER_RESPONSE" && len(l.ToolCalls) == 0) || l.Type == "ERROR_MESSAGE"
		if end {
			inProgress = false
			turnStart = ""
			if l.CreatedAt != "" {
				endAt = l.CreatedAt
			}
		} else if !inProgress {
			inProgress = true
			turnStart = l.CreatedAt
		} else if turnStart == "" && l.CreatedAt != "" {
			turnStart = l.CreatedAt
		}
	}
	if !known {
		return false, "", -1, false
	}
	if inProgress {
		return true, turnStart, lastStep, true
	}
	return false, endAt, lastStep, true
}

func (a *Agent) transcriptPath(conv string) string {
	if conv == "" || a.convsFolder == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.convsFolder), "brain", conv, ".system_generated", "logs", "transcript.jsonl")
}

// lastTranscriptStep: the last complete `step_index` present in
// `transcript.jsonl` for `conv` (`-1` if absent or unreadable).
func (a *Agent) lastTranscriptStep(conv string) int {
	path := a.transcriptPath(conv)
	if path == "" {
		return -1
	}
	_, _, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10))
	if !known {
		return -1
	}
	return lastStep
}

// acpPromptWaitsBackground: under `agy acp`, when a turn starts a `run_command`
// background task (`IsDaemon: false`), `agy acp` keeps the JSON-RPC
// `session/prompt` request open (`WaitForConversationFullyIdle`) even after the
// model has finished its turn (`PLANNER_RESPONSE` without `tool_calls`). Returns
// true (and the timestamp of the end of the model step) if and only if the current
// ACP prompt has already gone past `acpStepBefore` in `transcript.jsonl` and the
// model has come back to rest there: the session is then free to receive a new
// `session/prompt` (ACP steering) at once, without waiting for the end of the task.
func (a *Agent) acpPromptWaitsBackground(c *conversation) (bool, string) {
	if c == nil {
		return false, ""
	}
	a.mu.Lock()
	inACPTurn := c.inACPTurn
	promptID := c.promptIDACP
	stepBefore := c.acpStepBefore
	conv := c.Conversation
	finished := c.Terminated
	acpAlive := c.acp != nil && c.acp.Alive()
	awaitsFirst := c.awaitsFirst
	a.mu.Unlock()
	if finished || !inACPTurn || awaitsFirst || !acpAlive || conv == "" {
		return false, ""
	}
	path := a.transcriptPath(conv)
	if path == "" {
		return false, ""
	}
	working, endAt, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10))
	if !known || working || lastStep <= stepBefore {
		return false, ""
	}
	a.mu.Lock()
	samePrompt := !c.Terminated && c.inACPTurn && c.promptIDACP == promptID
	a.mu.Unlock()
	if !samePrompt {
		return false, ""
	}
	return true, endAt
}

const maxTranscriptWakeTimeout = 10 * time.Minute

func (a *Agent) now() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}

// transcriptStateOutsideTurn: interprets `transcript.jsonl` when no `session/prompt`
// of the connector is in flight (`!occ`). An unfinished step of the transcript only
// signals an autonomous internal wake-up of `agy acp`:
//  1. if it is after the end of the connector's last turn (`lastStep >
//     *turnEndStep` when known, otherwise `ModTime > turnEnded`) — rules out a
//     `session/prompt` cut upstream (e.g. `⚠ NOT_FOUND (code 404)`) without a
//     final `PLANNER_RESPONSE` nor `ERROR_MESSAGE` in the transcript;
//  2. and if the file has moved less than `maxTranscriptWakeTimeout` ago — rules
//     out an internal wake-up that itself aborted silently.
func (a *Agent) transcriptStateOutsideTurn(path, turnEnded string, turnEndStep *int) (working bool, since string, known bool) {
	working, dep, lastStep, known := TranscriptActivityAndStep(readQueue(path, 128<<10))
	if !known {
		return false, "", false
	}
	if !working {
		return false, dep, true
	}
	if turnEndStep != nil && lastStep <= *turnEndStep {
		return false, turnEnded, true
	}
	st, err := os.Stat(path)
	if err != nil {
		return false, turnEnded, true
	}
	if turnEndStep == nil && turnEnded != "" {
		if tFin, err := time.Parse(time.RFC3339Nano, turnEnded); err == nil && !st.ModTime().After(tFin) {
			return false, turnEnded, true
		}
	}
	if a.now().Sub(st.ModTime()) > maxTranscriptWakeTimeout {
		return false, turnEnded, true
	}
	return true, dep, true
}

// busyForDelivery: true if and only if an active model turn holds the
// conversation (active prompt of the connector or internal wake-up of `agy acp`,
// in which case the `PostInvocation` hook delivers in the middle of the turn
// without interrupting a synchronous tool). False when an ACP `session/prompt` is
// only waiting for the end of a background task after `Done.`: `pousser()` then
// immediately sends a new `session/prompt` that makes the old one yield
// (`stopReason: "end_turn"`) while keeping the background task alive.
func (a *Agent) busyForDelivery(c *conversation) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	occ := a.turnBusy(c)
	turnEnded := c.TurnEnd
	var endStep *int
	if c.TurnEndStep != nil {
		sf := *c.TurnEndStep
		endStep = &sf
	}
	var path string
	if !occ && !c.Terminated && c.acp != nil && c.acp.Alive() && c.Conversation != "" {
		path = a.transcriptPath(c.Conversation)
	}
	a.mu.Unlock()
	if occ {
		// A zombie session/prompt (no ACP progress, no transcript advance)
		// must not freeze delivery on "handed over - agent busy" forever.
		if a.expireStalledACPTurn(c) {
			return false
		}
		waitsBackground, _ := a.acpPromptWaitsBackground(c)
		return !waitsBackground
	}
	if path != "" {
		if working, _, known := a.transcriptStateOutsideTurn(path, turnEnded, endStep); known && working {
			return true
		}
	}
	return false
}

// ReadTurnState: contract.ReadsTurnState — a turn is still running (active prompt
// started by the connector, or internal wake-up of `agy acp` visible in the
// transcript while the ACP process lives; false if the model has finished speaking
// and is only waiting for a background task).
func (a *Agent) ReadTurnState(s *contract.LocalSession) (bool, bool, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	a.mu.Unlock()
	if c == nil {
		return false, false, nil
	}
	return a.busyForDelivery(c), true, nil
}

func (a *Agent) ReadTurnStateCondition(s *contract.LocalSession) string {
	return a.followedCondition(s)
}

// ReadActivity: contract.ReadsActivity — working during an active model step
// (connector prompt or internal wake-up of `agy acp`) or while a live
// non-daemon background task (command or subagent) is executing, idle
// otherwise (including when only a standing daemon or schedule timer exists).
// No permission wait (bypass).
func (a *Agent) ReadActivity(s *contract.LocalSession) (contract.Activity, bool, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	if c == nil {
		a.mu.Unlock()
		return contract.Activity{}, false, nil
	}
	occ := a.turnBusy(c)
	since := c.TurnSince
	turnEnded := c.TurnEnd
	var endStep *int
	if c.TurnEndStep != nil {
		sf := *c.TurnEndStep
		endStep = &sf
	}
	var path string
	if !c.Terminated && c.acp != nil && c.acp.Alive() && c.Conversation != "" {
		path = a.transcriptPath(c.Conversation)
	}
	a.mu.Unlock()
	if occ {
		// Same zombie-turn expiry as busyForDelivery: an expired turn reads
		// idle instead of working.
		if a.expireStalledACPTurn(c) {
			a.mu.Lock()
			turnEnded = c.TurnEnd
			a.mu.Unlock()
		} else {
			return a.readInTurnActivity(c, since, turnEnded, path), true, nil
		}
	}
	if path != "" {
		if working, dep, known := a.transcriptStateOutsideTurn(path, turnEnded, endStep); known {
			if working {
				return contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: dep}, true, nil
			}
			if dep != "" {
				turnEnded = dep
			}
		}
	}
	if a.hasActiveBackgroundWork(c, false, path) {
		bgSince := turnEnded
		if bgSince == "" {
			bgSince = since
		}
		return contract.Activity{State: contract.ActivityWorking, Detail: "background", Since: bgSince}, true, nil
	}
	return contract.Activity{State: contract.ActivityIdle, Since: turnEnded}, true, nil
}

func (a *Agent) ReadActivityCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// readInTurnActivity: the activity of a conversation still holding an active
// model turn (prompt of the connector); path is its transcript path.
func (a *Agent) readInTurnActivity(c *conversation, since, turnEnded, path string) contract.Activity {
	if waitsBackground, bgEnd := a.acpPromptWaitsBackground(c); waitsBackground {
		if a.hasActiveBackgroundWork(c, true, path) {
			bgSince := since
			if bgSince == "" {
				bgSince = bgEnd
			}
			return contract.Activity{State: contract.ActivityWorking, Detail: "background", Since: bgSince}
		}
		if bgEnd != "" {
			turnEnded = bgEnd
		}
		return contract.Activity{State: contract.ActivityIdle, Since: turnEnded}
	}
	return contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: since}
}

// ReadTokens: contract.ReadsTokens — the confirmed total of finished turns
// plus the counters of transcript steps still in flight (step_index above the
// confirmed floor), accumulated across reads: confirmed + inFlight(steps >
// floor). At the return of session/prompt, confirmed += resp.Usage and the
// floor jumps to the last step (reconciles thoughtTokens / cache_write, no
// derivation from usage_update). The per-counter reportedFloor guarantees the
// result never decreases (rule 5), even if the transcript is truncated or a
// turn outgrows the 128 KiB read tail. The transcript is read outside a.mu:
// snapshot under the lock, disk I/O unlocked, reconcile under the lock.
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.mu.Lock()
	c := a.convs[s.Key]
	if c == nil {
		a.mu.Unlock()
		return nil, nil
	}
	conv := c.Conversation
	a.mu.Unlock()

	var observed map[int]geminiStepTokens
	if conv != "" {
		if path := a.transcriptPath(conv); path != "" {
			observed, _ = transcriptStepTokens(readQueue(path, 128<<10))
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	// Start from the confirmed totals (from finished turns).
	var t contract.Tokens
	if c.Tokens != nil {
		t.Input = c.Tokens.Input
		t.Output = c.Tokens.Output
		t.CacheRead = c.Tokens.CacheRead
		t.CacheWrite = c.Tokens.CacheWrite
	}
	// Confirmed floor: the last step already reflected in the totals above.
	floor := -1
	switch {
	case c.LastConfirmedStep != nil:
		floor = *c.LastConfirmedStep
	case c.Tokens != nil && c.Tokens.Turns > 0:
		// Session persisted before incremental reading: the totals already
		// include every finished turn, so the historical transcript must not
		// be re-counted as in flight. Floor = end of the last turn if known,
		// else the last step currently in the transcript (beginACPTurn
		// persists a stepBefore baseline when the next turn starts).
		if c.TurnEndStep != nil {
			floor = *c.TurnEndStep
		} else if c.Conversation == conv {
			for step := range observed {
				if step > floor {
					floor = step
				}
			}
		}
	}
	// Merge the newly observed steps into the accumulator (same conversation
	// only: a re-attach during the unlocked read discards this round's merge).
	if c.Conversation == conv && len(observed) > 0 {
		if c.inFlightSteps == nil {
			c.inFlightSteps = map[int]geminiStepTokens{}
		}
		for step, tk := range observed {
			if step > floor {
				c.inFlightSteps[step] = tk
			}
		}
	}
	for step, tk := range c.inFlightSteps {
		if step > floor {
			t.Input += tk.Input
			t.Output += tk.Output
			t.CacheRead += tk.CacheRead
		}
	}
	// Monotone floor: never report less than a previous read.
	if t.Input < c.reportedFloor.Input {
		t.Input = c.reportedFloor.Input
	}
	if t.Output < c.reportedFloor.Output {
		t.Output = c.reportedFloor.Output
	}
	if t.CacheRead < c.reportedFloor.CacheRead {
		t.CacheRead = c.reportedFloor.CacheRead
	}
	if t.CacheWrite < c.reportedFloor.CacheWrite {
		t.CacheWrite = c.reportedFloor.CacheWrite
	}
	c.reportedFloor = t
	// Nothing counted yet (no confirmed totals, no live step counters): nothing
	// to report (nil), as before the incremental reading.
	if c.Tokens == nil && t.Input == 0 && t.Output == 0 && t.CacheRead == 0 && t.CacheWrite == 0 {
		return nil, nil
	}
	return &t, nil
}

func (a *Agent) ReadTokensCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// ReadContext: contract.ReadsContext — the context fill observed on
// `usage_update` of `agy acp` (or the last persisted fill). The window (Max) comes
// from the model catalog.
func (a *Agent) ReadContext(s *contract.LocalSession) (*contract.Context, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
	if c == nil {
		return nil, nil
	}
	// Active agy acp server: usage_update feeds LastContext live.
	if c.acp != nil {
		if n, at := c.acp.LastContext(); n > 0 {
			return &contract.Context{Used: n, At: at, Nature: contract.NatureFill}, nil
		}
	}
	if c.Tokens == nil || c.Tokens.Context <= 0 {
		return nil, nil
	}
	return &contract.Context{Used: c.Tokens.Context, At: c.Tokens.ContextAt,
		Nature: contract.NatureFill}, nil
}

func (a *Agent) ReadContextCondition(s *contract.LocalSession) string { return a.followedCondition(s) }

// followedCondition: the session is a conversation spawned by this connector.
func (a *Agent) followedCondition(s *contract.LocalSession) string {
	if s == nil {
		return "unreadable session"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.convs[s.Key] == nil {
		return "conversation not spawned by this connector"
	}
	return ""
}
