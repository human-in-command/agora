package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// A machine offers the models another machine of its owner read on the same subscription,
// never those of another owner.
func TestInstallationsShareTheirSubscriptionModels(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	machine := func(login, name, models string, user int64) (int64, int64) {
		if user == 0 {
			u, err := postgres.NewAuthRepo(pool).CreateUser(ctx, domain.User{
				Login: login, DisplayName: login, Email: login + "@example.test", State: "active",
			})
			if err != nil {
				t.Fatalf("create user: %v", err)
			}
			user = u.ID
		}
		m, err := postgres.NewMachineRepo(pool).CreateMachine(ctx, domain.Machine{
			OwnerUserID: user, Name: name, Kind: "machine", CreatedAt: now,
		})
		if err != nil {
			t.Fatalf("create machine: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO installations (machine_id, tool, version, capabilities, measured_at)
			VALUES ($1, 'cursor-agent', '1.0.0', jsonb_build_object('subscription', 's', 'models', $2::jsonb), $3)
		`, m.ID, models, now); err != nil {
			t.Fatalf("insert installation: %v", err)
		}
		return user, m.ID
	}
	owner, _ := machine("owner_a", "host-a", `["mine"]`, 0)
	_, second := machine("", "host-b", `["auto"]`, owner)
	machine("owner_b", "host-c", `["theirs"]`, 0)

	insts, err := postgres.NewOrchestrationRepo(pool).ListInstallationsByMachine(ctx, second)
	if err != nil || len(insts) != 1 || insts[0].MachineID != second {
		t.Fatalf("installations = %+v, err %v", insts, err)
	}
	caps := string(insts[0].Capabilities)
	if !strings.Contains(caps, `"mine"`) || strings.Contains(caps, `"theirs"`) {
		t.Fatalf("models of the machine: %s", caps)
	}
	all, err := postgres.NewWorkerRepo(pool).ListOwnerInstallations(ctx, owner)
	if err != nil || len(all) != 2 || !strings.Contains(string(all[1].Capabilities), `"mine"`) {
		t.Fatalf("owner installations = %+v, err %v", all, err)
	}
}
