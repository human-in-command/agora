package mcpconf

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

const testSecret = "synthetic-test-key-000"

func TestParseSkipsDisabledAndReportsUnknown(t *testing.T) {
	doc := map[string]any{
		"mcpServers": map[string]any{
			"tracker": map[string]any{
				"type":          "http",
				"url":           "https://api.plan.example.com/mcp",
				"headersHelper": "printf '{\"x-api-key\":\"%s\"}' \"$KEY\"",
			},
			"off": map[string]any{
				"type":     "http",
				"url":      "https://off.example.com/mcp",
				"disabled": true,
			},
			"echo": map[string]any{
				"command": "echo",
				"args":    []any{"hello"},
				"env":     map[string]any{"DEBUG": "1"},
			},
			"unknown": map[string]any{"type": "ws"},
		},
	}
	servers, notes := Parse(doc)
	if len(servers) != 2 {
		t.Fatalf("expected 2 servers, got %+v", servers)
	}
	if servers[0].Name != "echo" || servers[0].Kind != "stdio" {
		t.Fatalf("server 0 = %+v", servers[0])
	}
	if servers[1].Name != "tracker" || servers[1].Kind != "http" || servers[1].Helper == "" {
		t.Fatalf("server 1 = %+v", servers[1])
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "unknown") {
		t.Fatalf("notes = %q", notes)
	}
}

func TestToACPHTTPAndStdio(t *testing.T) {
	servers := []Server{
		{Name: "tracker", Kind: "http", URL: "https://api.example.com/mcp", Helper: "helper-cmd"},
		{Name: "local", Kind: "stdio", Command: "python3", Args: []string{"srv.py"}, Env: map[string]string{"DEBUG": "1"}},
	}
	acp, err := ToACP(servers, map[string]map[string]string{
		"tracker": {"X-Api-Key": testSecret, "Accept": "application/json"},
	}, nil)
	if err != nil {
		t.Fatalf("ToACP error: %v", err)
	}
	if len(acp) != 2 {
		t.Fatalf("expected 2 ACP entries, got %d", len(acp))
	}
	if acp[0]["type"] != "http" || acp[0]["name"] != "tracker" || acp[0]["url"] != "https://api.example.com/mcp" {
		t.Fatalf("http entry = %+v", acp[0])
	}
	hdrs := acp[0]["headers"].([]map[string]string)
	if len(hdrs) != 2 || hdrs[0]["name"] != "Accept" || hdrs[1]["name"] != "X-Api-Key" || hdrs[1]["value"] != testSecret {
		t.Fatalf("http headers = %+v", hdrs)
	}
	if acp[1]["name"] != "local" || acp[1]["command"] != "python3" {
		t.Fatalf("stdio entry = %+v", acp[1])
	}
	env := acp[1]["env"].([]map[string]string)
	if len(env) != 1 || env[0]["name"] != "DEBUG" || env[0]["value"] != "1" {
		t.Fatalf("stdio env = %+v", env)
	}
}

func TestToACPRefusesSSEHelperFailureAndStdioSecret(t *testing.T) {
	if _, err := ToACP([]Server{{Name: "stream", Kind: "sse", URL: "https://example.com/sse"}}, nil, nil); err == nil || !strings.Contains(err.Error(), "sse") {
		t.Fatalf("expected sse refusal, got %v", err)
	}
	if _, err := ToACP([]Server{{Name: "tracker", Kind: "http", URL: "https://example.com/mcp", Helper: "h"}}, nil, map[string]string{"tracker": "exit code 1"}); err == nil || !strings.Contains(err.Error(), "tracker") || !strings.Contains(err.Error(), "exit code 1") {
		t.Fatalf("expected helper failure error, got %v", err)
	}
	if _, err := ToACP([]Server{{Name: "leaky", Kind: "stdio", Command: "tool", Env: map[string]string{"API_TOKEN": testSecret}}}, nil, nil); err == nil || !strings.Contains(err.Error(), "leaky") {
		t.Fatalf("expected stdio secret refusal, got %v", err)
	}
}

func TestTranslateCursorHidesSecrets(t *testing.T) {
	servers := []Server{
		{Name: "task-board", Kind: "http", URL: "https://api.plan.example.com/mcp", Helper: "cat secret"},
		{Name: "auth-lit", Kind: "http", URL: "https://other.example.com/mcp", Headers: map[string]string{"Accept": "application/json", "Authorization": "Bearer " + testSecret}},
		{Name: "secret-stdio", Kind: "stdio", Command: "tool", Env: map[string]string{"API_KEY": testSecret}},
	}
	doc, env, notes := TranslateCursor(servers, map[string]map[string]string{
		"task-board": {"x-api-key": testSecret},
	}, nil)
	raw, _ := json.Marshal(doc)
	if strings.Contains(string(raw), testSecret) {
		t.Fatalf("secret leaked into cursor mcp doc: %s", string(raw))
	}
	if len(env) != 2 {
		t.Fatalf("expected 2 env vars, got %+v", env)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "secret-stdio") {
		t.Fatalf("expected secret-stdio note, got %q", notes)
	}
}

