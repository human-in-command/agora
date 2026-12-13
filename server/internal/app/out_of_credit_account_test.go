package app

import (
	"testing"

	"agora/server/internal/domain"
)

func TestPickMachineBoundToolAccount(t *testing.T) {
	orphanID := int64(10)
	primaryID := int64(20)
	secondaryID := int64(30)
	otherProvID := int64(40)

	accounts := []domain.ToolAccount{
		{ID: orphanID, Provider: "xai", Key: "xai:legacy"},
		{ID: primaryID, Provider: "xai", Key: "xai:active"},
		{ID: secondaryID, Provider: "xai", Key: "xai:secondary"},
		{ID: otherProvID, Provider: "anthropic", Key: "anthropic:active"},
	}

	t.Run("prefers installation matching tool via ToolAccountID", func(t *testing.T) {
		insts := []domain.Installation{
			{ID: 1, Tool: "opencode", ToolAccountID: &secondaryID},
			{ID: 2, Tool: "grok", ToolAccountID: &primaryID},
		}
		got, ok := pickMachineBoundToolAccount(insts, accounts, "xai", "grok")
		if !ok || got.ID != primaryID {
			t.Fatalf("got (%+v, %v), want account %d", got, ok, primaryID)
		}
	})

	t.Run("matches installation_accounts when ToolAccountID is nil or another provider", func(t *testing.T) {
		insts := []domain.Installation{
			{
				ID:            1,
				Tool:          "opencode",
				ToolAccountID: &otherProvID,
				Accounts: []domain.InstallationAccount{
					{InstallationID: 1, ToolAccountID: primaryID},
				},
			},
		}
		got, ok := pickMachineBoundToolAccount(insts, accounts, "xai", "opencode")
		if !ok || got.ID != primaryID {
			t.Fatalf("got (%+v, %v), want account %d", got, ok, primaryID)
		}
	})

	t.Run("falls back to any installation on machine for provider when tool is empty", func(t *testing.T) {
		insts := []domain.Installation{
			{ID: 1, Tool: "claude-code", ToolAccountID: &otherProvID},
			{ID: 2, Tool: "grok", ToolAccountID: &primaryID},
		}
		got, ok := pickMachineBoundToolAccount(insts, accounts, "xai", "")
		if !ok || got.ID != primaryID {
			t.Fatalf("got (%+v, %v), want account %d", got, ok, primaryID)
		}
	})

	t.Run("returns false when no installation matches provider", func(t *testing.T) {
		insts := []domain.Installation{
			{ID: 1, Tool: "claude-code", ToolAccountID: &otherProvID},
		}
		if got, ok := pickMachineBoundToolAccount(insts, accounts, "xai", "grok"); ok {
			t.Fatalf("expected no match, got %+v", got)
		}
	})
}
