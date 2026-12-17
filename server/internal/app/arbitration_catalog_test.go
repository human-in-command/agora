package app

import (
	"strings"
	"testing"

	"agora/server/internal/domain"
)

// Known installations that are all suspended offer no candidate at all:
// arbitration must not fall back to the whole grid and pick a tool the
// machine does not have (#732). With no known installation the grid alone
// is offered, as before.
func TestResolveArbitrableModelsForAccountsKnownInstallationsSuspended(t *testing.T) {
	anthropicID, openaiID, googleID := int64(1), int64(2), int64(3)
	allSuspended := []domain.ToolAccount{
		{ID: anthropicID, Provider: "anthropic", Suspended: true},
		{ID: openaiID, Provider: "openai", Suspended: true},
		// An active subscription with no installation on this machine must
		// not revive a candidate either.
		{ID: googleID, Provider: "google"},
	}
	oneActive := []domain.ToolAccount{
		{ID: anthropicID, Provider: "anthropic", Suspended: true},
		{ID: openaiID, Provider: "openai"},
	}
	known := []domain.Installation{
		{ID: 10, MachineID: 7, Tool: "claude-code", ToolAccountID: &anthropicID},
		{ID: 11, MachineID: 7, Tool: "codex", ToolAccountID: &openaiID},
	}

	cases := []struct {
		name       string
		insts      []domain.Installation
		accounts   []domain.ToolAccount
		wantEmpty  bool
		wantID     string // a model that must be offered; "" when wantEmpty
		forbidTool string // no model of this tool may be offered; "" for none
	}{
		{
			name:      "every known installation suspended",
			insts:     known,
			accounts:  allSuspended,
			wantEmpty: true,
		},
		{
			name:     "no installation known",
			insts:    nil,
			accounts: nil,
			wantID:   "claude-sonnet-5-5",
		},
		{
			name:     "no installation known with accounts",
			insts:    nil,
			accounts: oneActive,
			wantID:   "claude-sonnet-5-5",
		},
		{
			name:       "at least one active installation",
			insts:      known,
			accounts:   oneActive,
			wantID:     "gpt-6.1-terra",
			forbidTool: "claude-code",
		},
		{
			name:     "a blank tool names no known installation",
			insts:    []domain.Installation{{ID: 12, MachineID: 7, Tool: "  "}},
			accounts: allSuspended,
			wantID:   "claude-sonnet-5-5",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			models := resolveArbitrableModelsForAccounts(c.insts, c.accounts, nil, nil)
			if c.wantEmpty {
				if len(models) != 0 {
					t.Fatalf("models = %+v, want no candidate", models)
				}
				return
			}
			found := false
			for _, m := range models {
				if m.ID == c.wantID {
					found = true
				}
				if c.forbidTool != "" && strings.EqualFold(m.Tool, c.forbidTool) {
					t.Fatalf("model of suspended tool %q offered: %+v", c.forbidTool, m)
				}
			}
			if !found {
				t.Fatalf("models = %+v, want one with ID %q", models, c.wantID)
			}
		})
	}
}
