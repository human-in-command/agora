package providers

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agora/connector/internal/contract"
)

// OpenCodeZenQuotas (pure) parses optional quota JSON from an OpenCode Zen
// quota endpoint. Supports either explicit `windows[]`, a `daily` counter
// (`{used, limit, resets_at}`), or top-level `{used, limit, resets_at}`.
func OpenCodeZenQuotas(body []byte, now time.Time) (*contract.Quotas, error) {
	var doc struct {
		Plan    string `json:"plan"`
		Windows []struct {
			Scope       string  `json:"scope"`
			Window      string  `json:"window"`
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"windows"`
		Daily *struct {
			Used     float64 `json:"used"`
			Limit    float64 `json:"limit"`
			ResetsAt string  `json:"resets_at"`
		} `json:"daily"`
		Used     float64 `json:"used"`
		Limit    float64 `json:"limit"`
		ResetsAt string  `json:"resets_at"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("OpenCode Zen quota: unreadable JSON")
	}
	var wins []contract.Window
	for _, w := range doc.Windows {
		name := strings.TrimSpace(w.Window)
		if name == "" || w.Utilization < 0 {
			continue
		}
		wins = append(wins, contract.Window{
			Scope:       strings.TrimSpace(w.Scope),
			Window:      name,
			Utilization: min(max(w.Utilization, 0), 100),
			ResetAt:     strings.TrimSpace(w.ResetsAt),
		})
	}
	if len(wins) == 0 && doc.Daily != nil && doc.Daily.Limit > 0 {
		u := min(max(doc.Daily.Used/doc.Daily.Limit*100, 0), 100)
		res := strings.TrimSpace(doc.Daily.ResetsAt)
		if res == "" {
			y, m, d := now.UTC().Date()
			res = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		}
		wins = append(wins, contract.Window{Window: "jour", Utilization: u, ResetAt: res})
	}
	if len(wins) == 0 && doc.Limit > 0 {
		u := min(max(doc.Used/doc.Limit*100, 0), 100)
		res := strings.TrimSpace(doc.ResetsAt)
		if res == "" {
			y, m, d := now.UTC().Date()
			res = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		}
		wins = append(wins, contract.Window{Window: "jour", Utilization: u, ResetAt: res})
	}
	if len(wins) == 0 {
		return nil, errors.New("OpenCode Zen quota: no readable quota window")
	}
	return &contract.Quotas{
		Windows:     wins,
		Plan:        strings.TrimSpace(doc.Plan),
		Reliability: contract.Observed,
	}, nil
}

// OpenCodeZenKeyFile (pure) extracts `{file:<path>}` from OpenCode's
// `provider.opencode.options.apiKey` configuration.
func OpenCodeZenKeyFile(config string) string {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return ""
	}
	p, ok := doc.Provider["opencode"]
	if !ok {
		return ""
	}
	m := reFileRef.FindStringSubmatch(strings.TrimSpace(p.Options.APIKey))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// OpenCodeConfigHasZen (pure) reports whether OpenCode's config mentions the
// `opencode` provider or an `opencode/*` default model.
func OpenCodeConfigHasZen(config string) bool {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return false
	}
	if _, ok := doc.Provider["opencode"]; ok {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(doc.Model)), "opencode/")
}

// OpenCodeCLIHasFreeModels (pure) reports whether `opencode models opencode`
// output lists at least one free OpenCode Zen model (either a `-free` / `:free`
// variant or the permanent free `big-pickle` model).
func OpenCodeCLIHasFreeModels(output string) bool {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(line, "opencode/") || strings.ContainsAny(line, " \t{") {
			continue
		}
		id := strings.TrimPrefix(line, "opencode/")
		if id == "" {
			continue
		}
		if id == "big-pickle" || strings.HasSuffix(id, "-free") || strings.HasSuffix(id, ":free") {
			return true
		}
	}
	return false
}

// OpenCodeAuthHasZen (pure) reports whether OpenCode's auth.json contains an
// `"opencode"` provider entry.
func OpenCodeAuthHasZen(raw []byte) bool {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	entry, ok := doc["opencode"]
	return ok && len(strings.TrimSpace(string(entry))) > 0 && strings.TrimSpace(string(entry)) != "null"
}

// ParseOpenCodeZenAuth (pure) reads an optional token/key from OpenCode's
// auth.json `"opencode"` entry without returning secrets on malformed input.
func ParseOpenCodeZenAuth(raw []byte) string {
	var doc map[string]struct {
		Key    string `json:"key"`
		Access string `json:"access"`
		Token  string `json:"token"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	e, ok := doc["opencode"]
	if !ok {
		return ""
	}
	for _, candidate := range []string{e.Key, e.Access, e.Token} {
		if k := cleanSecret(candidate, openCodeZenMaxKeyLen); k != "" {
			return k
		}
	}
	return ""
}

type openCodeConfigDoc struct {
	Model    string `json:"model"`
	Provider map[string]struct {
		Options struct {
			APIKey string `json:"apiKey"`
		} `json:"options"`
		Whitelist []string `json:"whitelist"`
	} `json:"provider"`
}

func parseOpenCodeConfig(config string) *openCodeConfigDoc {
	var lines []string
	for _, l := range strings.Split(config, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			lines = append(lines, l)
		}
	}
	var doc openCodeConfigDoc
	if json.Unmarshal([]byte(strings.Join(lines, "\n")), &doc) != nil {
		return nil
	}
	return &doc
}

func cleanSecret(s string, maxLen int) string {
	k := strings.TrimSpace(s)
	if k == "" || len(k) > maxLen || strings.ContainsAny(k, " \t\r\n") {
		return ""
	}
	return k
}

var (
	_ contract.Provider    = (*OpenCodeZen)(nil)
	_ contract.ReadsQuotas = (*OpenCodeZen)(nil)
)
