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
	Type    string         `json:"type"`
	ID      string         `json:"id"`
	Cwd     string         `json:"cwd"`
	Message *streamMessage `json:"message"`
	Usage   *usage         `json:"usage"`
	Provider  string       `json:"provider"`
	ModelID   string       `json:"modelId"`
	ThinkingLevel string   `json:"thinkingLevel"`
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
		switch e.Type {
		case "session":
			if info.ID == "" {
				info.ID, info.Cwd = e.ID, e.Cwd
			}
		case "message":
			if e.Message == nil {
				continue
			}
			m := e.Message
			if m.Role == "assistant" && m.Usage != nil {
				info.Tokens.Input += m.Usage.Input
				info.Tokens.Output += m.Usage.Output
				info.Tokens.CacheRead += m.Usage.CacheRead
				info.Tokens.CacheWrite += m.Usage.CacheWrite
				info.Tokens.Total += contextTokens(*m.Usage)
				if m.StopReason != "error" && m.StopReason != "aborted" {
					info.Requests++
				}
				if m.StopReason != "error" && m.StopReason != "aborted" && contextTokens(*m.Usage) > 0 {
					info.Context = contextTokens(*m.Usage)
				}
				if m.Provider != "" || m.Model != "" {
					info.Provider = m.Provider
					info.Model = m.Provider + "/" + m.Model
				}
				if m.ThinkingLevel != "" {
					info.Thinking = m.ThinkingLevel
				}
			}
		case "usage":
			if e.Usage != nil {
				info.Tokens.Input += e.Usage.Input
				info.Tokens.Output += e.Usage.Output
				info.Tokens.CacheRead += e.Usage.CacheRead
				info.Tokens.CacheWrite += e.Usage.CacheWrite
				info.Tokens.Total += contextTokens(*e.Usage)
			}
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
	return info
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

