package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// TestBlockBesideMigration000033 upgrades a populated database: a deck deposited
// before agent-made layouts keeps the arrangement of the interface, also when a panel
// joins it, until the agent places one beside another.
func TestBlockBesideMigration000033(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000033_")); err != nil {
		t.Fatalf("migrate pre-000033: %v", err)
	}
	var userID, machineID, agentID, threadID, olderID, freshID, olderBlock int64
	seed := func(dest *int64, query string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, query, args...).Scan(dest); err != nil {
			t.Fatalf("seed: %v\n%s", err, query)
		}
	}
	seed(&userID, `INSERT INTO users (login, display_name, email) VALUES ('owner', 'Owner', 'owner@example.test') RETURNING id`)
	seed(&machineID, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box', 'machine') RETURNING id`, userID)
	seed(&agentID, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'claude-code', 'author', 'demo') RETURNING id`, machineID)
	seed(&threadID, `INSERT INTO threads (subject, owner_user_id, created_by, scope) VALUES ('Decks', $1, $2, 'personal') RETURNING id`, userID, agentID)
	deck := `INSERT INTO decks (thread_id, title, owner_agent, nature) VALUES ($1, 'Deck', $2, 'read') RETURNING id`
	seed(&olderID, deck, threadID, agentID)
	seed(&freshID, deck, threadID, agentID)
	seed(&olderBlock, `INSERT INTO blocks (deck_id, thread_id, position, round, type, content, version, created_by, owner_agent, updated_by, created_at, updated_at, choices)
		VALUES ($1, $2, 1, 1, 'text', 'Body', 1, $3, $3, $3, now(), now(), '[]') RETURNING id`, olderID, threadID, agentID)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000033: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000033_block_beside.sql")
	if err != nil {
		t.Fatalf("read 000033: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000033: %v", err)
	}

	repo := postgres.NewContentRepo(pool)
	add := func(deckID int64, beside bool) domain.Block {
		t.Helper()
		content := "New panel"
		b, err := repo.CreateBlock(ctx, domain.Block{
			DeckID: deckID, ThreadID: threadID, Type: "text", Content: &content, Beside: &beside,
			CreatedBy: agentID, OwnerAgent: agentID,
		}, time.Now())
		if err != nil {
			t.Fatalf("create block: %v", err)
		}
		return b
	}
	laidOut := func(deckID int64) bool {
		t.Helper()
		dk, err := repo.GetDeck(ctx, threadID, deckID, false)
		if err != nil {
			t.Fatalf("get deck: %v", err)
		}
		return domain.DeckLaidOut(dk.Blocks)
	}

	older, err := repo.GetBlock(ctx, threadID, olderBlock)
	if err != nil || older.Beside != nil || older.Version != 1 {
		t.Fatalf("the migration must leave existing blocks as they are: %+v, %v", older, err)
	}
	if b := add(olderID, false); b.Beside == nil || *b.Beside {
		t.Fatalf("a panel placed below must say so: %v", b.Beside)
	}
	if laidOut(olderID) {
		t.Fatalf("a panel below in an older deck must not change its arrangement")
	}
	if b := add(olderID, true); b.Beside == nil || !*b.Beside {
		t.Fatalf("a panel placed beside must say so: %v", b.Beside)
	}
	if !laidOut(olderID) {
		t.Fatalf("a panel beside another: the agent laid the deck out")
	}
	add(freshID, false)
	if !laidOut(freshID) {
		t.Fatalf("a new deck is laid out by its agent")
	}
}
