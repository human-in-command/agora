package connector

import (
	"slices"
	"testing"

	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/mcpconf"
	"agora/connector/internal/pyjson"
)

func TestAllowedGlobalMCPsConfigRoundTripAndWiring(t *testing.T) {
	// Absent key stays nil (opt-in disabled).
	absent := config.Internal(pyjson.O("url", "https://agora.example"))
	if got := mcpconf.ReadAllowedGlobals(absent); got != nil {
		t.Fatalf("absent allowed_global_mcps must be nil, got %#v", got)
	}

	// Present empty list stays non-nil empty slice (opt-in enabled, allow none).
	emptyRaw := pyjson.O("url", "https://agora.example", "allowed_global_mcps", []any{})
	emptyInternal := config.Internal(emptyRaw)
	if got := mcpconf.ReadAllowedGlobals(emptyInternal); got == nil || len(got) != 0 {
		t.Fatalf("present empty allowed_global_mcps must be non-nil empty, got %#v", got)
	}
	emptyFile := config.FileForm(emptyInternal)
	if got := mcpconf.ReadAllowedGlobals(emptyFile); got == nil || len(got) != 0 {
		t.Fatalf("FileForm dropped empty allowed_global_mcps: %#v", got)
	}

	// Present non-empty list survives Internal <-> FileForm and wires into tools.
	raw := pyjson.O("url", "https://agora.example", "allowed_global_mcps", []any{"host-notify"})
	internal := config.Internal(raw)
	if got := mcpconf.ReadAllowedGlobals(internal); !slices.Equal(got, []string{"host-notify"}) {
		t.Fatalf("Internal dropped allowed_global_mcps: %v", got)
	}
	fileForm := config.FileForm(internal)
	if got := mcpconf.ReadAllowedGlobals(fileForm); !slices.Equal(got, []string{"host-notify"}) {
		t.Fatalf("FileForm dropped allowed_global_mcps: %v", got)
	}

	c := New(internal, "", machine.LocalePath(), func(string) {})
	wired := 0
	for _, tool := range c.Tools {
		if _, ok := tool.(contract.GlobalMCPPolicy); ok {
			wired++
		}
	}
	if wired < 3 {
		t.Fatalf("expected at least 3 tools implementing GlobalMCPPolicy (gemini, cursor-agent, zcode), got %d", wired)
	}
}
