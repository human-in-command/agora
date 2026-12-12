package postgres_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestIncidentOwnerMigration000043(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000043_")); err != nil {
		t.Fatalf("migrate pre-000043: %v", err)
	}

	var userID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('incident-owner', 'Incident Owner', 'incident-owner@example.test') RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO connector_incidents (kind, severity, machine, message, occurred_at, created_at)
		VALUES ('shim_error', 'error', 'laptop', 'legacy', $1, $1)
	`, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("seed legacy incident: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000043: %v", err)
	}

	repo := postgres.NewIncidentRepo(pool)
	if _, err := repo.InsertIncidents(ctx, []domain.ConnectorIncident{{
		Kind:        domain.IncidentKindHookFailure,
		Severity:    domain.IncidentSeverityWarning,
		Machine:     "laptop",
		OwnerUserID: &userID,
		Message:     "fresh",
		OccurredAt:  time.Date(2026, 12, 8, 12, 1, 0, 0, time.UTC),
		CreatedAt:   time.Date(2026, 12, 8, 12, 1, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatalf("insert incident with owner: %v", err)
	}

	mine, err := repo.ListIncidents(ctx, domain.IncidentFilter{OwnerUserID: &userID})
	if err != nil {
		t.Fatalf("list incidents for owner: %v", err)
	}
	if len(mine) != 1 || mine[0].Message != "fresh" {
		t.Fatalf("owner sees %d incident(s), want exactly the fresh one", len(mine))
	}
	if mine[0].OwnerUserID == nil || *mine[0].OwnerUserID != userID {
		t.Fatalf("round-tripped owner_user_id = %v, want %d", mine[0].OwnerUserID, userID)
	}
	all, err := repo.ListIncidents(ctx, domain.IncidentFilter{})
	if err != nil {
		t.Fatalf("list incidents unfiltered: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("unfiltered listing sees %d incidents, want 2", len(all))
	}

	body, err := fs.ReadFile(migrations.FS, "000043_incident_owner.sql")
	if err != nil {
		t.Fatalf("read 000043: %v", err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "--") && strings.Contains(strings.ToUpper(trimmed), "CONCURRENTLY") {
			t.Fatalf("000043 must stay single-transaction safe: %s", trimmed)
		}
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000043: %v", err)
	}
}
