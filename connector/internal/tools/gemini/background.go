package gemini

// Detection of live non-daemon background tasks (such as backgrounded
// `run_command` processes or subagents) owned by an `agy acp` engine.
//
// Antigravity CLI keeps the JSON-RPC `session/prompt` request open after the
// model finishes its turn while waiting for non-daemon background tasks. For
// message delivery (`ReadTurnState`), the session is steerable as soon as the
// model turn ends; for liveness/activity reporting (`ReadActivity`), a session
// executing a live non-daemon background task is still working (`busy`), while
// standing daemons (`IsDaemon: true`), MCP servers, and idle timers (`schedule`)
// leave the session idle (`listening`).

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	bgKindNone     = ""
	bgKindCommand  = "command"
	bgKindSubagent = "subagent"
	bgKindTimer    = "timer"
)

type antigravitySourceMetadata struct {
	Tool struct {
		ConversationID string `json:"conversationId"`
		ToolCall       struct {
			Name          string `json:"name"`
			ArgumentsJSON string `json:"argumentsJson"`
		} `json:"toolCall"`
	} `json:"tool"`
}

type runCommandArguments struct {
	IsDaemon bool `json:"IsDaemon"`
}

// parseProcStat extracts state, parent PID, and controlling TTY number from a
// Linux `/proc/<pid>/stat` line. The process name in parentheses may contain
// spaces or parentheses, so fields are parsed after the last `)`.
func parseProcStat(line string) (state string, ppid int, ttyNr int, ok bool) {
	idx := strings.LastIndexByte(line, ')')
	if idx < 0 || idx+1 >= len(line) {
		return "", 0, 0, false
	}
	fields := strings.Fields(line[idx+1:])
	if len(fields) < 5 {
		return "", 0, 0, false
	}
	p, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, 0, false
	}
	tty, err := strconv.Atoi(fields[4])
	if err != nil {
		return "", 0, 0, false
	}
	return fields[0], p, tty, true
}

// parseProcEnviron parses a NUL-delimited Linux `/proc/<pid>/environ` payload
// and returns the Antigravity variables relevant to background task detection.
func parseProcEnviron(raw []byte) (convID, sourceMeta string) {
	for _, entry := range bytes.Split(raw, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		k, v, ok := bytes.Cut(entry, []byte{'='})
		if !ok {
			continue
		}
		switch string(k) {
		case "ANTIGRAVITY_CONVERSATION_ID":
			convID = string(v)
		case "ANTIGRAVITY_SOURCE_METADATA":
			sourceMeta = string(v)
		}
	}
	return convID, sourceMeta
}

// hasLiveBackgroundChild inspects `procRoot` (normally `/proc` on Linux) for a
// live, non-zombie direct child of `enginePID` representing a non-daemon
// background `run_command` task for `convID`.
//
// MCP servers (no `ANTIGRAVITY_*` env, `tty_nr == 0`) and standing daemons
// (`IsDaemon: true` in `ANTIGRAVITY_SOURCE_METADATA`) are excluded.
// When `allowPTYFallback` is true and a child lacks `ANTIGRAVITY_*` metadata,
// a controlling PTY (`tty_nr != 0`) is accepted as a fallback signal because
// Antigravity CLI runs `run_command` in a PTY and MCP servers over stdio pipes.
func hasLiveBackgroundChild(procRoot string, enginePID int, convID string, allowPTYFallback bool) bool {
	if procRoot == "" || enginePID <= 0 {
		return false
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || pid == enginePID {
			continue
		}
		statBytes, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		state, ppid, ttyNr, ok := parseProcStat(string(statBytes))
		if !ok || ppid != enginePID {
			continue
		}
		if state == "Z" || state == "X" || state == "x" {
			continue
		}
		envBytes, envErr := os.ReadFile(filepath.Join(procRoot, e.Name(), "environ"))
		if envErr == nil {
			envConvID, sourceMeta := parseProcEnviron(envBytes)
			if sourceMeta != "" {
				var meta antigravitySourceMetadata
				if json.Unmarshal([]byte(sourceMeta), &meta) == nil {
					if convID != "" && meta.Tool.ConversationID != "" && meta.Tool.ConversationID != convID {
						continue
					}
					if meta.Tool.ToolCall.Name != "" && meta.Tool.ToolCall.Name != "run_command" {
						continue
					}
					if meta.Tool.ToolCall.ArgumentsJSON != "" {
						var args runCommandArguments
						if json.Unmarshal([]byte(meta.Tool.ToolCall.ArgumentsJSON), &args) == nil && args.IsDaemon {
							continue
						}
					}
					return true
				}
			}
			if envConvID != "" {
				if convID != "" && envConvID != convID {
					continue
				}
				return true
			}
		}
		if allowPTYFallback && ttyNr != 0 {
			return true
		}
	}
	return false
}

