package connector

import (
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// What the service knows about its tools, as lines for `agora etat` and the
// final check of the installation.

func nomadView() []any {
	return []any{
		pyjson.O("tool", "claude-code", "executable", "claude", "state", "confirmed", "installed", false,
			"binary", nil, "configured_binary", nil, "version", nil,
			"launch", pyjson.O("yes", false, "reason", "claude binary not found (connector PATH, or \"binary\" in its configuration)"),
			"terminate", pyjson.O("yes", false, "reason", "claude binary not found")),
		pyjson.O("tool", "zcode", "executable", "zcode", "state", "detected", "installed", true,
			"binary", "/usr/local/bin/zcode", "configured_binary", nil, "version", "0.16.9",
			"launch", pyjson.O("yes", false, "reason", ToConfirm),
			"terminate", pyjson.O("yes", false, "reason", ToConfirm)),
	}
}

func TestToolLinesGap(t *testing.T) {
	terminal := func(exe string) string {
		if exe == "claude" {
			return "/home/l/.nvm/versions/node/v22.14.0/bin/claude"
		}
		return "/usr/local/bin/zcode"
	}
	l := strings.Join(ToolLines(nomadView(), terminal), "\n")
	for _, pattern := range []string{
		"claude-code (confirmed): binary not found by the service",
		"spawn: no — claude binary not found",
		"mismatch: this terminal finds claude at /home/l/.nvm/versions/node/v22.14.0/bin/claude, the service does not",
		"agora install --review",
		"zcode 0.16.9 (detected): /usr/local/bin/zcode",
		"spawn: no — tool detected on this machine, to be confirmed",
		"→ confirm it in Agora's Machines view",
	} {
		if !strings.Contains(l, pattern) {
			t.Errorf("manque %q dans :\n%s", pattern, l)
		}
	}
	if strings.Count(l, "mismatch") != 1 {
		t.Errorf("un seul écart (zcode : même chemin) :\n%s", l)
	}
}

func TestToolLinesAllYes(t *testing.T) {
	v := []any{pyjson.O("tool", "claude-code", "executable", "claude", "state", "confirmed", "installed", true,
		"binary", "/home/l/.nvm/versions/node/v22.14.0/bin/claude", "configured_binary", "/home/l/.nvm/versions/node/v22.14.0/bin/claude",
		"version", "2.1.295", "launch", pyjson.O("yes", true), "terminate", pyjson.O("yes", true))}
	l := strings.Join(ToolLines(v, func(string) string { return "" }), "\n")
	if !strings.Contains(l, "claude-code 2.1.295 (confirmed): /home/l/.nvm/versions/node/v22.14.0/bin/claude (config.json)") ||
		!strings.Contains(l, "spawn: yes · terminate: yes") || strings.Contains(l, "mismatch") {
		t.Fatalf("%s", l)
	}
	if len(ToolLines(nil, nil)) != 1 {
		t.Fatal("aucun outil : une ligne qui le dit")
	}
}

func TestFinalVerification(t *testing.T) {
	ok, l := VerifyCapabilities(nomadView(), map[string]bool{"claude-code": true})
	if ok {
		t.Fatal("claude-code ne lance pas : vérification en échec")
	}
	j := strings.Join(l, "\n")
	if !strings.Contains(j, "claude-code: spawn no") || !strings.Contains(j, "claude binary not found") ||
		strings.Contains(j, "zcode") {
		t.Fatalf("seuls les outils retenus : %s", j)
	}
	v := []any{pyjson.O("tool", "claude-code", "state", "confirmed", "installed", true,
		"launch", pyjson.O("yes", true), "terminate", pyjson.O("yes", true))}
	ok, l = VerifyCapabilities(v, map[string]bool{"claude-code": true})
	if !ok || !strings.Contains(strings.Join(l, ""), "claude-code: spawn yes, terminate yes") {
		t.Fatalf("%v %v", ok, l)
	}
	ok, l = VerifyCapabilities(v, map[string]bool{"zcode": true})
	if ok || !strings.Contains(strings.Join(l, ""), "zcode: not seen by the service") {
		t.Fatalf("outil retenu absent : %v %v", ok, l)
	}
}
