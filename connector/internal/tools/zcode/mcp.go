package zcode

// Deterministic MCP guardrails for ZCode (GH #19):
//   - ZCode 0.18.0 ignores `.mcp.json`, does not support `headersHelper` or
//     `${env:...}` secret references, and shares one `zcode app-server` engine
//     per workspace folder. Whenever a project has an active `.mcp.json` (or an
//     unreadable one), ZCode deterministically refuses launch rather than
//     starting without the project's MCP servers or writing secrets to disk.
//   - ZCode also merges global user MCP configs (`~/.zcode/cli/config.json`
//     under `mcp.servers`, and `~/.agents/mcp.json` under `mcpServers`). Any
//     active global server outside `allowed_global_mcps` causes a deterministic
//     refusal naming the server and file.

import (
	"fmt"
	"path/filepath"
	"strings"

	"agora/connector/internal/mcpconf"
)

// WireAllowedGlobalMCPs: contract.GlobalMCPPolicy.
func (z *ZCode) WireAllowedGlobalMCPs(allowed []string) {
	z.mu.Lock()
	z.allowedGlobals = mcpconf.CloneAllowedGlobals(allowed)
	z.mu.Unlock()
}

func (z *ZCode) allowedGlobalMCPs() []string {
	z.mu.Lock()
	wired := mcpconf.CloneAllowedGlobals(z.allowedGlobals)
	z.mu.Unlock()
	return mcpconf.MergeAllowedGlobals(wired, mcpconf.ReadAllowedGlobals(z.conf))
}

func (z *ZCode) checkGlobalMCP() error {
	if z.home == "" {
		return nil
	}
	allowed := z.allowedGlobalMCPs()
	if allowed == nil {
		return nil
	}
	if err := mcpconf.CheckGlobalJSONFile(
		filepath.Join(z.home, ".zcode", "cli", "config.json"),
		allowed,
		"mcp", "servers",
	); err != nil {
		return err
	}
	return mcpconf.CheckGlobalJSONFile(
		filepath.Join(z.home, ".agents", "mcp.json"),
		allowed,
		"mcpServers",
	)
}

func (z *ZCode) checkProjectMCP(folder, repoRoot string) error {
	dirs := []string{folder}
	if repoRoot != "" && filepath.Clean(repoRoot) != filepath.Clean(folder) {
		dirs = append(dirs, repoRoot)
	}
	for _, dir := range dirs {
		pr, err := mcpconf.ReadProjectFile(dir)
		if err != nil {
			return fmt.Errorf("cannot read project MCP config: %w", err)
		}
		if pr.Present && len(pr.RawActive) > 0 {
			return fmt.Errorf(
				"ZCode cannot scope project MCP servers ([%s] in %s): ZCode does not read .mcp.json or support headersHelper/env secrets; use gemini, claude-code, or cursor-agent",
				strings.Join(pr.RawActive, ", "), pr.Path,
			)
		}
	}
	return nil
}
