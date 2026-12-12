package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestIncidentRepoListScopedToOwner(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	seedOwnerWithMachine := func(login, machineName string) (userID int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			INSERT INTO users (login, display_name, email, created_at)
			VALUES ($1, $1, $1@example.test, $2) RETURNING id
		`, login, now).Scan(&userID); err != nil {
			t.Fatalf("seed user %s: %v", login, err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO machines (owner_user_id, name, kind, created_at)
			VALUES ($1, $2, 'machine', $3)
		`, userID, machineName, now); err != nil {
			t.Fatalf("seed machine %s: %v", machineName, err)
		}
		return userID
	}

	alice := seedOwnerWithMachine("alice-inc", "alice-laptop")
	bob := seedOwnerWithMachine("bob-inc", "bob-box")

	repo := postgres.NewIncidentRepo(pool)
	seed := []domain.ConnectorIncident{
		{Kind: domain.IncidentKindShimError, Severity: domain.IncidentSeverityError, Machine: "alice-laptop", Message: "m1", OccurredAt: now, CreatedAt: now},
		{Kind: domain.IncidentKindEmptyTurn, Severity: domain.IncidentSeverityWarning, Machine: "bob-box", Message: "m2", OccurredAt: now, CreatedAt: now},
		{Kind: domain.IncidentKindOther, Severity: domain.IncidentSeverityWarning, Machine: "unclaimed-host", Message: "m3", OccurredAt: now, CreatedAt: now},
	}
	if _, err := repo.InsertIncidents(ctx, seed); err != nil {
		t.Fatalf("seed incidents: %v", err)
	}

	machinesOf := func(incs []domain.ConnectorIncident) []string {
		out := make([]string, 0, len(incs))
		for _, inc := range incs {
			out = append(out, inc.Machine)
		}
		return out
	}

	listForOwner := func(ownerID int64) []string {
		filtered, err := repo.ListIncidents(ctx, domain.IncidentFilter{OwnerUserID: &ownerID})
		if err != nil {
			t.Fatalf("list incidents for owner %d: %v", ownerID, err)
		}
		return machinesOf(filtered)
	}

	if got := listForOwner(alice); len(got) != 1 || got[0] != "alice-laptop" {
		t.Errorf("owner %d sees %v, want [alice-laptop]", alice, got)
	}
	if got := listForOwner(bob); len(got) != 1 || got[0] != "bob-box" {
		t.Errorf("owner %d sees %v, want [bob-box]", bob, got)
	}

	unknown := int64(999999)
	if got := listForOwner(unknown); len(got) != 0 {
		t.Errorf("unknown owner sees %v, want none", got)
	}
	all, err := repo.ListIncidents(ctx, domain.IncidentFilter{})
	if err != nil {
		t.Fatalf("list incidents unfiltered: %v", err)
	}
	if got := machinesOf(all); len(got) != 3 {
		t.Errorf("unfiltered listing sees %v, want all three machines", got)
	}
}
