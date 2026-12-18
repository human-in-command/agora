package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// A connected machine with no installation still lists, with its token
// activity and a zero installation count, so the launch payload can say it
// is connected and lacks an agent instead of claiming no machine (#1039).
func TestUIRepoListLaunchMachinesPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)

	user, err := authRepo.CreateUser(ctx, domain.User{
		Login: "launchmach_owner", DisplayName: "LaunchMach Owner",
		Email: "launchmach@example.test", State: "active",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	bare, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "host-bare", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create bare machine: %v", err)
	}
	equipped, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: user.ID, Name: "host-equipped", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create equipped machine: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO machine_tokens (machine_id, token_hash, issued_via, last_used_at)
		VALUES ($1, 'tok-bare', 'enrollment', $2)
	`, bare.ID, now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert bare token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO installations (machine_id, tool, version, capabilities, measured_at)
		VALUES ($1, 'opencode', '1.0', '{}'::jsonb, $2)
	`, equipped.ID, now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("insert installation: %v", err)
	}

	repo := postgres.NewUIRepo(pool)
	rows, err := repo.ListLaunchMachines(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListLaunchMachines: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want the bare and equipped machines", rows)
	}
	byName := map[string]struct {
		activity *time.Time
		inst     int
	}{}
	for _, r := range rows {
		byName[r.Name] = struct {
			activity *time.Time
			inst     int
		}{r.LastActivityAt, r.Installations}
	}
	bareRow := byName["host-bare"]
	if bareRow.inst != 0 || bareRow.activity == nil || !bareRow.activity.Equal(now.Add(-time.Minute)) {
		t.Fatalf("bare machine = %+v, want 0 installations, activity at token last_used", bareRow)
	}
	eqRow := byName["host-equipped"]
	if eqRow.inst != 1 || eqRow.activity == nil || !eqRow.activity.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("equipped machine = %+v, want 1 installation, activity at measured_at", eqRow)
	}
}
