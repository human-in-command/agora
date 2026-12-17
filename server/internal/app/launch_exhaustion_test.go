package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// #912: an explicit launch or handoff on an exhausted subscription is refused
// with 409 account_exhausted, accepted with confirm_exhausted; Odea's own
// choices (no tool/model named, automatic handoff) stay exempt.
func TestExplicitLaunchAndHandoffOnExhaustedSubscription(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	full := 100.0
	resets := now.Add(2 * time.Hour)
	anthropicID := int64(10)

	newEnv := func() (*OrchestrationService, *lot1aOrchRepo) {
		orchRepo := &lot1aOrchRepo{
			installations: []domain.Installation{
				{
					ID:            1,
					MachineID:     10,
					MachineName:   "devbox",
					Tool:          "claude-code",
					ToolAccountID: &anthropicID,
					Capabilities:  []byte(`{"models":["claude-sonnet-5-5"]}`),
				},
			},
			toolAccounts: []domain.ToolAccount{
				{ID: anthropicID, OwnerUserID: 1, Provider: "anthropic", Label: "Anthropic Pro", Type: domain.AccountTypeSubscription, BillingTier: domain.BillingTierPaid},
			},
			quotas: []domain.QuotaWindow{
				{ToolAccountID: anthropicID, WindowName: "week", Utilization: &full, MeasuredAt: now, ResetsAt: &resets},
			},
		}
		machines := &lot1aMachineRepo{machines: map[string]domain.Machine{
			"devbox": {ID: 10, OwnerUserID: 1, Name: "devbox"},
		}}
		sessions := &lot1aSessionRepo{sessions: map[int64]domain.SessionDetail{
			501: {
				Session:     domain.Session{ID: 501, AgentID: 11, Code: "s501q", Adapter: "claude-code", LastSeenAt: now},
				AgentName:   "dev",
				AgentType:   "claude-code",
				MachineID:   10,
				MachineName: "devbox",
				OwnerUserID: 1,
			},
		}}
		svc := NewOrchestrationService(stubTxManager{}, orchRepo, machines, sessions, nil, &recordingEventBus{}, &stubClock{now: now})
		return svc, orchRepo
	}
	op := domain.Actor{Kind: domain.ActorOperator, UserID: 1, UserLogin: "owner"}

	// 1. Launch path: explicit tool+model on the exhausted subscription is refused.
	svc, orchRepo := newEnv()
	_, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox", Tool: "claude-code", Model: "claude-sonnet-5-5", Role: "Worker",
	})
	assertRefusal(t, err, http.StatusConflict, domain.CodeAccountExhausted)
	if len(orchRepo.createdActions) != 0 {
		t.Fatalf("a refused launch left actions: %+v", orchRepo.createdActions)
	}

	// 2. The same launch with confirm_exhausted goes through.
	if _, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox", Tool: "claude-code", Model: "claude-sonnet-5-5", Role: "Worker", ConfirmExhausted: true,
	}); err != nil {
		t.Fatalf("confirmed launch refused: %v", err)
	}

	// 3. A launch that names no tool nor model is exempt (Odea's own choice).
	if _, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox", Level: "standard", Role: "Worker",
	}); err != nil {
		t.Fatalf("automatic launch refused: %v", err)
	}

	// 4. Handoff path: explicit tool+model toward the exhausted subscription is refused.
	svc, _ = newEnv()
	_, err = svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{
		Tool: "claude-code", Model: "claude-sonnet-5-5", Reason: "switch model",
	})
	assertRefusal(t, err, http.StatusConflict, domain.CodeAccountExhausted)

	// 5. The same handoff with confirm_exhausted goes through.
	if _, err := svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{
		Tool: "claude-code", Model: "claude-sonnet-5-5", Reason: "switch model", ConfirmExhausted: true,
	}); err != nil {
		t.Fatalf("confirmed handoff refused: %v", err)
	}

	// 6. A handoff triggered by Odea itself (auto) is exempt, even naming tool+model.
	if _, err := svc.RequestHandoff(ctx, op, 501, RequestHandoffInput{
		Tool: "claude-code", Model: "claude-sonnet-5-5", Reason: "auto relay", TriggerKind: domain.HandoffTriggerAuto,
	}); err != nil {
		t.Fatalf("automatic handoff refused: %v", err)
	}

	// 7. A subscription with room accepts the explicit launch without the flag.
	svc, orchRepo = newEnv()
	room := 60.0
	orchRepo.quotas = []domain.QuotaWindow{
		{ToolAccountID: anthropicID, WindowName: "week", Utilization: &room, MeasuredAt: now, ResetsAt: &resets},
	}
	if _, err := svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox", Tool: "claude-code", Model: "claude-sonnet-5-5", Role: "Worker",
	}); err != nil {
		t.Fatalf("launch on a subscription with room refused: %v", err)
	}

	// 8. The refusal says which subscription and until when.
	svc, _ = newEnv()
	_, err = svc.LaunchSession(ctx, op, LaunchSessionInput{
		Machine: "devbox", Tool: "claude-code", Model: "claude-sonnet-5-5", Role: "Worker",
	})
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Code != domain.CodeAccountExhausted {
		t.Fatalf("want account_exhausted, got %v", err)
	}
	if ref.Details["account_id"] != anthropicID {
		t.Fatalf("details.account_id = %v, want %d", ref.Details["account_id"], anthropicID)
	}
}
