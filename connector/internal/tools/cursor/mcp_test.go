package cursor

import (
	"encoding/json"
	"strings"
	"testing"
)

// fakeKey: a test header value. It must never end up in `.cursor/mcp.json`,
// nor in a log, nor in a helper error.
const fakeKey = "cle-factice"

func docTaskBoard() map[string]any {
	return map[string]any{
		"mcpServers": map[string]any{
			"task-board": map[string]any{
				"type":          "http",
				"url":           "https://api.plan.example.com/mcp",
				"headersHelper": "printf '{\"x-api-key\":\"%s\"}' \"$(cat ~/.config/task-board/sentinel-agent.key)\"",
			},
			"echo": map[string]any{
				"command": "echo",
				"args":    []any{"bonjour"},
				"env":     map[string]any{"DEBUG": "1"},
			},
			"secret": map[string]any{
				"command": "outil",
				"env":     map[string]any{"API_KEY": fakeKey},
			},
			"inconnu": map[string]any{"type": "ws"},
		},
	}
}

func TestEarlierMCPMarkRecognized(t *testing.T) {
	for mark, ours := range map[any]bool{mcpMark: true, "earlier": true, "": false, 1.0: false, nil: false} {
		if isOurMCP(map[string]any{mcpMarkKey: mark}) != ours {
			t.Errorf("mark %v: expected %v", mark, ours)
		}
	}
}

func TestMCPPureTranslation(t *testing.T) {
	servers, notes := parseMCP(docTaskBoard())
	if len(notes) != 1 || !strings.Contains(notes[0], "inconnu") {
		t.Fatalf("notes %q", notes)
	}
	doc, env, notes2 := translateMCP(servers, map[string]map[string]string{
		"task-board": {"x-api-key": fakeKey, "x_api_key": fakeKey},
	}, nil)
	if doc[mcpMarkKey] != mcpMark {
		t.Fatalf("marque %v", doc[mcpMarkKey])
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{fakeKey, "headersHelper", "sentinel-agent.key", "printf"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("le fichier porterait %q : %s", forbidden, text)
		}
	}
	docServers := doc["mcpServers"].(map[string]any)
	tb := docServers["task-board"].(map[string]any)
	headers := tb["headers"].(map[string]string)
	if tb["url"] != "https://api.plan.example.com/mcp" ||
		headers["x-api-key"] != "${env:AGORA_MCP_TASK_BOARD_X_API_KEY}" ||
		headers["x_api_key"] != "${env:AGORA_MCP_TASK_BOARD_X_API_KEY_2}" {
		t.Fatalf("task-board %+v", tb)
	}
	echo := docServers["echo"].(map[string]any)
	if echo["command"] != "echo" || echo["env"].(map[string]string)["DEBUG"] != "1" {
		t.Fatalf("stdio %+v", echo)
	}
	if _, ok := docServers["secret"]; ok {
		t.Fatal("stdio à secret recopié")
	}
	if _, ok := docServers["inconnu"]; ok {
		t.Fatal("type sans url conservé")
	}
	if len(env) != 2 || env[0] != [2]string{"AGORA_MCP_TASK_BOARD_X_API_KEY", fakeKey} ||
		env[1] != [2]string{"AGORA_MCP_TASK_BOARD_X_API_KEY_2", fakeKey} {
		t.Fatalf("env %+v", env)
	}
	if len(notes2) != 1 || !strings.Contains(notes2[0], "secret omis") {
		t.Fatalf("notes %q", notes2)
	}
}

func TestMCPLiteralSecretHeader(t *testing.T) {
	servers, notes := parseMCP(map[string]any{
		"mcpServers": map[string]any{
			"autre": map[string]any{
				"type": "remote", "url": "https://exemple/mcp",
				"headers": map[string]any{"Accept": "application/json", "x-api-key": fakeKey},
			},
		},
	})
	if len(notes) != 0 || len(servers) != 1 || servers[0].kind != "http" {
		t.Fatalf("serveurs %+v notes %q", servers, notes)
	}
	doc, env, _ := translateMCP(servers, nil, nil)
	other := doc["mcpServers"].(map[string]any)["autre"].(map[string]any)
	headers := other["headers"].(map[string]string)
	if headers["Accept"] != "application/json" || headers["x-api-key"] != "${env:AGORA_MCP_AUTRE_X_API_KEY}" {
		t.Fatalf("headers %+v", headers)
	}
	if len(env) != 1 || env[0][1] != fakeKey {
		t.Fatalf("env %+v", env)
	}
	if strings.Contains(string(mustReadJSON(t, doc)), fakeKey) {
		t.Fatal("clé littérale dans le document")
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
