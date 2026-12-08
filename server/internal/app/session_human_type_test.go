package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// A connector cannot declare a session as a human: human-authored messages
// approve the max launch level, so a session must never pass for one.
func TestDeclareSessionRefusesHumanAgentType(t *testing.T) {
	svc := NewSessionService(nil, nil, nil, welcomeTestClock{now: time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)}, "test")
	actor := domain.Actor{Kind: domain.ActorMachine, MachineID: 3, UserID: 1}
	for _, agentType := range []string{"human", "Humain", " human "} {
		_, err := svc.DeclareSession(context.Background(), actor, DeclareSessionInput{AgentType: agentType, Name: "posing-human"})
		var ref *domain.Refusal
		if !errors.As(err, &ref) || ref.Status != 422 {
			t.Fatalf("agent_type %q: want 422 refusal, got %v", agentType, err)
		}
	}
}
