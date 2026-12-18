package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestMergeDefaultAccount folds a default account into the identified one:
// marks (the target's wins), sessions' references, quota history, live quotas
// (the most recent measurement wins), settings, the automatic alias, and the
// deletion of the empty ghost; then checks the alias redirects a keyless
// report, and stops doing so once a second identified account exists.
func TestMergeDefaultAccount(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var userID, ghost, target int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('merge-owner', 'Merge Owner', 'merge-owner@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	seedAccount := func(key string, dst *int64) {
		if err := pool.QueryRow(ctx, `INSERT INTO tool_accounts (owner_user_id, provider, label, type, key) VALUES ($1, 'xai', 'xAI', 'subscription', $2) RETURNING id`, userID, key).Scan(dst); err != nil {
			t.Fatalf("seed account %s: %v", key, err)
		}
	}
	seedAccount("xai:default", &ghost)
	seedAccount("xai:account:real", &target)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	now := time.Now().UTC()
	exec(`INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_by) VALUES ($1,'zdr','confirmed','op'), ($1,'suspended','confirmed','op'), ($2,'zdr','excluded','op')`, ghost, target)
	exec(`INSERT INTO quotas (tool_account_id, scope, window_name, utilization, measured_at, source, reliability) VALUES ($1,'','week',10,$3,'s','observed'), ($1,'','5h',5,$3,'s','observed'), ($2,'','week',90,$4,'s','observed')`, ghost, target, now, now.Add(-time.Hour))
	exec(`INSERT INTO quota_history (owner_user_id, tool_account_id, window_name, utilization, measured_at) VALUES ($1,$2,'week',1,$3)`, userID, ghost, now)
	exec(`UPDATE tool_accounts SET preferred_tool = 'grok' WHERE id = $1`, ghost)

	repo := postgres.NewOrchestrationRepo(pool)
	discarded, err := repo.MergeDefaultAccount(ctx, ports.MergeDefaultAccountParams{OwnerUserID: userID, GhostID: ghost, GhostKey: "xai:default", TargetID: target, Now: now})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(discarded) != 1 || discarded[0].Kind != "zdr" || discarded[0].State != "confirmed" {
		t.Fatalf("discarded = %+v, want the ghost zdr mark", discarded)
	}
	var n int
	count := func(q string, args ...any) int {
		t.Helper()
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if count(`SELECT count(*) FROM tool_accounts WHERE id = $1`, ghost) != 0 {
		t.Error("the ghost account must be deleted")
	}
	if count(`SELECT count(*) FROM tool_account_choices WHERE tool_account_id = $1 AND kind = 'suspended' AND state = 'confirmed'`, target) != 1 {
		t.Error("the suspended mark must follow")
	}
	if count(`SELECT count(*) FROM tool_account_choices WHERE tool_account_id = $1 AND kind = 'zdr' AND state = 'excluded'`, target) != 1 {
		t.Error("the target's own zdr mark must stay")
	}
	if count(`SELECT count(*) FROM quota_history WHERE tool_account_id = $1`, target) != 1 {
		t.Error("quota history must move")
	}
	if count(`SELECT count(*) FROM quotas WHERE tool_account_id = $1`, target) != 2 ||
		count(`SELECT count(*) FROM quotas WHERE tool_account_id = $1 AND window_name = 'week' AND utilization = 10`, target) != 1 {
		t.Error("quotas: the 5h window moves and the most recent week measurement wins")
	}
	if count(`SELECT count(*) FROM tool_accounts WHERE id = $1 AND preferred_tool = 'grok'`, target) != 1 {
		t.Error("the preferred tool must follow when the target has none")
	}

	got, err := repo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: userID, Provider: "xai", Label: "xai", Type: "subscription", Key: "xai:default"})
	if err != nil || got.ID != target {
		t.Fatalf("keyless report = (%+v, %v), want the identified account %d and no revived ghost", got, err, target)
	}
	var other int64
	seedAccount("xai:account:other", &other)
	got, err = repo.UpsertToolAccount(ctx, domain.ToolAccount{OwnerUserID: userID, Provider: "xai", Label: "xai", Type: "subscription", Key: "xai:default"})
	if err != nil || got.ID == target || got.ID == other {
		t.Fatalf("with two identified accounts a keyless report must not go to either: (%+v, %v)", got, err)
	}
}
