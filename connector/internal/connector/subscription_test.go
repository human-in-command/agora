package connector

import (
	"testing"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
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

// servingProvider: a provider of one account on another provider's tool.
type servingProvider struct{ provider, tool, key string }

func (p servingProvider) Name() string  { return p.provider }
func (p servingProvider) Label() string { return p.provider }
func (p servingProvider) MachineAccounts() ([]contract.LocalAccount, error) {
	return []contract.LocalAccount{{Provider: p.provider, Label: p.key, Type: "subscription", Tools: []string{p.tool}}}, nil
}
func (p servingProvider) Identifier(contract.LocalAccount) string { return p.key }

func TestToolSubscriptionProviders(t *testing.T) {
	read := func(p ...contract.Provider) map[string]string {
		_, providers := (&Connector{Providers: p, Journal: func(string) {}}).toolSubscriptionData()
		return providers
	}
	if got := read(servingProvider{"anthropic", "claude-code", "anthropic:a"})["claude-code"]; got != "anthropic" {
		t.Fatalf("one account: provider = %q, want anthropic", got)
	}
	// Several accounts of one provider still name that provider (the
	// fingerprint stays ambiguous, the provider does not).
	if got := read(
		servingProvider{"anthropic", "claude-code", "anthropic:a"},
		servingProvider{"anthropic", "claude-code", "anthropic:b"},
	)["claude-code"]; got != "anthropic" {
		t.Fatalf("two accounts of one provider: provider = %q, want anthropic", got)
	}
	if got := read(
		servingProvider{"anthropic", "claude-code", "a"},
		servingProvider{"openrouter", "claude-code", "b"},
	)["claude-code"]; got != "" {
		t.Fatalf("two providers behind one tool: provider = %q, want empty", got)
	}
}

func TestDeclarationCarriesLinkedAccountProvider(t *testing.T) {
	c := modelsBench(t)
	c.Providers = []contract.Provider{servingProvider{"anthropic", "claude-code", "anthropic:team:a"}}
	var claudeEntry *pyjson.Object
	for _, x := range bodyInstallations(t, c) {
		o := pyjson.Obj(x)
		switch pyjson.Str(o.Get("outil")) {
		case "claude-code":
			claudeEntry = o
		case "zcode":
			if got := pyjson.Str(o.Get("provider")); got != "" {
				t.Fatalf("zcode has no serving account here, provider = %q, want empty", got)
			}
		}
	}
	if claudeEntry == nil {
		t.Fatal("claude-code not declared")
	}
	if got := pyjson.Str(claudeEntry.Get("provider")); got != "anthropic" {
		t.Fatalf("claude-code declared provider = %q, want anthropic", got)
	}
}
