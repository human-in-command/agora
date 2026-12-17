package app

import (
	"testing"

	"agora/server/internal/domain"
)

// The max-tier guardrail ranks the default an installation declares when no
// --model is given: an unranked default outside the Anthropic family (cursor
// "auto") passes without approval, a declared Fable default does not.
func TestGuardedModelRankDeclaredDefault(t *testing.T) {
	agent := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 2, SessionID: 3}

	cursor := &domain.Installation{Tool: "cursor-agent", Capabilities: []byte(`{"models":[{"id":"auto","default":true},{"id":"gpt-6-luna"}]}`)}
	rank, unknown := guardedModelRank("cursor-agent", "", "", cursor, domain.StandardRank, nil, nil)
	if domain.RequiresMaxLevelApproval(agent, domain.StandardRank, rank) || unknown != "" {
		t.Fatalf("cursor-agent without --model must pass without approval, got rank %d (unknown %q)", rank, unknown)
	}

	claude := &domain.Installation{Tool: "claude-code", Capabilities: []byte(`{"models":[{"id":"claude-opus-5-5"},{"id":"claude-fable-5-2","default":true}]}`)}
	rank, _ = guardedModelRank("claude-code", "", "", claude, domain.StandardRank, nil, nil)
	if !domain.RequiresMaxLevelApproval(agent, domain.StandardRank, rank) {
		t.Fatalf("a declared Fable default must need approval, got rank %d", rank)
	}

	rank, _ = guardedModelRank("claude-code", "claude-opus-5-5", "", claude, domain.StandardRank, nil, nil)
	if domain.RequiresMaxLevelApproval(agent, domain.StandardRank, rank) {
		t.Fatalf("an explicit lower model wins over the declared default, got rank %d", rank)
	}
}
