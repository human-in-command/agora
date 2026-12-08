package zcode

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

func TestLaunchRefusesActiveProjectMCPJSON(t *testing.T) {
	z, _ := outageBench(t)
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	z.gitRoot = func(string) string { return repo }
	mcpPath := filepath.Join(repo, ".mcp.json")
	if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"print-key"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Refused at repo root.
	_, err := z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var ref *contract.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *contract.Refusal, got %T: %v", err, err)
	}
	if !strings.Contains(ref.Reason, "tracker") || !strings.Contains(ref.Reason, mcpPath) {
		t.Fatalf("refusal must cite server and .mcp.json path, got: %q", ref.Reason)
	}

	// Also refused when launched from a subfolder of the repo.
	_, err = z.Launch(contract.Launch{Folder: sub, Instruction: "Hello", Binary: "/x/zcode"})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "tracker") {
		t.Fatalf("expected *contract.Refusal from subfolder, got %T: %v", err, err)
	}

	// If every entry in .mcp.json is disabled, launch is NOT refused for MCP (reaches engine failure).
	if err := os.WriteFile(mcpPath, []byte(`{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","disabled":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var fail *contract.Failure
	if !errors.As(err, &fail) {
		t.Fatalf("disabled-only .mcp.json should pass MCP check and reach engine failure, got %T: %v", err, err)
	}
}

func TestLaunchRefusesUnauthorizedGlobalMCP(t *testing.T) {
	z, _ := outageBench(t)
	home := t.TempDir()
	z.home = home
	repo := t.TempDir()
	z.gitRoot = func(string) string { return repo }

	// 1. Unauthorized entry in ~/.zcode/cli/config.json (mcp.servers).
	cliDir := filepath.Join(home, ".zcode", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cliCfg := filepath.Join(cliDir, "config.json")
	if err := os.WriteFile(cliCfg, []byte(`{"mcp":{"servers":{"notify":{"type":"stdio","command":"py"},"extra":{"type":"stdio","command":"node"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	z.WireAllowedGlobalMCPs([]string{"notify"})
	_, err := z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var ref *contract.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "extra") || !strings.Contains(ref.Reason, cliCfg) {
		t.Fatalf("expected global config.json refusal, got %T: %v", err, err)
	}

	// Allow both in cli/config.json, then place unauthorized server in ~/.agents/mcp.json.
	z.WireAllowedGlobalMCPs([]string{"notify", "extra"})
	agentsDir := filepath.Join(home, ".agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentsMCP := filepath.Join(agentsDir, "mcp.json")
	if err := os.WriteFile(agentsMCP, []byte(`{"mcpServers":{"rogue":{"command":"sh"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "rogue") || !strings.Contains(ref.Reason, agentsMCP) {
		t.Fatalf("expected global .agents/mcp.json refusal, got %T: %v", err, err)
	}

	// Allow rogue as well -> passes global check and reaches engine failure.
	z.WireAllowedGlobalMCPs([]string{"notify", "extra", "rogue"})
	_, err = z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var fail *contract.Failure
	if !errors.As(err, &fail) {
		t.Fatalf("allowlisted globals should pass MCP check, got %T: %v", err, err)
	}
}
