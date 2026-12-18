package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// The single trial of a free account (#1022): one claim at a time, never erased by a
// writer holding an older read of the capabilities, ended by writing the pause.
func TestAccountTrialClaimAndUpsert(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var userID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner-trial', 'Owner', 'owner-trial@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	repo := postgres.NewOrchestrationRepo(pool)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	ended := domain.AccountBackoff{N: 1, Until: now.Add(-time.Minute), Reason: "usage limit reached"}
	acc, err := repo.UpsertToolAccount(ctx, domain.ToolAccount{
		OwnerUserID: userID, Provider: "grok", Label: "grok", Type: "subscription", BillingTier: domain.BillingTierFree,
		Capabilities: domain.WriteAccountBackoff(nil, &ended), Key: "grok-free",
	})
	if err != nil {
		t.Fatalf("upsert account: %v", err)
	}

	first, err := repo.ClaimAccountTrial(ctx, acc.ID, now, now.Add(domain.TrialWindow))
	if err != nil || !first {
		t.Fatalf("first claim = %v, %v; want true", first, err)
	}
	second, err := repo.ClaimAccountTrial(ctx, acc.ID, now.Add(time.Minute), now.Add(time.Minute+domain.TrialWindow))
	if err != nil || second {
		t.Fatalf("second claim while held = %v, %v; want false", second, err)
	}
	// A writer holding the read from before the claim must not erase the trial.
	stale := domain.ToolAccount{OwnerUserID: userID, Provider: "grok", Label: "grok", Type: "subscription", Key: "grok-free",
		Capabilities: domain.WriteAccountBackoff(nil, &ended)}
	got, err := repo.UpsertToolAccount(ctx, stale)
	if err != nil {
		t.Fatalf("stale upsert: %v", err)
	}
	if !domain.TrialHeld(got.Capabilities, now.Add(time.Minute)) {
		t.Fatalf("a stale writer erased the trial: %s", got.Capabilities)
	}
	// Writing the pause (a new failure) ends it, through the read that carries it.
	next := domain.AdvanceAccountBackoff(&ended, "usage limit reached", now.Add(2*time.Minute), nil)
	got.Capabilities = domain.WriteAccountBackoff(got.Capabilities, &next)
	got, err = repo.UpsertToolAccount(ctx, got)
	if err != nil {
		t.Fatalf("failure upsert: %v", err)
	}
	if domain.TrialHeld(got.Capabilities, now.Add(2*time.Minute)) || domain.TrialUntil(got.Capabilities, now.Add(2*time.Minute)) != nil {
		t.Fatalf("a new failure must end the trial: %s", got.Capabilities)
	}
	// An expired trial can be claimed again.
	again, err := repo.ClaimAccountTrial(ctx, acc.ID, now.Add(3*time.Minute), now.Add(3*time.Minute+domain.TrialWindow))
	if err != nil || !again {
		t.Fatalf("claim after the trial ended = %v, %v; want true", again, err)
	}
	late, err := repo.ClaimAccountTrial(ctx, acc.ID, now.Add(3*time.Minute+domain.TrialWindow+time.Second), now.Add(time.Hour))
	if err != nil || !late {
		t.Fatalf("claim after the trial expired = %v, %v; want true", late, err)
	}
}