// transcriptBackgroundKind inspects the tail of `transcript.jsonl` to classify
// what background task was launched in the latest turn:
//   - `bgKindCommand` if `run_command` was invoked,
//   - `bgKindSubagent` if `invoke_subagent` or `run_workflow` was invoked,
//   - `bgKindTimer` if only `schedule` was invoked,
//   - `bgKindNone` otherwise.
func transcriptBackgroundKind(queue string) string {
	type toolCall struct {
		Name string `json:"name"`
	}
	type transcriptLine struct {
		StepIndex *int       `json:"step_index"`
		Type      string     `json:"type"`
		ToolCalls []toolCall `json:"tool_calls"`
	}
	hasCommand := false
	hasSubagent := false
	hasTimer := false
	for _, raw := range strings.Split(queue, "\n") {
		s := strings.TrimSpace(raw)
		if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
			continue
		}
		var l transcriptLine
		if json.Unmarshal([]byte(s), &l) != nil || l.StepIndex == nil || l.Type == "" {
			continue
		}
		if l.Type == "USER_INPUT" || l.Type == "SYSTEM_MESSAGE" {
			hasCommand = false
			hasSubagent = false
			hasTimer = false
			continue
		}
		for _, tc := range l.ToolCalls {
			switch tc.Name {
			case "run_command":
				hasCommand = true
			case "invoke_subagent", "run_workflow":
				hasSubagent = true
			case "schedule":
				hasTimer = true
			}
		}
	}
	switch {
	case hasCommand:
		return bgKindCommand
	case hasSubagent:
		return bgKindSubagent
	case hasTimer:
		return bgKindTimer
	default:
		return bgKindNone
	}
}

func (a *Agent) enginePIDOf(c *conversation) int {
	if c == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.Terminated || c.acp == nil || !c.acp.Alive() {
		return 0
	}
	if c.ACPRelay != nil && c.ACPRelay.EnginePID > 0 {
		return c.ACPRelay.EnginePID
	}
	if p, ok := c.acp.(interface{ EnginePID() int }); ok {
		return p.EnginePID()
	}
	return 0
}

func (a *Agent) checkBackgroundChild(enginePID int, convID string, allowPTYFallback bool) bool {
	if a.hasBackgroundChild != nil {
		return a.hasBackgroundChild(enginePID, convID, allowPTYFallback)
	}
	if a.goos != "linux" {
		return false
	}
	return hasLiveBackgroundChild("/proc", enginePID, convID, allowPTYFallback)
}

// hasActiveBackgroundWork reports whether `c` is currently executing a live
// non-daemon background task (command or subagent), excluding standing daemons,
// MCP servers, and idle schedule timers.
func (a *Agent) hasActiveBackgroundWork(c *conversation, waitsBackground bool, transcriptPath string) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	convID := c.Conversation
	terminated := c.Terminated
	acpAlive := c.acp != nil && c.acp.Alive()
	a.mu.Unlock()
	if terminated || !acpAlive {
		return false
	}

	enginePID := a.enginePIDOf(c)
	canInspectProc := a.hasBackgroundChild != nil || (a.goos == "linux" && enginePID > 0)
	if canInspectProc && a.checkBackgroundChild(enginePID, convID, waitsBackground) {
		return true
	}
	if !waitsBackground {
		return false
	}

	var kind string
	if transcriptPath != "" {
		kind = transcriptBackgroundKind(readQueue(transcriptPath, 128<<10))
	}
	switch kind {
	case bgKindTimer:
		return false
	case bgKindSubagent:
		return true
	}
	// If we can inspect the process tree on Linux and found no live non-daemon
	// child process, do not report busy unless an in-process subagent is running.
	if canInspectProc {
		return false
	}
	// On platforms without /proc inspection (or unit tests without a real engine
	// PID), an open ACP session/prompt waiting after PLANNER_RESPONSE indicates a
	// non-daemon background task (timers were filtered out above).
	return true
}
