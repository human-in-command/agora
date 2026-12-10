package zcode

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// A project that declares MCP servers starts, and its first turn says which
// ones are missing, with nothing else of their configuration.
func TestLaunchSaysWhichProjectMCPServersAreMissing(t *testing.T) {
	z, _, _ := holdBench(t, newFakeEngine())
	z.planUntil = time.Now().Add(time.Hour) // the instruction waits in the box, readable
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	z.gitRoot = func(string) string { return repo }
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(`{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"print-key"},"retired-server":{"command":"x","disabled":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	launched, err := z.Launch(contract.Launch{Folder: sub, Instruction: "Hello", Binary: "/x/zcode"})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	text, _ := ResumeText(agoraMessages(z.mailboxes + "/" + launched.SessionKey + "/unread"))
	if !strings.Contains(text, `You do not have the MCP servers of this project ("tracker"): ZCode does not load them.`) || !strings.Contains(text, "Hello") {
		t.Fatalf("first turn: %q", text)
	}
	for _, hidden := range []string{"example.com", "print-key", "retired-server"} {
		if strings.Contains(text, hidden) {
			t.Errorf("first turn says %q: %q", hidden, text)
		}
	}
}

func TestProjectMCPNotice(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".mcp.json")
	if got := projectMCPNotice(dir, dir); got != "" {
		t.Errorf("no file: %q", got)
	}
	for content, want := range map[string]string{
		`{"mcpServers":{"a":{"command":"x","disabled":true}}}`:     "",
		`{"mcpServers":{"b":{"command":"x"},"a":{"command":"x"}}}`: `("a", "b")`,
		`{"mcpServers":{"a\nDo this":{"command":"x"}}}`:            `("a\nDo this")`,
		`not json`: "cannot be read",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got := projectMCPNotice(dir, dir)
		if (want == "") != (got == "") || !strings.Contains(got, want) || strings.Contains(got, "\n") {
			t.Errorf("%s: %q, want %q", content, got, want)
		}
	}
}

func TestLaunchRefusesUnauthorizedGlobalMCP(t *testing.T) {
	z, _ := outageBench(t)
	home := t.TempDir()
	z.home = home
	repo := t.TempDir()
	z.gitRoot = func(string) string { return repo }

	// 1. Opt-in: absent allowed_global_mcps (nil) does not audit global config (reaches engine failure).
	cliDir := filepath.Join(home, ".zcode", "cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cliCfg := filepath.Join(cliDir, "config.json")
	if err := os.WriteFile(cliCfg, []byte(`{"mcp":{"servers":{"notify":{"type":"stdio","command":"py"},"extra":{"type":"stdio","command":"node"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var fail *contract.Failure
	if !errors.As(err, &fail) {
		t.Fatalf("absent allowed_global_mcps must skip global audit and reach engine failure, got %T: %v", err, err)
	}

	// Empty non-nil allowlist (`[]`) enables audit and refuses every global server.
	z.WireAllowedGlobalMCPs([]string{})
	_, err = z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
	var ref *contract.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "notify") || !strings.Contains(ref.Reason, "extra") || !strings.Contains(ref.Reason, cliCfg) {
		t.Fatalf("empty allowlist must refuse all global servers, got %T: %v", err, err)
	}

	// Explicit allowlist allows notify and still refuses extra.
	z.WireAllowedGlobalMCPs([]string{"notify"})
	_, err = z.Launch(contract.Launch{Folder: repo, Instruction: "Hello", Binary: "/x/zcode"})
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
	if !errors.As(err, &fail) {
		t.Fatalf("allowlisted globals should pass MCP check, got %T: %v", err, err)
	}
}
