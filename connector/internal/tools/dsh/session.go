package dsh

// dsh's on-disk state under DSH_HOME (the connector's own dsh-home):
//
//	sessions/<project-key>/<id>/session.v4.jsonl.zstd + session.lock
//	storages/session_projcache/sessions/<id>.json   (plain-JSON projection)
//
// The projection is what the adapter reads for tokens, context fill and
// model — never estimated. The session directory is what proves a session is
// durable after the connector died (the three first-turn cases).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Projection: what the projection file says, parsed.
type Projection struct {
	// Tokens: tokenUsage.totals (cumulative over the session). Input is the
	// uncached input; cache read is apart.
	Tokens struct {
		Input      int64 `json:"uncachedInputTokens"`
		Output     int64 `json:"outputTokens"`
		CacheRead  int64 `json:"cacheReadTokens"`
		CacheWrite int64 `json:"cacheWriteTokens"`
	} `json:"-"`
	// Context: contextPressure — the fill level (pressureTokens) and the
	// window (contextWindow) of the model in use.
	Context int64
	Window  int64
	// Model: modelSelection.lastUsed, as `provider/model`.
	Model    string
	Provider string
}

type projectionFile struct {
	Record struct {
		TokenUsage struct {
			Val struct {
				Totals struct {
					Input      int64 `json:"uncachedInputTokens"`
					Output     int64 `json:"outputTokens"`
					CacheRead  int64 `json:"cacheReadTokens"`
					CacheWrite int64 `json:"cacheWriteTokens"`
				} `json:"totals"`
			} `json:"val"`
		} `json:"tokenUsage"`
		ContextPressure struct {
			Val struct {
				PressureTokens int64 `json:"pressureTokens"`
				ContextWindow  int64 `json:"contextWindow"`
			} `json:"val"`
		} `json:"contextPressure"`
		ModelSelection struct {
			Val struct {
				LastUsed struct {
					Provider string `json:"provider"`
					Model    string `json:"model"`
				} `json:"lastUsed"`
			} `json:"val"`
		} `json:"modelSelection"`
	} `json:"record"`
}

// ParseProjection (pure): parses a projection file. Missing readings stay
// zero — a missing reading is declared missing, never estimated.
func ParseProjection(raw []byte) Projection {
	var p Projection
	var f projectionFile
	if json.Unmarshal(raw, &f) != nil {
		return p
	}
	p.Tokens.Input = f.Record.TokenUsage.Val.Totals.Input
	p.Tokens.Output = f.Record.TokenUsage.Val.Totals.Output
	p.Tokens.CacheRead = f.Record.TokenUsage.Val.Totals.CacheRead
	p.Tokens.CacheWrite = f.Record.TokenUsage.Val.Totals.CacheWrite
	p.Context = f.Record.ContextPressure.Val.PressureTokens
	p.Window = f.Record.ContextPressure.Val.ContextWindow
	p.Provider = f.Record.ModelSelection.Val.LastUsed.Provider
	p.Model = f.Record.ModelSelection.Val.LastUsed.Model
	if p.Provider != "" && p.Model != "" {
		p.Model = p.Provider + "/" + p.Model
	}
	return p
}

// projectionFor: the projection file of `id` under the dsh home.
func projectionFor(dshHome, id string) string {
	if dshHome == "" || id == "" {
		return ""
	}
	return filepath.Join(dshHome, "storages", "session_projcache", "sessions", encodeSegment(id)+".json")
}

// SessionDirFor: the session directory of `id` under the dsh home, for the
// given working directory ("" when dsh has none).
func SessionDirFor(dshHome, cwd, id string) string {
	if dshHome == "" || id == "" {
		return ""
	}
	return filepath.Join(dshHome, "sessions", ProjectKey(cwd), encodeSegment(id))
}

// SessionDurable: whether dsh wrote a session directory for `id` (the session
// is on disk even if the turn process died — it resumes as a later turn).
func SessionDurable(dshHome, cwd, id string) bool {
	dir := SessionDirFor(dshHome, cwd, id)
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// encodeSegment (pure): dsh's single-path-segment escaping — safe chars pass,
// everything else becomes `~XXXX` (uppercase hex, 4 digits).
func encodeSegment(raw string) string {
	if raw == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range raw {
		if r != '~' && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' ||
			r == '.' || r == '_' || r == '-') {
			sb.WriteRune(r)
		} else {
			_, _ = fmt.Fprintf(&sb, "~%04X", r)
		}
	}
	return sb.String()
}

// ProjectKey (pure): dsh's human-navigable project-directory key for `cwd` —
// runs of separators (`/`, `\`, `:`) become one `-`, unsafe code units get the
// `~XXXX` escape, the result is wrapped in `--` and bounded to 251 chars.
func ProjectKey(cwd string) string {
	if cwd == "" {
		return "--root--"
	}
	var sb strings.Builder
	separatorRun := false
	for _, r := range cwd {
		if r == '/' || r == '\\' || r == ':' {
			if !separatorRun {
				sb.WriteByte('-')
			}
			separatorRun = true
			continue
		}
		separatorRun = false
		if r != '~' && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' ||
			r == '.' || r == '_' || r == '-') {
			sb.WriteRune(r)
		} else {
			_, _ = fmt.Fprintf(&sb, "~%04X", r)
		}
	}
	readable := strings.TrimLeft(sb.String(), "-")
	if readable == "" {
		readable = "root"
	}
	if len(readable) > 251 {
		readable = readable[:251]
	}
	return "--" + readable + "--"
}
