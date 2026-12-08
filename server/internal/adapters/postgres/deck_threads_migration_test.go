package postgres_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
)

func pre000022MigrationsFS(t *testing.T) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	mem := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if e.Name() >= "000022_" {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, e.Name())
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		mem[e.Name()] = &fstest.MapFile{Data: data}
	}
	return mem
}

func TestDeckThreadsMigration000022(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Apply schema up to 000021 only.
	if err := postgres.MigrateFromFS(ctx, pool, pre000022MigrationsFS(t)); err != nil {
		t.Fatalf("migrate pre-000022: %v", err)
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	pinnedAt := now.Add(5 * time.Minute)

	var userID, machineID, agentID, sessionID, threadAID, threadBID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('migrator', 'Migrator', 'migrator@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox', 'machine', TRUE, FALSE, $2) RETURNING id
	`, userID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'ai', 'worker', 'agora', NULL, $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'm0022', 'cli', 'poll', $2, $2) RETURNING id
	`, agentID, now).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Origin Thread', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id
	`, userID, agentID, sessionID, now).Scan(&threadAID); err != nil {
		t.Fatalf("seed threadA: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Secondary Thread', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id
	`, userID, agentID, sessionID, now).Scan(&threadBID); err != nil {
		t.Fatalf("seed threadB: %v", err)
	}

	// Seed two pre-migration decks: one pinned, one unpinned.
	var deckPinnedID, deckPlainID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, pinned_at, pinned_by)
		VALUES ($1, 'Pinned Spec', $2, $3, $4, 'read', 'human', $5, 'migrator') RETURNING id
	`, threadAID, agentID, sessionID, now, pinnedAt).Scan(&deckPinnedID); err != nil {
		t.Fatalf("seed pinned deck: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience)
		VALUES ($1, 'Plain Plan', $2, $3, $4, 'decide', 'human') RETURNING id
	`, threadBID, agentID, sessionID, now).Scan(&deckPlainID); err != nil {
		t.Fatalf("seed plain deck: %v", err)
	}

	// Apply 000022_deck_threads.sql via the real migration runner.
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate (applying 000022): %v", err)
	}
	// Verify idempotency (second run must succeed cleanly).
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate (idempotent rerun): %v", err)
	}

	// Verify backfill of pre-existing decks.
	var (
		isOrigin   bool
		accessMode string
		gotPinAt   *time.Time
		gotPinBy   *string
		attByAgent *int64
		attBySess  *int64
	)
	if err := pool.QueryRow(ctx, `
		SELECT is_origin, access_mode, pinned_at, pinned_by, attached_by_agent, attached_by_session
		FROM deck_threads
		WHERE deck_id = $1 AND thread_id = $2
	`, deckPinnedID, threadAID).Scan(&isOrigin, &accessMode, &gotPinAt, &gotPinBy, &attByAgent, &attBySess); err != nil {
		t.Fatalf("query backfilled pinned deck_threads row: %v", err)
	}
	if !isOrigin || accessMode != "edit" {
		t.Fatalf("pinned backfill flags: is_origin=%v access_mode=%q, want true / edit", isOrigin, accessMode)
	}
	if gotPinAt == nil || !gotPinAt.Equal(pinnedAt) || gotPinBy == nil || *gotPinBy != "migrator" {
		t.Fatalf("pinned backfill pin fields: at=%v by=%v, want %v / migrator", gotPinAt, gotPinBy, pinnedAt)
	}
	if attByAgent == nil || *attByAgent != agentID || attBySess == nil || *attBySess != sessionID {
		t.Fatalf("pinned backfill author: agent=%v sess=%v, want %d / %d", attByAgent, attBySess, agentID, sessionID)
	}

	if err := pool.QueryRow(ctx, `
		SELECT is_origin, access_mode, pinned_at
		FROM deck_threads
		WHERE deck_id = $1 AND thread_id = $2
	`, deckPlainID, threadBID).Scan(&isOrigin, &accessMode, &gotPinAt); err != nil {
		t.Fatalf("query backfilled plain deck_threads row: %v", err)
	}
	if !isOrigin || accessMode != "edit" || gotPinAt != nil {
		t.Fatalf("plain backfill: is_origin=%v access_mode=%q pinned_at=%v, want true / edit / nil", isOrigin, accessMode, gotPinAt)
	}

	// Verify access_mode CHECK constraint rejects invalid values.
	if _, err := pool.Exec(ctx, `
		INSERT INTO deck_threads (deck_id, thread_id, is_origin, access_mode)
		VALUES ($1, $2, FALSE, 'invalid_mode')
	`, deckPinnedID, threadBID); err == nil {
		t.Fatal("expected deck_threads_access_mode_check to reject invalid access_mode")
	}

	// Verify trigger inserts origin row automatically for raw INSERT INTO decks.
	var deckPostID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience)
		VALUES ($1, 'Post Migration Deck', $2, $3, $4, 'read', 'human') RETURNING id
	`, threadAID, agentID, sessionID, now).Scan(&deckPostID); err != nil {
		t.Fatalf("insert post-migration deck: %v", err)
	}
	var triggerOrigin bool
	if err := pool.QueryRow(ctx, `
		SELECT is_origin FROM deck_threads WHERE deck_id = $1 AND thread_id = $2
	`, deckPostID, threadAID).Scan(&triggerOrigin); err != nil || !triggerOrigin {
		t.Fatalf("expected trigger to insert origin deck_threads row, got is_origin=%v err=%v", triggerOrigin, err)
	}

	// Verify ContentRepo can read both backfilled and post-migration decks.
	repo := postgres.NewContentRepo(pool)
	gotDeck, err := repo.GetDeck(ctx, threadAID, deckPinnedID, false)
	if err != nil {
		t.Fatalf("ContentRepo.GetDeck(backfilled): %v", err)
	}
	if !gotDeck.IsOrigin || gotDeck.OriginThreadID != threadAID || gotDeck.PinnedAt == nil || !gotDeck.PinnedAt.Equal(pinnedAt) {
		t.Fatalf("GetDeck(backfilled) mismatch: isOrigin=%v origin=%d pinnedAt=%v", gotDeck.IsOrigin, gotDeck.OriginThreadID, gotDeck.PinnedAt)
	}
}