func TestResolveHelpersRejectsUnsafeAndEmpty(t *testing.T) {
	servers := []Server{
		{Name: "ok", Kind: "http", URL: "https://a.example/mcp", Helper: "h1"},
		{Name: "bad-hdr", Kind: "http", URL: "https://b.example/mcp", Helper: "h2"},
		{Name: "empty", Kind: "http", URL: "https://c.example/mcp", Helper: "h3"},
		{Name: "fail", Kind: "http", URL: "https://d.example/mcp", Helper: "h4"},
	}
	resolved, failures := ResolveHelpers("/tmp", servers, func(_, h string) (map[string]string, error) {
		switch h {
		case "h1":
			return map[string]string{"x-api-key": testSecret}, nil
		case "h2":
			return map[string]string{"x-api-key": "bad\nvalue"}, nil
		case "h3":
			return map[string]string{}, nil
		default:
			return nil, errors.New("exit code 2")
		}
	})
	if resolved["ok"]["x-api-key"] != testSecret {
		t.Fatalf("resolved ok = %+v", resolved)
	}
	for _, name := range []string{"bad-hdr", "empty", "fail"} {
		if failures[name] == "" {
			t.Fatalf("expected failure for %s, got %+v", name, failures)
		}
		if strings.Contains(failures[name], testSecret) || strings.Contains(failures[name], "bad\nvalue") {
			t.Fatalf("secret leaked into failure for %s: %q", name, failures[name])
		}
	}
}

func TestCheckGlobalJSONFileTopLevelAndNested(t *testing.T) {
	dir := t.TempDir()
	// Missing file is OK.
	if err := CheckGlobalJSONFile(filepath.Join(dir, "absent.json"), nil, "mcpServers"); err != nil {
		t.Fatalf("missing file should pass: %v", err)
	}

	// Top-level mcpServers (Gemini / Cursor style).
	gPath := filepath.Join(dir, "mcp_config.json")
	writeFile(t, gPath, `{"mcpServers":{"notify":{"command":"py"},"disabled_one":{"command":"x","disabled":true}}}`)
	// Nil allowlist (key absent): opt-in auditing is disabled -> passes even with global servers.
	if err := CheckGlobalJSONFile(gPath, nil, "mcpServers"); err != nil {
		t.Fatalf("nil allowlist (key absent) must skip audit, got %v", err)
	}
	// Empty non-nil allowlist (`"allowed_global_mcps": []`): opt-in auditing is active -> refuses.
	if err := CheckGlobalJSONFile(gPath, []string{}, "mcpServers"); err == nil || !strings.Contains(err.Error(), "notify") || !strings.Contains(err.Error(), gPath) {
		t.Fatalf("empty allowlist must refuse global server naming server and file, got %v", err)
	}
	if err := CheckGlobalJSONFile(gPath, []string{"notify"}, "mcpServers"); err != nil {
		t.Fatalf("allowlisted global should pass: %v", err)
	}

	// Nested mcp.servers (ZCode style).
	zPath := filepath.Join(dir, "config.json")
	writeFile(t, zPath, `{"mcp":{"servers":{"notify":{"type":"stdio","command":"py"},"extra":{"type":"stdio","command":"node"}}}}`)
	err := CheckGlobalJSONFile(zPath, []string{"notify"}, "mcp", "servers")
	if err == nil || !strings.Contains(err.Error(), "extra") || !strings.Contains(err.Error(), zPath) {
		t.Fatalf("expected refusal for extra nested server, got %v", err)
	}
	if err := CheckGlobalJSONFile(zPath, []string{"notify", "extra"}, "mcp", "servers"); err != nil {
		t.Fatalf("both allowlisted should pass: %v", err)
	}

	// Malformed JSON fails closed.
	badPath := filepath.Join(dir, "bad.json")
	writeFile(t, badPath, `{not json`)
	if err := CheckGlobalJSONFile(badPath, []string{"notify"}, "mcpServers"); err == nil || !strings.Contains(err.Error(), badPath) {
		t.Fatalf("malformed global file must fail closed, got %v", err)
	}
}

func TestReadProjectFileSymlinkAndReadAllowedGlobals(t *testing.T) {
	dir := t.TempDir()
	// Absent .mcp.json.
	pr, err := ReadProjectFile(dir)
	if err != nil || pr.Present {
		t.Fatalf("absent .mcp.json: %+v, %v", pr, err)
	}

	// Valid .mcp.json with one active and one disabled entry.
	writeFile(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{"a":{"type":"http","url":"https://a.example/mcp"},"b":{"type":"http","url":"https://b.example/mcp","disabled":true}}}`)
	pr, err = ReadProjectFile(dir)
	if err != nil || !pr.Present || len(pr.Servers) != 1 || !slices.Equal(pr.RawActive, []string{"a"}) {
		t.Fatalf("valid .mcp.json: %+v, %v", pr, err)
	}

	// ReadAllowedGlobals distinguishes absent (nil) from present empty ([]string{}).
	if got := ReadAllowedGlobals(pyjson.New()); got != nil {
		t.Fatalf("absent allowed_global_mcps must return nil, got %#v", got)
	}
	if got := ReadAllowedGlobals(pyjson.O("allowed_global_mcps", []any{})); got == nil || len(got) != 0 {
		t.Fatalf("present empty allowed_global_mcps must return non-nil empty slice, got %#v", got)
	}
	conf := pyjson.O("allowed_global_mcps", []any{" b ", "a", "b", ""})
	got := ReadAllowedGlobals(conf)
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("ReadAllowedGlobals = %v", got)
	}
	if got := MergeAllowedGlobals(nil, nil); got != nil {
		t.Fatalf("MergeAllowedGlobals(nil, nil) must be nil, got %#v", got)
	}
	if got := MergeAllowedGlobals([]string{}, nil); got == nil || len(got) != 0 {
		t.Fatalf("MergeAllowedGlobals([], nil) must be non-nil empty, got %#v", got)
	}
	if got := CloneAllowedGlobals(nil); got != nil {
		t.Fatalf("CloneAllowedGlobals(nil) must be nil, got %#v", got)
	}
	if got := CloneAllowedGlobals([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("CloneAllowedGlobals([]) must stay non-nil empty, got %#v", got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
