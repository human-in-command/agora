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
		if waitsBackground, bgEnd := a.acpPromptWaitsBackground(c); waitsBackground {
			if a.hasActiveBackgroundWork(c, true, path) {
				bgSince := since
				if bgSince == "" {
					bgSince = bgEnd
				}
				return contract.Activity{State: contract.ActivityWorking, Detail: "background", Since: bgSince}, true, nil
			}
			if bgEnd != "" {
				turnEnded = bgEnd
			}
			return contract.Activity{State: contract.ActivityIdle, Since: turnEnded}, true, nil
		}
		return contract.Activity{State: contract.ActivityWorking, Detail: "tour", Since: since}, true, nil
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

// ReadTokens: contract.ReadsTokens — the total of the finished turns.
func (a *Agent) ReadTokens(s *contract.LocalSession) (*contract.Tokens, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.convs[s.Key]
	if c == nil || c.Tokens == nil {
		return nil, nil
	}
	t := c.Tokens
	return &contract.Tokens{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite}, nil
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
