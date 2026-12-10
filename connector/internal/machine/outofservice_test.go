package machine

import (
	"strings"
	"testing"
)

// The line that takes a process out of the connector's group.
func TestOutOfServiceCommand(t *testing.T) {
	c := OutOfServiceCommand("/usr/bin/systemd-run", []string{"/x/claude", "--bg", "-n", "a b"}, "agora-claude-0402dac4-17")
	if got := strings.Join(c, "|"); got != "/usr/bin/systemd-run|--user|--scope|--collect|--quiet|--unit=agora-claude-0402dac4-17|--description=agora-claude-0402dac4-17|--|/x/claude|--bg|-n|a b" {
		t.Errorf("commande : %s", got)
	}
	if n := UnitName("agora-claude-cse_01/é x"); n != "agora-claude-cse_01---x" {
		t.Errorf("nom d'unité assaini : %q", n)
	}
	if n := UnitName(strings.Repeat("a", 300)); len(n) != 200 {
		t.Errorf("nom d'unité borné : %d", len(n))
	}
}
