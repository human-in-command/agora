package cursor

import (
	"agora/connector/internal/tools/turnspine"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/pyjson"
)

// fakeKey: a test header value. It must never end up in `.cursor/mcp.json`,
// nor in a log, nor in a helper error.
const fakeKey = "synthetic-cursor-key"

func docTaskBoard() map[string]any {
	return map[string]any{
		"mcpServers": map[string]any{
			"task-board": map[string]any{
				"type":          "http",
				"url":           "https://api.plan.example.com/mcp",
				"headersHelper": "printf '{\"x-api-key\":\"%s\"}' \"$(cat ~/.config/task-board/agent.key)\"",
			},
			"echo": map[string]any{
				"command": "echo",
				"args":    []any{"hello"},
				"env":     map[string]any{"DEBUG": "1"},
			},
			"secret": map[string]any{
				"command": "tool",
				"env":     map[string]any{"API_KEY": fakeKey},
			},
			"unknown": map[string]any{"type": "ws"},
		},
	}
}

func TestEarlierMCPMarkRecognized(t *testing.T) {
	for mark, ours := range map[any]bool{mcpMark: true, "earlier": true, "": false, 1.0: false, nil: false} {
		if isOurMCP(map[string]any{mcpMarkKey: mark}) != ours {
			t.Errorf("mark %v: expected %v", mark, ours)
		}
		if isOurMCP(map[string]any{"agoraMcp": mark}) != ours {
			t.Errorf("legacy agoraMcp mark %v: expected %v", mark, ours)
		}
	}
}

func TestMCPPureTranslation(t *testing.T) {
	servers, notes := mcpconf.Parse(docTaskBoard())
	if len(notes) != 1 || !strings.Contains(notes[0], "unknown") {
		t.Fatalf("notes %q", notes)
	}
	doc, env, notes2 := mcpconf.TranslateCursor(servers, map[string]map[string]string{
		"task-board": {"x-api-key": fakeKey, "x_api_key": fakeKey},
	}, nil)
	if doc[mcpMarkKey] != mcpMark {
		t.Fatalf("mark %v", doc[mcpMarkKey])
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{fakeKey, "headersHelper", "agent.key", "printf"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("file must not carry %q: %s", forbidden, text)
		}
	}
	docServers := doc["mcpServers"].(map[string]any)
	tb := docServers["task-board"].(map[string]any)
	headers := tb["headers"].(map[string]string)
	if tb["url"] != "https://api.plan.example.com/mcp" ||
		headers["x-api-key"] != "${env:ODEA_MCP_TASK_BOARD_X_API_KEY}" ||
		headers["x_api_key"] != "${env:ODEA_MCP_TASK_BOARD_X_API_KEY_2}" {
		t.Fatalf("task-board %+v", tb)
	}
	echo := docServers["echo"].(map[string]any)
	if echo["command"] != "echo" || echo["env"].(map[string]string)["DEBUG"] != "1" {
		t.Fatalf("stdio %+v", echo)
	}
	if _, ok := docServers["secret"]; ok {
		t.Fatal("stdio with secret copied")
	}
	if _, ok := docServers["unknown"]; ok {
		t.Fatal("unknown type kept")
	}
	if len(env) != 2 || env[0] != [2]string{"ODEA_MCP_TASK_BOARD_X_API_KEY", fakeKey} ||
		env[1] != [2]string{"ODEA_MCP_TASK_BOARD_X_API_KEY_2", fakeKey} {
		t.Fatalf("env %+v", env)
	}
	if len(notes2) != 1 || !strings.Contains(notes2[0], "secret omitted") {
		t.Fatalf("notes %q", notes2)
	}
}

func TestMCPLiteralSecretHeader(t *testing.T) {
	servers, notes := mcpconf.Parse(map[string]any{
		"mcpServers": map[string]any{
			"other": map[string]any{
				"type": "remote", "url": "https://example.com/mcp",
				"headers": map[string]any{"Accept": "application/json", "x-api-key": fakeKey},
			},
		},
	})
	if len(notes) != 0 || len(servers) != 1 || servers[0].Kind != "http" {
		t.Fatalf("servers %+v notes %q", servers, notes)
	}
	doc, env, _ := mcpconf.TranslateCursor(servers, nil, nil)
	other := doc["mcpServers"].(map[string]any)["other"].(map[string]any)
	headers := other["headers"].(map[string]string)
	if headers["Accept"] != "application/json" || headers["x-api-key"] != "${env:ODEA_MCP_OTHER_X_API_KEY}" {
		t.Fatalf("headers %+v", headers)
	}
	if len(env) != 1 || env[0][1] != fakeKey {
		t.Fatalf("env %+v", env)
	}
	if strings.Contains(string(mustReadJSON(t, doc)), fakeKey) {
		t.Fatal("literal key leaked into document")
	}
}

