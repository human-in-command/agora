package gemini

// Per-session MCP configuration for Gemini (`agy acp`), backed by the shared
// `mcpconf` package:
//   - Checks `~/.gemini/config/mcp_config.json` against `allowed_global_mcps`
//     (refusing launch/resume if an unauthorized global server would leak in,
//     since `agy acp` always loads its global `mcp_config.json`).
//   - Reads `<folder>/.mcp.json`, executes any `headersHelper` locally (5 s,
//     bounded stdout, never logged or written to disk), and translates servers
//     into the ACP `mcpServers` payload passed in `session/new` and
//     `session/resume`.
//   - Refuses deterministically when a `headersHelper` fails, a server uses an
//     unsupported transport (`sse`), or a `stdio` server carries secret env.

import (
	"errors"
	"path/filepath"
	"strings"

	"agora/connector/internal/mcpconf"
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

// checkGlobalMCP verifies `~/.gemini/config/mcp_config.json` against the
// connector's opt-in `allowed_global_mcps` allowlist. When `allowed_global_mcps`
// is absent (nil) or configFolder is unset, auditing is disabled.
func (a *Agent) checkGlobalMCP() error {
	if a.configFolder == "" {
		return nil
	}
	allowed := a.allowedGlobalMCPs()
	if allowed == nil {
		return nil
	}
	return mcpconf.CheckGlobalJSONFile(
		filepath.Join(a.configFolder, "mcp_config.json"),
		allowed,
		"mcpServers",
	)
}

// prepareACPMCP reads `<folder>/.mcp.json`, runs local headersHelpers, and
// builds the ACP `mcpServers` slice for `session/new` and `session/resume`.
// Never returns nil on success (always a non-nil slice so JSON encodes `[]`).
func (a *Agent) prepareACPMCP(folder string) ([]map[string]any, error) {
	pr, err := mcpconf.ReadProjectFile(folder)
	if err != nil {
		return nil, err
	}
	if !pr.Present {
		return []map[string]any{}, nil
	}
	if len(pr.Notes) > 0 {
		return nil, errors.New(strings.Join(pr.Notes, "; "))
	}
	if len(pr.Servers) == 0 {
		return []map[string]any{}, nil
	}
	resolved, failures := mcpconf.ResolveHelpers(folder, pr.Servers, a.mcpHelper)
	acpServers, err := mcpconf.ToACP(pr.Servers, resolved, failures)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(pr.Servers))
	for i, s := range pr.Servers {
		names[i] = s.Name
	}
	a.journal("mcp %s: %s", folder, strings.Join(names, ", "))
	return acpServers, nil
}
