package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// Regression test for #444: InsertSessionBreadcrumb used to cut the line at
// 197 raw bytes, splitting a multi-byte character at the boundary and
// aborting the transaction with an invalid UTF-8 error.
func TestInsertSessionBreadcrumbUTF8BoundariesPostgres(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Now().UTC()

	var userID, machineID, agentID, sessionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('bc-owner', 'Owner', 'bc@example.test')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind)
		VALUES ($1, 'bc-machine', 'machine')
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("insert machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo, user_id)
		VALUES ('bc-agent', $1, 'human', 'agora', $2)
		RETURNING id
	`, machineID, userID).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, pid, cwd)
		VALUES ($1, 'bc001', 'dev', 'sk-bc', 'claude', 'push', 1001, '/tmp')
		RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	orchRepo := postgres.NewOrchestrationRepo(pool)
	txMgr := postgres.NewTxManager(pool)

	cases := []struct {
		name string
		char string
	}{
		{"accented letter", "é"},
		{"em dash", "—"},
		{"typographic apostrophe", "’"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The multi-byte character sits just before the truncation
			// boundary: a raw byte cut would split it mid-rune.
			line := strings.Repeat("a", domain.HandoffBreadcrumbMax-4) + tc.char + strings.Repeat("b", 50)
			var breadcrumbID int64
			err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
				id, err := orchRepo.InsertSessionBreadcrumb(txCtx, agentID, &sessionID, domain.BreadcrumbKindSignal, line, now)
				if err != nil {
					return err
				}
				breadcrumbID = id
				return nil
			})
			if err != nil {
				t.Fatalf("insert breadcrumb inside transaction: %v", err)
			}
			var got string
			if err := pool.QueryRow(ctx, `SELECT line FROM breadcrumbs WHERE id = $1`, breadcrumbID).Scan(&got); err != nil {
				t.Fatalf("read breadcrumb back: %v", err)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("stored line is not valid UTF-8: %q", got)
			}
			if n := utf8.RuneCountInString(got); n != domain.HandoffBreadcrumbMax {
				t.Fatalf("stored line has %d runes, want %d: %q", n, domain.HandoffBreadcrumbMax, got)
			}
			if !strings.HasSuffix(got, "...") {
				t.Fatalf("stored line missing ellipsis: %q", got)
			}
			if wantPrefix := strings.Repeat("a", domain.HandoffBreadcrumbMax-4) + tc.char; !strings.HasPrefix(got, wantPrefix) {
				t.Fatalf("stored line lost the boundary character: got %q, want prefix %q", got, wantPrefix)
			}
		})
	}
}
