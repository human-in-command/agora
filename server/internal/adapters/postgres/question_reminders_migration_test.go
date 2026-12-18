package postgres_test

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/ports"
)

// TestQuestionRemindersMigration000060 upgrades a populated database from
// pre-000060, re-runs 000060 for idempotency, and verifies the reminder table:
// one row per (card, person), upsert-able, removed with its message.
func TestQuestionRemindersMigration000060(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := postgres.MigrateFromFS(ctx, pool, migrationsBefore(t, "000060_")); err != nil {
		t.Fatalf("migrate pre-000060: %v", err)
	}

	var userID, machineID, agentID, threadID, msgID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email) VALUES ('owner60', 'Owner', 'owner60@example.test') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind) VALUES ($1, 'box60', 'machine') RETURNING id`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo) VALUES ($1, 'gemini', 'worker', 'demo') RETURNING id`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO threads (subject, owner_user_id, created_by, scope) VALUES ('Decks', $1, $2, 'personal') RETURNING id`, userID, agentID).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, content, created_at) VALUES ($1, $2, 'request', $3, 'Which one?', now()) RETURNING id`, threadID, userID, agentID).Scan(&msgID); err != nil {
		t.Fatalf("seed request: %v", err)
	}

	if err := postgres.MigrateFromFS(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate 000060: %v", err)
	}
	body, err := fs.ReadFile(migrations.FS, "000060_question_reminders.sql")
	if err != nil {
		t.Fatalf("read 000060: %v", err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run 000060: %v", err)
	}

	first := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	second := first.Add(24 * time.Hour)
	upsert := `INSERT INTO question_reminders (message_id, user_id, remind_at) VALUES ($1, $2, $3)
		ON CONFLICT (message_id, user_id) DO UPDATE SET remind_at = EXCLUDED.remind_at`
	for _, at := range []time.Time{first, second} {
		if _, err := pool.Exec(ctx, upsert, msgID, userID, at); err != nil {
			t.Fatalf("upsert reminder: %v", err)
		}
	}
	var n int
	var got time.Time
	if err := pool.QueryRow(ctx, `SELECT count(*), max(remind_at) FROM question_reminders WHERE message_id = $1 AND user_id = $2`, msgID, userID).Scan(&n, &got); err != nil {
		t.Fatalf("read reminder: %v", err)
	}
	if n != 1 || !got.Equal(second) {
		t.Fatalf("want one row at %v, got %d at %v", second, n, got)
	}

	// The real writer: the system line must satisfy messages_event_check.
	var humanID int64
	if err := pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, user_id) VALUES ($1, 'human', 'owner60', 'demo', $2) RETURNING id`, machineID, userID).Scan(&humanID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	repo := postgres.NewUIRepo(pool)
	at := time.Now().Add(time.Hour).UTC()
	if _, err := repo.SetQuestionReminderTx(ctx, ports.SetQuestionReminderParams{
		RequestID: msgID, UserID: userID, ThreadID: threadID, ThreadOwnerUserID: &userID,
		HumanAgentID: humanID, RemindAt: at, SystemContent: "A reminder was set.",
		EventDataJSON: []byte(`{"request_id":1,"remind_at":"2026-12-18T13:00:00Z"}`), Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("SetQuestionReminderTx: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE thread_id = $1 AND kind = 'system' AND event = 'question_reminder'`, threadID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("want one reminder system line, got %d (%v)", n, err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM messages WHERE id = $1`, msgID); err != nil {
		t.Fatalf("delete message: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM question_reminders`).Scan(&n); err != nil {
		t.Fatalf("count reminders: %v", err)
	}
	if n != 0 {
		t.Fatalf("reminder must go with its message, %d left", n)
	}
}