func TestCursorLaunchRefusesUnauthorizedGlobalMCPAndHelperFailure(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "project")
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "cursor-agent")
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	declared := false
	a := &Agent{
		Machine:      &fakeMachine{name: "linux"},
		Conf:         pyjson.New(),
		Goos:         "linux",
		Home:         home,
		cursorFolder: cursorDir,
		FileState:    filepath.Join(home, "state.json"),
		TurnsFolder:  filepath.Join(home, "turns"),
		GitRoot:      func(string) string { return repo },
		WorkRoot:     func(string) string { return repo },
		Convs:        map[string]*conversation{},
		ByJob:        map[string]*conversation{},
	}
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	a.WireDeclaration(func(sig contract.Signal) (contract.Declared, error) {
		declared = true
		return contract.Declared{SessionID: 1, Code: "c1", Welcome: "hi"}, nil
	})

	// 1. Global MCP auditing is opt-in: absent key (nil) does not refuse.
	globalPath := filepath.Join(cursorDir, "mcp.json")
	if err := os.WriteFile(globalPath, []byte(`{"mcpServers":{"notify":{"command":"py"},"leaked":{"command":"sh"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.checkGlobalMCP(); err != nil {
		t.Fatalf("absent allowed_global_mcps must not audit global config, got: %v", err)
	}

	// Empty non-nil allowlist (`[]`) enables audit and refuses all global servers.
	a.WireAllowedGlobalMCPs([]string{})
	_, err := a.Launch(contract.Launch{Folder: repo, Name: "c-empty", Instruction: "Hello", Binary: bin})
	var ref *contract.Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "notify") || !strings.Contains(ref.Reason, "leaked") || !strings.Contains(ref.Reason, globalPath) {
		t.Fatalf("empty allowlist must refuse all global servers, got %T: %v", err, err)
	}

	// Explicit allowlist allows notify and refuses leaked.
	a.WireAllowedGlobalMCPs([]string{"notify"})
	_, err = a.Launch(contract.Launch{Folder: repo, Name: "c-test", Instruction: "Hello", Binary: bin})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "leaked") || !strings.Contains(ref.Reason, globalPath) {
		t.Fatalf("expected global MCP refusal naming server and file, got %T: %v", err, err)
	}
	if declared {
		t.Fatal("session must not be declared on global MCP refusal")
	}

	// Clean global file to only allowlisted server.
	if err := os.WriteFile(globalPath, []byte(`{"mcpServers":{"notify":{"command":"py"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Failing headersHelper refuses launch before declaration.
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"),
		[]byte(`{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"fail"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.mcpHelper = func(folder, helper string) (map[string]string, error) {
		return nil, errors.New("exit code 3")
	}
	_, err = a.Launch(contract.Launch{Folder: repo, Name: "c-helper", Instruction: "Hello", Binary: bin})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "tracker") || !strings.Contains(ref.Reason, "exit code 3") {
		t.Fatalf("expected headersHelper refusal at launch, got %T: %v", err, err)
	}
	if declared {
		t.Fatal("session must not be declared on headersHelper failure")
	}
}

func TestCursorResumeTurnFailsVisiblyOnHelperFailure(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "project")
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "cursor-agent")
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"),
		[]byte(`{"mcpServers":{"tracker":{"type":"http","url":"https://api.example.com/mcp","headersHelper":"fail"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	started := false
	a := &Agent{
		Machine:      &fakeMachine{name: "linux"},
		Conf:         pyjson.New(),
		Goos:         "linux",
		Home:         home,
		cursorFolder: cursorDir,
		FileState:    filepath.Join(home, "state.json"),
		TurnsFolder:  filepath.Join(home, "turns"),
		Candidates:   func() []string { return []string{bin} },
		GitRoot:      func(string) string { return repo },
		WorkRoot:     func(string) string { return repo },
		Start: func(argv []string, folder string, env []string) (currentTurn, error) {
			started = true
			return nil, errors.New("should not start")
		},
		mcpHelper: func(folder, helper string) (map[string]string, error) {
			return nil, errors.New("timeout")
		},
		Journal: func(s string) { logs = append(logs, s) },
		Convs:   map[string]*conversation{},
		ByJob:   map[string]*conversation{},
	}
	a.wire()
	a.WireTrust(func(d string) bool { return d == repo })
	a.WireApproval(func(d string) bool { return d == repo })
	c := &conversation{Record: turnspine.Record{Key: "cursor-1-1", Job: "cursor-1-1", Folder: repo, SID: 9, Code: "c9"}, Conversation: agentKey}
	a.Convs[c.Key] = c
	if r := a.RunBatch(c.Key, []entry{{ID: "m1", Text: "wake"}}); r.Outcome != turnspine.TurnFailed {
		t.Fatalf("expected TurnFailed on resume helper failure, got %d", r.Outcome)
	}
	if started {
		t.Fatal("resume turn must not start silently when headersHelper fails")
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "tracker") || !strings.Contains(joined, "timeout") {
		t.Fatalf("expected clear failure message in journal, got: %s", joined)
	}
}

func mustReadJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
