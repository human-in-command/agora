package cursor

// Translation of the `.mcp.json` (Claude Code format) into the directory's
// `.cursor/mcp.json`, for cursor-agent 2026.10.01+ (measured), backed by the
// shared `mcpconf` package.
//
// The CLI reads `<directory>/.cursor/mcp.json` and always merges
// `~/.cursor/mcp.json`. This adapter checks `~/.cursor/mcp.json` against the
// connector's `allowed_global_mcps` allowlist (refusing any unauthorized global
// server) and translates `<directory>/.mcp.json` into `<directory>/.cursor/mcp.json`
// with the `agoraMcp` mark, running `headersHelper` locally and passing secret
// values only in the turn environment (`ODEA_MCP_<SERVER>_<HEADER>`). A
// `.cursor/mcp.json` already present without our mark is left untouched.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/mcpconf"
)

const (
	mcpMark    = mcpconf.CursorMark
	mcpMarkKey = mcpconf.CursorMarkKey
)

// WireAllowedGlobalMCPs: contract.GlobalMCPPolicy.
func (a *Agent) WireAllowedGlobalMCPs(allowed []string) {
	a.mu.Lock()
	a.allowedGlobals = mcpconf.CloneAllowedGlobals(allowed)
	a.mu.Unlock()
}

func (a *Agent) allowedGlobalMCPs() []string {
	a.mu.Lock()
	wired := mcpconf.CloneAllowedGlobals(a.allowedGlobals)
	a.mu.Unlock()
	return mcpconf.MergeAllowedGlobals(wired, mcpconf.ReadAllowedGlobals(a.conf))
}

// checkGlobalMCP verifies `~/.cursor/mcp.json` against the opt-in
// `allowed_global_mcps` allowlist. When absent (nil) or cursorFolder is empty,
// auditing is disabled.
func (a *Agent) checkGlobalMCP() error {
	if a.cursorFolder == "" {
		return nil
	}
	allowed := a.allowedGlobalMCPs()
	if allowed == nil {
		return nil
	}
	return mcpconf.CheckGlobalJSONFile(
		filepath.Join(a.cursorFolder, "mcp.json"),
		allowed,
		"mcpServers",
	)
}

// prepareMCP translates `<folder>/.mcp.json` into `<folder>/.cursor/mcp.json`
// (when ours or absent) and returns the turn environment variables carrying
// resolved secrets. Fails deterministically if `.mcp.json` is unreadable or a
// `headersHelper` fails so launch refuses and resume fails visibly.
func (a *Agent) prepareMCP(folder string) ([][2]string, error) {
	if folder == "" {
		return nil, nil
	}
	dir := filepath.Join(folder, ".cursor")
	path := filepath.Join(dir, "mcp.json")
	if mcpconf.IsSymlink(dir) || mcpconf.IsSymlink(path) {
		a.journal("mcp %s: symlink, not translated", folder)
		return nil, nil
	}
	ours := false
	if mcpconf.FilePresent(path) {
		doc, err := mcpconf.ReadObject(path)
		if err != nil || !isOurMCP(doc) {
			a.journal("mcp %s: .cursor/mcp.json already present, not translated", folder)
			return nil, nil
		}
		ours = true
	}
	pr, err := mcpconf.ReadProjectFile(folder)
	if err != nil {
		return nil, err
	}
	if !pr.Present {
		return nil, nil
	}
	resolvedSet, failures := mcpconf.ResolveHelpers(folder, pr.Servers, a.mcpHelper)
	if len(failures) > 0 {
		return nil, errors.New(mcpconf.FormatHelperFailures(failures))
	}
	doc, env, notes2 := mcpconf.TranslateCursor(pr.Servers, resolvedSet, nil)
	notes := append(append([]string(nil), pr.Notes...), notes2...)
	if len(serversOf(doc)) == 0 && !ours {
		for _, n := range notes {
			a.journal("mcp %s : %s", folder, n)
		}
		return nil, nil
	}
	if err := mcpconf.ExcludeGitPath(folder, ".cursor/mcp.json"); err != nil {
		return nil, fmt.Errorf("git exclude failed for .cursor/mcp.json: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("cannot create .cursor directory: %w", err)
	}
	if err := mcpconf.WriteObject(path, doc); err != nil {
		return nil, fmt.Errorf("cannot write .cursor/mcp.json: %w", err)
	}
	for _, n := range notes {
		a.journal("mcp %s : %s", folder, n)
	}
	if len(env) > 0 {
		names := make([]string, len(env))
		for i, kv := range env {
			names[i] = kv[0]
		}
		a.journal("mcp %s : %s", folder, strings.Join(names, ", "))
	}
	return env, nil
}

// isOurMCP: any non-empty mark is ours, including legacy pre-0.4.0 "agoraMcp",
// so that files written by an earlier connector are still recognized.
func isOurMCP(doc map[string]any) bool {
	if s, _ := doc[mcpMarkKey].(string); s != "" {
		return true
	}
	s, _ := doc["agoraMcp"].(string)
	return s != ""
}

func serversOf(doc map[string]any) map[string]any {
	m, _ := doc["mcpServers"].(map[string]any)
	return m
}
