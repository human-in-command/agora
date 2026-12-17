package pi

import (
	"encoding/json"
	"os"
	"strings"
)

// -- the session file ----------------------------------------------------------------------

// SessionInfo: what the session file (JSONL) says, parsed.
type SessionInfo struct {
	ID       string
	Cwd      string
	Tokens   usage // cumulative: assistant messages + usage entries
	Requests int64
	// Context: the last valid assistant usage's context size (the fill level
	// at the last LLM call) — provider-reported, never estimated.
	Context  int64
	Model    string // `provider/modelId` (model_change, else last assistant)
	Provider string
	Thinking string
}

type sessionEntry struct {
	Type          string         `json:"type"`
	ID            string         `json:"id"`
	Cwd           string         `json:"cwd"`
	Message       *streamMessage `json:"message"`
	Usage         *usage         `json:"usage"`
	Provider      string         `json:"provider"`
	ModelID       string         `json:"modelId"`
	ThinkingLevel string         `json:"thinkingLevel"`
}

// ParseSessionFile (pure): parses a Pi session file (one JSON entry per line).
func ParseSessionFile(raw []byte) SessionInfo {
	var info SessionInfo
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var e sessionEntry
		if json.Unmarshal([]byte(line), &e) != nil || e.Type == "" {
			continue
		}
		applySessionEntry(&info, &e)
	}
	return info
}

// applySessionEntry: folds one session-file entry into info.
func applySessionEntry(info *SessionInfo, e *sessionEntry) {
	switch e.Type {
	case "session":
		if info.ID == "" {
			info.ID, info.Cwd = e.ID, e.Cwd
		}
	case "message":
		applySessionMessage(info, e.Message)
	case "usage":
		addUsage(&info.Tokens, e.Usage)
	case "model_change":
		if e.Provider != "" && e.ModelID != "" {
			info.Provider, info.Model = e.Provider, e.Provider+"/"+e.ModelID
		}
	case "thinking_level_change":
		if e.ThinkingLevel != "" {
			info.Thinking = e.ThinkingLevel
		}
	}
}

// applySessionMessage: an assistant message contributes its usage, its
// request count, the context fill and the model in use.
func applySessionMessage(info *SessionInfo, m *streamMessage) {
	if m == nil || m.Role != "assistant" || m.Usage == nil {
		return
	}
	addUsage(&info.Tokens, m.Usage)
	clean := m.StopReason != "error" && m.StopReason != "aborted"
	if clean {
		info.Requests++
		if ct := contextTokens(*m.Usage); ct > 0 {
			info.Context = ct
		}
	}
	if m.Provider != "" || m.Model != "" {
		info.Provider = m.Provider
		info.Model = m.Provider + "/" + m.Model
	}
	if m.ThinkingLevel != "" {
		info.Thinking = m.ThinkingLevel
	}
}

// addUsage: accumulates one usage entry (cacheRead stays out of input).
func addUsage(t *usage, u *usage) {
	if u == nil {
		return
	}
	t.Input += u.Input
	t.Output += u.Output
	t.CacheRead += u.CacheRead
	t.CacheWrite += u.CacheWrite
	t.Total += contextTokens(*u)
}

// sessionFileFor: the session file of `id` in `dir` (`<timestamp>_<id>.jsonl`).
func sessionFileFor(dir, id string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	suffix := "_" + id + ".jsonl"
	best := ""
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
			continue
		}
		if best == "" || e.Name() > best {
			best = e.Name()
		}
	}
	if best == "" {
		return ""
	}
	return dir + string(os.PathSeparator) + best
}
