package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type freeBackoffStubRepo struct {
	ports.OrchestrationRepository
	accounts []domain.ToolAccount
	upserted []domain.ToolAccount
}

func (r *freeBackoffStubRepo) ListToolAccountsByOwner(context.Context, int64) ([]domain.ToolAccount, error) {
	out := make([]domain.ToolAccount, len(r.accounts))
	copy(out, r.accounts)
	return out, nil
}

func (r *freeBackoffStubRepo) UpsertToolAccount(_ context.Context, acc domain.ToolAccount) (domain.ToolAccount, error) {
	r.upserted = append(r.upserted, acc)
	for i := range r.accounts {
		if r.accounts[i].Key == acc.Key {
			r.accounts[i].Capabilities = acc.Capabilities
			return r.accounts[i], nil
		}
	}
	return acc, nil
}

func TestFreeAccountBackoffFailureAndClearOnSuccess(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	accID := int64(42)
	repo := &freeBackoffStubRepo{
		accounts: []domain.ToolAccount{
			{
				ID:           accID,
				OwnerUserID:  7,
				Provider:     "opencode",
				Label:        "OpenCode Zen",
				Type:         domain.AccountTypeSubscription,
				BillingTier:  domain.BillingTierFree,
				Key:          "opencode:zen",
				Capabilities: []byte(`{"plan":"free"}`),
			},
			{
				ID:          43,
				OwnerUserID: 7,
				Provider:    "google",
				Label:       "Google",
				Type:        domain.AccountTypeSubscription,
				BillingTier: domain.BillingTierPaid,
				Key:         "google:ultra",
			},
		},
	}
	svc := &OrchestrationService{repo: repo}

	act := domain.Action{
		ID:                  100,
		Type:                domain.ActionTypeSessionSpawn,
		State:               domain.ActionStateFailed,
		TargetToolAccountID: &accID,
		Parameters:          json.RawMessage(`{"tool":"opencode","model":"opencode/muse-ember-1.1-free"}`),
	}
	actor := domain.Actor{Kind: domain.ActorMachine, UserID: 7, MachineID: 1}

	// 1. 503 failure sets 10m retry_at backoff on OpenCode Zen.
	svc.updateFreeAccountBackoffAfterAction(context.Background(), actor, act, ActionResultInput{Error: "HTTP 503 Service Unavailable"}, nil, now)
	if len(repo.upserted) != 1 {
		t.Fatalf("expected 1 upsert after 503, got %d", len(repo.upserted))
	}
	st1 := domain.ActiveAccountBackoff(repo.accounts[0].Capabilities, now.Add(time.Minute))
	if st1 == nil || st1.N != 1 || !st1.Until.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("unexpected backoff after 1st failure: %+v", st1)
	}

	// 2. Non-quota error does NOT advance backoff.
	svc.updateFreeAccountBackoffAfterAction(context.Background(), actor, act, ActionResultInput{Error: "workspace path missing"}, nil, now.Add(2*time.Minute))
	if len(repo.upserted) != 1 {
		t.Fatalf("non-quota error must not update backoff, got %d upserts", len(repo.upserted))
	}

	// 3. Candidate retry past retry_at succeeds -> backoff cleared back to nil.
	actDone := act
	actDone.State = domain.ActionStateDone
	svc.updateFreeAccountBackoffAfterAction(context.Background(), actor, actDone, ActionResultInput{}, nil, now.Add(12*time.Minute))
	if domain.ReadAccountBackoff(repo.accounts[0].Capabilities) != nil {
		t.Fatalf("expected backoff cleared on spawn done, got %s", string(repo.accounts[0].Capabilities))
	}

	// 4. Paid account is never paused by free backoff helper.
	paidID := int64(43)
	paidAct := act
	paidAct.TargetToolAccountID = &paidID
	before := len(repo.upserted)
	svc.updateFreeAccountBackoffAfterAction(context.Background(), actor, paidAct, ActionResultInput{Error: "HTTP 503"}, nil, now)
	if len(repo.upserted) != before {
		t.Fatalf("paid account must not receive free backoff")
	}
}
