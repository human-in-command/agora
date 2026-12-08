package gemini

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agora/connector/internal/contract"
)

const testMCPKey = "synthetic-gemini-mcp-secret"

func setupMCPTrial(t *testing.T) (*Agent, *memoryACPServer, string, string, *[]string, *sync.Mutex) {
	t.Helper()
	a := trialAgent(t)
	var jmu sync.Mutex
	var logs []string
	a.Journal = func(line string) {
		jmu.Lock()
		logs = append(logs, line)
		jmu.Unlock()
	}
	repo := filepath.Join(a.home, "assistant")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	binAgy := filepath.Join(a.home, "agy")
	if err := os.WriteFile(binAgy, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := &memoryACPServer{}
	a.candidates = func() []string { return []string{binAgy} }
	a.gitRoot = func(string) string { return repo }
	a.workRoot = func(string) string { return repo }
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	a.buildACP = srv.plug
	a.WireDeclaration(func(sig contract.Signal) (contract.Declared, error) {
		return contract.Declared{SessionID: 42, Code: "abc12", Welcome: "Welcome"}, nil
	})
	return a, srv, repo, binAgy, &logs, &jmu
}

func TestLaunchAndResumePassProjectMCPServersToACP(t *testing.T) {
	a, srv, repo, binAgy, logs, jmu := setupMCPTrial(t)
	mcpJSON := `{
		"mcpServers": {
			"tracker": {
				"type": "http",
				"url": "https://api.plan.example.com/mcp",
				"headersHelper": "print-key"
			},
			"echo": {
				"command": "echo",
				"args": ["hi"],
				"env": {"DEBUG": "1"}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	a.mcpHelper = func(folder, helper string) (map[string]string, error) {
		calls++
		if calls == 1 {
			return map[string]string{"x-api-key": testMCPKey}, nil
		}
		return map[string]string{"x-api-key": "rotated-synthetic-key"}, nil
	}

	launched, err := a.Launch(contract.Launch{
		Folder:      repo,
		Name:        "mcp-test",
		Instruction: "Hello",
		Binary:      binAgy,
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	a.jobs.Wait()

	// Verify session/new received both servers and resolved header.
	srv.mu.Lock()
	if len(srv.newMCPServers) != 1 || len(srv.newMCPServers[0]) != 2 {
		t.Fatalf("session/new mcpServers = %+v", srv.newMCPServers)
	}
	s0 := srv.newMCPServers[0][0].(map[string]any)
	s1 := srv.newMCPServers[0][1].(map[string]any)
	srv.mu.Unlock()
	if s0["name"] != "echo" || s0["command"] != "echo" {
		t.Fatalf("stdio server = %+v", s0)
	}
	if s1["name"] != "tracker" || s1["type"] != "http" || s1["url"] != "https://api.plan.example.com/mcp" {
		t.Fatalf("http server = %+v", s1)
	}
	hdrs := s1["headers"].([]any)
	if len(hdrs) != 1 || hdrs[0].(map[string]any)["name"] != "x-api-key" || hdrs[0].(map[string]any)["value"] != testMCPKey {
		t.Fatalf("http headers = %+v", hdrs)
	}

	// Secret must never appear in journal or persisted state.
	jmu.Lock()
	allLogs := strings.Join(*logs, "\n")
	jmu.Unlock()
	if strings.Contains(allLogs, testMCPKey) {
		t.Fatalf("secret leaked in journal: %s", allLogs)
	}
	if b, err := os.ReadFile(a.fileState); err == nil && strings.Contains(string(b), testMCPKey) {
		t.Fatalf("secret leaked in persisted state: %s", string(b))
	}

	// Simulate engine loss and resume: session/resume must re-run helper and pass rotated token.
	a.mu.Lock()
	c := a.convs[launched.SessionKey]
	if c.acp != nil {
		c.acp.Close()
		c.acp = nil
	}
	a.mu.Unlock()

	loc, no := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey})
	if no != nil {
		t.Fatalf("LocalSession: %+v", no)
	}
	del, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: launched.SessionKey})
	if err != nil {
		t.Fatalf("OpenDelivery: %v", err)
	}
	if err := del.Deliver("Follow-up", map[string]any{"id": "m1"}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	a.jobs.Wait()

	srv.mu.Lock()
	if len(srv.resumedMCPs) != 1 || len(srv.resumedMCPs[0]) != 2 {
		t.Fatalf("session/resume mcpServers = %+v", srv.resumedMCPs)
	}
	resTracker := srv.resumedMCPs[0][1].(map[string]any)
	resHdr := resTracker["headers"].([]any)[0].(map[string]any)
	srv.mu.Unlock()
	if resHdr["value"] != "rotated-synthetic-key" {
		t.Fatalf("expected rotated header on resume, got %+v", resHdr)
	}
}

func TestLaunchRefusesOnHelperFailureAndUnauthorizedGlobalMCP(t *testing.T) {
	a, _, repo, binAgy, _, _ := setupMCPTrial(t)
	declared := false
	a.WireDeclaration(func(sig contract.Signal) (contract.Declared, error) {
		declared = true
		return contract.Declared{SessionID: 42, Code: "abc12", Welcome: "Welcome"}, nil
	})

	// 1. Global MCP auditing is opt-in: absent key (nil) skips audit even with global servers.
	if err := os.MkdirAll(a.configFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	globalPath := filepath.Join(a.configFolder, "mcp_config.json")
	if err := os.WriteFile(globalPath, []byte(`{"mcpServers":{"host-notify":{"command":"py"},"rogue":{"command":"sh"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.checkGlobalMCP(); err != nil {
		t.Fatalf("absent allowed_global_mcps must not audit global config, got: %v", err)
	}

	// Empty non-nil allowlist (`"allowed_global_mcps": []`) enables audit and refuses every global server.
	a.WireAllowedGlobalMCPs([]string{})
	_, err := a.Launch(contract.Launch{Folder: repo, Name: "g-empty-refuse", Instruction: "Hello", Binary: binAgy})
	var ref *contract.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "host-notify") || !strings.Contains(ref.Reason, "rogue") || !strings.Contains(ref.Reason, globalPath) {
		t.Fatalf("empty allowlist must refuse all global servers, got %T: %v", err, err)
	}

	// Explicit allowlist allows host-notify and still refuses rogue.
	a.WireAllowedGlobalMCPs([]string{"host-notify"})
	_, err = a.Launch(contract.Launch{Folder: repo, Name: "g-refuse", Instruction: "Hello", Binary: binAgy})
	if !errors.As(err, &ref) {
		t.Fatalf("expected *contract.Refusal for unauthorized global MCP, got %T: %v", err, err)
	}
	if !strings.Contains(ref.Reason, "rogue") || !strings.Contains(ref.Reason, globalPath) {
		t.Fatalf("refusal must cite server and file, got: %q", ref.Reason)
	}
	if declared {
		t.Fatal("session must not be declared on global MCP refusal")
	}

	// Allow only host-notify and remove rogue -> global check passes.
	if err := os.WriteFile(globalPath, []byte(`{"mcpServers":{"host-notify":{"command":"py"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Failing headersHelper refuses deterministically at Launch before declaration.
	mcpJSON := `{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"fail-cmd"}}}`
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	a.mcpHelper = func(folder, helper string) (map[string]string, error) {
		return nil, errors.New("exit code 1")
	}
	_, err = a.Launch(contract.Launch{Folder: repo, Name: "h-refuse", Instruction: "Hello", Binary: binAgy})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "tracker") || !strings.Contains(ref.Reason, "exit code 1") {
		t.Fatalf("expected helper refusal, got %T: %v", err, err)
	}
	if declared {
		t.Fatal("session must not be declared on headersHelper failure")
	}

	// 3. Unsupported SSE transport refuses deterministically.
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(`{"mcpServers":{"events":{"type":"sse","url":"https://api.example.com/sse"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = a.Launch(contract.Launch{Folder: repo, Name: "sse-refuse", Instruction: "Hello", Binary: binAgy})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "sse") {
		t.Fatalf("expected sse refusal, got %T: %v", err, err)
	}
}

func TestResumeFailsVisiblyWhenHelperFails(t *testing.T) {
	a, srv, repo, binAgy, logs, jmu := setupMCPTrial(t)
	mcpJSON := `{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"h"}}}`
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	failNext := false
	a.mcpHelper = func(folder, helper string) (map[string]string, error) {
		if failNext {
			return nil, errors.New("exit code 7")
		}
		return map[string]string{"x-api-key": testMCPKey}, nil
	}

	launched, err := a.Launch(contract.Launch{Folder: repo, Name: "resume-fail", Instruction: "Hello", Binary: binAgy})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	a.jobs.Wait()

	// Kill engine and make helper fail on resume.
	a.mu.Lock()
	c := a.convs[launched.SessionKey]
	if c.acp != nil {
		c.acp.Close()
		c.acp = nil
	}
	a.mu.Unlock()
	failNext = true

	loc, _ := a.LocalSession(contract.SessionRef{SessionKey: launched.SessionKey})
	del, err := a.OpenDelivery(loc, contract.Signal{Tool: Tool, Key: launched.SessionKey})
	if err != nil {
		t.Fatalf("OpenDelivery: %v", err)
	}
	ld := del.(*agentDelivery)
	status := ld.acpTurn(c, binAgy, repo, "", "Wakeup", []string{"m2"}, []entry{{id: "m2", text: "Wakeup"}})
	if status != turnFailed {
		t.Fatalf("expected turnFailed when headersHelper fails on resume, got %d", status)
	}
	srv.mu.Lock()
	resumedCount := len(srv.resumedMCPs)
	srv.mu.Unlock()
	if resumedCount != 0 {
		t.Fatalf("must never resume ACP silently without MCP, resumedCount=%d", resumedCount)
	}
	jmu.Lock()
	allLogs := strings.Join(*logs, "\n")
	jmu.Unlock()
	if !strings.Contains(allLogs, "tracker") || !strings.Contains(allLogs, "exit code 7") {
		t.Fatalf("expected clear failure message in journal, got: %s", allLogs)
	}
}
