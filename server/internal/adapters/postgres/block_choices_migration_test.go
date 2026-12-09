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

// TestBlockChoicesMigration000032 upgrades a populated database: the blocks deposited
// before per-panel choices keep the buttons their deck gave them, or none, and stay so
// when a panel with its own choices joins the deck.
func TestBlockChoicesMigration000032(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000032_")); err != nil {
		t.Fatalf("migrate pre-000032: %v", err)
	}
	var userID, machineID, agentID, threadID, decideID, readID, decideBlock, readBlock int64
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
	deck := `INSERT INTO decks (thread_id, title, owner_agent, nature, choice) VALUES ($1, 'Deck', $2, $3, $4::jsonb) RETURNING id`
	seed(&decideID, deck, threadID, agentID, "decide", `[{"key":"yes","label":"Yes"},{"key":"no","label":"No"}]`)
	seed(&readID, deck, threadID, agentID, "read", nil)
	block := `INSERT INTO blocks (deck_id, thread_id, position, round, type, content, status, version, created_by, owner_agent, updated_by, created_at, updated_at)
		VALUES ($1, $2, 1, 1, 'text', 'Body', 'to_review', 1, $3, $3, $3, now(), now()) RETURNING id`
	seed(&decideBlock, block, decideID, threadID, agentID)
	seed(&readBlock, block, readID, threadID, agentID)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000032: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000032_block_choices.sql")
	if err != nil {
		t.Fatalf("read 000032: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000032: %v", err)
	}

	var untouched int64
	seed(&untouched, `SELECT COUNT(*) FROM blocks WHERE choices IS NULL AND status = 'to_review' AND version = 1`)
	if untouched != 2 {
		t.Fatalf("the migration must leave existing blocks as they are, %d of 2 untouched", untouched)
	}

	repo := postgres.NewContentRepo(pool)
	choices := func(blockID int64) int {
		t.Helper()
		b, err := repo.GetBlock(ctx, threadID, blockID)
		if err != nil {
			t.Fatalf("get block: %v", err)
		}
		return len(b.Choices)
	}
	nature := func(deckID int64) string {
		t.Helper()
		if err := repo.RefreshDeckNature(ctx, deckID); err != nil {
			t.Fatalf("refresh nature: %v", err)
		}
		dk, err := repo.GetDeck(ctx, threadID, deckID, false)
		if err != nil {
			t.Fatalf("get deck: %v", err)
		}
		return dk.Nature
	}
	add := func(deckID int64, own []domain.DeckChoice) int64 {
		t.Helper()
		content := "New panel"
		b, err := repo.CreateBlock(ctx, domain.Block{
			DeckID: deckID, ThreadID: threadID, Type: "text", Content: &content, Choices: own,
			Status: domain.UndecidedBlockStatus(own), CreatedBy: agentID, OwnerAgent: agentID,
		}, time.Now())
		if err != nil {
			t.Fatalf("create block: %v", err)
		}
		return b.ID
	}

	if got := choices(decideBlock); got != 2 {
		t.Fatalf("block of a deck to decide: %d choices, want its deck's 2", got)
	}
	if got := choices(readBlock); got != 0 {
		t.Fatalf("block of a deck to read: %d choices, want none", got)
	}

	// A panel without choices joins the older deck to decide: nothing changes for the others.
	if got := choices(add(decideID, nil)); got != 0 {
		t.Fatalf("new panel without choices: %d", got)
	}
	if nature(decideID) != "decide" || choices(decideBlock) != 2 {
		t.Fatalf("the older deck must stay to decide, its block with its 2 choices")
	}

	// A panel with choices joins the older deck to read: the deck turns to decide, its
	// older block still asks nothing.
	fresh := add(readID, domain.DefaultDeckChoices())
	if nature(readID) != "decide" || choices(fresh) != 3 || choices(readBlock) != 0 {
		t.Fatalf("older block of a deck turned to decide: %d choices, want none", choices(readBlock))
	}
	if _, err := pool.Exec(ctx, `UPDATE blocks SET archived_at = now() WHERE id = $1`, fresh); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if nature(readID) != "read" {
		t.Fatalf("a deck whose last panel with choices is archived is to read again")
	}

	if _, err := pool.Exec(ctx, `UPDATE blocks SET choices = '[{"key":"only","label":"Only"}]' WHERE id = $1`, readBlock); err == nil {
		t.Fatalf("a single choice must be refused")
	}
}
