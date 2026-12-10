package connector

import (
	"testing"

	"agora/connector/internal/contract"
)

// keyedProvider: a provider of one account, whose identifier is the given key.
type keyedProvider struct{ key, tool string }

func (keyedProvider) Name() string  { return "cursor" }
func (keyedProvider) Label() string { return "Cursor" }
func (p keyedProvider) MachineAccounts() ([]contract.LocalAccount, error) {
	return []contract.LocalAccount{{Provider: "cursor", Label: "Team", Type: "subscription", Tools: []string{p.tool}}}, nil
}
func (p keyedProvider) Identifier(contract.LocalAccount) string { return p.key }

func TestToolSubscriptions(t *testing.T) {
	read := func(p ...contract.Provider) map[string]string {
		return (&Connector{Providers: p, Journal: func(string) {}}).toolSubscriptions()
	}
	one := read(keyedProvider{"cursor:team:a", "cursor-agent"})["cursor-agent"]
	if one == "" || one == "cursor:team:a" {
		t.Fatalf("a known account gives a fingerprint, never its identifier: %q", one)
	}
	if again := read(keyedProvider{"cursor:team:a", "cursor-agent"})["cursor-agent"]; again != one {
		t.Fatalf("the same account must give the same fingerprint: %q, %q", one, again)
	}
	if other := read(keyedProvider{"cursor:team:b", "cursor-agent"})["cursor-agent"]; other == one {
		t.Fatal("two accounts must not share a fingerprint")
	}
	if n := read(keyedProvider{"", "cursor-agent"}); len(n) != 0 {
		t.Fatalf("an account without identity says nothing: %v", n)
	}
	if n := read(keyedProvider{"k:1", "cursor-agent"}, keyedProvider{"k:2", "cursor-agent"}); len(n) != 0 {
		t.Fatalf("a tool on two accounts says nothing: %v", n)
	}
	excluded := &Connector{Providers: []contract.Provider{keyedProvider{"k:1", "cursor-agent"}}, Journal: func(string) {},
		choices: Choices{"comptes": {"k:1": "exclu"}}}
	if n := excluded.toolSubscriptions(); len(n) != 0 {
		t.Fatalf("an excluded account says nothing: %v", n)
	}
}
