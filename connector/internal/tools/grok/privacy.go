package grok

// Read-only privacy guard for Grok Build (`config.toml`).
//
// Before any launch or resume turn, the adapter reads `~/.grok/config.toml`
// (or `$GROK_HOME/config.toml`, or `outils.grok.config`) and refuses to start
// unless all required privacy/safety keys are explicitly set to their safe
// values. The adapter NEVER creates or modifies `config.toml`.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// PrivacyRule describes a single required TOML setting in Grok Build's config.
type PrivacyRule struct {
	Section string
	Key     string
	Want    string
}

// RequiredPrivacyRules are the five settings that must be locked down in
// Grok Build's `config.toml` before the connector will run a turn.
var RequiredPrivacyRules = []PrivacyRule{
	{Section: "features", Key: "telemetry", Want: "false"},
	{Section: "telemetry", Key: "trace_upload", Want: "false"},
	{Section: "cli", Key: "auto_update", Want: "false"},
	{Section: "harness", Key: "disable_workspace_teleport", Want: "true"},
	{Section: "diagnostics", Key: "error_reporting", Want: "false"},
}

// VerifyPrivacyConfig (pure): parses `config.toml` and returns a human-readable
// list of any required privacy rules that are missing or set to an unsafe value.
// An empty slice means all required protections are in place.
func VerifyPrivacyConfig(tomlText string) []string {
	values := map[[2]string]string{}
	section := ""
	for _, raw := range strings.Split(tomlText, "\n") {
		line := strings.TrimSpace(stripTOMLComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			hdr := strings.TrimSpace(line[1 : len(line)-1])
			// Ignore array-of-tables headers (`[[...]]`).
			if strings.HasPrefix(hdr, "[") && strings.HasSuffix(hdr, "]") {
				section = ""
				continue
			}
			section = strings.ToLower(hdr)
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.ToLower(unquoteTOML(strings.TrimSpace(v)))
		if strings.Contains(k, ".") {
			// Support dotted inline keys such as `features.telemetry = false`.
			if sec, leaf, hasDot := strings.Cut(k, "."); hasDot {
				if section != "" {
					sec = section + "." + sec
				}
				values[[2]string{strings.TrimSpace(sec), strings.TrimSpace(leaf)}] = v
				continue
			}
		}
		values[[2]string{section, k}] = v
	}

	var issues []string
	for _, rule := range RequiredPrivacyRules {
		got, present := values[[2]string{rule.Section, rule.Key}]
		switch {
		case !present:
			issues = append(issues, fmt.Sprintf("[%s] %s=%s (missing)", rule.Section, rule.Key, rule.Want))
		case got != rule.Want:
			issues = append(issues, fmt.Sprintf("[%s] %s=%s (lu : %s)", rule.Section, rule.Key, rule.Want, got))
		}
	}
	return issues
}

// grokHome resolves the directory of Grok Build's `auth.json`,
// `models_cache.json` and `config.toml` (`$GROK_HOME`, else `~/.grok`) without
// writing it; "" when unknown.
func (a *Agent) grokHome() string {
	if gh := strings.TrimSpace(os.Getenv("GROK_HOME")); gh != "" {
		return machine.Expand(gh)
	}
	if a.home == "" {
		return ""
	}
	return filepath.Join(a.home, ".grok")
}

// configPath resolves the path to Grok Build's `config.toml` without writing it.
func (a *Agent) configPath() string {
	if v := a.conf.Get("config"); pyjson.Truthy(v) {
		return machine.Expand(pyjson.Str(v))
	}
	if home := a.grokHome(); home != "" {
		return filepath.Join(home, "config.toml")
	}
	return ""
}

// CheckPrivacyConfig reads `config.toml` read-only and returns a refusal if
// the file is missing, unreadable, or fails any rule in RequiredPrivacyRules.
func (a *Agent) CheckPrivacyConfig() error {
	path := a.configPath()
	if path == "" {
		return contract.NewRefusal("grok config not found: unknown config.toml path")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return contract.NewRefusal("grok config missing or unreadable (%s): driver refuses to launch "+
			"without explicit disabling of telemetry, trace_upload, auto_update, workspace_teleport and error_reporting", path)
	}
	if issues := VerifyPrivacyConfig(string(b)); len(issues) > 0 {
		return contract.NewRefusal("grok config not hardened (%s): %s", path, strings.Join(issues, ", "))
	}
	return nil
}
