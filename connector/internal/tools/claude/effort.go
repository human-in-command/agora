package claude

// The reasoning (effort) level a Claude Code session serves, reported with its
// model (contract.ReadsReasoning). Sources, in priority order:
//
//  1. the level Agora asked for when it spawned the conversation (`--effort`);
//  2. the running process: `--effort <level>` in /proc/<pid>/cmdline, then
//     CLAUDE_CODE_EFFORT_LEVEL in /proc/<pid>/environ (Linux only; elsewhere the
//     source is simply skipped);
//  3. the transcript: the `effort` field of the last assistant message;
//  4. the settings: `effortLevel` of <folder>/.claude/settings.local.json,
//     <folder>/.claude/settings.json, then <config dir>/settings.json.
//
// Every value is normalized to a level Agora knows (low, medium, high, xhigh,
// max); anything else reads as unknown (""), never as a guess.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
)

// procRoot: where process files are read (replaceable by tests).
var procRoot = "/proc"

// NormalizeEffort: the Agora level for a Claude Code effort value, "" if unknown.
func NormalizeEffort(v string) string {
	switch e := strings.ToLower(strings.TrimSpace(v)); e {
	case "low", "medium", "high", "xhigh", "max":
		return e
	case "x-high", "extra-high", "extra_high", "extrahigh":
		return "xhigh"
	case "med":
		return "medium"
	case "maximum":
		return "max"
	}
	return ""
}

// EffortFromCmdline: the `--effort` value of a NUL-separated command line.
func EffortFromCmdline(raw []byte) string {
	args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	level := ""
	for i, a := range args {
		switch {
		case a == "--effort" && i+1 < len(args):
			if n := NormalizeEffort(args[i+1]); n != "" {
				level = n
			}
		case strings.HasPrefix(a, "--effort="):
			if n := NormalizeEffort(strings.TrimPrefix(a, "--effort=")); n != "" {
				level = n
			}
		}
	}
	return level
}

// EffortFromEnviron: CLAUDE_CODE_EFFORT_LEVEL in a NUL-separated environment.
func EffortFromEnviron(raw []byte) string {
	for _, kv := range strings.Split(string(raw), "\x00") {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CODE_EFFORT_LEVEL="); ok {
			return NormalizeEffort(v)
		}
	}
	return ""
}

// EffortFromTranscript: the `effort` of the LAST assistant line of a transcript tail.
func EffortFromTranscript(text string) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if !strings.Contains(l, `"assistant"`) || !strings.Contains(l, `"effort"`) {
			continue
		}
		var m struct {
			Type   string `json:"type"`
			Effort string `json:"effort"`
		}
		if json.Unmarshal([]byte(l), &m) != nil || m.Type != "assistant" {
			continue
		}
		if n := NormalizeEffort(m.Effort); n != "" {
			return n
		}
	}
	return ""
}

// EffortFromSettings: `effortLevel` of a settings file, "" if absent or unreadable.
func EffortFromSettings(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var m struct {
		EffortLevel string `json:"effortLevel"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	return NormalizeEffort(m.EffortLevel)
}

// processEffort: sources of the running process, "" if none (or no /proc).
func processEffort(pid int) string {
	if pid <= 0 {
		return ""
	}
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
		if n := EffortFromCmdline(b); n != "" {
			return n
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "environ")); err == nil {
		return EffortFromEnviron(b)
	}
	return ""
}

// transcriptEffort: the effort of the last assistant message of the transcript.
func (c *Claude) transcriptEffort(s *contract.LocalSession) string {
	c.mu.Lock()
	path := c.transcript(s)
	c.mu.Unlock()
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	for _, end := range endTranscript {
		text, err := endOfFile(path, end)
		if err != nil {
			return ""
		}
		if n := EffortFromTranscript(text); n != "" {
			return n
		}
		if st.Size() <= end {
			break
		}
	}
	return ""
}

// ReadReasoning: contract.ReadsReasoning.
func (c *Claude) ReadReasoning(s *contract.LocalSession) string {
	if s == nil {
		return ""
	}
	c.lmu.Lock()
	for _, r := range c.launchedList {
		if r.Key != "" && r.Key == s.Key {
			if n := NormalizeEffort(r.Reasoning); n != "" {
				c.lmu.Unlock()
				return n
			}
		}
	}
	c.lmu.Unlock()
	if n := processEffort(s.PID); n != "" {
		return n
	}
	if n := c.transcriptEffort(s); n != "" {
		return n
	}
	if s.Folder != "" {
		for _, f := range []string{"settings.local.json", "settings.json"} {
			if n := EffortFromSettings(filepath.Join(s.Folder, ".claude", f)); n != "" {
				return n
			}
		}
	}
	return EffortFromSettings(filepath.Join(c.root, "settings.json"))
}
