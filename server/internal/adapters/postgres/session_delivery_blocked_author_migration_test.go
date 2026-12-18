package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

// TestSessionDeliveryBlockedAuthorMigration000058 upgrades a populated
// database from pre-000058, re-runs 000058 for idempotency, and verifies the
// author rule end to end through the repository: a legacy blocked row is
// backfilled 'delivery'; a turn failure sets author 'turn'; an empty or
// non-empty heartbeat never overwrites a 'turn' state; an empty heartbeat
// clears only a 'delivery' (or legacy NULL) state; a successful turn clears
// only 'turn'.
func TestSessionDeliveryBlockedAuthorMigration000058(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000058_")); err != nil {
		t.Fatalf("migrate pre-000058: %v", err)
	}

	var userID, machineID, agentID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner58', 'Owner', 'owner58@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box58', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	seedSession := func(code, blocked string) int64 {
		t.Helper()
		var id int64
		var b *string
		if blocked != "" {
			b = &blocked
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, delivery_blocked)
			VALUES ($1, $2, 'gemini', 'poll', now(), now(), $3) RETURNING id
		`, agentID, code, b).Scan(&id); err != nil {
			t.Fatalf("seed session %s: %v", code, err)
		}
		return id
	}
	legacyBlocked := seedSession("s0058", "signed out of the tool")
	plain := seedSession("s0059", "")

	// Apply 000058 and re-run it to verify idempotency.
	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000058: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000058_session_delivery_blocked_author.sql")
	if err != nil {
		t.Fatalf("read 000058: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000058: %v", err)
	}

	readAuthor := func(id int64) (blocked, author *string) {
		t.Helper()
		var b, a *string
		if err := pool.QueryRow(ctx, `SELECT delivery_blocked, delivery_blocked_author FROM sessions WHERE id = $1`, id).Scan(&b, &a); err != nil {
			t.Fatalf("read session %d: %v", id, err)
		}
		return b, a
	}
	// Legacy blocked row: backfilled as heartbeat-authored; plain row: NULL.
	if b, a := readAuthor(legacyBlocked); b == nil || *b != "signed out of the tool" || a == nil || *a != "delivery" {
		t.Fatalf("legacy blocked row: blocked=%v author=%v, want author 'delivery'", b, a)
	}
	if b, a := readAuthor(plain); b != nil || a != nil {
		t.Fatalf("plain row: blocked=%v author=%v, want both NULL", b, a)
	}
	// The closed list rejects anything else.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET delivery_blocked_author = 'banana' WHERE id = $1`, plain); err == nil {
		t.Fatal("CHECK must reject an author outside the closed list")
	}

	// The author rule, through the repository.
	repo := postgres.NewOrchestrationRepo(pool)
	// timestamptz stores microseconds: truncate so the round-trip compares equal.
	now := time.Now().UTC().Truncate(time.Microsecond)

	// A failed turn sets author 'turn' on the plain session.
	if err := repo.SetTurnFailureBlockage(ctx, plain, "the model is gone", "model_gone", now); err != nil {
		t.Fatalf("SetTurnFailureBlockage: %v", err)
	}
	if b, a := readAuthor(plain); b == nil || *b != "the model is gone" || a == nil || *a != "turn" {
		t.Fatalf("after turn failure: blocked=%v author=%v, want author 'turn'", b, a)
	}
	// An empty heartbeat does NOT clear a turn state — but it still refreshes
	// last_seen_at (only the blocked columns depend on the author).
	oldSeen := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`, plain, oldSeen); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if err := repo.UpdateDeliveryHeartbeat(ctx, plain, &empty, now); err != nil {
		t.Fatalf("heartbeat empty: %v", err)
	}
	if b, a := readAuthor(plain); b == nil || *b != "the model is gone" || a == nil || *a != "turn" {
		t.Fatalf("empty heartbeat erased a turn state: blocked=%v author=%v", b, a)
	}
	var seen time.Time
	if err := pool.QueryRow(ctx, `SELECT last_seen_at FROM sessions WHERE id = $1`, plain).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if !seen.Equal(now) {
		t.Fatalf("last_seen_at must be refreshed even on a turn-authored row: got %v want %v", seen, now)
	}
	// A non-empty heartbeat does NOT overwrite a turn state either.
	hb := "signed out of the tool"
	if err := repo.UpdateDeliveryHeartbeat(ctx, plain, &hb, now); err != nil {
		t.Fatalf("heartbeat non-empty: %v", err)
	}
	if b, _ := readAuthor(plain); b == nil || *b != "the model is gone" {
		t.Fatalf("heartbeat overwrote a turn state: blocked=%v", b)
	}
	// A successful turn clears only the turn state.
	if err := repo.ClearTurnBlockage(ctx, plain); err != nil {
		t.Fatalf("ClearTurnBlockage: %v", err)
	}
	if b, a := readAuthor(plain); b != nil || a != nil {
		t.Fatalf("after ClearTurnBlockage: blocked=%v author=%v, want both NULL", b, a)
	}
	// Clearing nothing is a no-op (no error).
	if err := repo.ClearTurnBlockage(ctx, plain); err != nil {
		t.Fatalf("ClearTurnBlockage on empty: %v", err)
	}

	// On the legacy delivery-authored row: a non-empty heartbeat rewrites it
	// (same author), an empty one clears it, and a turn success does NOT.
	if err := repo.SetTurnFailureBlockage(ctx, legacyBlocked, "turn failure over heartbeat? no", "other", now); err != nil {
		t.Fatalf("SetTurnFailureBlockage on legacy row: %v", err)
	}
	if _, a := readAuthor(legacyBlocked); a == nil || *a != "turn" {
		t.Fatalf("turn failure must set author 'turn' even over a delivery row: %v", a)
	}
	if err := repo.UpdateDeliveryHeartbeat(ctx, legacyBlocked, &empty, now); err != nil {
		t.Fatalf("heartbeat empty on turn row: %v", err)
	}
	if b, _ := readAuthor(legacyBlocked); b == nil || *b != "turn failure over heartbeat? no" {
		t.Fatalf("empty heartbeat erased a turn state: %v", b)
	}
	if err := repo.ClearTurnBlockage(ctx, legacyBlocked); err != nil {
		t.Fatalf("clear: %v", err)
	}
	// Now set a delivery blockage and check the heartbeat owns it again.
	if err := repo.UpdateDeliveryHeartbeat(ctx, legacyBlocked, &hb, now); err != nil {
		t.Fatalf("heartbeat set: %v", err)
	}
	if b, a := readAuthor(legacyBlocked); b == nil || *b != hb || a == nil || *a != "delivery" {
		t.Fatalf("heartbeat set: blocked=%v author=%v, want delivery", b, a)
	}
	if err := repo.UpdateDeliveryHeartbeat(ctx, legacyBlocked, &empty, now); err != nil {
		t.Fatalf("heartbeat clear: %v", err)
	}
	if b, a := readAuthor(legacyBlocked); b != nil || a != nil {
		t.Fatalf("empty heartbeat must clear a delivery state: blocked=%v author=%v", b, a)
	}
	// And a turn success must not clear a delivery state: set one, try.
	if err := repo.UpdateDeliveryHeartbeat(ctx, legacyBlocked, &hb, now); err != nil {
		t.Fatal(err)
	}
	if err := repo.ClearTurnBlockage(ctx, legacyBlocked); err != nil {
		t.Fatal(err)
	}
	if b, a := readAuthor(legacyBlocked); b == nil || *b != hb || a == nil || *a != "delivery" {
		t.Fatalf("turn success must not clear a delivery state: blocked=%v author=%v", b, a)
	}
	// The non-listening stream writer follows the same rule.
	if err := repo.SetTurnFailureBlockage(ctx, plain, "turn state", "quota", now); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateDeliveryBlockageOnly(ctx, plain, "", now); err != nil {
		t.Fatal(err)
	}
	if b, _ := readAuthor(plain); b == nil || *b != "turn state" {
		t.Fatalf("BlockageOnly empty erased a turn state: %v", b)
	}
	if err := repo.UpdateDeliveryBlockageOnly(ctx, plain, "heartbeat view", now); err != nil {
		t.Fatal(err)
	}
	if b, _ := readAuthor(plain); b == nil || *b != "turn state" {
		t.Fatalf("BlockageOnly non-empty overwrote a turn state: %v", b)
	}
}
