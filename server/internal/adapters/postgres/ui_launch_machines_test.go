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

// First-thread detection (#1039): owning a thread counts, participating
// through one's agent counts, a stranger's thread does not.
func TestUIRepoUserHasAnyThreadPG17(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	repo := postgres.NewUIRepo(pool)
	mkUser := func(login string) domain.User {
		t.Helper()
		u, err := authRepo.CreateUser(ctx, domain.User{
			Login: login, DisplayName: login, Email: login + "@example.test", State: "active",
		})
		if err != nil {
			t.Fatalf("create user %s: %v", login, err)
		}
		return u
	}
	owner := mkUser("firstthread_owner")
	guest := mkUser("firstthread_guest")
	stranger := mkUser("firstthread_stranger")
	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: owner.ID, Name: "host-first", Kind: "machine", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	has := func(u domain.User) bool {
		t.Helper()
		v, err := repo.UserHasAnyThread(ctx, u.ID)
		if err != nil {
			t.Fatalf("UserHasAnyThread(%s): %v", u.Login, err)
		}
		return v
	}
	if has(owner) || has(guest) {
		t.Fatal("no thread exists yet, both users must report none")
	}
	var ownerAgentID, guestAgentID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'owner-agent', 'claude-code', 'agora', $2, $3, $3) RETURNING id
	`, mach.ID, owner.ID, now).Scan(&ownerAgentID); err != nil {
		t.Fatalf("insert owner agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, name, agent_type, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'guest-agent', 'human', '', $2, $3, $3) RETURNING id
	`, mach.ID, guest.ID, now).Scan(&guestAgentID); err != nil {
		t.Fatalf("insert guest agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (owner_user_id, subject, created_by, scope, state, created_at)
		VALUES ($1, 'First thread test', $2, 'personal', 'closed', $3) RETURNING id
	`, owner.ID, ownerAgentID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, role) VALUES ($1, $2, 'member')
	`, threadID, guestAgentID); err != nil {
		t.Fatalf("insert guest participant: %v", err)
	}
	if !has(owner) {
		t.Error("owner of a closed thread must report a thread")
	}
	if !has(guest) {
		t.Error("participant through own agent must report a thread")
	}
	if has(stranger) {
		t.Error("stranger to the only thread must report none")
	}
}
