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

// TestBlockPanelMigration000037 upgrades a populated database: an existing block remains
// a panel of its own, and a new one can join the panel it opens.
func TestBlockPanelMigration000037(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000037_")); err != nil {
		t.Fatalf("migrate pre-000037: %v", err)
	}
	var userID, machineID, agentID, threadID, deckID, existing int64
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
	seed(&deckID, `INSERT INTO decks (thread_id, title, owner_agent, nature) VALUES ($1, 'Deck', $2, 'read') RETURNING id`, threadID, agentID)
	seed(&existing, `INSERT INTO blocks (deck_id, thread_id, position, round, type, content, version, created_by, owner_agent, updated_by, created_at, updated_at, choices, beside)
		VALUES ($1, $2, 1, 1, 'text', '## Title', 1, $3, $3, $3, now(), now(), '[]', FALSE) RETURNING id`, deckID, threadID, agentID)

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000037: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000037_block_panel.sql")
	if err != nil {
		t.Fatalf("read 000037: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000037: %v", err)
	}

	repo := postgres.NewContentRepo(pool)
	older, err := repo.GetBlock(ctx, threadID, existing)
	if err != nil || older.PanelID != nil || older.HasContents || older.Version != 1 {
		t.Fatalf("the migration must leave existing blocks as they are: %+v, %v", older, err)
	}
	content := "A content"
	joined, err := repo.CreateBlock(ctx, domain.Block{
		DeckID: deckID, ThreadID: threadID, Type: "text", Content: &content, PanelID: &existing,
		CreatedBy: agentID, OwnerAgent: agentID,
	}, time.Now())
	if err != nil || joined.PanelID == nil || *joined.PanelID != existing {
		t.Fatalf("the block must join the panel: %+v, %v", joined, err)
	}
	if opening, err := repo.GetBlock(ctx, threadID, existing); err != nil || !opening.HasContents {
		t.Fatalf("the opening block must know that its panel holds others: %+v, %v", opening, err)
	}
}
